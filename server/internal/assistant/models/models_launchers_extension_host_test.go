package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// extensionLauncherKeys is the exact key set the launchers.read redacted view may carry
// (extwire/contract.go's ScopeLaunchersRead comment). Every other LauncherView JSON key stays with full credentials.
var extensionLauncherKeys = []string{
	"name", "display_name", "kind", "agent", "model", "small_model", "effort",
	"models", "has_key", "hidden", "pi",
}

var extensionProviderModelKeys = []string{"id", "name"}

// strippedLauncherKeys are the fields a redacted view must never name: topology, local configuration, billing and
// secret metadata.
var strippedLauncherKeys = []string{
	"api", "source", "base_url", "subagent_model", "custom_model", "custom_model_name", "custom_model_description",
	"args", "auth", "machines", "permission_modes", "rc_files", "stale", "versions", "opus_model", "sonnet_model",
	"haiku_model", "fable_model", "subagent_force", "has_headers", "header_names", "has_env", "proxy", "no_proxy",
	"timeout_ms", "compact_window", "max_context", "disable_one_million_suffix", "origin", "share", "scope_machines",
	"delivery", "own_service", "key_machines", "legacy_scope", "via_machine", "key_reference",
	"machine_key_references", "definitions", "details", "channel",
}

// extensionListRequest answers GET /api/v1/launchers as an extension's token (the hub already checked its scope).
func extensionListRequest(t *testing.T, s *Component) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/launchers", nil)
	req.Header.Set(assistantwire.RoleHeader, roleExtension)
	req.Header.Set(assistantwire.ExtensionHeader, "notes.extension")
	rec := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(rec, req)
	return rec
}

// seedRedactionProvider stores a launcher carrying every kind of sensitive field through the service's own path.
func seedRedactionProvider(t *testing.T, s *Component) {
	t.Helper()
	putLaunchers(t, s, StoredLauncher{
		ManagedLauncher: proto.ManagedLauncher{
			Name:       "gw",
			BaseURL:    "https://gw.example.com",
			Model:      "m1",
			SmallModel: "m1s",
			Effort:     "high",
			Source:     "preset:test",
			Args:       []string{"--dangerously-skip-permissions"},
			Proxy:      "http://proxy.example.net:8080",
			NoProxy:    "localhost",
			Models: []proto.ProviderModel{{
				ID:            "m1",
				Name:          "Model One",
				ContextWindow: 200000,
				Price:         &proto.ModelPrice{Input: 3, Output: 15},
			}},
		},
		KeySealed:     "sealed-key",
		HeadersSealed: "sealed-headers",
		EnvSealed:     "sealed-env",
		DisplayName:   "Gateway",
	})
}

// An extension's token reads the list: a 200 with the redacted selector view, no sync block and nothing of the
// gateway, proxy, args, key or machine configuration behind a launcher. The built-in claude entry is redacted the
// same way.
func TestLaunchersListRedactedForExtension(t *testing.T) {
	s, f := scopeService(t)
	f.launcherList = []proto.Launcher{{Name: "claude"}}
	seedRedactionProvider(t, s)

	rec := extensionListRequest(t, s)
	if rec.Code != http.StatusOK {
		t.Fatalf("extension list: %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	var out struct {
		Launchers []map[string]json.RawMessage `json:"launchers"`
		Sync      json.RawMessage              `json:"sync"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Sync) != 0 {
		t.Errorf("the extension's answer carries a sync block: %s", out.Sync)
	}
	if len(out.Launchers) != 2 {
		t.Fatalf("want the managed provider and built-in claude, got %d entries", len(out.Launchers))
	}
	for _, entry := range out.Launchers {
		for key := range entry {
			if !slices.Contains(extensionLauncherKeys, key) {
				t.Errorf("extension entry names a key outside the whitelist: %q", key)
			}
		}
		for _, key := range strippedLauncherKeys {
			if _, ok := entry[key]; ok {
				t.Errorf("extension entry still names stripped key %q", key)
			}
		}
		if raw, ok := entry["models"]; ok {
			var models []map[string]json.RawMessage
			if err := json.Unmarshal(raw, &models); err != nil {
				t.Fatal(err)
			}
			for _, m := range models {
				for key := range m {
					if !slices.Contains(extensionProviderModelKeys, key) {
						t.Errorf("extension model names a key outside id/name: %q", key)
					}
				}
			}
		}
	}
	for _, secret := range []string{"gw.example.com", "proxy.example.net", "sealed-key", "context_window", `"price"`, `"args"`, `"sync"`, `"machines"`, `"versions"`, `"rc_files"`, `"origin"`, `"header_names"`} {
		if strings.Contains(body, secret) {
			t.Errorf("the extension's answer leaks %q", secret)
		}
	}
	var names []string
	for _, entry := range out.Launchers {
		names = append(names, strings.Trim(string(entry["name"]), `"`))
	}
	if !slices.Contains(names, "gw") || !slices.Contains(names, "claude") {
		t.Fatalf("both launchers stay listed by name: %v", names)
	}
}

// A full credential's answer is byte-for-byte the old shape: the same request without an extension role still names
// every configuration field and the sync block. The extension branch runs only for the extension role.
func TestLaunchersListFullClientUnchanged(t *testing.T) {
	s, f := scopeService(t)
	f.launcherList = []proto.Launcher{{Name: "claude"}}
	seedRedactionProvider(t, s)

	rec := request(s, "GET", "/api/v1/launchers", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("full list: %d %s", rec.Code, rec.Body)
	}
	body := rec.Body.String()
	for _, kept := range []string{
		`"base_url":"https://gw.example.com"`, `"proxy":"http://proxy.example.net:8080"`, `"no_proxy":"localhost"`,
		`"args":["--dangerously-skip-permissions"]`, `"has_key":true`, `"has_headers":true`, `"has_env":true`,
		`"context_window":200000`, `"price"`, `"origin"`, `"machines"`, `"sync"`,
	} {
		if !strings.Contains(body, kept) {
			t.Errorf("the full-role answer no longer names %q", kept)
		}
	}
	// The full answer keeps the built-in launcher's topology too, which the extension never sees.
	if !strings.Contains(body, `"name":"claude"`) {
		t.Errorf("built-in claude missing from the full list: %s", body)
	}
}

// The scope table: exactly one launcher route opens to an extension, and launchers.read is a named grant that an
// every-scope token does not inherit. The hub relay turns a token without the scope away (the behavioral checks are
// in extmgr's launchers_read_scope_test.go); the assistant service trusts the role the relay set.
func TestLauncherRoutesNeedTheNamedScope(t *testing.T) {
	if got := extwire.RouteScopes["GET /api/v1/launchers"]; got != extwire.ScopeLaunchersRead {
		t.Fatalf("the list needs %q, the table says %q", extwire.ScopeLaunchersRead, got)
	}
	fullOnly := []string{
		"GET /api/v1/launchers/{name}",
		"GET /api/v1/launchers/{name}/quota",
		"GET /api/v1/launchers/{name}/uses",
		"GET /api/v1/launchers/health",
		"GET /api/v1/machines/{mid}/launchers",
		"GET /api/v1/machines/{mid}/launchers/{name}/models",
		"POST /api/v1/launchers",
		"POST /api/v1/launchers/{name}/check",
		"PUT /api/v1/launchers/{name}",
		"DELETE /api/v1/launchers/{name}",
	}
	// A route absent from the table is full-credentials only: naming a scope there would open it to extensions.
	for _, pattern := range fullOnly {
		if scope, ok := extwire.RouteScopes[pattern]; ok {
			t.Errorf("%s must stay full-credentials only, but the table names scope %q", pattern, scope)
		}
	}
	if extension.InEveryScope(extension.ScopeLaunchersRead) {
		t.Error("launchers.read must be granted by name, but an every-scope token inherits it")
	}
	if !slices.Contains(extension.HubScopes, extension.ScopeLaunchersRead) {
		t.Error("launchers.read is not an installable hub scope")
	}
	if _, ok := extension.ScopeTitle(extension.ScopeLaunchersRead); !ok {
		t.Error("launchers.read has no permission title")
	}
	// The contract and extension packages name one string, so manifests, the schema and the relay agree on it.
	if extension.ScopeLaunchersRead != "launchers.read" || extwire.ScopeLaunchersRead != extension.ScopeLaunchersRead {
		t.Fatal("the scope string diverged between extwire and extension")
	}
}
