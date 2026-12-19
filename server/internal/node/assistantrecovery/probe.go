package assistantrecovery

import (
	"strings"
	"time"
)

// SettingsEnv extracts the string env values of a Claude Code settings document. Non-string values are ignored.
func SettingsEnv(s map[string]any) map[string]string {
	out := map[string]string{}
	env, _ := s["env"].(map[string]any)
	for k, v := range env {
		if v, ok := v.(string); ok {
			out[k] = v
		}
	}
	return out
}

// MessagesURL builds the Anthropic Messages endpoint for a validated gateway root. A root already carrying /v1 keeps
// it; a bare root gets /v1 appended.
func MessagesURL(root string) string {
	return strings.TrimSuffix(root, "/v1") + "/v1/messages"
}

// UnavailableLookup classifies a launcher/model pair against the unavailable map at now. The model is tried both as
// written and without the trailing context marker (for example the [1m] variant), matching how the gateway spells the
// same model. It returns available=true when a candidate has an unexpired record, and expiredKeys for records the
// shell may delete. The map is not mutated.
func UnavailableLookup(unavailable map[string]time.Time, launcher, model, contextSuffix string, now time.Time) (available bool, expiredKeys []string) {
	candidates := []string{model}
	if trimmed := strings.TrimSuffix(model, contextSuffix); trimmed != model {
		candidates = append(candidates, trimmed)
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		k := UnavailableKey(launcher, candidate)
		until, ok := unavailable[k]
		if !ok {
			continue
		}
		if now.After(until) {
			expiredKeys = append(expiredKeys, k)
			continue
		}
		return true, expiredKeys
	}
	return false, expiredKeys
}

// ExpiredUnavailableKeys returns every unavailable key whose recorded expiry has passed. The map is not mutated; the
// caller applies the deletions under its lock.
func ExpiredUnavailableKeys(unavailable map[string]time.Time, now time.Time) []string {
	var expired []string
	for k, until := range unavailable {
		if now.After(until) {
			expired = append(expired, k)
		}
	}
	return expired
}

// LauncherUnavailableModels returns the models recorded as unavailable and not expired for launcher, keyed by model
// id. Keys are the launcher+"\x00"+model form.
func LauncherUnavailableModels(unavailable map[string]time.Time, launcher string, now time.Time) map[string]bool {
	used := map[string]bool{}
	for k, until := range unavailable {
		if now.After(until) {
			continue
		}
		l, m, ok := strings.Cut(k, "\x00")
		if ok && l == launcher {
			used[m] = true
		}
	}
	return used
}
