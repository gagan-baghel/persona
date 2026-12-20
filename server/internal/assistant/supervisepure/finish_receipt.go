package supervisepure

import "encoding/json"

// SilentFinishClosingHint is appended to a successful visibility="silent"
// supervision_finish receipt. The tool result is the model's last signal before its
// terminal generation, so it is the strongest place to require the one closing
// sentence that runtimes such as Antigravity/Gemini need instead of an empty final
// reply (which they discard as a generation error). The sentence itself is folded
// with the silent round and never pushed.
const SilentFinishClosingHint = "Now output one short closing sentence restating the summary, in the same language as the summary, then stop. Do not return empty text: some runtimes reject an empty final reply as a generation error. This sentence is folded with the silent supervision record and is not pushed."

// PromotedSilentFinishMessage explains that a visibility="silent" request on an
// already-promoted supervision turn was downgraded to a non-error visible no-op so
// the turn stays visible without interrupting clean wrap-up.
const PromotedSilentFinishMessage = "This supervision turn is already visible to the owner (promoted by an earlier owner-facing action) and cannot be hidden. Kept visible (visibility=\"user\"); no error — end normally."

// FinishReceipt builds the persisted supervision_finish tool result. A silent
// disposition carries the closing-sentence hint; a user-visible disposition already
// expects a visible reply, so it stays the historical three-field receipt. Every value
// is a string so clients decoding the receipt into map[string]string keep working.
func FinishReceipt(visibility, summary, level string) (string, error) {
	receipt := map[string]string{
		"visibility": visibility,
		"summary":    summary,
		"level":      level,
	}
	if visibility == "silent" {
		receipt["hint"] = SilentFinishClosingHint
	}
	body, err := json.Marshal(receipt)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// PromotedSilentFinishReceipt returns a structured downgraded-to-visible receipt
// when visibility="silent" is called on a supervision turn already promoted to
// user-visible. It never emits visibility="silent" (preserving visibility
// monotonicity across transcript folding and every client) while avoiding a hard
// tool error that interrupts turn wrap-up.
func PromotedSilentFinishReceipt(summary string) (string, error) {
	body, err := json.Marshal(map[string]any{
		"ok":                   true,
		"noop":                 true,
		"downgraded":           true,
		"requested_visibility": "silent",
		"visibility":           "user",
		"level":                "user",
		"summary":              summary,
		"reason":               "already_visible",
		"message":              PromotedSilentFinishMessage,
	})
	if err != nil {
		return "", err
	}
	return string(body), nil
}
