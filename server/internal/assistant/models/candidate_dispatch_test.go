package models

import (
	"testing"
)

func TestKeepsTier(t *testing.T) {
	p := &ModelProfile{Tiers: map[string]ModelTier{"core": {Launcher: "claude", Aliases: []string{"strong"}}, "dev": {Launcher: "codex"}}}
	prev := TaskDispatch{Tier: "core", Launcher: "claude"}
	for _, c := range []struct {
		params map[string]any
		want   bool
	}{
		{map[string]any{}, true},
		{map[string]any{"tier": "core"}, true},
		{map[string]any{"tier": "strong"}, true},
		{map[string]any{"tier": "dev"}, false},
		{map[string]any{"launcher": "claude"}, false},
		{map[string]any{"model": "m"}, false},
		{map[string]any{"effort": "high"}, true}, // effort alone lays over the kept candidate field by field
	} {
		if got := KeepsTier(p, c.params, prev); got != c.want {
			t.Errorf("keepsTier(%v) = %v, want %v", c.params, got, c.want)
		}
	}
}
