package extmgr

import (
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

// The named launchers.read scope opens exactly GET /api/v1/launchers. A launcher's detail, quota, uses and health
// routes, the per-machine launcher routes and every write stay full-credentials only, so the hub relay answers an
// extension's token with 403 there. The redacted shape itself is covered in the models package's
// models_launchers_extension_host_test.go.
func TestLaunchersReadScopeOpensOnlyTheList(t *testing.T) {
	const list = "GET /api/v1/launchers"
	token := extToken{extension: "notes", scopes: []string{extwire.ScopeLaunchersRead}}

	ok, scope := token.opens(list, "/api/v1/launchers")
	if !ok || scope != extwire.ScopeLaunchersRead {
		t.Fatalf("a token naming launchers.read opens the list: ok=%v scope=%q", ok, scope)
	}
	fullOnly := []string{
		"GET /api/v1/launchers/{name}",
		"GET /api/v1/launchers/{name}/quota",
		"GET /api/v1/launchers/{name}/uses",
		"GET /api/v1/launchers/health",
		"GET /api/v1/launchers/import",
		"GET /api/v1/launchers/presets",
		"GET /api/v1/machines/{mid}/launchers",
		"GET /api/v1/machines/{mid}/launchers/{name}/models",
		"GET /api/v1/machines/{mid}/launchers/{name}/start-options",
		"POST /api/v1/launchers",
		"POST /api/v1/launchers/{name}/check",
		"POST /api/v1/launchers/{name}/refresh-key",
		"POST /api/v1/launchers/{name}/restore",
		"PUT /api/v1/launchers/{name}",
		"DELETE /api/v1/launchers/{name}",
	}
	for _, pattern := range fullOnly {
		ok, scope := token.opens(pattern, pattern)
		if ok || scope != "" {
			t.Errorf("%s opened for the launchers.read token: ok=%v scope=%q", pattern, ok, scope)
		}
	}
	// The one scope opens nothing outside the launcher list.
	if ok, _ := token.opens("GET /api/v1/machines", "/api/v1/machines"); ok {
		t.Error("launchers.read opened the machines list")
	}
}

// A token that does not name the scope cannot reach the list, even with other read scopes; the every-scope token a
// legacy hub_api grant becomes cannot inherit it either (it is a named grant).
func TestLaunchersReadScopeIsNamedOnly(t *testing.T) {
	const list = "GET /api/v1/launchers"
	without := extToken{extension: "notes", scopes: []string{extwire.ScopeMachinesRead, extwire.ScopeAgentsRead}}
	if ok, _ := without.opens(list, "/api/v1/launchers"); ok {
		t.Error("a token without launchers.read opened the list")
	}
	all := extToken{extension: "legacy", all: true}
	if ok, scope := all.opens(list, "/api/v1/launchers"); ok || scope != extwire.ScopeLaunchersRead {
		t.Errorf("the every-scope token inherited launchers.read: ok=%v scope=%q", ok, scope)
	}
	if extension.InEveryScope(extwire.ScopeLaunchersRead) {
		t.Fatal("launchers.read must stay out of extension.InEveryScope")
	}
}
