package assistantrecovery

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
)

// PersistedModelAvailable reports whether a persisted model is valid for a launcher without spawning a CLI probe.
// Managed launchers validate against their declared model list or configured primary/tier models; cached launcher
// catalogs are consulted when present. requireKnown rejects a model when neither source can confirm it. The node shell
// supplies the launcher/catalog lookups and the configured-model set; this function holds the pure matching rules.
func PersistedModelAvailable(ctx context.Context, launcher, model string, requireKnown bool,
	managedLauncher func(string) (proto.ManagedLauncher, bool),
	resolveClaudeArg func(context.Context, string, string) (string, error),
	cachedModels func(string, string) (proto.LauncherModels, bool),
	configuredModels func(proto.ManagedLauncher) map[string]bool) bool {
	if model == "" || !proto.ValidModelID(model) {
		return false
	}
	want := DeclaredModelID(model)
	resolved := model
	agent := ""
	if l, ok := managedLauncher(launcher); ok {
		agent = l.AgentType()
		if agent == "claude" {
			arg, err := resolveClaudeArg(ctx, launcher, model)
			if err != nil {
				return false
			}
			if arg == "" {
				// Explicit default alias or matches the launcher's own default model.
				return true
			}
			resolved = arg
		}
		resolvedWant := DeclaredModelID(firstNonEmpty(resolved, model))
		if len(l.Models) > 0 {
			for _, pm := range l.Models {
				if id := DeclaredModelID(pm.ID); id != "" && (id == want || id == resolvedWant) {
					return true
				}
			}
			for _, extra := range []string{l.Model, l.CustomModel} {
				if id := DeclaredModelID(extra); id != "" && (id == want || id == resolvedWant) {
					return true
				}
			}
			return false
		}
		// No explicit l.Models list: check the launcher's configured primary/tier models (excluding small/haiku
		// background tiers unless they also equal the primary model, since stale small_model/haiku_model entries
		// are a common source of model_not_found deadlocks after automatic fallback).
		if configured := configuredModels(l); len(configured) > 0 {
			return configured[want] || configured[resolvedWant]
		}
	}
	if cached, ok := cachedModels(launcher, agent); ok {
		if cached.Locked != "" {
			return false
		}
		if len(cached.Models) > 0 {
			resolvedWant := DeclaredModelID(firstNonEmpty(resolved, model))
			for _, m := range cached.Models {
				if id := DeclaredModelID(m.ID); id != "" && (id == want || id == resolvedWant) {
					return true
				}
				if r := DeclaredModelID(m.Resolved); r != "" && (r == want || r == resolvedWant) {
					return true
				}
			}
			return false
		}
	}
	return !requireKnown
}

// firstNonEmpty returns the first non-empty string. It mirrors cmp.Or without pulling the cmp package into the
// policy core's signature reading.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
