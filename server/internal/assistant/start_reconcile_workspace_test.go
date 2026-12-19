//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Regression for #21106: after a timed-out session.start, a late runtime session
// appears in the task's dedicated workspace without a creation_id (stripped for
// system callers). autoRetryStart must adopt and link it back to the original
// to-do instead of launching duplicate retries in the same worktree.
func TestAutoRetryAdoptsLateRuntimeSessionInWorkspaceWithoutRetrying(t *testing.T) {
	shortenStartAdoptForTest(t)
	s, f, _ := failedStartReviewService(t, false)
	s.startAutoRetry = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	s.taskRetry = time.Millisecond

	f.mu.Lock()
	f.failStart = context.DeadlineExceeded
	var lateCwd string
	var startedAt time.Time
	f.onStart = func(f *fakeHub, a map[string]any) {
		if cwd, _ := a["cwd"].(string); cwd != "" && lateCwd == "" {
			lateCwd = cwd
			startedAt = time.Now()
		}
	}
	f.onList = func(f *fakeHub, device string) {
		if device != "box" || lateCwd == "" || startedAt.IsZero() {
			return
		}
		// Appear after the initial 5ms adoptTaskStartSession window finishes, during retry 1's 20ms backoff.
		if time.Since(startedAt) >= 12*time.Millisecond && len(f.sessions["box"]) == 0 {
			f.sessions["box"] = []proto.Session{{
				SessionID:  "agy-late-orphan-1",
				MachineID:  "box",
				Cwd:        lateCwd,
				Launcher:   "agy",
				Agent:      "agy",
				SourceKind: proto.SourceRuntime,
				Status:     proto.StatusWorking,
				UpdatedAt:  time.Now().UTC(),
			}}
		}
	}
	f.mu.Unlock()

	todo := planDedicatedWorkspaceTask(t, s, nil)
	if len(todo.Agents) != 1 || todo.Agents[0].SessionID != "agy-late-orphan-1" {
		t.Fatalf("todo.Agents = %+v, StartError=%q, want late session agy-late-orphan-1 linked", todo.Agents, todo.StartError)
	}
	if n := startCount(f); n != 1 {
		t.Fatalf("session.start calls = %d, want 1 (must not auto-retry when late session exists in workspace)", n)
	}
}

// Regression for #21106: when a timed-out start carries an op_id and the node's
// start.status reports pending then started, the hub must wait rather than
// firing duplicate session.start calls, and attach the reconciled session.
func TestAutoRetryDoesNotStartDuplicateWhileNodeStartOpPending(t *testing.T) {
	shortenStartAdoptForTest(t)
	s, f, _ := failedStartReviewService(t, false)
	s.startAutoRetry = []time.Duration{2 * time.Millisecond, 2 * time.Millisecond, 2 * time.Millisecond}
	s.taskRetry = time.Millisecond

	var statusChecks atomic.Int32
	var seenOpID string
	f.mu.Lock()
	f.failStart = context.DeadlineExceeded
	f.onStart = func(f *fakeHub, a map[string]any) {
		if op, _ := a["op_id"].(string); op != "" && seenOpID == "" {
			seenOpID = op
		}
	}
	if f.nodes == nil {
		f.nodes = map[string]nodeAnswer{}
	}
	f.nodes[proto.MethodStartStatus] = func(machine string, raw json.RawMessage) (any, error) {
		var p proto.StartStatusParams
		_ = json.Unmarshal(raw, &p)
		n := statusChecks.Add(1)
		if p.OpID == "" || p.OpID.String() != seenOpID {
			return proto.StartStatus{State: proto.StartStatusUnknown}, nil
		}
		if n <= 2 {
			return proto.StartStatus{State: proto.StartStatusPending}, nil
		}
		return proto.StartStatus{State: proto.StartStatusStarted, SessionID: "agy-op-reconciled"}, nil
	}
	f.mu.Unlock()

	todo := planDedicatedWorkspaceTask(t, s, map[string]any{"title": "reconcile via start.status"})
	if seenOpID == "" {
		t.Fatalf("expected planned task session.start to send a durable op_id")
	}
	if len(todo.Agents) != 1 || todo.Agents[0].SessionID != "agy-op-reconciled" {
		t.Fatalf("todo.Agents = %+v, StartError=%q, want agy-op-reconciled attached via start.status", todo.Agents, todo.StartError)
	}
	if n := startCount(f); n != 1 {
		t.Fatalf("session.start calls = %d, want 1 while node start.status reported pending then started", n)
	}
}

// Regression for #21106: after a failed start in a dedicated workspace, a manual
// task_retry must adopt an already-running unlinked session in that workspace
// instead of spawning a second concurrent session in the same worktree.
func TestManualTaskRetryAdoptsLateSessionInsteadOfSpawningDuplicateInWorkspace(t *testing.T) {
	shortenStartAdoptForTest(t)
	s, f, _ := failedStartReviewService(t, false)
	s.startAutoRetry = []time.Duration{}
	s.taskRetry = time.Millisecond

	f.setFailStart(context.DeadlineExceeded)

	todo := planDedicatedWorkspaceTask(t, s, map[string]any{"title": "manual retry workspace guard"})
	if todo.DoneAt == nil || todo.StartError == "" {
		t.Fatalf("expected initial failed start, got %+v", todo)
	}
	p, idx, err := s.currentPlanAssignment(context.Background(), todo)
	if err != nil {
		t.Fatal(err)
	}
	wsCwd := p.Tasks[idx].Cwd

	// Simulate the timed-out start finishing late on the node before manual retry.
	f.mu.Lock()
	f.failStart = nil
	f.sessions["box"] = []proto.Session{{
		SessionID:  "agy-late-before-retry",
		MachineID:  "box",
		Cwd:        wsCwd,
		Launcher:   "agy",
		Agent:      "agy",
		SourceKind: proto.SourceRuntime,
		Status:     proto.StatusWorking,
		UpdatedAt:  time.Now().UTC(),
	}}
	f.mu.Unlock()

	beforeStarts := startCount(f)
	if _, err := s.retryTask(context.Background(), todo.ID); err != nil {
		t.Fatalf("retryTask: %v", err)
	}
	waitFor(t, "manual retry to attach existing late session", func() bool {
		cur, ok := s.todoNow(todo.ID)
		return ok && cur.DoneAt == nil && len(cur.Agents) == 1 && cur.Agents[0].SessionID == "agy-late-before-retry"
	})
	if afterStarts := startCount(f); afterStarts != beforeStarts {
		t.Fatalf("manual retry launched %d extra session.start call(s); want 0 when workspace already has a live session", afterStarts-beforeStarts)
	}
	cur, ok := s.todoNow(todo.ID)
	if !ok {
		t.Fatal("adopted manual-retry todo disappeared")
	}
	p, idx, err = s.currentPlanAssignment(context.Background(), cur)
	if err != nil {
		t.Fatal(err)
	}
	placement := p.Tasks[idx].Placement
	if placement == nil || placement.Status != placementStatusChosen || placement.SessionID != "agy-late-before-retry" || placement.Choice != "box" {
		t.Fatalf("manual retry adoption placement = %+v, want chosen with box/agy-late-before-retry", placement)
	}
}

// Regression for #21106: the main conversation or task supervisor must be able
// to interrupt an unlinked runtime session running inside its own todo's
// dedicated task workspace even when StartedByPersona is false, while external
// runtime sessions in unrelated directories remain refused.
func TestSupervisorCanInterruptOrphanRuntimeSessionInOwnedTaskWorkspace(t *testing.T) {
	shortenStartAdoptForTest(t)
	s, f, _ := failedStartReviewService(t, false)
	s.startAutoRetry = []time.Duration{}
	s.taskRetry = time.Millisecond

	f.setFailStart(context.DeadlineExceeded)

	todo := planDedicatedWorkspaceTask(t, s, map[string]any{"title": "interrupt orphan in workspace"})
	p, idx, err := s.currentPlanAssignment(context.Background(), todo)
	if err != nil {
		t.Fatal(err)
	}
	wsCwd := p.Tasks[idx].Cwd

	orphan := proto.Session{
		SessionID:        "agy-orphan-ws",
		MachineID:        "box",
		Cwd:              wsCwd,
		Launcher:         "agy",
		Agent:            "agy",
		SourceKind:       proto.SourceRuntime,
		StartedByPersona: false,
		Status:           proto.StatusWorking,
		Capabilities:     &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true},
		UpdatedAt:        time.Now().UTC(),
	}
	unrelated := proto.Session{
		SessionID:        "agy-external-other",
		MachineID:        "box",
		Cwd:              "/code/other-repo",
		Launcher:         "agy",
		Agent:            "agy",
		SourceKind:       proto.SourceRuntime,
		StartedByPersona: false,
		Status:           proto.StatusWorking,
		Capabilities:     &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true},
		UpdatedAt:        time.Now().UTC(),
	}
	f.setSessions("box", orphan, unrelated)

	args, _ := json.Marshal(map[string]any{"machine": "box", "session_id": orphan.SessionID})
	if _, err := s.toolAgentInterrupt(context.Background(), "server", "conv1", args); err != nil {
		t.Fatalf("supervisor interrupting orphan in its own task workspace failed: %v", err)
	}

	otherArgs, _ := json.Marshal(map[string]any{"machine": "box", "session_id": unrelated.SessionID})
	if _, err := s.toolAgentInterrupt(context.Background(), "server", "conv1", otherArgs); err == nil || !strings.Contains(err.Error(), "external runtime session") {
		t.Fatalf("unrelated external runtime session err = %v, want external runtime session refusal", err)
	}
}

// Regression for #21106: killing an agy worker process that exits cleanly (0)
// must not create "Model service error: agy acp exited (0)" Needs-You cards or
// failed-turn alerts, while real non-zero process crashes still surface.
func TestCleanAgyProcessExitDoesNotCreateModelErrorNeedsYouCard(t *testing.T) {
	for _, exitText := range []string{"agy acp exited (0)", "agy acp exited (SIGTERM)", "agy acp exited (SIGKILL)"} {
		sess := proto.Session{
			SessionID: "agy-killed",
			Status:    proto.StatusDone,
			TurnError: exitText,
		}
		w, _, skip := triageRules(sess, time.UTC, i18n.ZhHans)
		if !skip || w != nil {
			t.Fatalf("triageRules(%q) = (%+v, skip=%v), want (nil, skip=true) so no Needs-You model_error card is created", exitText, w, skip)
		}
		if failed, blocked := doneAlertState(sess); failed || blocked {
			t.Fatalf("doneAlertState(%q) = (failed=%v, blocked=%v), want (false, false)", exitText, failed, blocked)
		}
	}

	crash := proto.Session{
		SessionID: "agy-crashed",
		Status:    proto.StatusDone,
		TurnError: "agy acp exited (1)",
	}
	w, _, skip := triageRules(crash, time.UTC, i18n.En)
	if skip || w == nil || w.On != proto.WaitUser {
		t.Fatalf("triageRules(non-zero crash) = (%+v, skip=%v), want WaitUser model_error card", w, skip)
	}

	// Keep rpc import check clean for coded refusal helper if needed later.
	var _ *rpc.Error
}

func TestAutoRetryNeverAdoptsClosedTodoSession(t *testing.T) {
	shortenStartAdoptForTest(t)
	s, f, _ := failedStartReviewService(t, false)
	s.startAutoRetry, s.taskRetry = []time.Duration{10 * time.Millisecond}, time.Millisecond
	closed, err := s.createTodo(t.Context(), "Closed review", "", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.linkTodoAgent(t.Context(), closed.ID, "box", "closed-review-sess", closed.Title, "/code/app", "agy"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.autoDoneTodo(t.Context(), closed.ID, "done", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var startCwd string
	f.mu.Lock()
	f.failStart = context.DeadlineExceeded
	f.onStart = func(_ *fakeHub, a map[string]any) {
		calls.Add(1)
		if cwd, _ := a["cwd"].(string); cwd != "" && startCwd == "" {
			startCwd = cwd
		}
	}
	f.onList = func(f *fakeHub, device string) {
		if device != "box" || calls.Load() != 1 || startCwd == "" || len(f.sessions["box"]) > 0 {
			return
		}
		other := proto.Session{SessionID: "other-todo-sess", MachineID: "box", Cwd: startCwd, Launcher: "agy", Agent: "agy", SourceKind: proto.SourceRuntime, StartedByPersona: true, Status: proto.StatusDone, UpdatedAt: time.Now().UTC()}
		other.SetCreationID("todo_someone_else")
		f.sessions["box"] = []proto.Session{
			{SessionID: "closed-review-sess", MachineID: "box", Cwd: startCwd, Launcher: "agy", Agent: "agy", SourceKind: proto.SourceRuntime, StartedByPersona: true, Status: proto.StatusDone, UpdatedAt: time.Now().UTC()},
			other,
		}
		f.failStart = nil
	}
	f.mu.Unlock()
	todo := planDedicatedWorkspaceTask(t, s, map[string]any{"title": "auto retry skips closed todo session"})
	if len(todo.Agents) != 1 || todo.Agents[0].SessionID == "closed-review-sess" || todo.Agents[0].SessionID == "other-todo-sess" || calls.Load() != 2 {
		t.Fatalf("agents=%+v calls=%d, want 1 fresh agent across 2 starts", todo.Agents, calls.Load())
	}
}
