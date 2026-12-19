package models

import (
	"slices"
	"testing"
)

func TestStoredChannelAliasFiltersProviderModelsByProtocol(t *testing.T) {
	ch := syntheticMultiProtocolChannel()
	caps := MergeRuntimeCaps(BuiltinRuntimeCaps(), nil)
	byAlias := map[string][]string{}
	for _, run := range ch.Runs(caps) {
		al := ch.Alias(run)
		ids := make([]string, 0, len(al.Models))
		for _, m := range al.Models {
			ids = append(ids, m.ID)
		}
		byAlias[al.Name] = ids
	}

	want := map[string][]string{
		"relaygate":       {"claude-opus-5-5", "claude-sonnet-5-5", "gemini-4-neon"},
		"relaygate-codex": {"claude-sonnet-5-5", "gpt-6.2-sol"},
		"agy-relaygate":   {"gemini-4-neon", "gemini-4-argon"},
		"relaygate_api":   {"claude-opus-5-5", "claude-sonnet-5-5", "gemini-4-neon"},
	}
	for name, wantIDs := range want {
		if !slices.Equal(byAlias[name], wantIDs) {
			t.Errorf("alias %q models = %v, want %v", name, byAlias[name], wantIDs)
		}
	}
}
