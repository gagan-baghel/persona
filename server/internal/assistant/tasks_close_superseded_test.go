//go:build !assistant_shard || assistant_task

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestDoneTaskArchivesSupersededAgent pins #25467: when a continued to-do is done, the Agent the continuation took it
// over from (stopped and let go at the takeover) is archived as task_retired too, and an Agent let go for any other
// reason, or taken by another to-do since, is left alone.
func TestDoneTaskArchivesSupersededAgent(t *testing.T) {
	done := time.Now().Add(-taskCloseIdle - time.Hour).UTC()
	released := done.Add(-2 * time.Hour)
	for _, tc := range []struct {
		name string
		// edit changes the fixture: the done to-do, the superseded agent's row, and other to-dos to add.
		edit func(todo *Todo, row *proto.Session) []Todo
		want bool
	}{
		{name: "superseded by continues", want: true},
		{name: "taken by another open to-do", edit: func(_ *Todo, _ *proto.Session) []Todo {
			return []Todo{{ID: "other-open", Origin: "conv2", Agents: []TodoAgent{{MachineID: "box", SessionID: "old", LinkedAt: done.Add(-time.Hour)}}}}
		}},
		{name: "taken by another done to-do", edit: func(_ *Todo, _ *proto.Session) []Todo {
			at := done.Add(-30 * time.Minute)
			return []Todo{{ID: "other-done", Origin: "conv2", DoneAt: &at, Agents: []TodoAgent{{MachineID: "box", SessionID: "old", LinkedAt: done.Add(-time.Hour)}}}}
		}},
		{name: "removed by hand", edit: func(todo *Todo, _ *proto.Session) []Todo {
			todo.Agents[0].DismissedAt = &released
			return nil
		}},
		{name: "let go with no agent after it", edit: func(todo *Todo, _ *proto.Session) []Todo {
			todo.Agents = todo.Agents[:1]
			return nil
		}},
		{name: "only a reviewer after it", edit: func(todo *Todo, _ *proto.Session) []Todo {
			todo.Agents[1].Source, todo.Agents[1].ReleasedAt = sourceReview, &released
			return nil
		}},
		{name: "resumed by the owner", edit: func(_ *Todo, row *proto.Session) []Todo {
			row.Status, row.State, row.PaneID = proto.StatusIdle, proto.StateIdle, "w1:p2"
			return nil
		}},
		{name: "active recently", edit: func(_ *Todo, row *proto.Session) []Todo {
			row.UpdatedAt = time.Now().Add(-time.Minute).UTC()
			return nil
		}},
		{name: "restored after the task was done", edit: func(_ *Todo, row *proto.Session) []Todo {
			at := done.Add(time.Minute)
			row.ArchiveChangedAt = &at
			return nil
		}},
		{name: "not started by Persona", edit: func(_ *Todo, row *proto.Session) []Todo {
			row.StartedByPersona = false
			return nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The agent the continuation stopped: its tab keeps the shell, the agent runs in no pane.
			old := proto.Session{MachineID: "box", SessionID: "old", Cwd: "/code/app", Agent: "claude", Status: proto.StatusOffline,
				StartedByPersona: true, UpdatedAt: released.Add(-time.Minute)}
			// The agent that took over, done and already stopped itself: this test is about the one before it.
			next := proto.Session{MachineID: "box", SessionID: "next", Cwd: "/code/app", Agent: "claude", Status: proto.StatusOffline,
				StartedByPersona: true, UpdatedAt: done}
			todo := Todo{ID: "continued", Origin: "conv1", DoneAt: &done, Agents: []TodoAgent{
				{MachineID: "box", SessionID: "old", LinkedAt: released.Add(-time.Hour), ReleasedAt: &released, Source: "assistant_start"},
				{MachineID: "box", SessionID: "next", LinkedAt: released.Add(time.Second), Source: "assistant_start"},
			}}
			var others []Todo
			if tc.edit != nil {
				others = tc.edit(&todo, &old)
			}
			f := newFakeHub()
			f.setSessions("box", old, next)
			st := newFleetMem()
			s := New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t)})
			putTodo(s, todo)
			for _, o := range others {
				putTodo(s, o)
			}

			s.closeDoneTaskAgents(t.Context(), taskCloseRefused{}, doneSeen{})

			if calls := retireCalls(f); len(calls) != 0 {
				t.Fatalf("stopped an agent the takeover had stopped already: %v", calls)
			}
			rec, ok := (*s.agentArchives.snapshot.Load())[runtimeListID("box", "old")]
			archived := ok && rec.Archived
			if archived != tc.want {
				t.Fatalf("superseded agent archived = %v, want %v (source %+v)", archived, tc.want, rec.Source)
			}
			if tc.want && (rec.Source == nil || rec.Source.Kind != proto.ArchiveSourceTaskRetired || rec.Source.TodoID != proto.ArchiveTodoID("continued")) {
				t.Fatalf("archived with the wrong source: %+v", rec.Source)
			}
		})
	}
}
