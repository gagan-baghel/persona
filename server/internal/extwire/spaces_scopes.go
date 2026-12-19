package extwire

// ScopeSpaces is the explicit grant for managing domain-space metadata and
// SPACE.md, for listing a space's conversations (each row still subject to
// the extension's information policy), and for reading and writing the words of
// one such conversation through its space's route. It also appoints or dismisses a
// space's supervisor (PUT /api/v1/assistant/spaces/{slug}/supervisor, or a track
// edit carrying `supervisor`), which gives that conversation the supervisor role and
// its tools. It is not implied by the legacy every-scope token. Other conversation reads and starts still require
// assistant.ask and their existing policies.
const ScopeSpaces = "spaces"

func init() {
	addRouteScopes(map[string]string{
		"GET /api/v1/assistant/tracks":                                     ScopeSpaces,
		"POST /api/v1/assistant/tracks":                                    ScopeSpaces,
		"DELETE /api/v1/assistant/spaces/{slug}/supervisor":                ScopeSpaces,
		"PUT /api/v1/assistant/spaces/{slug}/supervisor":                   ScopeSpaces,
		"PUT /api/v1/assistant/tracks/{slug}":                              ScopeSpaces,
		"GET /api/v1/assistant/track-kinds":                                ScopeSpaces,
		"GET /api/v1/assistant/tracks/{slug}/space-md":                     ScopeSpaces,
		"PUT /api/v1/assistant/tracks/{slug}/space-md":                     ScopeSpaces,
		"GET /api/v1/assistant/tracks/{slug}/conversations":                ScopeSpaces,
		"GET /api/v1/assistant/tracks/{slug}/conversations/{id}/messages":  ScopeSpaces,
		"POST /api/v1/assistant/tracks/{slug}/conversations/{id}/messages": ScopeSpaces,
		"GET /api/v1/assistant/tracks/launchers":                           ScopeSpaces,
		"GET /api/v1/assistant/conversations/{id}/categories":              ScopeSpaces,
		"PUT /api/v1/assistant/conversations/{id}/categories":              ScopeSpaces,
	})
}
