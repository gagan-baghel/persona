package assistantrecovery

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

// ContextMarkerSuffix is the trailing context-window marker Claude Code appends to a model name for a 1M window.
const ContextMarkerSuffix = "[1m]"

// tierAliases are the names Claude Code resolves to one of its tiers.
var tierAliases = []string{"opus", "sonnet", "haiku", "fable", "best", "opusplan", "default", "inherit"}

// IsTierAlias reports whether m is a name Claude Code resolves to a model of its own, with or without the [1m]
// context marker.
func IsTierAlias(m string) bool {
	return slices.Contains(tierAliases, strings.ToLower(strings.TrimSuffix(m, ContextMarkerSuffix)))
}

// DeclaredModelID normalizes a model id the way the fallback comparison does: trimmed, lower case and without a
// trailing context marker such as "[1m]" (the runtime drops it before calling the gateway).
func DeclaredModelID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if i := strings.LastIndexByte(id, '['); i >= 0 && strings.HasSuffix(id, "]") {
		id = strings.TrimSpace(id[:i])
	}
	return id
}

// ProviderEnv builds the effective environment for a managed launcher. The node shell injects its providerEnv so
// this policy core stays free of launcher environment construction.
type ProviderEnv func(l proto.ManagedLauncher, model, effort string, mainConversation bool) map[string]string

// ManagedConfiguredModels returns the configured model identities a managed launcher names: its primary and tier
// fields and, for Claude launchers, the models its environment points at. Tier aliases are excluded because they are
// not concrete declared ids.
func ManagedConfiguredModels(l proto.ManagedLauncher, providerEnv ProviderEnv) map[string]bool {
	out := map[string]bool{}
	add := func(m string) {
		if id := DeclaredModelID(m); id != "" && !IsTierAlias(id) {
			out[id] = true
		}
	}
	add(l.Model)
	add(l.OpusModel)
	add(l.SonnetModel)
	add(l.FableModel)
	add(l.CustomModel)
	if l.AgentType() == "claude" {
		env := providerEnv(l, "", "", false)
		add(env["ANTHROPIC_MODEL"])
		add(env["ANTHROPIC_DEFAULT_OPUS_MODEL"])
		add(env["ANTHROPIC_DEFAULT_SONNET_MODEL"])
		add(env["ANTHROPIC_DEFAULT_FABLE_MODEL"])
		add(env["ANTHROPIC_CUSTOM_MODEL_OPTION"])
	}
	return out
}
