package writers

import (
	"strings"
	"testing"
	"time"
)

func TestLiveTitleDueWithoutRecentMeeting(t *testing.T) {
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	now := start.Add(5 * time.Minute)
	// An all-day recording keeps its day's name.
	if liveTitleDue(&Recording{Kind: RecordingDay, AITitle: "x", Chars: 5000}, now) {
		t.Error("a day recording is due a live title")
	}
	// A lost phone's recording is left as it is.
	if liveTitleDue(&Recording{Chars: 5000, Updated: now.Add(-13 * time.Hour)}, now) {
		t.Error("a recording with no upload for 13 hours is due a live title")
	}
}

func TestLiveTitleLines(t *testing.T) {
	if got := headAndTail(strings.Repeat("a", 10)+strings.Repeat("b", 10), 3, 4); got != "aaa\n…（中间省略）…\nbbbb" {
		t.Errorf("headAndTail %q", got)
	}
	if got := titleLine("  “**导出**  上限” "); got != "导出 上限" {
		t.Errorf("titleLine %q", got)
	}
	if got := titleLine(strings.Repeat("长", 80)); len([]rune(got)) != titleRunes || !strings.HasSuffix(got, "…") {
		t.Errorf("a long title: %q", got)
	}
}
