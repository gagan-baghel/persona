package assistantwire

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// The routes of Organize chats (#32854): a proposal of groups for the recent Persona chats, which writes nothing, and
// one write that applies a whole group plan, the proposal or Undo's return to the groups from before it.
const (
	RouteConversationOrganize    = "POST /api/v1/assistant/conversations/organize"
	RouteConversationGroupsApply = "POST /api/v1/assistant/conversation-groups/apply"
)

func init() {
	Routes = append(Routes, RouteConversationOrganize, RouteConversationGroupsApply)
}

// CapabilityConversationOrganize is advertised by a manager that serves both routes; the hub turns the default
// manager's into the hello feature of the same name, which the clients wait for before offering Organize chats.
const CapabilityConversationOrganize = "conversation_organize"

// ConversationOrganizeWindow is how many hours back Organize chats looks, as a JSON number of hours: one of
// ConversationOrganizeWindows. Any other number, a newer client's included, decodes to
// ConversationOrganizeWindowUnknown (the zero value), which the route refuses (#33538).
type ConversationOrganizeWindow int

const (
	ConversationOrganizeWindowUnknown ConversationOrganizeWindow = 0
	ConversationOrganizeWindow6h      ConversationOrganizeWindow = 6
	ConversationOrganizeWindow12h     ConversationOrganizeWindow = 12
	ConversationOrganizeWindow24h     ConversationOrganizeWindow = 24
)

// ConversationOrganizeWindows are the windows Organize chats offers.
var ConversationOrganizeWindows = []ConversationOrganizeWindow{ConversationOrganizeWindow6h, ConversationOrganizeWindow12h, ConversationOrganizeWindow24h}

// UnmarshalJSON reads a number of hours; one Organize chats does not offer is the unknown window. A value that is not
// a whole number is an error.
func (w *ConversationOrganizeWindow) UnmarshalJSON(raw []byte) error {
	var hours int
	if err := json.Unmarshal(raw, &hours); err != nil {
		return err
	}
	*w = ConversationOrganizeWindowUnknown
	if v := ConversationOrganizeWindow(hours); slices.Contains(ConversationOrganizeWindows, v) {
		*w = v
	}
	return nil
}

// Duration is the window as a duration: zero for the unknown window.
func (w ConversationOrganizeWindow) Duration() time.Duration { return time.Duration(w) * time.Hour }

// ConversationOrganizeRequest is RouteConversationOrganize's body: how many hours back to look.
type ConversationOrganizeRequest struct {
	Hours ConversationOrganizeWindow `json:"hours"`
}

// ConversationOrganizeProposal answers RouteConversationOrganize. Considered counts the chats it looked at: the ones
// Recent shows that are in no group and were active in the window. Groups are the proposed groups, new ones and
// existing ones (Existing), each with its chats in Recent's order; a chat in none of them stays where it is. Too few
// chats to organize is an empty Groups with Considered saying how many there were. Nothing is saved until a client
// applies it with RouteConversationGroupsApply.
type ConversationOrganizeProposal struct {
	Hours      ConversationOrganizeWindow  `json:"hours"`
	Considered int                         `json:"considered"`
	Groups     []ConversationOrganizeGroup `json:"groups"`
}

// ConversationOrganizeGroup is one proposed group: its tag, its color, whether the list has it already, and its chats.
type ConversationOrganizeGroup struct {
	Tag           string                   `json:"tag"`
	Color         string                   `json:"color"`
	Existing      bool                     `json:"existing,omitempty"`
	Conversations []wireids.ConversationID `json:"conversations"`
}

// ConversationGroupsApply is RouteConversationGroupsApply's body. In one compare-and-save against
// ExpectedConversationGroups (required; [] is an empty snapshot, as for the other group writes) it replaces the group
// list with ConversationGroups and puts each chat of Moves into its group, "" taking it out of every group the old or
// the new list names. A move's group must be in ConversationGroups, and a chat moves at most once.
type ConversationGroupsApply struct {
	ConversationGroups         []ConversationGroup          `json:"conversation_groups,case:strict"`
	ExpectedConversationGroups []ConversationGroup          `json:"expected_conversation_groups,case:strict"`
	Moves                      []ConversationGroupPlacement `json:"moves"`
}

// ConversationGroupPlacement puts one chat into a group ("" takes it out of its group).
type ConversationGroupPlacement struct {
	ConversationID wireids.ConversationID `json:"conversation_id"`
	Group          string                 `json:"group"`
}
