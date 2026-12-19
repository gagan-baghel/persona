//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A continuation that stays on the same machine, launcher, Agent, model and role still replaces the session, so it
// must carry the predecessor's decisions, diff and gaps instead of dropping them. This is an anti-decay refresh, not a
// provider switch.
func TestSameProfileContinuationCarriesTheAntiDecayHandoff(t *testing.T) {
	e := newThreadEnv(t, nil)
	ctx := context.Background()
	todo, err := e.s.createTaskTodo(ctx, "Ship the fix", "Keep this task's notes.", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	e.must("PUT", "/api/v1/todos/"+todo.ID+"/agents/box/agent01", "")
	e.stoppedAgent01()
	if _, err := e.s.ensureTaskBrief(ctx, todoNow(e.s, todo.ID)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.toolTaskPlan(ctx, "m1", continuesArgs(todo.ID)); err != nil {
		t.Fatal(err)
	}
	newAgentOn(t, e, todo.ID)
	e.f.mu.Lock()
	prompt, _ := e.f.starts[len(e.f.starts)-1]["prompt"].(string)
	e.f.mu.Unlock()
	for _, want := range []string{
		"[To-do context handoff", "strategy same_profile_refresh", "Continuation reason: 原 Agent 停了", // i18n-ignore: the plan's own continues_why
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("the same-profile continuation prompt lacks %q:\n%s", want, prompt)
		}
	}
	var h TodoContextHandoff
	waitFor(t, "the accepted anti-decay handoff", func() bool {
		list, err := e.s.listTodoContextHandoffs(ctx, todo.ID)
		if err != nil || len(list) != 1 {
			return false
		}
		h = list[0]
		return h.DeliveryStatus == handoffDeliveryAccepted
	})
	if h.Strategy != handoffStrategySameProfileRefresh ||
		!strings.Contains(h.Summary, "strategy same_profile_refresh") || h.OperationID == "" ||
		h.SourceMachine.String() != "box" || h.SourceSession.String() != "agent01" {
		t.Fatalf("the anti-decay handoff is not the auditable same-profile refresh: %+v", h)
	}
	if h.TargetMachine.String() != "box" || h.TargetLauncher == "" {
		t.Fatalf("the handoff does not name the replacement target: %+v", h)
	}
}

// The same-profile refresh still runs the existing approval gate: an unresolved question on the predecessor blocks the
// continuation before anything is stopped or started.
func TestSameProfileContinuationKeepsTheUnresolvedApprovalGate(t *testing.T) {
	e := newThreadEnv(t, nil)
	ctx := context.Background()
	todo, err := e.s.createTaskTodo(ctx, "Ship the fix", "Keep this task's notes.", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	e.must("PUT", "/api/v1/todos/"+todo.ID+"/agents/box/agent01", "")
	e.sessions("box", proto.Session{SessionID: "agent01", MachineID: "box", Status: proto.StatusWorking, PendingInteractions: 1})
	if _, err := e.s.ensureTaskBrief(ctx, todoNow(e.s, todo.ID)); err != nil {
		t.Fatal(err)
	}
	_, err = e.s.toolTaskPlan(ctx, "m1", continuesArgs(todo.ID))
	if err == nil || !strings.Contains(err.Error(), "unresolved approval") {
		t.Fatalf("same-profile continuation did not keep the approval gate: %v", err)
	}
	if len(e.f.starts) != 0 || len(e.f.stopped) != 0 {
		t.Fatalf("a blocked refresh touched the Agents: starts=%d stops=%d", len(e.f.starts), len(e.f.stopped))
	}
	if list, err := e.s.listTodoContextHandoffs(ctx, todo.ID); err != nil || len(list) != 0 {
		t.Fatalf("a blocked refresh persisted a handoff: %v %v", list, err)
	}
}

// A continuation with no predecessor has nothing to carry; it must not create an empty handoff.
func TestContinuationWithoutPredecessorSkipsTheHandoff(t *testing.T) {
	e := newThreadEnv(t, nil)
	ctx := context.Background()
	todo, err := e.s.createTaskTodo(ctx, "Fresh follow-up", "No earlier Agent ran.", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	current := todoNow(e.s, todo.ID)
	task := PlanTask{ReuseTodo: current.ID, Continues: current.ID, Machine: "box", Cwd: "/code/app", ContinuesWhy: "carry on"}
	h, err := e.s.prepareContinuationHandoff(ctx, &task, current)
	if err != nil {
		t.Fatal(err)
	}
	if h != nil {
		t.Fatalf("a predecessor-less continuation built a handoff: %+v", h)
	}
	list, err := e.s.listTodoContextHandoffs(ctx, current.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 0 {
		t.Fatalf("a predecessor-less continuation persisted %d handoffs", len(list))
	}
}
