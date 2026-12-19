package relaypriority

import (
	"testing"
	"time"
)

func TestUnlistedWaitStartsExpiresAndClears(t *testing.T) {
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	grace := 10 * time.Minute
	var since time.Time
	started, expired := NoteUnlistedWait(&since, now, grace)
	if !started || expired || !since.Equal(now) {
		t.Fatalf("first absence = (%v, %v), since=%v", started, expired, since)
	}
	started, expired = NoteUnlistedWait(&since, now.Add(grace-time.Second), grace)
	if started || expired {
		t.Fatalf("inside grace = (%v, %v)", started, expired)
	}
	started, expired = NoteUnlistedWait(&since, now.Add(grace), grace)
	if started || !expired {
		t.Fatalf("grace boundary = (%v, %v)", started, expired)
	}
	if !ClearUnlistedWait(&since) || !since.IsZero() || ClearUnlistedWait(&since) {
		t.Fatalf("clear = since %v", since)
	}
}
