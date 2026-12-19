package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modelhttp"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const viaTestKey = "sk-via-test-0123456789"

// An API connection with via_machine sends its streamed request through that computer's node with the key; without it
// the manager sends directly. Offline and outdated nodes fail clearly without leaking the key.
func TestAPIConnectionSendsThroughAComputer(t *testing.T) {
	var direct, viaNodeHits atomic.Int32
	upstream := httptest.NewServer(noCatalog(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.UserAgent(), modelhttp.UserAgent(); got != want {
			t.Errorf("User-Agent = %q, want %q", got, want)
		}
		if r.Header.Get("X-Sent-By") == "node" {
			viaNodeHits.Add(1)
		} else {
			direct.Add(1)
		}
		if r.Header.Get("x-api-key") != viaTestKey {
			http.Error(w, "no key", 401)
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		for _, ev := range []string{`{"type":"message_start","message":{"model":"m"}}`, `{"type":"content_block_start","content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","delta":{"type":"text_delta","text":"hel"}}`, `{"type":"content_block_delta","delta":{"type":"text_delta","text":"lo"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`, `{"type":"message_stop"}`} {
			fmt.Fprintf(w, "data: %s\n\n", ev)
			w.(http.Flusher).Flush()
		}
	}))
	defer upstream.Close()
	// Local node port probes and background catalog probes are ignored with 404.
	for _, p := range [][2]string{{"/", "persona-ports"}, {"/", compat.PortProbeAgent}, {"/v1/models", modelhttp.UserAgent()}} {
		req, _ := http.NewRequest(http.MethodGet, upstream.URL+p[0], nil)
		req.Header.Set("User-Agent", p[1])
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusNotFound {
			t.Fatalf("probe %v: err=%v resp=%v", p, err, resp)
		}
		resp.Body.Close()
	}
	if direct.Load() != 0 || viaNodeHits.Load() != 0 {
		t.Fatalf("ignored probes counted: direct=%d via=%d", direct.Load(), viaNodeHits.Load())
	}
	s, f, _ := modelService(t)
	devs := &viaDevs{}
	// Wait for background refreshZshrcLaunchers before mutating f.devs.
	settle := func() {
		waitForT5(t, "the launcher refresh", func() bool {
			st := &s.models
			st.ZshrcMu.Lock()
			defer st.ZshrcMu.Unlock()
			return !st.ZshrcRefreshing
		})
	}
	withDevs := func(fn func()) { settle(); f.setDevsT5(devs); defer func() { settle(); f.setDevsT5(nil) }(); fn() }
	save := func(method, path string, body map[string]any) (code int, res string) {
		raw, _ := json.Marshal(body)
		withDevs(func() { code, res = launcherCall(t, f, method, path, string(raw)) })
		return code, res
	}
	conn := map[string]any{"name": "direct", "kind": "api", "api": "messages", "base_url": upstream.URL, "model": "m", "api_key": viaTestKey, "auth": "api_key"}
	if code, res := save("POST", "/api/v1/launchers", conn); code != 200 {
		t.Fatalf("create: %d %s", code, res)
	}
	ask := func() (text string, err error) {
		c, err := s.ApiConfig(context.Background(), assistantwire.ModelBinding{Provider: "launcher.direct"})
		if err != nil {
			return "", err
		}
		withDevs(func() { text, err = s.AiClient(c).Complete(context.Background(), "sys", "hi", 64) })
		return text, err
	}
	// Unset: the manager sends it itself.
	if text, err := ask(); err != nil || text != "hello" || direct.Load() != 1 || devs.calls.Load() != 0 {
		t.Fatalf("direct: %q %v (direct %d, node calls %d)", text, err, direct.Load(), devs.calls.Load())
	}
	// Set: through the computer's node, streamed answer read the same.
	delete(conn, "api_key")
	conn["via_machine"] = "server"
	if code, res := save("PUT", "/api/v1/launchers/direct", conn); code != 200 {
		t.Fatalf("set via_machine: %d %s", code, res)
	}
	stored := s.StoredLaunchers(t.Context())
	if len(stored) != 1 || stored[0].Name != "direct" {
		t.Fatalf("expected one stored provider, got %d", len(stored))
	}
	putLaunchers(t, s, withFreshGatewayCatalogT5(t, stored[0]))
	if code, res := launcherCall(t, f, "GET", "/api/v1/launchers", ""); code != 200 || !strings.Contains(res, `"via_machine":"server"`) {
		t.Fatalf("list: %d %s", code, res)
	}
	// GET /api/v1/launchers starts a background gateway catalog refresh; join it while f.devs is still nil.
	if code, res := launcherCall(t, f, "GET", "/api/v1/launchers/direct", ""); code != 200 || !strings.Contains(res, `"via_machine":"server"`) {
		t.Fatalf("get: %d %s", code, res)
	}
	if text, err := ask(); err != nil || text != "hello" || viaNodeHits.Load() != 1 || direct.Load() != 1 || devs.calls.Load() != 1 {
		t.Fatalf("via: %q %v (via node %d, direct %d)", text, err, viaNodeHits.Load(), direct.Load())
	}
	if saw := devs.lastSaw(); saw.URL != upstream.URL+"/v1/messages" || !strings.Contains(string(saw.Body), `"stream":true`) || saw.TimeoutMS <= 0 {
		t.Fatalf("model.http params: %+v", saw)
	}
	// Test connection goes the same way; the form's choice overrides the stored one.
	probe := func(in ProbeInput) (out map[string]any) {
		withDevs(func() { out = s.ProviderTest(context.Background(), in) })
		return
	}
	if out := probe(ProbeInput{Name: "direct"}); out["ok"] != true || viaNodeHits.Load() != 2 || direct.Load() != 1 {
		t.Fatalf("test through the computer: %v (via node %d, direct %d)", out, viaNodeHits.Load(), direct.Load())
	}
	here := ""
	if out := probe(ProbeInput{Name: "direct", ViaMachine: &here}); out["ok"] != true || viaNodeHits.Load() != 2 || direct.Load() != 2 {
		t.Fatalf("test from the manager: %v (via node %d, direct %d)", out, viaNodeHits.Load(), direct.Load())
	}
	// Offline, unknown and old: errors that say so, never with the key.
	lang := s.host.Lang(context.Background())
	offline := i18n.T(lang, "assistant-models.err_via_offline", i18n.Args{"name": "server"})
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("server: %w", apierr.ErrOffline), offline}, {rpc.ErrClosed, offline},
		{fmt.Errorf("server: %w", devices.ErrNoMachine), i18n.Localize(ErrViaMachine("server"), lang)},
		{&rpc.Error{Code: proto.CodeNodeOutdated, Message: "This computer’s node can’t send model requests yet. Update the node"}, "Update the node"},
	} {
		devs.setErr(tc.err)
		if _, err := ask(); err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), viaTestKey) {
			t.Fatalf("%v: got %v, want it to say %q", tc.err, err, tc.want)
		}
	}
	if direct.Load() != 2 {
		t.Fatal("a failed call through the computer went out directly")
	}
	// Cleared: back to the manager.
	devs.setErr(nil)
	conn["via_machine"] = ""
	if code, res := save("PUT", "/api/v1/launchers/direct", conn); code != 200 {
		t.Fatalf("clear via_machine: %d %s", code, res)
	}
	if _, err := ask(); err != nil || direct.Load() != 3 {
		t.Fatalf("cleared: %v (direct %d)", err, direct.Load())
	}
	// Refused: an unknown computer, or a launcher connection.
	if code, _ := save("PUT", "/api/v1/launchers/direct", map[string]any{"name": "direct", "kind": "api", "api": "messages", "base_url": upstream.URL, "model": "m", "via_machine": "nowhere"}); code != 400 {
		t.Fatalf("unknown computer: %d", code)
	}
	if code, _ := save("POST", "/api/v1/launchers", map[string]any{"name": "cli", "base_url": upstream.URL, "model": "m", "api_key": "k", "via_machine": "server"}); code != 400 {
		t.Fatalf("launcher with via_machine: %d", code)
	}
}

// Concurrent model.http calls through viaDevs must not race on its recorded params or header map (#26341).
func TestViaDevsConcurrentCallNode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Sent-By") != "node" || r.Header.Get("X-Probe") != "ok" {
			w.WriteHeader(http.StatusBadRequest)
		} else {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	devs := &viaDevs{}
	raw, _ := json.Marshal(proto.ModelHTTPParams{Method: http.MethodGet, URL: srv.URL + "/v1/models", Header: map[string][]string{"X-Probe": {"ok"}}})
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			var ans proto.ModelHTTPAnswer
			if out, err := devs.CallNode(context.Background(), "server", proto.MethodModelHTTP, raw); err != nil || json.Unmarshal(out, &ans) != nil || ans.Status != http.StatusNoContent {
				t.Errorf("CallNode: err=%v status=%d", err, ans.Status)
			}
			_ = devs.lastSaw()
		})
	}
	wg.Wait()
	if saw := devs.lastSaw(); devs.calls.Load() != 8 || saw.URL != srv.URL+"/v1/models" {
		t.Fatalf("calls=%d saw=%+v", devs.calls.Load(), saw)
	}
}

// A routed API call or probe authenticates as the computer that sends it, not as the provider's global account or
// another computer (#23745). The sentinel values are synthetic and are never included in test output.
func TestViaMachineRoutedMachineKeyAndProbeOverrides(t *testing.T) {
	const globalKey, routedKey, otherKey, headerName, headerValue = "sk-test-via-global-sentinel", "sk-test-via-routed-sentinel", "sk-test-via-other-sentinel", "X-Route-Sentinel", "synthetic-header"
	s, _, _ := modelService(t)
	direct := StoredLauncher{
		ManagedLauncher: proto.ManagedLauncher{Name: "direct", Kind: "api", API: "messages", BaseURL: "https://gateway.invalid", Model: "m"},
		KeySealed:       sealedKeyT5(t, s, globalKey), HeadersSealed: sealedKeyT5(t, s, headerName+": "+headerValue), ViaMachine: " server ",
	}
	putLaunchers(t, s, direct)
	putMachineKeysT5(t, s, MachineKey{Launcher: "direct", Machine: "other", KeySealed: sealedKeyT5(t, s, otherKey)},
		MachineKey{Launcher: "direct", Machine: "server", KeySealed: sealedKeyT5(t, s, routedKey)})
	checkAPI := func(name, wantKey, wantVia string) map[string]string {
		t.Helper()
		cfg, err := s.ApiConfig(context.Background(), assistantwire.ModelBinding{Provider: "launcher.direct"})
		if err != nil || cfg.APIKey != wantKey || cfg.ViaMachine != wantVia {
			t.Fatalf("%s: err=%v (wrong credential source or destination)", name, err)
		}
		return cfg.Headers
	}
	checkProbe := func(name string, in ProbeInput, wantKey, wantVia string) string {
		t.Helper()
		target, err := s.ProbeTarget(context.Background(), in)
		if err != nil || target.Key != wantKey || target.Via != wantVia {
			t.Fatalf("%s: err=%v (wrong credential source or destination)", name, err)
		}
		return target.Headers
	}
	if checkAPI("API config", routedKey, "server")[headerName] != headerValue || checkProbe("stored-route probe", ProbeInput{Name: "direct"}, routedKey, "server") != headerName+": "+headerValue {
		t.Fatal("routed API config or stored-route probe did not preserve the provider headers")
	}
	here, other := "", " other "
	checkProbe("explicit-manager probe", ProbeInput{Name: "direct", ViaMachine: &here}, globalKey, "")
	checkProbe("form-override probe", ProbeInput{Name: "direct", ViaMachine: &other}, otherKey, "other")
	putMachineKeysT5(t, s, MachineKey{Launcher: "direct", Machine: "other", KeySealed: sealedKeyT5(t, s, otherKey)})
	checkAPI("API config global fallback", globalKey, "server")
	checkProbe("probe global fallback", ProbeInput{Name: "direct"}, globalKey, "server")
	direct.ViaMachine = ""
	putLaunchers(t, s, direct)
	checkAPI("unrouted API config", globalKey, "")
}
