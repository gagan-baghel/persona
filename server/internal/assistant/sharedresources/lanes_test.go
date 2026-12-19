package sharedresources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

const testLane = "staging:example"

type laneResult struct {
	Status   string    `json:"status"`
	ID       string    `json:"lease_id"`
	Token    int64     `json:"token"`
	Position int       `json:"position"`
	Estimate int64     `json:"estimated_wait_seconds"`
	Until    time.Time `json:"expires_at"`
	Session  string    `json:"session"`
	Machine  string    `json:"machine"`
	Task     string    `json:"task"`
	Wait     int64     `json:"wait_ms"`
}

func laneCall(c *Component, ctx context.Context, session, action string, args map[string]any) proto.ToolResult {
	if args == nil {
		args = map[string]any{}
	}
	args["lane"], args["action"] = testLane, action
	name := "resource_lane"
	if session == "main" {
		name = "resource_lane_control"
	}
	return c.Tool(ctx, "computer-a", session, name, resourceParams(args))
}

func laneOK(t *testing.T, c *Component, session, action string, args map[string]any) laneResult {
	t.Helper()
	res := laneCall(c, t.Context(), session, action, args)
	var got laneResult
	if res.IsError || len(res.Content) != 1 || json.Unmarshal([]byte(res.Content[0].Text), &got) != nil {
		t.Fatalf("%s %s: %+v", session, action, res)
	}
	return got
}

func laneFixture(t *testing.T, capacity int) (*Component, *db.DB) {
	t.Helper()
	c, store, _ := resourceFixture(t)
	laneOK(t, c, "main", "set", map[string]any{"capacity": capacity})
	return c, store
}

func TestLaneConcurrentTakeAndRestart(t *testing.T) {
	dsn := newMigratedDatabase(t, db.ManagerSet)
	open := func() *Component {
		store, err := db.Open(t.Context(), dsn, db.ManagerSet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return New(newTestHost(t, store))
	}
	// Separate pools exercise the database lock, including across managers.
	managers := []*Component{open(), open()}
	laneOK(t, managers[0], "main", "set", map[string]any{"capacity": 3})
	const n = 24
	var wg sync.WaitGroup
	results := make([]proto.ToolResult, n)
	ctx := t.Context()
	for i := range results {
		wg.Go(func() {
			results[i] = laneCall(managers[i%len(managers)], ctx, fmt.Sprintf("agent-%d", i), "take", map[string]any{"task": fmt.Sprintf("job-%d", i)})
		})
	}
	wg.Wait()
	tokens, positions := map[int64]bool{}, map[int]bool{}
	restarted := open()
	for i, res := range results {
		var got laneResult
		if res.IsError || len(res.Content) != 1 || json.Unmarshal([]byte(res.Content[0].Text), &got) != nil {
			t.Fatalf("take %d: %+v", i, res)
		}
		switch got.Status {
		case "granted":
			if got.Token <= 0 || tokens[got.Token] {
				t.Fatalf("token: %+v", got)
			}
			tokens[got.Token] = true
		case "queued":
			if got.Token != 0 || got.Position < 1 || got.Position > n-3 || positions[got.Position] || got.Estimate <= 0 {
				t.Fatalf("queue: %+v", got)
			}
			positions[got.Position] = true
		default:
			t.Fatalf("take: %+v", got)
		}
		// A retry from the same attested session cannot spend another slot or move ahead.
		again := laneOK(t, restarted, fmt.Sprintf("agent-%d", i), "take", nil)
		if got.ID == "" || got.ID != again.ID || got.Token != again.Token || got.Position != again.Position {
			t.Fatalf("retry: %+v → %+v", got, again)
		}
	}
	if len(tokens) != 3 || len(positions) != n-3 {
		t.Fatalf("grants=%d waiters=%d", len(tokens), len(positions))
	}
}

func TestLaneWaitWithoutRenewalAndClaim(t *testing.T) {
	c, _ := laneFixture(t, 1)
	a := laneOK(t, c, "a", "take", map[string]any{"task": "deploy"})
	b := laneOK(t, c, "b", "take", nil)
	if a.Status != "granted" || b.Status != "queued" || b.Position != 1 {
		t.Fatal(a, b)
	}
	release := laneOK(t, c, "a", "release", map[string]any{"lease_id": a.ID, "token": a.Token})
	if release.Status != "released" {
		t.Fatal(release)
	}
	reserved := laneOK(t, c, "b", "get", map[string]any{"lease_id": b.ID})
	if reserved.Status != "reserved" || reserved.Token != 0 || reserved.Until.IsZero() {
		t.Fatalf("premature grant: %+v", reserved)
	}
	if third := laneOK(t, c, "c", "take", nil); third.Status != "queued" || third.Position != 1 {
		t.Fatal(third)
	}
	if wrong := laneCall(c, t.Context(), "c", "claim", map[string]any{"lease_id": b.ID, "session": "b", "machine": "computer-a"}); !wrong.IsError {
		t.Fatalf("forged claim: %+v", wrong)
	}
	for _, other := range [][2]string{{"computer-a", "c"}, {"computer-b", "b"}} {
		res := c.Tool(t.Context(), other[0], other[1], "resource_lane", resourceParams(map[string]any{"action": "claim", "lane": testLane, "lease_id": b.ID}))
		if !res.IsError {
			t.Fatalf("another session claimed %s: %+v", b.ID, res)
		}
	}
	got := laneOK(t, c, "b", "claim", map[string]any{"lease_id": b.ID})
	if got.Status != "granted" || got.Token <= a.Token {
		t.Fatalf("claim: %+v", got)
	}
	if stale := laneOK(t, c, "a", "renew", map[string]any{"lease_id": a.ID, "token": a.Token}); stale.Status != "fenced" {
		t.Fatal(stale)
	}
}

func laneView(t *testing.T, c *Component) laneBoard {
	t.Helper()
	res := laneCall(c, t.Context(), "main", "board", nil)
	var view struct {
		Lanes []laneBoard `json:"lanes"`
	}
	if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &view) != nil || len(view.Lanes) != 1 {
		t.Fatalf("board: %+v", res)
	}
	return view.Lanes[0]
}

func laneSweep(t *testing.T, c *Component) {
	t.Helper()
	if err := c.sweepLanes(t.Context(), new(int64)); err != nil {
		t.Fatal(err)
	}
}

func TestLaneExpiryReservesWithoutACommandAndSkipsMissedWake(t *testing.T) {
	c, store := laneFixture(t, 1)
	now := time.Now().UTC().Truncate(time.Second)
	c.now = func() time.Time { return now }
	a := laneOK(t, c, "a", "take", map[string]any{"task": "build"})
	b := laneOK(t, c, "b", "take", map[string]any{"task": "deploy"})
	third := laneOK(t, c, "c", "take", nil)
	if b.Estimate != 900 || third.Estimate != 1890 {
		t.Fatalf("estimates: %+v %+v", b, third)
	}
	now = now.Add(91 * time.Second)
	laneSweep(t, c)
	if v := laneView(t, c); len(v.Waiters) != 2 || v.Waiters[0].Wait != 91000 || v.Holders[0].Held != 91000 {
		t.Fatal(v)
	}
	// No command arrives to drive the next two transitions.
	now = a.Until
	laneSweep(t, c)
	var active int
	if err := store.QueryRow(t.Context(), `SELECT count(*) FROM resource_lane_events WHERE kind='wake' AND lease_id=$1 AND notify_after IS NOT NULL`, b.ID).Scan(&active); err != nil || active != 1 {
		t.Fatalf("missing persisted wake: %d %v", active, err)
	}
	now = now.Add(laneReservation)
	laneSweep(t, c)
	v := laneView(t, c)
	if len(v.Reserved) != 1 || v.Reserved[0].ID != third.ID || len(v.Overdue) != 2 || v.Overdue[0].Reason != "reservation_timeout" {
		t.Fatal(v)
	}
	if stale := laneOK(t, c, "b", "claim", map[string]any{"lease_id": b.ID}); stale.Status != "fenced" {
		t.Fatal(stale)
	}
	if stale := laneOK(t, c, "a", "release", map[string]any{"lease_id": a.ID, "token": a.Token}); stale.Status != "fenced" {
		t.Fatal(stale)
	}
	if got := laneOK(t, c, "c", "claim", map[string]any{"lease_id": third.ID}); got.Token <= a.Token {
		t.Fatal(got)
	}
	res := laneCall(c, t.Context(), "main", "events", nil)
	var history struct{ Events []laneEvent }
	if res.IsError || json.Unmarshal([]byte(res.Content[0].Text), &history) != nil {
		t.Fatal(res)
	}
	var behind, expired, missed bool
	for _, e := range history.Events {
		if e.At.IsZero() || e.Lane != testLane || e.Machine != "computer-a" || e.Session == "" {
			t.Fatalf("event %+v", e)
		}
		if e.ID == b.ID && e.Kind == "queue" {
			behind = len(e.Behind) == 1 && e.Behind[0] == a.ID && e.Task == "deploy"
		}
		if e.ID == a.ID && e.Kind == "reclaim" {
			expired = e.Reason == "lease_expired" && e.Wait == 0
		}
		if e.ID == b.ID && e.Kind == "timeout" {
			missed = e.Wait == 990000 && e.Reason == "reservation_timeout"
		}
	}
	if !behind || !expired || !missed {
		t.Fatalf("history %+v", history)
	}
}

func TestLaneWakeRetriesAfterRestartWithoutOpeningTask(t *testing.T) {
	c, store := laneFixture(t, 1)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	c.now = func() time.Time { return now }
	a := laneOK(t, c, "a", "take", nil)
	b := laneOK(t, c, "b", "take", nil)
	h := c.host.(*testHost)
	h.SetSessions("computer-a", proto.Session{SessionID: "b", Status: proto.StatusIdle})
	var ids []string
	var mu sync.Mutex
	h.HandleCalls(func(_ context.Context, machine, method string, args any) (any, error) {
		if method == proto.MethodSessionEchoStatus {
			return proto.SessionEchoStatus{State: proto.EchoKnownUnseen}, nil
		}
		params := args.(map[string]any)
		source := params["message_source"].(*proto.MessageSource)
		if method != "session.a2a.send" || machine != "computer-a" || params["session_id"] != "b" || source.Kind != proto.SourceNotice || source.Title != "Persona" ||
			!strings.Contains(params["text"].(string), b.ID) || !strings.Contains(params["text"].(string), "claim") {
			t.Errorf("notice: %s %s %+v", machine, method, args)
		}
		mu.Lock()
		defer mu.Unlock()
		ids = append(ids, params["client_msg_id"].(string))
		if len(ids) == 1 {
			return nil, errors.New("offline")
		}
		return map[string]bool{"ok": true}, nil
	})
	laneOK(t, c, "a", "release", map[string]any{"lease_id": a.ID, "token": a.Token})
	if len(ids) != 0 {
		t.Fatal("delivery ran in request path")
	}
	if err := c.deliverLaneNotices(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := New(h)
	restarted.now = c.now
	now = now.Add(16 * time.Second)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := restarted.deliverLaneNotices(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	now = now.Add(16 * time.Second)
	if err := restarted.deliverLaneNotices(ctx); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] == "" || ids[0] != ids[1] {
		t.Fatalf("unstable or duplicate delivery: %v", ids)
	}
	var tasks, sent int
	if err := store.QueryRow(ctx, `SELECT (SELECT count(*) FROM a2a_tasks),count(*) FROM resource_lane_events WHERE kind='wake' AND notified_at IS NOT NULL`).Scan(&tasks, &sent); err != nil || tasks != 0 || sent != 1 {
		t.Fatalf("tasks=%d sent=%d: %v", tasks, sent, err)
	}
}

type laneNodes func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)

func (fn laneNodes) CallNode(ctx context.Context, id, method string, raw json.RawMessage) (json.RawMessage, error) {
	return fn(ctx, id, method, raw)
}

func TestLaneReclaimsOnlyConfirmedExit(t *testing.T) {
	c, _ := laneFixture(t, 2)
	h := c.host.(*testHost)
	reply := `{"start":"birthmark"}`
	h.nodes = laneNodes(func(_ context.Context, machine, method string, args json.RawMessage) (json.RawMessage, error) {
		if machine != "computer-a" || method != "resource.process" || !strings.Contains(string(args), `"session_id":"a"`) {
			return nil, errors.New("wrong process owner")
		}
		if reply == "" {
			return nil, context.DeadlineExceeded
		}
		return json.RawMessage(reply), nil
	})
	if res := laneCall(c, t.Context(), "b", "take", map[string]any{"pid": 123}); !res.IsError {
		t.Fatal("foreign process accepted")
	}
	a := laneOK(t, c, "a", "take", map[string]any{"pid": 123})
	b := laneOK(t, c, "b", "take", nil)
	laneOK(t, c, "c", "take", nil)
	laneOK(t, c, "d", "take", nil)
	for _, r := range []string{"", `{}`, `{"start":"birthmark"}`} {
		reply = r
		laneSweep(t, c)
		if v := laneView(t, c); len(v.Holders) != 2 || len(v.Reserved) != 0 {
			t.Fatalf("uncertainty revoked a slot: %s %+v", r, v)
		}
	}
	h.SetSessions("computer-a", proto.Session{SessionID: "b", Status: proto.StatusOffline, Capabilities: &proto.SessionCapabilities{StopCause: proto.StopExit}})
	reply = `{"gone":true}`
	laneSweep(t, c)
	if v := laneView(t, c); len(v.Holders) != 0 || len(v.Reserved) != 2 {
		t.Fatal(v)
	}
	for _, old := range []laneResult{a, b} {
		if r := laneOK(t, c, old.Session, "release", map[string]any{"lease_id": old.ID, "token": old.Token}); r.Status != "fenced" {
			t.Fatal(r)
		}
	}
}

func TestLaneMoveFrontResizeAndCancel(t *testing.T) {
	c, _ := laneFixture(t, 1)
	a := laneOK(t, c, "a", "take", nil)
	b := laneOK(t, c, "b", "take", nil)
	d := laneOK(t, c, "d", "take", nil)
	if !laneCall(c, t.Context(), "b", "front", map[string]any{"lease_id": b.ID}).IsError {
		t.Fatal("an Agent reordered the lane")
	}
	if first := laneOK(t, c, "main", "front", map[string]any{"lease_id": d.ID}); first.Position != 1 {
		t.Fatal(first)
	}
	if v := laneView(t, c); len(v.Holders) != 1 || v.Holders[0].ID != a.ID || len(v.Waiters) != 2 || v.Waiters[1].ID != b.ID {
		t.Fatal(v)
	}
	laneOK(t, c, "main", "set", map[string]any{"capacity": 2})
	if v := laneView(t, c); len(v.Reserved) != 1 || v.Reserved[0].ID != d.ID || v.Waiters[0].ID != b.ID {
		t.Fatal(v)
	}
	if !laneCall(c, t.Context(), "main", "set", map[string]any{"capacity": 1}).IsError ||
		!laneCall(c, t.Context(), "main", "remove", nil).IsError {
		t.Fatal("an occupied reservation was silently discarded")
	}
	laneOK(t, c, "d", "cancel", map[string]any{"lease_id": d.ID})
	if v := laneView(t, c); len(v.Reserved) != 1 || v.Reserved[0].ID != b.ID || len(v.Waiters) != 0 {
		t.Fatal(v)
	}
	laneOK(t, c, "b", "cancel", map[string]any{"lease_id": b.ID})
	laneOK(t, c, "a", "release", map[string]any{"lease_id": a.ID, "token": a.Token})
	if r := laneOK(t, c, "main", "remove", nil); r.Status != "removed" {
		t.Fatal(r)
	}
	if !laneCall(c, t.Context(), "a", "take", nil).IsError {
		t.Fatal("re-created a removed lane on take")
	}
}

func TestLaneDelayedExitDoesNotUndoRenewal(t *testing.T) {
	c, _ := laneFixture(t, 1)
	now := time.Now().UTC().Truncate(time.Second)
	c.now = func() time.Time { return now }
	probing, resume := make(chan struct{}), make(chan struct{})
	h := c.host.(*testHost)
	h.nodes = laneNodes(func(ctx context.Context, _, _ string, raw json.RawMessage) (json.RawMessage, error) {
		if strings.Contains(string(raw), `"start":"first"`) {
			close(probing)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-resume:
				return json.RawMessage(`{"gone":true}`), nil
			}
		}
		return json.RawMessage(`{"start":"first"}`), nil
	})
	a := laneOK(t, c, "a", "take", map[string]any{"pid": 23})
	done := make(chan error, 1)
	go func() { done <- c.sweepLanes(t.Context(), new(int64)) }()
	select {
	case <-probing:
	case <-time.After(5 * time.Second):
		t.Fatal("probe not started")
	}
	now = now.Add(time.Minute)
	renewed := laneOK(t, c, "a", "renew", map[string]any{"lease_id": a.ID, "token": a.Token})
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if v := laneView(t, c); len(v.Holders) != 1 || v.Holders[0].Token != a.Token || !v.Holders[0].Until.Equal(renewed.Until) || !renewed.Until.After(a.Until) {
		t.Fatal(v)
	}
}

func TestLaneReceiptsAndLeasesCannotOutliveTheirGrant(t *testing.T) {
	c, _ := laneFixture(t, 1)
	ctx := t.Context()
	start := time.Now().UTC().Truncate(time.Second)
	now := start
	c.now = func() time.Time { return now }
	receipt := laneCall(c, ctx, "a", "take", nil)
	var first laneResult
	if receipt.IsError || json.Unmarshal([]byte(receipt.Content[0].Text), &first) != nil {
		t.Fatal(receipt)
	}
	for _, after := range []int{14, 28, 42, 56} {
		now = start.Add(time.Duration(after) * time.Minute)
		grant := laneOK(t, c, "a", "renew", map[string]any{"lease_id": first.ID, "token": first.Token})
		if grant.Status != "granted" || grant.Until.After(start.Add(laneLimit)) {
			t.Fatal(grant)
		}
	}
	now = start.Add(laneLimit)
	next := laneOK(t, c, "a", "take", nil)
	if first.ID == next.ID || next.Token <= first.Token {
		t.Fatal(first, next)
	}
	old := c.RecheckLane(ctx, "computer-a", "a", receipt)
	var status laneResult
	if old.IsError || json.Unmarshal([]byte(old.Content[0].Text), &status) != nil || status.ID != first.ID || status.Status != "expired" || status.Token != 0 {
		t.Fatalf("stale receipt %+v", old)
	}
	for _, action := range []string{"renew", "release"} {
		for _, id := range []string{first.ID, next.ID} {
			if got := laneOK(t, c, "a", action, map[string]any{"lease_id": id, "token": first.Token}); got.Status != "fenced" {
				t.Fatal(got)
			}
		}
	}
	if v := laneView(t, c); len(v.Holders) != 1 || v.Holders[0].Token != next.Token {
		t.Fatal(v)
	}
}

func TestLaneRetriedClaimAndBoundProcess(t *testing.T) {
	c, _ := laneFixture(t, 1)
	h := c.host.(*testHost)
	mark := "first"
	h.nodes = laneNodes(func(_ context.Context, _, _ string, raw json.RawMessage) (json.RawMessage, error) {
		return resourceParams(map[string]string{"start": mark}), nil
	})
	a := laneOK(t, c, "a", "take", nil)
	b := laneOK(t, c, "b", "take", map[string]any{"pid": 23})
	laneOK(t, c, "a", "release", map[string]any{"lease_id": a.ID, "token": a.Token})
	if !laneCall(c, t.Context(), "b", "claim", map[string]any{"lease_id": b.ID}).IsError {
		t.Fatal("a bound waiter claimed without revalidating its process")
	}
	args := map[string]any{"lease_id": b.ID, "pid": 23}
	mark = "reused"
	if !laneCall(c, t.Context(), "b", "claim", args).IsError {
		t.Fatal("reused pid claimed a reservation")
	}
	mark = "first"
	grant := laneOK(t, c, "b", "claim", args)
	retry := laneOK(t, c, "b", "claim", args)
	if grant.Token <= a.Token || grant.Token != retry.Token || !retry.Until.Equal(grant.Until) {
		t.Fatal(grant, retry)
	}
}

func TestLaneWakeWithLostReplyAndUnknownEchoIsNotRepeated(t *testing.T) {
	c, store := laneFixture(t, 1)
	now := time.Now().UTC().Truncate(time.Second)
	c.now = func() time.Time { return now }
	h := c.host.(*testHost)
	h.SetSessions("computer-a", proto.Session{SessionID: "b", Status: proto.StatusIdle})
	seen := proto.EchoUnknown
	sends := 0
	h.HandleCalls(func(_ context.Context, _, method string, args any) (any, error) {
		switch method {
		case proto.MethodSessionEchoStatus:
			return proto.SessionEchoStatus{State: seen}, nil
		case "session.a2a.send":
			sends++
			return nil, context.DeadlineExceeded // accepted by the node, reply lost
		}
		t.Errorf("unexpected method %s", method)
		return nil, nil
	})
	a := laneOK(t, c, "a", "take", nil)
	b := laneOK(t, c, "b", "take", nil)
	laneOK(t, c, "a", "release", map[string]any{"lease_id": a.ID, "token": a.Token})
	for i := range 3 {
		if i == 2 {
			seen = proto.EchoSeen
		}
		if err := c.deliverLaneNotices(t.Context()); err != nil {
			t.Fatal(err)
		}
		now = now.Add(16 * time.Second)
	}
	var confirmed bool
	if err := store.QueryRow(t.Context(), `SELECT notified_at IS NOT NULL AND notify_after IS NULL FROM resource_lane_events WHERE kind='wake' AND lease_id=$1`, b.ID).Scan(&confirmed); err != nil || sends != 1 || !confirmed {
		t.Fatalf("sends=%d confirmed=%v err=%v", sends, confirmed, err)
	}
}

func TestLanePreemptionFencesExactGrantAndNotifiesBothSessions(t *testing.T) {
	c, store := laneFixture(t, 1)
	ctx := t.Context()
	h := c.host.(*testHost)
	h.SetSessions("computer-a", proto.Session{SessionID: "a", Status: proto.StatusIdle}, proto.Session{SessionID: "b", Status: proto.StatusIdle})
	a := laneOK(t, c, "a", "take", map[string]any{"task": "deploy"})
	b := laneOK(t, c, "b", "take", nil)
	for _, token := range []int64{0, a.Token + 1} {
		if r := laneOK(t, c, "main", "preempt", map[string]any{"lease_id": a.ID, "token": token}); r.Status != "fenced" {
			t.Fatalf("wrong token: %+v", r)
		}
	}
	if r := laneCall(c, ctx, "b", "preempt", map[string]any{"lease_id": a.ID, "token": a.Token}); !r.IsError {
		t.Fatal("Agent preempted a grant")
	}
	args := map[string]any{"lease_id": a.ID, "token": a.Token}
	if r := laneOK(t, c, "main", "preempt", args); r.Status != "preempted" || r.Token != 0 {
		t.Fatal(r)
	}
	if v := laneView(t, c); len(v.Holders) != 0 || len(v.Reserved) != 1 || v.Reserved[0].ID != b.ID || v.Reserved[0].Token != 0 {
		t.Fatal(v)
	}
	var mu sync.Mutex
	notices := map[string]string{}
	h.HandleCalls(func(_ context.Context, _, method string, raw any) (any, error) {
		params := raw.(map[string]any)
		if method != "session.a2a.send" || params["message_source"].(*proto.MessageSource).Kind != proto.SourceNotice {
			t.Errorf("unexpected method %s or source: %+v", method, raw)
		}
		mu.Lock()
		defer mu.Unlock()
		notices[params["session_id"].(string)] = params["text"].(string)
		return map[string]bool{"ok": true}, nil
	})
	if err := c.deliverLaneNotices(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notices["a"], a.ID) || !strings.Contains(notices["a"], "preempt") ||
		!strings.Contains(notices["b"], b.ID) || !strings.Contains(notices["b"], "claim") {
		t.Fatal(notices)
	}
	grant := laneOK(t, c, "b", "claim", map[string]any{"lease_id": b.ID})
	if grant.Token <= a.Token {
		t.Fatal(grant)
	}
	for _, action := range []string{"renew", "release"} {
		if got := laneOK(t, c, "a", action, map[string]any{"lease_id": a.ID, "token": a.Token}); got.Status != "fenced" {
			t.Fatal(got)
		}
	}
	if got := laneOK(t, c, "main", "preempt", args); got.Status != "fenced" {
		t.Fatal(got)
	}
	if v := laneView(t, c); len(v.Holders) != 1 || v.Holders[0].Token != grant.Token {
		t.Fatal(v)
	}
	var count int
	if err := store.QueryRow(ctx, `SELECT count(*) FROM resource_lane_events WHERE kind='preempt' AND lease_id=$1 AND session='a' AND task='deploy' AND notified_at IS NOT NULL`, a.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("preemptions: %d err=%v", count, err)
	}
}

// Simulate a connection failure after all writes but before commit.
type abortLaneStore struct{ *db.DB }

func (s abortLaneStore) Transaction(ctx context.Context, fn func(pgx.Tx) error) error {
	return s.DB.Transaction(ctx, func(tx pgx.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		return errors.New("injected transaction failure")
	})
}

func TestLaneFailedReturnRollsBackReservationAndNotice(t *testing.T) {
	c, store := laneFixture(t, 1)
	ctx := t.Context()
	a := laneOK(t, c, "a", "take", nil)
	b := laneOK(t, c, "b", "take", nil)
	failing := New(newTestHost(t, abortLaneStore{store}))
	args := map[string]any{"lease_id": a.ID, "token": a.Token}
	res := laneCall(failing, ctx, "a", "release", args)
	if !res.IsError || !strings.Contains(res.Content[0].Text, "injected transaction failure") {
		t.Fatal(res)
	}
	if v := laneView(t, c); len(v.Holders) != 1 || v.Holders[0].Token != a.Token || len(v.Waiters) != 1 || v.Waiters[0].ID != b.ID || len(v.Reserved) != 0 {
		t.Fatal(v)
	}
	var count int
	if err := store.QueryRow(ctx, `SELECT count(*) FROM resource_lane_events WHERE kind IN ('wake','release')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("events after rollback: %d err=%v", count, err)
	}
	laneOK(t, c, "a", "release", args)
	if v := laneView(t, c); len(v.Reserved) != 1 || v.Reserved[0].ID != b.ID {
		t.Fatal(v)
	}
}

type pauseLaneHost struct {
	*testHost
	lookup func(context.Context, string, string) (proto.Session, bool)
}

func (h pauseLaneHost) LaneSession(ctx context.Context, machine, session string) (proto.Session, bool) {
	return h.lookup(ctx, machine, session)
}

func TestLaneWithdrawnDuringDeliveryDoesNotWake(t *testing.T) {
	c, _ := laneFixture(t, 1)
	ctx := t.Context()
	a := laneOK(t, c, "a", "take", nil)
	b := laneOK(t, c, "b", "take", nil)
	laneOK(t, c, "a", "release", map[string]any{"lease_id": a.ID, "token": a.Token})
	h := c.host.(*testHost)
	h.HandleCalls(func(context.Context, string, string, any) (any, error) {
		t.Error("sent a cancelled invitation")
		return nil, nil
	})
	probing, resume := make(chan struct{}), make(chan struct{})
	dispatcher := New(pauseLaneHost{h, func(ctx context.Context, _, session string) (proto.Session, bool) {
		close(probing)
		select {
		case <-ctx.Done():
			return proto.Session{}, false
		case <-resume:
			return proto.Session{SessionID: session, Status: proto.StatusIdle}, false
		}
	}})
	done := make(chan error, 1)
	go func() { done <- dispatcher.deliverLaneNotices(ctx) }()
	select {
	case <-probing:
	case <-time.After(10 * time.Second):
		t.Fatal("no notice claimed")
	}
	laneOK(t, c, "b", "cancel", map[string]any{"lease_id": b.ID})
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Eight unreachable sessions fill the probe budget. The next sweep must
// still reach a later session, even if the same eight remain unresponsive.
func TestLaneProbeBudgetRotates(t *testing.T) {
	c, _ := laneFixture(t, 9)
	for i := range 9 {
		laneOK(t, c, fmt.Sprint(i), "take", nil)
	}
	var after int64
	batch := func() map[string]bool {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		started := make(chan string, 9)
		h := pauseLaneHost{c.host.(*testHost), func(ctx context.Context, _, session string) (proto.Session, bool) {
			started <- session
			<-ctx.Done()
			return proto.Session{}, false
		}}
		done := make(chan error, 1)
		go func() { done <- New(h).sweepLanes(ctx, &after) }()
		got := map[string]bool{}
		for range 8 {
			select {
			case id := <-started:
				got[id] = true
			case err := <-done:
				t.Fatalf("sweep ended early: %v", err)
			case <-time.After(15 * time.Second):
				t.Fatal("probe budget not reached")
			}
		}
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		return got
	}
	if first := batch(); first["8"] {
		t.Fatal(first)
	}
	if second := batch(); !second["8"] {
		t.Fatalf("starved final session: %v", second)
	}
}

func TestLaneStorageRejectsUnknownEventKind(t *testing.T) {
	c, _ := laneFixture(t, 1)
	ctx := t.Context()
	err := c.laneTransaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO resource_lane_events
			(lane,lease_id,kind,at,machine,session,task,wait_ms,reason,overdue_ms)
			VALUES ($1,'example','unrecognized',now(),'box','agent','test',0,'',0)`, testLane)
		return err
	})
	var dbErr *pgconn.PgError
	if !errors.As(err, &dbErr) || dbErr.Code != "23514" || dbErr.ConstraintName != "resource_lane_event_kind" {
		t.Fatalf("expected event kind constraint, got %v", err)
	}
}
