package prompts

import "strings"

// DiscussionAnchorBlockMaxBytes is the independent read-side cap for the rendered block. The write-side card cap
// lives with the anchor component; this one includes labels, escaping, indentation and the fixed conflict note.
const DiscussionAnchorBlockMaxBytes = 2048

// RenderDiscussionAnchor renders one already-bounded discussion anchor body. The body is composed only by the
// anchor component from fields that passed ContextBody; applying it again here and neutralizing every remaining '<'
// also protects callers that pass text directly, so no field can close this block or open session-evidence.
func RenderDiscussionAnchor(body string) string {
	return render("assistant/discussion_anchor", struct {
		Body   string
		Notice string
	}{Body: discussionAnchorSafe(body)})
}

// RenderDiscussionAnchorNotice renders the one-line actionable diagnostic used when a stored row is unreadable or
// too large. It deliberately takes no dirty row text.
func RenderDiscussionAnchorNotice(notice string) string {
	return render("assistant/discussion_anchor", struct {
		Body   string
		Notice string
	}{Notice: discussionAnchorSafe(notice)})
}

func discussionAnchorSafe(s string) string {
	s = ContextBody(s)
	return strings.ReplaceAll(s, "<", "&lt;")
}
