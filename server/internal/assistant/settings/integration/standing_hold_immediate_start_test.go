package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type standingHoldMemStore struct {
	*fleetTestStore
}

func (st *standingHoldMemStore) TaskPlan(ctx context.Context, id string) (*db.TaskPlanRow, error) {
	row, err := st.fleetTestStore.TaskPlan(ctx, id)
	if err == nil && row == nil {
		return nil, db.ErrTaskPlanNotFound
	}
	return row, err
}

func (st *standingHoldMemStore) TaskPlansMadeSince(_ context.Context, since time.Time) ([]db.TaskPlanRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var out []db.TaskPlanRow
	for _, row := range st.plans {
		if !row.CreatedAt.Before(since) {
			cp := row
			cp.Tasks = slices.Clone(row.Tasks)
			out = append(out, cp)
		}
	}
	return out, nil
}

type standingHoldBroadcastHub struct {
	*guidedPgHub
	onBroadcast func(ctx context.Context, b assistant.Broadcast)
}

func (h *standingHoldBroadcastHub) Broadcast(ctx context.Context, b assistant.Broadcast) {
	h.mu.Lock()
	fn := h.onBroadcast
	h.mu.Unlock()
	if fn != nil {
		fn(ctx, b)
	}
	h.guidedPgHub.Broadcast(ctx, b)
}

func newStandingHoldMemService(t *testing.T, st *standingHoldMemStore, hub *standingHoldBroadcastHub) *assistant.Service {
	t.Helper()
	var ended atomic.Bool
	t.Cleanup(func() { ended.Store(true) })
	return assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Devices: &guidedPgDevices{fleetTestDevices: &fleetTestDevices{hub: hub.fleetTestHub}, pgHub: hub.guidedPgHub},
		Trust:   &fleetTestTrust{},
		Modules: []modapi.Module{},
		Logf: func(format string, args ...any) {
			if !ended.Load() {
				t.Logf(format, args...)
			}
		},
	})
}

// Regression test for #33664: starting a standing-authorization hold card as soon as it is
// broadcast (before the held attempt goroutine has returned) must succeed, and the unwinding
// held attempt must not release the new Start's takeover claim.
func TestStandingHoldCardImmediateStartOnBroadcastSucceeds(t *testing.T) {
	ctx := t.Context()
	st := &standingHoldMemStore{fleetTestStore: newFleetTestStore()}
	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"main":       "main-1",
		"machine_id": "server",
		"timezone":   "UTC",
	}); err != nil {
		t.Fatal(err)
	}
	seedGuidedOwner(t, st, "main-1")
	// Seed two standing grants so guided-mode revocation enforcement is active.
	gApp := assistant.StandingAuthorization{
		ID: "sa_hold_app", MachineID: "box", Directory: "/code/app",
		Actions: []string{"merge"}, Conditions: []string{}, Quote: "Merge app", Source: "Main", Reversible: true,
	}
	gOther := assistant.StandingAuthorization{
		ID: "sa_hold_other", MachineID: "box", Directory: "/code/other",
		Actions: []string{"merge"}, Conditions: []string{}, Quote: "Merge other", Source: "Main", Reversible: true,
	}
	if err := st.PutSetting(ctx, "assistant.standing_authorizations", assistant.StandingAuthorizations{
		Revision:       1,
		Authorizations: []assistant.StandingAuthorization{gApp, gOther},
	}); err != nil {
		t.Fatal(err)
	}

	baseHub := newGuidedPgHub()
	hub := &standingHoldBroadcastHub{guidedPgHub: baseHub}
	s := newStandingHoldMemService(t, st, hub)

	if w := deleteStandingHTTP(t, s, gOther.ID); w.Code != http.StatusOK {
		t.Fatalf("DELETE %s = %d %s", gOther.ID, w.Code, w.Body)
	}

	// Create a real conversation-owned task to-do via an initial task_plan whose start fails once,
	// leaving an openable/reusable to-do with Origin="main-1" so the next plan takes the ReuseTodo path.
	var seedStartFailed atomic.Bool
	baseHub.gitStatus = func(machine, cwd string) (proto.RepositoryIdentity, error) {
		return proto.RepositoryIdentity{
			Version: 1, PathResolved: true, IsRepo: true,
			Cwd: cwd, Root: cwd, CommonDir: cwd + "/.git",
		}, nil
	}
	baseHub.workspaceResFn = func(machine, p string) (proto.Workspace, error) {
		return proto.Workspace{ID: p, Cwd: p, Available: true}, nil
	}
	baseHub.onSessionStart = func(machine string, params json.RawMessage) (json.RawMessage, error, bool) {
		if seedStartFailed.CompareAndSwap(false, true) {
			return nil, &rpc.Error{Code: proto.CodeLauncherMissing, Message: "simulated seed failure"}, true
		}
		return nil, nil, false
	}
	seedRes, seedText := callTaskPlan(t, s, "main-1", map[string]any{
		"title":     "Fix login crash",
		"prompt":    "Initial attempt",
		"machine":   "box2",
		"cwd":       "/code/app",
		"done_when": []string{"checks pass"},
	})
	if seedRes.IsError {
		t.Fatalf("seed task_plan error: %s", seedText)
	}
	seedPlans, err := st.TaskPlans(ctx, "main-1")
	if err != nil || len(seedPlans) != 1 {
		t.Fatalf("expected 1 seed plan, err=%v plans=%+v", err, seedPlans)
	}
	if seedPlans[0].State == "open" {
		if w := startPlanHTTP(t, s, seedPlans[0].ID); w.Code != http.StatusOK {
			t.Fatalf("start seed plan %s = %d %s", seedPlans[0].ID, w.Code, w.Body)
		}
	}
	var todoID string
	var lastTodosBody string
	if !pollGuidedUntil(5*time.Second, func() bool {
		wTodos := httptest.NewRecorder()
		s.ServeHTTP(wTodos, httptest.NewRequest(http.MethodGet, "/api/v1/todos?all=1", nil))
		lastTodosBody = wTodos.Body.String()
		if wTodos.Code != http.StatusOK {
			return false
		}
		var todosResp struct {
			Todos []struct {
				ID     string     `json:"id"`
				DoneAt *time.Time `json:"done_at"`
			} `json:"todos"`
		}
		if err := json.Unmarshal(wTodos.Body.Bytes(), &todosResp); err != nil || len(todosResp.Todos) != 1 || todosResp.Todos[0].DoneAt == nil {
			return false
		}
		todoID = todosResp.Todos[0].ID
		return true
	}) {
		t.Fatalf("timed out waiting for seed task to-do to fail and settle; seedStartFailed=%v todos=%s", seedStartFailed.Load(), lastTodosBody)
	}

	// On the reuse plan's first session.start attempt, revoke sa_hold_app and return CodeStartGoalUnsupported
	// so the inline retry rechecks standing revocations inside startTaskAgent and holds the launch while the
	// ReuseTodo takeover and workspace claims are still held.
	var revokedInFlight atomic.Bool
	holdStartEntered := make(chan struct{})
	releaseHoldStart := make(chan struct{})
	var holdStartOnce, releaseHoldOnce sync.Once
	releaseHold := func() { releaseHoldOnce.Do(func() { close(releaseHoldStart) }) }
	defer releaseHold()
	baseHub.mu.Lock()
	baseHub.onSessionStart = func(machine string, params json.RawMessage) (json.RawMessage, error, bool) {
		if revokedInFlight.CompareAndSwap(false, true) {
			if w := deleteStandingHTTP(t, s, gApp.ID); w.Code != http.StatusOK {
				t.Errorf("DELETE %s in flight = %d %s", gApp.ID, w.Code, w.Body)
			}
			return nil, &rpc.Error{Code: proto.CodeStartGoalUnsupported, Message: "goal unsupported"}, true
		}
		holdStartOnce.Do(func() { close(holdStartEntered) })
		<-releaseHoldStart
		return nil, nil, false
	}
	baseHub.mu.Unlock()

	// Plan the task reusing todoID in an existing workspace; then arm the broadcast hook and start it
	// so launch-time revocation creates a hold card while both takeover and workspace claims are held.
	res, text := callTaskPlan(t, s, "main-1", map[string]any{
		"title":     "Fix login crash",
		"prompt":    "Fix the login crash",
		"machine":   "box",
		"cwd":       "/code/app",
		"workspace": map[string]any{"existing": "/code/app", "queue": false},
		"launcher":  "codex",
		"todo_id":   todoID,
		"done_when": []string{"checks pass"},
	})
	if res.IsError {
		t.Fatalf("task_plan error: %s", text)
	}
	allPlans, err := st.TaskPlans(ctx, "main-1")
	if err != nil {
		t.Fatal(err)
	}
	var reusePlanID string
	for _, p := range allPlans {
		if p.State == "open" {
			reusePlanID = p.ID
			break
		}
	}
	if reusePlanID == "" {
		t.Fatalf("expected open reuse plan, got %+v", allPlans)
	}

	type startOutcome struct {
		planID string
		code   int
		body   string
	}
	immediateResultCh := make(chan startOutcome, 1)
	broadcastReturned := make(chan struct{})
	var startedHoldOnce sync.Once

	hub.mu.Lock()
	hub.onBroadcast = func(_ context.Context, b assistant.Broadcast) {
		var ev struct {
			Type assistantwire.TaskPlanEventType `json:"type"`
			Plan struct {
				ID    string `json:"id"`
				State string `json:"state"`
				Tasks []struct {
					ReuseTodo string `json:"reuse_todo"`
				} `json:"tasks"`
			} `json:"plan"`
		}
		if err := json.Unmarshal(b.Message, &ev); err != nil {
			return
		}
		if ev.Type != assistantwire.TaskPlanChanged || ev.Plan.State != "open" || ev.Plan.ID == reusePlanID || len(ev.Plan.Tasks) == 0 || ev.Plan.Tasks[0].ReuseTodo != todoID {
			return
		}
		startedHoldOnce.Do(func() {
			defer close(broadcastReturned)
			// Synchronously start the hold card BEFORE saveStandingHoldPlanIfAbsent returns,
			// deterministically hitting the gap before the held attempt's deferred release runs.
			w := startPlanHTTP(t, s, ev.Plan.ID)
			immediateResultCh <- startOutcome{
				planID: ev.Plan.ID,
				code:   w.Code,
				body:   w.Body.String(),
			}
		})
	}
	hub.mu.Unlock()

	if w := startPlanHTTP(t, s, reusePlanID); w.Code != http.StatusOK {
		t.Fatalf("start reuse plan %s = %d %s", reusePlanID, w.Code, w.Body)
	}

	var outcome startOutcome
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case outcome = <-immediateResultCh:
	case <-timer.C:
		t.Fatalf("timed out waiting for hold card broadcast (revokedInFlight=%v)", revokedInFlight.Load())
	}

	// Ensure the broadcast callback (and thus the immediate Start) returned so the held attempt can unwind.
	select {
	case <-broadcastReturned:
	case <-timer.C:
		t.Fatal("timed out waiting for hold card broadcast callback to finish")
	}

	if outcome.code != http.StatusOK {
		t.Fatalf("immediate Start on hold card %s returned HTTP %d: %s", outcome.planID, outcome.code, outcome.body)
	}
	var startedResp struct {
		Plan struct {
			State string `json:"state"`
			Tasks []struct {
				TodoID string `json:"todo_id"`
				Error  string `json:"error"`
			} `json:"tasks"`
		} `json:"plan"`
	}
	if err := json.Unmarshal([]byte(outcome.body), &startedResp); err != nil {
		t.Fatalf("decode started hold plan: %v body=%s", err, outcome.body)
	}
	startedPlan := startedResp.Plan
	if startedPlan.State != "started" || len(startedPlan.Tasks) != 1 || startedPlan.Tasks[0].Error != "" || startedPlan.Tasks[0].TodoID != todoID {
		t.Fatalf("immediate Start on hold card %s failed: state=%q tasks=%+v body=%s", outcome.planID, startedPlan.State, startedPlan.Tasks, outcome.body)
	}

	// Wait until the hold card's async launch reaches session.start.
	select {
	case <-holdStartEntered:
	case <-timer.C:
		t.Fatal("timed out waiting for hold card session.start")
	}

	// While the hold card's launch is still in flight (and after the first held attempt has unwound),
	// a competing Start reusing the same to-do must still be refused — proving the first attempt's
	// deferred release did not drop the hold card's newly acquired claim.
	competingID := "plan_competing_reuse"
	now := time.Now().UTC()
	competingTasks, err := json.Marshal([]map[string]any{{
		"title":      "Competing reuse",
		"prompt":     "Do competing work",
		"machine":    "box",
		"cwd":        "/code/app",
		"reuse_todo": todoID,
		"role":       "worker",
		"done_when":  []string{"checks pass"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateTaskPlan(ctx, db.TaskPlanRow{
		ID:           competingID,
		Conversation: "main-1",
		State:        "open",
		Tasks:        competingTasks,
		CreatedAt:    now,
		UpdatedAt:    now,
	}); err != nil {
		t.Fatal(err)
	}
	wCompete := startPlanHTTP(t, s, competingID)
	if !strings.Contains(wCompete.Body.String(), "another plan is starting an agent on it") {
		t.Fatalf("competing Start while hold card launch was in flight was not blocked (first attempt dropped the new claim?): HTTP %d %s", wCompete.Code, wCompete.Body.String())
	}

	// A separate task targeting the same existing workspace while the hold card launch is still in flight
	// must also see the workspace claim held by todoID (proving the unwinding held attempt did not drop
	// the hold card's workspace claim either).
	wsRes, wsText := callTaskPlan(t, s, "main-1", map[string]any{
		"title":     "Second task in same dir",
		"prompt":    "Do other work in /code/app",
		"machine":   "box",
		"cwd":       "/code/app",
		"workspace": map[string]any{"existing": "/code/app", "queue": false},
		"done_when": []string{"checks pass"},
	})
	if wsRes.IsError {
		t.Fatalf("second workspace task_plan error: %s", wsText)
	}
	var secondPlanID string
	plansNow, err := st.TaskPlans(ctx, "main-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plansNow {
		if p.State == "open" && p.ID != competingID {
			secondPlanID = p.ID
			break
		}
	}
	if secondPlanID == "" {
		t.Fatalf("expected open second workspace plan, got %+v", plansNow)
	}
	wWS := startPlanHTTP(t, s, secondPlanID)
	if !strings.Contains(wWS.Body.String(), todoID) && !pollGuidedUntil(2*time.Second, func() bool {
		row, rerr := st.TaskPlan(ctx, secondPlanID)
		return rerr == nil && row != nil && strings.Contains(string(row.Tasks), todoID)
	}) {
		t.Fatalf("expected existing workspace /code/app to remain claimed by %s while hold card launch is in flight; HTTP %d %s", todoID, wWS.Code, wWS.Body.String())
	}

	// Let the hold card's session.start finish and verify the Agent starts cleanly on /code/app.
	releaseHold()
	waitForStarts(t, baseHub, 1)
	if got := baseHub.starts(); len(got) != 1 || got[0].Cwd != "/code/app" {
		t.Fatalf("unexpected starts after hold card Start: %+v", got)
	}
}
