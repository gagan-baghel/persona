package watchstall

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// stallObs builds a first reading: CheckedAt and LastChangeAt coincide, so the repeat gate is
// closed until a later matching poll advances CheckedAt.
func stallObs(hash string, changeAt time.Time, failure *assistantwire.TodoWaitWatchFailure, hit bool) db.ParkWatchObservation {
	return db.ParkWatchObservation{
		CheckedAt:    changeAt,
		LastChangeAt: changeAt,
		Result:       proto.RoutineCheckResult{OutputHash: hash, ExitCode: 0},
		Failure:      failure,
		Hit:          hit,
	}
}

// repeatPoll returns the same frozen reading after a later successful poll: CheckedAt advances
// while LastChangeAt stays stamped at the first/changed reading.
func repeatPoll(o db.ParkWatchObservation, at time.Time) db.ParkWatchObservation {
	o.CheckedAt = at
	return o
}

func TestWatchStallMaxWait(t *testing.T) {
	parkAt := time.Date(2026, 12, 12, 14, 36, 0, 0, time.UTC)
	obs := stallObs("a", parkAt.Add(time.Hour), nil, false)
	maxWait := 4 * time.Hour

	if _, ok := watchStall(parkAt, obs, maxWait, 0, parkAt.Add(3*time.Hour)); ok {
		t.Fatal("max_wait fired before the bound")
	}
	d, ok := watchStall(parkAt, obs, maxWait, 0, parkAt.Add(4*time.Hour))
	if !ok || d.Kind != stallMaxWait {
		t.Fatalf("at the bound: %+v ok=%v", d, ok)
	}
	if d.Key != "watch_max_wait@2026-12-12T14:36:00Z" {
		t.Fatalf("key = %q", d.Key)
	}
	if _, ok := watchStall(parkAt, obs, 0, 0, parkAt.Add(10*time.Hour)); ok {
		t.Fatal("zero maxWait must disable the rule")
	}
}

func TestWatchStallUnchangedReading(t *testing.T) {
	parkAt := time.Date(2026, 12, 12, 14, 36, 0, 0, time.UTC)
	changeAt := parkAt.Add(30 * time.Minute) // first successful reading
	obs := stallObs("abcdef0123456789", changeAt, nil, false)
	stallAfter := 90 * time.Minute

	if _, ok := watchStall(parkAt, obs, 0, stallAfter, changeAt.Add(89*time.Minute)); ok {
		t.Fatal("unchanged fired before the limit")
	}
	// A single reading must not fire even past the wall-clock bound: there is no later matching
	// poll yet (long interval / skipped execution). This is the repeated-poll gate.
	if _, ok := watchStall(parkAt, obs, 0, stallAfter, changeAt.Add(91*time.Minute)); ok {
		t.Fatal("unchanged fired on a single reading without a confirming repeat poll")
	}
	// A later poll returned the same hash: CheckedAt advances past LastChangeAt.
	repeated := repeatPoll(obs, changeAt.Add(5*time.Minute))
	if _, ok := watchStall(parkAt, repeated, 0, stallAfter, changeAt.Add(89*time.Minute)); ok {
		t.Fatal("unchanged fired before the limit after the repeat poll")
	}
	d, ok := watchStall(parkAt, repeated, 0, stallAfter, changeAt.Add(91*time.Minute))
	if !ok || d.Kind != stallUnchanged {
		t.Fatalf("unchanged decision = %+v ok=%v", d, ok)
	}
	if want := "watch_stall@2026-12-12T14:36:00Z@abcdef012345"; d.Key != want {
		t.Fatalf("key = %q, want %q", d.Key, want)
	}
	// A changed hash stamps a new LastChangeAt equal to CheckedAt (first reading of the new hash);
	// the old stretch is over and the repeat gate stays closed until another poll.
	moved := stallObs("zzzzzzzzzzzzzzzz", time.Now(), nil, false)
	if _, ok := watchStall(parkAt, moved, 0, stallAfter, moved.LastChangeAt.Add(time.Minute)); ok {
		t.Fatal("a fresh reading must not be stalled immediately")
	}
}

func TestWatchStallUnchangedWinsOverMaxWait(t *testing.T) {
	parkAt := time.Now().Add(-10 * time.Hour)
	changeAt := time.Now().Add(-5 * time.Hour)
	// First reading five hours ago, confirmed by a repeat poll one hour later; the frozen stretch
	// is well past the 90m unchanged bound.
	obs := repeatPoll(stallObs("samehash1234567", changeAt, nil, false), changeAt.Add(time.Hour))
	d, ok := watchStall(parkAt, obs, time.Hour, 90*time.Minute, time.Now())
	if !ok || d.Kind != stallUnchanged {
		t.Fatalf("want unchanged precedence, got %+v ok=%v", d, ok)
	}
}

func TestWatchStallSkipsFailuresHitsAndUnstamped(t *testing.T) {
	parkAt := time.Now().Add(-10 * time.Hour)
	now := time.Now()
	fail := &assistantwire.TodoWaitWatchFailure{Code: assistantwire.TodoWaitWatchFailureCodeExecutionFailed, Message: "boom"}
	// A failed observation never feeds the unchanged rule; with max_wait disabled the decision stays false.
	if _, ok := watchStall(parkAt, stallObs("h", now.Add(-9*time.Hour), fail, false), 0, time.Minute, now); ok {
		t.Fatal("a failed observation must not raise unchanged")
	}
	// The parkAt-clock max_wait backstop still fires for a persistently failing watch.
	if d, ok := watchStall(parkAt, stallObs("h", now.Add(-9*time.Hour), fail, false), time.Minute, 0, now); !ok || d.Kind != stallMaxWait {
		t.Fatalf("a failed observation past max_wait must raise max_wait, got %+v ok=%v", d, ok)
	}
	if _, ok := watchStall(parkAt, stallObs("h", now.Add(-9*time.Hour), nil, true), time.Minute, time.Minute, now); ok {
		t.Fatal("a hit must not raise a stall")
	}
	unstamped := stallObs("h", now, nil, false)
	unstamped.LastChangeAt = time.Time{}
	if _, ok := watchStall(parkAt, unstamped, 0, time.Minute, now.Add(9*time.Hour)); ok {
		t.Fatal("an observation without LastChangeAt must not raise unchanged")
	}
	// The same unstamped reading still answers to the independent max_wait clock.
	if d, ok := watchStall(parkAt, unstamped, time.Minute, 0, now.Add(9*time.Hour)); !ok || d.Kind != stallMaxWait {
		t.Fatalf("an unstamped observation past max_wait must raise max_wait, got %+v ok=%v", d, ok)
	}
}
