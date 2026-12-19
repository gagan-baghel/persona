package models

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/models/fallback"
	"github.com/nwverse/persona/server/internal/proto"
)

var (
	RunbookOpsTokens = fallback.RunbookOpsTokens
	DevWorkTokens    = fallback.DevWorkTokens
)

func ReplacementAgentKind(name, agent string) string {
	return fallback.ReplacementAgentKind(name, agent)
}
func replacementPriority(name, agent string) int { return fallback.ReplacementPriority(name, agent) }
func isCodexReplacement(name, agent string) bool { return fallback.IsCodexReplacement(name, agent) }
func IsRunbookOpsTask(tier, tierDesc string, readonly bool, title, why string) bool {
	return fallback.IsRunbookOpsTask(tier, tierDesc, readonly, title, why)
}
func IsRunbookOpsTaskText(title, why string) bool { return fallback.IsRunbookOpsTaskText(title, why) }
func IsRunbookOpsTier(name, description string) bool {
	return fallback.IsRunbookOpsTier(name, description)
}
func ContainsWordToken(text string, tokens []string) bool {
	return fallback.ContainsWordToken(text, tokens)
}
func ContainsAnySubstring(text string, subs ...string) bool {
	return fallback.ContainsAnySubstring(text, subs...)
}
func ReplacementReadonlyCompatible(name, agent, source string) bool {
	return fallback.ReplacementReadonlyCompatible(name, agent, source)
}
func SortReplacementOrder[T any](items []T, key func(T) (name, agent string)) {
	fallback.SortReplacementOrder(items, key)
}
func SelectReplacementCandidates[T any](items []T, key func(T) (name, agent string), allowCodexWithOthers bool) []T {
	return fallback.SelectReplacementCandidates(items, key, allowCodexWithOthers)
}

// MachineFallbackCandidates orders the owner's preferred and configured launchers
// before compatible launchers discovered on the destination.
func (c *Component) MachineFallbackCandidates(ctx context.Context, machine, preferred, configured string, alternatives []string) []string {
	var candidates []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || proto.IsExternalLauncher(name) || slices.Contains(candidates, name) {
			return
		}
		candidates = append(candidates, name)
	}
	add(preferred)
	add(configured)
	add(c.host.LauncherNow(ctx))
	for _, fb := range alternatives {
		add(fb)
	}
	type discoveredFallback struct {
		name  string
		agent string
	}
	var discovered []discoveredFallback
	if list, known := c.LaunchersHere(ctx, machine); known {
		agentOf := c.CandidateAgentLookup(ctx, machine, list, known)
		for _, l := range list {
			if l.Source != proto.ExternalLauncherSource && !l.IsAgyProfile() {
				discovered = append(discovered, discoveredFallback{name: l.Name, agent: cmp.Or(l.Agent, agentOf(l.Name))})
			}
		}
	}
	discovered = append(discovered, discoveredFallback{name: "claude", agent: "claude"})
	SortReplacementOrder(discovered, func(d discoveredFallback) (string, string) {
		return d.name, d.agent
	})
	for _, d := range discovered {
		add(d.name)
	}

	return candidates
}
