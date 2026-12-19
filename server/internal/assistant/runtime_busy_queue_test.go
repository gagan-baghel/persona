//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/admissionline"
	"github.com/nwverse/persona/server/internal/assistant/startfailure"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// busyStart parks one task on a busy runtime: the node answers its start with agy_pool_full.
func busyStart(t *testing.T) (*Service, *fakeHub, *TaskPlan, Todo) {
	t.Helper()
	s, f, d := admissionHub(t)
	busyHealthy(d)
	f.setFailStart(&rpc.Error{Code: proto.CodeAgyPoolFull, Message: "pool full", Data: json.RawMessage(`{"delivered":"none","retryable":true}`)})
	p, todo := queuedStart(t, s, "busy")
	return s, f, p, todo
}

func dueQueue(t *testing.T, s *Service, p *TaskPlan, queuedAt time.Time, attempt int) {
	t.Helper()
	if err := s.patchPlanTask(context.Background(), p.ID, 0, func(pt *PlanTask) {
		pt.Queue.QueuedAt, pt.Queue.NextAt = queuedAt, time.Now().Add(-time.Second)
		if attempt > 0 {
			pt.Queue.Attempt = attempt
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// A busy refusal parks the task quietly; past the admission queue's bounds it keeps waiting on one stretch, and once
// the runtime has room the next due sweep starts it.
func TestRuntimeBusyRefusalQueuesUntilRoom(t *testing.T) {
	s, f, p, todo := busyStart(t)
	q := p.Tasks[0].Queue
	if q == nil || q.Key != runtimeBusyQueueKey || q.Attempt != 1 || p.Tasks[0].Error != "" || !strings.Contains(q.Reason, startfailure.WaitWords(s.lang(context.Background()), time.Hour)) {
		t.Fatalf("the busy refusal must be queued with the one-hour limit: %+v", q)
	}
	quiet := func(when string) {
		got := todoNow(s, todo.ID)
		if got.DoneAt != nil || got.StartError != "" || failedSignalled(s, todo.ID) || strings.Contains(feedKinds(s, "conv1"), feedReceipt) {
			t.Fatalf("%s: a waiting task stays open with no receipt or supervisor signal: %+v", when, got)
		}
	}
	quiet("queued")
	if !s.stuckStartQueued(context.Background(), todoNow(s, todo.ID)) {
		t.Fatal("the stuck watch must see a start on its way")
	}
	why := i18n.T(s.lang(context.Background()), "assistant-tasks.runtime_busy_pool_full", i18n.Args{"machine": "busy"})
	if card := queuedCard(t, s, p.ID); card.State != "waiting" || !strings.Contains(card.Reason, why) {
		t.Fatalf("card = %q (%s), want waiting with the pool-full words", card.State, card.Reason)
	}

	queuedAt := time.Now().UTC().Add(-admissionQueueMaxWait - 10*time.Minute).Truncate(time.Microsecond)
	dueQueue(t, s, p, queuedAt, admissionQueueMaxAttempts+3)
	s.sweepAdmissionQueue(context.Background())
	queueSettle(t, s)
	if q := loadedQueue(t, s, p.ID); q == nil || q.Key != runtimeBusyQueueKey || q.Attempt != admissionQueueMaxAttempts+4 || !q.QueuedAt.Equal(queuedAt) {
		t.Fatalf("a refused retry past the admission bounds must queue again on the same stretch: %+v", q)
	}
	quiet("past the admission bounds")

	f.setFailStart(nil)
	dueQueue(t, s, p, queuedAt, 0)
	s.sweepAdmissionQueue(context.Background())
	queueSettle(t, s)
	if got := taskStartMachines(f); len(got) != 3 || loadedQueue(t, s, p.ID) != nil || len(activeTodoAgents(todoNow(s, todo.ID))) != 1 {
		t.Fatalf("the retry with room must start the task and clear its queue: starts %v", got)
	}
	quiet("started")
}

// Past runtime_busy_max_wait_minutes the start fails for good, once, with the ordinary receipt and supervisor signal.
func TestRuntimeBusyQueueFailsAfterConfiguredMaxWait(t *testing.T) {
	s, _, p, todo := busyStart(t)
	limit, on := 5, true
	s.admission.mu.Lock()
	s.admission.cached, s.admission.at = &AdmissionSettings{Enabled: &on, RuntimeBusyMaxWaitMinutes: &limit}, time.Now()
	s.admission.mu.Unlock()
	dueQueue(t, s, p, time.Now().Add(-6*time.Minute), 0)
	s.sweepAdmissionQueue(context.Background())
	waitFor(t, "the over-budget task to fail", func() bool { return todoNow(s, todo.ID).StartError != "" })
	if reason := todoNow(s, todo.ID).StartError; !strings.Contains(reason, startfailure.WaitWords(s.lang(context.Background()), 5*time.Minute)) || strings.Contains(reason, "m0s") || loadedQueue(t, s, p.ID) != nil {
		t.Fatalf("the failure must name the configured limit and clear the queue: %q", reason)
	}
	if strings.Count(feedKinds(s, "conv1"), feedReceipt) != 1 || !failedSignalled(s, todo.ID) {
		t.Fatalf("one receipt and the supervisor's signal once the wait is over: %s", feedKinds(s, "conv1"))
	}
}

func TestRuntimeBusyMaxWaitSettingAndStretch(t *testing.T) {
	n, zero := 90, 0
	if runtimeBusyMaxWaitOf(AdmissionSettings{}) != time.Hour || runtimeBusyMaxWaitOf(AdmissionSettings{RuntimeBusyMaxWaitMinutes: &n}) != 90*time.Minute {
		t.Fatal("the wait is one hour by default and the setting's minutes when set")
	}
	if err := admissionline.ValidateSettings(AdmissionSettings{RuntimeBusyMaxWaitMinutes: &zero}); err == nil || !strings.Contains(err.Error(), "runtime_busy_max_wait_minutes") {
		t.Fatalf("validate(0) = %v", err)
	}
	card := admissionline.ChangeCard(i18n.En, AdmissionSettings{}, AdmissionSettings{RuntimeBusyMaxWaitMinutes: &n}, "")
	if !strings.Contains(card, i18n.T(i18n.En, "assistant-settings_tool.admission_runtime_busy_wait")) || !strings.Contains(card, "90") {
		t.Fatalf("the approval card must show the changed wait: %q", card)
	}
	now := time.Now().UTC()
	busy := &TaskQueue{Key: runtimeBusyQueueKey, Attempt: 7, QueuedAt: now.Add(-40 * time.Minute)}
	if q := admissionQueueEntry(now, "load", "assistant-tasks.admission_load", false, busy); q.Attempt != 1 || !q.QueuedAt.Equal(now) {
		t.Fatalf("an admission refusal after a busy wait starts a new stretch: %+v", q)
	}
	if q := runtimeBusyQueueEntry(now, "busy", false, busy); q.Attempt != 8 || !q.QueuedAt.Equal(busy.QueuedAt) {
		t.Fatalf("a busy refusal after a busy wait continues the stretch: %+v", q)
	}
}

// The gate holds a start back while the launcher's runtime pool is full; the first sweep with a free slot starts it.
func TestAdmissionWaitsForFullRuntimePool(t *testing.T) {
	s, f, d := admissionHub(t)
	busyHealthy(d)
	d.samples["busy"].RuntimePools = []proto.RuntimePool{{Name: "shared", Launchers: []string{"work"}, Limit: 2, Busy: 2}}
	p, _ := queuedStart(t, s, "busy")
	if q := p.Tasks[0].Queue; q == nil || q.Key != admissionRuntimePoolFullKey || len(taskStartMachines(f)) != 0 || queueExpired(q, q.QueuedAt.Add(2*time.Hour)) {
		t.Fatalf("a full pool must queue the task at the gate, outside the generic bounds: %+v", q)
	}
	s.sweepAdmissionQueue(context.Background())
	d.samples["busy"].RuntimePools[0].Busy = 1
	s.sweepAdmissionQueue(context.Background())
	queueSettle(t, s)
	if starts := taskStartMachines(f); len(starts) != 1 || loadedQueue(t, s, p.ID) != nil {
		t.Fatalf("the freed slot must start the task once: %v", starts)
	}
	if !s.runtimeBusyExpired(context.Background(), &TaskQueue{Key: admissionRuntimePoolFullKey, QueuedAt: time.Now().Add(-2 * time.Hour)}, time.Now()) {
		t.Fatal("a full pool's wait is bounded by the busy budget on every start path, the request gate's too")
	}
}

// A request-gated task parked on a busy runtime is held to the same budget, by the sweep and by a direct start: the
// gate's retry path must not keep it waiting for ever.
func TestRuntimeBusyQueueBoundsRequestGatedTask(t *testing.T) {
	for _, direct := range []bool{false, true} {
		s, f, _ := admissionHub(t)
		ctx := context.Background()
		todo, err := s.createTodo(ctx, "Gated", "Gated", "conv1", "plan_gate_busy")
		if err != nil {
			t.Fatal(err)
		}
		s.todos.mu.Lock()
		s.todos.todos[todo.ID].PartOf = "todo_req_root" // a piece of the confirmed request, its gate open
		s.todos.mu.Unlock()
		task := admissionPlanTask("busy", machineFixed)
		task.TodoID, task.RequestGate, task.OwnerStarted = todo.ID, "todo_req_root", true
		task.Queue = &TaskQueue{Key: runtimeBusyQueueKey, Reason: "busy", Attempt: 3,
			QueuedAt: time.Now().Add(-runtimeBusyMaxWaitDefault - time.Minute), NextAt: time.Now().Add(-time.Second)}
		p := &TaskPlan{ID: "plan_gate_busy", Conversation: "conv1", State: planStarted, Tasks: []PlanTask{*task}, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		if err := s.savePlan(ctx, p); err != nil {
			t.Fatal(err)
		}
		if direct {
			s.startPlanTask(p.ID, p.Conversation, 0, *task, false)
		} else {
			s.sweepAdmissionQueue(ctx)
		}
		waitFor(t, "the over-budget gated task to fail", func() bool { return todoNow(s, todo.ID).StartError != "" })
		if starts := taskStartMachines(f); len(starts) != 0 || loadedQueue(t, s, p.ID) != nil {
			t.Fatalf("direct=%v: an over-budget wait must fail without starting again and clear its queue: %v", direct, starts)
		}
	}
}
