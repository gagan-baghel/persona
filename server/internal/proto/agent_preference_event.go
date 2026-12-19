package proto

import "github.com/nwverse/persona/server/internal/wireids"

// AgentPreferenceEventType identifies which preferences a client should reload.
type AgentPreferenceEventType string

const (
	PinsEventType                 AgentPreferenceEventType = "pins"
	MutesEventType                AgentPreferenceEventType = "mutes"
	PersonaSessionFilterEventType AgentPreferenceEventType = "persona_session_filter"
)

// AgentPreferenceEvent tells clients to reload the changed preferences.
// MachineID is set when a preference change applies to a single computer (for example a per-computer
// Persona session filter change); when empty, all computers under the event's manager may be affected.
type AgentPreferenceEvent struct {
	Type      AgentPreferenceEventType `json:"type"`
	MachineID wireids.MachineID        `json:"machine_id,omitempty"`
}
