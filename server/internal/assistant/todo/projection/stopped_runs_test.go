package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// An open to-do recorded as running with no supervisor reads as its runs once all of them have stopped (#27083): an
// Agent linked by hand after its turn ended never moves the record back, and the task workspace drew the working arc
// beside an Agent row that said Done, unread.

func stoppedRunsNow() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) }

func runningRecord() *assistantwire.TodoDisplayState {
	return &assistantwire.TodoDisplayState{Section: "working", Lifecycle: "open", ExecutionState: "running"}
}

func idleRecord() *assistantwire.TodoDisplayState {
	return &assistantwire.TodoDisplayState{Section: "todo", Lifecycle: "open", ExecutionState: "idle"}
}

func linkedRun(id, state string, at time.Time) (Agent, proto.Session) {
	status := proto.StatusDone
	if state == proto.StateWorking {
		status = proto.StatusWorking
	}
	return Agent{MachineID: "box", SessionID: id, Title: "Link " + id, LinkedAt: &at},
		proto.Session{MachineID: "box", SessionID: id, Title: "Run " + id, Status: status, State: state, StateSince: at, UpdatedAt: at}
}

func taskWithRuns(id string, record *assistantwire.TodoDisplayState, at time.Time, runs ...[2]string) Facts {
	f := Facts{ID: id, Title: "Task " + id, CreatedAt: at.Add(-time.Hour), UpdatedAt: at, Canonical: record}
	for _, rn := range runs {
		a, s := linkedRun(rn[0], rn[1], at)
		f.Agents = append(f.Agents, a)
		f.Sessions = append(f.Sessions, s)
	}
	return f
}

type readRow struct {
	view  assistantwire.TodoSummary
	board string
}

func readRows(list []Facts, now time.Time) []readRow {
	out := make([]readRow, len(list))
	VisitRows(list, now, func(i int, v assistantwire.TodoSummary, _ *assistantwire.TodoWait, board string, _ assistantwire.TodoBlockerID) {
		out[i] = readRow{view: v, board: board}
	})
	return out
}

func TestCanonicalRunningWithStoppedRunsReadsAsItsRuns(t *testing.T) {
	now := stoppedRunsNow()
	stoppedAt := now.Add(-20 * time.Hour)

	t.Run("an unread run is Just finished, as its Agent's row says", func(t *testing.T) {
		f := taskWithRuns("todo_one", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		row := readRows([]Facts{f}, now)[0]
		v := row.view
		if row.board != "pending_review" || v.Phase != assistantwire.TodoPhaseReady ||
			v.Section != assistantwire.TodoListSectionJustFinished || v.Reason != assistantwire.TodoReasonFinishedUnseen || v.Seen {
			t.Fatalf("stopped unread run = %s/%+v, want pending_review, ready/just_finished/finished_unseen", row.board, v)
		}
		if v.Line == nil || v.Line.Key != string(assistantwire.TodoLineKeyFinished) || v.Line.Args["run"] != "Run run-1" || !v.Since.Equal(stoppedAt) {
			t.Fatalf("line = %+v since %v, want finished by Run run-1 at %v", v.Line, v.Since, stoppedAt)
		}
		if c := Counts([]Facts{f}, []assistantwire.TodoSummary{v}); c.InProgress != 0 {
			t.Fatalf("counts = %+v, a stopped task is not in progress", c)
		}
	})

	t.Run("several runs: one still working keeps it in progress", func(t *testing.T) {
		f := taskWithRuns("todo_mixed", runningRecord(), stoppedAt,
			[2]string{"run-1", proto.StateUnread}, [2]string{"run-2", proto.StateWorking})
		row := readRows([]Facts{f}, now)[0]
		if row.board != "working" || row.view.Section != assistantwire.TodoListSectionWorking {
			t.Fatalf("mixed runs = %s/%+v, want working", row.board, row.view)
		}
	})

	t.Run("several runs all stopped: the unread one leads", func(t *testing.T) {
		f := taskWithRuns("todo_two", runningRecord(), stoppedAt,
			[2]string{"run-1", proto.StateIdle}, [2]string{"run-2", proto.StateUnread})
		row := readRows([]Facts{f}, now)[0]
		if row.board != "pending_review" || row.view.Line == nil || row.view.Line.Args["run"] != "Run run-2" {
			t.Fatalf("two stopped runs = %s/%+v, want pending_review led by Run run-2", row.board, row.view)
		}
	})

	t.Run("runs all seen: To do, finished and seen", func(t *testing.T) {
		f := taskWithRuns("todo_seen", runningRecord(), stoppedAt,
			[2]string{"run-1", proto.StateIdle}, [2]string{"run-2", proto.StateIdle})
		row := readRows([]Facts{f}, now)[0]
		v := row.view
		if row.board != "todo" || v.Section != assistantwire.TodoListSectionTodo || v.Reason != assistantwire.TodoReasonFinishedSeen ||
			v.Line == nil || v.Line.Key != string(assistantwire.TodoLineKeyFinishedSeen) {
			t.Fatalf("seen runs = %s/%+v, want todo/finished_seen", row.board, v)
		}
	})

	t.Run("the to-do seen since: finished_recent for a day, then To do", func(t *testing.T) {
		f := taskWithRuns("todo_looked", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		seen := now.Add(-time.Hour)
		f.SeenAt = &seen
		row := readRows([]Facts{f}, now)[0]
		if row.board != "pending_review" || row.view.Reason != assistantwire.TodoReasonFinishedRecent || !row.view.Seen ||
			!row.view.NextChangeAt.Equal(seen.Add(justFinishedFor)) {
			t.Fatalf("seen an hour ago = %s/%+v, want pending_review/finished_recent", row.board, row.view)
		}
		later := now.Add(24 * time.Hour)
		row = readRows([]Facts{f}, later)[0]
		if row.board != "todo" || row.view.Reason != assistantwire.TodoReasonFinishedSeen {
			t.Fatalf("seen a day ago = %s/%+v, want todo/finished_seen", row.board, row.view)
		}
	})

	t.Run("still running when it cannot tell or someone settles it", func(t *testing.T) {
		supervised := taskWithRuns("todo_supervised", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		supervised.Supervision = &Supervision{Supervisor: "conv_main", State: "working"}
		unlisted := taskWithRuns("todo_unlisted", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		unlisted.Sessions = nil
		asks := taskWithRuns("todo_asks", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateNeedsYou})
		starting := taskWithRuns("todo_starting", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateIdle})
		starting.Sessions[0].Starting = true
		noAgent := taskWithRuns("todo_no_agent", runningRecord(), stoppedAt)
		external := taskWithRuns("todo_external", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		external.ExternalRun = &assistantwire.TodoExternalRun{Source: "muse", RunID: "run-x", Status: assistantwire.TodoExternalRunStatusRunning, UpdatedAt: stoppedAt}
		for _, f := range []Facts{supervised, unlisted, asks, starting, noAgent, external} {
			row := readRows([]Facts{f}, now)[0]
			if row.board != "working" {
				t.Errorf("%s = %s/%+v, want working as recorded", f.ID, row.board, row.view)
			}
		}
	})

	t.Run("every Agent moved to another to-do: nobody works on it, its steps lead it", func(t *testing.T) {
		released := stoppedAt.Add(time.Minute)
		parent := taskWithRuns("todo_moved", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		parent.Agents[0].ReleasedAt = &released
		if row := readRows([]Facts{parent}, now)[0]; row.board != "todo" || row.view.Reason != assistantwire.TodoReasonRest {
			t.Fatalf("moved away = %s/%+v, want todo/rest", row.board, row.view)
		}
		child := taskWithRuns("todo_moved_to", runningRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		child.PartOf = parent.ID
		rows := readRows([]Facts{parent, child}, now)
		if rows[0].board != "pending_review" || rows[1].board != "pending_review" {
			t.Fatalf("parent, child = %s, %s; want both pending_review", rows[0].board, rows[1].board)
		}
	})

	t.Run("an idle record keeps To do whatever its runs say", func(t *testing.T) {
		f := taskWithRuns("todo_idle", idleRecord(), stoppedAt, [2]string{"run-1", proto.StateUnread})
		if row := readRows([]Facts{f}, now)[0]; row.board != "todo" {
			t.Fatalf("idle record = %s/%+v, want todo", row.board, row.view)
		}
	})
}

func TestCanonicalParentCarriesFinishedSteps(t *testing.T) {
	now := stoppedRunsNow()
	at := now.Add(-2 * time.Hour)
	parent := func() Facts {
		return Facts{ID: "todo_parent", Title: "Parent goal", CreatedAt: at.Add(-time.Hour), UpdatedAt: at, Canonical: idleRecord()}
	}
	step := func(id string, record *assistantwire.TodoDisplayState, runs ...[2]string) Facts {
		f := taskWithRuns(id, record, at, runs...)
		f.PartOf = "todo_parent"
		return f
	}

	t.Run("steps finished and unseen, none working: the parent is Just finished", func(t *testing.T) {
		list := []Facts{parent(),
			step("todo_a", runningRecord(), [2]string{"run-a", proto.StateUnread}),
			step("todo_b", runningRecord(), [2]string{"run-b", proto.StateUnread}),
			step("todo_c", idleRecord())}
		rows := readRows(list, now)
		v := rows[0].view
		if rows[0].board != "pending_review" || v.Section != assistantwire.TodoListSectionJustFinished ||
			v.Reason != assistantwire.TodoReasonFinishedUnseen || v.Line == nil || v.Line.Args["step"] == "" {
			t.Fatalf("parent = %s/%+v, want pending_review led by a finished step", rows[0].board, v)
		}
		if v.Steps == nil || v.Steps.Total != 3 || v.Steps.Done != 0 {
			t.Fatalf("parent steps = %+v, want 0/3", v.Steps)
		}
		for i := 1; i <= 2; i++ {
			if rows[i].board != "pending_review" {
				t.Fatalf("step %s = %s, want pending_review", list[i].ID, rows[i].board)
			}
		}
	})

	t.Run("a working step still leads a parent with finished steps", func(t *testing.T) {
		list := []Facts{parent(),
			step("todo_a", runningRecord(), [2]string{"run-a", proto.StateUnread}),
			step("todo_b", runningRecord(), [2]string{"run-b", proto.StateWorking})}
		rows := readRows(list, now)
		if rows[0].board != "working" || rows[0].view.Section != assistantwire.TodoListSectionWorking ||
			rows[0].view.Line == nil || rows[0].view.Line.Args["step"] != "Task todo_b" {
			t.Fatalf("parent = %s/%+v, want working led by Task todo_b", rows[0].board, rows[0].view)
		}
	})

	t.Run("a parent whose own run finished is still led by a working step", func(t *testing.T) {
		p := taskWithRuns("todo_parent", runningRecord(), at, [2]string{"run-p", proto.StateUnread})
		list := []Facts{p, step("todo_b", runningRecord(), [2]string{"run-b", proto.StateWorking})}
		rows := readRows(list, now)
		if rows[0].board != "working" || rows[0].view.Section != assistantwire.TodoListSectionWorking {
			t.Fatalf("parent = %s/%+v, want working", rows[0].board, rows[0].view)
		}
	})

	t.Run("a delivered step or a step with nothing to look at leaves the parent in To do", func(t *testing.T) {
		done := at.Add(-time.Hour)
		delivered := step("todo_delivered", &assistantwire.TodoDisplayState{Section: "done", Lifecycle: "delivered", ExecutionState: "idle"})
		delivered.DoneAt = &done
		list := []Facts{parent(), delivered, step("todo_seen", runningRecord(), [2]string{"run-s", proto.StateIdle})}
		rows := readRows(list, now)
		if rows[0].board != "todo" || rows[0].view.Section != assistantwire.TodoListSectionTodo {
			t.Fatalf("parent = %s/%+v, want todo", rows[0].board, rows[0].view)
		}
	})
}

// The task workspace nests a whole part_of tree: a canonical parent reads its subtree, so a row never says Just
// finished above a child that still works for a grandchild of its own.
func TestCanonicalParentReadsItsWholeSubtree(t *testing.T) {
	now := stoppedRunsNow()
	at := now.Add(-2 * time.Hour)
	node := func(id, partOf string, record *assistantwire.TodoDisplayState, runs ...[2]string) Facts {
		f := taskWithRuns(id, record, at, runs...)
		f.PartOf = partOf
		return f
	}

	t.Run("a grandchild that works leads the child and the grandparent", func(t *testing.T) {
		list := []Facts{
			node("todo_root", "", idleRecord()),
			node("todo_child", "todo_root", runningRecord(), [2]string{"run-c", proto.StateUnread}),
			node("todo_grandchild", "todo_child", runningRecord(), [2]string{"run-g", proto.StateWorking}),
		}
		rows := readRows(list, now)
		for i := range list {
			if rows[i].board != "working" {
				t.Errorf("%s = %s/%+v, want working", list[i].ID, rows[i].board, rows[i].view)
			}
		}
	})

	t.Run("a grandchild finished and unseen reaches the grandparent", func(t *testing.T) {
		list := []Facts{
			node("todo_root", "", idleRecord()),
			node("todo_child", "todo_root", idleRecord()),
			node("todo_grandchild", "todo_child", runningRecord(), [2]string{"run-g", proto.StateUnread}),
		}
		rows := readRows(list, now)
		for i := range list {
			if rows[i].board != "pending_review" {
				t.Errorf("%s = %s/%+v, want pending_review", list[i].ID, rows[i].board, rows[i].view)
			}
		}
		if got := rows[0].view.Steps; got == nil || got.Total != 1 {
			t.Fatalf("root steps = %+v, want its one direct step", got)
		}
	})

	t.Run("a part_of cycle ends", func(t *testing.T) {
		list := []Facts{
			node("todo_a", "todo_b", idleRecord()),
			node("todo_b", "todo_a", runningRecord(), [2]string{"run-b", proto.StateUnread}),
		}
		rows := readRows(list, now)
		if rows[0].board != "pending_review" || rows[1].board != "pending_review" {
			t.Fatalf("cycle = %s, %s; want both pending_review", rows[0].board, rows[1].board)
		}
	})
}

// A parent with no stored state of its own, such as a project that only holds subtasks and never had an Agent, is read
// by the legacy rules; a step's finished work lifts it from To do there as a canonical parent's does (#27864), so a
// folded parent shows that something inside is ready.
func TestParentWithNoStoredStateCarriesFinishedSteps(t *testing.T) {
	now := stoppedRunsNow()
	at := now.Add(-2 * time.Hour)
	parent := func() Facts {
		return Facts{ID: "todo_parent", Title: "Parent goal", CreatedAt: at.Add(-time.Hour), UpdatedAt: at}
	}
	node := func(id, partOf string, record *assistantwire.TodoDisplayState, runs ...[2]string) Facts {
		f := taskWithRuns(id, record, at, runs...)
		f.PartOf = partOf
		return f
	}
	step := func(id string, record *assistantwire.TodoDisplayState, runs ...[2]string) Facts {
		return node(id, "todo_parent", record, runs...)
	}

	t.Run("steps finished and unseen, none working: the parent is Just finished", func(t *testing.T) {
		list := []Facts{parent(),
			step("todo_a", runningRecord(), [2]string{"run-a", proto.StateUnread}),
			step("todo_b", runningRecord(), [2]string{"run-b", proto.StateUnread}),
			step("todo_c", idleRecord())}
		rows := readRows(list, now)
		v := rows[0].view
		if rows[0].board != "pending_review" || v.Section != assistantwire.TodoListSectionJustFinished ||
			v.Reason != assistantwire.TodoReasonFinishedUnseen || v.Line == nil || v.Line.Args["step"] != "Task todo_a" {
			t.Fatalf("parent = %s/%+v, want pending_review led by Task todo_a", rows[0].board, v)
		}
		if v.Steps == nil || v.Steps.Total != 3 || v.Steps.Done != 0 || !v.Inactive.IsZero() {
			t.Fatalf("parent steps = %+v, inactive %v; want 0/3 and no Inactive mark", v.Steps, v.Inactive)
		}
		views := make([]assistantwire.TodoSummary, len(rows))
		for i := range rows {
			views[i] = rows[i].view
		}
		if c := Counts(list, views); c.Sections.JustFinished != 1 || c.Sections.Todo != 0 {
			t.Fatalf("counts = %+v, want the parent alone in Just finished", c.Sections)
		}
	})

	t.Run("a grandchild finished and unseen reaches the parent", func(t *testing.T) {
		list := []Facts{parent(),
			step("todo_child", idleRecord()),
			node("todo_grandchild", "todo_child", runningRecord(), [2]string{"run-g", proto.StateUnread})}
		rows := readRows(list, now)
		if rows[0].board != "pending_review" || rows[0].view.Section != assistantwire.TodoListSectionJustFinished {
			t.Fatalf("parent = %s/%+v, want pending_review", rows[0].board, rows[0].view)
		}
	})

	t.Run("a working step still leads", func(t *testing.T) {
		list := []Facts{parent(),
			step("todo_a", runningRecord(), [2]string{"run-a", proto.StateUnread}),
			step("todo_b", runningRecord(), [2]string{"run-b", proto.StateWorking})}
		rows := readRows(list, now)
		if rows[0].view.Section != assistantwire.TodoListSectionWorking || rows[0].view.Line == nil ||
			rows[0].view.Line.Args["step"] != "Task todo_b" {
			t.Fatalf("parent = %s/%+v, want working led by Task todo_b", rows[0].board, rows[0].view)
		}
	})

	t.Run("seen or delivered steps leave the parent in To do", func(t *testing.T) {
		done := at.Add(-time.Hour)
		delivered := step("todo_delivered", &assistantwire.TodoDisplayState{Section: "done", Lifecycle: "delivered", ExecutionState: "idle"})
		delivered.DoneAt = &done
		list := []Facts{parent(), delivered, step("todo_seen", runningRecord(), [2]string{"run-s", proto.StateIdle})}
		rows := readRows(list, now)
		if rows[0].view.Section != assistantwire.TodoListSectionTodo || rows[0].board == "pending_review" {
			t.Fatalf("parent = %s/%+v, want To do", rows[0].board, rows[0].view)
		}
	})

	t.Run("a parent put off or held by a blocker is not lifted", func(t *testing.T) {
		until := now.Add(48 * time.Hour)
		someday := parent()
		someday.SomedayUntil = &until
		blocked := parent()
		blocked.BlockerWaits = []assistantwire.TodoWait{{Kind: assistantwire.TodoWaitKindTodoHandoff, WaitingOn: "Another task", Since: at}}
		for _, tc := range []struct {
			name string
			p    Facts
			want assistantwire.TodoListSection
		}{{"someday", someday, assistantwire.TodoListSectionSomeday}, {"blocked", blocked, assistantwire.TodoListSectionWaiting}} {
			list := []Facts{tc.p, step("todo_a", runningRecord(), [2]string{"run-a", proto.StateUnread})}
			rows := readRows(list, now)
			if rows[0].view.Section != tc.want || rows[0].board == "pending_review" {
				t.Errorf("%s parent = %s/%+v, want %s", tc.name, rows[0].board, rows[0].view, tc.want)
			}
		}
	})

	t.Run("steps with no stored state roll up as before", func(t *testing.T) {
		list := []Facts{parent(), step("todo_a", nil, [2]string{"run-a", proto.StateUnread})}
		rows := readRows(list, now)
		if rows[0].board == "pending_review" || rows[0].view.Section == assistantwire.TodoListSectionJustFinished {
			t.Fatalf("legacy parent of a legacy step = %s/%+v, want the legacy rollup (no finished lift)", rows[0].board, rows[0].view)
		}
	})
}
