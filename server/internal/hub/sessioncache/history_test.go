package sessioncache

import (
	"testing"
	"time"
)

// HistoryReads must keep granting the sessions a large backfill just gave: at capacity it evicts the oldest
// grants instead of resetting the whole map (which would 404 the extension's item reads for earlier rows).
func TestHistoryReadsEvictsOldestAtCapacity(t *testing.T) {
	oldMax := HistoryReadMax
	HistoryReadMax = 4
	t.Cleanup(func() { HistoryReadMax = oldMax })

	r := &HistoryReads{}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	// Four fresh grants, oldest first.
	r.Remember("m", "oldest", now.Add(-4*time.Hour))
	r.Remember("m", "second", now.Add(-3*time.Hour))
	r.Remember("m", "third", now.Add(-2*time.Hour))
	r.Remember("m", "fourth", now.Add(-1*time.Hour))
	if len(r.at) != 4 {
		t.Fatalf("map size = %d, want 4", len(r.at))
	}
	// A fifth grant makes room by evicting the oldest only.
	r.Remember("m", "newest", now)
	if len(r.at) != 4 {
		t.Fatalf("map size after eviction = %d, want 4", len(r.at))
	}
	if r.Readable("m", "oldest", now) {
		t.Error("the oldest grant must be evicted")
	}
	for _, sid := range []string{"second", "third", "fourth", "newest"} {
		if !r.Readable("m", sid, now) {
			t.Errorf("grant for %s must survive", sid)
		}
	}
	// Refreshing an existing key at capacity must not evict anything.
	r.Remember("m", "second", now)
	if !r.Readable("m", "second", now) || !r.Readable("m", "third", now) || !r.Readable("m", "newest", now) {
		t.Error("refreshing an existing grant must keep the map stable")
	}
	// Expired grants are swept before the oldest-eviction path.
	r.Remember("m", "expired", now.Add(-HistoryKeep-time.Hour))
	r.Remember("m", "fresher", now)
	if r.Readable("m", "expired", now) {
		t.Error("an expired grant must not be readable")
	}
}

// A history grant expires after HistoryKeep; the live-list path is unaffected by the map.
func TestHistoryReadsExpiry(t *testing.T) {
	r := &HistoryReads{}
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	r.Remember("m", "sid", now)
	if !r.Readable("m", "sid", now.Add(HistoryKeep-time.Minute)) {
		t.Error("grant inside the keep window must be readable")
	}
	if r.Readable("m", "sid", now.Add(HistoryKeep+time.Minute)) {
		t.Error("grant past the keep window must not be readable")
	}
	if r.Readable("other-machine", "sid", now) {
		t.Error("grants are keyed by machine")
	}
}
