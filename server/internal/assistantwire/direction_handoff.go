package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

const (
	// RouteDirectionHandoff hands off or replaces a direction (leader) conversation with a new or existing conversation,
	// carrying over compaction summary + recent turns, direction metadata, active leader slot, and open supervised todos.
	RouteDirectionHandoff = "POST /api/v1/assistant/directions/{id}/handoff"
)

func init() {
	Routes = append(Routes, RouteDirectionHandoff)
}

// DirectionHandoffCarry controls whether compaction summary and recent turns are carried into the replacement direction.
type DirectionHandoffCarry string

const (
	DirectionHandoffCarrySummary DirectionHandoffCarry = "summary"
	DirectionHandoffCarryNone    DirectionHandoffCarry = "none"
)

// Valid reports whether c is a recognized carry policy ("" defaults to summary).
func (c DirectionHandoffCarry) Valid() bool {
	return c == "" || c == DirectionHandoffCarrySummary || c == DirectionHandoffCarryNone
}

// DirectionHandoffOldPolicy controls what happens to the old direction conversation after handoff.
type DirectionHandoffOldPolicy string

const (
	DirectionHandoffOldArchive DirectionHandoffOldPolicy = "archive"
	DirectionHandoffOldKeep    DirectionHandoffOldPolicy = "keep"
)

// Valid reports whether p is a recognized old-conversation policy ("" defaults to archive).
func (p DirectionHandoffOldPolicy) Valid() bool {
	return p == "" || p == DirectionHandoffOldArchive || p == DirectionHandoffOldKeep
}

// DirectionHandoffRequest is the payload for POST /api/v1/assistant/directions/{id}/handoff.
type DirectionHandoffRequest struct {
	TargetConversationID wireids.ConversationID    `json:"target_conversation_id,omitempty"`
	Carry                DirectionHandoffCarry     `json:"carry,omitempty"`
	OldConversation      DirectionHandoffOldPolicy `json:"old_conversation,omitempty"`
	Prompt               string                    `json:"prompt,omitempty"`
	MachineID            wireids.MachineID         `json:"machine_id,omitempty"`
	Launcher             string                    `json:"launcher,omitempty"`
	Model                string                    `json:"model,omitempty"`
	Effort               string                    `json:"effort,omitempty"`
	Runtime              string                    `json:"runtime,omitempty"`
	Channel              string                    `json:"channel,omitempty"`
}

// DirectionHandoffResponse is the receipt returned by POST /api/v1/assistant/directions/{id}/handoff.
type DirectionHandoffResponse struct {
	OK                bool                   `json:"ok"`
	OldConversationID wireids.ConversationID `json:"old_conversation_id"`
	NewConversationID wireids.ConversationID `json:"new_conversation_id"`
	MachineID         wireids.MachineID      `json:"machine_id"`
	Carried           bool                   `json:"carried"`
	Archived          bool                   `json:"archived"`
	TransferredTodos  int                    `json:"transferred_todos"`
	DirectionName     string                 `json:"direction_name,omitempty"`
	Project           string                 `json:"project,omitempty"`
}
