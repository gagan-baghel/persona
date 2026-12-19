package shareproxy

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/shareproof"
)

const testOrigin = "http://share.example.test:18081"

var testToken = strings.Repeat("A", 64)
var testIngressKey = shareproof.DecodeKey(strings.Repeat("12", 32))

func acknowledged(t *testing.T, next http.Handler) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if shareproof.Scope(r) {
			if _, ok := shareproof.Verify(testIngressKey, r, time.Now()); !ok {
				t.Error("ingress request proof was not authentic")
			}
			w.Header().Set(shareproof.Acknowledgement, shareproof.Accepted)
		}
		next.ServeHTTP(w, r)
	})
}

func testProxy(t *testing.T, upstream http.Handler) http.Handler {
	t.Helper()
	s := httptest.NewServer(acknowledged(t, upstream))
	t.Cleanup(s.Close)
	h, err := Handler(Config{Listen: ":18081", Upstream: s.URL, PublicOrigin: testOrigin, IngressKey: testIngressKey})
	requireNoError(t, err)
	return h
}

func request(h http.Handler, method, path, host string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func assertHeaders(t *testing.T, h http.Header) {
	t.Helper()
	for k, v := range map[string]string{"Cache-Control": "no-store", "Content-Security-Policy": csp,
		"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY"} {
		if h.Get(k) != v {
			t.Errorf("%s = %q", k, h.Get(k))
		}
	}
	for _, k := range []string{"Set-Cookie", "Location", "WWW-Authenticate", "X-Private", "Access-Control-Allow-Origin", shareproof.Header, shareproof.Acknowledgement} {
		if h.Get(k) != "" {
			t.Errorf("unexpected %s", k)
		}
	}
}

func TestConfigFailsClosed(t *testing.T) {
	valid := Config{Listen: ":18081", Upstream: "http://127.0.0.1:18080", PublicOrigin: testOrigin, IngressKey: testIngressKey}
	for _, c := range []Config{
		{}, {Listen: ":80", Upstream: valid.Upstream, PublicOrigin: "http://share.example.test:80"},
		{Listen: ":18082", Upstream: valid.Upstream, PublicOrigin: testOrigin},
		{Listen: valid.Listen, Upstream: "http://example.test:18080", PublicOrigin: testOrigin},
		{Listen: valid.Listen, Upstream: "http://user:secret@127.0.0.1:18080", PublicOrigin: testOrigin},
		{Listen: valid.Listen, Upstream: valid.Upstream + "/api", PublicOrigin: testOrigin},
		{Listen: valid.Listen, Upstream: valid.Upstream, PublicOrigin: testOrigin + "?token=bad"},
		{Listen: valid.Listen, Upstream: valid.Upstream, PublicOrigin: "https://share.example.test:18081"},
		{Listen: valid.Listen, Upstream: valid.Upstream, PublicOrigin: "http://share.example.test"},
		{Listen: valid.Listen, Upstream: "http://127.0.0.1:18081", PublicOrigin: "http://127.0.0.1:18081"},
	} {
		c.IngressKey = testIngressKey
		if _, err := Handler(c); err == nil {
			t.Error("invalid config accepted")
		}
	}
	if _, err := Handler(valid); err != nil {
		t.Fatal(err)
	}
	valid.Upstream = "http://[::1]:18080"
	if _, err := Handler(valid); err != nil {
		t.Fatal(err)
	}
}

func TestNonPublicRoutesAndForgedHostNeverReachHub(t *testing.T) {
	h := testProxy(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("nonpublic request reached hub") }))
	for _, method := range []string{"GET", "HEAD", "POST", "DELETE", "PATCH", "CONNECT"} {
		for _, path := range []string{"/", "/admin", "/api/v1/admin/state", "/api/v1/agent-shares", "/api/v1/health", "/ws",
			"/sw.js", "/manifest.webmanifest", "/share-assets/../main.js", "/share-assets/nested/main.js", "/share-assets/main.js.map",
			"/share/not-a-capability", "/api/public/agent-shares/", "/share/%41" + testToken[1:],
			"http://share.example.test:18081/share/" + testToken} {
			w := request(h, method, path, "share.example.test:18081")
			if w.Code != 404 {
				t.Errorf("route %s %s = %d", method, path, w.Code)
			}
			assertHeaders(t, w.Header())
		}
	}
	for _, host := range []string{"app.example.test:18080", "share.example.test", "attacker.test:18081"} {
		if w := request(h, "GET", "/share/"+testToken, host); w.Code != 404 {
			t.Error("forged host accepted")
		}
	}
	for _, body := range []bool{true, false} {
		r := httptest.NewRequest("GET", "/share/"+testToken, nil)
		r.Host = "share.example.test:18081"
		if body {
			r.Body = io.NopCloser(strings.NewReader("secret"))
			r.ContentLength = 6
		} else {
			r.Header.Set("Upgrade", "websocket")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		checkf(t, w.Code == 404, "body or upgrade accepted")
	}
}

func TestExactPathsPinHostAndStripAllCredentials(t *testing.T) {
	h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		checkf(t, r.Host == "share.example.test:18081" && r.Method == "GET", "upstream not pinned")
		for _, k := range []string{"Authorization", "Proxy-Authorization", "Cookie", "X-Persona-Manager", "X-Jarvis-CSRF", "X-Persona-CSRF", "X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Private"} {
			checkf(t, r.Header.Get(k) == "", "credential or forwarded header %s leaked", k)
		}
		checkf(t, r.Header.Get("Accept-Language") == "ja", "language lost")
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Private", "secret")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = io.WriteString(w, "{\"messages\":[]}")
	}))
	for _, path := range []string{"/share/" + testToken, "/api/public/agent-shares/" + testToken + "?limit=100&cursor=opaque", "/share-assets/viewer-abc.js", "/share-assets/viewer.css"} {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "SHARE.EXAMPLE.TEST:18081"
		for _, k := range []string{"Authorization", "Proxy-Authorization", "Cookie", "X-Persona-Manager", "X-Jarvis-CSRF", "X-Persona-CSRF", "X-Forwarded-For", "X-Forwarded-Host", "Forwarded", "X-Private"} {
			r.Header.Set(k, "synthetic-secret")
		}
		r.Header.Set(shareproof.Header, "forged-client-proof")
		r.Header.Set(shareproof.Acknowledgement, "forged-client-acknowledgement")
		r.Header.Set("Accept-Language", "ja")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || w.Body.String() != "{\"messages\":[]}" {
			t.Errorf("public route failed: %d", w.Code)
		}
		assertHeaders(t, w.Header())
	}
}

func TestRejectsDangerousAndOversizedUpstreamResponses(t *testing.T) {
	for _, which := range []string{"redirect", "cookie", "auth", "encoding", "oversized", "chunked-oversized", "content-type"} {
		t.Run(which, func(t *testing.T) {
			h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch which {
				case "redirect":
					w.Header().Set("Location", "http://app.example.test/login")
					w.WriteHeader(302)
				case "cookie":
					w.Header().Set("Set-Cookie", "admin=secret")
				case "auth":
					w.Header().Set("WWW-Authenticate", "Bearer")
					w.WriteHeader(401)
				case "encoding":
					w.Header().Set("Content-Encoding", "gzip")
				case "oversized":
					w.Header().Set("Content-Length", strconv.Itoa(maxResponse+1))
				case "chunked-oversized":
					w.(http.Flusher).Flush()
					_, _ = io.WriteString(w, strings.Repeat("x", maxResponse+1))
					return
				case "content-type":
					w.Header().Set("Content-Type", "application/octet-stream")
				}
				_, _ = io.WriteString(w, "synthetic-private-body")
			}))
			w := request(h, "GET", "/api/public/agent-shares/"+testToken, "share.example.test:18081")
			if w.Code != 502 || strings.Contains(w.Body.String(), "private") {
				t.Errorf("unexpected response: %d", w.Code)
			}
			assertHeaders(t, w.Header())
		})
	}
}

func TestPublicErrorsStayProtected(t *testing.T) {
	for _, status := range []int{400, 404, 409, 429} {
		h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "15")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "{\"code\":\"not_found\"}")
		}))
		w := request(h, "GET", "/api/public/agent-shares/"+testToken, "share.example.test:18081")
		checkf(t, w.Code == status && w.Header().Get("Retry-After") == "15", "status %d not retained", status)
		assertHeaders(t, w.Header())
	}
}

func TestInFlightRelaysAreBounded(t *testing.T) {
	entered, release := make(chan struct{}, maxRelays), make(chan struct{})
	h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var workers sync.WaitGroup
	for range maxRelays {
		workers.Go(func() { request(h, "GET", "/api/public/agent-shares/"+testToken, "share.example.test:18081") })
	}
	for range maxRelays {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("relay did not enter")
		}
	}
	w := request(h, "GET", "/api/public/agent-shares/"+testToken, "share.example.test:18081")
	if w.Code != 429 {
		t.Errorf("extra relay=%d", w.Code)
	}
	assertHeaders(t, w.Header())
	unblock()
	workers.Wait()
}

func TestRealListenerCancellationLeavesUpstreamAlive(t *testing.T) {
	up := httptest.NewServer(acknowledged(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	})))
	defer up.Close()
	address, port := freeLoopbackAddr(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, Config{Listen: address, Upstream: up.URL, PublicOrigin: "http://share.example.test:" + port, IngressKey: testIngressKey})
	}()
	client := &http.Client{Timeout: time.Second}
	waitProxyReady(t, client, address, port, done)
	cancel()
	requireNoError(t, awaitResult(t, done, 10*time.Second, "listener shutdown"))
	response, err := client.Get(up.URL)
	requireNoError(t, err)
	_ = response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("upstream was affected")
	}
}

func TestRunHelpDoesNotListen(t *testing.T) {
	var output strings.Builder
	err := Run(t.Context(), []string{"-h"}, &output)
	if err == nil || !strings.Contains(output.String(), "public-origin") {
		t.Fatal(fmt.Sprint(err))
	}
}

func TestPortIndependenceMultiValueHeadersAndCLIUsage(t *testing.T) {
	for _, c := range []Config{
		{Listen: ":18081", Upstream: "http://127.0.0.1:18081", PublicOrigin: testOrigin, IngressKey: testIngressKey},
		{Listen: "127.0.0.1:18081", Upstream: "http://[::1]:18081", PublicOrigin: testOrigin, IngressKey: testIngressKey},
		{Listen: ":018081", Upstream: "http://127.0.0.1:18080", PublicOrigin: "http://share.example.test:018081", IngressKey: testIngressKey},
		{Listen: ":18081", Upstream: "http://127.0.0.1:+18080", PublicOrigin: testOrigin, IngressKey: testIngressKey},
	} {
		if _, err := Handler(c); err == nil {
			t.Fatalf("accepted invalid port config: %+v", c)
		}
	}

	// Client Upgrade via multi-value header or Connection: upgrade must never reach upstream.
	blocked := testProxy(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("upgrade request reached upstream")
	}))
	for _, mutate := range []func(*http.Request){
		func(r *http.Request) { r.Header["Upgrade"] = []string{"", "websocket"} },
		func(r *http.Request) { r.Header.Set("Connection", "keep-alive, Upgrade") },
	} {
		r := httptest.NewRequest(http.MethodGet, "/share/"+testToken, nil)
		r.Host = "share.example.test:18081"
		mutate(r)
		w := httptest.NewRecorder()
		blocked.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("upgrade request status = %d, want 404", w.Code)
		}
	}

	// Upstream multi-value / empty-first forbidden headers and ambiguous Content-Type must fail closed with 502.
	for _, tc := range []struct {
		name string
		set  func(http.Header)
	}{
		{"empty-first-cookie", func(h http.Header) { h["Set-Cookie"] = []string{"", "admin=secret"} }},
		{"empty-first-location", func(h http.Header) { h["Location"] = []string{"", "http://app.example.test/login"} }},
		{"empty-first-auth", func(h http.Header) { h["WWW-Authenticate"] = []string{"", "Bearer"} }},
		{"empty-first-encoding", func(h http.Header) { h["Content-Encoding"] = []string{"", "gzip"} }},
		{"duplicate-content-type", func(h http.Header) { h["Content-Type"] = []string{"application/json", "text/html"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				tc.set(w.Header())
				_, _ = io.WriteString(w, "synthetic-private-body")
			}))
			w := request(h, http.MethodGet, "/api/public/agent-shares/"+testToken, "share.example.test:18081")
			if w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "private") {
				t.Fatalf("%s: status=%d body=%q", tc.name, w.Code, w.Body.String())
			}
			assertHeaders(t, w.Header())
		})
	}

	// CLI contract: "help" returns flag.ErrHelp; invalid flags, positional args, and missing required flags return clitext.UsageError.
	var helpOut strings.Builder
	if err := Run(t.Context(), []string{"help"}, &helpOut); !errors.Is(err, flag.ErrHelp) || !strings.Contains(helpOut.String(), "public-origin") {
		t.Fatalf("Run(help) = %v, out=%q", err, helpOut.String())
	}
	for _, badArgs := range [][]string{
		{"--unknown-flag"},
		{"extra-positional"},
		nil,
		{"--listen", ":18081", "--upstream", "http://127.0.0.1:18080"},
	} {
		var out strings.Builder
		err := Run(t.Context(), badArgs, &out)
		var ue clitext.UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("Run(%v) = %T (%v), want clitext.UsageError", badArgs, err, err)
		}
	}
}

func TestProxyFaviconsAndBrandedUnavailableNegotiation(t *testing.T) {
	h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/favicon.ico":
			w.Header().Set("Content-Type", "image/x-icon")
			_, _ = w.Write([]byte{0, 0, 1, 0, 1, 0})
		case "/favicon-light.png", "/favicon-dark.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte{0x89, 'P', 'N', 'G'})
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	for _, tc := range []struct {
		path string
		ct   string
	}{
		{"/favicon.ico", "image/x-icon"},
		{"/favicon-light.png", "image/png"},
		{"/favicon-dark.png", "image/png"},
	} {
		w := request(h, http.MethodGet, tc.path, "share.example.test:18081")
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != tc.ct {
			t.Fatalf("%s = %d %q", tc.path, w.Code, w.Header().Get("Content-Type"))
		}
		assertHeaders(t, w.Header())
	}

	// Browser navigation to root or truncated share link returns branded localized 404 HTML without hitting hub.
	rHTML := httptest.NewRequest(http.MethodGet, "/share/truncated", nil)
	rHTML.Host = "share.example.test:18081"
	rHTML.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	rHTML.Header.Set("Accept-Language", "zh-CN")
	wHTML := httptest.NewRecorder()
	h.ServeHTTP(wHTML, rHTML)
	if wHTML.Code != http.StatusNotFound || !strings.HasPrefix(wHTML.Header().Get("Content-Type"), "text/html") || !strings.Contains(wHTML.Body.String(), "链接不存在或已失效") {
		t.Fatalf("browser 404 = %d %q %s", wHTML.Code, wHTML.Header().Get("Content-Type"), wHTML.Body.String())
	}
	assertHeaders(t, wHTML.Header())

	// Explicit JSON accept or API path still returns JSON 404.
	rJSON := httptest.NewRequest(http.MethodGet, "/", nil)
	rJSON.Host = "share.example.test:18081"
	rJSON.Header.Set("Accept", "application/json")
	wJSON := httptest.NewRecorder()
	h.ServeHTTP(wJSON, rJSON)
	if wJSON.Code != http.StatusNotFound || wJSON.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("json 404 = %d %q", wJSON.Code, wJSON.Header().Get("Content-Type"))
	}
	assertHeaders(t, wJSON.Header())
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func checkf(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Errorf(format, args...)
	}
}
