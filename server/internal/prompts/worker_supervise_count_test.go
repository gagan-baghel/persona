package prompts

import (
	"strings"
	"testing"
)

// The head of a task leader's supervision message counts worker tasks by to-do ID: a worker's done report and the
// hub's review request for the same to-do are one task with two updates, both kept and listed together (#34933).
func TestWorkerSuperviseCountsTasksByID(t *testing.T) {
	done := SuperviseEntry{Kind: "report", Report: "done", Title: "Fix the login copy", ID: "td_1", Said: "The copy is fixed."}
	review := SuperviseEntry{Kind: "review", Title: "Fix the login copy", ID: "td_1"}
	other := SuperviseEntry{Kind: "review", Title: "Update the help page", ID: "td_2"}
	for _, c := range []struct {
		name    string
		entries []SuperviseEntry
		head    string
		order   []string
	}{
		{"one task, two updates", []SuperviseEntry{done, review},
			"1 of the worker tasks you handed out with task_plan need you, with 2 updates.",
			[]string{"1. \"Fix the login copy\" (td_1): the worker reports that it is done", "2. \"Fix the login copy\" (td_1): the hub judged it finished"}},
		{"two tasks", []SuperviseEntry{review, other},
			"2 of the worker tasks you handed out with task_plan need you.",
			[]string{"1. \"Fix the login copy\" (td_1)", "2. \"Update the help page\" (td_2)"}},
		{"updates for one task listed together", []SuperviseEntry{done, other, review},
			"2 of the worker tasks you handed out with task_plan need you, with 3 updates.",
			[]string{"1. \"Fix the login copy\" (td_1): the worker reports", "2. \"Fix the login copy\" (td_1): the hub judged", "3. \"Update the help page\" (td_2)"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := RenderWorkerSupervise(c.entries)
			head, _, _ := strings.Cut(text, "\n")
			if want := "Persona · supervision: " + c.head + " This message is not from the user."; head != want {
				t.Errorf("head = %q, want %q", head, want)
			}
			if !IsWorkerSupervise(text) {
				t.Errorf("not read as a supervision message:\n%s", text)
			}
			at := -1
			for _, want := range c.order {
				i := strings.Index(text, want)
				if i <= at {
					t.Errorf("%q missing or out of order in:\n%s", want, text)
				}
				at = i
			}
			if len(c.entries) == 2 && c.entries[0].Said != "" && !strings.Contains(text, "The copy is fixed.") {
				t.Errorf("the done report's words are lost:\n%s", text)
			}
		})
	}
}
