package proto

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"strings"
	"unicode/utf8"
)

const maxEditedExecutionErrorBytes = 16000

// PlainAllowWithEditedText reports whether r is only an Allow with edited_text (plus optional selected_sender and
// voice-gate metadata validated separately by the server). Such an answer is valid only on a card whose EditableText
// says its asker can apply the edit; every other answer field would make it a different action.
func (r Resolution) PlainAllowWithEditedText() bool {
	if r.Allow == nil || !*r.Allow || r.EditedText == "" {
		return false
	}
	r.Allow, r.EditedText, r.SelectedSender = nil, "", ""
	r.AckHardBlocks, r.ApprovedTextSHA256, r.EditReason = false, "", ""
	return reflect.ValueOf(r).IsZero()
}

// DraftSHA256 returns the lowercase hex SHA-256 digest of text after normalizing CRLF and CR line endings to LF.
func DraftSHA256(text string) string {
	norm := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// EditedExecutionErrorNotice returns a concise notice preserving the owner's approved edited_text when downstream
// execution fails, so any retry after fixing parameters reuses the owner's edited text instead of reverting to the
// original draft. Returns "" when editedText is blank.
func EditedExecutionErrorNotice(editedText string) string {
	clean := strings.ToValidUTF8(editedText, "")
	clean = strings.ReplaceAll(clean, "\x00", "")
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	if strings.TrimSpace(clean) == "" {
		return ""
	}
	truncated := false
	if len(clean) > maxEditedExecutionErrorBytes {
		clean = truncateUTF8Bytes(clean, maxEditedExecutionErrorBytes)
		truncated = true
	}
	var b strings.Builder
	b.WriteString("Note: The owner approved this call with edited text. If you retry after fixing parameters, you MUST reuse the owner's edited text below rather than reverting to the original draft:\n")
	b.WriteString(clean)
	if truncated {
		b.WriteString("\n…(truncated)")
	}
	return b.String()
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
