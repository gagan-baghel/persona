package netproxy

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:8080", " http://user:pass@proxy.example:3128 ", "http://[::1]:8080/", "http://proxy.example"} {
		if u, err := Parse(ok); err != nil || u == nil {
			t.Errorf("%q: %v %v", ok, u, err)
		}
	}
	if u, err := Parse("  "); u != nil || err != nil {
		t.Errorf("blank: %v %v", u, err)
	}
	// A left-out port is 80 in the URL itself, not only in net/http: mail dials u.Host for its CONNECT tunnels.
	for raw, host := range map[string]string{"http://proxy.example": "proxy.example:80", "http://user:pass@proxy.example/": "proxy.example:80",
		"http://[::1]": "[::1]:80", "http://proxy.example:3128": "proxy.example:3128"} {
		if u, err := Parse(raw); err != nil || u.Host != host || (u.User != nil) != strings.Contains(raw, "@") {
			t.Errorf("%q: %v %v, want host %q", raw, u, err, host)
		}
	}
	for _, bad := range []string{"socks5://127.0.0.1:1080", "127.0.0.1:8080", "http://", "http://h:1/x", "http://h:1?a=b", "https://h:1",
		"http://:8080", "http://proxy.example:", "http://proxy.example:0", "http://proxy.example:99999", "http://[::1]:", "http://h:1#x"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	// Malformed URL delimiters must not expose credentials in the parser error.
	for _, c := range []struct{ raw, secret string }{
		{"socks5://user:s3cret@proxy.example:1", "s3cret"},
		{"http://user:s3cret@proxy.example:1/x", "s3cret"},
		{"http://user:s3cret@proxy.example:%zz", "s3cret"},
		{"user:s3cret@proxy.example:8080", "s3cret"},
		{"http://user:4242/ss@proxy.example:8080", "4242"},
		{"http://user:4242?ss@proxy.example:8080", "4242"},
		{"http://user:4242#ss@proxy.example:8080", "4242"},
		{"http://user:s3cr?t@proxy.example:8080", "s3cr"},
		{"http://user:s3cr#t@proxy.example:8080", "s3cr"},
		{"http://user:s3cr/t@proxy.example:8080", "s3cr"},
		{"http://user:ab%zz@proxy.example:8080", "%zz"},
	} {
		if _, err := Parse(c.raw); err == nil || strings.Contains(err.Error(), c.secret) || !strings.Contains(err.Error(), "proxy.example") {
			t.Errorf("%q: %v", c.raw, err)
		}
	}
}

const testTimeout = 5 * time.Second
const serviceURL = "http://service.example/origin"

type proxyFixture struct {
	proxy, origin   *httptest.Server
	proxied, direct atomic.Int32
}

func newProxyFixture(t *testing.T) *proxyFixture {
	t.Helper()
	f := new(proxyFixture)
	f.proxy = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "" {
			http.NotFound(w, r)
			return
		} // Ignore unrelated port probes.
		f.proxied.Add(1)
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, "via proxy "+r.URL.String())
	}))
	f.origin = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/origin" {
			http.NotFound(w, r)
			return
		}
		f.direct.Add(1)
		io.WriteString(w, "direct")
	}))
	t.Cleanup(f.proxy.Close)
	t.Cleanup(f.origin.Close)
	return f
}

// Redirect direct connections to the test origin while preserving the proxy route.
func (f *proxyFixture) route(c *http.Client) *http.Client {
	proxy, origin := f.proxy.Listener.Addr().String(), f.origin.Listener.Addr().String()
	c.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != proxy {
			addr = origin
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	return c
}

func (f *proxyFixture) counts(t *testing.T, proxied, direct int32) {
	t.Helper()
	if f.proxied.Load() != proxied || f.direct.Load() != direct {
		t.Fatalf("requests via proxy/direct = %d/%d, want %d/%d", f.proxied.Load(), f.direct.Load(), proxied, direct)
	}
}

func (f *proxyFixture) get(t *testing.T, c *http.Client, url string, viaProxy bool, proxied, direct int32) {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	want := "direct"
	if viaProxy {
		want = "via proxy " + url
	}
	if err != nil || string(b) != want {
		t.Fatalf("GET %s: %q, %v, want %q", url, b, err, want)
	}
	f.counts(t, proxied, direct)
}

func refusesConnect(t *testing.T, c *http.Client, url string) {
	t.Helper()
	if res, err := c.Get(url); err == nil {
		res.Body.Close()
		t.Fatal("HTTPS unexpectedly passed the proxy")
	}
}

func setProxyEnv(t *testing.T, addr string) {
	t.Helper()
	t.Setenv("HTTP_PROXY", addr)
	t.Setenv("HTTPS_PROXY", addr)
}

// setProxyVar sets a proxy variable's upper-case spelling (name, such as HTTPS_PROXY) to upper and its lower-case
// spelling to lower. On Linux and macOS they are two variables, and the upper-case one wins unless it is empty. On
// Windows, whose environment names are case-insensitive, they are one variable holding whichever was set last (#33175).
// So the spelling that should win is set last: every OS ends up with the same effective value and expects the same proxy.
func setProxyVar(t *testing.T, name, upper, lower string) {
	t.Helper()
	if upper == "" {
		t.Setenv(name, "")
		t.Setenv(strings.ToLower(name), lower)
		return
	}
	t.Setenv(strings.ToLower(name), lower)
	t.Setenv(name, upper)
}

func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "REQUEST_METHOD"} {
		t.Setenv(k, "")
	}
}

func TestHTTPClient(t *testing.T) {
	f := newProxyFixture(t)
	u, err := Parse(f.proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := HTTPClient(u, testTimeout)
	f.get(t, c, "http://github.example/login/device/code", true, 1, 0)
	refusesConnect(t, c, "https://api.github.example/user")
	f.counts(t, 2, 0)
	setProxyEnv(t, f.proxy.URL)
	t.Setenv("NO_PROXY", "")
	direct := HTTPClient(nil, testTimeout)
	f.get(t, direct, f.origin.URL+"/origin", false, 2, 1)
	if direct.Timeout != testTimeout {
		t.Fatal(direct.Timeout)
	}
}

func TestEnvHTTPClient(t *testing.T) {
	f := newProxyFixture(t)
	clearProxyEnv(t)
	client := func() *http.Client { return f.route(EnvHTTPClient(testTimeout)) }
	before := client()
	f.get(t, before, serviceURL, false, 0, 1)
	if before.Timeout != testTimeout {
		t.Fatal(before.Timeout)
	}
	setProxyEnv(t, f.proxy.URL)
	c := client()
	f.get(t, c, serviceURL, true, 1, 1)
	refusesConnect(t, c, "https://service.example/origin")
	f.counts(t, 2, 1)
	f.get(t, before, serviceURL, false, 2, 2) // First snapshot survives environment changes.
	t.Setenv("NO_PROXY", "service.example")
	c = client()
	f.get(t, c, serviceURL, false, 2, 3)
	f.get(t, c, "http://other.example/origin", true, 3, 3)
	t.Setenv("NO_PROXY", "")
	setProxyVar(t, "HTTP_PROXY", f.proxy.URL, "http://lower-case.example:3128") // the upper-case spelling wins
	f.get(t, client(), serviceURL, true, 4, 3)
	setProxyVar(t, "HTTP_PROXY", "http://user:s3%zzcret@proxy.example:3128", "")
	f.get(t, client(), serviceURL, false, 4, 4)
}

func TestEgressHTTPClient(t *testing.T) {
	f := newProxyFixture(t)
	trap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "" {
			http.NotFound(w, r)
			return
		}
		t.Errorf("unexpected environment proxy request %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(trap.Close)
	clearProxyEnv(t)
	for _, tc := range []struct {
		name, env, explicit string
		viaProxy            bool
	}{
		{"direct", "", "", false}, {"environment", f.proxy.URL, "", true}, {"explicit", trap.URL, f.proxy.URL, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setProxyEnv(t, tc.env)
			c, err := (Egress{Proxy: tc.explicit}).HTTPClient(testTimeout)
			if err != nil {
				t.Fatal(err)
			}
			if tc.explicit == "" {
				c = f.route(c)
			}
			proxied, direct := f.proxied.Load(), f.direct.Load()
			if tc.viaProxy {
				proxied++
			} else {
				direct++
			}
			f.get(t, c, serviceURL, tc.viaProxy, proxied, direct)
		})
	}
	setProxyEnv(t, trap.URL)
	proxied, direct := f.proxied.Load(), f.direct.Load()
	c, err := (Egress{Proxy: "socks5://user:s3cret@proxy.example:1080"}).HTTPClient(testTimeout)
	if c != nil || err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("malformed proxy: %v %v", c, err)
	}
	f.counts(t, proxied, direct)
}

func proxyAndOrigin(t *testing.T) (proxy *httptest.Server, proxied, direct *atomic.Int32, through func(*http.Client) *http.Client) {
	t.Helper()
	proxied, direct = new(atomic.Int32), new(atomic.Int32)
	proxy = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host == "" {
			http.NotFound(w, r)
			return
		}
		proxied.Add(1)
		if r.Method == http.MethodConnect {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, "via proxy "+r.URL.String())
	}))
	t.Cleanup(proxy.Close)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/origin" {
			http.NotFound(w, r)
			return
		}
		direct.Add(1)
		_, _ = io.WriteString(w, "direct")
	}))
	t.Cleanup(origin.Close)
	proxyAddr, originAddr := proxy.Listener.Addr().String(), origin.Listener.Addr().String()
	through = func(c *http.Client) *http.Client {
		c.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != proxyAddr {
				addr = originAddr
			}
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}
		return c
	}
	return proxy, proxied, direct, through
}

func get(c *http.Client, url string) string {
	resp, err := c.Get(url)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}
