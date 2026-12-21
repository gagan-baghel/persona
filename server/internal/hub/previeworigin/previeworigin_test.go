package previeworigin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/compat"
)

func TestMasterHash(t *testing.T) {
	a := MasterHash("master-secret-token")
	b := MasterHash("master-secret-token")
	if a != b {
		t.Fatalf("master hash must be deterministic: %q vs %q", a, b)
	}
	if len(a) != 32 { // sha256 truncated to 16 bytes -> 32 hex chars
		t.Fatalf("master hash length = %d, want 32", len(a))
	}
	if MasterHash("other-token") == a {
		t.Fatal("different tokens must hash differently")
	}
	if strings.Contains(a, "master-secret-token") {
		t.Fatal("hash must not contain the raw token")
	}
}

func TestCSPFrameAncestors(t *testing.T) {
	if got := CSPFrameAncestors(nil); got != "frame-ancestors 'none'" {
		t.Fatalf("empty ancestors = %q, want frame-ancestors 'none'", got)
	}
	if got := CSPFrameAncestors([]string{"https://hub.example.test"}); got != "frame-ancestors https://hub.example.test" {
		t.Fatalf("single ancestor = %q", got)
	}
	got := CSPFrameAncestors([]string{"https://a.example", "https://b.example"})
	if want := "frame-ancestors https://a.example https://b.example"; got != want {
		t.Fatalf("multiple ancestors = %q, want %q", got, want)
	}
}

func TestCleanPath(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{"empty defaults to root", "", "/", false},
		{"root", "/", "/", false},
		{"preserves query and fragment", "/app/page?x=1&y=2#sec", "/app/page?x=1&y=2#sec", false},
		{"plain nested", "/a/b/c", "/a/b/c", false},
		{"collapses traversal for the safety check but returns raw", "/a/../b", "/a/../b", false},
		{"crlf", "/a\nb", "", true},
		{"nul", "/a\x00b", "", true},
		{"backslash", `/a\b`, "", true},
		{"missing leading slash", "app", "", true},
		{"protocol relative", "//evil.example/x", "", true},
		{"absolute url", "https://evil.example/", "", true},
		{"scheme only", "http://evil.example", "", true},
		{"userinfo", "//user@evil.example/x", "", true},
		{"auth path", AuthPath, "", true},
		{"auth path subpath", AuthPath + "/x", "", true},
		{"api exact", "/api", "", true},
		{"api subtree", "/api/v1/health", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CleanPath(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("CleanPath(%q) = %q, want error", tc.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("CleanPath(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("CleanPath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestStripCSPFrameAncestors(t *testing.T) {
	cases := []struct {
		name   string
		policy string
		want   string
	}{
		{"removes directive", "default-src 'self'; frame-ancestors 'self'; img-src https:", "default-src 'self'; img-src https:"},
		{"case insensitive", "FRAME-ANCESTORS https://a; script-src 'none'", "script-src 'none'"},
		{"only directive", "frame-ancestors 'none'", ""},
		{"preserves others", "default-src 'none'; script-src 'nonce-x'", "default-src 'none'; script-src 'nonce-x'"},
		{"trims whitespace and empties", "  default-src 'self' ; ; frame-ancestors 'self' ", "default-src 'self'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripCSPFrameAncestors(tc.policy); got != tc.want {
				t.Fatalf("StripCSPFrameAncestors(%q) = %q, want %q", tc.policy, got, tc.want)
			}
		})
	}
}

func TestApplyResponseHeaders(t *testing.T) {
	hdr := http.Header{}
	hdr.Set("X-Frame-Options", "SAMEORIGIN")
	hdr.Add("Content-Security-Policy", "default-src 'self'; frame-ancestors 'self'")
	hdr.Add("Content-Security-Policy", "img-src https:")
	hdr.Add("Set-Cookie", CookieName+"=attacker; Path=/")
	hdr.Add("Set-Cookie", "dev_flag=ok; Path=/")

	ApplyResponseHeaders(hdr, "frame-ancestors https://hub.example.test")

	if hdr.Get("X-Frame-Options") != "" {
		t.Fatalf("X-Frame-Options must be removed, got %q", hdr.Get("X-Frame-Options"))
	}
	csps := hdr.Values("Content-Security-Policy")
	if len(csps) != 3 {
		t.Fatalf("want 2 preserved/stripped CSP + 1 framing CSP, got %v", csps)
	}
	joined := strings.Join(csps, " | ")
	if !strings.Contains(joined, "default-src 'self'") {
		t.Fatalf("other CSP directive lost: %v", csps)
	}
	if strings.Contains(joined, "frame-ancestors 'self'") {
		t.Fatalf("upstream frame-ancestors not stripped: %v", csps)
	}
	if !strings.Contains(joined, "frame-ancestors https://hub.example.test") {
		t.Fatalf("hub framing CSP missing: %v", csps)
	}
	setCookies := hdr.Values("Set-Cookie")
	if len(setCookies) != 1 || !strings.Contains(setCookies[0], "dev_flag=ok") {
		t.Fatalf("preview cookie must be dropped and dev cookie kept, got %v", setCookies)
	}
}

func TestIsWebSocketUpgrade(t *testing.T) {
	cases := []struct {
		name    string
		upgrade string
		conn    []string
		want    bool
	}{
		{"upgrade header", "websocket", []string{"Upgrade"}, true},
		{"case insensitive", "WebSocket", []string{"keep-alive, Upgrade"}, true},
		{"multiple connection values", "websocket", []string{"keep-alive", "upgrade"}, true},
		{"missing upgrade", "", []string{"upgrade"}, false},
		{"wrong upgrade", "h2c", []string{"upgrade"}, false},
		{"connection without token", "websocket", []string{"keep-alive"}, false},
		{"blank tokens tolerated", "  websocket  ", []string{" Upgrade "}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.upgrade != "" {
				req.Header.Set("Upgrade", tc.upgrade)
			}
			for _, c := range tc.conn {
				req.Header.Add("Connection", c)
			}
			if got := IsWebSocketUpgrade(req); got != tc.want {
				t.Fatalf("IsWebSocketUpgrade = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWantsHTML(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		dest    string
		accept  string
		upgrade string
		want    bool
	}{
		{"iframe dest", http.MethodGet, "iframe", "", "", true},
		{"document dest", http.MethodGet, "document", "", "", true},
		{"html accept", http.MethodGet, "", "text/html", "", true},
		{"xhtml accept", http.MethodGet, "", "application/xhtml+xml", "", true},
		{"subresource js", http.MethodGet, "script", "application/javascript", "", false},
		{"post not html", http.MethodPost, "document", "text/html", "", false},
		{"websocket not html", http.MethodGet, "", "text/html", "websocket", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/", nil)
			if tc.dest != "" {
				req.Header.Set("Sec-Fetch-Dest", tc.dest)
			}
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			if tc.upgrade != "" {
				req.Header.Set("Upgrade", tc.upgrade)
				req.Header.Set("Connection", "Upgrade")
			}
			if got := WantsHTML(req); got != tc.want {
				t.Fatalf("WantsHTML = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStripOutboundCredentials(t *testing.T) {
	t.Run("strips persona cookies keeps dev cookie", func(t *testing.T) {
		hdr := http.Header{
			"Cookie": {
				"__Host-persona_preview=pv; __Host-persona_admin=secret-tls; persona_admin_tls=old-tls; persona_admin=plain; __Host-persona_web_shell=focus-ui/focus-4layer; persona_web_shell=focus-ui/focus-4layer; dev_session=keep",
			},
		}
		StripOutboundCredentials(hdr)
		if got := hdr.Get("Cookie"); got != "dev_session=keep" {
			t.Fatalf("leaked Persona cookies: got %q, want %q", got, "dev_session=keep")
		}
	})

	t.Run("strips auth and persona headers", func(t *testing.T) {
		hdr := http.Header{}
		hdr.Set("Authorization", "Bearer secret")
		hdr.Set("Proxy-Authorization", "Basic eHk=")
		hdr.Set("X-Persona-CSRF", "csrf")
		hdr.Set(compat.HeaderName("X-Persona-Client"), "client")
		hdr.Set("X-Dev-Keep", "yes")
		StripOutboundCredentials(hdr)
		if hdr.Get("Authorization") != "" || hdr.Get("Proxy-Authorization") != "" {
			t.Fatal("authorization headers not stripped")
		}
		if hdr.Get("X-Persona-Csrf") != "" || hdr.Get(compat.HeaderName("X-Persona-Client")) != "" {
			t.Fatal("persona headers not stripped")
		}
		if hdr.Get("X-Dev-Keep") != "yes" {
			t.Fatal("unrelated header must be kept")
		}
	})

	t.Run("all cookies stripped removes header", func(t *testing.T) {
		hdr := http.Header{}
		hdr.Set("Cookie", CookieName+"=pv; "+compat.AdminCookieNames(false)[0]+"=a")
		StripOutboundCredentials(hdr)
		if hdr.Get("Cookie") != "" {
			t.Fatalf("expected Cookie header removed, got %q", hdr.Get("Cookie"))
		}
	})
}

func TestSessionEnvelopeRoundTrip(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef") // 32 bytes -> AES-256
	label := "p-abcdefghijklmnopqrstuvwxyz234567"
	plain := []byte(`{"m":"m1","p":5173}`)

	token, err := SealToken(key, label, plain)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "v1.") {
		t.Fatalf("token must carry v1 prefix: %q", token)
	}
	got, ok := OpenToken(key, label, token)
	if !ok || string(got) != string(plain) {
		t.Fatalf("round trip failed: ok=%v got=%q", ok, got)
	}

	// A different label changes the AAD and must not authenticate.
	if _, ok := OpenToken(key, "p-otherlabel", token); ok {
		t.Fatal("token accepted under a different label")
	}
	// A different key must not decrypt.
	if _, ok := OpenToken([]byte("ffffffffffffffffffffffffffffffff"), label, token); ok {
		t.Fatal("token opened with wrong key")
	}
	// Tampering with the ciphertext must fail authentication.
	tampered := token[:len(token)-2] + "AA"
	if _, ok := OpenToken(key, label, tampered); ok {
		t.Fatal("tampered token accepted")
	}
	// Malformed inputs.
	for _, bad := range []string{"", "v2.abc", "v1.", "v1.!!!", "not-a-token", "v1." + strings.Repeat("A", 5000)} {
		if _, ok := OpenToken(key, label, bad); ok {
			t.Fatalf("malformed token accepted: %q", bad)
		}
	}
	// Empty label is rejected even for a valid token.
	if _, ok := OpenToken(key, "", token); ok {
		t.Fatal("token accepted with empty label")
	}
}
