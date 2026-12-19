package extwire

// Direction session filing and single-direction reads (#22440): filing places a session under a direction (or on its
// own / removed) without waking models or reading transcripts (leaders.write), and the single-direction read returns
// the direction's metadata, ended tasks and filed sessions (leaders.read). Protected spaces stay hidden from extension
// tokens on both routes.
func init() {
	addRouteScopes(map[string]string{
		"PUT /api/v1/assistant/sessions/{mid}/{sid}/direction": ScopeLeadersWrite,
		"GET /api/v1/assistant/directions/{id}":                ScopeLeadersRead,
	})
}
