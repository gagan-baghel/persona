package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type cancelInterruptHub struct {
	*cleanupTestHub
	mu              sync.Mutex
	interrupts      []string
	stops           []string
	shownCards      map[string]proto.Interaction
	resolvedCardIDs map[string]bool
}

type cancelInterruptDevices struct {
	*devices.Devices
	hub *cancelInterruptHub
}

func (d *cancelInterruptDevices) Has(id string) bool         { return id == "box" || id == "server" }
func (d *cancelInterruptDevices) Canonical(id string) string { return id }
func (d *cancelInterruptDevices) Summary(id string) (devices.Summary, bool) {
	if !d.Has(id) {
		return devices.Summary{}, false
	}
	return devices.Summary{ID: id, Name: id, Online: true, Reachable: true}, true
}
func (d *cancelInterruptDevices) List() []devices.Summary {
	return []devices.Summary{
		{ID: "server", Name: "server", Online: true, Reachable: true},
		{ID: "box", Name: "box", Online: true, Reachable: true},
	}
}
func (d *cancelInterruptDevices) ConnectedNodeIDs() []string { return []string{"server", "box"} }
func (d *cancelInterruptDevices) Shown(id string) (devices.Shown, bool) {
	return devices.Shown{Listed: d.Has(id)}, d.Has(id)
}
func (d *cancelInterruptDevices) Sessions(id string) ([]proto.Session, bool) {
	if !d.Has(id) {
		return nil, false
	}
	d.hub.resumeFakeHub.mu.Lock()
	defer d.hub.resumeFakeHub.mu.Unlock()
	return append([]proto.Session(nil), d.hub.resumeFakeHub.sessions[id]...), true
}
func (d *cancelInterruptDevices) Session(id, sid string) (proto.Session, bool) {
	list, ok := d.Sessions(id)
	if !ok {
		return proto.Session{}, false
	}
	for _, s := range list {
		if s.SessionID == sid {
			return s, true
		}
	}
	return proto.Session{}, false
}

func newCancelInterruptService(t *testing.T) (*assistant.Service, *cancelInterruptHub) {
	t.Helper()
	return newCancelInterruptServiceWithStore(t, nil)
}

func newCancelInterruptServiceWithStore(t *testing.T, store assistant.Store) (*assistant.Service, *cancelInterruptHub) {
	t.Helper()
	h := &cancelInterruptHub{
		cleanupTestHub:  &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")},
		shownCards:      map[string]proto.Interaction{},
		resolvedCardIDs: map[string]bool{},
	}
	h.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
	)
	devs := &cancelInterruptDevices{Devices: devices.New(devices.Options{}), hub: h}
	opts := assistant.Options{Hub: h, Devices: devs, Logf: func(string, ...any) {}}
	if store != nil {
		opts.Store = func() assistant.Store { return store }
	}
	s := assistant.New(opts)
	t.Cleanup(s.Close)
	requireCleanupHTTP(t, s, http.MethodPut, "/api/v1/assistant", map[string]string{"machine_id": "server", "main": "conv1"})
	return s, h
}

func (h *cancelInterruptHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	switch p.Method {
	case "session.interrupt":
		var in struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(p.Params, &in)
		h.mu.Lock()
		h.interrupts = append(h.interrupts, p.Device+"/"+in.SessionID)
		h.mu.Unlock()
		return json.RawMessage(`{"ok":true,"settled":true}`), nil
	case "session.stop", "session.close", "session.archive":
		var in struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(p.Params, &in)
		h.mu.Lock()
		h.stops = append(h.stops, p.Method+":"+p.Device+"/"+in.SessionID)
		h.mu.Unlock()
		return h.cleanupTestHub.DeviceCall(ctx, p)
	}
	return h.cleanupTestHub.DeviceCall(ctx, p)
}

func (h *cancelInterruptHub) Tell(event string, params any) error {
	switch event {
	case assistantwire.EventFleetInteraction:
		if fi, ok := params.(assistantwire.FleetInteraction); ok {
			h.mu.Lock()
			h.shownCards[fi.Interaction.ID] = fi.Interaction
			h.mu.Unlock()
		}
	case assistantwire.EventFleetResolved:
		if fr, ok := params.(assistantwire.FleetResolved); ok {
			h.mu.Lock()
			h.resolvedCardIDs[string(fr.ID)] = true
			h.mu.Unlock()
		}
	}
	return h.cleanupTestHub.Tell(event, params)
}

func (h *cancelInterruptHub) interrupted() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.interrupts...)
}

func (h *cancelInterruptHub) stopped() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.stops...)
}

func (h *cancelInterruptHub) hasShownCard(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.shownCards[id]
	return ok
}

func raiseWorkerPermissionCard(t *testing.T, s *assistant.Service, machine, sessionID, cardID string) <-chan proto.Resolution {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	out := make(chan proto.Resolution, 1)
	done := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		<-done
	})
	raw, _ := json.Marshal(map[string]any{
		"interaction": proto.Interaction{
			ID: cardID, MachineID: machine, SessionID: sessionID,
			Kind: proto.IxPermission, ToolName: "Bash", Summary: "Run build command",
			CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
	})
	go func() {
		defer close(done)
		resAny, _, err := s.NodeRequest(ctx, machine, "interaction.create", raw)
		if err == nil && resAny != nil {
			if b, merr := json.Marshal(resAny); merr == nil {
				var r proto.Resolution
				if json.Unmarshal(b, &r) == nil {
					out <- r
				}
			}
		}
	}()
	return out
}

func startTrackedTaskOnBox(t *testing.T, s *assistant.Service, h *cancelInterruptHub, title string) (todoID, sessionID string) {
	t.Helper()
	startsBefore := h.cleanupStarts()
	out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title":     title,
		"goal":      "Investigate and verify",
		"role":      "worker",
		"machine":   "box",
		"cwd":       "/code/app",
		"workspace": "none",
		"why":       "box has the repository",
		"prompt":    "Run checks and report back.",
		"done_when": []string{"Report findings"},
	}}})
	if err != nil {
		t.Fatalf("task_plan(%s) failed: %v (%s)", title, err, out)
	}
	waitWorkspaceCond(t, "worker started for "+title, func() bool {
		if h.cleanupStarts() <= startsBefore {
			return false
		}
		code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
		if code != http.StatusOK {
			return false
		}
		var resp struct {
			Todos []struct {
				ID     string `json:"id"`
				Title  string `json:"title"`
				Agents []struct {
					SessionID string `json:"session_id"`
				} `json:"agents"`
			} `json:"todos"`
		}
		if json.Unmarshal(body, &resp) != nil {
			return false
		}
		for _, td := range resp.Todos {
			if td.Title == title && len(td.Agents) == 1 && td.Agents[0].SessionID != "" {
				todoID = td.ID
				sessionID = td.Agents[0].SessionID
				return true
			}
		}
		return false
	})
	return todoID, sessionID
}

func TestTaskReviewCancelInterruptsExclusiveWorkerAndSettlesPendingApproval(t *testing.T) {
	s, h := newCancelInterruptService(t)
	todoID, sid := startTrackedTaskOnBox(t, s, h, "Cancelled exclusive worker task")

	// Mark the exclusive worker actively working.
	h.setSessions("box", proto.Session{
		SessionID: sid, MachineID: "box", Status: proto.StatusWorking, Cwd: "/code/app",
	})

	// Raise a pending supervision permission card for this worker before cancellation.
	cardRes := raiseWorkerPermissionCard(t, s, "box", sid, "ix_cancel_pending_1")
	waitWorkspaceCond(t, "pending permission card routed", func() bool {
		return h.hasShownCard("ix_cancel_pending_1")
	})

	// Supervisor cancels the running task.
	out, err := runToolJSON(t, s, "conv1", "task_review", map[string]any{
		"todo_id": todoID,
		"verdict": "cancelled",
		"note":    "No longer needed after pivot",
	})
	if err != nil || !strings.Contains(out, "cancelled and closed") {
		t.Fatalf("task_review(cancelled) = %q, %v", out, err)
	}

	// 1) Pending supervision permission card is automatically rejected with a clear cancellation reason.
	select {
	case r := <-cardRes:
		if r.Allow == nil || *r.Allow {
			t.Fatalf("pending permission card was not denied: %+v", r)
		}
		if r.AnsweredBy != proto.AnsweredByAssistant {
			t.Fatalf("expected AnsweredBy=%q, got %q", proto.AnsweredByAssistant, r.AnsweredBy)
		}
		if !strings.Contains(r.Reason, todoID) || !strings.Contains(r.Reason, "No longer needed after pivot") {
			t.Fatalf("expected cancellation reason to name todo and note, got %q", r.Reason)
		}
		if r.Remembered {
			t.Fatalf("cancellation denial must not be remembered: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pending permission card to be settled on cancel")
	}

	// 2) Active exclusive worker receives a best-effort soft interrupt.
	if got := h.interrupted(); !slices.Equal(got, []string{"box/" + sid}) {
		t.Fatalf("interrupted = %v, want [box/%s]", got, sid)
	}

	// 3) #6819: cancelling the task must NOT force close, stop, or archive the Agent conversation.
	if stops := h.stopped(); len(stops) != 0 {
		t.Fatalf("cancelled task unexpectedly closed/archived conversation (#6819): %v", stops)
	}

	// 4) A late in-flight permission card emitted immediately after cancellation is auto-rejected
	//    instead of routing back to the supervisor on the custody chain.
	lateRes := raiseWorkerPermissionCard(t, s, "box", sid, "ix_cancel_late_2")
	select {
	case r := <-lateRes:
		if r.Allow == nil || *r.Allow || !strings.Contains(r.Reason, todoID) {
			t.Fatalf("late post-cancel permission card was not auto-rejected cleanly: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for late post-cancel permission card to be auto-rejected")
	}

	// 5) #6819: once the owner sends a message in the kept-usable conversation, subsequent permission
	//    cards are no longer auto-rejected.
	s.UserSpoke(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: sid})
	reusedRes := raiseWorkerPermissionCard(t, s, "box", sid, "ix_cancel_reused_3")
	waitWorkspaceCond(t, "reused conversation card stays pending", func() bool {
		return h.hasShownCard("ix_cancel_reused_3")
	})
	select {
	case r := <-reusedRes:
		t.Fatalf("reused conversation permission card was unexpectedly auto-rejected after UserSpoke (#6819): %+v", r)
	default:
	}
}

type cancelReviewStore struct {
	*larkGrantStore
}

func (s *cancelReviewStore) ReviewTodo(_ context.Context, id, reason string, accepted bool, at time.Time, ledger *db.TodoSupervisionRow, _ *db.FeedRow, _ db.TodoReviewGuard, guard func() error) (*db.TodoRow, bool, error) {
	if guard != nil {
		if err := guard(); err != nil {
			return nil, false, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.todos[id]
	if !ok {
		return nil, false, nil
	}
	row.DoneAt, row.DoneBy, row.DoneReason, row.UpdatedAt = &at, db.DoneByReview, reason, at
	if !accepted {
		row.DoneBy = db.DoneByCancelled
	}
	s.todos[id] = row
	if ledger != nil {
		s.sups[id] = *ledger
	}
	cp := row
	return &cp, true, nil
}

func TestTaskReviewCancelSkipsSharedAndProtectedSessions(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	st := &cancelReviewStore{larkGrantStore: newLarkGrantStore()}
	for _, id := range []string{"todo_cancel_a", "todo_open_b"} {
		if err := st.CreateTodo(ctx, db.TodoRow{
			ID: id, Title: id, Origin: "conv1", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		if err := st.PutTodoSupervision(ctx, db.TodoSupervisionRow{
			TodoID: id, Supervisor: "conv1", DoneWhen: []string{"Report findings"}, Reviews: json.RawMessage(`[]`), UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Bind the same working agent ("shared-worker") to BOTH open tasks, plus bind main ("conv1") and an idle worker
	// to todo_cancel_a so we verify none of shared, protected, or idle sessions are interrupted.
	if _, err := st.LinkTodoAgentWithSource(ctx, "todo_cancel_a", "box", "shared-worker", "Shared worker", "/code/app", "claude", "", "", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkTodoAgentWithSource(ctx, "todo_cancel_a", "server", "conv1", "Main chat", "/home/server/.persona/assistant", "claude", "", "", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkTodoAgentWithSource(ctx, "todo_cancel_a", "box", "idle-worker", "Idle worker", "/code/app", "claude", "", "", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkTodoAgentWithSource(ctx, "todo_open_b", "box", "shared-worker", "Shared worker", "/code/app", "claude", "", "", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LinkTodoAgentWithSource(ctx, "todo_open_b", "box", "open-b-worker", "Open B worker", "/code/app", "claude", "", "", "", now); err != nil {
		t.Fatal(err)
	}

	s, h := newCancelInterruptServiceWithStore(t, st)
	h.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusWorking, Cwd: "/home/server/.persona/assistant"},
	)
	h.setSessions("box",
		proto.Session{SessionID: "shared-worker", MachineID: "box", Status: proto.StatusWorking, Cwd: "/code/app"},
		proto.Session{SessionID: "idle-worker", MachineID: "box", Status: proto.StatusIdle, Cwd: "/code/app"},
		proto.Session{SessionID: "open-b-worker", MachineID: "box", Status: proto.StatusWorking, Cwd: "/code/app"},
	)

	// Raise a permission card routed to still-open task B.
	cardB := raiseWorkerPermissionCard(t, s, "box", "open-b-worker", "ix_open_task_b")
	waitWorkspaceCond(t, "open task B permission card routed", func() bool {
		return h.hasShownCard("ix_open_task_b")
	})

	// Cancel task A. None of shared-worker (shared with open task B), conv1 (protected main), or idle-worker (idle)
	// may be interrupted, and open task B's pending permission card must stay pending.
	out, err := runToolJSON(t, s, "conv1", "task_review", map[string]any{
		"todo_id": "todo_cancel_a",
		"verdict": "cancelled",
		"note":    "Drop task A only",
	})
	if err != nil || !strings.Contains(out, "cancelled and closed") {
		t.Fatalf("task_review(cancelled) = %q, %v", out, err)
	}

	if got := h.interrupted(); len(got) != 0 {
		t.Fatalf("shared, protected, or idle session was unexpectedly interrupted: %v", got)
	}
	if stops := h.stopped(); len(stops) != 0 {
		t.Fatalf("cancelled task unexpectedly closed/archived a conversation (#6819): %v", stops)
	}
	select {
	case r := <-cardB:
		t.Fatalf("pending permission card for unrelated open task B was unexpectedly settled: %+v", r)
	default:
	}
}
