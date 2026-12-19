package watchstall

import (
	"strings"
	"testing"
	"time"
)

func TestMaxWaitBeforeUntil(t *testing.T) {
	untilRemaining := time.Hour
	cases := []struct {
		name      string
		maxWaitS  int
		remaining time.Duration
		want      bool
	}{
		{"default zero always passes", 0, untilRemaining, true},
		{"off minus one passes", -1, untilRemaining, true},
		{"shorter passes", 1800, untilRemaining, true},
		{"equal rejected", 3600, untilRemaining, false},
		{"longer rejected", 7200, untilRemaining, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := MaxWaitBeforeUntil(tc.maxWaitS, tc.remaining); got != tc.want {
				t.Fatalf("MaxWaitBeforeUntil(%d,%s)=%v want %v", tc.maxWaitS, tc.remaining, got, tc.want)
			}
		})
	}
}

func TestMaxWaitOverUntilMessage(t *testing.T) {
	msg := MaxWaitOverUntilMessage(7200, "2026-12-13T12:00:00Z")
	if !strings.Contains(msg, "max_wait_s") || !strings.Contains(msg, "7200") ||
		!strings.Contains(msg, "2026-12-13T12:00:00Z") {
		t.Fatalf("message lacks bound/deadline: %q", msg)
	}
}
