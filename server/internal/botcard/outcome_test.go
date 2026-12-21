package botcard

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestWithdrawnAndUncertainFailedClosedOutcomes(t *testing.T) {
	if got := EndedToastType("withdrawn"); got != "warning" {
		t.Fatalf("EndedToastType(withdrawn) = %q, want warning", got)
	}
	if got := EndedKey("cancelled", "withdrawn"); got != "withdrawn" {
		t.Fatalf("EndedKey(cancelled, withdrawn) = %q, want withdrawn", got)
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		for _, key := range []string{"assistant-feishu_cards.card_withdrawn", "assistant-answered.ended_failed"} {
			text := i18n.T(lang, key)
			if ClosedOutcomeApplied(lang, text) {
				t.Fatalf("ClosedOutcomeApplied(%q, %q) = true, want false", lang, key)
			}
			if md := ClosedOutcomeMarkdown(lang, text); strings.Contains(md, "✓") {
				t.Fatalf("ClosedOutcomeMarkdown(%q, %q) = %q must not contain checkmark", lang, key, md)
			}
			if note := ClosedOutcomeNote(lang, text); strings.Contains(note, "✓") {
				t.Fatalf("ClosedOutcomeNote(%q, %q) = %q must not contain checkmark", lang, key, note)
			}
		}
	}
}
