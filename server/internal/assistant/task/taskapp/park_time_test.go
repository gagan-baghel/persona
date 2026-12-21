package taskapp_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
)

// until: a duration that may count days, an RFC 3339 time, or nothing (a day).
func TestParkUntil(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	for raw, want := range map[string]time.Duration{"": 24 * time.Hour, "3d": 72 * time.Hour, "2d12h": 60 * time.Hour, "36h": 36 * time.Hour,
		"90m": 90 * time.Minute, "14d": 14 * 24 * time.Hour, "2026-11-14T09:00:00+08:00": 88 * time.Hour} {
		at, err := taskapp.ParseParkUntil(raw, now)
		if err != nil || !at.Equal(now.Add(want)) {
			t.Errorf("%q: %v, %v; want %v", raw, at, err, now.Add(want))
		}
	}
	for _, raw := range []string{"soon", "d", "-1d", "3d-1h", "14d1m", "30d1m", "10s", "2026-11-14"} {
		if at, err := taskapp.ParseParkUntil(raw, now); err == nil {
			t.Errorf("%q was taken as %v", raw, at)
		}
	}
}
