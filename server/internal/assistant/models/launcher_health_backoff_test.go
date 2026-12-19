package models

import (
	"testing"
	"time"
)

func TestLauncherHealthTransientRetrySchedule(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name     string
		kind     string
		state    string
		fails    int
		interval time.Duration
		wait     time.Duration
	}{
		{"first other failure", ErrKindOther, HealthFailing, 1, time.Hour, 5 * time.Minute},
		{"second timeout", ErrKindTimeout, HealthFailing, 2, time.Hour, 10 * time.Minute},
		{"third failure while blocked", ErrKindOther, HealthBlocked, 3, time.Hour, 20 * time.Minute},
		{"capped by interval", ErrKindTimeout, HealthFailing, 3, 7 * time.Minute, 7 * time.Minute},
		{"retry budget exhausted", ErrKindOther, HealthFailing, 4, time.Hour, 0},
		{"repair in progress", ErrKindTimeout, HealthRepairing, 2, time.Hour, 0},
		{"healthy", "", HealthOK, 0, time.Hour, 0},
		{"auth", ErrKindAuth, HealthFailing, 1, time.Hour, 0},
		{"model route", ErrKindModelRoute, HealthFailing, 1, time.Hour, 0},
		{"outdated CLI", ErrKindCLIOutdated, HealthFailing, 1, time.Hour, 0},
		{"onboarding", ErrKindOnboarding, HealthFailing, 1, time.Hour, 0},
		{"terminal", ErrKindNotInTerminal, HealthBlocked, 1, time.Hour, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := LauncherHealth{State: tc.state, Kind: tc.kind, Fails: tc.fails, CheckedAt: now}
			var want time.Time
			if tc.wait > 0 {
				want = now.Add(tc.wait)
			}
			if at := r.TransientRetryAt(now, tc.interval); !at.Equal(want) {
				t.Fatalf("next transient retry = %v, want %v", at, want)
			}
		})
	}
	r := LauncherHealth{State: HealthFailing, Kind: ErrKindOther, Fails: 1, CheckedAt: now.Add(-HealthStale)}
	if at := r.TransientRetryAt(now, time.Hour); !at.IsZero() {
		t.Fatalf("stale fault still scheduled for %v", at)
	}
}
