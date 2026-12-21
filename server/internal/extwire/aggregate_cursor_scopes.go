package extwire

// The cross-extension read-only cursor is the assistant's own read of the registered sources' public changes, so its
// scope decision is made here rather than in scopes.go. agents.read opens it; the route itself exists only while
// assistant.aggregate_cursor is on.
func init() {
	addRouteScopes(map[string]string{
		"GET /api/v1/assistant/extensions/aggregate-cursor": ScopeAgentsRead,
	})
}
