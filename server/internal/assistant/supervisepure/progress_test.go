package supervisepure

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestReviewRecommendations(t *testing.T) {
	if got := ReviewRecommendations([]string{"Next steps:\n- Look again.\n- Look again.\nI recommend checking."}); !slices.Equal(got, []string{"Look again", "checking"}) {
		t.Fatal(got)
	}
}
func TestNoProgressTracksBackgroundWorkflowAndSubagentProgress(t *testing.T) {
	base := time.Now()
	snapshot := func(c proto.Session) BgProgressSnap {
		return BackgroundProgressSnapshot(c, func(w proto.Workflow) bool { return w.Status == proto.WorkflowRunning })
	}
	t.Run("workflow phase and completed agents advance progress", func(t *testing.T) {
		c := proto.Session{}
		c.Workflows = []proto.Workflow{{
			RunID: "wf_1", TaskID: "w1", Name: "audit", Status: proto.WorkflowRunning, Running: true,
			Phase: "Scan", PhaseIndex: 1, AgentsStarted: 2, AgentsDone: 0, StartedAt: base, UpdatedAt: base,
		}}
		prev := snapshot(c)

		for i := 1; i <= 40; i++ {
			wf := c.Workflows[0]
			if i >= 20 {
				wf.Phase, wf.PhaseIndex, wf.AgentsDone = "Verify", 2, 1
			}
			row := proto.Session{Workflows: []proto.Workflow{wf}}
			cur := snapshot(row)
			if BackgroundProgressed(prev, cur) != (i == 20) {
				t.Fatalf("unexpected movement at minute %d", i)
			}
			prev = cur
		}
		// Completing the workflow counts as progress at completion; transitioning to WorkflowStalled does not.
		doneAt := base.Add(41 * time.Minute)
		doneRow := proto.Session{}
		doneRow.Workflows = []proto.Workflow{{
			RunID: "wf_1", TaskID: "w1", Name: "audit", Status: proto.WorkflowCompleted, Running: false,
			Phase: "Verify", PhaseIndex: 2, AgentsStarted: 2, AgentsDone: 2, StartedAt: base, UpdatedAt: doneAt, EndedAt: doneAt,
		}}
		if !BackgroundProgressed(prev, snapshot(doneRow)) {
			t.Fatal("completion did not advance")
		}
	})

	t.Run("stalled workflow does not count as progress or alive work", func(t *testing.T) {
		c := proto.Session{}
		c.Workflows = []proto.Workflow{{
			RunID: "wf_2", TaskID: "w2", Status: proto.WorkflowRunning, Running: true,
			Phase: "Scan", AgentsStarted: 1, StartedAt: base, UpdatedAt: base,
		}}
		prev := snapshot(c)
		stalled := proto.Session{}
		stalled.Workflows = []proto.Workflow{{
			RunID: "wf_2", TaskID: "w2", Status: proto.WorkflowStalled, Running: false,
			Phase: "Scan", AgentsStarted: 1, StartedAt: base, UpdatedAt: base,
		}}
		if BackgroundProgressed(prev, snapshot(stalled)) {
			t.Fatal("stall advanced")
		}
	})
	t.Run("subagent steps advance progress", func(t *testing.T) {
		c := proto.Session{}
		c.Subagents = []proto.Subagent{{ID: "a1", Running: true, Steps: 3, StartedAt: base, UpdatedAt: base}}
		prev := snapshot(c)
		at15 := base.Add(15 * time.Minute)
		next := proto.Session{}
		next.Subagents = []proto.Subagent{{ID: "a1", Running: true, Steps: 5, StartedAt: base, UpdatedAt: at15}}
		if !BackgroundProgressed(prev, snapshot(next)) {
			t.Fatal("steps did not advance")
		}
	})
}
