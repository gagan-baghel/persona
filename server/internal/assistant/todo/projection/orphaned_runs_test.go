package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestOrphanedClosedRunsStopProjectingAsWorking(t *testing.T) {
	now := stoppedRunsNow()
	closedAt := now.Add(-72 * time.Hour)

	t.Run("supervised canonical running task with closed orphaned agent leaves working", func(t *testing.T) {
		listedClosed := taskWithRuns("todo_sup_closed", runningRecord(), closedAt, [2]string{"run-closed", proto.StateIdle})
		listedClosed.OrphanReason = "closed"
		listedClosed.OrphanSince = closedAt
		listedClosed.Supervision = &Supervision{Supervisor: "conv_main", State: "rework"}
		listedClosed.Sessions[0].Status = proto.StatusInterrupted
		listedClosed.Sessions[0].State = proto.StateUnknown
		listedClosed.Sessions[0].Work = &proto.WorkState{Phase: proto.WorkWorking}

		unlistedClosed := taskWithRuns("todo_sup_unlisted", runningRecord(), closedAt, [2]string{"run-gone", proto.StateIdle})
		unlistedClosed.OrphanReason = "closed"
		unlistedClosed.OrphanSince = closedAt
		unlistedClosed.Supervision = &Supervision{Supervisor: "conv_main", State: "rework"}
		unlistedClosed.Sessions = nil

		unreadClosed := taskWithRuns("todo_sup_unread_closed", runningRecord(), closedAt, [2]string{"run-unread", proto.StateUnread})
		unreadClosed.OrphanReason = "closed"
		unreadClosed.OrphanSince = closedAt
		unreadClosed.Supervision = &Supervision{Supervisor: "conv_main", State: "working"}

		for _, f := range []Facts{listedClosed, unlistedClosed, unreadClosed} {
			row := readRows([]Facts{f}, now)[0]
			v := row.view
			if row.board != "todo" || v.Phase != assistantwire.TodoPhaseTodo || v.Section != assistantwire.TodoListSectionTodo || v.Reason != assistantwire.TodoReasonRest {
				t.Fatalf("%s = %s/%+v, want todo/todo/rest", f.ID, row.board, v)
			}
			if v.Inactive.IsZero() {
				t.Fatalf("%s inactive mark cleared unexpectedly after 72h: %+v", f.ID, v)
			}
			if c := Counts([]Facts{f}, []assistantwire.TodoSummary{v}); c.InProgress != 0 {
				t.Fatalf("%s counts = %+v, orphaned closed task must not count as in_progress", f.ID, c)
			}
		}
	})

	t.Run("unsupervised canonical running task with unlisted orphaned closed agent leaves working", func(t *testing.T) {
		f := taskWithRuns("todo_unsup_unlisted", runningRecord(), closedAt, [2]string{"run-gone", proto.StateIdle})
		f.OrphanReason = "closed"
		f.OrphanSince = closedAt
		f.Sessions = nil

		row := readRows([]Facts{f}, now)[0]
		if row.board != "todo" || row.view.Phase != assistantwire.TodoPhaseTodo || row.view.Reason != assistantwire.TodoReasonRest {
			t.Fatalf("unlisted closed = %s/%+v, want todo/rest", row.board, row.view)
		}
		if c := Counts([]Facts{f}, []assistantwire.TodoSummary{row.view}); c.InProgress != 0 {
			t.Fatalf("counts = %+v, want InProgress=0", c)
		}
	})

	t.Run("canonical running task orphaned by error leaves working", func(t *testing.T) {
		for _, sup := range []*Supervision{nil, {Supervisor: "conv_main", State: "working"}} {
			f := taskWithRuns("todo_orphan_err", runningRecord(), closedAt, [2]string{"run-err", proto.StateIdle})
			f.OrphanReason = "error"
			f.OrphanSince = closedAt
			f.Supervision = sup
			f.Sessions[0].Status = proto.StatusInterrupted
			f.Sessions[0].TurnError = "API Error: 400 invalid request"

			row := readRows([]Facts{f}, now)[0]
			if row.board != "todo" || row.view.Phase != assistantwire.TodoPhaseTodo || row.view.Reason != assistantwire.TodoReasonRest {
				t.Fatalf("orphaned error = %s/%+v, want todo/rest", row.board, row.view)
			}
		}
	})

	t.Run("legacy projection ignores stale working phase on orphaned closed session", func(t *testing.T) {
		f := Facts{
			ID:           "todo_legacy_closed_stale_work",
			Title:        "Legacy task",
			CreatedAt:    closedAt.Add(-time.Hour),
			UpdatedAt:    closedAt,
			OrphanReason: "closed",
			OrphanSince:  closedAt,
			Supervision:  &Supervision{Supervisor: "conv_main", State: "rework"},
			Agents:       []Agent{{MachineID: "nas", SessionID: "s1", Title: "plex-tag-sync", LinkedAt: &closedAt}},
			Sessions: []proto.Session{{
				MachineID:         "nas",
				SessionID:         "s1",
				Title:             "plex-tag-sync",
				Status:            proto.StatusInterrupted,
				State:             proto.StateUnknown,
				StateSince:        closedAt,
				UpdatedAt:         closedAt,
				BackgroundWorking: true,
				Work:              &proto.WorkState{Phase: proto.WorkWorking},
			}},
		}
		v := View(f, now)
		if v.Phase != assistantwire.TodoPhaseTodo || v.Section != assistantwire.TodoListSectionTodo || v.Reason != assistantwire.TodoReasonRest {
			t.Fatalf("legacy orphaned closed with stale work = %+v, want todo/todo/rest", v)
		}
	})

	t.Run("resumed live session stays working even before orphan watch refreshes", func(t *testing.T) {
		resumed := taskWithRuns("todo_resumed", runningRecord(), now.Add(-time.Minute), [2]string{"run-live", proto.StateWorking})
		resumed.OrphanReason = "closed"
		resumed.OrphanSince = closedAt
		resumed.Supervision = &Supervision{Supervisor: "conv_main", State: "working"}

		row := readRows([]Facts{resumed}, now)[0]
		if row.board != "working" || row.view.Phase != assistantwire.TodoPhaseWorking || row.view.Reason != assistantwire.TodoReasonAgentRunning {
			t.Fatalf("resumed run = %s/%+v, want working/agent_running", row.board, row.view)
		}

		resumedBg := taskWithRuns("todo_resumed_bg", runningRecord(), now.Add(-time.Minute), [2]string{"run-bg", proto.StateWorking})
		resumedBg.OrphanReason = "closed"
		resumedBg.OrphanSince = closedAt
		resumedBg.Supervision = &Supervision{Supervisor: "conv_main", State: "working"}
		resumedBg.Sessions[0].BackgroundWorking = true
		bgRow := readRows([]Facts{resumedBg}, now)[0]
		if bgRow.board != "working" || bgRow.view.Phase != assistantwire.TodoPhaseWorking {
			t.Fatalf("resumed background run = %s/%+v, want working", bgRow.board, bgRow.view)
		}
	})

	t.Run("parent goal is not lifted to working by an orphaned closed child step", func(t *testing.T) {
		parent := Facts{
			ID: "todo_parent", Title: "Parent goal",
			CreatedAt: closedAt.Add(-time.Hour), UpdatedAt: closedAt, Canonical: idleRecord(),
		}
		child := taskWithRuns("todo_child", runningRecord(), closedAt, [2]string{"run-closed", proto.StateIdle})
		child.PartOf = parent.ID
		child.OrphanReason = "closed"
		child.OrphanSince = closedAt
		child.Supervision = &Supervision{Supervisor: "conv_main", State: "rework"}
		child.Sessions = nil

		rows := readRows([]Facts{parent, child}, now)
		if rows[0].board != "todo" || rows[0].view.Phase != assistantwire.TodoPhaseTodo {
			t.Fatalf("parent of orphaned closed step = %s/%+v, want todo", rows[0].board, rows[0].view)
		}
	})
}
