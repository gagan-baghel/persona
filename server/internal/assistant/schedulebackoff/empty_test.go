package schedulebackoff

import (
	"testing"
	"time"
)

func TestEmptyStreakBacksOffThenCaps(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	var fails int
	var until time.Time
	var input string
	for n, want := range []time.Duration{5 * time.Minute, 10 * time.Minute} {
		if capped := FailEmpty(&fails, &until, &input, "in", now); capped {
			t.Fatalf("empty answer %d capped the task, want a backoff below the cap", n+1)
		}
		if !until.Equal(now.Add(want)) {
			t.Fatalf("empty answer %d: backoff until %v, want %v", n+1, until, now.Add(want))
		}
		if capped, backoff := EmptyHold(fails, until, input, "in", now); capped || !backoff {
			t.Fatalf("empty answer %d: hold = (capped %v, backoff %v), want backing off", n+1, capped, backoff)
		}
		if capped, backoff := EmptyHold(fails, until, input, "in", until); capped || backoff {
			t.Fatalf("empty answer %d: still held at the deadline: (capped %v, backoff %v)", n+1, capped, backoff)
		}
	}
	if !FailEmpty(&fails, &until, &input, "in", now) || fails != EmptyAnswerCap {
		t.Fatalf("empty answer %d did not cap the task (fails %d)", EmptyAnswerCap, fails)
	}
	if !until.Equal(now.Add(time.Hour)) {
		t.Fatalf("cap cooldown until %v, want %v", until, now.Add(time.Hour))
	}
	// The cap holds throughout its cooldown, then automatically makes the same input eligible again.
	if capped, _ := EmptyHold(fails, until, input, "in", until.Add(-time.Nanosecond)); !capped {
		t.Fatal("a capped streak released the task before its cooldown ended")
	}
	if capped, backoff := EmptyHold(fails, until, input, "in", until); capped || backoff {
		t.Fatalf("a capped streak still holds at its cooldown deadline: (capped %v, backoff %v)", capped, backoff)
	}
	// Changed input: the old streak holds nothing, and the next empty answer starts a new streak at one.
	if capped, backoff := EmptyHold(fails, until, input, "edited", now); capped || backoff {
		t.Fatalf("a streak recorded against other input still holds: (capped %v, backoff %v)", capped, backoff)
	}
	if FailEmpty(&fails, &until, &input, "edited", now) || fails != 1 {
		t.Fatalf("an empty answer after a change continued the old streak: fails %d", fails)
	}
	ResetEmpty(&fails, &until, &input)
	if fails != 0 || !until.IsZero() || input != "" {
		t.Fatalf("reset left %d, %v, %q", fails, until, input)
	}
}

func TestEmptyStreakLeavesDeterministicBackoffAlone(t *testing.T) {
	now := time.Now()
	detFails, detUntil := 2, now.Add(time.Hour)
	var fails int
	var until time.Time
	var input string
	FailEmpty(&fails, &until, &input, "in", now)
	ResetEmpty(&fails, &until, &input)
	if detFails != 2 || !detUntil.Equal(now.Add(time.Hour)) {
		t.Fatal("the empty-answer streak touched the deterministic backoff")
	}
	// And the deterministic state machine ignores empty answers: they carry no deterministic code.
	if code := Apply(&detFails, &detUntil, StatusFailed, "", now); code != "" || detFails != 2 {
		t.Fatalf("an empty answer moved the deterministic backoff: code %q, fails %d", code, detFails)
	}
}
