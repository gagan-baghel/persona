package toolfold

import "slices"

// SensitiveRefusalKey is the i18n message key for a sensitive-tool denial. The hub call chain localizes the
// Message with the conversation language (server/internal/i18n/locales/*/assistant-tool_visibility.json); the
// mcpserver fold edge rejects names absent from the session snapshot before they reach the hub.
const SensitiveRefusalKey = "assistant-tool_visibility.sensitive_refused"

// ToolFoldingEnabled resolves the assistant.tool_folding switch with the current default: protocol-layer folding is
// on for every installation that never stored the setting (a nil pointer), and only an explicit false turns it off.
// Explicit false is the clean one-switch rollback: the manager then runs the migrated legacy marks and the MCP
// server advertises the legacy list byte for byte (the golden tests pin that path).
func ToolFoldingEnabled(stored *bool) bool {
	return stored == nil || *stored
}

// ParseSensitivity maps the manifest/settings wire vocabulary to the closed Sensitivity class. The empty string is
// the manifest default (normal). It returns false for an unknown value so the extension manifest parser rejects the
// field at install instead of silently classifying a typo as normal.
func ParseSensitivity(raw string) (Sensitivity, bool) {
	switch raw {
	case "", SensitivityNormal.String():
		return SensitivityNormal, true
	case SensitivityOutward.String():
		return SensitivityOutward, true
	case SensitivityHigh.String():
		return SensitivityHigh, true
	default:
		return Sensitivity{}, false
	}
}

// BaselineDenied reports whether the scene's sensitive-tool baseline removes one canonical tool name from the list, the
// search snapshot and the call chain.
//
//   - mode is the normalized assistant.tool_folding_sensitive value (SensitiveModeExclude by default;
//     SensitiveModeFold is the fallback that keeps high-sensitivity tools folded and discoverable instead of excluding it).
//   - declared is the extension manifest sensitivity callback (nil means the built-in exact table only). The
//     stronger class wins inside SensitivityOf, so a built-in high-sensitivity name can never be downgraded by a declaration.
//   - allowlist is the effective owner visibility decision's allowlist (the intersection of every
//     active role and session allowlist, canonicalized). A name in it is an explicit owner grant
//     that overrides the scene default; the granted high-sensitivity tool still never enters a
//     fixed Core(scene) (Decide keeps the high-sensitivity-never-eager invariant).
//
// The rule is a pure function so the assistant root only wires facts and the whole matrix is tested in this package.
func BaselineDenied(scene Scene, mode, name string, declared func(string) Sensitivity, allowlist []string) bool {
	if SensitiveModeOrDefault(mode) != SensitiveModeExclude {
		return false
	}
	if slices.Contains(allowlist, name) {
		return false
	}
	return DefaultExcluded(scene, SOTASensitivityOf(name, declared))
}
