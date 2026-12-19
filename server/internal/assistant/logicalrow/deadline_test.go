package logicalrow

import (
	"testing"
	"time"
)

func TestParseInputDeadlineBounds(t *testing.T) {
	for _, raw := range []string{"10s", "29s", "0s", "-1s", "31m", "31m0s", "1h", "not-a-duration", ""} {
		if d, ok := ParseInputDeadline(raw); ok {
			t.Fatalf("ParseInputDeadline(%q) = %s, true; want rejected", raw, d)
		}
	}
	for _, tc := range []struct {
		raw  string
		want time.Duration
	}{
		{"30s", InputDeadlineMin},
		{"3m", 3 * time.Minute},
		{"150s", InputDeadlineDefault},
		{"30m", InputDeadlineMax},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			got, ok := ParseInputDeadline(tc.raw)
			if !ok || got != tc.want {
				t.Fatalf("ParseInputDeadline(%q) = %s, %v; want %s, true", tc.raw, got, ok, tc.want)
			}
		})
	}
}
