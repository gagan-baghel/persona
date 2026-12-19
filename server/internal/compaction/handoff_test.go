package compaction_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/segmentrotate"
	"github.com/nwverse/persona/server/internal/textfmt"
)

func TestOversizedHandoffSummaryStaysUTF8SafeAndMonotonic(t *testing.T) {
	oversized := "<summary>\n## Decisions\n" +
		strings.Repeat("追加结论 appendix ", 2000) + // i18n-ignore: multilingual UTF-8 budget fixture.
		"\n## Next Steps\n- UNIQUE_OVERSIZED_NODE_TAIL\n</summary>"
	if len(oversized) <= textfmt.HandoffSummaryMaxBytes {
		t.Fatalf("oversized fixture must exceed 24 KiB, got %d bytes", len(oversized))
	}

	budgets := []int{12000, 16000, 20000, textfmt.HandoffSummaryMaxBytes}
	previous := -1
	for _, budget := range budgets {
		got := textfmt.ClipHandoffSummaryBytes(oversized, budget)
		if len(got) > budget || !utf8.ValidString(got) {
			t.Fatalf("budget=%d produced %d bytes, valid UTF-8=%v", budget, len(got), utf8.ValidString(got))
		}
		if len(got) < previous {
			t.Fatalf("non-monotonic output at budget=%d: %d bytes after %d", budget, len(got), previous)
		}
		previous = len(got)
	}

	_, _, bounded, _, partial := segmentrotate.BoundHandoff("claude", "test-model", oversized, nil, false)
	if !partial {
		t.Fatal("an oversized summary must mark the handoff partial")
	}
	if len(bounded) > segmentrotate.SummaryMaxBytes || !utf8.ValidString(bounded) {
		t.Fatalf("BoundHandoff violated the summary ceiling: %d bytes, valid UTF-8=%v", len(bounded), utf8.ValidString(bounded))
	}
	if !strings.HasSuffix(bounded, "…") {
		t.Fatalf("oversized core summary should end with the clipping ellipsis, got %q", bounded[max(0, len(bounded)-20):])
	}
}
