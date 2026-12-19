package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/quota"
)

// serveUsageExtensionForTest is a usage plugin: it reads the gateway's /v1/usage with the key placeholder in its
// Authorization and answers with one row of its own; the row's headline says what the plugin saw of the key.
func serveUsageExtensionForTest() {
	var hub *pserve.Hub
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{ID: "example-usage", Version: "1.0.0",
		Init: func(_ context.Context, _ extension.InitializeParams, h *pserve.Hub) (map[string]any, error) {
			hub = h
			return nil, nil
		},
		Namespaces: map[string]pserve.Handler{"usage": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method != "query" {
				return nil, pserve.UnknownMethod(method)
			}
			var p struct {
				QueryID string `json:"query_id"`
			}
			_ = json.Unmarshal(params, &p)
			var probe quota.Response
			stolen := hub.Call(ctx, "usage.http", map[string]any{"query_id": "not-mine", "url": "/v1/usage"}, &probe)
			var resp quota.Response
			if err := hub.Call(ctx, "usage.http", map[string]any{"query_id": p.QueryID, "method": "GET", "url": "/v1/usage",
				"headers": map[string]string{"Authorization": "Bearer " + quota.KeyPlaceholder}}, &resp); err != nil {
				return nil, err
			}
			return map[string]any{"accounts": []map[string]any{{"provider": "claude", "name": "Pool", "headline": fmt.Sprintf("stolen=%v body=%s", stolen != nil, resp.Body),
				"windows": []map[string]any{{"label": "5h", "used_percent": 40, "group": "5h", "title": "Pool"}}}}}, nil
		}}})
}

func usagePackage(t *testing.T, hosts string) string {
	dir := t.TempDir()
	self, _ := os.Executable()
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "bin", "usage"), []byte("#!/bin/sh\nPERSONA_TEST_PLUGIN=usage exec "+self+" \"$@\"\n"), 0o755)
	manifest := fmt.Sprintf(`{"manifest_version": 1, "id": "example-usage", "name": "Example usage", "version": "1.0.0",
		"engines": {"plugin_protocol": 1}, "runtime": {"command": {%q: "bin/usage"}},
		"contributes": {"usage": [{"id": "example-pool", "name": "Example pool", "hosts": %s}]},
		"permissions": {"launcher_keys": true}}`, runtime.GOOS+"-"+runtime.GOARCH, hosts)
	_ = os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644)
	return dir
}

// A usage extension reads a launcher's gateway without seeing its key: the manager sends the requests with the key put
// in, only while the query runs and only for the extension it asked. A gateway the extension's hosts do not name is not
// asked at all.
func TestUsageThroughAnExtension(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	const key = "sk-example-launcher-key"
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, "bad key", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gw.Close()
	b1Launcher(h, "pool", gw.URL, key)

	if _, err := h.UsageQuery(context.Background(), "example-usage", "pool"); err == nil {
		t.Fatal("not installed yet")
	}
	_, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", master, `{"source": "dir:`+usagePackage(t, `["127.0.0.1"]`)+`"}`)
	if code, out := call(t, mux, "POST", "/api/v1/plugins/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	raw, err := h.UsageQuery(context.Background(), "example-usage", "pool")
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if strings.Contains(s, key) || !strings.Contains(s, "stolen=true") || !strings.Contains(s, `ok`) || !strings.Contains(s, `"group":"5h"`) {
		t.Fatalf("answer %s", s)
	}
	if _, err := h.UsageQuery(context.Background(), "example-usage", "no-such-launcher"); err == nil {
		t.Fatal("a launcher that does not exist")
	}
}

// The extension's hosts limit which gateways it is asked about.
func TestUsageHostsLimitTheGateways(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	gw := httptest.NewServer(http.NotFoundHandler())
	defer gw.Close()
	b1Launcher(h, "pool", gw.URL, "sk-example")
	_, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", master, `{"source": "dir:`+usagePackage(t, `["pool.example.com"]`)+`"}`)
	if code, out := call(t, mux, "POST", "/api/v1/plugins/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if _, err := h.UsageQuery(context.Background(), "example-usage", "pool"); err == nil || !strings.Contains(err.Error(), "does not read") {
		t.Fatalf("%v", err)
	}
}

func TestDirectUsageKeyFollowsHTTPSOrigin(t *testing.T) {
	m := &extension.Manifest{Contributes: map[string]json.RawMessage{
		"usage": json.RawMessage(`[{"id":"direct","name":"Direct","direct":true,"remote_address":"address","remote_key":"read_key"}]`),
	}}
	p := &extension.Extension{Full: m}
	first := json.RawMessage(`{"address":"https://one.example.invalid/prefix"}`)
	same := json.RawMessage(`{"address":"https://one.example.invalid:443/other"}`)
	other := json.RawMessage(`{"address":"https://two.example.invalid"}`)
	local := json.RawMessage(`{"address":"http://127.0.0.1:3425"}`)
	if keys := directUsageKeysToClear(p, first, same); len(keys) != 0 {
		t.Fatalf("same HTTPS origin cleared the key: %v", keys)
	}
	for _, cfg := range []json.RawMessage{other, local, json.RawMessage(`{}`)} {
		if keys := directUsageKeysToClear(p, first, cfg); len(keys) != 1 || keys[0] != "read_key" {
			t.Fatalf("changed or missing HTTPS origin did not clear the key: %v", keys)
		}
	}
	if directUsageKeyNeedsURL(p, "read_key", local) == nil || directUsageKeyNeedsURL(p, "read_key", first) != nil {
		t.Fatal("read key was not restricted to a saved HTTPS origin")
	}
}

// directUsagePackage is a direct usage source whose read key goes with its HTTPS address (remote_address, remote_key).
func directUsagePackage(t *testing.T) string {
	dir := t.TempDir()
	self, _ := os.Executable()
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "bin", "usage"), []byte("#!/bin/sh\nPERSONA_TEST_PLUGIN=usage exec "+self+" \"$@\"\n"), 0o755)
	manifest := fmt.Sprintf(`{"manifest_version": 1, "id": "example-usage", "name": "Example usage", "version": "1.0.0",
		"engines": {"plugin_protocol": 1}, "runtime": {"command": {%q: "bin/usage"}},
		"contributes": {"usage": [{"id": "example-direct", "name": "Example direct", "direct": true, "remote_address": "address", "remote_key": "read_key"}]},
		"configuration": {"type": "object", "properties": {"address": {"type": "string", "format": "uri", "title": "Address"}}},
		"secrets": [{"name": "read_key", "title": "Read key"}]}`, runtime.GOOS+"-"+runtime.GOARCH)
	_ = os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644)
	return dir
}

// Over HTTP, a direct usage source's read key still goes with its HTTPS address (the registry's BoundSecrets and
// SecretNeeds, which the voice extension no longer uses, #28946): no key before an HTTPS address (400 needs_url), the
// same origin keeps it, another origin or no address deletes it and the answer says so (secrets_cleared), and a key
// that cannot be deleted saves nothing (500 secret_not_cleared).
func TestDirectUsageKeyFollowsItsAddressOverHTTP(t *testing.T) {
	h := newTestManager(t)
	store := &flakyStore{extensionStore: newExtensionStore()}
	h.store = store
	startTestExtensions(t, h)
	mux, master := h.routes(), h.cfg.Token
	base := "/api/v1/extensions/example-usage/-/"
	_, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", master, `{"source": "dir:`+directUsagePackage(t)+`"}`)
	if code, out := call(t, mux, "POST", "/api/v1/plugins/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install %d %v", code, out)
	}
	stored := func() bool {
		sealed, _ := store.extensionStore.ExtensionSecrets(context.Background(), "example-usage")
		return sealed["read_key"] != ""
	}
	setKey := func() {
		t.Helper()
		if code, out := call(t, mux, "PUT", base+"secrets/read_key", master, `{"value": "rk-example"}`); code != 200 || !secretSet(out, "read_key") {
			t.Fatalf("set the key: %d %v", code, out)
		}
	}

	for _, config := range []string{`{}`, `{"address": "http://usage.example.invalid"}`} {
		if code, out := putTestExtensionConfig(t, mux, base+"config", master, `{"config": `+config+`}`); code != 200 {
			t.Fatalf("%s: %d %v", config, code, out)
		}
		if code, out := call(t, mux, "PUT", base+"secrets/read_key", master, `{"value": "rk-example"}`); code != 400 || out["code"] != "needs_url" || stored() {
			t.Fatalf("a key under %s: %d %v", config, code, out)
		}
	}
	if code, out := putTestExtensionConfig(t, mux, base+"config", master, `{"config": {"address": "https://one.example.invalid/v1"}}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	setKey()
	if code, out := putTestExtensionConfig(t, mux, base+"config", master, `{"config": {"address": "https://ONE.example.invalid:443/v2"}}`); code != 200 || out["secrets_cleared"] != nil || !stored() {
		t.Fatalf("the same origin: %d %v", code, out)
	}
	if code, out := putTestExtensionConfig(t, mux, base+"config", master, `{"config": {"address": "https://two.example.invalid"}}`); code != 200 ||
		!slices.Equal(toStrings(out["secrets_cleared"]), []string{"read_key"}) || secretSet(out, "read_key") || stored() {
		t.Fatalf("another origin: %d %v", code, out)
	}
	setKey()
	if code, out := putTestExtensionConfig(t, mux, base+"config", master, `{"config": {}}`); code != 200 ||
		!slices.Equal(toStrings(out["secrets_cleared"]), []string{"read_key"}) || stored() {
		t.Fatalf("no address: %d %v", code, out)
	}
	if code, out := putTestExtensionConfig(t, mux, base+"config", master, `{"config": {"address": "https://one.example.invalid"}}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	setKey()
	store.failDelete.Store(true)
	code, out := putTestExtensionConfig(t, mux, base+"config", master, `{"config": {"address": "https://two.example.invalid"}}`)
	store.failDelete.Store(false)
	if code != 500 || out["code"] != "secret_not_cleared" || !stored() {
		t.Fatalf("a key that cannot be deleted: %d %v", code, out)
	}
}

// sameOrigin compares scheme, host and port (the default port written or not), for any address kind.
func TestSameOrigin(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"wss://a.example.com/v1/live", "wss://a.example.com/v2", true},
		{"wss://a.example.com/v1/live", "wss://A.EXAMPLE.com:443/v1/live", true},
		{"ws://gateway.example.com/v1/live", "ws://gateway.example.com:80/x", true},
		{"wss://a.example.com/v1/live", "ws://a.example.com/v1/live", false},
		{"wss://a.example.com/v1/live", "wss://a.example.com:8443/v1/live", false},
		{"wss://a.example.com/v1/live", "wss://b.example.com/v1/live", false},
		{"wss://a.example.com/v1/live", "wss://a.example.com.evil.example/v1/live", false},
		{"wss://a.example.com/v1/live", "", false},
		{"", "", true},
		{"wss://[::1]:9000/v1", "wss://[::1]:9000/v2", true},
		{"https://tts.example.com", "https://TTS.example.com:443/v1/audio/speech", true},
		{"http://tts.example.com/prefix", "http://tts.example.com:80/v1/audio/speech", true},
		{"https://tts.example.com", "http://tts.example.com", false},
		{"https://tts.example.com", "https://tts.example.com:8443", false},
		{"https://tts.example.com", "https://other.example.com", false},
		{"https://tts.example.com", "", false},
	} {
		if got := sameOrigin(tc.a, tc.b); got != tc.same {
			t.Errorf("%q %q: %v", tc.a, tc.b, got)
		}
	}
}
