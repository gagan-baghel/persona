package httpauth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrowserLoginOriginDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		origin, forwarded, site, content, reason string
	}{
		{"https://example.com:8443", "", "same-origin", "application/json", ""},
		{"https://example.com:8443", "example.com:8443", "same-origin", "application/json", ""},
		{"https://", "other.example", "same-origin", "application/json", "origin_mismatch"},
		{"https://other.example", "other.example", "same-origin", "application/json", "origin_mismatch"},
		{"https://example.com:8443", "other.example", "cross-site", "application/json", "fetch_site"},
		{"chrome-extension://abcdefghijklmnopabcdefghijklmnop", "other.example", "cross-site", "text/plain", "content_type"},
	} {
		r := httptest.NewRequest(http.MethodPost, "https://example.com:8443/api/v1/auth/browser-login/start", nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Forwarded-Host", tc.forwarded)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		r.Header.Set("Content-Type", tc.content)
		r.Header.Set("Cookie", "private-marker")
		r.Header.Set("Authorization", "Bearer private-marker")
		code, err := BrowserLoginWriteCheck(r, false)
		if tc.reason == "" {
			if err != nil {
				t.Fatalf("same origin: %v", err)
			}
			continue
		}
		if code != "csrf" || BrowserWriteReason(err) != tc.reason {
			t.Fatalf("expected %s, got %s: %v", tc.reason, code, err)
		}
		got := BrowserRefusal(r, BrowserWriteReason(err))
		if strings.Contains(got, "origin=absent") || !strings.Contains(got, "forwarded_host=different") || strings.Contains(got, "example") || strings.Contains(got, "private-marker") {
			t.Fatalf("unexpected refusal: %q", got)
		}
	}
}

func TestBrowserLoginInvalidOrigins(t *testing.T) {
	for _, bad := range []string{
		"chrome-extension://",
		"chrome-extension://abc/path",
		"chrome-extension://user@abc",
		"chrome-extension://abc?x=1",
		"chrome-extension://abc#frag",
		"chrome-extension://abc def",
		"https://untrusted.example",
		"null",
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/auth/browser-login/start", nil)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", bad)
		if code, err := BrowserLoginWriteCheck(r, false); err == nil || code != "csrf" {
			t.Fatalf("bad origin %q accepted", bad)
		}
	}
}
