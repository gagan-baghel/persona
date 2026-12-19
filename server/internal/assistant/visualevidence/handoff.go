package visualevidence

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/proto"
)

// HandoffImageLimit bounds how many returned images one reminder counts and names. The reminder
// is advisory only; the card still carries at most MaxScreenshots attachments.
const HandoffImageLimit = 20

// CountTurnImages counts images an Agent returned in its latest turn: assistant image items and
// tool-result images produced by the Agent's own tools (for example screenshots fed back from a
// capture tool). Images the owner typed into the task session (user items without a tool call id)
// are not Agent products and are excluded. A nil image payload still counts when the node marked
// it lazy.
func CountTurnImages(items []proto.Item) int {
	n := 0
	for _, it := range items {
		if it.Image == nil {
			continue
		}
		if it.Role == "user" && it.ToolUseID == "" {
			continue
		}
		n++
	}
	if n > HandoffImageLimit {
		return HandoffImageLimit
	}
	return n
}

// MissingHandoffHint builds the advisory task_review result suffix when the owner-facing decision
// carries no screenshots but the task's latest Agent handoff returned images. It never blocks the
// call or attaches anything. attached is the number of screenshots the caller supplied.
func MissingHandoffHint(attached, returned int) string {
	if attached > 0 || returned <= 0 {
		return ""
	}
	n := returned
	word := "image"
	if n != 1 {
		word = "images"
	}
	return fmt.Sprintf("\n\nVisual evidence reminder: this task's latest Agent handoff returned %d %s that are not attached. "+
		"Use visual_evidence.screenshots to attach them (paths the hub can read, or img_key/preview_url) and call task_review again; "+
		"this reminder does not block the card and nothing was attached automatically.", n, word)
}

// MissingHandoffHintForCheck is the same reminder for an accepted user_check review, which routes
// attachments through a needs_user review or the task-scoped evidence import.
func MissingHandoffHintForCheck(attached, returned int) string {
	if attached > 0 || returned <= 0 {
		return ""
	}
	n := returned
	word := "image"
	if n != 1 {
		word = "images"
	}
	return fmt.Sprintf("\n\nVisual evidence reminder: this task's latest Agent handoff returned %d %s that are not attached to the verification card. "+
		"Attach them with visual_evidence on a needs_user task_review (or todo_evidence_add) before asking the owner to verify; "+
		"this reminder does not block the review and nothing was attached automatically.", n, word)
}

// HandoffHint counts the Agent-returned images in its latest turn and returns the advisory
// missing-evidence suffix, or "" when screenshots are already attached or no images were returned.
func HandoffHint(items []proto.Item, hasScreenshots, check bool) string {
	if hasScreenshots {
		return ""
	}
	n := CountTurnImages(items)
	if check {
		return MissingHandoffHintForCheck(0, n)
	}
	return MissingHandoffHint(0, n)
}
