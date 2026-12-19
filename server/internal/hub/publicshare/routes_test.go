package publicshare

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/shareproof"
)

func TestIsSharePath(t *testing.T) {
	for _, p := range []string{
		"/share",
		"/share/abc",
		"/share-assets/viewer.js",
		"/public-share/index.html",
		AgentSharePrefix + "tok",
	} {
		if !IsSharePath(p) {
			t.Fatalf("IsSharePath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"/", "/admin", "/api/v1/health", "/shareX", "/other/share"} {
		if IsSharePath(p) {
			t.Fatalf("IsSharePath(%q) = true, want false", p)
		}
	}
}

func TestExactAgentShare(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, AgentSharePrefix+"abc123", nil)
	if !ExactAgentShare(r) {
		t.Fatal("single token GET should be exact")
	}
	for _, tc := range []struct {
		method string
		target string
	}{
		{http.MethodPost, AgentSharePrefix + "abc123"},
		{http.MethodGet, AgentSharePrefix + "abc/def"},
		{http.MethodGet, AgentSharePrefix + ""},
	} {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		if ExactAgentShare(req) {
			t.Fatalf("ExactAgentShare(%s %q) = true, want false", tc.method, tc.target)
		}
	}
	escaped := httptest.NewRequest(http.MethodGet, AgentSharePrefix+"a%2Fb", nil)
	escaped.URL.RawPath = AgentSharePrefix + "a%2Fb"
	if ExactAgentShare(escaped) {
		t.Fatal("escaped path must not be exact")
	}
}

func TestIsAssistantShareRoute(t *testing.T) {
	for _, p := range []string{"/api/v1/assistant-shares", "/api/v1/assistant-shares/x"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		if !IsAssistantShareRoute(r) {
			t.Fatalf("IsAssistantShareRoute(%q) = false", p)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/agent-shares", nil)
	if IsAssistantShareRoute(r) {
		t.Fatal("agent-shares must not be an assistant-share route")
	}
}

func TestAnonymousAPIRequestStripsCredentials(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, AgentSharePrefix+"tok", nil)
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Accept-Language", "en")
	r.Header.Set("Authorization", "Bearer secret")
	r.Header.Set("Cookie", "persona_session=secret")
	r.Header.Set("X-Persona-Manager", "m1")
	r.Header.Set(shareproof.Header, "proof")
	got := AnonymousAPIRequest(r)
	if got.Header.Get("Authorization") != "" || got.Header.Get("Cookie") != "" || got.Header.Get("X-Persona-Manager") != "" {
		t.Fatalf("credentials leaked: %v", got.Header)
	}
	if got.Header.Get("Accept") != "application/json" || got.Header.Get("Accept-Language") != "en" || got.Header.Get(shareproof.Header) != "proof" {
		t.Fatalf("negotiation/proof headers not preserved: %v", got.Header)
	}
}
