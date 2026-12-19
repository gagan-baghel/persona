package inboxread

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func tv(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func TestSnapshotFollowingSortsCapsAndClips(t *testing.T) {
	loc := time.UTC
	earliest := tv(t, "2026-12-17T08:00:00Z")
	mid := tv(t, "2026-12-17T09:00:00Z")
	latest := tv(t, "2026-12-17T10:00:00Z")
	views := []FollowView{
		NewFollowView("no-check", "no-check", "Where", "waiting", true, false, false, nil, nil),
		NewFollowView("late", "late", "W", "waiting", true, false, false, &assistantwire.InboxFollow{CheckAt: &latest, Who: "w"}, nil),
		NewFollowView("early", "early", "W", "follow_up_ask", true, true, false, &assistantwire.InboxFollow{CheckAt: &earliest}, nil),
		NewFollowView("mid", "mid", "W", "check_due", true, false, true, &assistantwire.InboxFollow{CheckAt: &mid}, nil),
	}
	rows, total := SnapshotFollowing(views, loc)
	if total != 4 {
		t.Fatalf("total = %d, want 4", total)
	}
	if len(rows) != 4 {
		t.Fatalf("rows = %d, want 4 (under cap)", len(rows))
	}
	if rows[0].Title != "early" || !rows[0].FollowUpAsk {
		t.Fatalf("first row = %+v, want early follow_up_ask", rows[0])
	}
	if rows[1].Title != "mid" || !rows[1].CheckDue {
		t.Fatalf("second row = %+v, want mid check_due", rows[1])
	}
	if rows[2].Title != "late" {
		t.Fatalf("third row = %+v, want late", rows[2])
	}
	if rows[3].Title != "no-check" {
		t.Fatalf("last row = %+v, want nil-check last", rows[3])
	}
	if !rows[0].CheckAt.Equal(earliest) {
		t.Fatalf("check at = %v want %v", rows[0].CheckAt, earliest)
	}
}

func TestSnapshotFollowingCapsFiveButCountsAll(t *testing.T) {
	views := make([]FollowView, 7)
	for i := range views {
		at := tv(t, "2026-12-17T08:00:00Z").Add(time.Duration(i) * time.Hour)
		views[i] = NewFollowView("id", "title", "", "waiting", true, false, false, &assistantwire.InboxFollow{CheckAt: &at}, nil)
	}
	rows, total := SnapshotFollowing(views, time.UTC)
	if total != 7 || len(rows) != 5 {
		t.Fatalf("total=%d rows=%d, want 7/5", total, len(rows))
	}
}

func TestSnapshotFollowingClipsAndOneLines(t *testing.T) {
	runes := make([]rune, 100)
	for i := range runes {
		runes[i] = 'a'
	}
	long := string(runes)
	views := []FollowView{NewFollowView("id", long, "  two   lines\nhere ", "waiting", true, false, false,
		&assistantwire.InboxFollow{Who: long, Next: long}, nil)}
	rows, _ := SnapshotFollowing(views, time.UTC)
	if len([]rune(rows[0].Title)) != 61 { // 60 runes plus the ellipsis
		t.Fatalf("title clip runes = %d", len([]rune(rows[0].Title)))
	}
	if rows[0].Where != "two lines here" {
		t.Fatalf("where oneline = %q", rows[0].Where)
	}
	if len([]rune(rows[0].Who)) != 41 || len([]rune(rows[0].Next)) != 81 {
		t.Fatalf("who/next clip runes = %d/%d", len([]rune(rows[0].Who)), len([]rune(rows[0].Next)))
	}
}

func TestBriefSignalsAreIndependent(t *testing.T) {
	at := tv(t, "2026-12-17T08:00:00Z")
	since := tv(t, "2026-12-17T07:00:00Z")
	follow := &assistantwire.InboxFollow{Who: "w", Next: "n", CheckAt: &at}
	views := []FollowView{NewFollowView("id", "t", "", "waiting", true, false, false, follow, &since)}
	signals := BriefSignals(views)
	if len(signals) != 1 || signals[0].ID != "id" || !signals[0].Open {
		t.Fatalf("signal = %+v", signals)
	}
	if signals[0].CheckAt == nil || !signals[0].CheckAt.Equal(at) {
		t.Fatal("check at not copied")
	}
	if signals[0].WaitingSince == nil || !signals[0].WaitingSince.Equal(since) {
		t.Fatal("waiting since not copied")
	}
	*signals[0].CheckAt = time.Time{}
	*signals[0].WaitingSince = time.Time{}
	if follow.CheckAt.IsZero() {
		t.Fatal("mutating signal time reached the view's follow")
	}
}
