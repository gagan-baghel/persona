package hub

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestPersonalTodosRelayFollowsTheSelectedManager(t *testing.T) {
	h, srv := healthIntakeHub(t)
	const handoffBody = `{"text":"Make a plan","client_id":"send-1"}`
	answer := func(status int) func(string, json.RawMessage) (any, error) {
		return func(method string, params json.RawMessage) (any, error) {
			if method != assistantwire.MethodHTTP {
				return map[string]any{}, nil
			}
			var req assistantwire.HTTPRequest
			if err := json.Unmarshal(params, &req); err != nil {
				t.Error(err)
			}
			if role := http.Header(req.Header).Get(assistantwire.RoleHeader); role != roleFull {
				t.Errorf("relayed role = %q, want %q", role, roleFull)
			}
			if strings.HasSuffix(req.Path, "/handoff") {
				query, err := url.ParseQuery(req.Query)
				if req.Path != assistantwire.PersonalTodosPath+"/items/todo_example/handoff" || err != nil ||
					query.Get("handoff_conversations") != "all" {
					t.Errorf("hand-off did not preserve the path and query: %+v", req)
				}
				if req.Method == http.MethodPost && string(req.Body) != handoffBody {
					t.Errorf("relayed hand-off body = %s", req.Body)
				}
			}
			return assistantwire.HTTPResponse{Status: status, Body: []byte(`{"reached_manager":true}`)}, nil
		}
	}
	connectGuardManager(t, h, srv.URL, assistantwire.AssistantID, answer(http.StatusNotFound))
	const enabled = "checklist-manager"
	manager := connectGuardManager(t, h, srv.URL, enabled, answer(http.StatusOK))
	mux := h.routes()
	code, watch := call(t, mux, http.MethodPost, "/api/v1/auth/tokens", h.cfg.Token, `{"name":"Synthetic watch","kind":"watch"}`)
	if code != 200 || watch["role"] != roleAnswer {
		t.Fatalf("could not create answer-only credential: %d", code)
	}
	watchToken := watch["token"].(string)
	for _, pattern := range assistantwire.Routes {
		method, path, _ := strings.Cut(pattern, " ")
		if !strings.HasPrefix(path, assistantwire.PersonalTodosPath+"/") {
			continue
		}
		if scope := extwire.RouteScopes[pattern]; scope != "" && pattern != http.MethodGet+" "+assistantwire.PersonalTodosPath+"/items" {
			t.Errorf("%s opens to extension scope %q", pattern, scope)
		}
		path = strings.ReplaceAll(path, "{id}", "todo_example")
		body, query := "", ""
		if strings.HasSuffix(path, "/handoff") {
			query = "handoff_conversations=all"
			if method == http.MethodPost {
				body = handoffBody
			}
			if allowed(principal{Role: roleExtension}, method, path) {
				t.Errorf("extension credentials can call %s", pattern)
			}
			before := manager.log()
			if code, _ := call(t, mux, method, path+"?manager="+enabled+"&"+query, watchToken, body); code != http.StatusForbidden || manager.log() != before {
				t.Errorf("answer-only credential for %s: %d", pattern, code)
			}
		}
		if code, out := call(t, mux, method, path+"?"+query, "", body); code != http.StatusUnauthorized {
			t.Errorf("unauthenticated %s: %d %v", pattern, code, out)
		}
		if code, out := call(t, mux, method, path+"?"+query, h.cfg.Token, body); code != http.StatusNotFound || out["reached_manager"] != true {
			t.Errorf("module off on the default manager for %s: %d %v", pattern, code, out)
		}
		if code, out := call(t, mux, method, path+"?manager="+enabled+"&"+query, h.cfg.Token, body); code != http.StatusOK || out["reached_manager"] != true {
			t.Errorf("module on for the selected manager for %s: %d %v", pattern, code, out)
		}
	}
}
