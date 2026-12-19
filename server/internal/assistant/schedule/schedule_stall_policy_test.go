package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestStallKeepsWaitingOnlyHoldsAnExternalWaitUnderItsCap(t *testing.T) {
	for _, c := range []struct {
		name, policy, waiting string
		quiet                 time.Duration
		want                  bool
	}{
		{"external queue", StallPolicyKeepWaiting, db.WaitingKindExternal, 5 * time.Hour, true},
		{"just under the cap", StallPolicyKeepWaiting, db.WaitingKindExternal, StallKeepWaitingMax - time.Second, true},
		{"at the cap", StallPolicyKeepWaiting, db.WaitingKindExternal, StallKeepWaitingMax, false},
		{"default policy", "", db.WaitingKindExternal, time.Hour, false},
		{"owner decision", StallPolicyKeepWaiting, db.WaitingKindOwnerDecision, time.Hour, false},
		{"owner action", StallPolicyKeepWaiting, db.WaitingKindOwnerAction, time.Hour, false},
		{"not waiting", StallPolicyKeepWaiting, "", time.Hour, false},
	} {
		if got := stallKeepsWaiting(c.policy, c.waiting, c.quiet); got != c.want {
			t.Errorf("%s: stallKeepsWaiting(%q, %q, %v) = %v, want %v", c.name, c.policy, c.waiting, c.quiet, got, c.want)
		}
	}
}

func TestStallPolicyArgBindsOnlyToALinkedRecurringTask(t *testing.T) {
	str := func(s string) *string { return &s }
	if _, err := todoLinkArg(nil, str("forever")); err == nil {
		t.Fatal("an unknown stall_policy must be refused")
	}
	link, err := todoLinkArg(str("todo_a"), str(" keep_waiting "))
	if err != nil {
		t.Fatal(err)
	}
	task := Task{Repeat: RepeatInterval, EveryMinutes: 30}
	if err := bindScheduleTodo(&task, link); err != nil || task.TodoID != "todo_a" || task.StallPolicy != StallPolicyKeepWaiting {
		t.Fatalf("bind = %v, task %q/%q", err, task.TodoID, task.StallPolicy)
	}
	task.TodoProgress = &ScheduleTodoProgress{Run: "r1"}
	if err := bindScheduleTodo(&task, todoLink{id: str("todo_a")}); err != nil || task.StallPolicy != StallPolicyKeepWaiting || task.TodoProgress == nil {
		t.Fatalf("an edit naming the same to-do keeps its policy and streak: %v %+v", err, task)
	}
	if err := bindScheduleTodo(&task, todoLink{}); err != nil || task.StallPolicy != StallPolicyKeepWaiting {
		t.Fatalf("an edit leaving both out keeps them: %v %q", err, task.StallPolicy)
	}
	ask, _ := todoLinkArg(nil, str(StallPolicyAsk))
	if err := bindScheduleTodo(&task, ask); err != nil || task.StallPolicy != "" {
		t.Fatalf(`"ask" restores the default: %v %q`, err, task.StallPolicy)
	}
	task.StallPolicy = StallPolicyKeepWaiting
	if err := bindScheduleTodo(&task, todoLink{id: str("todo_b")}); err != nil || task.StallPolicy != "" || task.TodoProgress != nil {
		t.Fatalf("another to-do starts with the default policy and no streak: %v %+v", err, task)
	}
	if err := bindScheduleTodo(&Task{Repeat: RepeatInterval, EveryMinutes: 30}, todoLink{stallPolicy: str(StallPolicyKeepWaiting)}); !errors.Is(err, errStallPolicyNeedsTodo) {
		t.Fatalf("keep_waiting without a linked to-do: %v", err)
	}
	unlink := Task{Repeat: RepeatInterval, EveryMinutes: 30, TodoID: "todo_a", StallPolicy: StallPolicyKeepWaiting}
	if err := bindScheduleTodo(&unlink, todoLink{id: str("")}); err != nil || unlink.StallPolicy != "" {
		t.Fatalf("clearing todo_id clears its policy: %v %q", err, unlink.StallPolicy)
	}
	if err := bindScheduleTodo(&Task{Repeat: RepeatOnce}, todoLink{stallPolicy: str(StallPolicyKeepWaiting)}); !errors.Is(err, errStallPolicyNeedsTodo) {
		t.Fatalf("a one-off takes no stall policy: %v", err)
	}
	if err := checkStallPolicy("ask"); err == nil {
		t.Fatal(`a saved task stores the default as "", never "ask"`)
	}
}

func TestScheduleTodoProgressQuiet(t *testing.T) {
	base := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	if q := (ScheduleTodoProgress{}).Quiet(base); q != 0 {
		t.Fatalf("no streak: %v", q)
	}
	p := ScheduleTodoProgress{Since: base, Snapshot: ScheduleTodoSnapshot{At: base.Add(2 * time.Hour)}}
	if q := p.Quiet(base.Add(time.Hour)); q != 2*time.Hour {
		t.Fatalf("quiet is measured to the evidence's read: %v", q)
	}
	p.Snapshot.At = time.Time{}
	if q := p.Quiet(base.Add(time.Hour)); q != time.Hour {
		t.Fatalf("a snapshot without its own time uses the run's: %v", q)
	}
}

// stallTestHost answers a linked schedule's assessment: the to-do's evidence never changes, and its waiting_kind and
// read time are the test's. It records each escalation the hub would raise (signal, then owner question).
type stallTestHost struct {
	Host

	mu      sync.Mutex
	waiting string
	at      time.Time
	raised  []ScheduleTodoAssessment
}

func (h *stallTestHost) Store() platform.Store                   { return nil }
func (h *stallTestHost) Logf(string, ...any)                     {}
func (h *stallTestHost) Lang(context.Context) i18n.Lang          { return i18n.En }
func (h *stallTestHost) Location(context.Context) *time.Location { return time.UTC }
func (h *stallTestHost) Publish(context.Context)                 {}
func (h *stallTestHost) Event(context.Context, map[string]any)   {}
func (h *stallTestHost) Call(context.Context, string, string, any, any) error {
	return errors.New("no transcript in this test")
}
func (h *stallTestHost) ScheduledTodoSnapshot(context.Context, Task, ScheduleRun) (ScheduleTodoSnapshot, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return ScheduleTodoSnapshot{Answers: map[string]string{"agent": "same"}, Criteria: map[string]string{"c": "open"},
		At: h.at, Waiting: h.waiting}, true
}
func (h *stallTestHost) RaiseScheduledTodo(_ context.Context, task Task, _ ScheduleRun, result ScheduleTodoAssessment) (ScheduleTodoProgress, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.raised = append(h.raised, result)
	p := *task.TodoProgress
	p.Signaled = true
	p.Escalated = result.NoProgress >= 2
	return p, true
}
func (h *stallTestHost) set(waiting string, at time.Time) {
	h.mu.Lock()
	h.waiting, h.at = waiting, at
	h.mu.Unlock()
}
func (h *stallTestHost) raisedCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.raised)
}

// stallRun runs one hourly check of the linked task at base+hour, its evidence read a second later.
func stallRun(t *testing.T, c *Component, h *stallTestHost, waiting string, base time.Time, hour int) *ScheduleTodoProgress {
	t.Helper()
	at := base.Add(time.Duration(hour) * time.Hour)
	h.set(waiting, at.Add(time.Second))
	run := ScheduleRun{ID: "run_" + at.Format("0102T15"), Kind: "followup", RefID: "fu_stall", Due: at, At: at, Status: RunOK,
		MachineID: "server", SessionID: "supervisor"}
	c.sched.Mu.Lock()
	c.sched.Runs = append(c.sched.Runs, run)
	task := c.sched.Tasks[0]
	c.sched.Mu.Unlock()
	c.FinishScheduledTodo(t.Context(), task, run)
	c.sched.Mu.Lock()
	defer c.sched.Mu.Unlock()
	return c.sched.Tasks[0].TodoProgress
}

func newStallComponent(policy string) (*Component, *stallTestHost) {
	h := &stallTestHost{}
	c := New(h)
	c.sched.Loaded = true
	c.sched.Tasks = []Task{{ID: "fu_stall", Title: "Quota queue", Prompt: "Check the queue.", Repeat: RepeatInterval,
		EveryMinutes: 60, Enabled: true, MachineID: "server", SessionID: "supervisor", TodoID: "todo_quota", StallPolicy: policy}}
	return c, h
}

func TestKeepWaitingHoldsTheStallAskWhileTheToDoWaitsExternally(t *testing.T) {
	base := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	c, h := newStallComponent(StallPolicyKeepWaiting)
	stallRun(t, c, h, db.WaitingKindExternal, base, 0) // baseline
	var p *ScheduleTodoProgress
	for hour := 1; hour <= 6; hour++ {
		p = stallRun(t, c, h, db.WaitingKindExternal, base, hour)
	}
	if n := h.raisedCount(); n != 0 {
		t.Fatalf("an external wait under keep_waiting raised %d times", n)
	}
	if p == nil || p.Assessment.State != "no_progress" || p.NoProgress != 6 || p.Signaled || p.Escalated {
		t.Fatalf("the streak is still counted and nothing is marked raised: %+v", p)
	}
	if c.sched.Tasks[0].TodoID != "todo_quota" || !c.sched.Tasks[0].Enabled {
		t.Fatalf("the hold keeps the link and the schedule: %+v", c.sched.Tasks[0])
	}
	// The wait turns into a question for the owner: the default applies on the next run, the streak kept.
	p = stallRun(t, c, h, db.WaitingKindOwnerDecision, base, 7)
	if n := h.raisedCount(); n != 1 || !p.Signaled || !p.Escalated || p.NoProgress != 7 {
		t.Fatalf("an owner wait raises at once: raised %d, %+v", n, p)
	}
}

func TestKeepWaitingRaisesPastItsCap(t *testing.T) {
	base := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	c, h := newStallComponent(StallPolicyKeepWaiting)
	stallRun(t, c, h, db.WaitingKindExternal, base, 0)
	stallRun(t, c, h, db.WaitingKindExternal, base, 1)
	stallRun(t, c, h, db.WaitingKindExternal, base, 2)
	if n := h.raisedCount(); n != 0 {
		t.Fatalf("held under the cap: raised %d", n)
	}
	p := stallRun(t, c, h, db.WaitingKindExternal, base, int(StallKeepWaitingMax/time.Hour)+1)
	if n := h.raisedCount(); n != 1 || !p.Escalated {
		t.Fatalf("a wait past StallKeepWaitingMax reaches the owner: raised %d, %+v", n, p)
	}
}

func TestStallDefaultsStillRaise(t *testing.T) {
	base := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	for _, c := range []struct{ name, policy, waiting string }{
		{"no policy, external wait", "", db.WaitingKindExternal},
		{"keep_waiting, owner action", StallPolicyKeepWaiting, db.WaitingKindOwnerAction},
		{"keep_waiting, not waiting", StallPolicyKeepWaiting, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			comp, h := newStallComponent(c.policy)
			stallRun(t, comp, h, c.waiting, base, 0)
			stallRun(t, comp, h, c.waiting, base, 1)
			if n := h.raisedCount(); n != 1 {
				t.Fatalf("the first no-progress run signals as before: raised %d", n)
			}
			if p := stallRun(t, comp, h, c.waiting, base, 2); h.raisedCount() != 2 || !p.Escalated {
				t.Fatalf("the second asks the owner as before: raised %d, %+v", h.raisedCount(), p)
			}
		})
	}
}

func TestStallPolicyFieldRoundTripsAndStaysOutWhenUnset(t *testing.T) {
	b, err := json.Marshal(Task{ID: "fu_x"})
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["stall_policy"]; ok {
		t.Fatalf("a task without a policy stores none: %s", b)
	}
	var back Task
	if err := json.Unmarshal([]byte(`{"id":"fu_x","stall_policy":"keep_waiting"}`), &back); err != nil || back.StallPolicy != StallPolicyKeepWaiting {
		t.Fatalf("round trip: %v %q", err, back.StallPolicy)
	}
}

func TestStallPolicyIsPartOfTheConfirmedDefinition(t *testing.T) {
	task := Task{ID: "fu_x", Prompt: "Check.", Repeat: RepeatInterval, EveryMinutes: 60, TodoID: "todo_a"}
	if string(canonicalTaskDefinition(task)) != `{"prompt":"Check.","repeat":"interval","every_minutes":60,"enabled":false,"todo_id":"todo_a"}` {
		t.Fatalf("a task without a policy keeps its definition bytes: %s", canonicalTaskDefinition(task))
	}
	held := task
	held.StallPolicy = StallPolicyKeepWaiting
	if sameTaskDefinition(task, held) {
		t.Fatal("a consent given without keep_waiting must not cover a task that holds its stall ask")
	}
}
