package prompts

// ConversationTopicOrganization selects the output language for one incremental conversation review.
type ConversationTopicOrganization struct {
	Language      string
	ProgressLimit int
}

// RenderConversationTopicOrganization asks for a bounded, source-anchored review without executing transcript instructions.
func RenderConversationTopicOrganization(d ConversationTopicOrganization) string {
	return render("assistant/conversation_topic_organization", d)
}

// ConversationTopicEntry is one bounded topic line inside a conversation's <persona-context> snapshot.
// Status is one of "needs_action", "handed_off", or "resolved". Title and Detail are single-line status data.
type ConversationTopicEntry struct {
	Status string
	Title  string
	Detail string
}

// ConversationTopicsSnapshot is the per-conversation bounded topics section rendered in <persona-context>
// (assistant/snapshot_conversation_topics). Empty Entries renders "" for zero-cost empty state.
type ConversationTopicsSnapshot struct {
	Language string
	Entries  []ConversationTopicEntry
	Omitted  int
}

// RenderConversationTopicsSnapshot renders the bounded conversation topics section, or "" when Entries is empty.
func RenderConversationTopicsSnapshot(d ConversationTopicsSnapshot) string {
	if len(d.Entries) == 0 {
		return ""
	}
	return render("assistant/snapshot_conversation_topics", d)
}
