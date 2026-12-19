package keptwatch

import (
	"testing"
	"time"
)

// A sender wakes at most two conversations within the window; a third and later are kept for their receivers, a
// conversation already woken still wakes, another sender is counted apart, and the window passing frees it again.
func TestConversationSendFanoutKeepsABroadcastQuiet(t *testing.T) {
	var f Woken
	now := time.Now()
	for _, c := range []struct {
		name           string
		sender, target string
		at             time.Duration
		want           bool
	}{
		{"first", "main", "lead1", 0, true},
		{"second", "main", "lead2", time.Minute, true},
		{"third", "main", "lead3", 2 * time.Minute, false},
		{"fourth", "main", "lead4", 3 * time.Minute, false},
		{"one already woken", "main", "lead1", 4 * time.Minute, true},
		{"another sender", "lead1", "lead2", 4 * time.Minute, true},
		{"the window passed for the first two", "main", "lead3", 12 * time.Minute, true},
	} {
		if got := f.Admit(c.sender, c.target, now.Add(c.at)); got != c.want {
			t.Errorf("%s: admit %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNextFanoutSlotSpreadsBurstsAcrossWindows(t *testing.T) {
	t0 := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	actual := map[string]time.Time{
		"lead1": t0,
		"lead2": t0.Add(time.Minute),
	}
	var waits []Queued
	// 3rd target waits for lead1 to expire (t0 + 10m).
	at3 := NextSlot(actual, waits, "", time.Time{}, t0.Add(2*time.Minute))
	if !at3.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("lead3 at = %v, want %v", at3, t0.Add(10*time.Minute))
	}
	waits = append(waits, NewQueued("w3", "lead3", at3, false))

	// 4th target waits for lead2 to expire (t0 + 11m), behind lead3.
	at4 := NextSlot(actual, waits, "", time.Time{}, t0.Add(3*time.Minute))
	if !at4.Equal(t0.Add(11 * time.Minute)) {
		t.Fatalf("lead4 at = %v, want %v", at4, t0.Add(11*time.Minute))
	}
	waits = append(waits, NewQueued("w4", "lead4", at4, false))

	// 5th target waits for lead3 to expire (t0 + 20m): deferred wakes count against the cap.
	at5 := NextSlot(actual, waits, "", time.Time{}, t0.Add(4*time.Minute))
	if !at5.Equal(t0.Add(20 * time.Minute)) {
		t.Fatalf("lead5 at = %v, want %v", at5, t0.Add(20*time.Minute))
	}
	waits = append(waits, NewQueued("w5", "lead5", at5, false))

	// 6th target waits for lead4 to expire (t0 + 21m).
	at6 := NextSlot(actual, waits, "", time.Time{}, t0.Add(5*time.Minute))
	if !at6.Equal(t0.Add(21 * time.Minute)) {
		t.Fatalf("lead6 at = %v, want %v", at6, t0.Add(21*time.Minute))
	}

	// If lead3 woke early and left the queue, a new target still goes to the back of the queue (>= lead4's 11m).
	atAfterDrop := NextSlot(actual, waits[1:2], "", time.Time{}, t0.Add(5*time.Minute))
	if atAfterDrop.Before(at4) {
		t.Fatalf("new target jumped ahead of lead4: got %v < %v", atAfterDrop, at4)
	}

	// Rescheduling an earlier wait (w3) due to slight jitter must not push it behind a later wave (w5).
	atJitter := NextSlot(actual, waits, "w3", at3, t0.Add(9*time.Minute+59*time.Second))
	if !atJitter.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("jitter reschedule pushed w3 to %v, want %v", atJitter, t0.Add(10*time.Minute))
	}

	// A claimed wait whose target already woke has taken its slot, so it does not count again.
	claimed := []Queued{NewQueued("w2", "lead2", t0.Add(11*time.Minute), true)}
	if at := NextSlot(actual, claimed, "", time.Time{}, t0.Add(2*time.Minute)); !at.Equal(t0.Add(10 * time.Minute)) {
		t.Fatalf("a claimed wait counted twice: %v", at)
	}

	// After a long outage where two deferred wakes just fired at t0+35m, overdue remaining waits still pace by window.
	outageNow := t0.Add(35 * time.Minute)
	outageActual := map[string]time.Time{"lead3": outageNow, "lead4": outageNow}
	overdue := []Queued{NewQueued("w5", "lead5", t0.Add(20*time.Minute), false), NewQueued("w6", "lead6", t0.Add(21*time.Minute), false)}
	at7 := NextSlot(outageActual, overdue, "", time.Time{}, outageNow)
	if !at7.Equal(outageNow.Add(20 * time.Minute)) {
		t.Fatalf("post-outage lead7 at = %v, want %v", at7, outageNow.Add(20*time.Minute))
	}
}
