package prompts

// SpaceBorrow is a private space's conversation as the main conversation borrows it once (#29609): the borrow's
// server-issued ID, the space, how many turns were read and the rendered transcript.
type SpaceBorrow struct {
	ID    string
	Space string
	Turns int
	Body  string
}

// RenderSpaceBorrow is the result of a borrow: the transcript inside the ephemeral-borrow envelope that memory
// dreaming and chat search recognize and skip.
func RenderSpaceBorrow(b SpaceBorrow) string {
	return render("assistant/space_borrow_result", b)
}

// RenderSpaceBorrowProperties is the JSON object of the borrow_space argument Persona adds to conversation_read while
// assistant.cross_space_borrow_enabled is on.
func RenderSpaceBorrowProperties() string {
	return render("assistant/space_borrow_properties", nil)
}
