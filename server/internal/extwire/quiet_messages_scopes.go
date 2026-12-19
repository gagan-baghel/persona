package extwire

// ScopeConversationsQuietWrite lets an extension or scoped device leave quiet bookkeeping notes in an
// existing non-private assistant conversation without waking the model (POST
// /api/v1/assistant/conversations/{id}/quiet-messages). Granted by name only; it reads no chat content
// and never accesses protected spaces.
const ScopeConversationsQuietWrite = "conversations.quiet_write"

func init() {
	addRouteScopes(map[string]string{
		"POST /api/v1/assistant/conversations/{id}/quiet-messages": ScopeConversationsQuietWrite,
	})
}
