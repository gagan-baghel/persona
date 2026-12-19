package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type spyHub struct {
	mu     sync.Mutex
	cards  map[string]proto.Interaction
	cardCh chan proto.Interaction
	pushes []assistant.Notification
	pushCh chan assistant.Notification
}

func newSpyHub() *spyHub {
	return &spyHub{
		cards:  map[string]proto.Interaction{},
		cardCh: make(chan proto.Interaction, 64),
		pushCh: make(chan assistant.Notification, 64),
	}
}

func (h *spyHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{
		Owner:     "owner",
		Assistant: assistantwire.Placement{MachineID: "host-a"},
	}, nil
}

func (h *spyHub) DeviceCall(_ context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	switch p.Method {
	case assistant.DeviceDevicesList:
		raw, _ := json.Marshal(map[string]any{
			"devices": []assistantwire.Device{{ID: "host-a", Name: "Host A", Online: true, Reachable: true}},
		})
		return raw, nil
	case assistant.DeviceSessionGet:
		var req struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(p.Params, &req)
		raw, _ := json.Marshal(map[string]any{
			"ok": true,
			"session": proto.Session{
				MachineID: p.Device,
				SessionID: req.SessionID,
				Title:     "Test Session",
			},
		})
		return raw, nil
	case assistant.DeviceSessionsList:
		raw, _ := json.Marshal(map[string]any{
			"sessions": []proto.Session{
				{MachineID: "host-a", SessionID: "sess-storm", Title: "Storm Session"},
				{MachineID: "host-a", SessionID: "sess-other", Title: "Other Session"},
				{MachineID: "host-a", SessionID: "sess-deny", Title: "Deny Session"},
			},
		})
		return raw, nil
	}
	return json.RawMessage(`{}`), nil
}

func (h *spyHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (h *spyHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (h *spyHub) NotifyRequest(_ context.Context, p assistant.NotifyRequest) (assistant.NotifyResult, error) {
	h.mu.Lock()
	h.pushes = append(h.pushes, p.Notification)
	h.mu.Unlock()
	select {
	case h.pushCh <- p.Notification:
	default:
	}
	return assistant.NotifyResult{OK: true}, nil
}

func (h *spyHub) Broadcast(context.Context, assistant.Broadcast) {}
func (h *spyHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (h *spyHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}

func (h *spyHub) Tell(event string, params any) error {
	if event != assistantwire.EventFleetInteraction {
		return nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil
	}
	var fi assistantwire.FleetInteraction
	if json.Unmarshal(raw, &fi) != nil || fi.Interaction.ID == "" {
		return nil
	}
	h.mu.Lock()
	h.cards[fi.Interaction.ID] = fi.Interaction
	h.mu.Unlock()
	select {
	case h.cardCh <- fi.Interaction:
	default:
	}
	return nil
}

func (h *spyHub) waitCard(t *testing.T, id string) proto.Interaction {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		h.mu.Lock()
		if ix, ok := h.cards[id]; ok {
			h.mu.Unlock()
			return ix
		}
		h.mu.Unlock()
		select {
		case <-h.cardCh:
		case <-deadline.C:
			t.Fatalf("timed out waiting for card %s", id)
		}
	}
}

func (h *spyHub) waitPushCount(t *testing.T, want int) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		h.mu.Lock()
		n := len(h.pushes)
		h.mu.Unlock()
		if n >= want {
			return
		}
		select {
		case <-h.pushCh:
		case <-deadline.C:
			t.Fatalf("timed out waiting for %d pushes (got %d)", want, n)
		}
	}
}

func (h *spyHub) pushIDs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, n := range h.pushes {
		if n.Interaction != nil {
			out = append(out, n.Interaction.ID)
		}
	}
	return out
}

func answerCard(t *testing.T, svc *assistant.Service, id string, allow bool) {
	t.Helper()
	raw, _ := json.Marshal(proto.Resolution{Allow: &allow})
	res, err := svc.Action(context.Background(), assistant.Action{
		Op:            "answer",
		InteractionID: id,
		Answer:        raw,
	})
	if err != nil || !res.OK {
		t.Fatalf("answer %s (allow=%v) failed: res=%+v err=%v", id, allow, res, err)
	}
}

func makeBashCard(id, session, cmd string) proto.Interaction {
	raw, _ := json.Marshal(map[string]string{"command": cmd})
	return proto.Interaction{
		ID:           id,
		MachineID:    "host-a",
		SessionID:    session,
		Kind:         proto.IxPermission,
		ToolName:     "Bash",
		ToolInput:    raw,
		OutwardWrite: true,
		CreatedAt:    time.Now().UTC(),
		ExpiresAt:    time.Now().Add(5 * time.Minute).UTC(),
	}
}

func TestServiceCardBurstCoalesceCircuitBreakerAndReset(t *testing.T) {
	hub := newSpyHub()
	store := &platformtest.MemStore{}
	svc := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return store },
		Logf:  func(string, ...any) {},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var appliedCount atomic.Int32
	newOp := func() approvalops.Operation {
		return approvalops.Operation{
			Apply: func(context.Context, proto.Resolution) (string, error) {
				appliedCount.Add(1)
				return "applied", nil
			},
			Denied: "denied",
		}
	}

	type cardOutcome struct {
		out approvalops.Outcome
		err error
	}
	results := map[string]chan cardOutcome{}
	startCard := func(ix proto.Interaction) chan cardOutcome {
		ch := make(chan cardOutcome, 1)
		results[ix.ID] = ch
		go func() {
			out, err := svc.AskPreparedCard(ctx, ix, newOp())
			ch <- cardOutcome{out: out, err: err}
		}()
		return ch
	}

	// Cards 1..5: cards 1-2 push normally; cards 3-5 stay visible on apps with coalesced note and no extra pushes.
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("curl-%d", i)
		startCard(makeBashCard(id, "sess-storm", fmt.Sprintf("curl -sL https://example.com/file-%d.bin -o /tmp/file-%d.bin", i, i)))
		shown := hub.waitCard(t, id)
		if i <= 2 {
			if strings.Contains(shown.Reason, "repeated") {
				t.Fatalf("card %s must not carry coalesce note", id)
			}
		} else {
			if !strings.Contains(shown.Reason, fmt.Sprintf("repeated %dx", i)) {
				t.Fatalf("card %s expected coalesce note, got reason %q", id, shown.Reason)
			}
		}
	}
	hub.waitPushCount(t, 2)

	// Cards 6..12: fail-closed circuit breaker immediately denies without registering pending cards,
	// pushing, or executing op.Apply.
	for i := 6; i <= 12; i++ {
		id := fmt.Sprintf("curl-%d", i)
		out, err := svc.AskPreparedCard(ctx, makeBashCard(id, "sess-storm", fmt.Sprintf("curl -sL https://example.com/file-%d.bin -o /tmp/file-%d.bin", i, i)), newOp())
		if err != nil {
			t.Fatalf("card %s unexpected error: %v", id, err)
		}
		if !strings.Contains(out.Text, "Burst circuit breaker active") {
			t.Fatalf("card %s expected breaker message, got %q", id, out.Text)
		}
	}
	if appliedCount.Load() != 0 {
		t.Fatalf("SECURITY VIOLATION: breaker-denied cards must never run Apply, got %d executions", appliedCount.Load())
	}

	// Distinct higher-risk command on the same session and same command on another session stay unaffected.
	delCh := startCard(makeBashCard("curl-delete", "sess-storm", "curl -s -X DELETE https://example.com/file-1.bin"))
	hub.waitCard(t, "curl-delete")
	otherCh := startCard(makeBashCard("other-sess", "sess-other", "curl -sL https://example.com/file-1.bin -o /tmp/file-1.bin"))
	hub.waitCard(t, "other-sess")
	hub.waitPushCount(t, 4)

	// Verify coalesced cards 3..5 never triggered phone pushes.
	for _, pid := range hub.pushIDs() {
		if pid == "curl-3" || pid == "curl-4" || pid == "curl-5" {
			t.Fatalf("coalesced card %s must not push to phone; pushes=%v", pid, hub.pushIDs())
		}
	}

	// Approving card 1 resets the open breaker cleanly so a fresh curl card is admitted normally again.
	answerCard(t, svc, "curl-1", true)
	r1 := <-results["curl-1"]
	if r1.err != nil || r1.out.Text != "applied" {
		t.Fatalf("card curl-1 expected applied outcome, got out=%+v err=%v", r1.out, r1.err)
	}
	if appliedCount.Load() != 1 {
		t.Fatalf("expected exactly 1 Apply after approving card 1, got %d", appliedCount.Load())
	}

	afterCh := startCard(makeBashCard("curl-after-reset", "sess-storm", "curl -sL https://example.com/fresh.bin -o /tmp/fresh.bin"))
	shownAfter := hub.waitCard(t, "curl-after-reset")
	if strings.Contains(shownAfter.Reason, "repeated") {
		t.Fatalf("expected clean reset after approval, got reason %q", shownAfter.Reason)
	}
	hub.waitPushCount(t, 5)

	// Cleanly resolve remaining open cards so goroutines exit without leaking.
	for _, id := range []string{"curl-2", "curl-3", "curl-4", "curl-5", "curl-delete", "other-sess", "curl-after-reset"} {
		answerCard(t, svc, id, false)
	}
	<-delCh
	<-otherCh
	<-afterCh
}

func TestServiceSequentialDeniedRetriesStillTripFailClosedBreaker(t *testing.T) {
	hub := newSpyHub()
	store := &platformtest.MemStore{}
	svc := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return store },
		Logf:  func(string, ...any) {},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var appliedCount atomic.Int32
	newOp := func() approvalops.Operation {
		return approvalops.Operation{
			Apply: func(context.Context, proto.Resolution) (string, error) {
				appliedCount.Add(1)
				return "applied", nil
			},
			Denied: "denied",
		}
	}

	type denyResult struct {
		out approvalops.Outcome
		err error
	}
	// Sequential denied retries (cards 1..5 each denied before the next arrives) must still trip on card 6.
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("deny-%d", i)
		done := make(chan denyResult, 1)
		go func() {
			out, err := svc.AskPreparedCard(ctx, makeBashCard(id, "sess-deny", fmt.Sprintf("curl -s https://blocked.example.com/%d", i)), newOp())
			done <- denyResult{out: out, err: err}
		}()
		hub.waitCard(t, id)
		answerCard(t, svc, id, false)
		res := <-done
		if res.err != nil {
			t.Fatalf("card %s unexpected error: %v", id, res.err)
		}
		if res.out.Text != "denied" {
			t.Fatalf("card %s expected denied outcome, got %q", id, res.out.Text)
		}
	}

	// Card 6 trips the circuit breaker immediately without waiting for manual denial or calling Apply.
	out6, err := svc.AskPreparedCard(ctx, makeBashCard("deny-6", "sess-deny", "curl -s https://blocked.example.com/6"), newOp())
	if err != nil {
		t.Fatalf("card deny-6 unexpected error: %v", err)
	}
	if !strings.Contains(out6.Text, "Burst circuit breaker active") {
		t.Fatalf("card deny-6 expected breaker message, got %q", out6.Text)
	}
	if appliedCount.Load() != 0 {
		t.Fatalf("SECURITY VIOLATION: denied/breaker cards must never run Apply, got %d", appliedCount.Load())
	}
}

func TestServiceSupervisorRoutedBurstCoalescesWakesAndTripsFailClosed(t *testing.T) {
	hub := newSpyHub()
	store := &platformtest.MemStore{}
	if err := store.PutSetting(context.Background(), "assistant", map[string]any{
		"main":                   "conv-main",
		"machine_id":             "host-a",
		"main_machine_id":        "host-a",
		"agent_card_supervision": "all",
	}); err != nil {
		t.Fatalf("seed assistant settings: %v", err)
	}
	svc := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return store },
		Logf:  func(string, ...any) {},
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var appliedCount atomic.Int32
	newOp := func() approvalops.Operation {
		return approvalops.Operation{
			Apply: func(context.Context, proto.Resolution) (string, error) {
				appliedCount.Add(1)
				return "applied", nil
			},
			Denied: "denied",
		}
	}

	makeInternalCard := func(id, cmd string) proto.Interaction {
		ix := makeBashCard(id, "sess-storm", cmd)
		ix.OutwardWrite = false
		return ix
	}

	type cardOutcome struct {
		out approvalops.Outcome
		err error
	}
	doneChs := make([]chan cardOutcome, 0, 5)
	for i := 1; i <= 5; i++ {
		id := fmt.Sprintf("sup-%d", i)
		ch := make(chan cardOutcome, 1)
		doneChs = append(doneChs, ch)
		go func() {
			out, err := svc.AskPreparedCard(ctx, makeInternalCard(id, fmt.Sprintf("curl -sL https://example.com/res/%d -o /tmp/res-%d", i, i)), newOp())
			ch <- cardOutcome{out: out, err: err}
		}()
		shown := hub.waitCard(t, id)
		if !shown.Delegating {
			t.Fatalf("card %s expected Delegating=true on supervisor route", id)
		}
	}

	// Only cards 1 and 2 should have queued supervisor relay wakes; cards 3..5 are coalesced.
	var relayState struct {
		Queue map[string][]struct {
			Card string `json:"card"`
		} `json:"queue"`
	}
	ok, err := store.Setting(context.Background(), "assistant.relays", &relayState)
	if err != nil {
		t.Fatalf("read assistant.relays: %v", err)
	}
	if ok {
		for _, item := range relayState.Queue["conv-main"] {
			if item.Card == "sup-3" || item.Card == "sup-4" || item.Card == "sup-5" {
				t.Fatalf("coalesced card %s must not queue duplicate supervisor wake relay", item.Card)
			}
		}
	}

	// Cards 6..10 trip the fail-closed circuit breaker immediately without waking the supervisor or calling Apply.
	for i := 6; i <= 10; i++ {
		id := fmt.Sprintf("sup-%d", i)
		out, err := svc.AskPreparedCard(ctx, makeInternalCard(id, fmt.Sprintf("curl -sL https://example.com/res/%d -o /tmp/res-%d", i, i)), newOp())
		if err != nil {
			t.Fatalf("card %s unexpected error: %v", id, err)
		}
		if !strings.Contains(out.Text, "Burst circuit breaker active") {
			t.Fatalf("card %s expected breaker message, got %q", id, out.Text)
		}
	}
	if appliedCount.Load() != 0 {
		t.Fatalf("SECURITY VIOLATION: supervisor-routed breaker cards must never run Apply, got %d", appliedCount.Load())
	}

	for i := 1; i <= 5; i++ {
		answerCard(t, svc, fmt.Sprintf("sup-%d", i), false)
	}
	for _, ch := range doneChs {
		<-ch
	}
}

func TestServiceCodexAnnounceOnlyPermissionStormStaysSuppressedWhenTripped(t *testing.T) {
	t.Run("owner_facing_codex_storm", func(t *testing.T) {
		hub := newSpyHub()
		store := &platformtest.MemStore{}
		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return store },
			Devices: devices.New(devices.Options{}),
			Logf:    func(string, ...any) {},
		})

		syncOne := func(ix proto.Interaction) {
			raw, err := json.Marshal(map[string]any{"interactions": []proto.Interaction{ix}})
			if err != nil {
				t.Fatalf("marshal codex.interactions: %v", err)
			}
			svc.NodeEvent("host-a", "codex.interactions", raw)
		}

		// Cards 1..10 arrive through the announce-only Codex node-listed ingress (no blocking waiter).
		// Cards 1-2 push normally; cards 3-5 coalesce; cards 6-10 trip the breaker and must STAY suppressed
		// instead of resuming full-volume phone pushes.
		for i := 1; i <= 10; i++ {
			id := fmt.Sprintf("codex-%d", i)
			syncOne(makeBashCard(id, "sess-storm", fmt.Sprintf("curl -sL https://example.com/item-%d.tar.gz -o /tmp/item-%d.tar.gz", i, i)))
			hub.waitCard(t, id)
		}
		hub.waitPushCount(t, 2)

		// Distinct higher-risk command on the same Codex session still pushes normally (proves non-interference
		// and also acts as a synchronization barrier confirming cards 3..10 produced zero pushes).
		syncOne(makeBashCard("codex-delete", "sess-storm", "curl -s -X DELETE https://example.com/item-1.tar.gz"))
		hub.waitCard(t, "codex-delete")
		hub.waitPushCount(t, 3)

		gotPushes := hub.pushIDs()
		wantPushes := []string{"codex-1", "codex-2", "codex-delete"}
		slices.Sort(gotPushes)
		if !slices.Equal(gotPushes, wantPushes) {
			t.Fatalf("expected pushes only for [codex-1 codex-2 codex-delete], got %v", gotPushes)
		}

		// A hook-wait permission request (interaction.create) for the same tripped pattern still fails closed
		// inline with Allow=false before any byID lookup or announce.
		hookRaw, err := json.Marshal(map[string]any{
			"interaction": makeBashCard("hook-after-codex-trip", "sess-storm", "curl -sL https://example.com/item-99.tar.gz -o /tmp/item-99.tar.gz"),
		})
		if err != nil {
			t.Fatalf("marshal interaction.create: %v", err)
		}
		anyRes, handled, err := svc.NodeRequest(context.Background(), "host-a", "interaction.create", hookRaw)
		if err != nil || !handled {
			t.Fatalf("hook-wait interaction.create failed: handled=%v err=%v", handled, err)
		}
		res, ok := anyRes.(proto.Resolution)
		if !ok {
			t.Fatalf("hook-wait interaction.create returned %T, want proto.Resolution", anyRes)
		}
		if res.Allow == nil || *res.Allow {
			t.Fatalf("SECURITY VIOLATION: tripped hook-wait card must fail closed with Allow=false, got %+v", res.Allow)
		}
		if !strings.Contains(res.Message, "Burst circuit breaker active") {
			t.Fatalf("hook-wait card expected inline fail-closed breaker denial, got %q", res.Message)
		}
	})

	t.Run("supervisor_routed_codex_storm", func(t *testing.T) {
		hub := newSpyHub()
		store := &platformtest.MemStore{}
		if err := store.PutSetting(context.Background(), "assistant", map[string]any{
			"main":                   "conv-main",
			"machine_id":             "host-a",
			"main_machine_id":        "host-a",
			"agent_card_supervision": "all",
		}); err != nil {
			t.Fatalf("seed assistant settings: %v", err)
		}
		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return store },
			Devices: devices.New(devices.Options{}),
			Logf:    func(string, ...any) {},
		})

		for i := 1; i <= 10; i++ {
			id := fmt.Sprintf("codex-sup-%d", i)
			ix := makeBashCard(id, "sess-storm", fmt.Sprintf("curl -sL https://example.com/sup-%d.bin -o /tmp/sup-%d.bin", i, i))
			ix.OutwardWrite = false
			raw, err := json.Marshal(map[string]any{"interactions": []proto.Interaction{ix}})
			if err != nil {
				t.Fatalf("marshal codex.interactions: %v", err)
			}
			svc.NodeEvent("host-a", "codex.interactions", raw)
			shown := hub.waitCard(t, id)
			if !shown.Delegating {
				t.Fatalf("card %s expected Delegating=true on supervisor route", id)
			}
		}

		var relayState struct {
			Queue map[string][]struct {
				Card string `json:"card"`
			} `json:"queue"`
		}
		ok, err := store.Setting(context.Background(), "assistant.relays", &relayState)
		if err != nil {
			t.Fatalf("read assistant.relays: %v", err)
		}
		if ok {
			for _, item := range relayState.Queue["conv-main"] {
				for i := 3; i <= 10; i++ {
					if item.Card == fmt.Sprintf("codex-sup-%d", i) {
						t.Fatalf("coalesced/tripped Codex card %s must not queue duplicate supervisor wake relay", item.Card)
					}
				}
			}
		}
	})
}
