package agentcomm

import (
	"testing"
	"time"
)

func TestValidDeadline(t *testing.T) {
	now := time.Now()
	for _, deadline := range []time.Time{now.Add(-time.Hour), now.Add(25 * time.Hour)} {
		if err := ValidDeadline(deadline, now); err == nil {
			t.Fatalf("invalid deadline accepted: %s", deadline)
		}
	}
	if err := ValidDeadline(now.Add(time.Hour), now); err != nil {
		t.Fatalf("valid deadline rejected: %v", err)
	}
}
