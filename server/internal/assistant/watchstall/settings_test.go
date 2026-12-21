package watchstall

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func intPtr(v int) *int { return &v }

func TestBoundsResolution(t *testing.T) {
	for _, tc := range []struct {
		name           string
		cfg            Config
		w              db.ParkWatchCondition
		wantMaxWait    time.Duration
		wantStallAfter time.Duration
	}{
		{name: "defaults", cfg: Config{}, w: db.ParkWatchCondition{}, wantMaxWait: 4 * time.Hour, wantStallAfter: 90 * time.Minute},
		{name: "explicit per-watch", cfg: Config{}, w: db.ParkWatchCondition{MaxWaitS: 1800, StallAfterS: 600},
			wantMaxWait: 30 * time.Minute, wantStallAfter: 10 * time.Minute},
		{name: "per-watch off wins", cfg: Config{}, w: db.ParkWatchCondition{MaxWaitS: -1, StallAfterS: -1}, wantMaxWait: 0, wantStallAfter: 0},
		{name: "setting zero disables default detector",
			cfg: Config{WatchMaxWaitMinutes: intPtr(0), WatchStallAfterMinutes: intPtr(0)},
			w:   db.ParkWatchCondition{}, wantMaxWait: 0, wantStallAfter: 0},
		{name: "setting custom minutes",
			cfg: Config{WatchMaxWaitMinutes: intPtr(120), WatchStallAfterMinutes: intPtr(30)},
			w:   db.ParkWatchCondition{}, wantMaxWait: 2 * time.Hour, wantStallAfter: 30 * time.Minute},
		{name: "invalid setting falls back to default",
			cfg: Config{WatchMaxWaitMinutes: intPtr(99999), WatchStallAfterMinutes: intPtr(-3)},
			w:   db.ParkWatchCondition{}, wantMaxWait: 4 * time.Hour, wantStallAfter: 90 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotMax, gotStall := Bounds(tc.cfg, tc.w)
			if gotMax != tc.wantMaxWait || gotStall != tc.wantStallAfter {
				t.Fatalf("bounds = (%s, %s), want (%s, %s)", gotMax, gotStall, tc.wantMaxWait, tc.wantStallAfter)
			}
		})
	}
}

func TestGuardSwitch(t *testing.T) {
	if !GuardOn(Config{}) {
		t.Fatal("nil switch must default to on")
	}
	off := false
	if GuardOn(Config{WatchStallGuard: &off}) {
		t.Fatal("explicit false must turn the guard off")
	}
	on := true
	if !GuardOn(Config{WatchStallGuard: &on}) {
		t.Fatal("explicit true must stay on")
	}
}

func TestEscalateDuration(t *testing.T) {
	if got := EscalateDuration(Config{}); got != DefaultEscalate {
		t.Fatalf("default escalation = %s, want %s", got, DefaultEscalate)
	}
	if got := EscalateDuration(Config{WatchStallEscalateMinutes: intPtr(1)}); got != time.Minute {
		t.Fatalf("custom escalation = %s, want 1m", got)
	}
	if got := EscalateDuration(Config{WatchStallEscalateMinutes: intPtr(99999)}); got != DefaultEscalate {
		t.Fatalf("invalid escalation falls back: %s", got)
	}
}

func TestValidateWrite(t *testing.T) {
	if msg := ValidateWrite(nil, nil, nil); msg != "" {
		t.Fatalf("nil patch should validate: %q", msg)
	}
	cases := []struct {
		name            string
		max, stall, esc *int
		wantSubstring   string
	}{
		{"max too high", intPtr(1441), nil, nil, "watch_max_wait_minutes"},
		{"max negative", intPtr(-1), nil, nil, "watch_max_wait_minutes"},
		{"stall too high", nil, intPtr(1441), nil, "watch_stall_after_minutes"},
		{"escalate zero", nil, nil, intPtr(0), "watch_stall_escalate_minutes"},
		{"escalate too high", nil, nil, intPtr(121), "watch_stall_escalate_minutes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if msg := ValidateWrite(tc.max, tc.stall, tc.esc); msg == "" || !strings.Contains(msg, tc.wantSubstring) {
				t.Fatalf("ValidateWrite() = %q, want containing %q", msg, tc.wantSubstring)
			}
		})
	}
}
