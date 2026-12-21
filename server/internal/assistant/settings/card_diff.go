package settings

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

type CardDiff = assistantwire.CardDiff
type CardDiffLabels = assistantwire.CardDiffLabels
type CardDiffGroup = assistantwire.CardDiffGroup
type CandidateDiff = assistantwire.CandidateDiff
type CardDiffField = assistantwire.CardDiffField

// ShortApprovalID identifies an unnamed item without showing its full long identifier.
func ShortApprovalID(id string) string {
	return textfmt.Clip(id, 12)
}

func DiffLabel(l i18n.Lang, label string) string {
	return i18n.T(l, "assistant-settings_diff."+label)
}

func NewCardDiff(l i18n.Lang, groups []CardDiffGroup) *CardDiff {
	if len(groups) == 0 {
		return nil
	}
	return &CardDiff{Version: 1, Groups: groups, Labels: CardDiffLabels{
		Order: DiffLabel(l, "order"), Model: DiffLabel(l, "model_launcher"),
		Effort: DiffLabel(l, "effort"), Permission: DiffLabel(l, "permission"), Details: DiffLabel(l, "full_model_ids"),
	}}
}

func DiffField(label, before, after string) CardDiffField {
	return CardDiffField{Label: label, Before: before, After: &after}
}

func DiffDefault(l i18n.Lang, value string) string {
	if value == "" {
		return DiffLabel(l, "unspecified")
	}
	return value
}

func DiffPermission(l i18n.Lang, value string) string {
	if value == "bypassPermissions" {
		return DiffLabel(l, "bypass")
	}
	return DiffDefault(l, value)
}

func DiffEffort(l i18n.Lang, value string) string {
	switch value {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return DiffLabel(l, "effort_"+value)
	default:
		return DiffDefault(l, value)
	}
}

// WithCardDiff adds display data while retaining the existing text or set-value preview.
func WithCardDiff(p *Preview, diff *CardDiff, footer string) *Preview {
	if diff == nil {
		return p
	}
	var result Preview
	if p != nil {
		result = *p
	}
	shown := *diff
	shown.Context = strings.TrimSpace(footer)
	result.diff = &shown
	return &result
}

// CompactCardDiff reuses the short non-sensitive before/after text on existing settings.
// Long text keeps the existing text diff and detail paths.
func CompactCardDiff(l i18n.Lang, title, before, after, note string) *CardDiff {
	const maxRunes = 80
	if before == after || strings.ContainsAny(before+after, "\r\n") ||
		utf8.RuneCountInString(before) > maxRunes || utf8.RuneCountInString(after) > maxRunes {
		return nil
	}
	if before == "" {
		before = DiffLabel(l, "empty")
	}
	if after == "" {
		after = DiffLabel(l, "empty")
	}
	return NewCardDiff(l, []CardDiffGroup{{Title: title, Note: note, Fields: []CardDiffField{
		DiffField(DiffLabel(l, "value"), before, after),
	}}})
}

func cardDiffJSON(diff *CardDiff) json.RawMessage {
	if diff == nil {
		return nil
	}
	data, err := json.Marshal(diff)
	if err != nil || len(data) > maxSettingPreviewBytes {
		return nil
	}
	return data
}
