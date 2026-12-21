package searchindex

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestSearchTimestampCorrectionRewritesStoredTime verifies that a timestamp correction (same content digest, but the
// source timestamp moves across a day) is detected separately from the content checksum and rewritten. The digest
// format intentionally excludes the timestamp, so timestamp parity is compared at database (microsecond) precision.
func TestSearchTimestampCorrectionRewritesStoredTime(t *testing.T) {
	c, h, feed, st := indexRig(t, "trip")
	feed.page = 50
	day1 := time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)
	day2 := day1.Add(24 * time.Hour) // a cross-day correction, same body
	mk := func(ts time.Time) proto.Item {
		return proto.Item{ID: "m1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "same body words", TS: ts}
	}
	feed.history["trip"] = "h1"
	feed.items["trip"] = []proto.Item{mk(day1)}
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.AfterSeq == 1
	})
	rows := st.rows(true, "trip")
	if len(rows) != 1 || !rows[0].TS.Equal(day1) {
		t.Fatalf("initial stored TS = %v, want %v (rows=%+v)", rows, day1, rows)
	}

	// Correct only the timestamp; body and checksum are unchanged.
	feed.items["trip"] = []proto.Item{mk(day2)}
	feed.history["trip"] = "h2"
	h.mu.Lock()
	h.list[0].Rev = 2
	h.mu.Unlock()
	runSweeps(t, c, func() bool {
		rows := st.rows(true, "trip")
		return len(rows) == 1 && rows[0].TS.Equal(day2)
	})
	rows = st.rows(true, "trip")
	if !rows[0].TS.Equal(day2) {
		t.Fatalf("corrected timestamp not rewritten: stored TS=%v want %v", rows[0].TS, day2)
	}
}

// TestSameSearchTimestampDatabasePrecision pins the comparison to Postgres timestamptz microsecond precision:
// sub-microsecond nanos are rounded away by the database and must not look like a divergence.
func TestSameSearchTimestampDatabasePrecision(t *testing.T) {
	base := time.Date(2026, 12, 10, 8, 30, 0, 123456789, time.UTC)
	// Postgres rounds timestamptz to microseconds on store, so the read-back is the rounded value.
	stored := base.Round(time.Microsecond)
	if !sameSearchTimestamp(stored, base) {
		t.Fatal("a sub-microsecond rounding difference must compare equal at database precision")
	}
	if sameSearchTimestamp(stored, base.Add(24*time.Hour)) {
		t.Fatal("a cross-day timestamp difference must compare unequal")
	}
	if !sameSearchTimestamp(time.Time{}, time.Time{}) {
		t.Fatal("two zero timestamps must compare equal")
	}
}
