package prompts

// TodoHandoff carries the exact receipt fields together with the supervisor's message and the optional
// structured contract of a stage-gated handoff.
type TodoHandoff struct {
	Text, ReceiptJSON, Until    string
	Stage, ArtifactRef, Summary string
	Deliverables, OpenRisks     []string
}

func RenderTodoHandoff(v TodoHandoff) string { return render("assistant/task_handoff", v) }

type TodoHandoffResult struct {
	Todo, Title, Head, ArtifactRef, Check, Result, Detail string
}

func RenderTodoHandoffResult(v TodoHandoffResult) string {
	return render("assistant/task_handoff_result", v)
}
