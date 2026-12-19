package supervisepure

import "encoding/json"

// SilentFinishClosingHint is appended to a successful visibility="silent"
// supervision_finish receipt. The tool result is the model's last signal before its
// terminal generation, so it is the strongest place to require the one closing
// sentence that runtimes such as Antigravity/Gemini need instead of an empty final
// reply (which they discard as a generation error). The sentence itself is folded
// with the silent round and never pushed.
const SilentFinishClosingHint = "Now output one short closing sentence restating the summary, in the same language as the summary, then stop. Do not return empty text: some runtimes reject an empty final reply as a generation error. This sentence is folded with the silent supervision record and is not pushed."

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
