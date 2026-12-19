package sharedresources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

// The queue's tests run on a database of each test's own (they need Postgres and skip without one) and on a Host over
// platformtest's fake base: the root's Service, fake hub and fake devices stay in the root.

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

var migratedTemplates = struct {
	sync.Mutex
	dbs map[db.Sets]string
}{dbs: map[db.Sets]string{}}

// newMigratedDatabase is a database of its own next to the test's with sets' migrations applied, a copy of a template
// migrated once per test binary, handed back when the test ends (dbtest.Return), as the root's kit makes them.
func newMigratedDatabase(t testing.TB, sets db.Sets) string {
	t.Helper()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	migratedTemplates.Lock()
	tpl, ok := migratedTemplates.dbs[sets]
	if !ok {
		url, err := dbtest.Template(ctx, base)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d, err := db.Open(ctx, url, sets)
		if err != nil {
			migratedTemplates.Unlock()
			t.Fatal(err)
		}
		d.Close()
		tpl = db.DatabaseName(url)
		migratedTemplates.dbs[sets] = tpl
	}
	migratedTemplates.Unlock()
	url, err := dbtest.Copy(ctx, base, tpl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := dbtest.Return(dbtest.ForTest(ctx, t.Name()), base, url); err != nil {
			t.Logf("return test database: %v", err)
		}
	})
	return url
}

// testHost is the queue's Host in these tests: platformtest's fake base (its store, events and routes), the machine
// ids as they are, and the nodes a test sets (nil: no fleet, as a Service without devices).
type testHost struct {
	*platformtest.FakeBase
	nodes Nodes
}

func (h *testHost) LaneSession(ctx context.Context, machine, session string) (proto.Session, bool) {
	row, _ := h.Session(ctx, machine, session)
	return row, false
}
func (h *testHost) Nodes() Nodes { return h.nodes }

func newTestHost(t *testing.T, st platform.Store) *testHost {
	h := &testHost{FakeBase: platformtest.NewBase(t)}
	h.SetStore(st)
	return h
}

func resourceFixture(t *testing.T) (*Component, *db.DB, rq.Definition) {
	t.Helper()
	database, err := db.Open(t.Context(), newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	s := New(newTestHost(t, database))
	d := rq.Definition{ID: "ci.example", Capacity: 3, Mirror: rq.Mirror{Machine: "computer-a", Target: "runner.example.com"}}
	if err := database.PutSetting(t.Context(), resourceDefinitionsKey, []rq.Definition{d}); err != nil {
		t.Fatal(err)
	}
	return s, database, d
}
func TestResourceConcurrentAdmissionAndRestart(t *testing.T) {
	s, st, d := resourceFixture(t)
	ctx := t.Context()
	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, err := s.resourceRows(ctx, d, func(rows *[]rq.Lease, seq int64) (rq.Reply, error) {
				return rq.Acquire(rows, rq.Request{Resource: d.ID, Project: "example", Commit: fmt.Sprintf("%040x", i+1), Holder: rq.Holder{Machine: "computer-a", Session: fmt.Sprint(i)}}, time.Now(), fmt.Sprint(i), seq)
			})
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	restarted := New(newTestHost(t, st))
	status, err := restarted.resourceStatus(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	granted, queued := 0, 0
	for _, l := range status[0].Leases {
		if l.State == "granted" {
			granted++
		}
		if l.State == "queued" {
			queued++
		}
	}
	if granted != 3 || queued != 47 {
		t.Fatalf("after restart granted=%d queued=%d", granted, queued)
	}
}
func TestResourceNewJoinedCachedAndMirrorUnavailable(t *testing.T) {
	s, st, d := resourceFixture(t)
	ctx := t.Context()
	in := rq.Request{Action: "acquire", Resource: d.ID, Project: "example", Commit: strings.Repeat("a", 40), Groups: []string{"web"}, Holder: rq.Holder{Machine: "computer-a", Session: "one"}}
	first, err := s.resourceRequest(ctx, in)
	if err != nil || first.Status != "granted" {
		t.Fatalf("first: %+v %v", first, err)
	}
	in.Holder.Session = "two"
	joined, err := s.resourceRequest(ctx, in)
	if err != nil || joined.Status != "joined" || joined.Lease.ID != first.Lease.ID {
		t.Fatalf("joined: %+v %v", joined, err)
	}
	_, err = s.resourceRequest(ctx, rq.Request{Action: "release", Resource: d.ID, ID: first.Lease.ID, Token: first.Lease.Token, Holder: first.Lease.Holder, Outcome: &rq.Outcome{Exit: 0, Run: "example-run"}})
	if err != nil {
		t.Fatal(err)
	}
	cached, err := s.resourceRequest(ctx, in)
	if err != nil || cached.Status != "cached" {
		t.Fatalf("cached: %+v %v", cached, err)
	}
	previous := rq.Snapshot{ObservedAt: time.Now().Add(-time.Minute), Queue: &rq.Queue{V: 1, Slots: 3, Running: []rq.Job{}, Waiting: []rq.Job{}}, Unknown: false}
	if err := st.PutSetting(ctx, resourceMirrorKey(d.ID), previous); err != nil {
		t.Fatal(err)
	}
	s.resourceRefresh(context.Background())
	snap := s.Mirror(ctx, d.ID)
	if !snap.Unknown || snap.Queue == nil || !snap.ObservedAt.Equal(previous.ObservedAt) {
		t.Fatalf("stale snapshot lost: %+v", snap)
	}
}

func TestResourceExternalTicketsJoinAndOccupyCapacity(t *testing.T) {
	s, st, d := resourceFixture(t)
	ctx := t.Context()
	commit := strings.Repeat("b", 40)
	snap := rq.Snapshot{ObservedAt: time.Now().UTC(), Queue: &rq.Queue{V: 1, Slots: 3, Running: []rq.Job{{Ticket: "external-one", Slot: 1, Project: "example", Commit: commit, Groups: []string{"web"}}}, Waiting: []rq.Job{}}}
	if err := st.PutSetting(ctx, resourceMirrorKey(d.ID), snap); err != nil {
		t.Fatal(err)
	}
	joined, err := s.resourceRequest(ctx, rq.Request{Action: "acquire", Resource: d.ID, Project: "example", Commit: commit, Groups: []string{"web"}, Holder: rq.Holder{Machine: "computer-a", Session: "one"}})
	if err != nil || joined.Status != "joined" || !joined.Lease.External {
		t.Fatalf("external join: %+v %v", joined, err)
	}
	list, err := s.resourceStatus(ctx, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list[0].Leases) != 1 || list[0].Leases[0].State != "granted" {
		t.Fatal(list)
	}
}

func TestResourceFencingTokensFollowGrantOrderUnderPriority(t *testing.T) {
	s, _, d := resourceFixture(t)
	d.Capacity = 1
	ctx := t.Context()
	now := time.Now()
	_, rows, err := s.resourceRows(ctx, d, func(rows *[]rq.Lease, seq int64) (rq.Reply, error) {
		normal, err := rq.Acquire(rows, rq.Request{Resource: d.ID, Project: "example", Commit: strings.Repeat("a", 40), Holder: rq.Holder{Machine: "computer-a", Session: "normal"}}, now, "normal", seq)
		if err != nil {
			return rq.Reply{}, err
		}
		_ = normal
		_, err = rq.Acquire(rows, rq.Request{Resource: d.ID, Project: "example", Commit: strings.Repeat("b", 40), Priority: 1, Holder: rq.Holder{Machine: "computer-a", Session: "urgent"}}, now, "urgent", seq+1)
		return rq.Reply{}, err
	})
	if err != nil {
		t.Fatal(err)
	}
	var urgent rq.Lease
	for _, l := range rows {
		if l.ID == "urgent" {
			urgent = l
		}
	}
	if urgent.State != "granted" {
		t.Fatal(rows)
	}
	_, rows, err = s.resourceRows(ctx, d, func(rows *[]rq.Lease, _ int64) (rq.Reply, error) {
		return rq.Mutate(*rows, rq.Request{Action: "release", ID: urgent.ID, Token: urgent.Token, Holder: urgent.Holder, Outcome: &rq.Outcome{Exit: 1, Run: "example-run"}}, time.Now())
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range rows {
		if l.ID == "normal" && (l.State != "granted" || l.Token <= urgent.Token) {
			t.Fatalf("later grant token=%d, prior=%d, state=%s", l.Token, urgent.Token, l.State)
		}
	}
}

func TestResourceUnchangedStatusDoesNotRewriteLeases(t *testing.T) {
	s, st, d := resourceFixture(t)
	ctx := t.Context()
	first, err := s.resourceRequest(ctx, rq.Request{Action: "acquire", Resource: d.ID, Project: "example", Commit: strings.Repeat("a", 40), Holder: rq.Holder{Machine: "computer-a", Session: "one"}})
	if err != nil {
		t.Fatal(err)
	}
	var before, after string
	if err := st.QueryRow(ctx, `SELECT xmin::text FROM resource_leases WHERE id=$1`, first.Lease.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if _, err := s.resourceStatus(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.QueryRow(ctx, `SELECT xmin::text FROM resource_leases WHERE id=$1`, first.Lease.ID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("unchanged status polling created another lease row version")
	}
}

func TestResourceUnknownMirrorDoesNotReserveStaleExternalSlotsForever(t *testing.T) {
	s, st, d := resourceFixture(t)
	ctx := t.Context()
	snapshot := rq.Snapshot{Unknown: true, ObservedAt: time.Now().Add(-2 * time.Minute), Queue: &rq.Queue{V: 1, Slots: 3, Running: []rq.Job{{Slot: 1}, {Slot: 2}, {Slot: 3}}, Waiting: []rq.Job{}}}
	if err := st.PutSetting(ctx, resourceMirrorKey(d.ID), snapshot); err != nil {
		t.Fatal(err)
	}
	first, err := s.resourceRequest(ctx, rq.Request{Action: "acquire", Resource: d.ID, Project: "example", Commit: strings.Repeat("a", 40), Holder: rq.Holder{Machine: "computer-a", Session: "one"}})
	if err != nil || first.Status != "granted" {
		t.Fatalf("stale occupancy blocked the external runner fallback: %+v %v", first, err)
	}
	retained := s.Mirror(ctx, d.ID)
	if !retained.Unknown || len(retained.Queue.Running) != 3 {
		t.Fatal("display history was lost during degraded admission")
	}
}

// resourceResultDevices answers the queue's node calls: the external runner's queue and a run's result.
type resourceResultDevices struct {
	queue  rq.Snapshot
	result *rq.Outcome
}

func (d *resourceResultDevices) CallNode(_ context.Context, _, method string, _ json.RawMessage) (json.RawMessage, error) {
	if method == "resource.queue" {
		return json.Marshal(d.queue)
	}
	if method == "resource.result" {
		return json.Marshal(d.result)
	}
	return nil, fmt.Errorf("unexpected node method %s", method)
}

func TestResourceExternalReconciliationWaitsForTheSameRun(t *testing.T) {
	s, st, d := resourceFixture(t)
	ctx := t.Context()
	queue := &rq.Queue{V: 1, Slots: 3, Running: []rq.Job{{Run: "current-run", Slot: 1, Project: "example", Commit: strings.Repeat("b", 40), Groups: []string{"web"}}}, Waiting: []rq.Job{}}
	if err := st.PutSetting(ctx, resourceMirrorKey(d.ID), rq.Snapshot{ObservedAt: time.Now().UTC(), Queue: queue}); err != nil {
		t.Fatal(err)
	}
	holder := rq.Holder{Machine: "computer-a", Session: "joining-session"}
	joined, err := s.resourceRequest(ctx, rq.Request{Action: "acquire", Resource: d.ID, Project: "example", Commit: strings.Repeat("b", 40), Groups: []string{"web"}, Holder: holder})
	if err != nil || joined.Status != "joined" {
		t.Fatalf("join: %+v %v", joined, err)
	}
	queue.Running = []rq.Job{}
	devs := &resourceResultDevices{queue: rq.Snapshot{ObservedAt: time.Now().UTC(), Queue: queue}}
	s.host.(*testHost).nodes = devs
	for _, outcome := range []*rq.Outcome{nil, {Run: "previous-run", Exit: 0, FinishedAt: time.Now().UTC()}, {Run: "current-run", Exit: 7, FinishedAt: time.Now().UTC()}} {
		devs.result = outcome
		s.resourceRefresh(ctx)
		reply, err := s.resourceRequest(ctx, rq.Request{Action: "get", Resource: d.ID, ID: joined.Lease.ID, Holder: holder})
		if err != nil {
			t.Fatal(err)
		}
		if outcome == nil || outcome.Run == "previous-run" {
			if reply.Status != "granted" || reply.Lease.Outcome != nil {
				t.Fatalf("settled from a missing or unrelated result: %+v", reply)
			}
		} else if reply.Status != "released" || reply.Lease.Outcome.Run != "current-run" || reply.Lease.Outcome.Exit != 7 {
			t.Fatalf("current run was not settled: %+v", reply)
		}
	}
}

// The refresh tells the apps the resources through the Host's Event (hub's TestBroadcastTypes reads the "resources"
// type at that send).
func TestResourceRefreshTellsTheApps(t *testing.T) {
	s, _, d := resourceFixture(t)
	s.resourceRefresh(t.Context())
	events := s.host.(*testHost).Events()
	if len(events) != 1 || events[0]["type"] != "resources" {
		t.Fatalf("events: %+v", events)
	}
	if list, ok := events[0]["resources"].([]rq.Status); !ok || len(list) != 1 || list[0].Definition.ID != d.ID {
		t.Fatalf("resources: %+v", events[0]["resources"])
	}
}

// The routes are served through the Host's Handle: the list (and the resource_status tool) answer [] when no resource
// is defined, and only a full device changes anything.
func TestResourceRoutes(t *testing.T) {
	st := &platformtest.MemStore{}
	h := newTestHost(t, st)
	c := New(h)
	c.Routes()
	patterns := []string{"POST /api/v1/resources/{action}", "GET /api/v1/resources", "PUT /api/v1/resources"}
	if got := h.Patterns(); !slices.Equal(got, patterns) {
		t.Fatalf("patterns: %v", got)
	}
	mux := http.NewServeMux()
	for _, p := range patterns {
		mux.Handle(p, h.Route(p))
	}
	call := func(method, path, role, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(assistantwire.RoleHeader, role)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/api/v1/resources", "answer", ""); w.Code != http.StatusOK || w.Body.String() != `{"resources":[]}`+"\n" {
		t.Fatalf("empty list: %d %s", w.Code, w.Body)
	}
	if res := c.Tool(t.Context(), "computer-a", "one", "resource_status", json.RawMessage(`{}`)); res.IsError || len(res.Content) != 1 || res.Content[0].Text != `{"resources":[]}` {
		t.Fatalf("empty status tool: %+v", res)
	}
	valid := `{"resources":[{"id":"ci.example","capacity":3,"mirror":{"machine":"computer-a","target":"runner.example.com"}}]}`
	for _, tc := range []struct {
		method, path, role, body string
		want                     int
	}{
		{"POST", "/api/v1/resources/acquire", "answer", `{}`, http.StatusForbidden},
		{"POST", "/api/v1/resources/steal", "full", `{}`, http.StatusBadRequest},
		{"PUT", "/api/v1/resources", "answer", valid, http.StatusForbidden},
		{"PUT", "/api/v1/resources", "full", `{"resources":[{"id":"ci.example","capacity":0}]}`, http.StatusBadRequest},
		{"PUT", "/api/v1/resources", "full", valid, http.StatusOK},
	} {
		if w := call(tc.method, tc.path, tc.role, tc.body); w.Code != tc.want {
			t.Fatalf("%s %s as %s: %d %s, want %d", tc.method, tc.path, tc.role, w.Code, w.Body, tc.want)
		}
	}
	var saved []rq.Definition
	if ok, err := st.Setting(t.Context(), resourceDefinitionsKey, &saved); !ok || err != nil || len(saved) != 1 || saved[0].ID != "ci.example" {
		t.Fatalf("saved definitions: %+v %t %v", saved, ok, err)
	}
	h.SetStore(nil)
	if w := call("PUT", "/api/v1/resources", "full", valid); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("without a database: %d %s", w.Code, w.Body)
	}
}
