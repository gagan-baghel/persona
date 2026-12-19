package infotagcap

import (
	"testing"
	"time"
)

func TestBookShortBudgetBelowCapKeepsUnknown(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	for i := 0; i < 2; i++ {
		if !b.BeforeShort("s1", "fp", "key", now) {
			t.Fatal("an uncapped short send was settled to the track floor")
		}
		if b.Failures("s1") != 0 {
			t.Fatal("a short timeout created failure state below the cap")
		}
	}
	if !b.Before("s1", "fp", "key", now) {
		t.Fatal("short timeouts consumed the full-length attempt")
	}
}

func TestBookShortBudgetAdmitsNewContentAtCap(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	for i := 0; i < DefaultCap; i++ {
		b.RecordFailure("s1", "fp", "old", "turn-a", now)
	}
	b.RecordFailure("s1", "fp", "old", "turn-b", now)
	if !b.BeforeShort("s1", "fp", "new", now) {
		t.Fatal("new content at the cap did not get a short model attempt")
	}
	if b.BeforeShort("s1", "fp", "new", now.Add(time.Second)) {
		t.Fatal("repeated short sends were not bounded")
	}
	if !b.Before("s1", "fp", "new", now.Add(time.Second)) {
		t.Fatal("a short timeout blocked the full-length recovery attempt")
	}
}

func TestBookModelChangeResetsBelowCap(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	for name, gate := range map[string]func(*Book, string, string, string, time.Time) bool{"full": (*Book).Before, "short": (*Book).BeforeShort} {
		t.Run(name, func(t *testing.T) {
			var b Book
			b.RecordFailure("s1", "fp-a", "key", "turn-a", now)
			b.RecordFailure("s1", "fp-a", "key", "turn-b", now)
			if !gate(&b, "s1", "fp-b", "key", now) {
				t.Fatal("model change did not probe")
			}
			if b.Failures("s1") != 0 {
				t.Fatal("model change preserved the old streak below the cap")
			}
			if b.RecordFailure("s1", "fp-a", "key", "turn-c", now) || b.Failures("s1") != 1 {
				t.Fatal("switching back restored the previous model's failures")
			}
		})
	}
}

func TestBookAlternatingInputsKeepTheirProbeBounds(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	for i := 0; i < DefaultCap; i++ {
		b.RecordFailure("s1", "fp", "key-a", "turn-a", now)
	}
	b.RecordFailure("s1", "fp", "key-a", "turn-b", now)
	if !b.Before("s1", "fp", "key-b", now) {
		t.Fatal("new content did not get a probe")
	}
	if b.Before("s1", "fp", "key-a", now) || b.Before("s1", "fp", "key-b", now) {
		t.Fatal("alternating previously probed inputs bypassed their bounds")
	}
	if !b.Before("s1", "fp", "key-a", now.Add(DefaultProbe+time.Second)) {
		t.Fatal("expired input probe was not allowed")
	}
}

func TestBookUnknownTurnCannotReachTheCap(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	for i := 0; i < DefaultCap+2; i++ {
		if b.RecordFailure("s1", "fp", "key", "", now) {
			t.Fatal("an unknown turn identity reached the two-turn cap")
		}
	}
	if b.RecordFailure("s1", "fp", "key", "turn-a", now) {
		t.Fatal("one known turn reached the cap")
	}
	if !b.RecordFailure("s1", "fp", "key", "turn-b", now) {
		t.Fatal("two known turn generations did not reach the cap")
	}
}

func TestBookShortFailureReachingCapArmsShortOnly(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	b.RecordFailure("s1", "fp", "key", "turn-a", now)
	b.RecordFailure("s1", "fp", "key", "turn-b", now)
	if !b.BeforeShort("s1", "fp", "key", now) || !b.RecordShortFailure("s1", "fp", "key", "turn-b", now) {
		t.Fatal("the short failure did not reach the cap")
	}
	if b.BeforeShort("s1", "fp", "key", now) {
		t.Fatal("the cap-reaching short failure did not arm the short bound")
	}
	if !b.Before("s1", "fp", "key", now) {
		t.Fatal("the cap-reaching short failure consumed full recovery")
	}
}

func TestBookShortFailureKeepsFullRecovery(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	for i := 0; i < DefaultCap; i++ {
		b.RecordFailure("s1", "fp", "old", "turn-a", now)
	}
	b.RecordFailure("s1", "fp", "old", "turn-b", now)
	if !b.BeforeShort("s1", "fp", "new", now) || !b.RecordShortFailure("s1", "fp", "new", "turn-c", now) {
		t.Fatal("changed content did not get and record its short attempt")
	}
	if !b.Before("s1", "fp", "new", now) {
		t.Fatal("a non-deadline short failure consumed the full-length recovery")
	}
	if b.BeforeShort("s1", "fp", "new", now) {
		t.Fatal("the short failure did not retain its short-send bound")
	}
}

func TestBookRequiresTwoTurnsBeforeFallback(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	for i := 0; i < DefaultCap+2; i++ {
		if capped := b.RecordFailure("s1", "fp", "key", "turn-1", now); capped {
			t.Fatal("failures within one turn must not relax unknown to floor-known")
		}
		if !b.Before("s1", "fp", "key", now) {
			t.Fatal("one-turn burst must remain on the existing failure path")
		}
	}
	if !b.RecordFailure("s1", "fp", "key", "turn-2", now) {
		t.Fatal("failure in a second turn did not reach cap")
	}
	if b.Before("s1", "fp", "key", now) {
		t.Fatal("two-turn cap did not fall back")
	}
	if !b.Before("s2", "fp", "key", now) {
		t.Fatal("another sid was suppressed")
	}
	b.RecordSuccess("s1")
	if !b.Before("s1", "fp", "key", now) {
		t.Fatal("success did not reset")
	}
}

func TestBookModelContentAndTimeProbes(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	var b Book
	for i := 0; i < DefaultCap; i++ {
		b.RecordFailure("s1", "fp-a", "key-a", "turn-a", now)
	}
	b.RecordFailure("s1", "fp-a", "key-a", "turn-b", now)
	if !b.Before("s1", "fp-b", "key-a", now) {
		t.Fatal("model change did not probe")
	}
	for i := 0; i < DefaultCap; i++ {
		b.RecordFailure("s1", "fp-b", "key-a", "turn-c", now)
	}
	b.RecordFailure("s1", "fp-b", "key-a", "turn-d", now)
	if !b.Before("s1", "fp-b", "key-b", now) {
		t.Fatal("new content did not probe")
	}
	if b.Before("s1", "fp-b", "key-b", now) {
		t.Fatal("concurrent same-key probe was not leased")
	}
	later := now.Add(DefaultProbe + time.Second)
	if !b.Before("s1", "fp-b", "key-b", later) {
		t.Fatal("time probe was not allowed")
	}
	if b.Before("s1", "fp-b", "key-b", later) {
		t.Fatal("probe lease did not block a second caller")
	}
}
