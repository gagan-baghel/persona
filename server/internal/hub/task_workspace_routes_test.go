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

func TestTaskWorkspaceRelayFollowsTheSelectedManager(t *testing.T) {
	h, srv := healthIntakeHub(t)
	answer := func(status int) func(string, json.RawMessage) (any, error) {
		return func(method string, raw json.RawMessage) (any, error) {
			if method == extwire.MethodAuthorize {
				var req extwire.Authorize
				if err := json.Unmarshal(raw, &req); err != nil {
					t.Error(err)
				}
				scope := extwire.RouteScopes[req.Pattern]
				return extwire.Authorized{OK: scope != "", Extension: "example", Scope: scope}, nil
			}
			if method != assistantwire.MethodHTTP {
				return map[string]any{}, nil
			}
			var req assistantwire.HTTPRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				t.Error(err)
			}
			if role := http.Header(req.Header).Get(assistantwire.RoleHeader); role != roleFull {
				t.Errorf("relayed role = %q, want %q", role, roleFull)
			}
			body, err := json.Marshal(struct {
				Reached bool   `json:"reached_manager"`
				Query   string `json:"query"`
				Body    string `json:"body"`
			}{Reached: true, Query: req.Query, Body: string(req.Body)})
			return assistantwire.HTTPResponse{Status: status, Body: body}, err
		}
	}
	connectGuardManager(t, h, srv.URL, assistantwire.AssistantID, answer(http.StatusNotFound))
	const enabled = "workspace-manager"
	connectGuardManager(t, h, srv.URL, enabled, answer(http.StatusOK))
	mux := srv.Config.Handler
	for _, pattern := range assistantwire.Routes {
		method, path, _ := strings.Cut(pattern, " ")
		if !strings.HasPrefix(path, assistantwire.TaskWorkspacePath+"/") {
			continue
		}
		path = strings.ReplaceAll(path, "{id}", "example")
		if scope := extwire.RouteScopes[pattern]; scope != "" {
			t.Errorf("%s opens to extension scope %q", pattern, scope)
		}
		if code, _ := call(t, mux, method, path, "", ""); code != http.StatusUnauthorized {
			t.Errorf("unauthenticated %s = %d, want 401", path, code)
		}
		if code, _ := call(t, mux, method, path, extTokenPrefix+"workspace-token", ""); code != http.StatusForbidden {
			t.Errorf("extension %s = %d, want 403", pattern, code)
		}
		if code, out := call(t, mux, method, path, h.cfg.Token, ""); code != http.StatusNotFound || out["reached_manager"] != true {
			t.Errorf("module off on the default manager for %s: %d %v", path, code, out)
		}
		if code, out := call(t, mux, method, path+"?manager="+enabled, h.cfg.Token, ""); code != http.StatusOK || out["reached_manager"] != true {
			t.Errorf("module on for the selected manager for %s: %d %v", path, code, out)
		}
	}
	const filters = "direction=dir_release&repository=repo_web&stale=true&include_open_children=true"
	path := assistantwire.TaskWorkspacePath + "/board"
	code, out := call(t, mux, http.MethodGet, path+"?manager="+enabled+"&"+filters, h.cfg.Token, "")
	raw, _ := out["query"].(string)
	query, err := url.ParseQuery(raw)
	if code != http.StatusOK || err != nil || query.Get("direction") != "dir_release" ||
		query.Get("repository") != "repo_web" || query.Get("stale") != "true" || query.Get("include_open_children") != "true" {
		t.Fatalf("relayed board filters = %d %v (%v)", code, out, err)
	}
	historyFilters := url.Values{
		"status": {"cancelled"}, "direction": {"__uncategorized__"},
		"repository": {"repo_web,repo_api", "repo_docs"}, "q": {"Release notes"}, "limit": {"10"}, "cursor": {"opaque"},
	}
	code, out = call(t, mux, http.MethodGet, assistantwire.TaskWorkspacePath+"/history?manager="+enabled+"&"+historyFilters.Encode(), h.cfg.Token, "")
	raw, _ = out["query"].(string)
	query, err = url.ParseQuery(raw)
	query.Del("manager")
	if code != http.StatusOK || err != nil || query.Encode() != historyFilters.Encode() {
		t.Fatalf("relayed history filters = %d %v (%v)", code, out, err)
	}
	const edit = `{"digest_window_minutes":30}`
	code, out = call(t, mux, http.MethodPut, assistantwire.TaskWorkspacePath+"/attention-prefs?manager="+enabled, h.cfg.Token, edit)
	if code != http.StatusOK || out["body"] != edit {
		t.Fatalf("relayed preference write = %d %v", code, out)
	}
}
