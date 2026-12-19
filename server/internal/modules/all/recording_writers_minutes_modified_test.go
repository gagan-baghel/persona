//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"testing"
	"time"
)

// Redoing minutes on a historical completed recording advances r.Updated (exposed as Entry.ModifiedAt)
// and increments MinutesVersion while preserving StartedAt (Entry.Updated).
func TestRemakeHistoricalMinutesAdvancesUpdated(t *testing.T) {
	started := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	uploaded := started.Add(30 * time.Minute)
	remadeAt := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)

	now := uploaded
	e := goldenEngine(t, &funcModel{f: func(int, string, string) (string, error) { return minutesReply, nil }})
	e.SetClock(func() time.Time { return now })

	recID := "dddddddd-dddd-4ddd-8ddd-dddddddddddd"
	putRecording(t, e, recID, meetingUpload(1, started, "hello", "export over 4MB fails", "keep limit for now", "old versions lack tests"), uploaded)

	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("first WriteMinutes wrote %d, want 1", n)
	}
	v1 := recordingNow(t, e, recID)
	if v1.MinutesVersion != 1 || !v1.StartedAt.Equal(started) {
		t.Fatalf("after v1: version=%d started=%v updated=%v", v1.MinutesVersion, v1.StartedAt, v1.Updated)
	}

	// Weeks later, user asks to redo minutes on this historical recording.
	now = remadeAt
	if err := e.AskMinutes(recID); err != nil {
		t.Fatalf("AskMinutes: %v", err)
	}
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("redo WriteMinutes wrote %d, want 1", n)
	}
	v2 := recordingNow(t, e, recID)
	if v2.MinutesVersion != 2 || !v2.StartedAt.Equal(started) || !v2.Updated.Equal(remadeAt) {
		t.Fatalf("after redo: version=%d started=%v updated=%v (want v2, started=%v, updated=%v)",
			v2.MinutesVersion, v2.StartedAt, v2.Updated, started, remadeAt)
	}
}
