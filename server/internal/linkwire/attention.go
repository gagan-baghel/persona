// Package linkwire carries the "Needs you" snapshot from the manager to Persona Link.
// See docs/operations/link.md "Needs you".
//
//persona:layer contract
package linkwire

// AttentionMaxItems limits the listed items. More counts the remainder.
const AttentionMaxItems = 20

// Attention includes muted agents and agents awaiting an assistant decision.
// A computer awaiting confirmation receives zero counts, an empty item list and no web URL.
type Attention struct {
	Rev      string          `json:"rev"` // stable snapshot hash
	NeedsYou int             `json:"needs_you"`
	More     int             `json:"more"`
	WebURL   string          `json:"web_url,omitempty"` // public hub URL including its prefix, or the active route
	Items    []AttentionItem `json:"items"`
}

// AttentionItem describes an agent's oldest card handed to the user, or its oldest card.
type AttentionItem struct {
	MachineID     string `json:"machine_id"`
	SessionID     string `json:"session_id"`
	Title         string `json:"title"`                    // at most 80 runes including ellipsis
	Place         string `json:"place"`                    // machine, space and tab, with the same limit as Title
	Kind          string `json:"kind"`                     // permission, plan, question or screen (including a terminal dialog)
	Detail        string `json:"detail"`                   // at most 60 runes including ellipsis
	Muted         bool   `json:"muted"`                    // muted agents and spaces still count
	Notify        bool   `json:"notify"`                   // notify when this first becomes true, including after a handoff
	InteractionID string `json:"interaction_id,omitempty"` // absent when there is no card
	Since         string `json:"since,omitempty"`          // UTC RFC 3339 seconds, absent when unknown
	Route         string `json:"route"`                    // percent-encoded session path relative to WebURL
}
