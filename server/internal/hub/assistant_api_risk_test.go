package hub

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise the browser-facing mux: a service-only probe misses a forgotten relay route.
func TestClaudeAPIRiskPreviewRelayedByHub(t *testing.T) {
	h := newTestHub(t)
	mux := http.NewServeMux()
	h.assistantRoutesRelayed(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/launchers/api-risk", strings.NewReader(`{"base_url":"https://api.anthropic.com","model":"claude-example"}`))
	_, pattern := mux.Handler(req)
	if pattern != "POST /api/v1/launchers/api-risk" {
		t.Fatalf("risk preview must reach the assistant relay, matched %q", pattern)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	// No assistant is connected in this fixture, but the request must reach its relay.
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("offline assistant should return 503 through the relay, got %d: %s", w.Code, w.Body)
	}
}
