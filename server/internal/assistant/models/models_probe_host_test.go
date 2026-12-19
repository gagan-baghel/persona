package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modelhttp"
	"github.com/nwverse/persona/server/internal/proto"
)

func probeResult(t *testing.T, mux http.Handler, path, body string) map[string]any {
	t.Helper()
	code, raw := launcherCall(t, mux, "POST", path, body)
	if code != 200 {
		t.Fatalf("%s: %d %s", path, code, raw)
	}
	if strings.Contains(raw, fakeKey) || strings.Contains(raw, "hdr-secret-value") {
		t.Fatalf("%s leaked a secret: %s", path, raw)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Without auth, a stored provider or a preset (an app from before auth was read, typing a gateway) the test request
// carries both credential headers, the version, the custom headers and a 1-token "ping".
func TestProviderTestWithoutAuthSendsBothHeaders(t *testing.T) {
	_, mux := launcherTestService(t)
	var got *http.Request
	var body map[string]any
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Clone(context.Background())
		_ = json.NewDecoder(r.Body).Decode(&body)
		_, _ = w.Write([]byte(`{"type":"message","content":[]}`))
	}))
	defer gw.Close()
	out := probeResult(t, mux, "/api/v1/launchers/test",
		`{"base_url":"`+gw.URL+`","api_key":"Bearer `+fakeKey+`","headers":"X-Team: hdr-secret-value","model":"glm-5.3"}`)
	if out["ok"] != true || out["model"] != "glm-5.3" {
		t.Fatalf("test failed: %v", out)
	}
	if got.URL.Path != "/v1/messages" || got.Header.Get("x-api-key") != fakeKey || got.Header.Get("Authorization") != "Bearer "+fakeKey ||
		got.Header.Get("anthropic-version") != "2023-06-01" || got.Header.Get("X-Team") != "hdr-secret-value" {
		t.Fatalf("request: %s %v", got.URL.Path, got.Header)
	}
	if body["max_tokens"] != float64(1) || body["model"] != "glm-5.3" || !strings.Contains(jsonText(body["messages"]), "ping") {
		t.Fatalf("body: %v", body)
	}
}

func TestProviderProbesUserAgent(t *testing.T) {
	_, mux := launcherTestService(t)
	for _, operation := range []struct {
		name, route, method, path, response string
	}{
		{"test", "/api/v1/launchers/test", http.MethodPost, "/v1/messages", `{"type":"message","content":[]}`},
		{"discover", "/api/v1/launchers/discover", http.MethodGet, "/v1/models", `{"data":[{"id":"m"}]}`},
	} {
		for _, header := range []struct {
			name, value, want string
		}{
			{"default", "", modelhttp.UserAgent()},
			{"custom", "uSeR-aGeNt: custom-client/1", "custom-client/1"},
		} {
			t.Run(operation.name+"/"+header.name, func(t *testing.T) {
				var sawPrimary atomic.Bool
				gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != operation.method || r.UserAgent() != header.want {
						t.Errorf("request: %s %s User-Agent %q, want method %s and User-Agent %q", r.Method, r.URL.Path, r.UserAgent(), operation.method, header.want)
					}
					if r.URL.Path == operation.path {
						sawPrimary.Store(true)
					}
					_, _ = w.Write([]byte(operation.response))
				}))
				defer gw.Close()
				body, err := json.Marshal(map[string]string{"base_url": gw.URL, "model": "m", "headers": header.value})
				if err != nil {
					t.Fatal(err)
				}
				out := probeResult(t, mux, operation.route, string(body))
				if out["error"] != nil || (operation.name == "test" && out["ok"] != true) {
					t.Fatalf("probe failed: %v", out)
				}
				if !sawPrimary.Load() {
					t.Fatalf("did not request %s", operation.path)
				}
			})
		}
	}
}

// A 401 reads as an auth failure, and the gateway echoing the key back does not put it in the error.
func TestProviderTest401IsAuthFailureWithoutTheKey(t *testing.T) {
	_, mux := launcherTestService(t)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid key ` + r.Header.Get("x-api-key") + `"}}`))
	}))
	defer gw.Close()
	out := probeResult(t, mux, "/api/v1/launchers/test", `{"base_url":"`+gw.URL+`/v1","api_key":"`+fakeKey+`","model":"m"}`)
	msg, _ := out["error"].(string)
	if out["ok"] != false || !strings.Contains(msg, "认证失败（401）") || !strings.Contains(msg, "invalid key ***") {
		t.Fatalf("401: %v", out)
	}
}

func TestProviderTestTimesOut(t *testing.T) {
	_, mux := launcherTestService(t)
	release := make(chan struct{})
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer gw.Close()
	defer close(release)
	old := ProbeTimeout
	ProbeTimeout = 200 * time.Millisecond
	defer func() { ProbeTimeout = old }()
	out := probeResult(t, mux, "/api/v1/launchers/test", `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`","model":"m"}`)
	if msg, _ := out["error"].(string); out["ok"] != false || !strings.Contains(msg, "没有响应") {
		t.Fatalf("timeout: %v", out)
	}
}

// With a name the stored key and headers are used; what the request gives wins.
func TestProviderTestUsesTheStoredProvider(t *testing.T) {
	_, mux := launcherTestService(t)
	var key, team string
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, team = r.Header.Get("x-api-key"), r.Header.Get("X-Team")
	}))
	defer gw.Close()
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers",
		`{"name":"gw","base_url":"`+gw.URL+`","model":"m1","api_key":"`+fakeKey+`","headers":"X-Team: hdr-secret-value"}`); code != 200 {
		t.Fatal(raw)
	}
	if out := probeResult(t, mux, "/api/v1/launchers/test", `{"name":"gw"}`); out["ok"] != true || out["model"] != "m1" || key != fakeKey || team != "hdr-secret-value" {
		t.Fatalf("stored: %v %q %q", out, key, team)
	}
	probeResult(t, mux, "/api/v1/launchers/test", `{"name":"gw","api_key":"sk-test-other","headers":""}`)
	if key != "sk-test-other" || team != "" {
		t.Fatalf("override: %q %q", key, team)
	}
	// Another address never gets the stored key or headers.
	var otherKey, otherTeam string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherKey, otherTeam = r.Header.Get("x-api-key"), r.Header.Get("X-Team")
	}))
	defer other.Close()
	probeResult(t, mux, "/api/v1/launchers/test", `{"name":"gw","base_url":"`+other.URL+`"}`)
	if otherKey != "" || otherTeam != "" {
		t.Fatalf("stored secrets went to another gateway: %q %q", otherKey, otherTeam)
	}
	probeResult(t, mux, "/api/v1/launchers/test", `{"name":"gw","base_url":"`+gw.URL+`/"}`)
	if key != fakeKey || team != "hdr-secret-value" {
		t.Fatalf("same gateway lost the stored secrets: %q %q", key, team)
	}
}

// The three shapes of /v1/models all read; the catalog fills in what the gateway left out.
func TestProviderDiscoverParsesThreeShapes(t *testing.T) {
	_, mux := launcherTestService(t)
	for name, body := range map[string]string{
		"data":   `{"data":[{"id":"claude-opus-4-8","display_name":"Opus 4.8"},{"id":"own-model","context_length":64000},{"id":"own-model"}]}`,
		"models": `{"models":[{"slug":"claude-opus-4-8"},{"model_id":"own-model","max_input_tokens":64000}]}`,
		"array":  `["claude-opus-4-8",{"id":"own-model","context_window":64000}]`,
	} {
		var auth string
		gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/models" {
				w.WriteHeader(404)
				return
			}
			auth = r.Header.Get("Authorization") + "|" + r.Header.Get("x-api-key")
			_, _ = w.Write([]byte(body))
		}))
		out := probeResult(t, mux, "/api/v1/launchers/discover", `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`"}`)
		gw.Close()
		var models []proto.ProviderModel
		_ = json.Unmarshal([]byte(jsonText(out["models"])), &models)
		if len(models) != 2 || out["error"] != nil {
			t.Fatalf("%s: %v", name, out)
		}
		if auth != "Bearer "+fakeKey+"|"+fakeKey {
			t.Fatalf("%s auth: %q", name, auth)
		}
		opus, own := models[0], models[1]
		if opus.ID != "claude-opus-4-8" || opus.Name != "Opus 4.8" || opus.ContextWindow != 1000000 || opus.DefaultEffort != "medium" || len(opus.Efforts) != 5 {
			t.Fatalf("%s opus: %+v", name, opus)
		}
		if own.ID != "own-model" || own.ContextWindow != 64000 || len(own.Efforts) != 0 {
			t.Fatalf("%s own: %+v", name, own)
		}
	}
}

func TestProviderDiscoverErrors(t *testing.T) {
	_, mux := launcherTestService(t)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == fakeKey {
			_, _ = w.Write([]byte(`{"object":"list"}`))
			return
		}
		w.WriteHeader(401)
	}))
	defer gw.Close()
	if out := probeResult(t, mux, "/api/v1/launchers/discover", `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`"}`); !strings.Contains(jsonText(out["error"]), "认不出") {
		t.Fatalf("unknown shape: %v", out)
	}
	if out := probeResult(t, mux, "/api/v1/launchers/discover", `{"base_url":"`+gw.URL+`","api_key":"sk-test-wrong"}`); !strings.Contains(jsonText(out["error"]), "401") {
		t.Fatalf("401: %v", out)
	}
	if out := probeResult(t, mux, "/api/v1/launchers/discover", `{"base_url":"ftp://x"}`); !strings.Contains(jsonText(out["error"]), "Base URL") {
		t.Fatalf("bad url: %v", out)
	}
	if out := probeResult(t, mux, "/api/v1/launchers/discover", `{"name":"nope"}`); !strings.Contains(jsonText(out["error"]), "nope") {
		t.Fatalf("no such: %v", out)
	}
}

// Headers are sealed like the key: GET says has_headers only, PUT without them keeps them, "" clears them; the
// new fields round-trip, an old client's PUT keeps them, and the node gets the headers in the clear.
func TestLauncherHeadersSealedAndNewFields(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	create := `{"name":"gw","base_url":"https://gw.example.com","model":"glm-5.3","api_key":"` + fakeKey + `",
		"headers":"X-Team: hdr-secret-value","models":[{"id":"glm-5.3","context_window":1000000,"efforts":["low","high","max"],"default_effort":"high"}],
		"opus_model":"glm-5.3","subagent_force":true,"proxy":"http://127.0.0.1:7890","no_proxy":"localhost","timeout_ms":600000,
		"compact_window":180000,"max_context":1000000,"effort":"high"}`
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", create); code != 200 || strings.Contains(raw, "hdr-secret-value") {
		t.Fatal(code, raw)
	}
	stored := s.StoredLaunchers(ctx)
	if len(stored) != 1 || stored[0].HeadersSealed == "" || stored[0].Headers != "" || strings.Contains(jsonText(stored), "hdr-secret-value") {
		t.Fatalf("stored: %+v", stored)
	}
	_, list := launcherCall(t, mux, "GET", "/api/v1/launchers", "")
	if strings.Contains(list, "hdr-secret-value") || strings.Contains(list, fakeKey) {
		t.Fatal("secret in GET", list)
	}
	var got struct{ Launchers []LauncherView }
	_ = json.Unmarshal([]byte(list), &got)
	v := got.Launchers[0]
	if !v.HasHeaders || !v.HasKey || len(v.Models) != 1 || v.Models[0].ContextWindow != 1000000 || v.OpusModel != "glm-5.3" || !v.SubagentForce ||
		v.Proxy == "" || v.NoProxy != "localhost" || v.TimeoutMS != 600000 || v.CompactWindow != 180000 || v.MaxContext != 1000000 || v.Effort != "high" {
		t.Fatalf("view: %+v", v)
	}
	managed := mustManagedForNodes(t, s, ctx)
	if len(managed) != 1 || managed[0].Headers != "X-Team: hdr-secret-value" || !managed[0].HasHeaders || managed[0].APIKey != fakeKey {
		t.Fatalf("managed: %+v", managed)
	}
	// An app from before #2455: no new fields in its PUT; they stay.
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/launchers/gw", `{"base_url":"https://gw.example.com","model":"glm-5.2"}`); code != 200 {
		t.Fatal(raw)
	}
	l := s.StoredLaunchers(ctx)[0]
	if l.HeadersSealed == "" || len(l.Models) != 1 || l.Effort != "high" || l.Model != "glm-5.2" || l.KeySealed == "" {
		t.Fatalf("kept: %+v", l)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/launchers/gw", `{"base_url":"https://gw.example.com","model":"glm-5.2","headers":"","effort":""}`); code != 200 {
		t.Fatal(raw)
	}
	if l := s.StoredLaunchers(ctx)[0]; l.HeadersSealed != "" || l.Effort != "" {
		t.Fatalf("cleared: %+v", l)
	}
	if m := mustManagedForNodes(t, s, ctx); m[0].Headers != "" || m[0].HasHeaders {
		t.Fatalf("cleared managed: %+v", m)
	}
}

// A bypass list that is the gateway's host alone (iOS's Proxy › No Proxy, #6238) follows the gateway to a new address,
// as the web form sends it back unchanged; any other list stays as it is.
func TestNoProxyOfTheGatewayFollowsItsAddress(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"gw","base_url":"https://GW.example.com/anthropic","model":"m1",
		"api_key":"`+fakeKey+`","no_proxy":"gw.example.com"}`); code != 200 {
		t.Fatal(code, raw)
	}
	for _, tc := range []struct{ body, want string }{
		{`{"base_url":"https://other.example.com/anthropic","model":"m1","no_proxy":"gw.example.com"}`, "other.example.com"},
		{`{"base_url":"https://third.example.com","model":"m1"}`, "third.example.com"},                          // a client without the field
		{`{"base_url":"https://third.example.com","model":"m1","no_proxy":"gw.example.com"}`, "gw.example.com"}, // same address
		{`{"base_url":"https://fourth.example.com","model":"m1","no_proxy":"third.example.com, localhost"}`, "third.example.com, localhost"},
		{`{"base_url":"https://fourth.example.com","model":"m1","no_proxy":"FOURTH.example.com,"}`, "FOURTH.example.com,"},
		{`{"base_url":"https://fifth.example.com","model":"m1","no_proxy":"FOURTH.example.com,"}`, "fifth.example.com"},
	} {
		if code, raw := launcherCall(t, mux, "PUT", "/api/v1/launchers/gw", tc.body); code != 200 {
			t.Fatal(code, raw)
		}
		if got := s.StoredLaunchers(ctx)[0].NoProxy; got != tc.want {
			t.Errorf("%s: no_proxy %q, want %q", tc.body, got, tc.want)
		}
	}
}

// The launcher's own environment (#5953) is sealed like the key: GET says has_env only, PUT without it keeps it, ""
// clears it, and the node gets it in the clear.
func TestLauncherEnvSealed(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	create := `{"name":"gw","base_url":"https://gw.example.com","model":"glm-5.3","api_key":"` + fakeKey + `",
		"env":"# no proxy for this one\nHTTPS_PROXY=\nX_TEAM_TOKEN=env-secret-value"}`
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", create); code != 200 || strings.Contains(raw, "env-secret-value") {
		t.Fatal(code, raw)
	}
	stored := s.StoredLaunchers(ctx)
	if len(stored) != 1 || stored[0].EnvSealed == "" || stored[0].Env != "" || strings.Contains(jsonText(stored), "env-secret-value") {
		t.Fatalf("stored: %+v", stored)
	}
	_, list := launcherCall(t, mux, "GET", "/api/v1/launchers", "")
	var got struct{ Launchers []LauncherView }
	_ = json.Unmarshal([]byte(list), &got)
	if strings.Contains(list, "env-secret-value") || len(got.Launchers) != 1 || !got.Launchers[0].HasEnv {
		t.Fatal("GET:", list)
	}
	if m := mustManagedForNodes(t, s, ctx); len(m) != 1 || !m[0].HasEnv || m[0].Env != "# no proxy for this one\nHTTPS_PROXY=\nX_TEAM_TOKEN=env-secret-value" {
		t.Fatalf("managed: %+v", m)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/launchers/gw", `{"base_url":"https://gw.example.com","model":"glm-5.2"}`); code != 200 || s.StoredLaunchers(ctx)[0].EnvSealed == "" {
		t.Fatal("a PUT without env dropped it:", raw)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/launchers/gw", `{"base_url":"https://gw.example.com","model":"glm-5.2","env":"BAD NAME=1"}`); code == 200 || strings.Contains(raw, "BAD NAME") {
		t.Fatal("a bad line went in, or the error quotes it:", code, raw)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/launchers/gw", `{"base_url":"https://gw.example.com","model":"glm-5.2","env":""}`); code != 200 {
		t.Fatal(raw)
	}
	if l, m := s.StoredLaunchers(ctx)[0], mustManagedForNodes(t, s, ctx)[0]; l.EnvSealed != "" || m.Env != "" || m.HasEnv {
		t.Fatalf("cleared: %+v / %+v", l, m)
	}
}

// kind:api Messages providers go to the nodes; Responses ones do not.
func TestManagedForNodesSendsMessagesAPIProviders(t *testing.T) {
	s, _ := launcherTestService(t)
	ctx := context.Background()
	key, _ := s.SealKey(fakeKey)
	_ = s.PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Name: "msg", Kind: "api", API: "messages", BaseURL: "https://a.example.com", Model: "m"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Name: "plain", Kind: "api", BaseURL: "https://b.example.com", Model: "m"}, KeySealed: key},
		{ManagedLauncher: proto.ManagedLauncher{Name: "resp", Kind: "api", API: "responses", BaseURL: "https://c.example.com", Model: "m"}, KeySealed: key},
	})
	var names []string
	for _, l := range mustManagedForNodes(t, s, ctx) {
		names = append(names, l.Name)
	}
	if strings.Join(names, ",") != "msg,plain" {
		t.Fatalf("managed: %v", names)
	}
}

// A redirect is not followed: Go would carry x-api-key and the custom headers to the other host.
func TestProviderProbeDoesNotFollowRedirects(t *testing.T) {
	_, mux := launcherTestService(t)
	var leaked string
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("x-api-key") + r.Header.Get("X-Team")
	}))
	defer elsewhere.Close()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusFound)
	}))
	defer gw.Close()
	probeResult(t, mux, "/api/v1/launchers/test", `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`","headers":"X-Team: hdr-secret-value","model":"m"}`)
	probeResult(t, mux, "/api/v1/launchers/discover", `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`","headers":"X-Team: hdr-secret-value"}`)
	if leaked != "" {
		t.Fatalf("followed the redirect with the credentials: %q", leaked)
	}
}

// An oversized probe body is refused with 413 before anything is sent.
func TestProviderProbeBodyTooLarge(t *testing.T) {
	_, mux := launcherTestService(t)
	big := `{"base_url":"https://gw.example.com","model":"` + strings.Repeat("m", 2<<20) + `"}`
	if code, _ := launcherCall(t, mux, "POST", "/api/v1/launchers/test", big); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("code %d", code)
	}
}

// Recorded 403 bodies (#4482). Anthropic's region block comes before the key is looked at; the rest are a key that
// lacks access, at Anthropic and at other vendors, and keep the plain 403 text.
const (
	anthropicRegionBlocked = `{"type":"error","error":{"type":"forbidden","message":"Request not allowed"}}`
	anthropicPermission    = `{"type":"error","error":{"type":"permission_error","message":"Your API key does not have permission to use the specified resource."}}`
	openAIStyleForbidden   = `{"error":{"message":"The API key doesn't have permission to access this model","type":"permission_denied_error"}}`
	plainForbidden         = `<html><body>403 Forbidden</body></html>`
)

func forbiddenGateway(t *testing.T, body string) *httptest.Server {
	t.Helper()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(gw.Close)
	return gw
}

// Anthropic's region block reads as the network's region, not the key, names vendors that open here, and carries a
// code; test and discover alike.
func TestProviderProbeRegionBlocked(t *testing.T) {
	_, mux := launcherTestService(t)
	gw := forbiddenGateway(t, anthropicRegionBlocked)
	for _, path := range []string{"/api/v1/launchers/test", "/api/v1/launchers/discover"} {
		out := probeResult(t, mux, path, `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`","model":"claude-sonnet-5-5"}`)
		msg := jsonText(out["error"])
		if out["code"] != ProbeCodeRegionBlocked || !strings.Contains(msg, "地区") || !strings.Contains(msg, "DeepSeek") ||
			!strings.Contains(msg, "智谱 GLM") || strings.Contains(msg, "Anthropic 官方、") || strings.Contains(msg, "国际版") ||
			strings.Contains(msg, "没有权限") || strings.Contains(msg, "Request not allowed") {
			t.Fatalf("%s: %v", path, out)
		}
	}
}

// Other 403s keep the gateway's explanation and use the authorization code.
func TestProviderTestOtherForbiddenUnchanged(t *testing.T) {
	_, mux := launcherTestService(t)
	for name, c := range map[string]struct{ body, said string }{
		"anthropic permission": {anthropicPermission, "does not have permission"},
		"other vendor":         {openAIStyleForbidden, "access this model"},
		"html":                 {plainForbidden, "403 Forbidden"},
	} {
		gw := forbiddenGateway(t, c.body)
		out := probeResult(t, mux, "/api/v1/launchers/test", `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`","model":"m"}`)
		msg := jsonText(out["error"])
		if out["code"] != "auth" || !strings.Contains(msg, "没有权限（403）") || !strings.Contains(msg, c.said) {
			t.Fatalf("%s: %v", name, out)
		}
	}
}

// The region block is said in the request's language, the vendors' names too.
func TestProviderTestRegionBlockedEnglish(t *testing.T) {
	s, _ := launcherTestService(t)
	gw := forbiddenGateway(t, anthropicRegionBlocked)
	out := s.ProviderTest(i18n.With(context.Background(), i18n.En), ProbeInput{BaseURL: gw.URL, APIKey: fakeKey, Model: "m"})
	msg := jsonText(out["error"])
	if out["code"] != ProbeCodeRegionBlocked || !strings.Contains(msg, "region") || !strings.Contains(msg, "DeepSeek, ") {
		t.Fatalf("en: %v", out)
	}
}

// A non-Anthropic gateway answering 403 with the bare generic phrase keeps its own 403 text (#4482 review).
func TestProviderTestGenericNotAllowedElsewhere(t *testing.T) {
	_, mux := launcherTestService(t)
	gw := forbiddenGateway(t, `{"error":{"message":"Request not allowed"}}`)
	out := probeResult(t, mux, "/api/v1/launchers/test", `{"base_url":"`+gw.URL+`","api_key":"`+fakeKey+`","model":"m"}`)
	msg := jsonText(out["error"])
	if out["code"] != "auth" || !strings.Contains(msg, "没有权限（403）") || !strings.Contains(msg, "Request not allowed") {
		t.Fatalf("%v", out)
	}
}

// pongGateway answers a connection test in api's protocol, keeping the last request's body in *body. It has no model
// catalog (noCatalog). The server closes with the test.
func pongGateway(t *testing.T, api string, body *map[string]any) string {
	pong := map[string]string{
		"responses": "data: {\"type\":\"response.completed\"}\n\n",
		"chat":      "data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n",
		"messages":  `{"type":"message","content":[]}`,
	}[api]
	gateway := httptest.NewServer(noCatalog(func(w http.ResponseWriter, r *http.Request) {
		*body = nil
		_ = json.NewDecoder(r.Body).Decode(body)
		_, _ = w.Write([]byte(pong))
	}))
	t.Cleanup(gateway.Close)
	return gateway.URL
}

func TestProviderTestInheritsSavedEffortWithoutSaving(t *testing.T) {
	for _, api := range []string{"responses", "messages", "chat"} {
		t.Run(api, func(t *testing.T) {
			s, mux := launcherTestService(t)
			var body map[string]any
			saved, _ := json.Marshal(map[string]any{"name": "gateway", "kind": "api", "api": api, "model": "saved-model", "base_url": pongGateway(t, api, &body), "api_key": fakeKey, "effort": "high"})
			if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", string(saved)); code != http.StatusOK {
				t.Fatal(raw)
			}
			if r := modelRequest(s, "PATCH", "kb", `{"revision":0,"provider":"launcher.gateway","effort":"low"}`); r.Code != http.StatusOK {
				t.Fatal(r.Body.String())
			}
			launcherCall(t, mux, "GET", "/api/v1/launchers/gateway", "") // waits for its catalog discovery (#25509) to end
			_, before := launcherCall(t, mux, "GET", "/api/v1/model-config", "")
			for _, tc := range []struct {
				name, want string
				explicit   bool
				effort     any
			}{
				{name: "default", want: "high"},
				{name: "null", explicit: true, effort: nil, want: "high"},
				{name: "override", explicit: true, effort: "max", want: "max"},
				{name: "off", explicit: true, effort: "off", want: "off"},
				{name: "cleared-provider-draft", explicit: true, effort: "", want: ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					draft := map[string]any{"name": "gateway", "model": "draft-model"}
					if tc.explicit {
						draft["effort"] = tc.effort
					}
					raw, _ := json.Marshal(draft)
					result := probeResult(t, mux, "/api/v1/launchers/test", string(raw))
					if result["ok"] != true || result["effort"] != tc.want || result["model"] != "draft-model" {
						t.Errorf("wrong tested configuration: %v, want effort %q", result, tc.want)
					}
					want := map[string]any{}
					ai.ApplyReasoningEffort(want, api, "draft-model", tc.want)
					for _, field := range []string{"reasoning", "reasoning_effort", "thinking", "output_config"} {
						if !reflect.DeepEqual(body[field], want[field]) {
							t.Errorf("payload %s = %v, want %v", field, body[field], want[field])
						}
					}
				})
			}
			for _, tc := range []struct{ effort, want string }{
				{"", "high"}, {"max", "max"}, {"off", "off"},
			} {
				c, err := s.ApiConfig(context.Background(), assistantwire.ModelBinding{Provider: "launcher.gateway", Effort: tc.effort})
				if err != nil || c.ReasoningEffort != tc.want {
					t.Errorf("runtime effort %q: got %q, %v; want %q", tc.effort, c.ReasoningEffort, err, tc.want)
				}
			}
			_, after := launcherCall(t, mux, "GET", "/api/v1/model-config", "")
			if before != after {
				t.Fatal("a connection test changed purpose or provider configuration")
			}
		})
	}
}

func TestProviderTestUsesDraftModelAndEffortWithoutSaving(t *testing.T) {
	for _, tc := range []struct {
		api, model, effort, field string
		want                      any
	}{
		{"responses", "draft-model", "max", "reasoning", map[string]any{"effort": "max"}},
		{"responses", "draft-model", "off", "reasoning", map[string]any{"effort": "none"}},
		{"chat", "draft-model", "max", "reasoning_effort", "max"},
		{"chat", "draft-model", "off", "reasoning_effort", "none"},
		{"messages", "draft-model", "high", "output_config", map[string]any{"effort": "high"}},
		{"messages", "claude-haiku-5-5", "off", "thinking", map[string]any{"type": "disabled"}},
		{"messages", "claude-sonnet-5-5", "off", "thinking", map[string]any{"type": "between_tools"}},
		{"messages", "claude-opus-5-5", "off", "output_config", map[string]any{"effort": "low"}},
	} {
		t.Run(tc.api+"/"+tc.model+"/"+tc.effort, func(t *testing.T) {
			_, mux := launcherTestService(t)
			var body map[string]any
			saved, _ := json.Marshal(map[string]any{"name": "gateway", "kind": "api", "api": tc.api, "model": "saved-model", "base_url": pongGateway(t, tc.api, &body), "api_key": fakeKey})
			if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", string(saved)); code != http.StatusOK {
				t.Fatal(raw)
			}
			launcherCall(t, mux, "GET", "/api/v1/launchers/gateway", "") // waits for its catalog discovery (#25509) to end
			_, before := launcherCall(t, mux, "GET", "/api/v1/model-config", "")
			draft, _ := json.Marshal(map[string]any{"name": "gateway", "model": tc.model, "effort": tc.effort})
			result := probeResult(t, mux, "/api/v1/launchers/test", string(draft))
			if result["ok"] != true || result["model"] != tc.model || result["effort"] != tc.effort || result["ms"] == nil {
				t.Fatalf("draft combination was not verified: %v", result)
			}
			if body["model"] != tc.model || !reflect.DeepEqual(body[tc.field], tc.want) {
				t.Fatalf("draft not sent to provider: model=%v %s=%v", body["model"], tc.field, body[tc.field])
			}
			_, after := launcherCall(t, mux, "GET", "/api/v1/model-config", "")
			if before != after {
				t.Fatal("a draft connection test changed model configuration")
			}
			stored := probeResult(t, mux, "/api/v1/launchers/test", `{"name":"gateway"}`)
			if stored["model"] != "saved-model" || stored["effort"] != "" {
				t.Fatalf("draft test changed provider defaults: %v", stored)
			}
		})
	}
}

func TestProviderTestCannotVerifyUnsupportedEffort(t *testing.T) {
	_, mux := launcherTestService(t)
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{}`))
	}))
	defer gateway.Close()
	draft, _ := json.Marshal(map[string]any{"api": "messages", "base_url": gateway.URL, "api_key": fakeKey, "model": "m", "effort": "not-an-effort"})
	result := probeResult(t, mux, "/api/v1/launchers/test", string(draft))
	if result["ok"] != false || result["code"] != "unsupported_effort" || result["effort"] != nil {
		t.Fatalf("unsupported combination marked verified: %v", result)
	}
	if calls != 0 {
		t.Fatalf("unsupported effort reached the provider: %d requests", calls)
	}
}

func TestChatProbeReasoningEffortRetry(t *testing.T) {
	for _, tc := range []struct {
		name, rejection       string
		rejections, wantCalls int
		ok                    bool
	}{
		{"field rejected", `{"error":{"message":"Unsupported parameter: 'reasoning_effort'"}}`, 1, 2, true},
		{"field rejected twice", `{"error":{"message":"Unsupported parameter: 'reasoning_effort'"}}`, 2, 2, false},
		{"value rejected", `{"error":{"message":"unsupported reasoning_effort \"high\""}}`, 1, 1, false},
		{"ceiling rejected", `{"error":{"code":"reasoning_effort_above_ceiling","message":"reasoning_effort high exceeds the ceiling"}}`, 1, 1, false},
		{"ceiling code with generic message", `{"error":{"code":"reasoning_effort_above_ceiling","message":"Unsupported parameter","param":"reasoning_effort"}}`, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []map[string]any
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				requests = append(requests, body)
				if len(requests) <= tc.rejections {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(tc.rejection))
					return
				}
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n"))
			}))
			defer gateway.Close()
			s, _ := launcherTestService(t)
			effort := "high"
			out := s.ProviderTest(context.Background(), ProbeInput{BaseURL: gateway.URL, Model: "m", API: "chat", Effort: &effort})
			if len(requests) != tc.wantCalls || out["ok"] != tc.ok {
				t.Fatalf("requests=%d out=%v", len(requests), out)
			}
			if tc.ok && tc.wantCalls == 2 && out["effort"] != "" {
				t.Fatalf("degraded probe still verified effort: %v", out)
			}
			if requests[0]["reasoning_effort"] != "high" {
				t.Fatalf("first request: %v", requests[0])
			}
			if tc.wantCalls == 2 {
				if _, present := requests[1]["reasoning_effort"]; present {
					t.Fatalf("retry kept the rejected field: %v", requests[1])
				}
			}
		})
	}
}

func TestChatEffortUsesDeclaredModelCapabilities(t *testing.T) {
	s, mux := launcherTestService(t)
	var body map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n"))
	}))
	defer gateway.Close()
	saved, _ := json.Marshal(map[string]any{
		"name": "chat", "kind": "api", "api": "chat", "base_url": gateway.URL, "model": "limited", "effort": "high",
		"models": []proto.ProviderModel{{ID: "limited", Efforts: []string{"low"}}, {ID: "unknown"}, {ID: "none", NoEffort: true},
			{ID: "direct-off", Efforts: []string{"low"}, AllEfforts: []string{"none", "low"}}},
	})
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", string(saved)); code != http.StatusOK {
		t.Fatal(raw)
	}
	for _, tc := range []struct {
		name, model, effort, resolved, wire string
	}{
		{name: "declared list excludes level", model: "limited", effort: "high"},
		{name: "declared list includes level", model: "limited", effort: "low", resolved: "low", wire: "low"},
		{name: "off is a separate control", model: "limited", effort: "off", resolved: "off", wire: "none"},
		{name: "empty list is unknown", model: "unknown", effort: "high", resolved: "high", wire: "high"},
		{name: "unlisted model is unknown", model: "unlisted", effort: "max", resolved: "max", wire: "max"},
		{name: "explicit no effort suppresses a level", model: "none", effort: "high"},
		{name: "explicit no effort suppresses off", model: "none", effort: "off"},
		{name: "direct levels include none", model: "direct-off", effort: "off", resolved: "off", wire: "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config, err := s.ApiConfig(context.Background(), assistantwire.ModelBinding{Provider: "launcher.chat", Model: tc.model, Effort: tc.effort})
			if err != nil || config.ReasoningEffort != tc.resolved {
				t.Fatalf("resolved effort = %q, %v; want %q", config.ReasoningEffort, err, tc.resolved)
			}
			effort := tc.effort
			out := s.ProviderTest(context.Background(), ProbeInput{Name: "chat", Model: tc.model, Effort: &effort})
			if out["ok"] != true || out["effort"] != tc.resolved && (tc.resolved != "" || out["effort"] != nil) {
				t.Fatalf("probe = %v, want resolved effort %q", out, tc.resolved)
			}
			if tc.wire == "" {
				if _, present := body["reasoning_effort"]; present {
					t.Fatalf("unsupported effort was sent: %v", body)
				}
			} else if body["reasoning_effort"] != tc.wire {
				t.Fatalf("wire effort = %v, want %q", body["reasoning_effort"], tc.wire)
			}
		})
	}
}

func TestChatProbeResolvesLegacyTierAliasCapabilities(t *testing.T) {
	s, _ := launcherTestService(t)
	var body map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = nil
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n"))
	}))
	defer gateway.Close()
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "old", Kind: "api", API: "chat", BaseURL: gateway.URL, Model: "sonnet", SonnetModel: "limited",
		Models: []proto.ProviderModel{{ID: "limited", Efforts: []string{"low"}, AllEfforts: []string{"none", "low"}}},
	}})
	for _, tc := range []struct{ effort, resolved, wire string }{
		{effort: "high"},
		{effort: "low", resolved: "low", wire: "low"},
	} {
		t.Run(tc.effort, func(t *testing.T) {
			config, err := s.ApiConfig(context.Background(), assistantwire.ModelBinding{Provider: "launcher.old", Model: "Sonnet[1m]", Effort: tc.effort})
			if err != nil || config.Model != "limited" || config.ReasoningEffort != tc.resolved {
				t.Fatalf("runtime = %+v, %v; want model limited and effort %q", config, err, tc.resolved)
			}
			effort := tc.effort
			out := s.ProviderTest(context.Background(), ProbeInput{Name: "old", Model: "Sonnet[1m]", Effort: &effort})
			if out["ok"] != true || out["model"] != "limited" || out["effort"] != tc.resolved && (tc.resolved != "" || out["effort"] != nil) {
				t.Fatalf("probe = %v, want model limited and effort %q", out, tc.resolved)
			}
			if body["model"] != "limited" || body["reasoning_effort"] != tc.wire && (tc.wire != "" || body["reasoning_effort"] != nil) {
				t.Fatalf("wire request = %v, want model limited and effort %q", body, tc.wire)
			}
		})
	}
}

func TestChatDiscoveryDoesNotResolveUnusedDefaultAlias(t *testing.T) {
	s, _ := launcherTestService(t)
	var modelLists int
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			modelLists++
			_, _ = w.Write([]byte(`{"data":[{"id":"concrete"}]}`))
		case "/v1/model-capabilities":
			http.NotFound(w, r)
		default:
			t.Errorf("request = %s %s, want model discovery", r.Method, r.URL.Path)
		}
	}))
	defer gateway.Close()
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "old", Kind: "api", API: "chat", BaseURL: gateway.URL, Model: "sonnet",
	}})
	out := s.ProviderDiscover(context.Background(), ProbeInput{Name: "old"})
	if out["error"] != nil || modelLists != 1 {
		t.Fatalf("discovery = %v, model lists = %d; want the gateway model list", out, modelLists)
	}
	probe := s.ProviderTest(context.Background(), ProbeInput{Name: "old"})
	if probe["ok"] != false || probe["error"] == nil || modelLists != 1 {
		t.Fatalf("unresolved named probe = %v, model lists = %d; want a local alias error", probe, modelLists)
	}
}

func TestChatDefaultTriageOffValueFallbackAndCache(t *testing.T) {
	var requests []map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests = append(requests, body)
		if body["reasoning_effort"] == "none" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"unsupported_value","message":"Unsupported value: 'none'. Supported values are: 'minimal', 'low', 'medium', 'high'.","param":"reasoning_effort"}}`))
			return
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n"))
	}))
	defer gateway.Close()
	s, mux := launcherTestService(t)
	create := `{"name":"chat-triage","kind":"api","api":"chat","base_url":` + strconv.Quote(gateway.URL) + `,"model":"m","api_key":` + strconv.Quote(fakeKey) + `}`
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", create); code != http.StatusOK {
		t.Fatal(raw)
	}
	binding, err := s.ResolveModel(context.Background(), "inbox.triage")
	if err != nil || binding.Provider != "launcher.chat-triage" || binding.Effort != "off" {
		t.Fatalf("default triage binding = %+v, %v", binding, err)
	}
	config, err := s.ApiConfig(context.Background(), binding)
	if err != nil {
		t.Fatal(err)
	}
	client := ai.New(config)
	for i := 0; i < 2; i++ {
		if _, err := client.Chat(context.Background(), ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "ping"}}}); err != nil {
			t.Fatal(err)
		}
	}
	config.ReasoningEffort = "high"
	if _, err := ai.New(config).Chat(context.Background(), ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "ping"}}}); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 4 {
		t.Fatalf("requests = %d, want 4: %v", len(requests), requests)
	}
	if requests[0]["reasoning_effort"] != "none" || requests[3]["reasoning_effort"] != "high" {
		t.Fatalf("explicit levels were not preserved: %v", requests)
	}
	for _, i := range []int{1, 2} {
		if _, present := requests[i]["reasoning_effort"]; present {
			t.Fatalf("request %d should omit the rejected none field: %v", i+1, requests[i])
		}
	}
}

func TestChatProbeOffValueRetryAndCache(t *testing.T) {
	var requests []map[string]any
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requests = append(requests, body)
		if body["reasoning_effort"] == "none" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":"unsupported_value","message":"Unsupported value: 'none'. Supported values are: 'minimal', 'low', 'medium', 'high'.","param":"reasoning_effort"}}`))
			return
		}
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"pong\"},\"finish_reason\":\"stop\"}]}\n\n"))
	}))
	defer gateway.Close()
	s, _ := launcherTestService(t)
	for i := 0; i < 2; i++ {
		effort := "off"
		out := s.ProviderTest(context.Background(), ProbeInput{BaseURL: gateway.URL, APIKey: fakeKey, Model: "m", API: "chat", Effort: &effort})
		if out["ok"] != true || out["effort"] != "" {
			t.Fatalf("degraded off probe = %v", out)
		}
	}
	effort := "high"
	out := s.ProviderTest(context.Background(), ProbeInput{BaseURL: gateway.URL, APIKey: fakeKey, Model: "m", API: "chat", Effort: &effort})
	if out["ok"] != true || out["effort"] != "high" {
		t.Fatalf("explicit high probe = %v", out)
	}
	if len(requests) != 4 || requests[0]["reasoning_effort"] != "none" || requests[3]["reasoning_effort"] != "high" {
		t.Fatalf("probe requests = %v", requests)
	}
	for _, i := range []int{1, 2} {
		if _, present := requests[i]["reasoning_effort"]; present {
			t.Fatalf("probe request %d should omit none: %v", i+1, requests[i])
		}
	}
}
