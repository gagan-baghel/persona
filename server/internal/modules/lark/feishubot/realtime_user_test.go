package feishubot

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/botcard"
)

// Asking the realtime endpoint as the owner sends the user token and never fetches a tenant token; a refused user
// token comes back with its code for the caller's grant to refresh, and no error holds the token or the URL.
func TestRealtimeEndpointAsUser(t *testing.T) {
	var tenant, stale atomic.Int32
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			tenant.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "tenant-tok", "expire": 7200})
		case "/open-apis/vc/v1/realtime/endpoint":
			auth.Store(r.Header.Get("Authorization"))
			if r.Header.Get("Authorization") == "Bearer u-stale" {
				stale.Add(1)
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 99991663, "msg": "invalid access token"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"websocket_url": "wss://rt.example.com/?ticket=t"}})
		}
	}))
	t.Cleanup(srv.Close)
	c := New("cli_x", "secret", srv.URL)

	ep, err := c.RealtimeEndpointAsUser(t.Context(), "m1", "u-owner")
	if err != nil || ep.WebSocketURL() != "wss://rt.example.com/?ticket=t" {
		t.Fatalf("RealtimeEndpointAsUser = %v, %v", ep.WebSocketURL(), err)
	}
	if got := auth.Load(); got != "Bearer u-owner" {
		t.Fatalf("Authorization = %v, want the user token", got)
	}
	if n := tenant.Load(); n != 0 {
		t.Fatalf("tenant token fetched %d times for a user call", n)
	}

	_, err = c.RealtimeEndpointAsUser(t.Context(), "m1", "u-stale")
	if !botcard.TokenGone(botcard.ErrorCode(err)) {
		t.Fatalf("a refused user token = %v, want its token-gone code", err)
	}
	if strings.Contains(err.Error(), "u-stale") {
		t.Fatalf("the error holds the token: %v", err)
	}
	if n := stale.Load(); n != 1 {
		t.Fatalf("a refused user token was sent %d times, want once (it cannot be fetched fresh here)", n)
	}
	if _, err := c.RealtimeEndpointAsUser(t.Context(), "m1", " "); err == nil {
		t.Fatal("an empty user token was sent")
	}

	// The app's own call still goes as the app.
	if _, err := c.RealtimeEndpoint(t.Context(), "m1"); err != nil {
		t.Fatal(err)
	}
	if got := auth.Load(); got != "Bearer tenant-tok" {
		t.Fatalf("app call Authorization = %v, want the tenant token", got)
	}
}
