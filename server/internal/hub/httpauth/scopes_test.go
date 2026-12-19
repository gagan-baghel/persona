package httpauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestScopeUsesExactRegisteredPattern(t *testing.T) {
	mux := http.NewServeMux()
	for _, pattern := range []string{
		"GET /api/v1/ws", "GET /api/v1/usage", "GET /api/v1/usage/private", "GET /api/v1/usage/directions",
		"GET /api/v1/agents", "GET /api/v1/agents/triage", "GET /api/v1/machines/{mid}/launchers",
		"GET /api/v1/interactions/history", "POST /api/v1/interactions/{id}/reanswer",
	} {
		mux.Handle(pattern, http.NotFoundHandler())
	}
	for _, test := range []struct {
		method, path, grant, device string
		readOnly                    bool
		missing                     string
	}{
		{"GET", "/api/v1/ws", "", extwire.ScopeAgentsRead, true, ""},
		{"HEAD", "/api/v1/ws", "", extwire.ScopeAgentsRead, false, ""},
		{"POST", "/api/v1/ws", "", "", false, ""},
		{"GET", "/api/v1/agents", "", extwire.ScopeAgentsRead, true, ""},
		{"GET", "/api/v1/agents/triage", "", "", true, ""},
		{"GET", "/api/v1/machines/m/launchers", "", extwire.ScopeAgentsRead, false, ""},
		{"GET", "/api/v1/machines/m/launchers/", "", "", false, ""},
		{"GET", "/api/v1/interactions/history", "", "", false, ""},
		{"POST", "/api/v1/interactions/i/reanswer", "", "", false, ""},
		{"GET", "/api/v1/usage", "health", "", false, "usage"},
		{"HEAD", "/api/v1/usage", "usage", "", true, ""},
		{"GET", "/api/v1/usage/private", "usage", "", false, ""},
		{"GET", "/api/v1/usage/directions?range=8h", "usage", "", false, ""},
		{"POST", "/api/v1/usage", "usage", "", false, ""},
	} {
		request := httptest.NewRequest(test.method, test.path, nil)
		_, pattern := mux.Handler(request)
		allowed, missing := ReadOnlyAccess(mux, request, []string{test.grant})
		if device := DeviceScope(pattern); device != test.device || allowed != test.readOnly || missing != test.missing {
			t.Errorf("%s %s: pattern %q, device %q, read-only %t, missing %q", test.method, test.path, pattern, device, allowed, missing)
		}
	}
}

// An answer-only device can do what the watch does and nothing else: whatever is not named is refused, a GET included.
func TestAnswerRoleOnlyWhatTheWatchDoes(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"POST", "/api/v1/assistant/health/tell", true},
		{"GET", "/api/v1/assistant/health/tell", false},
		{"PUT", "/api/v1/assistant/health/tell", false},
		{"POST", "/api/v1/assistant/health/tell/x", false},
		{"POST", "/api/v1/assistant/health/workouts", false},
		{"POST", "/api/v1/assistant/conversations", false},
		{"GET", "/api/v1/machines", true},
		{"GET", "/api/v1/sessions", true},
		{"HEAD", "/api/v1/sessions", true},
		{"GET", "/api/v1/interactions", true},
		{"GET", "/api/v1/inbox", true},
		{"GET", "/api/v1/sessions/m/s/items", true},
		{"POST", "/api/v1/interactions/x/resolve", true},
		{"POST", "/api/v1/sessions/m/s/messages", true},
		{"POST", "/api/v1/sessions/m/s/seen", true},
		{"POST", "/api/v1/sessions/m/s/interrupt", true},
		{"POST", "/api/v1/inbox/x/done", true},
		{"POST", "/api/v1/inbox/x/draft", true},
		{"POST", "/api/v1/inbox/x/reply", true},
		{"POST", "/api/v1/inbox/x/suggestion", true}, // what it may do with it the manager checks
		// The Milk Frog's art for the watch's row and face (WatchPetPack.fetch), and nothing else of any package.
		{"GET", "/api/v1/personas/nwverse/pet/pet.json", true},
		{"GET", "/api/v1/personas/nwverse/pet/face-needs_you.png", true},
		{"GET", "/api/v1/personas/nwverse/pet/working.png", true},

		{"GET", "/api/v1/personas", false},
		{"GET", "/api/v1/personas/nwverse/persona.json", false},
		{"GET", "/api/v1/personas/nwverse/pet/", false},
		{"GET", "/api/v1/personas/nwverse/pet/..", false},
		{"GET", "/api/v1/personas/nwverse/pet/.hidden.png", false},
		{"GET", "/api/v1/personas/nwverse/pet/sub/x.png", false},
		{"GET", "/api/v1/personas/nwverse/pet/notes.txt", false},
		{"GET", "/api/v1/personas/u-0123abcd/pet/pet.json", false}, // an uploaded look
		{"GET", "/api/v1/personas/other/pet/pet.json", false},
		{"POST", "/api/v1/personas/nwverse/pet/pet.json", false},
		{"GET", "/api/v1/ws", false},
		{"GET", "/api/v1/machines/m/file", false},
		{"GET", "/api/v1/machines/m/file/download", false},
		{"GET", "/api/v1/machines/m/fs", false},
		{"GET", "/api/v1/machines/m/fs/find", false},
		{"GET", "/api/v1/machines/m/stat", false},
		{"GET", "/api/v1/machines/m/dirs", false},
		{"GET", "/api/v1/machines/m/git/status", false},
		{"GET", "/api/v1/machines/m/launchers", false},
		{"GET", "/api/v1/machines/m/launchers/x/models", false},
		{"GET", "/api/v1/machines/m/ports/8000/connect", false},
		{"GET", "/api/v1/sessions/m/s/screen", false},
		{"GET", "/api/v1/sessions/m/s/info", false},
		{"GET", "/api/v1/auth/tokens", false},
		{"GET", "/api/v1/devices/x/prefs", false},
		{"GET", "/api/v1/devices/x/sessions", false},
		{"GET", "/api/v1/inbox/x", false},
		{"GET", "/api/v1/inbox/done", false}, // the done items' history: the watch lists only the inbox
		{"GET", "/api/v1/inbox/done/days?tz=UTC", false},
		{"POST", "/api/v1/inbox/x/handoff", false}, // it writes in the main conversation
		{"GET", "/api/v1/inbox/mutes", false},
		{"GET", "/api/v1/plugins/x/y", false},
		{"GET", "/api/v1/sessions/m/s/items/x", false},
		{"GET", "/api/v1/machines/", false},

		{"POST", "/api/v1/devices", false},
		{"PUT", "/api/v1/devices/x/prefs", false},
		{"POST", "/api/v1/sessions", false},
		{"POST", "/api/v1/sessions/m/s/keys", false},
		{"POST", "/api/v1/sessions/m/s/attach", false},
		{"POST", "/api/v1/inbox/refresh", false},
		{"POST", "/api/v1/inbox/x/doc/status", false},
		{"POST", "/api/v1/inbox/done", false},
		{"POST", "/api/v1/inbox/bulk", false},
		{"POST", "/api/v1/auth/tokens", false},
		{"POST", "/api/v1/machines", false},
		{"PUT", "/api/v1/interactions/x/resolve", false},
		{"DELETE", "/api/v1/sessions/m/s/messages", false},
	} {
		if got := AnswerAllowed(c.method, c.path); got != c.want {
			t.Errorf("%s %s: allowed=%v, want %v", c.method, c.path, got, c.want)
		}
	}
}

// The two standard A2A endpoints speak their own A2A-Version negotiation, so DeviceScope maps them to the agents.a2a
// scope rather than a Persona protocol scope; admission uses exactly this to skip the private protocol floor (#35436).
func TestDeviceScopeStandardA2AAndAgentRoutes(t *testing.T) {
	for _, pattern := range []string{assistantwire.A2ACard, assistantwire.A2ARPC} {
		if got := DeviceScope(pattern); got != assistantwire.ScopeA2A {
			t.Errorf("%s: got scope %q, want %q", pattern, got, assistantwire.ScopeA2A)
		}
	}
	checked := 0
	for pattern, want := range extwire.RouteScopes {
		_, path, _ := strings.Cut(pattern, " ")
		if path == "/api/v1/agents/triage" || path != "/api/v1/agents" && !strings.HasPrefix(path, "/api/v1/agents/") {
			continue
		}
		if got := DeviceScope(pattern); got != want {
			t.Errorf("%s: got scope %q, want %q", pattern, got, want)
		}
		checked++
	}
	if checked != 8 {
		t.Fatalf("checked %d Agent routes, want all 8", checked)
	}
	// The triage's switches are the assistant's route, not a personal Agent's: an extension's agents.read reads them
	// (#17851), a scoped device does not.
	const triage = "GET /api/v1/agents/triage"
	if extwire.RouteScopes[triage] != extwire.ScopeAgentsRead {
		t.Fatalf("%s needs %q for an extension, want %s", triage, extwire.RouteScopes[triage], extwire.ScopeAgentsRead)
	}
	if got := DeviceScope(triage); got != "" {
		t.Fatalf("triage: got %q, want no scoped-device scope", got)
	}
}
