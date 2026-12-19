//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/idleclose"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func assertFakeRetired(t *testing.T, f *fakeHub, want ...string) {
	t.Helper()
	if got := f.retires(); !slices.Equal(got, want) {
		t.Fatalf("retired %v, want %v", got, want)
	}
}

// idleCloseable keeps the original ordinary-idle predicate available to root tests.
func idleCloseable(c proto.Session, since, now time.Time, idle time.Duration, openTask bool, taskTouched time.Time) bool {
	return idleclose.Closeable(c, since, now, idle, 0, idleclose.NewTaskProtection(openTask, taskTouched, false)).ShouldClose()
}

// Closing agents idle for a long time (tasks_idle.go).

// An agent of no task, still for long enough, is closed; a task's open agent is not; a resumed one waits first; off
// means never.
func TestIdleAgentIsClosed(t *testing.T) {
	ctx := context.Background()
	s, f := newTaskService(t)
	todo := startedTask(t, s, f) // its agent is s1 of an open task
	free := idleAgent(time.Now().Add(-48 * time.Hour))
	free.SessionID, free.PaneID = "free", "w2:p1"
	taskAgent := idleAgent(time.Now().Add(-48 * time.Hour))
	taskAgent.Work = &proto.WorkState{Phase: proto.WorkDone}
	f.setSessions("box", taskAgent, free)
	refused, seen := taskCloseRefused{}, idleSeen{idlePrimed("box"): time.Now()}

	s.closeIdleAgents(ctx, refused, nil, seen) // first sight after the hub's first list: the clock starts now
	assertFakeRetired(t, f)
	if len(seen) != 3 {
		t.Fatalf("seen %v", seen)
	}
	for k := range seen {
		seen[k] = time.Now().Add(-13 * time.Hour)
	}
	s.closeIdleAgents(ctx, refused, nil, seen)
	assertFakeRetired(t, f, "free")
	if a := todoNow(s, todo.ID).Agents; len(a) != 1 || a[0].ReleasedAt != nil {
		t.Fatalf("the todo lost its agent: %+v", a)
	}

	// Closed (offline) it is forgotten; switched off nothing closes.
	off := 0
	setSettings(t, s, func(v *Settings) { v.IdleCloseHours = &off })
	seen[[2]string{"box", "free"}] = time.Now().Add(-100 * time.Hour)
	s.closeIdleAgents(ctx, refused, nil, seen)
	assertFakeRetired(t, f, "free")
}

// The idle clock lives in memory: after a hub restart the first list of a machine counts from each agent's own last
// activity, so an agent still for 13 hours is stopped at once; an agent that starts running after that (resumed) counts
// from when it was seen, however old its last activity.
func TestIdleClockSurvivesAHubRestart(t *testing.T) {
	ctx := context.Background()
	s, f := newTaskService(t)
	still := idleAgent(time.Now().Add(-13 * time.Hour))
	still.SessionID, still.PaneID = "still", "w2:p1"
	f.setSessions("box", still)
	refused, seen := taskCloseRefused{}, idleSeen{} // a fresh hub

	s.closeIdleAgents(ctx, refused, nil, seen)
	if got := f.retires(); len(got) != 1 || got[0] != "still" {
		t.Fatalf("after a restart retired %v, want the agent still for 13h", got)
	}

	// Later a stopped agent is resumed: its last activity is as old, but it has only just started running.
	resumed := idleAgent(time.Now().Add(-13 * time.Hour))
	resumed.SessionID, resumed.PaneID = "resumed", "w3:p1"
	f.setSessions("box", resumed)
	s.closeIdleAgents(ctx, refused, nil, seen)
	if got := f.retires(); len(got) != 1 {
		t.Fatalf("retired a just-resumed agent: %v", got)
	}
	if since := seen[[2]string{"box", "resumed"}]; time.Since(since) > time.Minute {
		t.Fatalf("resumed agent's clock starts at %v, want now", since)
	}
}

func TestIdleClockRestartsWhenBusyWorkEnds(t *testing.T) {
	ctx := context.Background()
	s, f := newTaskService(t)
	start := time.Now()
	clock := start
	s.taskActivity.now = func() time.Time { return clock }
	old := start.Add(-2 * time.Hour)
	row := idleAgent(old)
	row.SessionID = "busy-a"
	row.Status, row.State, row.Background = proto.StatusDone, proto.StateWorking, []proto.BackgroundTask{{}}
	key := [2]string{"box", "busy-a"}
	f.setSessions("box", row)
	seen := idleSeen{key: old, idlePrimed("box"): start}

	s.closeIdleAgents(ctx, taskCloseRefused{}, nil, seen)
	assertFakeRetired(t, f)

	// The terminal's last-update timestamp stays two hours old. Only the busy-to-idle observation starts the grace.
	row.State, row.Background, row.Work = proto.StateIdle, nil, &proto.WorkState{Phase: proto.WorkDone}
	f.setSessions("box", row)
	clock = start.Add(time.Minute)
	s.closeIdleAgents(ctx, taskCloseRefused{}, nil, seen)
	assertFakeRetired(t, f)
	clock = start.Add(31 * time.Minute)
	s.closeIdleAgents(ctx, taskCloseRefused{}, nil, seen)
	assertFakeRetired(t, f, "busy-a")
}

func TestDoneCloseOpenTodoGateRefusesUnsafeSessions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		state   string
		second  bool
		missing bool
		reviews []TaskReview
	}{
		{name: "active open todo"},
		{name: "second active open todo", state: reviewParked, second: true,
			reviews: []TaskReview{{Verdict: reviewParked, Until: time.Now().Add(time.Hour), WaitingOn: parkExternalEvent}}},
		{name: "user acceptance", state: reviewUserCheck, reviews: []TaskReview{{Verdict: reviewUserCheck, UserCheck: true}}},
		{name: "missing todo row", missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newTaskService(t)
			todo := startedTask(t, s, f)
			now := time.Now()
			key := [2]string{"box", "s1"}
			s.todos.mu.Lock()
			td := s.todos.todos[todo.ID]
			td.UpdatedAt = now
			td.Supervision = nil
			if tc.state != "" {
				td.Supervision = &Supervision{State: tc.state, Reviews: tc.reviews}
			}
			if tc.missing {
				delete(s.todos.todos, todo.ID)
				s.todos.activeBySession[key] = "missing-todo"
			}
			s.todos.mu.Unlock()
			if tc.second {
				putTodo(s, Todo{ID: "second-open", Origin: "conv1", UpdatedAt: now,
					Agents: []TodoAgent{{MachineID: "box", SessionID: "s1"}}})
				// putTodo rebuilds the index; restore the parked owner so second-open is found only through Agents[].
				s.todos.mu.Lock()
				s.todos.activeBySession[key] = todo.ID
				s.todos.mu.Unlock()
			}
			row := idleAgent(now.Add(-2 * time.Hour))
			row.Status, row.State, row.Work = proto.StatusDone, proto.StateIdle, &proto.WorkState{Phase: proto.WorkDone}
			f.setSessions("box", row)
			seen := idleSeen{key: now.Add(-2 * time.Hour), idlePrimed("box"): now}
			s.closeIdleAgents(t.Context(), taskCloseRefused{}, nil, seen)
			assertFakeRetired(t, f)
			if !tc.missing {
				s.orphanWatch(t.Context(), now.Add(time.Minute))
				if o, ok := s.orphanOf(todo.ID); ok {
					t.Fatalf("the still-running Agent was reported as an orphan: %+v", o)
				}
			}
		})
	}
}

// A parked to-do's external wake belongs to the supervisor, not to its completed coding session. Projection phase
// "done" is not completion: DoneAt stays nil and activeBySession remains authoritative while the to-do is open.
func TestDoneCloseOnParkedTodoLeavesNoOrphan(t *testing.T) {
	ctx := context.Background()
	s, f := newTaskService(t)
	todo := startedTask(t, s, f)
	now := time.Now()
	old := now.Add(-13 * time.Hour)
	key := [2]string{"box", "session-a"}
	s.todos.mu.Lock()
	td := s.todos.todos[todo.ID]
	td.Agents[0].SessionID = "session-a"
	delete(s.todos.activeBySession, [2]string{"box", "s1"})
	s.todos.activeBySession[key] = todo.ID
	td.Origin = "conv1"
	td.Phase = assistantwire.TaskPhaseDone
	td.DoneAt = nil
	td.WaitState = &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Until: now.Add(time.Hour)}
	td.Supervision = &Supervision{State: reviewParked, Reviews: []TaskReview{{At: now, Verdict: reviewParked, Until: now.Add(time.Hour), WaitingOn: parkExternalEvent}}}
	s.todos.mu.Unlock()

	if got := s.doneTaskAgents(); len(got) != 0 {
		t.Fatalf("phase=done with done_at=null was treated as completed: %+v", got)
	}
	open, touched, userCheck := s.openTaskOf(key)
	row := idleAgent(old)
	row.Status, row.State, row.SessionID, row.Work = proto.StatusIdle, proto.StateIdle, "session-a", &proto.WorkState{Phase: proto.WorkDone}
	if !open || userCheck || idleCloseable(row, old, now, 12*time.Hour, open, touched) {
		t.Fatal("the 13h-idle session lost the recent open-to-do protection")
	}

	f.setSessions("box", row)
	seen := idleSeen{key: old, idlePrimed("box"): now}
	s.closeIdleAgents(ctx, taskCloseRefused{}, nil, seen)
	assertFakeRetired(t, f, "session-a")

	cur, ok := s.openTodoOfAgent("box", "session-a")
	if !ok || cur.ID != todo.ID {
		t.Fatalf("retirement cut the resume link: todo=%q active=%v", todo.ID, ok)
	}

	row.Status, row.PaneID = proto.StatusOffline, ""
	row.Capabilities = &proto.SessionCapabilities{Read: true, Terminal: true, StopCause: proto.StopIdle}
	f.setSessions("box", row)
	s.orphanWatch(ctx, now.Add(3*time.Minute))
	if o, ok := s.orphanOf(todo.ID); ok {
		t.Fatalf("orphan watch recorded a false orphan: %+v", o)
	}
	if sig, ok := s.orphanSignal(cur); ok {
		t.Fatalf("false orphan could wake the supervisor and repeat dispatch: %+v", sig)
	}

	// An explicit resume starts the same session id, not a replacement or a new to-do.
	resumingNode(f)
	if _, err := runJSON(t, s, "conv1", "agent_send", map[string]any{
		"machine": "box", "session_id": "session-a", "text": "Continue the same investigation",
		"resume": true, "resume_why": "reuse its transcript and working directory",
	}); err != nil {
		t.Fatalf("resume after parked completion close: %v", err)
	}
	calls := startCalls(f)
	if len(calls) == 0 || calls[len(calls)-1]["resume_session_id"] != "session-a" {
		t.Fatalf("resume did not reuse session-a: %+v", calls)
	}
}
