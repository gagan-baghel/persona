package prompts

// RenderSpaceLocalReview supplies the system instructions for the opt-in, tool-free draft review inside an
// isolated space, answering in language.
func RenderSpaceLocalReview(language string) string {
	return render("assistant/space_local_review", struct{ Language string }{Language: language})
}

// RenderSpaceLocalReviewInput wraps payload, the JSON-encoded draft and focus, between two boundary lines that carry
// nonce, so the reviewer can tell the untrusted data from its instructions.
func RenderSpaceLocalReviewInput(nonce, payload string) string {
	return render("assistant/space_local_review_input", struct{ Nonce, Payload string }{Nonce: nonce, Payload: payload})
}
