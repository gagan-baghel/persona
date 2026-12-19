//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestStuckWatchUndispatchedDirectionTodos(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deadline bool
	}{
		{name: "backlog"},
		{name: "aggregate"},
		{name: "aggregate", deadline: true},
		{name: "blocked"},
		{name: "blocked", deadline: true},
	} {
		name := tc.name
		if tc.deadline {
			name += " with an expired deadline"
		}
		t.Run(name, func(t *testing.T) {
			s, f := newQuietService(t)
			ctx := context.Background()
			setSettings(t, s, func(v *Settings) { v.Leaders = []string{"lead1"} })
			f.setSessions("server", proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
				proto.Session{SessionID: "lead1", MachineID: "server", Assistant: true, Status: proto.StatusIdle})
			create := func(title, parent string, after []string) Todo {
				t.Helper()
				args, err := json.Marshal(map[string]any{"title": title, "part_of": parent, "after": after})
				if err != nil {
					t.Fatal(err)
				}
				if out, err := s.toolTodoCreate(ctx, "server", "lead1", args); err != nil || !strings.Contains(out, "Created under your direction") {
					t.Fatalf("todo_create: %q, %v", out, err)
				}
				for _, todo := range s.todosOf(ctx, "lead1") {
					if todo.Title == title {
						return todo
					}
				}
				t.Fatalf("missing to-do %q", title)
				return Todo{}
			}
			target := create("Plan the sample work", "", nil)
			if tc.name != "backlog" {
				child := create("Run sample checks", target.ID, nil)
				if err := s.linkTodoAgent(ctx, child.ID, "box", "sample_agent", child.Title, "/code/app", "claude"); err != nil {
					t.Fatal(err)
				}
				if tc.name == "blocked" {
					target = create("Review sample results", target.ID, []string{child.ID})
				}
			}
			if target.Supervision == nil || target.Supervision.Supervisor != "lead1" || target.PlanID != "" || len(target.Agents) != 0 {
				t.Fatalf("expected a supervised, undispatched to-do: %+v", target)
			}
			wakeAt := time.Now().Add(stuckAfter + time.Minute)
			if tc.deadline {
				setTodoDue(t, s, target.ID, wakeAt.Add(-time.Minute))
			}
			f.setSessions("box", proto.Session{SessionID: "sample_agent", MachineID: "box", State: proto.StateWorking, UpdatedAt: wakeAt})
			for _, at := range []time.Time{wakeAt, wakeAt.Add(stuckEscalateAfter + time.Minute)} {
				for _, g := range s.stuckWatch(ctx, at, nil) {
					if g.Todo == target.ID {
						t.Errorf("undispatched %s generated %s: %s", name, g.Kind, g.Detail)
					}
				}
			}
		})
	}
}

func TestStuckWatchWaitsForOpenAndQueuedPlans(t *testing.T) {
	s, _ := newQuietService(t)
	ctx := context.Background()
	s.mainPlansWait = true
	task := pendingRecoveryTask(t, s, "")
	if err := s.superviseTodo(ctx, task.TodoID, "conv1", nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolTaskPlan(ctx, "conv1", reuseArgs(false, task.TodoID)); err != nil {
		t.Fatal(err)
	}
	p := planOf(t, s, "conv1")
	if p.State != planOpen || p.Tasks[0].ReuseTodo != task.TodoID || p.Tasks[0].TodoID != "" {
		t.Fatalf("expected a plan awaiting approval: %+v", p)
	}
	wakeAt := time.Now().Add(2 * stuckAfter)
	if got := s.stuckWatch(ctx, wakeAt, nil); len(got) != 0 {
		t.Errorf("an open plan card generated a wake: %+v", got)
	}
	// Simulate admission followed by a lost start. The durable queue suppresses the watch until it disappears.
	p.State = planStarted
	p.Tasks[0].TodoID = task.TodoID
	p.Tasks[0].Queue = &TaskQueue{Key: workspaceQueueKey}
	if moved, err := s.movePlan(ctx, p, planOpen); err != nil || !moved {
		t.Fatalf("save admitted plan: %t, %v", moved, err)
	}
	if got := s.stuckWatch(ctx, wakeAt, nil); len(got) != 0 {
		t.Errorf("a queued plan generated a wake: %+v", got)
	}
	s.clearAdmissionQueue(ctx, p.ID, 0, task.TodoID)
	if got := s.stuckWatch(ctx, wakeAt, nil); len(got) != 1 || got[0].Todo != task.TodoID ||
		got[0].Kind != sigStuck || !strings.HasPrefix(got[0].Key, stuckNotStarted+"@") {
		t.Fatalf("a lost start after the queue cleared should wake supervision: %+v", got)
	}
}

func TestStuckWatchDropsUndispatchedSignalsFromPreviousVersion(t *testing.T) {
	s, _ := newQuietService(t)
	ctx := context.Background()
	task := pendingRecoveryTask(t, s, "")
	if err := s.superviseTodo(ctx, task.TodoID, "conv1", nil, 0); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(stuckAfter + time.Minute)
	key := stuckNotStarted + "@" + todoNow(s, task.TodoID).CreatedAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
	s.updateStuckLedger(ctx, func(doc *stuckLedger) bool {
		doc.Incidents = map[string]*stuckIncident{
			task.TodoID: {Key: key, Cause: stuckNotStarted, Supervisor: "conv1", WokeAt: at},
		}
		return true
	})
	for _, g := range []superviseSignal{
		{Todo: task.TodoID, Kind: sigStuck, Key: key, At: at},
		{Todo: task.TodoID, Kind: sigStuckEscalated, Key: "escalated@" + key, At: at.Add(stuckEscalateAfter)},
	} {
		if _, ok := s.digestEntry(ctx, g, ""); ok {
			t.Errorf("a previously queued %s could still be delivered", g.Kind)
		}
	}
	if got := s.stuckWatch(ctx, at.Add(stuckEscalateAfter+time.Minute), nil); len(got) != 0 {
		t.Fatalf("the watch escalated a previous false alarm: %+v", got)
	}
}

func TestStuckWatchDispatchedStartWithoutAgent(t *testing.T) {
	for _, name := range []string{"new todo", "reused todo", "continued todo"} {
		t.Run(name, func(t *testing.T) {
			s, _ := newQuietService(t)
			ctx := context.Background()
			now := time.Now()
			p := &TaskPlan{ID: "plan_dispatch", Conversation: "conv1", State: planStarted, CreatedAt: now, UpdatedAt: now}
			original := p.ID
			if name == "reused todo" {
				original = ""
			} else if name == "continued todo" {
				original = "plan_previous"
				if err := s.savePlan(ctx, &TaskPlan{ID: original, Conversation: "conv1", State: planStarted,
					Tasks: []PlanTask{{Title: "Previous assignment"}}, CreatedAt: now, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
			}
			// Persist the assignment just before its Agent links, with no launch goroutine, as after an interrupted start.
			task := pendingRecoveryTask(t, s, original)
			if name != "new todo" {
				task.ReuseTodo = task.TodoID
			}
			if name == "continued todo" {
				task.Continues = task.TodoID
			}
			p.Tasks = []PlanTask{task}
			if err := s.savePlan(ctx, p); err != nil {
				t.Fatal(err)
			}
			if err := s.superviseTodo(ctx, task.TodoID, "conv1", []string{"The checks ran"}, 0); err != nil {
				t.Fatal(err)
			}
			wakeAt := now.Add(stuckAfter + time.Minute)
			wake := s.stuckWatch(ctx, wakeAt, nil)
			if len(wake) != 1 || wake[0].Todo != task.TodoID || wake[0].Kind != sigStuck ||
				!strings.HasPrefix(wake[0].Key, stuckNotStarted+"@") {
				t.Fatalf("dispatched start wake = %+v", wake)
			}
			escalation := s.stuckWatch(ctx, wakeAt.Add(stuckEscalateAfter+time.Minute), nil)
			if len(escalation) != 1 || escalation[0].Todo != task.TodoID || escalation[0].Kind != sigStuckEscalated || escalation[0].To != "conv1" {
				t.Fatalf("dispatched start escalation = %+v", escalation)
			}
		})
	}
}
