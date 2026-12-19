package tooltelemetry

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

func TestCustomMCPSettingsAndMounts(t *testing.T) {
	store := testDatabase(t)
	c := New("owner", func() Database { return store }, t.Logf)
	box := secretkey.New(filepath.Join(t.TempDir(), "mcp.key"))
	mux := http.NewServeMux()
	c.MCPServerRoutes(func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, h) }, func(context.Context) ([]proto.AssistantMCPServer, error) {
		return []proto.AssistantMCPServer{{ID: "provided", Plugin: "example-extension", Command: "example-mcp", Args: []string{"private-extension-arg"}}}, nil
	}, box.Seal, box.Open)
	request := func(method, body string, status int) assistantwire.ManagedMCPServers {
		t.Helper()
		w := apiRequest(mux, method, assistantwire.CapabilityMCPServersPath, body)
		if w.Code != status || strings.Contains(w.Body.String(), "private-") || strings.Contains(w.Body.String(), "\"sealed\"") {
			t.Fatalf("bad MCP settings response (status %d, want %d)", w.Code, status)
		}
		var out assistantwire.ManagedMCPServers
		if status == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	put := func(body string) assistantwire.ManagedMCPServers { return request(http.MethodPut, body, http.StatusOK) }
	list := func() assistantwire.ManagedMCPServers { return request(http.MethodGet, "", http.StatusOK) }
	mounts := func() assistantwire.AssistantMCPMounts { return c.MCPMounts(t.Context(), box.Open) }
	put(`{"source":"custom","name":"local","transport":"stdio","command":"example-mcp","args":["private-arg"],"env":{"TOKEN":"private-value","REMOVE":"private-remove"}}`)
	put(`{"source":"custom","name":"remote","transport":"http","url":"https://example.com/private-path?key=private-query","pin_mode":"folded"}`)
	put(`{"source":"extension","name":"provided","extension_id":"example-extension","pin_mode":"folded"}`)
	request(http.MethodPut, `{"source":"extension","name":"provided","extension_id":"example-extension","pin_mode":"pinned","enabled":"disabled"}`, http.StatusBadRequest)
	request(http.MethodPut, `{"source":"custom","name":"persona","transport":"stdio","command":"example"}`, http.StatusBadRequest)
	request(http.MethodPut, `{"source":"custom","name":"local","env":{"BAD=KEY":"private-value"},"enabled":"disabled"}`, http.StatusBadRequest)
	request(http.MethodPut, `{"source":"custom","name":"local","enabled":"paused"}`, http.StatusBadRequest)
	request(http.MethodPut, `{"source":"custom","name":"local","enabled":false}`, http.StatusBadRequest)
	request(http.MethodPut, `{"source":"custom","name":"local","delete":true,"enabled":"disabled"}`, http.StatusBadRequest)
	got := list()
	if len(got.Servers) != 3 || !got.ExtensionsAvailable || !got.Servers[0].Enabled || !got.Servers[0].HasSecrets ||
		!slices.Equal(got.Servers[0].EnvKeys, []string{"REMOVE", "TOKEN"}) || got.Servers[1].URLHost != "example.com" ||
		got.Servers[2].Source != assistantwire.MCPServerExtension || got.Servers[2].PinMode != assistantwire.CapabilityFolded {
		t.Fatalf("unexpected initial MCP view: %+v", got)
	}
	mounted := mounts()
	if len(mounted.Servers) != 1 || mounted.Revision == "" || mounted.Servers[0].Env["TOKEN"] != "private-value" || len(mounted.ExtensionPins) != 1 {
		t.Fatal("saved credential, custom mount or folded extension is missing")
	}
	cp := capabilityHTTP(c, func(context.Context) {})
	putPins := func(update string) {
		t.Helper()
		if w := apiRequest(cp, http.MethodPut, assistantwire.CapabilityPinningPath, update); w.Code != http.StatusOK {
			t.Fatalf("pin update failed: %d %s", w.Code, w.Body)
		}
	}
	putPins(`{"updates":[{"kind":"mcp_server","name":"local","mode":"folded"},{"kind":"mcp_server","name":"remote","mode":"pinned"},{"kind":"mcp_server","name":"provided","mode":"pinned"}]}`)
	if m := mounts(); len(m.Servers) != 1 || m.Servers[0].Name != "remote" || len(m.ExtensionPins) != 1 ||
		m.ExtensionPins[0].Name != "local" || m.Revision == mounted.Revision || list().Servers[0].PinOverride != assistantwire.CapabilityFolded {
		t.Fatal("capability overrides did not change the advertised mount selection")
	}
	putPins(`{"reset_all":true}`)
	var updates sync.WaitGroup
	for _, patch := range []string{
		`{"source":"custom","name":"local","env":{"TOKEN":"private-rotated"}}`,
		`{"source":"custom","name":"local","env":{"REMOVE":null},"pin_mode":"pinned"}`,
	} {
		updates.Go(func() {
			w := apiRequest(mux, http.MethodPut, assistantwire.CapabilityMCPServersPath, patch)
			if w.Code != http.StatusOK {
				t.Errorf("MCP update returned %d", w.Code)
			}
		})
	}
	updates.Wait()
	local := list().Servers[0]
	mounted = mounts()
	if local.PinMode != assistantwire.CapabilityPinned || !slices.Equal(local.EnvKeys, []string{"TOKEN"}) || len(mounted.Servers) != 1 ||
		mounted.Servers[0].Env["TOKEN"] != "private-rotated" {
		t.Fatal("concurrent secret edits lost a change")
	}
	var raw json.RawMessage
	if _, err := store.Setting(t.Context(), mcpServersSetting, &raw); err != nil || strings.Contains(string(raw), "private-") {
		t.Fatal("the stored Manager setting contains protected data in plain text")
	}
	if disabled := put(`{"source":"custom","name":"local","enabled":"disabled"}`); disabled.Servers[0].Enabled {
		t.Fatal("disable update left the custom server enabled")
	}
	if patched := put(`{"source":"custom","name":"local","pin_mode":"default"}`); patched.Servers[0].Enabled {
		t.Fatal("omitting enablement changed the disabled state")
	}
	put(`{"source":"extension","name":"provided","extension_id":"example-extension","pin_mode":"default"}`)
	if m := mounts(); len(m.Servers) != 0 || len(m.ExtensionPins) != 0 || m.Revision != "" {
		t.Fatal("disabled or folded servers supplied an automatic mount")
	}
	if enabled := put(`{"source":"custom","name":"local","enabled":"enabled"}`); !enabled.Servers[0].Enabled {
		t.Fatal("enable update left the custom server disabled")
	}
	if m := mounts(); len(m.Servers) != 1 || m.Servers[0].Name != "local" {
		t.Fatal("the reenabled server was not selected for mounting")
	}
	put(`{"source":"custom","name":"local","delete":true}`)
	if len(list().Servers) != 2 {
		t.Fatal("custom MCP delete was not persisted")
	}
}
