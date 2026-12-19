package egress

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestDialOutRefusesSelfInterfaceAndMulticast(t *testing.T) {
	var dialed []string
	p := &Proxy{
		HubAddr:    "127.0.0.1:18660",
		LocalAddrs: func() []net.IP { return []net.IP{net.ParseIP("198.51.100.5")} },
		Resolve: func(_ context.Context, name string) ([]net.IP, error) {
			switch name {
			case "self.example.com":
				return []net.IP{net.ParseIP("198.51.100.5")}, nil
			case "mcast.example.com":
				return []net.IP{net.ParseIP("239.0.0.1")}, nil
			case "mcast6.example.com":
				return []net.IP{net.ParseIP("ff05::1")}, nil
			}
			return []net.IP{net.ParseIP("203.0.113.9")}, nil
		},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			a, b := net.Pipe()
			b.Close()
			return a, nil
		},
		Upstream: func(*url.URL) (*url.URL, error) { return nil, nil },
	}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	_, ownPort, err := net.SplitHostPort(p.Addr())
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	refused := []struct{ host, port string }{
		{"self.example.com", "18660"},
		{"self.example.com", ownPort},
		{"mcast.example.com", "443"},
		{"mcast6.example.com", "443"},
		{"198.51.100.5", "18660"},
		{"198.51.100.5", ownPort},
		{"127.0.0.1", "18660"},
		{"127.0.0.1", ownPort},
		{"127.0.0.2", "18660"},
		{"::ffff:127.0.0.1", "18660"},
		{"0.0.0.0", "18660"},
		{"0.0.0.0", ownPort},
		{"::", "18660"},
		{"::", ownPort},
		{"::ffff:0.0.0.0", "18660"},
		{"::ffff:0.0.0.0", ownPort},
	}
	for _, tc := range refused {
		if c, err := p.dialOut(ctx, tc.host, tc.port, Rule{}); !errors.Is(err, errInternal) {
			if c != nil {
				c.Close()
			}
			t.Errorf("dialOut(%s:%s) = %v, want errInternal", tc.host, tc.port, err)
		}
	}
	if len(dialed) != 0 {
		t.Fatalf("refused targets were dialed: %v", dialed)
	}

	// Non-hub, non-proxy ports on the host's own IP or literal loopback remain reachable when permitted.
	for _, tc := range []struct{ host, port, want string }{
		{"self.example.com", "8443", "198.51.100.5:8443"},
		{"127.0.0.1", "8443", "127.0.0.1:8443"},
	} {
		c, err := p.dialOut(ctx, tc.host, tc.port, Rule{})
		if err != nil {
			t.Fatalf("dialOut(%s:%s): %v", tc.host, tc.port, err)
		}
		c.Close()
		if got := dialed[len(dialed)-1]; got != tc.want {
			t.Fatalf("dialOut(%s:%s) dialed %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestRuntimeDialRefusesSelfInterfaceAndLiteralSelfService(t *testing.T) {
	var dialed []string
	p := &Proxy{
		HubAddr:    "127.0.0.1:18660",
		LocalAddrs: func() []net.IP { return []net.IP{net.ParseIP("198.51.100.5")} },
		Resolve: func(_ context.Context, name string) ([]net.IP, error) {
			switch name {
			case "self.example.com":
				return []net.IP{net.ParseIP("198.51.100.5")}, nil
			case "mixed-self.example.com":
				return []net.IP{net.ParseIP("203.0.113.9"), net.ParseIP("198.51.100.5")}, nil
			}
			return []net.IP{net.ParseIP("203.0.113.9")}, nil
		},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			a, b := net.Pipe()
			b.Close()
			return a, nil
		},
		Upstream: func(*url.URL) (*url.URL, error) { return nil, nil },
	}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	_, ownPort, err := net.SplitHostPort(p.Addr())
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	refused := []struct{ host, port string }{
		{"self.example.com", "18660"},
		{"self.example.com", ownPort},
		{"mixed-self.example.com", "18660"},
		{"198.51.100.5", "18660"},
		{"198.51.100.5", ownPort},
		{"127.0.0.1", "18660"},
		{"127.0.0.1", ownPort},
		{"127.0.0.2", "18660"},
		{"::ffff:127.0.0.1", "18660"},
		{"0.0.0.0", "18660"},
		{"0.0.0.0", ownPort},
		{"::", "18660"},
		{"::", ownPort},
		{"::ffff:0.0.0.0", "18660"},
		{"::ffff:0.0.0.0", ownPort},
	}
	for _, tc := range refused {
		if c, err := p.runtimeDial(ctx, tc.host, tc.port, false); !errors.Is(err, errInternal) {
			if c != nil {
				c.Close()
			}
			t.Errorf("runtimeDial(%s:%s, false) = %v, want errInternal", tc.host, tc.port, err)
		}
	}
	if len(dialed) != 0 {
		t.Fatalf("refused runtime targets were dialed: %v", dialed)
	}

	for _, tc := range []struct{ host, port, want string }{
		{"self.example.com", "8443", "198.51.100.5:8443"},
		{"127.0.0.1", "8443", "127.0.0.1:8443"},
	} {
		c, err := p.runtimeDial(ctx, tc.host, tc.port, false)
		if err != nil {
			t.Fatalf("runtimeDial(%s:%s, false): %v", tc.host, tc.port, err)
		}
		c.Close()
		if got := dialed[len(dialed)-1]; got != tc.want {
			t.Fatalf("runtimeDial(%s:%s, false) dialed %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestHandlerRefusesLiteralLoopbackAndSelfInterfaceToHubAndOwnPort(t *testing.T) {
	var dialed []string
	p := &Proxy{
		HubAddr:    "127.0.0.1:18660",
		LocalAddrs: func() []net.IP { return []net.IP{net.ParseIP("198.51.100.5")} },
		Resolve: func(_ context.Context, name string) ([]net.IP, error) {
			if name == "api.example.com" {
				return []net.IP{net.ParseIP("198.51.100.5")}, nil
			}
			return []net.IP{net.ParseIP("203.0.113.9")}, nil
		},
		Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			a, b := net.Pipe()
			b.Close()
			return a, nil
		},
		Upstream: func(*url.URL) (*url.URL, error) { return nil, nil },
	}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	_, ownPort, err := net.SplitHostPort(p.Addr())
	if err != nil {
		t.Fatal(err)
	}

	purl := p.Register("ext", Rule{Hosts: []string{
		"127.0.0.1",
		"127.0.0.2",
		"::ffff:127.0.0.1",
		"0.0.0.0",
		"::",
		"::ffff:0.0.0.0",
		"api.example.com",
	}})
	for _, host := range []string{
		"127.0.0.1",
		"127.0.0.2",
		"::ffff:127.0.0.1",
		"0.0.0.0",
		"::",
		"::ffff:0.0.0.0",
	} {
		for _, port := range []string{ownPort, "18660"} {
			target := net.JoinHostPort(host, port)
			if got := connectStatus(t, purl, target); got != http.StatusForbidden {
				t.Fatalf("CONNECT %s = %d, want 403", target, got)
			}
		}
	}
	if got := connectStatus(t, purl, "api.example.com:18660"); got != http.StatusBadGateway {
		t.Fatalf("CONNECT api.example.com:18660 = %d, want 502", got)
	}
	if len(dialed) != 0 {
		t.Fatalf("forbidden hub/proxy targets were dialed: %v", dialed)
	}
}

func TestForSettingsProtectsDefaultHubPortWhenHubAddrUnset(t *testing.T) {
	p := &Proxy{
		LocalAddrs: func() []net.IP { return []net.IP{net.ParseIP("198.51.100.5")} },
	}
	if p.forSettings(net.ParseIP("198.51.100.5"), "18660") {
		t.Fatal("forSettings allowed LocalAddrs on default hub port 18660 when HubAddr was unset")
	}
	if !p.forSettings(net.ParseIP("198.51.100.5"), "8443") {
		t.Fatal("forSettings refused LocalAddrs on non-hub port 8443")
	}
}

func TestHandlerRefusesLocalHostToHubPort(t *testing.T) {
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hub-secret"))
	}))
	t.Cleanup(hubSrv.Close)
	hubAddr := hubSrv.Listener.Addr().String()
	_, hubPort, err := net.SplitHostPort(hubAddr)
	if err != nil {
		t.Fatal(err)
	}

	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("local-ok"))
	}))
	t.Cleanup(localSrv.Close)
	_, localPort, err := net.SplitHostPort(localSrv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	var dialMu sync.Mutex
	var dialed []string
	p := &Proxy{
		HubAddr: hubAddr,
		Dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialMu.Lock()
			dialed = append(dialed, addr)
			dialMu.Unlock()
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		Upstream: func(*url.URL) (*url.URL, error) { return nil, nil },
	}
	if err := p.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	_, ownPort, err := net.SplitHostPort(p.Addr())
	if err != nil {
		t.Fatal(err)
	}

	for _, allowedHost := range []string{"127.0.0.1", "localhost", "::1", LocalHost} {
		t.Run("perm_"+allowedHost, func(t *testing.T) {
			dialMu.Lock()
			dialed = nil
			dialMu.Unlock()

			ext := "ext-" + allowedHost
			purl := p.Register(ext, Rule{Hosts: []string{allowedHost}, Hub: false})
			u, err := url.Parse(purl)
			if err != nil {
				t.Fatal(err)
			}
			pw, _ := u.User.Password()
			auth := base64.StdEncoding.EncodeToString([]byte(u.User.Username() + ":" + pw))

			rawRequest := func(reqLine, hostHeader, extraHeaders string) (int, string) {
				t.Helper()
				c, err := net.Dial("tcp", u.Host)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
				fmt.Fprintf(c, "%s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n%sConnection: close\r\n\r\n", reqLine, hostHeader, auth, extraHeaders)
				method, _, _ := strings.Cut(reqLine, " ")
				resp, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: method})
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				return resp.StatusCode, string(body)
			}

			// Plain HTTP to LocalHost:<hubPort> and trailing-dot LocalHost.:<hubPort> must be refused as sandbox egress.
			for _, host := range []string{LocalHost, LocalHost + "."} {
				target := net.JoinHostPort(host, hubPort)
				code, body := rawRequest("GET http://"+target+"/api", target, "")
				if code != http.StatusForbidden {
					t.Fatalf("GET http://%s/api = %d (%q), want 403", target, code, body)
				}
				if strings.Contains(body, "is this proxy") {
					t.Fatalf("GET http://%s/api wrongly reported proxy-self refusal: %q", target, body)
				}
				if !strings.Contains(body, "persona sandbox egress:") {
					t.Fatalf("GET http://%s/api = %q, want sandbox egress refusal", target, body)
				}
			}

			// CONNECT to LocalHost:<hubPort> must be refused.
			if got := connectStatus(t, purl, net.JoinHostPort(LocalHost, hubPort)); got != http.StatusForbidden {
				t.Fatalf("CONNECT %s:%s = %d, want 403", LocalHost, hubPort, got)
			}

			// WebSocket upgrade to LocalHost:<hubPort> must be refused.
			target := net.JoinHostPort(LocalHost, hubPort)
			code, body := rawRequest("GET http://"+target+"/ws", target, "Connection: Upgrade\r\nUpgrade: websocket\r\n")
			if code != http.StatusForbidden {
				t.Fatalf("Upgrade http://%s/ws = %d (%q), want 403", target, code, body)
			}
			if strings.Contains(body, "is this proxy") {
				t.Fatalf("Upgrade http://%s/ws wrongly reported proxy-self refusal: %q", target, body)
			}

			// runtimeFetch broker to LocalHost:<hubPort> must also be refused.
			rawBody, _ := json.Marshal(map[string]any{
				"url":     "http://" + target + "/api",
				"method":  "GET",
				"headers": map[string]string{},
				"body":    "",
			})
			req := httptest.NewRequest(http.MethodPost, RuntimeFetchPath, bytes.NewReader(rawBody))
			rec := httptest.NewRecorder()
			p.handler(ext).ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("runtimeFetch(%s) = %d (%q), want 403", target, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "is this proxy") {
				t.Fatalf("runtimeFetch(%s) wrongly reported proxy-self refusal: %q", target, rec.Body.String())
			}

			// None of the hub attempts may have dialed the hub.
			dialMu.Lock()
			gotDialed := append([]string(nil), dialed...)
			dialMu.Unlock()
			if len(gotDialed) != 0 {
				t.Fatalf("forbidden LocalHost hub target was dialed: %v", gotDialed)
			}

			// Proxy's own port still reports "is this proxy".
			ownTarget := net.JoinHostPort(LocalHost, ownPort)
			code, body = rawRequest("GET http://"+ownTarget+"/", ownTarget, "")
			if code != http.StatusForbidden || !strings.Contains(body, "is this proxy") {
				t.Fatalf("GET http://%s/ = %d (%q), want 403 with 'is this proxy'", ownTarget, code, body)
			}

			// Non-hub, non-proxy loopback port remains reachable.
			resp, err := client(purl).Get("http://" + net.JoinHostPort(LocalHost, localPort) + "/")
			if err != nil {
				t.Fatalf("GET non-hub LocalHost:%s: %v", localPort, err)
			}
			gotBody, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK || string(gotBody) != "local-ok" {
				t.Fatalf("GET non-hub LocalHost:%s = %d (%q), want 200 'local-ok'", localPort, resp.StatusCode, string(gotBody))
			}
		})
	}

	// Default hub port 18660 must also be refused via LocalHost when HubAddr is unset.
	t.Run("default_hub_port_when_HubAddr_unset", func(t *testing.T) {
		var defaultDialMu sync.Mutex
		var defaultDialed []string
		dp := &Proxy{
			Dial: func(_ context.Context, _, addr string) (net.Conn, error) {
				defaultDialMu.Lock()
				defaultDialed = append(defaultDialed, addr)
				defaultDialMu.Unlock()
				a, b := net.Pipe()
				b.Close()
				return a, nil
			},
			Upstream: func(*url.URL) (*url.URL, error) { return nil, nil },
		}
		if err := dp.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(dp.Close)
		purl := dp.Register("ext", Rule{Hosts: []string{"127.0.0.1"}, Hub: false})
		if got := connectStatus(t, purl, net.JoinHostPort(LocalHost, "18660")); got != http.StatusForbidden {
			t.Fatalf("CONNECT %s:18660 with unset HubAddr = %d, want 403", LocalHost, got)
		}
		defaultDialMu.Lock()
		gotDialed := append([]string(nil), defaultDialed...)
		defaultDialMu.Unlock()
		if len(gotDialed) != 0 {
			t.Fatalf("LocalHost:18660 with unset HubAddr was dialed: %v", gotDialed)
		}
	})
}
