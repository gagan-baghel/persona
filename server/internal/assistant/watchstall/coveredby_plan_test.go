package watchstall

import (
	"testing"
	"time"
)

// TestPlansForSourcesFiresOnceThenDedups is the service-level dedup contract in miniature: a
// long-parked target yields one plan per source; once the marker is recorded the same episode
// yields none. A new progress episode (new baseline) is allowed one more revisit.
func TestPlansForSourcesFiresOnceThenDedups(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	parkAt := now.Add(-7 * time.Hour)
	ids := []string{"todo_s1", "todo_s2"}
	recorded := map[string]bool{}
	record := func(key string) bool { return recorded[key] }

	first := PlansForSources("todo_t", parkAt, parkAt, now, true, false, ids, record, DefaultHealthAfter)
	if len(first) != 2 {
		t.Fatalf("first pass plans = %d, want 2", len(first))
	}
	for _, p := range first {
		if p.Reason() != ReasonLongPark || p.Hours() < 7 {
			t.Fatalf("plan = %+v, want long_park/7h+", p)
		}
		if p.Key() != MarkerKey("todo_t", p.SourceID(), parkAt) {
			t.Fatalf("plan key %q does not match episode marker", p.Key())
		}
		recorded[p.Key()] = true // the root persists the marker after enqueue
	}
	second := PlansForSources("todo_t", parkAt, parkAt, now.Add(time.Minute), true, false, ids, record, DefaultHealthAfter)
	if len(second) != 0 {
		t.Fatalf("after markers recorded, second pass plans = %d, want 0", len(second))
	}

	// A re-park writes a new parkAt: that is a new stagnation episode and may be revisited once more,
	// even though the old episode's marker is recorded.
	newParkAt := now.Add(7*time.Hour + time.Hour)
	later := now.Add(7*time.Hour + DefaultHealthAfter + time.Hour)
	fourth := PlansForSources("todo_t", newParkAt, newParkAt, later, true, false, ids, record, DefaultHealthAfter)
	if len(fourth) != 2 {
		t.Fatalf("a new park episode plans = %d, want 2", len(fourth))
	}
	for _, p := range fourth {
		if p.Key() != MarkerKey("todo_t", p.SourceID(), newParkAt) {
			t.Fatalf("new episode key %q not anchored at new parkAt", p.Key())
		}
	}
	// Without a new park/progress episode the same long park stays de-duplicated forever.
	if again := PlansForSources("todo_t", parkAt, parkAt, later, true, false, ids, record, DefaultHealthAfter); len(again) != 0 {
		t.Fatalf("same park episode must stay de-duplicated, got %d", len(again))
	}
}

func TestPlansForSourcesSkipsRecordedAndEmpty(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	idle := now.Add(-8 * time.Hour)
	recorded := map[string]bool{MarkerKey("t", "s1", idle): true}
	plans := PlansForSources("t", idle, time.Time{}, now, false, false, []string{"s1", "s2"},
		func(k string) bool { return recorded[k] }, DefaultHealthAfter)
	if len(plans) != 1 || plans[0].SourceID() != "s2" {
		t.Fatalf("plans = %+v, want only unrecorded s2", plans)
	}
	if PlansForSources("t", idle, time.Time{}, now, false, true, []string{"s1"}, nil, DefaultHealthAfter) != nil {
		t.Fatal("terminal target must produce no health plans")
	}
	if PlansForSources("t", time.Time{}, time.Time{}, now, false, false, []string{"s1"}, nil, DefaultHealthAfter) != nil {
		t.Fatal("zero baseline must produce no plans")
	}
}
