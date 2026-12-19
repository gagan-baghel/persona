package instprep

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	// ExtensionInstructionsModeInline is the default mode: all extension instructions stay inline in CLAUDE.md/AGENTS.md.
	ExtensionInstructionsModeInline = "inline"
	// ExtensionInstructionsModeIndexed is the opt-in mode: extension blocks over 512 UTF-8 bytes are materialized to
	// 1-hop managed skill reference files and replaced by compact index lines.
	ExtensionInstructionsModeIndexed = "indexed"
)

// ValidExtensionInstructionsMode reports whether mode is an accepted value ("", "inline", or "indexed").
func ValidExtensionInstructionsMode(mode string) bool {
	return mode == "" || mode == ExtensionInstructionsModeInline || mode == ExtensionInstructionsModeIndexed
}

// NormalizeExtensionInstructionsMode resolves stored or input mode values to canonical "inline" or "indexed".
func NormalizeExtensionInstructionsMode(mode string) string {
	if mode == ExtensionInstructionsModeIndexed {
		return ExtensionInstructionsModeIndexed
	}
	return ExtensionInstructionsModeInline
}

// IsExtensionInstructionsIndexed reports whether the effective mode is "indexed".
func IsExtensionInstructionsIndexed(mode string) bool {
	return mode == ExtensionInstructionsModeIndexed
}

// ValidateExtensionInstructionsModeHTTP validates an optional HTTP PUT field and writes the normalized mode to out.
func ValidateExtensionInstructionsModeHTTP(raw *string, out *string) error {
	if raw == nil {
		return nil
	}
	mode := strings.TrimSpace(*raw)
	if !ValidExtensionInstructionsMode(mode) {
		return i18n.Err("assistant-profile.bad_extension_instructions_mode")
	}
	if out != nil {
		*out = NormalizeExtensionInstructionsMode(mode)
	}
	return nil
}

// ParseExtensionInstructionsModeSetting parses and normalizes a persona_settings JSON string value.
func ParseExtensionInstructionsModeSetting(raw json.RawMessage) (string, error) {
	var mode string
	if err := json.Unmarshal(raw, &mode); err != nil {
		return "", i18n.Err("assistant-profile.bad_extension_instructions_mode")
	}
	mode = strings.TrimSpace(mode)
	if !ValidExtensionInstructionsMode(mode) {
		return "", i18n.Err("assistant-profile.bad_extension_instructions_mode")
	}
	return NormalizeExtensionInstructionsMode(mode), nil
}
