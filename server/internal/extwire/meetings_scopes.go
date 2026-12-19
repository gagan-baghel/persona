package extwire

// Provider-neutral meetings routes opened to extension tokens.
func init() {
	addRouteScopes(map[string]string{
		"GET /api/v1/meetings/upcoming": ScopeAppointmentsRead,
	})
}
