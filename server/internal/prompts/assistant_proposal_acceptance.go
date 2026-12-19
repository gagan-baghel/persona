package prompts

// RenderProposalAcceptance reminds the supervisor to arrange proposal follow-through without blocking acceptance.
func RenderProposalAcceptance(language string) string {
	return render("assistant/proposal_acceptance", struct{ Language string }{language})
}
