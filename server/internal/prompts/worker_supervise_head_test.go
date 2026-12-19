package prompts

import "testing"

// A task leader's supervision message is known by its rendered first line, for every mix of entries; a line the
// owner writes about supervision is not (#24235).
func TestIsWorkerSuperviseReadsTheRenderedHead(t *testing.T) {
	review := SuperviseEntry{Kind: "review", Title: "Fix the login copy", ID: "td_1"}
	replies := SuperviseEntry{Kind: "agent_send_replies", Title: "Agent follow-up replies", Detail: "Auditor: replied"}
	for _, entries := range [][]SuperviseEntry{{review}, {review, review}, {review, replies}, {replies}} {
		if text := RenderWorkerSupervise(entries); !IsWorkerSupervise(text) {
			t.Errorf("not read as a supervision message:\n%s", text)
		}
	}
	for _, text := range []string{
		"Persona · supervision: what does this line mean?",
		"Please explain: Persona · supervision: 1 of the worker tasks you handed out with task_plan need you. This message is not from the user.",
		"",
	} {
		if IsWorkerSupervise(text) {
			t.Errorf("%q read as a supervision message", text)
		}
	}
}
