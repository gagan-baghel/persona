package reportline

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

// replayReport is one progress report of the replay: the task, when its agent sends it, and its kind.
type replayReport struct {
	task string
	at   time.Duration
	kind string
}

// replayReports are two hours of a busy owner's tasks reporting: an agent narrating a build step by step (every 20 to
// 45 seconds for half an hour), a review reporting every five minutes, a migration reporting in bursts (eight reports
// five seconds apart, three times) and a research task reporting every twelve minutes; each ends with a done report.
func replayReports() []replayReport {
	var out []replayReport
	add := func(task string, at time.Duration, kind string) { out = append(out, replayReport{task, at, kind}) }
	at := 2 * time.Minute
	for i := range 50 {
		add("task-build", at, "progress")
		at += time.Duration(20+(i*7)%26) * time.Second
	}
	add("task-build", at, "done")
	for i := range 24 {
		add("task-review", 5*time.Minute+time.Duration(i)*5*time.Minute, "progress")
	}
	add("task-review", 2*time.Hour, "done")
	for burst := range 3 {
		for i := range 8 {
			add("task-migrate", time.Duration(10+40*burst)*time.Minute+time.Duration(i)*5*time.Second, "progress")
		}
	}
	add("task-migrate", 91*time.Minute, "done")
	for i := range 10 {
		add("task-research", time.Duration(i)*12*time.Minute+30*time.Second, "progress")
	}
	add("task-research", 119*time.Minute, "done")
	slices.SortStableFunc(out, func(a, b replayReport) int { return int(a.at - b.at) })
	return out
}

// replayLines replays the reports with the owner's setting doc and returns the reports that got a line, in order; each
// line is one agent.triage call.
func replayLines(t *testing.T, doc string, reports []replayReport) []string {
	p := newPaced(t)
	if doc != "" {
		p.set(t, doc)
	}
	var wrote []string
	now := time.Duration(0)
	for i, r := range reports {
		p.clk.Advance(r.at - now)
		now = r.at
		name := fmt.Sprintf("%s#%d:%s", r.task, i, r.kind)
		p.lines.Report(t.Context(), p.store, r.task, func() { wrote = append(wrote, name) })
	}
	p.clk.Advance(time.Hour)
	return wrote
}

// Replaying the same two hours: the code before this change asked agent.triage once per report. The default window
// asks it far less, and every task's final report still gets its line; with report lines off it is never asked, and
// the reports themselves are kept and shown either way (they never pass through Lines).
func TestReplayReportLineCalls(t *testing.T) {
	reports := replayReports()
	before := len(reports)
	defaults := replayLines(t, "", reports)
	off := replayLines(t, `{"enabled":false}`, reports)
	t.Logf("replay: %d reports from 4 tasks; agent.triage calls: %d before, %d with the defaults (%.0f%% fewer), %d with report lines off",
		before, before, len(defaults), 100*float64(before-len(defaults))/float64(before), len(off))
	if len(defaults) >= before || len(off) != 0 {
		t.Fatalf("calls: %d with the defaults, %d off; want fewer than %d and none", len(defaults), len(off), before)
	}
	for _, task := range []string{"task-build", "task-review", "task-migrate", "task-research"} {
		last := -1
		for i, r := range reports {
			if r.task == task {
				last = i
			}
		}
		if want := fmt.Sprintf("%s#%d:done", task, last); !slices.Contains(defaults, want) {
			t.Errorf("%s's final report got no line: %q", task, defaults)
		}
	}
}
