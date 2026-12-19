package schedule

import (
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// RadarFailure is the contract-shaped unresolved-failure record.
type RadarFailure = assistantwire.ScheduleRadarFailure

// UnresolvedFailures selects failed scheduled occurrences that still need
// supervision. A later success for the same task or linked to the same to-do
// clears the failure; a newer unresolved occurrence means an automatic retry
// or the next run is still active. Disabled, completed, manual and not-ready
// occurrences are expected or owned elsewhere and are excluded.
func UnresolvedFailures(tasks []Task, runs []ScheduleRun, since time.Time) []RadarFailure {
	byID := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		byID[task.ID] = task
	}
	missed := missedRuns(runs, since)
	type aggregate struct {
		failure RadarFailure
		latest  time.Time
		index   int
	}
	groups := make(map[string]*aggregate)
	for i, run := range missed {
		if run.NotReady || run.Ended {
			continue
		}
		task := byID[run.RefID]
		if task.ID == "" || run.Status == RunSkipped {
			continue // deleted task or a skipped occurrence has no failure to own
		}
		if !task.Enabled && !task.Done() {
			// A disabled recurring routine was stopped on purpose. A one-off
			// follow-up disables itself when its run starts, so Done() does
			// not make its failed outcome expected.
			continue
		}
		todoID := runTodoID(run)
		if todoID == "" {
			todoID = strings.TrimSpace(task.TodoID)
		}
		if todoID != "" && laterTodoSuccess(runs, todoID, run) {
			continue
		}
		if newerAttemptRunning(runs, run) {
			continue
		}
		key := run.RefID
		if key == "" {
			key = run.ID
		}
		at := run.At
		if at.IsZero() {
			at = run.Of
		}
		g := groups[key]
		if g == nil {
			title := strings.TrimSpace(task.Title)
			if title == "" {
				title = strings.TrimSpace(run.Title)
			}
			owner := strings.TrimSpace(task.SessionID)
			machine := task.MachineID
			if owner == "" {
				owner = cmpText(run.OriginSessionID, run.SessionID)
				machine = cmpText(run.OriginMachineID, run.MachineID)
			}
			g = &aggregate{failure: RadarFailure{
				TaskID: assistantwire.RadarTaskID(run.RefID), TodoID: assistantwire.RadarTodoID(todoID),
				Title: title, Owner: owner, MachineID: assistantwire.RadarMachineID(machine),
				Reason: FailureReason(run.Error), At: at,
			}}
			groups[key] = g
		}
		g.failure.Count++
		if at.After(g.latest) || at.Equal(g.latest) && i > g.index {
			g.latest = at
			g.index = i
			g.failure.At = at
			g.failure.Reason = FailureReason(run.Error)
			if g.failure.TodoID == "" {
				g.failure.TodoID = assistantwire.RadarTodoID(todoID)
			}
		}
	}
	out := make([]RadarFailure, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.failure)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].At.Equal(out[j].At) {
			return out[i].TaskID < out[j].TaskID
		}
		return out[i].At.After(out[j].At)
	})
	return out
}

// NextRunOwned reports whether the scheduler still owns a deferred run for
// this task and no unresolved failed occurrence contradicts that next step.
func NextRunOwned(t Task, runs []ScheduleRun, now time.Time, loc *time.Location) bool {
	if !t.NextRunActive(now, loc, true) {
		return false
	}
	for _, failure := range UnresolvedFailures([]Task{t}, runs, time.Time{}) {
		if string(failure.TaskID) == t.ID {
			return false
		}
	}
	return true
}

// OwnedTodoIDs returns linked to-do IDs whose scheduler next run still owns
// the next step and whose last failure has not gone unresolved.
func OwnedTodoIDs(tasks []Task, runs []ScheduleRun, now time.Time, loc *time.Location) map[string]bool {
	out := make(map[string]bool)
	for _, task := range tasks {
		if NextRunOwned(task, runs, now, loc) {
			out[task.TodoID] = true
		}
	}
	return out
}

func runTodoID(run ScheduleRun) string {
	if id := strings.TrimSpace(run.TodoID); id != "" {
		return id
	}
	if run.TodoProgress != nil {
		return strings.TrimSpace(run.TodoProgress.TodoID)
	}
	return ""
}

func laterTodoSuccess(runs []ScheduleRun, todoID string, failed ScheduleRun) bool {
	for _, run := range runs {
		if run.Status != RunOK || run.Phase.Unresolved() || runTodoID(run) != todoID {
			continue
		}
		if run.At.After(failed.At) || run.At.Equal(failed.At) && run.ID != failed.ID {
			return true
		}
	}
	return false
}

func newerAttemptRunning(runs []ScheduleRun, failed ScheduleRun) bool {
	for _, run := range runs {
		if run.RefID != failed.RefID || !run.Phase.Unresolved() {
			continue
		}
		if run.At.After(failed.At) || run.At.Equal(failed.At) && run.ID != failed.ID {
			return true
		}
	}
	return false
}

// FailureReason maps raw provider and launcher errors to a stable, safe class.
func FailureReason(errorText string) string {
	text := strings.ToLower(errorText)
	switch {
	case strings.Contains(text, "502"), strings.Contains(text, "bad gateway"):
		return "upstream_502"
	case strings.Contains(text, "503"), strings.Contains(text, "service unavailable"):
		return "upstream_503"
	case strings.Contains(text, "504"), strings.Contains(text, "gateway timeout"):
		return "upstream_504"
	case strings.Contains(text, "timeout"), strings.Contains(text, "deadline exceeded"):
		return "timeout"
	case strings.Contains(text, "401"), strings.Contains(text, "unauthorized"), strings.Contains(text, "sign in"):
		return "authentication"
	case strings.Contains(text, "429"), strings.Contains(text, "rate limit"):
		return "rate_limited"
	default:
		return "execution_failed"
	}
}

func cmpText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
