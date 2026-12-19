package sortingadapt_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/ownerwords/triage/sorting/sortingadapt"
	"github.com/nwverse/persona/server/internal/modapi"
)

// batch offers the lines m1 to m4, the tasks todo_a and todo_b, the project web and the lane s1.
func batch() *sortingadapt.Batch {
	b := &sortingadapt.Batch{}
	for _, l := range []string{"m1", "m2", "m3", "m4"} {
		b.Line(l)
	}
	b.Task("todo_a")
	b.Task("todo_b")
	b.Project("web")
	b.Lane("s1")
	return b
}

const (
	task    = modapi.OwnerUtteranceVerdictTask
	newTask = modapi.OwnerUtteranceVerdictNewTask
	notTask = modapi.OwnerUtteranceVerdictNotTask
	unsure  = modapi.OwnerUtteranceVerdictUnsure
)

// The model's raw rows become one verdict a line: what a row says when every part it needs holds and names what the
// batch offered, else not sure with the doubt, never dropped.
func TestSortReadsTheModelsRows(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows []sortingadapt.Record
		want []sortingadapt.Record
	}{
		{"each outcome", []sortingadapt.Record{
			{Line: "m1", Outcome: "attach", Task: "todo_b", Reason: "the same bug"},
			{Line: " m2 ", Outcome: "new", Title: "Fix the login page", Project: "web", Lane: "s1", Reason: "new work"},
			{Line: "m3", Outcome: "not_task", Reason: "thanks"},
			{Line: "m4", Outcome: "unsure", Reason: "too short to tell"},
		}, []sortingadapt.Record{
			{Line: "m1", Verdict: task, Task: "todo_b", Reason: "the same bug"},
			{Line: "m2", Verdict: newTask, Title: "Fix the login page", Project: "web", Lane: "s1", Reason: "new work"},
			{Line: "m3", Verdict: notTask, Reason: "thanks"},
			{Line: "m4", Verdict: unsure, Reason: "too short to tell", Doubt: "model"},
		}},
		{"a join to the new task another line opens comes after it", []sortingadapt.Record{
			{Line: "m1", Outcome: "attach", Task: "new:m2", Reason: "the same request"},
			{Line: "m2", Outcome: "new", Title: "Write the release notes", Reason: "new work"},
			{Line: "m3", Outcome: "attach", Task: "new: m2 ", Reason: "more of it"},
			{Line: "m4", Outcome: "attach", Task: "new:m1", Reason: "m1 opens nothing"},
		}, []sortingadapt.Record{
			{Line: "m2", Verdict: newTask, Title: "Write the release notes", Reason: "new work"},
			{Line: "m4", Verdict: unsure, Doubt: "task_not_offered"},
			{Line: "m1", Verdict: task, Opener: "m2", Reason: "the same request"},
			{Line: "m3", Verdict: task, Opener: "m2", Reason: "more of it"},
		}},
		{"a part that does not hold makes its line not sure", []sortingadapt.Record{
			{Line: "m1", Outcome: "attach", Task: " ", Reason: "no task"},
			{Line: "m2", Outcome: "new", Title: "Two\nlines", Reason: "a title with a line break"},
			{Line: "m3", Outcome: "new", Title: strings.Repeat("x", 121), Reason: "a title too long"},
			{Line: "m4", Outcome: "attach", Task: "todo_a", Reason: " "},
		}, []sortingadapt.Record{
			{Line: "m1", Verdict: unsure, Doubt: "invalid"}, {Line: "m2", Verdict: unsure, Doubt: "invalid"},
			{Line: "m3", Verdict: unsure, Doubt: "invalid"}, {Line: "m4", Verdict: unsure, Doubt: "invalid"},
		}},
		{"an unknown outcome, none, a join with no line, a task not offered", []sortingadapt.Record{
			{Line: "m1", Outcome: "maybe", Reason: "why"},
			{Line: "m2", Reason: "no outcome"},
			{Line: "m3", Outcome: "attach", Task: "new:", Reason: "joins nothing"},
			{Line: "m4", Outcome: "attach", Task: "todo_z", Reason: "a task not offered"},
		}, []sortingadapt.Record{
			{Line: "m1", Verdict: unsure, Doubt: "invalid"}, {Line: "m2", Verdict: unsure, Doubt: "invalid"},
			{Line: "m3", Verdict: unsure, Doubt: "invalid"}, {Line: "m4", Verdict: unsure, Doubt: "task_not_offered"},
		}},
		{"a project or lane not offered, a line twice, none, a row for no line", []sortingadapt.Record{
			{Line: "m1", Outcome: "new", Title: "Work", Project: "mobile", Reason: "why"},
			{Line: "m2", Outcome: "new", Title: "Work", Lane: "s7", Reason: "why"},
			{Line: "m3", Outcome: "not_task", Reason: "why"}, {Line: "m3", Outcome: "not_task", Reason: "again"},
			{Line: "", Outcome: "not_task", Reason: "names no line"}, {Line: "m9", Outcome: "not_task", Reason: "not offered"},
		}, []sortingadapt.Record{
			{Line: "m1", Verdict: unsure, Doubt: "project_not_offered"}, {Line: "m2", Verdict: unsure, Doubt: "lane_not_offered"},
			{Line: "m3", Verdict: unsure, Doubt: "repeated"}, {Line: "m4", Verdict: unsure, Doubt: "missing"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := batch().Sort(tc.rows)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}

func TestSortRefusesWhatIsNoBatch(t *testing.T) {
	empty := &sortingadapt.Batch{}
	twice := &sortingadapt.Batch{}
	twice.Line("m1")
	twice.Line("m1")
	blankTask := &sortingadapt.Batch{}
	blankTask.Line("m1")
	blankTask.Task(" ")
	for name, b := range map[string]*sortingadapt.Batch{"no line": empty, "a line twice": twice, "a blank task": blankTask} {
		if _, err := b.Sort(nil); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
