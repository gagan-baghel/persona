package program

import (
	"context"
	"encoding/json"
	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// With github.proxy set, the device flow (code and polling) and the REST API all go to the proxy, addressed to
// GitHub's hosts; nothing goes to GitHub directly or through the proxy the environment names.
func TestProxyCarriesEverything(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "" { // not a proxy request: a node's port probe (GET /, node/ports.go) asks this server directly
			http.NotFound(w, r)
			return
		}
		_ = r.ParseForm()
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Host+r.URL.Path)
		mu.Unlock()
		switch r.URL.Host + r.URL.Path {
		case "github.example/login/device/code":
			if r.Form.Get("client_id") != gh.CLIClientID {
				t.Errorf("client_id %q", r.Form.Get("client_id"))
			}
			_, _ = w.Write([]byte(`{"device_code":"dc","user_code":"PRXY-0001","verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`))
		case "github.example/login/oauth/access_token":
			_, _ = w.Write([]byte(`{"access_token":"gho_viaproxy"}`))
		case "api.github.example/user":
			w.Header().Set("X-OAuth-Scopes", "repo")
			_, _ = w.Write([]byte(`{"login":"example-user"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(proxy.Close)
	// github.proxy wins over the environment's proxy: nothing may reach this one.
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "" { // a node's port probe, as above
			http.NotFound(w, r)
			return
		}
		t.Errorf("went through the environment's proxy: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(trap.Close)
	t.Setenv("HTTP_PROXY", trap.URL)
	t.Setenv("HTTPS_PROXY", trap.URL)
	c := &connector{}
	pgr := c.program()
	cfg, _ := json.Marshal(map[string]string{"proxy": proxy.URL})
	exttest.Start(t, pgr.Manifest, exttest.Serve(t, pgr), cfg)
	c.web, c.api = "http://github.example", "http://api.github.example"
	if _, err := c.setAuth(ctx, wire.ConnectorAuthSource{Source: gh.SourceDevice}); err != nil {
		t.Fatal(err)
	}
	p, err := c.login(ctx, wire.ConnectorLoginParams{})
	if err != nil || p.UserCode != "PRXY-0001" {
		t.Fatalf("code through the proxy: %+v %v", p, err)
	}
	if p, err = c.login(ctx, wire.ConnectorLoginParams{Step: "device"}); err != nil || !p.Done {
		t.Fatalf("signed in through the proxy: %+v %v", p, err)
	}
	if a, err := gh.Resolve(ctx, false, gh.Ask, c.tokenNow, c.identify); err != nil || a.Login() != "example-user" {
		t.Fatalf("check through proxy: %v", err)
	}
	mu.Lock()
	got := strings.Join(seen, ", ")
	mu.Unlock()
	want := "POST github.example/login/device/code, POST github.example/login/oauth/access_token, GET api.github.example/user"
	if got != want {
		t.Fatalf("through the proxy:\n got %s\nwant %s", got, want)
	}
}

func TestProxyAndAPIRootSettings(t *testing.T) {
	// Without an override the default transport applies HTTP_PROXY and NO_PROXY.
	c := &connector{}
	var init ext.Init
	init.InitializeParams.Config = json.RawMessage(`{"APIRoot":"http://other.example","api_root":"http://other.example"}`)
	if err := c.initialize(t.Context(), &init); err != nil || c.api != "https://api.github.com" || c.client.Transport != nil {
		t.Fatalf("unexpected API root or transport: %s %v", c.api, err)
	}
	for _, proxy := range []string{"socks5://user:example-pass@proxy.example", "http://", "http://proxy.example/path", "http://proxy.example?q=x"} {
		init.InitializeParams.Config, _ = json.Marshal(map[string]string{"proxy": proxy})
		if err := c.initialize(t.Context(), &init); err == nil || strings.Contains(err.Error(), "example-pass") {
			t.Fatalf("expected a safe configuration error, got %v", err)
		}
	}
}

func TestGitHubRedirectKeepsCredentialsOnOrigin(t *testing.T) {
	download := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Method != http.MethodGet {
			t.Error("another origin received credentials or an OAuth form")
		}
		_, _ = w.Write([]byte("log"))
	}))
	t.Cleanup(download.Close)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, download.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(api.Close)
	c := testConnector(t, api.URL)
	c.web = api.URL
	var got []byte
	if _, _, err := c.read(t.Context(), http.MethodGet, "/logs", nil, &got); err != nil || string(got) != "log" {
		t.Fatal("signed download redirect failed", err)
	}
	if _, err := c.login(t.Context(), wire.ConnectorLoginParams{}); err == nil {
		t.Fatal("allowed an OAuth redirect")
	}
}
