package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

// A conversation's knowledge-base project (#31854, assistant/convproject): the list of bindings, one
// conversation's binding or suggestions, and the write that binds or unbinds it. All are owner routes.
const (
	RouteConversationProjects   = "GET /api/v1/assistant/conversation-projects"
	RouteConversationProject    = "GET /api/v1/assistant/conversations/{id}/project"
	RouteConversationProjectSet = "PUT /api/v1/assistant/conversations/{id}/project"
)

func init() {
	Routes = append(Routes, RouteConversationProjects, RouteConversationProject, RouteConversationProjectSet)
}

// ConversationProjectView is one conversation's project: Project is the bound project's slug ("" for none) and Name
// its name ("" while the knowledge base can't name it). Suggestions are offered only while it has none, best first.
type ConversationProjectView struct {
	ConversationID wireids.ConversationID          `json:"conversation_id"`
	MachineID      wireids.MachineID               `json:"machine_id,omitempty"`
	Project        string                          `json:"project"`
	Name           string                          `json:"name,omitempty"`
	Suggestions    []ConversationProjectSuggestion `json:"suggestions,omitempty"`
}

// ConversationProjectSuggestion is a project a conversation's title and tags point to.
type ConversationProjectSuggestion struct {
	Project string `json:"project"`
	Name    string `json:"name"`
}

// ConversationProjectsList is every bound conversation, by conversation id.
type ConversationProjectsList struct {
	Conversations []ConversationProjectView `json:"conversations"`
}

// ConversationProjectSet binds a conversation to Project (a slug, name or alias); "" unbinds it.
type ConversationProjectSet struct {
	Project string `json:"project"`
}
