package radar

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestEarlyMinutesSelection(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	created := now.Add(-6*time.Hour - time.Minute)
	due := now.Add(24 * time.Hour)
	tests := []struct {
		name        string
		since       time.Time
		dueAt       *time.Time
		dueDate     string
		blockReason string
		threshold   time.Duration
		want        bool
	}{
		{name: "under six hours", since: now.Add(-5 * time.Hour), want: false},
		{name: "exactly over six hours", since: created, want: true},
		{name: "due moment suppresses", since: created, dueAt: &due, want: false},
		{name: "due date suppresses", since: created, dueDate: "2026-12-19", want: false},
		{name: "structured wait suppresses", since: created, blockReason: "waiting_kind", want: false},
		{name: "unresolved after suppresses", since: created, blockReason: "prerequisite", want: false},
		{name: "active agent suppresses", since: created, blockReason: "agent", want: false},
		{name: "parked review suppresses", since: created, blockReason: "review", want: false},
		{name: "future reminder suppresses", since: created, blockReason: "reminder", want: false},
		{name: "external responsible party suppresses", since: created, blockReason: "responsible", want: false},
		{name: "runtime wait suppresses", since: created, blockReason: "runtime_wait", want: false},
		{name: "missing baseline suppresses", want: false},
		{name: "custom threshold", since: now.Add(-90 * time.Minute), threshold: time.Hour, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			threshold := tt.threshold
			if threshold == 0 {
				threshold = DefaultUnstartedAfter
			}
			minutes, got := EarlyMinutes(now, tt.since, tt.dueAt, tt.dueDate, tt.blockReason, threshold)
			if got != tt.want {
				t.Fatalf("EarlyMinutes() ok = %v, want %v (minutes=%d)", got, tt.want, minutes)
			}
			if got && tt.threshold == 0 && minutes < 360 {
				t.Fatalf("elapsed minutes = %d, want at least the six-hour threshold", minutes)
			}
		})
	}
}

func TestEarlyAlertClearsWhenTheNextStepAppears(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	since := now.Add(-7 * time.Hour)
	due := now.Add(48 * time.Hour)
	if _, ok := EarlyMinutes(now, since, nil, "", "", DefaultUnstartedAfter); !ok {
		t.Fatal("baseline should alert")
	}
	for name, check := range map[string]func() bool{
		"due moment": func() bool { _, ok := EarlyMinutes(now, since, &due, "", "", DefaultUnstartedAfter); return ok },
		"due date": func() bool {
			_, ok := EarlyMinutes(now, since, nil, "2026-12-19", "", DefaultUnstartedAfter)
			return ok
		},
		"wait": func() bool {
			_, ok := EarlyMinutes(now, since, nil, "", "waiting_kind", DefaultUnstartedAfter)
			return ok
		},
		"agent": func() bool { _, ok := EarlyMinutes(now, since, nil, "", "agent", DefaultUnstartedAfter); return ok },
		"dependency": func() bool {
			_, ok := EarlyMinutes(now, since, nil, "", "prerequisite", DefaultUnstartedAfter)
			return ok
		},
		"parked": func() bool { _, ok := EarlyMinutes(now, since, nil, "", "review", DefaultUnstartedAfter); return ok },
	} {
		if check() {
			t.Fatalf("%s did not clear the early alert", name)
		}
	}
}

func TestPhaseKeyIsStableAndDistinct(t *testing.T) {
	at := time.Date(2026, 12, 18, 6, 0, 0, 123456000, time.UTC)
	if got := PhaseKey(at); got != PhaseKey(at) || !strings.HasPrefix(got, "unplanned@") {
		t.Fatalf("phase key is not stable: %q", got)
	}
	if PhaseKey(at) == PhaseKey(at.Add(time.Minute)) {
		t.Fatal("a new stagnation phase must produce a new key")
	}
}

func TestEarlyThresholdAndLadder(t *testing.T) {
	if got := EarlyThreshold(nil); got != 6*time.Hour {
		t.Fatalf("default = %s", got)
	}
	invalid := 0
	if got := EarlyThreshold(&invalid); got != 6*time.Hour {
		t.Fatalf("invalid configured threshold = %s", got)
	}
	custom := 90
	if got := EarlyThreshold(&custom); got != 90*time.Minute {
		t.Fatalf("custom threshold = %s", got)
	}
	if !ValidLadder(time.Hour, 2*time.Hour, 3*time.Hour) {
		t.Fatal("ordered ladder rejected")
	}
	if ValidLadder(3*time.Hour, 2*time.Hour, time.Hour) {
		t.Fatal("unordered ladder accepted")
	}
}

func TestWithOwnershipKeepsUTF8Boundaries(t *testing.T) {
	got := WithOwnership("", strings.Repeat("界", 60), "supervisor")
	if !utf8.ValidString(got) {
		t.Fatalf("truncated direction is not valid UTF-8: %q", got)
	}
}

func TestWithOwnershipNamesDirectionAndSupervisor(t *testing.T) {
	got := WithOwnership("stale", "Platform direction", "lead-1")
	if !strings.Contains(got, "direction=Platform direction") || !strings.Contains(got, "supervisor=lead-1") {
		t.Fatalf("ownership missing: %q", got)
	}
	if WithOwnership("stale", "", "") != "stale" {
		t.Fatal("empty ownership changed detail")
	}
}
