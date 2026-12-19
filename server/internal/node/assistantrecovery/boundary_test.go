package assistantrecovery

import (
	"testing"
	"time"
)

// These boundary tests pin the timing comparisons to the injected clock. They never sleep: the old implementation
// used time.Now at the call site, so the exact edges (>= sticky, !Before(until), strict After(reset)) are the
// equivalence contract for W5-2.

func TestClassifyHoldTimeBoundaries(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	from := NewChoice("configured", "high", true, "fp")
	asked := from
	// The production hold ends at HoldDuration (30m); the sticky age is 2h, so the two edges are tested with the
	// real until below and with an extended until to isolate the aged predicate itself.
	h := NewHold("launcher", from, base, base.Add(HoldDuration))
	hLong := NewHold("launcher", from, base, base.Add(RefusalSticky+time.Hour))

	t.Run("exactly the sticky age deletes and expires the same request", func(t *testing.T) {
		d := ClassifyHold(h, "launcher", asked, base.Add(RefusalSticky))
		if !d.Aged() || !d.DeleteHold() || !d.NaturalExpiry() {
			t.Fatalf("exact sticky edge: aged=%v delete=%v expiry=%v", d.Aged(), d.DeleteHold(), d.NaturalExpiry())
		}
		if d.UseFallback() || d.NewChoice() {
			t.Fatalf("exact sticky edge must not select fallback/new choice: use=%v new=%v", d.UseFallback(), d.NewChoice())
		}
	})

	t.Run("one millisecond before the sticky age with a live until keeps the fallback", func(t *testing.T) {
		d := ClassifyHold(hLong, "launcher", asked, base.Add(RefusalSticky-time.Millisecond))
		if d.Aged() || d.DeleteHold() {
			t.Fatalf("one ms early must not age/delete: aged=%v delete=%v", d.Aged(), d.DeleteHold())
		}
		if !d.UseFallback() {
			t.Fatalf("the live hold must select the fallback at %v", base.Add(RefusalSticky-time.Millisecond))
		}
	})

	t.Run("exactly the hold expiry is natural expiry for the same request", func(t *testing.T) {
		d := ClassifyHold(h, "launcher", asked, base.Add(HoldDuration))
		if d.Aged() {
			t.Fatal("a 30m hold is not yet sticky-aged")
		}
		if !d.NaturalExpiry() || d.NewChoice() || d.UseFallback() {
			t.Fatalf("now == until must be natural expiry only: expiry=%v new=%v use=%v", d.NaturalExpiry(), d.NewChoice(), d.UseFallback())
		}
	})

	t.Run("one millisecond before hold expiry still uses the fallback", func(t *testing.T) {
		d := ClassifyHold(h, "launcher", asked, base.Add(HoldDuration-time.Millisecond))
		if !d.UseFallback() || d.NaturalExpiry() {
			t.Fatalf("one ms before until: use=%v expiry=%v", d.UseFallback(), d.NaturalExpiry())
		}
	})

	t.Run("after expiry but before sticky the exact request is a natural expiry", func(t *testing.T) {
		d := ClassifyHold(h, "launcher", asked, base.Add(45*time.Minute))
		if d.Aged() || d.UseFallback() || d.NewChoice() || !d.NaturalExpiry() {
			t.Fatalf("45m exact request: aged=%v use=%v new=%v expiry=%v", d.Aged(), d.UseFallback(), d.NewChoice(), d.NaturalExpiry())
		}
	})

	t.Run("cross-day sticky boundary", func(t *testing.T) {
		inside := base.Add(20 * time.Minute) // inside the real 30m hold
		if d := ClassifyHold(h, "launcher", asked, inside); !d.UseFallback() {
			t.Fatal("a time inside the window must still hold")
		}
		nextDay := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) // 26h later
		d := ClassifyHold(h, "launcher", asked, nextDay)
		if !d.Aged() || !d.DeleteHold() {
			t.Fatalf("cross-day past sticky must age/delete: aged=%v delete=%v", d.Aged(), d.DeleteHold())
		}
	})

	t.Run("a different choice while live is a new choice, not expiry", func(t *testing.T) {
		other := NewChoice("other", "high", true, "fp2")
		d := ClassifyHold(h, "launcher", other, base.Add(time.Minute))
		if !d.NewChoice() || d.UseFallback() || d.NaturalExpiry() {
			t.Fatalf("different choice: new=%v use=%v expiry=%v", d.NewChoice(), d.UseFallback(), d.NaturalExpiry())
		}
	})

	t.Run("a different launcher does not match the hold", func(t *testing.T) {
		d := ClassifyHold(h, "other-launcher", asked, base.Add(time.Minute))
		if !d.NewChoice() || d.UseFallback() {
			t.Fatalf("different launcher: new=%v use=%v", d.NewChoice(), d.UseFallback())
		}
	})
}

func TestNaturalExpiryBoundaries(t *testing.T) {
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	const from = "configured"

	if !NaturalExpiry(from, from, from, false, at, at.Add(RefusalSticky), RefusalSticky) {
		t.Fatal("exact sticky age is natural expiry")
	}
	if NaturalExpiry(from, from, from, false, at, at.Add(RefusalSticky-time.Nanosecond), RefusalSticky) {
		t.Fatal("one nanosecond before the sticky age is not expiry")
	}
	// The hold's own expired signal counts even with a zero marker timestamp.
	if !NaturalExpiry(from, from, from, true, time.Time{}, at, RefusalSticky) {
		t.Fatal("holdExpired must count regardless of the marker timestamp")
	}
	// The exact-request identity must hold for both the asked and current model.
	if NaturalExpiry("other", from, from, false, at, at.Add(RefusalSticky), RefusalSticky) {
		t.Fatal("a request asking another model is not a natural expiry")
	}
	if NaturalExpiry(from, "fallback", from, false, at, at.Add(RefusalSticky), RefusalSticky) {
		t.Fatal("an execution still on the fallback is not a natural expiry")
	}
}

func TestConfirmedReturnResetBoundary(t *testing.T) {
	reset := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if ConfirmedReturn(false, &reset, reset) {
		t.Fatal("now == reset must not count as past the reset (After is strict)")
	}
	if !ConfirmedReturn(false, &reset, reset.Add(time.Nanosecond)) {
		t.Fatal("one nanosecond after the reset is confirmed")
	}
	if !ConfirmedReturn(true, nil, reset) {
		t.Fatal("Returning alone confirms the return")
	}
	if ConfirmedReturn(false, nil, reset) {
		t.Fatal("no flag and no reset is not confirmed")
	}
}

func TestDecideReturnBranches(t *testing.T) {
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	const from, to = "configured", "fallback"

	// Confirmation wins over simultaneous natural expiry and restores.
	d := DecideReturn(from, from, from, to, true, true, at, at.Add(RefusalSticky), RefusalSticky, false, nil)
	if !d.Restore() || d.Expire() || d.ColdSwitch() {
		t.Fatalf("confirmed must restore first: %+v", d)
	}
	// Natural expiry without confirmation clears the marker but runs From.
	d = DecideReturn(from, from, from, to, true, false, at, at, RefusalSticky, false, nil)
	if !d.Expire() || d.Restore() || d.ColdSwitch() {
		t.Fatalf("natural expiry must expire: %+v", d)
	}
	// Nothing confirmed or expired for the exact From request: cold-switch to To.
	d = DecideReturn(from, from, from, to, false, false, at, at, RefusalSticky, false, nil)
	if !d.ColdSwitch() || d.Restore() || d.Expire() {
		t.Fatalf("cold restart must switch to To: %+v", d)
	}
	// The request named neither end: rewind/clear without rewriting.
	d = DecideReturn("some-other-model", "some-other-model", from, to, false, false, at, at, RefusalSticky, false, nil)
	if !d.Rewind() || d.ColdSwitch() || d.Restore() || d.Expire() {
		t.Fatalf("unrelated request must rewind: %+v", d)
	}
	// A non-exact current execution in the default branch does not cold-switch.
	d = DecideReturn(from, to, from, to, false, false, at, at, RefusalSticky, false, nil)
	if d.ColdSwitch() || d.Restore() || d.Expire() || d.Rewind() {
		t.Fatalf("execution on To must not rewrite again: %+v", d)
	}
}
