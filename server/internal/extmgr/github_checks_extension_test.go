package extmgr

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type snapshotExtension struct {
	tools []proto.Tool
	text  string
	err   error
	calls int
}

func (*snapshotExtension) ID() string   { return "github" }
func (*snapshotExtension) Name() string { return "GitHub" }
func (*snapshotExtension) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapTools, connector.CapStatus}, Hosts: []string{"github.com"}}
}
func (*snapshotExtension) Status(context.Context) connector.Status {
	return connector.Status{State: connector.StateOK}
}
func (c *snapshotExtension) Tools() []proto.Tool { return c.tools }
func (c *snapshotExtension) Call(_ context.Context, name string, args json.RawMessage) (string, error) {
	c.calls++
	if name != githubSnapshotTool || string(args) != `{"number":12,"repo":"example/repo"}` {
		return "", &rpc.Error{Message: "wrong call"}
	}
	return c.text, c.err
}

const validSnapshot = `{"version":1,"host":"github.com","repo":"example/repo","number":12,"head":"0123456789abcdef0123456789abcdef01234567","head_after":"0123456789abcdef0123456789abcdef01234567","complete":true,"check_runs":[{"id":1,"name":"lint","status":"completed","conclusion":"failure"}],"statuses":[{"context":"preview","state":"pending"}]}`

func TestGitHubSnapshotExtensionContract(t *testing.T) {
	ctx := context.Background()
	h := newTestManager(t)
	h.connectors = connector.NewRegistry(nil)
	c := &snapshotExtension{tools: []proto.Tool{{Name: "github_checks"}}, text: validSnapshot}
	if err := h.connectors.Add(c); err != nil {
		t.Fatal(err)
	}
	if _, _, available, err := h.PRChecks(ctx, "example/repo", 12); available || err != nil || c.calls != 0 {
		t.Fatalf("old tool was called: %v %v %d", available, err, c.calls)
	}
	c.tools = []proto.Tool{{Name: githubSnapshotTool}}
	got, _, available, err := h.PRChecks(ctx, "example/repo", 12)
	if err != nil || !available || c.calls != 1 || !got.Pending || got.Count != 2 || len(got.Failures) != 1 || got.Failures[0] != "lint" || got.Fingerprint == "" {
		t.Fatalf("snapshot %+v available %v error %v", got, available, err)
	}
	for _, invalid := range []string{
		"human text with logs",
		strings.Replace(validSnapshot, `"complete":true`, `"complete":false`, 1),
		strings.Replace(validSnapshot, `"host":"github.com"`, `"host":"github.example.com"`, 1),
		strings.Replace(validSnapshot, `"head_after":"0123456789abcdef0123456789abcdef01234567"`, `"head_after":"fedcba9876543210fedcba9876543210fedcba98"`, 1),
		strings.Replace(validSnapshot, `"number":12`, `"number":13`, 1),
		strings.Replace(validSnapshot, `"statuses":[{"context":"preview","state":"pending"}]`, `"statuses":null`, 1),
		strings.Replace(validSnapshot, `"version":1`, `"version":2`, 1),
		strings.Replace(validSnapshot, `"complete":true`, `"complete":true,"log":"not allowed"`, 1),
		strings.Replace(validSnapshot, `"statuses":[{"context":"preview","state":"pending"}]`, `"statuses":[{"context":"preview","state":"pending"},{"context":"preview","state":"success"}]`, 1),
		validSnapshot + ` {}`,
	} {
		c.text = invalid
		if _, _, available, _ := h.PRChecks(ctx, "example/repo", 12); available {
			t.Fatalf("accepted invalid snapshot %s", invalid)
		}
	}
}

func TestGitHubSnapshotExtensionRateLimit(t *testing.T) {
	ctx := context.Background()
	h := newTestManager(t)
	h.connectors = connector.NewRegistry(nil)
	c := &snapshotExtension{tools: []proto.Tool{{Name: githubSnapshotTool}}, err: &rpc.Error{Message: "rate limit", Code: proto.ToolErrorRateLimited, Data: json.RawMessage(`{"retry_after":180}`)}}
	if err := h.connectors.Add(c); err != nil {
		t.Fatal(err)
	}
	_, reset, available, err := h.PRChecks(ctx, "example/repo", 12)
	if err != nil || !available || reset.Before(time.Now().Add(2*time.Minute)) {
		t.Fatalf("rate limit %v %v %v", available, reset, err)
	}
}

// standaloneGitHubConnector models an installed standalone GitHub extension (like github 0.5.3 / *proc.Conn):
// it exposes only prose read tools, and reports status + auth source.
type standaloneGitHubConnector struct {
	mu      sync.Mutex
	host    string
	state   string
	errText string
	auth    serve.AuthView
	authErr error
	ident   *connector.ExtensionIdentity
}

func (*standaloneGitHubConnector) ID() string   { return "github" }
func (*standaloneGitHubConnector) Name() string { return "GitHub" }
func (c *standaloneGitHubConnector) Manifest() connector.Manifest {
	c.mu.Lock()
	host := cmp.Or(c.host, "github.com")
	c.mu.Unlock()
	return connector.Manifest{
		Capabilities: []connector.Capability{connector.CapStatus, connector.CapTools},
		Hosts:        []string{host},
	}
}
func (c *standaloneGitHubConnector) Status(context.Context) connector.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return connector.Status{State: cmp.Or(c.state, connector.StateOK), Error: c.errText}
}
func (*standaloneGitHubConnector) Tools() []proto.Tool {
	return []proto.Tool{{Name: "github_read"}, {Name: "github_checks"}}
}
func (*standaloneGitHubConnector) Call(context.Context, string, json.RawMessage) (string, error) {
	return "Pull request example/repo#9", nil
}
func (c *standaloneGitHubConnector) Auth(context.Context) (serve.AuthView, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.auth, c.authErr
}
func (c *standaloneGitHubConnector) ExtensionIdentity() (connector.ExtensionIdentity, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ident == nil || c.ident.Extension == "" {
		return connector.ExtensionIdentity{}, false
	}
	return *c.ident, true
}

type mockTokenDevices struct {
	mu       sync.Mutex
	online   bool
	token    string
	err      error
	requests int
}

func (d *mockTokenDevices) Has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.online && id == "box"
}

func (d *mockTokenDevices) CallNode(_ context.Context, id, method string, _ json.RawMessage) (json.RawMessage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.online || id != "box" {
		return nil, errOffline
	}
	if method != "credential.gh_token" {
		return nil, &rpc.Error{Message: "unknown method " + method}
	}
	d.requests++
	if d.err != nil {
		return nil, d.err
	}
	raw, _ := json.Marshal(map[string]string{"token": d.token})
	return raw, nil
}

func TestGitHubExtensionGetAndConnectedDeviceFlow(t *testing.T) {
	ctx := t.Context()
	var activeToken atomic.Value
	activeToken.Store("synthetic-device-token-1")
	var authSeen atomic.Value
	var reqCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		gotAuth := r.Header.Get("Authorization")
		authSeen.Store(gotAuth)
		want := "Bearer " + activeToken.Load().(string)
		if gotAuth != want {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
			return
		}
		switch r.URL.Path {
		case "/repos/o/r/pulls/9":
			_, _ = w.Write([]byte(`{"merged":true,"merge_commit_sha":"bbbbbbb2222222222222222222222222222222bb"}`))
		case "/repos/o/r/compare/base...head":
			_, _ = w.Write([]byte(`{"status":"ahead"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer srv.Close()

	h := newTestManager(t)
	h.store = newKeepStore()
	h.connectors = connector.NewRegistry(nil)
	h.githubExt.apiRoot = srv.URL

	ext := &standaloneGitHubConnector{auth: serve.AuthView{Source: githubwire.SourceDevice}}
	if err := h.connectors.Add(ext); err != nil {
		t.Fatal(err)
	}
	if err := h.secretsFor("github").Save(ctx, []byte(`{"token":"synthetic-device-token-1"}`)); err != nil {
		t.Fatal(err)
	}

	if !h.GitHubConnected(ctx) {
		t.Fatal("GitHubConnected = false for signed-in standalone GitHub extension")
	}

	if _, _, available, err := h.PRChecks(ctx, "o/r", 9); available || err != nil || reqCount.Load() != 0 {
		t.Fatal("a prose-only connector must leave snapshots unavailable")
	}

	var pr struct {
		Merged bool   `json:"merged"`
		SHA    string `json:"merge_commit_sha"`
	}
	ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr)
	if !ok || err != nil || !pr.Merged || pr.SHA != "bbbbbbb2222222222222222222222222222222bb" {
		t.Fatalf("GitHubGet PR = ok=%v err=%v pr=%+v", ok, err, pr)
	}

	// The legacy reader can still use the saved choice while auth.get is unavailable.
	ext.mu.Lock()
	ext.authErr = &rpc.Error{Code: serve.CodeNoCapability}
	ext.mu.Unlock()
	var cmpResp struct {
		Status string `json:"status"`
	}
	ok, err = h.GitHubGet(ctx, "/repos/o/r/compare/base...head?per_page=1&page=1000", &cmpResp)
	if !ok || err != nil || cmpResp.Status != "ahead" {
		t.Fatalf("GitHubGet compare = ok=%v err=%v cmp=%+v", ok, err, cmpResp)
	}

	// Updating the sealed device secret invalidates the cached token immediately.
	activeToken.Store("synthetic-device-token-2")
	if err := h.secretsFor("github").Save(ctx, []byte(`{"token":"synthetic-device-token-2"}`)); err != nil {
		t.Fatal(err)
	}
	ok, err = h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr)
	if !ok || err != nil || authSeen.Load() != "Bearer synthetic-device-token-2" {
		t.Fatalf("rotated secret GitHubGet = ok=%v err=%v auth=%v", ok, err, authSeen.Load())
	}

	// Stale cached token receiving 401 reloads the fresh stored secret and retries once.
	activeToken.Store("synthetic-device-token-3")
	sealed, err := h.sealKey(`{"token":"synthetic-device-token-3"}`)
	if err != nil {
		t.Fatal(err)
	}
	// Bypass connectorSecrets.Save cache invalidation to simulate a cached token turning stale.
	if err := h.store.(secretStore).PutConnectorSecret(ctx, "github", sealed); err != nil {
		t.Fatal(err)
	}
	before := reqCount.Load()
	ok, err = h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr)
	if !ok || err != nil || reqCount.Load()-before != 2 || authSeen.Load() != "Bearer synthetic-device-token-3" {
		t.Fatalf("401 single-retry = ok=%v err=%v attempts=%d auth=%v", ok, err, reqCount.Load()-before, authSeen.Load())
	}
}

func TestGitHubExtensionGetMachineAuthErrorsAndGuards(t *testing.T) {
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/o/r/pulls/9":
			if r.Header.Get("Authorization") != "Bearer synthetic-machine-token-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"merged":true,"merge_commit_sha":"aaaa1111bbbb2222cccc3333dddd4444eeee5555"}`))
		case "/repos/o/r/compare/missing...head":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"No commit found for SHA"}`))
		case "/repos/o/r/compare/bad...head":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"message":"No common ancestor"}`))
		case "/repos/o/r/pulls/500":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"message":"upstream failed ghp_secret1234567890"}`))
		case "/repos/o/r/redirect":
			http.Redirect(w, r, "https://other.example/leak", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	devs := &mockTokenDevices{online: true, token: "synthetic-machine-token-1"}
	h := newTestManager(t)
	h.opts.Devices = devs
	h.store = newKeepStore()
	h.connectors = connector.NewRegistry(nil)
	h.githubExt.apiRoot = srv.URL
	m := newMachine(h, MachineConfig{ID: "box", Name: "Box", Kind: "local"})
	m.peer = devicesPeer{d: devs, id: "box"}
	m.online = true
	h.byID["box"] = m

	ext := &standaloneGitHubConnector{
		auth:  serve.AuthView{Source: githubwire.SourceMachine, Machine: "box"},
		ident: &connector.ExtensionIdentity{Extension: "github"},
	}
	if err := h.connectors.Add(ext); err != nil {
		t.Fatal(err)
	}

	// An extension reporting a machine does not grant access to it.
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", nil); ok || err != nil || devs.requests != 0 {
		t.Fatalf("unselected machine: ok=%v err=%v node_requests=%d", ok, err, devs.requests)
	}
	h.cfg.GitHub = &githubwire.Config{Auth: githubwire.AuthConfig{FromMachine: "box"}}
	var pr map[string]any
	ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr)
	if !ok || err != nil || pr["merged"] != true {
		t.Fatalf("machine-auth GitHubGet = ok=%v err=%v pr=%v", ok, err, pr)
	}
	// Second read reuses cached token without calling the node again.
	ok, err = h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr)
	if !ok || err != nil || devs.requests != 1 {
		t.Fatalf("cached machine token = ok=%v err=%v node_requests=%d", ok, err, devs.requests)
	}

	// 404 and 422 preserve the ": 404" / ": 422" format that assistant's connectorNotFound matches.
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/compare/missing...head", &pr); !ok || err == nil || !strings.Contains(err.Error(), ": 404 ") {
		t.Fatalf("404 = ok=%v err=%v", ok, err)
	}
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/compare/bad...head", &pr); !ok || err == nil || !strings.Contains(err.Error(), ": 422 ") {
		t.Fatalf("422 = ok=%v err=%v", ok, err)
	}
	// Upstream error propagates with ok=true and scrubs tokens.
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/500", &pr); !ok || err == nil || !strings.Contains(err.Error(), ": 502 ") || strings.Contains(err.Error(), "ghp_secret1234567890") {
		t.Fatalf("502 scrub = ok=%v err=%v", ok, err)
	}
	// Cross-host redirect is refused (302 returned, never followed to another host).
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/redirect", &pr); !ok || err == nil || !strings.Contains(err.Error(), ": 302 ") {
		t.Fatalf("cross-host redirect = ok=%v err=%v", ok, err)
	}

	// Offline machine with no cached token propagates error (ok=true) instead of degrading to local gh CLI.
	h.clearGitHubExtToken()
	devs.mu.Lock()
	devs.online = false
	devs.mu.Unlock()
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr); !ok || err == nil {
		t.Fatalf("offline machine without cached token = ok=%v err=%v, want ok=true with error", ok, err)
	}

	// Rate-limited standalone extension reports connected and returns a 429 error (not ok=false).
	ext.mu.Lock()
	ext.state, ext.errText = connector.StateRateLimited, "rate limit exceeded"
	ext.mu.Unlock()
	if !h.GitHubConnected(ctx) {
		t.Fatal("rate-limited extension should still report GitHubConnected=true")
	}
	if _, reset, available, err := h.PRChecks(ctx, "o/r", 9); !available || reset.IsZero() || err != nil {
		t.Fatalf("rate-limited snapshot: available=%v reset=%v err=%v", available, reset, err)
	}
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr); !ok || err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("rate-limited GitHubGet = ok=%v err=%v", ok, err)
	}

	// Signed-out or disabled extension returns ok=false, err=nil and GitHubConnected=false.
	ext.mu.Lock()
	ext.state = connector.StateNotSignedIn
	ext.mu.Unlock()
	if h.GitHubConnected(ctx) {
		t.Fatal("signed-out extension reported GitHubConnected=true")
	}
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr); ok || err != nil {
		t.Fatalf("signed-out GitHubGet = ok=%v err=%v, want false, nil", ok, err)
	}

	// Extension configured for a non-github.com host is excluded from github.com delivery checks.
	ext.mu.Lock()
	ext.state = connector.StateOK
	ext.mu.Unlock()
	installGitHubExtension(t, h, time.Now(), `{"host":"github.example.com"}`)
	if h.GitHubConnected(ctx) {
		t.Fatal("non-github.com extension reported GitHubConnected=true")
	}
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr); ok || err != nil {
		t.Fatalf("non-github.com GitHubGet = ok=%v err=%v, want false, nil", ok, err)
	}

	// Malformed proxy fails closed (ok=true, err!=nil) rather than bypassing the proxy.
	installGitHubExtension(t, h, time.Now(), `{"host":"github.com","proxy":"bad://proxy"}`)
	if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr); !ok || err == nil || !strings.Contains(err.Error(), "invalid proxy") {
		t.Fatalf("malformed proxy GitHubGet = ok=%v err=%v", ok, err)
	}
}

func TestGitHubExtensionGetConcurrentRace(t *testing.T) {
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"merged":true,"merge_commit_sha":"bbbbbbb2222222222222222222222222222222bb"}`))
	}))
	defer srv.Close()

	h := newTestManager(t)
	h.store = newKeepStore()
	h.connectors = connector.NewRegistry(nil)
	h.githubExt.apiRoot = srv.URL
	ext := &standaloneGitHubConnector{auth: serve.AuthView{Source: githubwire.SourceDevice}}
	if err := h.connectors.Add(ext); err != nil {
		t.Fatal(err)
	}
	if err := h.secretsFor("github").Save(ctx, []byte(`{"token":"synthetic-device-token-race"}`)); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				_ = h.GitHubConnected(ctx)
				var pr struct {
					Merged bool `json:"merged"`
				}
				if ok, err := h.GitHubGet(ctx, "/repos/o/r/pulls/9", &pr); !ok || err != nil || !pr.Merged {
					t.Errorf("concurrent GitHubGet = ok=%v err=%v merged=%v", ok, err, pr.Merged)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 5 {
			_ = h.secretsFor("github").Save(ctx, []byte(`{"token":"synthetic-device-token-race"}`))
		}
	}()
	wg.Wait()
}
