package models

import (
	"testing"
)

func TestLauncherHealthUsageLimitProbeModelScope(t *testing.T) {
	for _, tc := range []struct {
		limit, model string
		matches      bool
	}{
		{"You've hit your Opus limit", "claude-sonnet-4-5", false},
		{"You've hit your Opus limit", "", false},
		{"You've hit your Opus limit", "notopus", false},
		{"You've hit your Opus limit", "claude-opus-4-1", true},
		{"You've hit your SONNET limit", "sonnet", true},
		{"You've hit your Haiku limit", "opus", false},
		{"You've hit your weekly limit", "m", true},
	} {
		if got := len(limitFamiliesLeft(limitFamilies(tc.limit), tc.model)) == 0; got != tc.matches {
			t.Errorf("limit=%q model=%q matches=%v, want %v", tc.limit, tc.model, got, tc.matches)
		}
	}
}
