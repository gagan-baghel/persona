package segmentrotate

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// segmentMixedLanguageSummary stays above the retired 12,000-rune gate and below the shared 24 KiB byte ceiling.
func segmentMixedLanguageSummary() string {
	return "<summary>\n## Decisions\n" +
		strings.Repeat("决定继续 decision ", 1050) + // i18n-ignore: multilingual UTF-8 budget fixture.
		"\n## Active Tasks\n- Keep the final section intact.\n" +
		"\n## Next Steps\n- UNIQUE_SEGMENT_RUNE_GATE_TAIL\n</summary>"
}

func TestBoundAndRenderPreserveMixedLanguageSummaryAboveRuneGate(t *testing.T) {
	summary := segmentMixedLanguageSummary()
	if runes := utf8.RuneCountInString(summary); runes <= 12000 {
		t.Fatalf("fixture must exceed 12,000 runes, got %d", runes)
	}
	if len(summary) >= SummaryMaxBytes {
		t.Fatalf("fixture must stay below %d bytes, got %d", SummaryMaxBytes, len(summary))
	}

	launcher, model, outSummary, recent, partial := BoundHandoff("claude", "test-model", summary, nil, false)
	if partial {
		t.Fatal("an in-budget summary must not mark the handoff partial")
	}
	if outSummary != summary || !strings.HasSuffix(outSummary, "</summary>") {
		t.Fatalf("BoundHandoff did not preserve the summary exactly: got %d bytes, want %d", len(outSummary), len(summary))
	}
	if recent != nil {
		t.Fatalf("unexpected recent turns: %+v", recent)
	}

	rendered := RenderBoundedHandoff("en", launcher, model, summary, nil, "", false, "continue")
	prefix := strings.TrimSuffix(rendered, "continue")
	if !strings.Contains(prefix, summary) || !strings.Contains(prefix, "UNIQUE_SEGMENT_RUNE_GATE_TAIL") {
		t.Fatal("RenderBoundedHandoff lost part of the intact summary")
	}
	if strings.Contains(prefix, "Some history is unavailable.") {
		t.Fatal("rendered handoff marked an intact summary as partial")
	}
	if len(prefix) > BlockMaxBytes || !utf8.ValidString(rendered) {
		t.Fatalf("rendered block exceeded its envelope: %d > %d bytes, valid UTF-8=%v", len(prefix), BlockMaxBytes, utf8.ValidString(rendered))
	}
	if !strings.HasSuffix(rendered, "\ncontinue") {
		t.Fatal("RenderBoundedHandoff altered the user's message")
	}
}
