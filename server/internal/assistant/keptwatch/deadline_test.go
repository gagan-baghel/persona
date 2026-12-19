package keptwatch

import (
	"strings"
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }

// `wake_by` parsing and argument validation, including every rejected combination and the default modes.
func TestParseAndValidateWakeBy(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	pst := time.FixedZone("PST", -8*60*60)

	parseOK := []struct {
		raw  string
		loc  *time.Location
		want time.Time
	}{
		{"30m", nil, now.Add(30 * time.Minute)},
		{"4h", nil, now.Add(4 * time.Hour)},
		{"1d", nil, now.Add(24 * time.Hour)},
		{"2D", nil, now.Add(48 * time.Hour)},
		{"1m", nil, now.Add(time.Minute)},
		{"2026-12-07T09:00:00-08:00", nil, time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC)},
		{"2026-12-07 09:00", pst, time.Date(2026, 12, 7, 17, 0, 0, 0, time.UTC)},
		{"2026-12-07T09:00:05", time.UTC, time.Date(2026, 12, 7, 9, 0, 5, 0, time.UTC)},
	}
	for _, tc := range parseOK {
		got, err := ParseWakeBy(tc.raw, now, tc.loc)
		if err != nil {
			t.Errorf("ParseWakeBy(%q): unexpected error %v", tc.raw, err)
			continue
		}
		if !got.Equal(tc.want) {
			t.Errorf("ParseWakeBy(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	parseBad := []string{"", "30s", "59s", "7d", "8d", "2026-12-06T11:59:00Z", "not-a-time", "tomorrow"}
	for _, raw := range parseBad {
		if _, err := ParseWakeBy(raw, now, time.UTC); err == nil {
			t.Errorf("ParseWakeBy(%q) expected an error (bounds/syntax)", raw)
		}
	}

	// Default mode truth table.
	mode, at, err := ValidateWakeArgs(nil, "", "", now, time.UTC)
	if err != nil || mode != WakeImmediate || !at.IsZero() {
		t.Fatalf("omitted wake/wake_by = mode %v at %v err %v, want WakeImmediate", mode, at, err)
	}
	mode, _, err = ValidateWakeArgs(boolPtr(false), "", "", now, time.UTC)
	if err != nil || mode != WakeNever {
		t.Fatalf("wake:false without wake_by = mode %v err %v, want WakeNever", mode, err)
	}
	mode, _, err = ValidateWakeArgs(boolPtr(true), "", "", now, time.UTC)
	if err != nil || mode != WakeImmediate {
		t.Fatalf("wake:true without wake_by = mode %v err %v, want WakeImmediate", mode, err)
	}

	// wake_by with wake omitted or false is the deadline mode.
	for _, wake := range []*bool{nil, boolPtr(false)} {
		mode, at, err := ValidateWakeArgs(wake, "4h", "", now, time.UTC)
		if err != nil {
			t.Fatalf("wake=%v wake_by=4h: %v", wake, err)
		}
		if mode != WakeByDeadline || !at.Equal(now.Add(4*time.Hour)) {
			t.Fatalf("wake=%v wake_by=4h: mode %v at %v, want WakeByDeadline +4h", wake, mode, at)
		}
	}

	// Conflicting combinations are rejected with actionable English messages.
	if _, _, err := ValidateWakeArgs(boolPtr(true), "4h", "", now, time.UTC); err == nil ||
		!strings.Contains(err.Error(), "cannot combine wake: true with wake_by") {
		t.Fatalf("wake:true + wake_by must be rejected, got %v", err)
	}
	if _, _, err := ValidateWakeArgs(nil, "4h", "the owner's exact words", now, time.UTC); err == nil ||
		!strings.Contains(err.Error(), "a quote hands on the owner's request") {
		t.Fatalf("quote + wake_by must be rejected, got %v", err)
	}
	if _, _, err := ValidateWakeArgs(boolPtr(false), "4h", "quote", now, time.UTC); err == nil {
		t.Fatal("wake:true conflict must take precedence over quote conflict")
	}
	if _, _, err := ValidateWakeArgs(boolPtr(false), "", "a quote", now, time.UTC); err == nil ||
		!strings.Contains(err.Error(), "send it without wake: false") {
		t.Fatalf("wake:false + quote keeps the historical rejection, got %v", err)
	}
}

// Omitting wake_by is 100% backward compatible: the legacy modes resolve exactly as before and no deadline
// time is produced.
func TestBackwardCompatOmittedWakeBy(t *testing.T) {
	now := time.Now().UTC()
	cases := []struct {
		name string
		wake *bool
		want string
	}{
		{"wake omitted defaults immediate", nil, WakeImmediate},
		{"wake true immediate", boolPtr(true), WakeImmediate},
		{"wake false never", boolPtr(false), WakeNever},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mode, at, err := ValidateWakeArgs(tc.wake, "   ", "", now, time.UTC)
			if err != nil {
				t.Fatal(err)
			}
			if mode != tc.want || !at.IsZero() {
				t.Fatalf("mode=%v at=%v, want %v zero deadline", mode, at, tc.want)
			}
		})
	}
	// LookByFor without a WakeAt preserves the original queued-at + 24h behavior.
	q := now.Add(-time.Hour)
	if got, want := LookByFor(q, time.Time{}), q.Add(LookBy); !got.Equal(want) {
		t.Fatalf("LookByFor zero WakeAt = %v, want %v", got, want)
	}
}

// A 48h wake_by gets LookBy = WakeAt + 24h (72h after queued), so the 24h relay_kept sweep must not fire
// early; the unread notice becomes due only after that LookBy.
func TestWakeByLongDeadlineDoesNotPrematurelyTriggerLookBy(t *testing.T) {
	queued := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	wakeAt := queued.Add(48 * time.Hour)
	lookBy := LookByFor(queued, wakeAt)
	if want := wakeAt.Add(LookBy); !lookBy.Equal(want) {
		t.Fatalf("LookByFor = %v, want WakeAt+24h %v", lookBy, want)
	}
	if lookBy.Equal(queued.Add(LookBy)) {
		t.Fatal("wake_by LookBy must be anchored at the deadline, not queued-at")
	}

	// At queued+24h the legacy 24h watch would be due, but the deadline-anchored LookBy is still 48h away.
	if ShouldNotifyUnread("conversation_send", "sender-a", false, lookBy, false, queued.Add(24*time.Hour)) {
		t.Fatal("relay_kept unread notice fired at T+24h for a 48h wake_by message")
	}
	// Just before LookBy it stays quiet; at/after LookBy it is due once.
	if ShouldNotifyUnread("conversation_send", "sender-a", false, lookBy, false, lookBy.Add(-time.Second)) {
		t.Fatal("notice fired before LookBy")
	}
	if !ShouldNotifyUnread("conversation_send", "sender-a", false, lookBy, false, lookBy) {
		t.Fatal("notice must be due at LookBy")
	}
	if ShouldNotifyUnread("conversation_send", "sender-a", false, lookBy, true, lookBy.Add(time.Hour)) {
		t.Fatal("already-told notice must not fire again")
	}
	// The message remains watched (DeferredWake wake_by is not NoWake), so overflow/refusal visibility is kept.
	if !WatchedSend("conversation_send", "sender-a", false) {
		t.Fatal("wake_by conversation_send must remain keptwatch-watched")
	}
}

// NextSlot ordering: a caller deadline hours away is excluded from burst-cap ordering, so a normal cap
// slot for the same sender stays at the rolling Window instead of being pushed to the deadline.
func TestNextSlotIsolatesFutureDeadlineWaits(t *testing.T) {
	now := time.Now().UTC()
	// The sender already woke Wide-1 distinct targets within the window: the next cap wake lands at now+Window.
	actual := map[string]time.Time{"lead2": now, "lead3": now}
	farDeadline := NewDeadlineQueued("deadline-4h", "lead1", now.Add(4*time.Hour), now.Add(4*time.Hour), false)
	slot := NextSlot(actual, []Queued{farDeadline}, "", time.Time{}, now)
	if d := slot.Sub(now); d < Window-time.Second || d > Window+time.Second {
		t.Fatalf("cap slot with a 4h deadline queued = %v after now (want ~%v); deadline blocked the cap", d, Window)
	}
	if slot.After(now.Add(30 * time.Minute)) {
		t.Fatalf("cap slot %v was pushed behind the far deadline", slot)
	}

	// Without the isolation filter the same input would order the cap after the 4h deadline; assert the filter's
	// boundary: a deadline inside the window is still counted as an ahead queue entry.
	nearDeadline := NewDeadlineQueued("deadline-5m", "lead1", now.Add(5*time.Minute), now.Add(5*time.Minute), false)
	slotNear := NextSlot(nil, []Queued{nearDeadline}, "", time.Time{}, now)
	if slotNear.Before(now.Add(4*time.Minute)) || slotNear.After(now.Add(Window+time.Minute)) {
		t.Fatalf("near deadline slot = %v, expected around its 5m deadline", slotNear)
	}
}

// KeptDeadlineAnswer names the receiver, count, absolute deadline and the auto-cancel promise.
func TestKeptDeadlineAnswerText(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	deadline := now.Add(2 * time.Hour)
	answer := KeptDeadlineAnswer("Lead One", 3, deadline, time.UTC, now)
	for _, want := range []string{"Lead One", "3 kept", "2026-12-06 14:00 UTC", "cancelled automatically"} {
		if !strings.Contains(answer, want) {
			t.Errorf("KeptDeadlineAnswer missing %q:\n%s", want, answer)
		}
	}
}

// A nil location must fall back to UTC instead of panicking in ParseInLocation.
func TestParseWakeByNilLocation(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	got, err := ParseWakeBy("2026-12-07 09:00", now, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("nil loc parse = %v, want UTC %v", got, want)
	}
	if _, err := ParseWakeBy("4h", now, nil); err != nil {
		t.Fatalf("relative parse with nil loc: %v", err)
	}
}

func TestEarliestFutureWakeAt(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	ats := []time.Time{
		now.Add(-time.Hour),    // past, ignored
		now.Add(3 * time.Hour), // 15:00
		{},                     // zero, ignored
		now.Add(1 * time.Hour), // 13:00 earliest
		now.Add(2 * time.Hour), // 14:00
		now.Add(1 * time.Hour), // duplicate earliest
	}
	if got := EarliestFutureWakeAt(ats, now); !got.Equal(now.Add(time.Hour)) {
		t.Fatalf("EarliestFutureWakeAt = %v, want %v", got, now.Add(time.Hour))
	}
	if got := EarliestFutureWakeAt([]time.Time{now.Add(-time.Minute), {}}, now); !got.IsZero() {
		t.Fatalf("no future deadline should return zero, got %v", got)
	}
}

// Regression for the rearm/NotBefore bug: after promoting the earliest message and re-arming at a later deadline,
// the wait's NotBefore must equal that later deadline. With the corrected entry the far deadline is filtered from
// burst-cap ordering, so a normal burst to a third conversation is not pushed hours out; a stale near NotBefore
// (the pre-fix state) would wrongly count the far At and block the cap slot.
func TestNextSlotRearmedFarDeadlineDoesNotBlockBurst(t *testing.T) {
	now := time.Date(2026, 12, 6, 11, 1, 0, 0, time.UTC)
	// Sender already woke Wide-1 distinct targets in-window, so the next normal cap slot is ~now+Window.
	actual := map[string]time.Time{"lead2": now.Add(-time.Minute), "lead4": now.Add(-30 * time.Second)}
	far := now.Add(2 * time.Hour) // 13:00 rearm deadline

	fixed := NewDeadlineQueued("fanout_rearm", "lead3", far, far, false)
	slot := NextSlot(actual, []Queued{fixed}, "", time.Time{}, now)
	if d := slot.Sub(now); d < Window-time.Minute || d > Window+time.Minute {
		t.Fatalf("corrected rearm entry pushed cap slot to %v (delta %v); want ~%v", slot, d, Window)
	}

	stale := NewDeadlineQueued("fanout_rearm", "lead3", far, now.Add(-time.Minute), false) // NotBefore left at 11:00
	buggy := NextSlot(actual, []Queued{stale}, "", time.Time{}, now)
	if buggy.Before(now.Add(90 * time.Minute)) {
		t.Fatalf("stale NotBefore should reproduce the block (slot ~13:00), got %v", buggy)
	}
}
