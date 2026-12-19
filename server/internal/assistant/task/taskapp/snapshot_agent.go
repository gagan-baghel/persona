package taskapp

import (
	"cmp"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/livesnapshot"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// SetSnapshotAgent puts the lead Agent's activity and plan on the to-do.
func SetSnapshotAgent(task *prompts.SnapshotTask, last proto.Session, now time.Time) {
	if last.SessionID == "" {
		return
	}
	task.Machine, task.Session = last.MachineID, textfmt.Short(last.SessionID)
	task.Last = textfmt.Clip(textfmt.OneLine(last.LastText), 80)
	working := last.State == proto.StateWorking
	if doing := strings.TrimSpace(last.Activity); doing != "" && (working || task.Last == "") {
		task.Doing = textfmt.Clip(textfmt.OneLine(doing), 80)
		if working && last.ActivityAt != nil && now.Sub(*last.ActivityAt) >= time.Minute {
			task.DoingFor = schedule.HumanDuration(now.Sub(*last.ActivityAt))
		}
	}
	for _, sa := range last.Subagents {
		if sa.Running && len(task.Subagents) < 3 {
			task.Subagents = append(task.Subagents, textfmt.Clip(textfmt.OneLine(cmp.Or(sa.Description, sa.Type, "子任务")), 40)) // i18n-ignore: snapshot prompt
		}
	}
	task.Workflows = SnapshotRunningWorkflows(last, now)
	task.Plan = livesnapshot.Plan(last)
}

// SnapshotRunningWorkflows are c's background workflow runs still running, as the snapshot tells them (#2935).
func SnapshotRunningWorkflows(c proto.Session, now time.Time) []prompts.SnapshotWorkflow {
	var out []prompts.SnapshotWorkflow
	for _, w := range c.Workflows {
		if !w.Running {
			continue
		}
		sw := prompts.SnapshotWorkflow{Name: cmp.Or(w.Name, w.Summary, w.TaskID.String()), Phase: w.Phase.String(), PhaseIndex: w.PhaseIndex,
			Phases: len(w.Phases), Done: w.AgentsDone, Started: w.AgentsStarted}
		if d := now.Sub(w.StartedAt); !w.StartedAt.IsZero() && d >= time.Minute {
			sw.For = schedule.HumanDuration(d)
		}
		out = append(out, sw)
	}
	return out
}
