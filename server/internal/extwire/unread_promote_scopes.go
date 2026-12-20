package extwire

func init() {
	addRouteScopes(map[string]string{
		"POST /api/v1/sessions/{mid}/{sid}/unread-promote": ScopeAgentsControl,
	})
}
