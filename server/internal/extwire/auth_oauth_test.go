package extwire

import "testing"

func TestOAuthOrigin(t *testing.T) {
	for _, raw := range []string{"https://example.com", "https://example.com:8443", "http://127.0.0.1:8080", "http://localhost:3000", "http://[::1]:3000"} {
		if got, ok := OAuthOrigin(raw); !ok || got != raw {
			t.Errorf("rejected %q", raw)
		}
	}
	for _, raw := range []string{"https://user@example.com", "https://example.com/", "https://example.com?", "https://example.com#", "https://example.com/path", "http://example.com:3000", "http://localhost", "https://example.com\r\n", "https://example.com\\evil", "https://example.com:bad"} {
		if _, ok := OAuthOrigin(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}
