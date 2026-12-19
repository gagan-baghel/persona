//go:build !assistant_shard || assistant_todo

package assistant

import (
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Seen to-dos (todo_seen.go, #5707): Got it marks a to-do seen without counting as activity, Undo takes the mark off,
// the apps read it in the list and are told it changed; a seen to-do leaves Just finished.

func TestTodoSeenRequests(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, _ *db.DB) {
		id := e.create("发版").ID
		e.must("PATCH", "/api/v1/todos/"+id, `{"done":true}`)
		before := e.get(id)
		if before == nil || before.SeenAt != nil {
			t.Fatalf("a new to-do reads seen: %+v", before)
		}
		// Only a full device marks it; an unknown to-do is 404.
		for _, method := range []string{"PUT", "DELETE"} {
			if w := e.doAs("answer", method, "/api/v1/todos/"+id+"/seen", ""); w.Code != http.StatusForbidden {
				t.Fatalf("%s as a read-only role: %d", method, w.Code)
			}
			if w := e.do(method, "/api/v1/todos/todo_gone/seen", ""); w.Code != http.StatusNotFound {
				t.Fatalf("%s an unknown to-do: %d", method, w.Code)
			}
		}

		events := todosEvents(e)
		e.must("PUT", "/api/v1/todos/"+id+"/seen", "")
		got := e.get(id)
		if got == nil || got.SeenAt == nil || got.SeenAt.Before(*before.DoneAt) {
			t.Fatalf("after Got it: %+v", got)
		}
		// the store keeps microseconds: the same moment, read back from it
		sameMoment := func(a, b time.Time) bool { return a.Truncate(time.Microsecond).Equal(b.Truncate(time.Microsecond)) }
		if !sameMoment(got.UpdatedAt, before.UpdatedAt) {
			t.Fatalf("Got it counted as activity: updated_at %v, was %v", got.UpdatedAt, before.UpdatedAt)
		}
		if todosEvents(e) == events {
			t.Fatal("the apps were not told the to-dos changed")
		}
		tr := triageTodo(listedTodo{Todo: *got}, nil, time.Now(), time.Time{}, time.UTC, false)
		if tr.Section != triageDone {
			t.Fatalf("a seen closed to-do is in %s", tr.Section)
		}

		e.must("DELETE", "/api/v1/todos/"+id+"/seen", "")
		if got := e.get(id); got == nil || got.SeenAt != nil || !sameMoment(got.UpdatedAt, before.UpdatedAt) {
			t.Fatalf("after Undo: %+v", got)
		}
	})
}

func TestTodoSeenSurvivesRestart(t *testing.T) {
	database := todoTestDB(t)
	e := newTodoEnv(t, database)
	id := e.create("发版").ID
	e.must("PUT", "/api/v1/todos/"+id+"/seen", "")
	again := &todoEnv{t: t, s: newServiceOn(t, e.f, database), f: e.f}
	if got := again.get(id); got == nil || got.SeenAt == nil {
		t.Fatalf("after a restart: %+v", got)
	}
}

// An open concern is never filed with the finished ones (#3582): seen, it waits in Other open for its report.
func TestTriageSeenConcernStaysOpen(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	moved, seen := now.Add(-time.Hour), now.Add(-30*time.Minute)
	sess := proto.Session{MachineID: "m", SessionID: "s", State: proto.StateUnread, UpdatedAt: moved}
	td := listedTodo{Todo: Todo{ID: "c", Title: "c", CreatedAt: moved, UpdatedAt: moved, Kind: db.KindConcern, SeenAt: &seen,
		Agents: []TodoAgent{{MachineID: "m", SessionID: "s", LinkedAt: moved}}}}
	if tr := triageTodo(td, lookupOf([]proto.Session{sess}), now, time.Time{}, time.UTC, false); tr.Section != triageOther || tr.Rule != ruleRest {
		t.Fatalf("a seen concern is %s / %s", tr.Section, tr.Rule)
	}
	td.Kind = ""
	if tr := triageTodo(td, lookupOf([]proto.Session{sess}), now, time.Time{}, time.UTC, false); tr.Section != triageCheck || tr.Rule != ruleSeen {
		t.Fatalf("a seen to-do is %s / %s", tr.Section, tr.Rule)
	}
}

// Check and close (#19378): an ordinary finished turn the owner has seen, on a to-do nobody closed, is open work. The
// hub's counts and the open count every client shows count it open, never as done (the assistant's snapshot:
// TestSnapshotOrdinarySeenFinishedTurnWaitsToClose); 48 hours without a move shelve it as any task.
func TestTriageSeenUnclosedCountsOpen(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	moved, seen := now.Add(-time.Hour), now.Add(-30*time.Minute)
	sess := proto.Session{MachineID: "m", SessionID: "s", State: proto.StateUnread, UpdatedAt: moved}
	look := lookupOf([]proto.Session{sess})
	seenTodo := listedTodo{Todo: Todo{ID: "seen", Title: "Draft the release note", Origin: "conv", CreatedAt: moved, UpdatedAt: moved,
		SeenAt: &seen, Agents: []TodoAgent{{MachineID: "m", SessionID: "s", LinkedAt: moved}}}}
	closed := listedTodo{Todo: Todo{ID: "closed", Title: "Rotate the logs", Origin: "conv", CreatedAt: moved, UpdatedAt: moved, DoneAt: &moved}}

	tr := triageTodo(seenTodo, look, now, time.Time{}, time.UTC, false)
	if tr.Section != triageCheck || !triageCountsAsOpen(seenTodo.Todo, tr) {
		t.Fatalf("seen, not closed: %s / %s, counts open %v", tr.Section, tr.Rule, triageCountsAsOpen(seenTodo.Todo, tr))
	}
	r := triageTodos([]listedTodo{seenTodo, closed}, look, now, time.UTC, true)
	if r.Open != 1 || r.Finished != 1 || len(r.Sections[triageCheck]) != 1 || len(r.Sections[triageDone]) != 1 {
		t.Fatalf("counts %d open, %d finished; check %d rows, done %d rows", r.Open, r.Finished, len(r.Sections[triageCheck]), len(r.Sections[triageDone]))
	}
	if r.Sections[triageCheck][0].Lead.ID != "seen" || r.Sections[triageDone][0].Lead.ID != "closed" {
		t.Fatalf("check leads %s, done leads %s", r.Sections[triageCheck][0].Lead.ID, r.Sections[triageDone][0].Lead.ID)
	}

	if tr := triageTodo(seenTodo, look, moved.Add(triageShelveAfter), time.Time{}, time.UTC, false); tr.Section != triageShelved || tr.Rule != ruleStale {
		t.Fatalf("seen, 48 hours without a move: %s / %s", tr.Section, tr.Rule)
	}
}

// Under todos_v2 the hub's consumers read the projection's view through todoTriageFromProjectionView: a finished turn
// seen more than a day ago on a to-do nobody closed (finished_seen, a To do to tick) is Check and close there too, open
// and never Done (#19378); with the Inactive mark it is shelved, and accepted work stays Done.
func TestProjectionFinishedSeenIsCheckAndClose(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	td := listedTodo{Todo: Todo{ID: "t", Title: "t", CreatedAt: now.Add(-72 * time.Hour), UpdatedAt: now.Add(-30 * time.Hour)}}
	seen := assistantwire.TodoSummary{Phase: assistantwire.TodoPhaseTodo, Section: assistantwire.TodoListSectionTodo,
		Reason: assistantwire.TodoReasonFinishedSeen, Line: &assistantwire.TodoLine{Key: string(assistantwire.TodoLineKeyFinishedSeen)}}
	if tr := todoTriageFromProjectionView(td, seen, nil); tr.Section != triageCheck || tr.Rule != ruleSeen || !triageCountsAsOpen(td.Todo, tr) {
		t.Fatalf("finished_seen: %s / %s", tr.Section, tr.Rule)
	}
	inactive := seen
	inactive.Inactive = now.Add(-50 * time.Hour)
	if tr := todoTriageFromProjectionView(td, inactive, nil); tr.Section != triageShelved || tr.Rule != ruleStale {
		t.Fatalf("finished_seen, inactive: %s / %s", tr.Section, tr.Rule)
	}
	accepted := seen
	accepted.Line = &assistantwire.TodoLine{Key: string(assistantwire.TodoLineKeyAccepted)}
	if tr := todoTriageFromProjectionView(td, accepted, nil); tr.Section != triageDone || tr.Rule != ruleAccepted {
		t.Fatalf("finished_seen, accepted: %s / %s", tr.Section, tr.Rule)
	}
}
