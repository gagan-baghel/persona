package watchstall

import (
	"strings"
	"testing"
	"time"
)

func fixedNow() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) }

func TestHealthFireLongPark(t *testing.T) {
	now := fixedNow()
	parkAt := now.Add(-7 * time.Hour)
	fire, reason, episode := HealthFire(parkAt, parkAt, now, true, false, DefaultHealthAfter)
	if !fire || reason != ReasonLongPark || !episode.Equal(parkAt) {
		t.Fatalf("long park: fire=%v reason=%q episode=%v", fire, reason, episode)
	}
}

func TestHealthFireStalledNonParked(t *testing.T) {
	now := fixedNow()
	idle := now.Add(-9 * time.Hour)
	fire, reason, _ := HealthFire(idle, time.Time{}, now, false, false, DefaultHealthAfter)
	if !fire || reason != ReasonNoProgress {
		t.Fatalf("stalled target: fire=%v reason=%q, want fire/no_progress", fire, reason)
	}
}

func TestHealthFireFreshAndTerminalSilent(t *testing.T) {
	now := fixedNow()
	cases := map[string]struct {
		idle, park time.Time
		parked     bool
	}{
		"recent":           {now.Add(-30 * time.Minute), time.Time{}, false},
		"park under bound": {now.Add(-time.Hour), now.Add(-time.Hour), true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if fire, _, _ := HealthFire(c.idle, c.park, now, c.parked, false, DefaultHealthAfter); fire {
				t.Fatal("fresh target must not fire")
			}
		})
	}
	if fire, _, _ := HealthFire(now.Add(-48*time.Hour), time.Time{}, now, false, true, DefaultHealthAfter); fire {
		t.Fatal("terminal target must not fire health; terminal look-back owns it")
	}
	if fire, _, _ := HealthFire(time.Time{}, time.Time{}, now, false, false, DefaultHealthAfter); fire {
		t.Fatal("zero baseline must not fire")
	}
}

func TestHealthFireBoundaryInclusive(t *testing.T) {
	now := fixedNow()
	at := now.Add(-DefaultHealthAfter)
	if fire, _, _ := HealthFire(at, time.Time{}, now, false, false, DefaultHealthAfter); !fire {
		t.Fatal("exactly at threshold must fire")
	}
	if fire, _, _ := HealthFire(at.Add(time.Nanosecond), time.Time{}, now, false, false, DefaultHealthAfter); fire {
		t.Fatal("one nanosecond under must not fire")
	}
	if fire, _, _ := HealthFire(at, time.Time{}, now, false, false, 0); !fire {
		t.Fatal("non-positive threshold defaults to conservative bound")
	}
}

func TestMarkerKeysStableAndEpisodeScoped(t *testing.T) {
	base := time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	k1 := MarkerKey("t1", "s1", base)
	if k2 := MarkerKey("t1", "s1", base); k1 != k2 {
		t.Fatal("same episode must keep one marker key")
	}
	want := "covered_by_health:t1:health@2026-12-18T05:00:00Z:source:s1"
	if k1 != want {
		t.Fatalf("key = %q, want %q", k1, want)
	}
	if MarkerKey("t1", "s1", base.Add(2*time.Hour)) == k1 {
		t.Fatal("a new progress episode must allow one later revisit")
	}
	if TerminalMarkerKey("t1", "done", "s1") != "covered_by:t1:done:source:s1" {
		t.Fatal("terminal key grammar changed")
	}
}

func TestLongParkWinsOverFresherGenericBaseline(t *testing.T) {
	// A ledger touch after the park start may refresh the generic baseline, but the current park
	// review is still the exact stale stretch the incident describes. A long park must anchor on
	// parkAt and fire long_park rather than being masked by the newer baseline.
	now := fixedNow()
	parkAt := now.Add(-7 * time.Hour)
	fresherBaseline := now.Add(-time.Hour)
	fire, reason, episode := HealthFire(fresherBaseline, parkAt, now, true, false, DefaultHealthAfter)
	if !fire || reason != ReasonLongPark || !episode.Equal(parkAt) {
		t.Fatalf("long park should win: fire=%v reason=%q episode=%v", fire, reason, episode)
	}
}

func TestActiveBindingWithoutProgressStillFires(t *testing.T) {
	// An unreleased Agent binding is not proof of progress: a live but idle agent that changed
	// nothing past the bound is exactly the silent case. The root folds agent link/release times
	// into the idle baseline, so the decider only needs that baseline (active is not a veto).
	now := fixedNow()
	idle := now.Add(-DefaultHealthAfter - time.Hour)
	if fire, reason, _ := HealthFire(idle, time.Time{}, now, false, false, DefaultHealthAfter); !fire || reason != ReasonNoProgress {
		t.Fatalf("active-but-stalled target must fire no_progress, fire=%v reason=%q", fire, reason)
	}
}

func TestTerminalOutcomePrecedence(t *testing.T) {
	if got := TerminalOutcome(true, true); got != "cancelled" {
		t.Fatalf("cancelled precedence = %q", got)
	}
	if got := TerminalOutcome(false, true); got != "start_failed" {
		t.Fatalf("start failed = %q", got)
	}
	if got := TerminalOutcome(false, false); got != "done" {
		t.Fatalf("done = %q", got)
	}
}

func TestParkAnswerNamesBothTasks(t *testing.T) {
	text := ParkAnswer("todo_src", "todo_tgt", "Landing")
	for _, want := range []string{"todo_src", "todo_tgt", "Landing", "terminal state"} {
		if !strings.Contains(text, want) {
			t.Fatalf("park answer missing %q: %s", want, text)
		}
	}
}
