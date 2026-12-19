package writers

import (
	"testing"
	"time"
)

func TestMinutesCallTime(t *testing.T) {
	if minutesCallTime(0) != minutesCallTimeout || minutesCallTime(3) != 4*minutesCallTimeout || minutesCallTime(3) >= minutesJobTimeout {
		t.Error("minutesCallTime")
	}
}

// A new revision can still carry timeout history from the previous one.
// Only a retry for this revision can delay the next model call.
func TestMinutesTimeoutsFollowTheRevision(t *testing.T) {
	now := time.Now()
	r := &Recording{Revision: 1, MinutesFailRev: 1, MinutesTimeouts: minutesTimeoutTries, MinutesRetryAt: now.Add(time.Minute)}
	if minutesTimeouts(r) != minutesTimeoutTries || !minutesWaiting(r, now) {
		t.Fatal("missing retry for this revision")
	}
	r.Revision++
	if minutesTimeouts(r) != 0 || minutesWaiting(r, now) {
		t.Fatal("new revision inherited a retry")
	}
}
