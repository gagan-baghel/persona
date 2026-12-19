package schedule

import (
	"testing"
	"time"
)

func TestDisabledTransitionResetsBackoffOnEnable(t *testing.T) {
	old := Task{Enabled: false}
	got := Task{Enabled: true, DeterministicFails: 2, FailureBackoffUntil: time.Now().Add(time.Hour)}
	DisabledTransition(old, &got, time.Now())
	if got.DeterministicFails != 0 || !got.FailureBackoffUntil.IsZero() {
		t.Fatalf("re-enable must reset the deterministic backoff: %+v", got)
	}
}
