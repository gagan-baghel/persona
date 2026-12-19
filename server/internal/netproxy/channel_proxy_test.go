package netproxy

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// proxySelection runs the transport Proxy hook against rawURL and returns the proxy URL it selects ("" for direct).
func proxySelection(t *testing.T, proxyFor func(*http.Request) (*url.URL, error), rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("parse %q: %v", rawURL, err)
	}
	got, err := proxyFor(&http.Request{URL: u})
	if err != nil {
		t.Fatalf("proxy selection for %q: %v", rawURL, err)
	}
	if got == nil {
		return ""
	}
	return got.String()
}

// With no channel proxy the selector is the process environment's: nothing set means direct for http and https;
// HTTP_PROXY/HTTPS_PROXY then select the proxy for both schemes, and NO_PROXY exempts the listed host for both.
func TestChannelProxyFuncFollowsEnvironment(t *testing.T) {
	proxy, _, _, _ := proxyAndOrigin(t)
	clearProxyEnv(t)

	pf, err := ChannelProxyFunc("", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := proxySelection(t, pf, "http://service.example/origin"); got != "" {
		t.Fatalf("no environment proxy: selected %q", got)
	}
	if got := proxySelection(t, pf, "https://api.example.com/v1/models"); got != "" {
		t.Fatalf("no environment proxy for https: selected %q", got)
	}

	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	pf, err = ChannelProxyFunc("", "") // built after the environment changed, like a per-request client
	if err != nil {
		t.Fatal(err)
	}
	if got := proxySelection(t, pf, "http://service.example/origin"); got != proxy.URL {
		t.Fatalf("HTTP_PROXY selection = %q, want %q", got, proxy.URL)
	}
	if got := proxySelection(t, pf, "https://api.example.com/v1/models"); got != proxy.URL {
		t.Fatalf("HTTPS_PROXY selection = %q, want %q", got, proxy.URL)
	}

	t.Setenv("NO_PROXY", "service.example")
	pf, err = ChannelProxyFunc("", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := proxySelection(t, pf, "http://service.example/origin"); got != "" {
		t.Fatalf("NO_PROXY http host selected %q", got)
	}
	if got := proxySelection(t, pf, "https://service.example/v1/models"); got != "" {
		t.Fatalf("NO_PROXY https host selected %q", got)
	}
	if got := proxySelection(t, pf, "http://other.example/origin"); got != proxy.URL {
		t.Fatalf("non-bypassed host selection = %q, want %q", got, proxy.URL)
	}
}

// End-to-end routing through loopback stubs: with the environment naming a proxy and NO_PROXY listing the origin
// host, the bypassed host is reached directly and the other host goes through the environment proxy.
func TestChannelTransportEnvironmentRouting(t *testing.T) {
	proxy, proxied, direct, through := proxyAndOrigin(t)
	clearProxyEnv(t)

	tr, err := ChannelTransport("", "")
	if err != nil {
		t.Fatal(err)
	}
	c := through(&http.Client{Transport: tr, Timeout: 5 * time.Second})
	if got := get(c, "http://service.example/origin"); got != "direct" || proxied.Load() != 0 || direct.Load() != 1 {
		t.Fatalf("empty environment: body=%q proxied=%d direct=%d", got, proxied.Load(), direct.Load())
	}

	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("NO_PROXY", "service.example")
	tr, err = ChannelTransport("", "")
	if err != nil {
		t.Fatal(err)
	}
	c = through(&http.Client{Transport: tr, Timeout: 5 * time.Second})
	if got := get(c, "http://service.example/origin"); got != "direct" {
		t.Fatalf("NO_PROXY host: body=%q", got)
	}
	if got := get(c, "http://other.example/origin"); got != "via proxy http://other.example/origin" {
		t.Fatalf("proxied host: body=%q", got)
	}
	if proxied.Load() != 1 || direct.Load() != 2 {
		t.Fatalf("proxied=%d direct=%d, want 1 and 2", proxied.Load(), direct.Load())
	}
}

// A channel proxy overrides the environment proxy even when the environment names a different (trap) proxy; the
// channel's own NoProxy list sends its hosts direct.
func TestChannelProxyFuncOverridesEnvironment(t *testing.T) {
	proxy, proxied, direct, through := proxyAndOrigin(t)
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("request reached the environment's trap proxy: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(trap.Close)

	clearProxyEnv(t)
	t.Setenv("HTTP_PROXY", trap.URL)
	t.Setenv("HTTPS_PROXY", trap.URL)

	pf, err := ChannelProxyFunc(proxy.URL, "bypass.example")
	if err != nil {
		t.Fatal(err)
	}
	if got := proxySelection(t, pf, "http://service.example/origin"); got != proxy.URL {
		t.Fatalf("channel proxy did not override HTTP_PROXY: %q", got)
	}
	if got := proxySelection(t, pf, "https://api.example.com/v1/models"); got != proxy.URL {
		t.Fatalf("channel proxy did not override HTTPS_PROXY: %q", got)
	}
	if got := proxySelection(t, pf, "http://bypass.example/origin"); got != "" {
		t.Fatalf("channel NoProxy http selected %q", got)
	}
	if got := proxySelection(t, pf, "https://bypass.example/v1/models"); got != "" {
		t.Fatalf("channel NoProxy https selected %q", got)
	}

	tr, err := ChannelTransport(proxy.URL, "bypass.example")
	if err != nil {
		t.Fatal(err)
	}
	c := through(&http.Client{Transport: tr, Timeout: 5 * time.Second})
	if got := get(c, "http://service.example/origin"); got != "via proxy http://service.example/origin" {
		t.Fatalf("channel proxy routing: body=%q", got)
	}
	if got := get(c, "http://bypass.example/origin"); got != "direct" {
		t.Fatalf("channel NoProxy routing: body=%q", got)
	}
	if proxied.Load() != 1 || direct.Load() != 1 {
		t.Fatalf("proxied=%d direct=%d, want 1 and 1", proxied.Load(), direct.Load())
	}
}

// A channel proxy that is not a URL with a host is rejected, matching the discovery code's old validation; the
// transport constructor returns no transport. A port-less http URL stays accepted (the proxy package defaults the
// port when the request is dialed), and an error never carries a proxy password.
func TestChannelProxyFuncRejectsMalformed(t *testing.T) {
	clearProxyEnv(t)
	for _, bad := range []string{
		"not-a-proxy", // parsed as a path with no host
		"http://",     // empty host
		"://missing-scheme",
		"http://[::1", // unterminated IPv6 literal
		"user:s3cret@",
	} {
		pf, err := ChannelProxyFunc(bad, "")
		if err == nil || pf != nil {
			t.Errorf("ChannelProxyFunc(%q): want error and a nil proxy function, got proxyFunc=%t err=%v", bad, pf != nil, err)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("error for %q leaks the proxy password: %v", bad, err)
		}
		tr, err := ChannelTransport(bad, "")
		if err == nil || tr != nil {
			t.Errorf("ChannelTransport(%q): want error and a nil transport, got transport=%t err=%v", bad, tr != nil, err)
		}
	}
	if pf, err := ChannelProxyFunc("http://proxy.example", ""); err != nil || pf == nil {
		t.Fatalf("port-less http proxy should be accepted: proxyFunc=%t err=%v", pf != nil, err)
	}
}

// When a channel or launcher sets NoProxy without its own proxy, ChannelProxyFunc follows the process proxy
// environment while merging NoProxy with inherited NO_PROXY (preserving "*" wildcards).
func TestChannelProxyFuncMergesNoProxyWithEnvironment(t *testing.T) {
	proxy, proxied, direct, through := proxyAndOrigin(t)
	clearProxyEnv(t)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)

	pf, err := ChannelProxyFunc("", "channel-bypass.example")
	if err != nil {
		t.Fatal(err)
	}
	if got := proxySelection(t, pf, "http://channel-bypass.example/origin"); got != "" {
		t.Fatalf("channel NoProxy http host selected %q, want direct", got)
	}
	if got := proxySelection(t, pf, "https://channel-bypass.example/v1/models"); got != "" {
		t.Fatalf("channel NoProxy https host selected %q, want direct", got)
	}
	if got := proxySelection(t, pf, "http://other.example/origin"); got != proxy.URL {
		t.Fatalf("non-bypassed host selected %q, want %q", got, proxy.URL)
	}

	tr, err := ChannelTransport("", "channel-bypass.example")
	if err != nil {
		t.Fatal(err)
	}
	c := through(&http.Client{Transport: tr, Timeout: 5 * time.Second})
	if got := get(c, "http://channel-bypass.example/origin"); got != "direct" {
		t.Fatalf("channel NoProxy routing: body=%q, want direct", got)
	}
	if got := get(c, "http://other.example/origin"); got != "via proxy http://other.example/origin" {
		t.Fatalf("non-bypassed routing: body=%q", got)
	}
	if proxied.Load() != 1 || direct.Load() != 1 {
		t.Fatalf("proxied=%d direct=%d, want 1 and 1", proxied.Load(), direct.Load())
	}

	// Merge channel NoProxy with inherited NO_PROXY so both bypass lists remain effective.
	t.Setenv("NO_PROXY", "env-bypass.example")
	pf, err = ChannelProxyFunc("", "channel-bypass.example")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"http://env-bypass.example/origin", "https://channel-bypass.example/v1/models"} {
		if got := proxySelection(t, pf, raw); got != "" {
			t.Fatalf("merged NoProxy for %s selected %q, want direct", raw, got)
		}
	}
	if got := proxySelection(t, pf, "https://other.example/v1/models"); got != proxy.URL {
		t.Fatalf("merged NoProxy non-bypassed host selected %q, want %q", got, proxy.URL)
	}

	// Wildcard "*" in either channel NoProxy or inherited NO_PROXY must remain a wildcard bypass.
	pf, err = ChannelProxyFunc("", " * ")
	if err != nil {
		t.Fatal(err)
	}
	if got := proxySelection(t, pf, "https://other.example/v1/models"); got != "" {
		t.Fatalf("channel NoProxy=* selected %q, want direct", got)
	}

	t.Setenv("NO_PROXY", "*")
	pf, err = ChannelProxyFunc("", "channel-bypass.example")
	if err != nil {
		t.Fatal(err)
	}
	if got := proxySelection(t, pf, "https://other.example/v1/models"); got != "" {
		t.Fatalf("inherited NO_PROXY=* with channel NoProxy selected %q, want direct", got)
	}

	// SOCKS5/SOCKS5H explicit proxy keeps working alongside a channel NoProxy list.
	for _, scheme := range []string{"socks5://proxy.example:1080", "socks5h://proxy.example:1080"} {
		pf, err = ChannelProxyFunc(scheme, "bypass.example")
		if err != nil {
			t.Fatalf("ChannelProxyFunc(%q): %v", scheme, err)
		}
		if got := proxySelection(t, pf, "https://api.example.com/v1/models"); got != scheme {
			t.Fatalf("ChannelProxyFunc(%q) non-bypassed = %q, want %q", scheme, got, scheme)
		}
		if got := proxySelection(t, pf, "https://bypass.example/v1/models"); got != "" {
			t.Fatalf("ChannelProxyFunc(%q) bypassed = %q, want direct", scheme, got)
		}
	}
}
