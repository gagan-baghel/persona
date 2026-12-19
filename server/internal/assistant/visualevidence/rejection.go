// Package visualevidence holds the deterministic rejection policy and path safety for structured
// visual evidence attached to needs_user decisions (#28548): classifying a screenshot whose bytes
// could not be prepared (outside the allowed roots, unreadable, too large, wrong type), validating
// its path syntax, and wording the Agent-facing warning. It holds no Service state, declares no
// record type and performs no upload or RPC; the assistant root package owns the screenshot
// struct, the bounded reads, privacy gate and persistence, and calls these pure functions.
//
//persona:layer library
package visualevidence

import (
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/decisionformat"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// MaxScreenshots is the maximum number of screenshots one decision carries.
const MaxScreenshots = 4

// LabelMaxRunes caps a screenshot label in the tool-result warning.
const LabelMaxRunes = 60

// PathMaxBytes bounds a raw image path before any filesystem access.
const PathMaxBytes = 512

// RejectCodes are the per-screenshot read rejections reported by the image reader (#28548):
// the path is outside every allowed root, the file cannot be read, it exceeds the size cap, or
// its bytes are not a supported image. The card marks each such item "image unavailable" and the
// task_review result names it. timeout and upload_failed are deliberately absent: those are
// transient and keep the existing retry/preview fallback. The codes are stable machine tokens;
// user-facing wording goes through English sentences that never include the raw path or machine
// id.
var RejectCodes = map[string]bool{
	"invalid_path":           true,
	"invalid_format":         true,
	"too_large":              true,
	"read_failed":            true,
	"todo_image_unavailable": true,
}

// RejectCode returns the deterministic rejection code for a screenshot that never produced an
// img_key, or "" when it is usable, already uploaded, or failed transiently.
func RejectCode(imgKey, uploadError string) string {
	if botcard.ValidImageKey(strings.TrimSpace(imgKey)) {
		return ""
	}
	code := strings.TrimSpace(uploadError)
	if RejectCodes[code] {
		return code
	}
	return ""
}

// ReasonEnglish is the Agent-facing explanation of a rejection code. It is deliberately generic:
// the label names the item, the code names the class, and no filesystem path is echoed.
func ReasonEnglish(code string) string {
	switch code {
	case "invalid_path":
		return "its path is outside the task agent's working directory and the hub artifact root"
	case "invalid_format":
		return "the file is not a supported PNG, JPEG, WebP or GIF image"
	case "too_large":
		return "the image exceeds the size limit"
	case "read_failed":
		return "the image file could not be read"
	case "todo_image_unavailable":
		return "the to-do image could not be read"
	default:
		return "the image could not be prepared"
	}
}

// ShotFields reads one screenshot's label, img_key and stored upload error. The root supplies it
// so this package needs no screenshot record type.
type ShotFields func(i int) (label, imgKey, uploadError string)

// RejectionNotice builds the task_review tool-result warning listing every deterministically
// rejected screenshot by label and reason. It returns "" when none was rejected; it never contains
// paths or machine ids. The wording states the marker the card carries without claiming the card
// was already sent (a can_wait hold or an unavailable bot sends it later).
func RejectionNotice(count int, fields ShotFields) string {
	var items []string
	for i := 0; i < count && i < MaxScreenshots; i++ {
		label, imgKey, uploadError := fields(i)
		code := RejectCode(imgKey, uploadError)
		if code == "" {
			continue
		}
		label = decisionformat.ClipWordSafe(textfmt.OneLine(label), LabelMaxRunes)
		if label == "" {
			label = fmt.Sprintf("screenshot %d", i+1)
		}
		items = append(items, fmt.Sprintf("%q — %s", label, ReasonEnglish(code)))
	}
	if len(items) == 0 {
		return ""
	}
	return fmt.Sprintf("\n\nVisual evidence warning: %d screenshot(s) could not be attached to the decision card: %s. "+
		"Each dropped item is marked \"Image unavailable\" next to its label; the decision itself is unaffected. "+
		"To show the image, write it under the task agent's working directory or the hub artifact root "+
		"(or pass a valid img_key/preview_url) and call task_review again.",
		len(items), strings.Join(items, "; "))
}

// ViewPlacement reports the sanitized client-view placement for one screenshot: a deterministic
// reject is flagged unavailable and gets no image FileIndex; otherwise a non-empty path keeps its
// 1-based file index. A valid img_key or preview still renders independently of FileIndex.
func ViewPlacement(imgKey, uploadError, path string, index int) (unavailable bool, fileIndex int) {
	if RejectCode(imgKey, uploadError) != "" {
		return true, 0
	}
	if strings.TrimSpace(path) != "" {
		return false, index + 1
	}
	return false, 0
}
