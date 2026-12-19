package settings

import "github.com/nwverse/persona/server/internal/i18n"

// defaultAgentNotesDispatchBytes is the full-text budget for working rules when the preference is unset.
const defaultAgentNotesDispatchBytes = 8192

// ValidAgentNotesDispatchBytes reports whether value is an accepted full-text budget, 1 KiB to 32 KiB.
func ValidAgentNotesDispatchBytes(value int) bool {
	return value >= 1024 && value <= 32768
}

// AgentNotesDispatchBudget returns the saved budget, or 8 KiB when it is unset or out of range.
func AgentNotesDispatchBudget(saved *int) int {
	if saved != nil && ValidAgentNotesDispatchBytes(*saved) {
		return *saved
	}
	return defaultAgentNotesDispatchBytes
}

// ValidateAgentNotesDispatchBytes refuses a budget update outside the accepted range; an absent update is valid.
func ValidateAgentNotesDispatchBytes(update *int) error {
	if update != nil && !ValidAgentNotesDispatchBytes(*update) {
		return i18n.Err("assistant-settings_tool.bad_agent_notes_dispatch_bytes")
	}
	return nil
}
