package assistantwire

// ConversationGroup is one group of Persona chats in the sidebar (#25940): a tag the user groups by and its color. A
// chat is in the group exactly when it carries the tag; a chat carrying several group tags is in the first of them in
// the list's order (convtags.GroupOf).
type ConversationGroup struct {
	Tag   string `json:"tag"`
	Color string `json:"color"`
}

// ConversationGroupColors are the colors a group may take, named as the web's --hue-* tokens, in the order the clients
// show them. A group without one takes the first one no other group has, starting from the second (convtags).
var ConversationGroupColors = []string{"gray", "blue", "green", "amber", "orange", "pink", "purple", "teal"}

// The routes that change conversation groups (#25940).
const (
	RouteConversationGroups      = "PUT /api/v1/assistant/conversation-groups"
	RouteConversationGroup       = "PUT /api/v1/assistant/conversations/{id}/group"
	RouteConversationGroupRename = "POST /api/v1/assistant/conversation-groups/rename"
)

func init() {
	Routes = append(Routes, RouteConversationGroup, RouteConversationGroupRename, RouteConversationGroups)
}

// ConversationGroupMove is RouteConversationGroup's body: the group the chat goes into ("" takes it out of its group)
// and, for a group that does not exist yet, its color ("" takes the next free one). Current clients send an explicit expected list:
// [] is an empty snapshot. Only the original Web request with just group and optional color may omit it.
// A null or misspelled field never selects the legacy path.
type ConversationGroupMove struct {
	Group                      string              `json:"group"`
	Color                      string              `json:"color,omitempty"`
	ExpectedConversationGroups []ConversationGroup `json:"expected_conversation_groups,case:strict"`
}

// ConversationGroupsUpdate replaces the ordered group list only when
// ExpectedConversationGroups matches the effective list in order, including colors.
// Both lists are required. An empty array matches or saves an empty list.
type ConversationGroupsUpdate struct {
	ConversationGroups         []ConversationGroup `json:"conversation_groups,case:strict"`
	ExpectedConversationGroups []ConversationGroup `json:"expected_conversation_groups,case:strict"`
}

// ConversationGroupRename is RouteConversationGroupRename's body. Only the old Web pair of from and to can omit the snapshot.
type ConversationGroupRename struct {
	From                       string              `json:"from"`
	To                         string              `json:"to"`
	ExpectedConversationGroups []ConversationGroup `json:"expected_conversation_groups,case:strict"`
}

// ConversationGroupAnswer reports whether a group mutation changed the list or a chat.
type ConversationGroupAnswer struct {
	OK      bool `json:"ok"`
	Changed bool `json:"changed"`
}
