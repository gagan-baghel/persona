package prompts

// RenderApprovalExplanation supplies the system instructions for the optional approval explanation.
func RenderApprovalExplanation(language string) string {
	return render("assistant/approval_explanation", struct{ Language string }{Language: language})
}
