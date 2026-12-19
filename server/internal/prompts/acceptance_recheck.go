package prompts

// AcceptanceRecheck asks the assigned supervisor to inspect a changed delivery without consuming owner approval.
type AcceptanceRecheck struct{ Language, TodoID, Key, Reason string }

func RenderAcceptanceRecheck(d AcceptanceRecheck) string {
	return render("assistant/acceptance_recheck", d)
}
