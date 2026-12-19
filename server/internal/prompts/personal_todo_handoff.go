package prompts

// PersonalTodoHandoff holds the checklist snapshot and the owner's request.
type PersonalTodoHandoff struct {
	Lang    string
	Title   string
	Details string
	Text    string
}

// RenderPersonalTodoHandoff wraps the to-do details before the owner's message.
func RenderPersonalTodoHandoff(h PersonalTodoHandoff) string {
	return render("todo/personal_handoff", h)
}
