package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

const (
	RouteConversationPlacement  = "PUT /api/v1/assistant/conversations/{id}/placement"
	ConversationPlacementChats  = "chats"
	ConversationPlacementAgents = "agents"
)

func init() {
	Routes = append(Routes, RouteConversationPlacement)
}

// ConversationPlacement records a Lark-originated assistant conversation placed in the Agents sidebar section (#37843).
type ConversationPlacement struct {
	ConversationID wireids.ConversationID `json:"conversation_id"`
	MachineID      wireids.MachineID      `json:"machine_id"`
}

// ConversationPlacementRequest is the JSON body for PUT /api/v1/assistant/conversations/{id}/placement.
type ConversationPlacementRequest struct {
	Placement string `json:"placement"`
}

// ConversationPlacementReceipt is the JSON response for PUT /api/v1/assistant/conversations/{id}/placement.
type ConversationPlacementReceipt struct {
	ConversationID wireids.ConversationID `json:"conversation_id"`
	Placement      string                 `json:"placement"`
	ListedInAgents bool                   `json:"listed_in_agents"`
	Changed        bool                   `json:"changed"`
}
