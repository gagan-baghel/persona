package models

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestLauncherProviderFieldsAreChecked(t *testing.T) {
	ok := LauncherInput{Name: "gw", BaseURL: "https://gw.example.com", Model: "m"}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	neg, bad, empty := -1, "huge", ""
	header := "no colon here"
	modelList := func(m ...proto.ProviderModel) *[]proto.ProviderModel { return &m }
	for name, in := range map[string]LauncherInput{
		"effort":         {Effort: &bad},
		"model effort":   {Models: modelList(proto.ProviderModel{ID: "a", Efforts: []string{"low", "turbo"}})},
		"default effort": {Models: modelList(proto.ProviderModel{ID: "a", Efforts: []string{"low"}, DefaultEffort: "max"})},
		"no id":          {Models: modelList(proto.ProviderModel{ID: " "})},
		"duplicate":      {Models: modelList(proto.ProviderModel{ID: "a"}, proto.ProviderModel{ID: "a"})},
		"window":         {Models: modelList(proto.ProviderModel{ID: "a", ContextWindow: -5})},
		"timeout":        {TimeoutMS: &neg},
		"compact":        {CompactWindow: &neg},
		"max context":    {MaxContext: &neg},
		"proxy":          {Proxy: &bad},
		"proxy password": {Proxy: ptr("http://user:pw-secret@127.0.0.1:7890")},
		"headers":        {Headers: &header},
		"env name":       {Env: ptr("1ST=x")},
		"env line":       {Env: ptr("FOO=1\njust words")},
		"env export":     {Env: ptr("export =1")},
		"reserved name":  {Name: "discover"},
		"url":            {BaseURL: "gw.example.com"},
	} {
		in.Name, in.BaseURL, in.Model = orStr(in.Name, ok.Name), orStr(in.BaseURL, ok.BaseURL), ok.Model
		if in.Check() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := (LauncherInput{Name: "gw", BaseURL: ok.BaseURL, Model: "m", Effort: &empty, Headers: &empty, Env: &empty}).Check(); err != nil {
		t.Fatal("empty effort / headers / env rejected:", err)
	}
	if err := (LauncherInput{Name: "gw", BaseURL: ok.BaseURL, Model: "m", Env: ptr("# a note\n\nexport HTTP_PROXY=\nno_proxy=*.example.com\nA_1='x y'\nexport\tB=1\n\uFEFFC=2 # c")}).Check(); err != nil {
		t.Fatal("a good environment rejected:", err)
	}
}

func TestCatalogLookup(t *testing.T) {
	for _, id := range []string{"claude-opus-4-8", "anthropic/claude-opus-4-8", "Claude-Opus-4-8[1m]", "claude-opus-4-8-20260101"} {
		if m, ok := CatalogModel(id); !ok || m.ContextWindow != 1000000 {
			t.Errorf("%s: %+v %v", id, m, ok)
		}
	}
	if _, ok := CatalogModel("nobody-knows"); ok {
		t.Fatal("unknown model found")
	}
	// What the gateway said wins; a [1m] id unknown to the catalog is 1M.
	if m := EnrichModel(proto.ProviderModel{ID: "glm-5.3", ContextWindow: 128000}); m.ContextWindow != 128000 || m.DefaultEffort != "high" {
		t.Fatalf("enrich: %+v", m)
	}
	if m := EnrichModel(proto.ProviderModel{ID: "own[1m]"}); m.ContextWindow != 1000000 {
		t.Fatalf("1m: %+v", m)
	}
	for id, m := range modelCatalog().ByID {
		if m.ID == "" || m.Name == "" || m.ContextWindow < 0 {
			t.Errorf("catalog %s: %+v", id, m)
		}
		for _, e := range append(append([]string{}, m.Efforts...), m.DefaultEffort) {
			if err := checkEffort("model", id, e); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestRegionBlockedBodies(t *testing.T) {
	untyped := `{"error":{"message":"Request not allowed."}}`
	for _, c := range []struct {
		body      string
		anthropic bool
		want      bool
	}{
		{anthropicRegionBlocked, true, true},
		{anthropicRegionBlocked, false, true}, // a relay passing Anthropic's block through
		{untyped, true, true},
		{untyped, false, false}, // a generic phrase from some other gateway
		{anthropicPermission, true, false},
		{openAIStyleForbidden, false, false},
		{plainForbidden, true, false},
		{`{"error":{"type":"permission_error","message":"Request not allowed"}}`, true, false},
	} {
		if got := regionBlocked([]byte(c.body), c.anthropic); got != c.want {
			t.Errorf("regionBlocked(%s, %v) = %v", c.body, c.anthropic, got)
		}
	}
}

type probeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f probeRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProbeTargetDoHonorsNoProxyAndViaOrder(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "REQUEST_METHOD"} {
		t.Setenv(k, "")
	}

	var proxyHits, directHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "via-proxy")
	}))
	defer proxySrv.Close()

	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "direct")
	}))
	defer originSrv.Close()

	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxyAddr := proxySrv.Listener.Addr().String()
	originAddr := originSrv.Listener.Addr().String()

	swapDefaultTransport := func(t *testing.T, tr http.RoundTripper) {
		t.Helper()
		old := http.DefaultTransport
		http.DefaultTransport = tr
		t.Cleanup(func() { http.DefaultTransport = old })
	}

	makeBaseTransport := func(defaultProxy func(*http.Request) (*url.URL, error)) *http.Transport {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = defaultProxy
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != proxyAddr {
				addr = originAddr
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
		return tr
	}

	t.Run("explicit proxy honors no_proxy", func(t *testing.T) {
		proxyHits.Store(0)
		directHits.Store(0)
		swapDefaultTransport(t, makeBaseTransport(nil))

		target := probeTarget{base: "http://gateway.example", proxy: proxySrv.URL, noProxy: "gateway.example"}
		res, err := target.do(context.Background(), http.MethodGet, "http://gateway.example/v1/models", nil)
		if err != nil {
			t.Fatalf("bypassed probe failed: %v", err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != "direct" || directHits.Load() != 1 || proxyHits.Load() != 0 {
			t.Fatalf("bypassed host routed via proxy: body=%q direct=%d proxy=%d", body, directHits.Load(), proxyHits.Load())
		}

		res, err = target.do(context.Background(), http.MethodGet, "http://other.example/v1/models", nil)
		if err != nil {
			t.Fatalf("proxied probe failed: %v", err)
		}
		body, _ = io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != "via-proxy" || directHits.Load() != 1 || proxyHits.Load() != 1 {
			t.Fatalf("non-bypassed host missed proxy: body=%q direct=%d proxy=%d", body, directHits.Load(), proxyHits.Load())
		}
	})

	t.Run("no_proxy without explicit proxy bypasses environment proxy", func(t *testing.T) {
		proxyHits.Store(0)
		directHits.Store(0)
		t.Setenv("HTTP_PROXY", proxySrv.URL)
		t.Setenv("NO_PROXY", "env-bypass.example")
		// Seed DefaultTransport with the same proxy so this test does not depend on net/http's sync.Once proxy cache.
		swapDefaultTransport(t, makeBaseTransport(http.ProxyURL(proxyURL)))

		target := probeTarget{base: "http://gateway.example", noProxy: "gateway.example"}
		for _, endpoint := range []string{"http://gateway.example/v1/models", "http://env-bypass.example/v1/models"} {
			res, err := target.do(context.Background(), http.MethodGet, endpoint, nil)
			if err != nil {
				t.Fatalf("bypassed probe %s failed: %v", endpoint, err)
			}
			body, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if string(body) != "direct" {
				t.Fatalf("%s routed via proxy: body=%q", endpoint, body)
			}
		}
		res, err := target.do(context.Background(), http.MethodGet, "http://other.example/v1/models", nil)
		if err != nil {
			t.Fatalf("non-bypassed probe failed: %v", err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(body) != "via-proxy" || directHits.Load() != 2 || proxyHits.Load() != 1 {
			t.Fatalf("routing mismatch: body=%q direct=%d proxy=%d", body, directHits.Load(), proxyHits.Load())
		}
	})

	t.Run("invalid proxy fails instead of falling back to direct request", func(t *testing.T) {
		proxyHits.Store(0)
		directHits.Store(0)
		swapDefaultTransport(t, makeBaseTransport(nil))

		target := probeTarget{base: "http://gateway.example", proxy: "://bad-proxy"}
		res, err := target.do(context.Background(), http.MethodGet, "http://gateway.example/v1/models", nil)
		if err == nil {
			res.Body.Close()
			t.Fatal("expected invalid proxy error, got nil")
		}
		if directHits.Load() != 0 || proxyHits.Load() != 0 {
			t.Fatalf("invalid proxy must not send a request: direct=%d proxy=%d", directHits.Load(), proxyHits.Load())
		}
	})

	t.Run("through takes precedence over proxy without touching DefaultTransport", func(t *testing.T) {
		swapDefaultTransport(t, probeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			t.Fatal("DefaultTransport should not be used when through is set")
			return nil, nil
		}))

		called := false
		target := probeTarget{
			base:  "http://gateway.example",
			proxy: proxySrv.URL,
			through: probeRoundTripFunc(func(r *http.Request) (*http.Response, error) {
				called = true
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("via-node")),
					Request:    r,
				}, nil
			}),
		}
		res, err := target.do(context.Background(), http.MethodGet, "http://gateway.example/v1/models", nil)
		if err != nil {
			t.Fatalf("through probe failed: %v", err)
		}
		res.Body.Close()
		if !called {
			t.Fatal("through RoundTripper was not called")
		}
	})
}
