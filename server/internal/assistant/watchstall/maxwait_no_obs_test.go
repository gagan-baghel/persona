package watchstall

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// maxWaitDecisionAt is the parkAt-clock backstop path: it must not depend on a successful
// observation existing. These cases pin the F1 regression where a watch that never produced an
// observation (nil, zero CheckedAt, or a persistent failure) silently outlived max_wait.
func TestWatchStallMaxWaitWithoutObservation(t *testing.T) {
	parkAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	maxWait := time.Hour

	cases := []struct {
		name string
		obs  db.ParkWatchObservation
	}{
		{"zero value observation", db.ParkWatchObservation{}},
		{"zero checked-at but stamped change", db.ParkWatchObservation{LastChangeAt: parkAt.Add(30 * time.Minute)}},
		{"persistent failure observation", db.ParkWatchObservation{
			CheckedAt: parkAt.Add(30 * time.Minute),
			Failure:   &assistantwire.TodoWaitWatchFailure{Code: assistantwire.TodoWaitWatchFailureCodeExecutionFailed, Message: "boom"},
			Failures:  4,
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := watchStall(parkAt, tc.obs, maxWait, 0, parkAt.Add(59*time.Minute)); ok {
				t.Fatal("max_wait fired before the bound with no successful observation")
			}
			d, ok := watchStall(parkAt, tc.obs, maxWait, 0, parkAt.Add(time.Hour))
			if !ok {
				t.Fatal("max_wait did not fire at the bound without a successful observation")
			}
			if d.Kind != stallMaxWait {
				t.Fatalf("kind=%q want %q", d.Kind, stallMaxWait)
			}
			if d.Since != parkAt {
				t.Fatalf("since=%v want parkAt %v", d.Since, parkAt)
			}
			if d.Key != "watch_max_wait@2026-12-18T10:00:00Z" {
				t.Fatalf("key=%q", d.Key)
			}
		})
	}
}

// Evaluate must admit a nil observation and still resolve the parkAt-only max_wait bound, while
// the unchanged rule stays unreachable without a successful reading.
func TestEvaluateMaxWaitWithNilObservation(t *testing.T) {
	parkAt := time.Now().Add(-5 * time.Hour)
	until := time.Now().Add(12 * time.Hour)
	watch := db.ParkWatchCondition{MaxWaitS: 4 * 3600}
	cfg := Settings{} // nil guard pointer defaults on; zero bounds fall back to defaults

	c, ok := Evaluate(cfg, parkAt, until, watch, nil, time.Now())
	if !ok {
		t.Fatal("Evaluate returned false for a nil observation past max_wait")
	}
	if c.Cause != CauseMaxWait {
		t.Fatalf("cause=%q want %q", c.Cause, CauseMaxWait)
	}
	if c.Key != "watch_max_wait@"+parkAt.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano) {
		t.Fatalf("key=%q", c.Key)
	}
	if c.Detail == "" || strings.Contains(c.Detail, "Latest reading") {
		t.Fatalf("detail should omit the latest-reading line without an observation: %q", c.Detail)
	}

	// Before the bound the nil observation stays silent.
	early := time.Now().Add(-time.Hour)
	if _, ok := Evaluate(cfg, early, until, watch, nil, time.Now()); ok {
		t.Fatal("Evaluate fired max_wait before the bound")
	}
}

// EvaluateWatch is the root entry point: nil observation must not be an admission rejection.
func TestEvaluateWatchAllowsNilObservationForMaxWait(t *testing.T) {
	parkAt := time.Now().Add(-5 * time.Hour)
	until := time.Now().Add(12 * time.Hour)
	watch := db.ParkWatchCondition{MaxWaitS: 3600}
	c, ok := EvaluateWatch(Settings{}, false, "watch", &watch, nil, parkAt, until, time.Now())
	if !ok || c.Cause != CauseMaxWait {
		t.Fatalf("EvaluateWatch(nil obs)=%+v ok=%v want max_wait", c, ok)
	}

	// The other admission gates remain in force.
	if _, ok := EvaluateWatch(Settings{}, true, "watch", &watch, nil, parkAt, until, time.Now()); ok {
		t.Fatal("stopped watch must not evaluate")
	}
	if _, ok := EvaluateWatch(Settings{}, false, "http", &watch, nil, parkAt, until, time.Now()); ok {
		t.Fatal("non-watch kind must not evaluate")
	}
	if _, ok := EvaluateWatch(Settings{}, false, "watch", nil, nil, parkAt, until, time.Now()); ok {
		t.Fatal("nil watch condition must not evaluate")
	}
}

// A hit owns its own review wake: even past max_wait the stall guard keeps skipping it, so the
// existing two-ladder separation is unchanged.
func TestWatchStallHitStillSkipsMaxWait(t *testing.T) {
	parkAt := time.Now().Add(-10 * time.Hour)
	obs := stallObs("h", time.Now().Add(-9*time.Hour), nil, true)
	if _, ok := watchStall(parkAt, obs, time.Hour, 0, time.Now()); ok {
		t.Fatal("a hit observation must keep skipping the stall guard including max_wait")
	}
}
