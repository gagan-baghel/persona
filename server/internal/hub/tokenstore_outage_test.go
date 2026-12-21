package hub

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// downTokenStore is the token store whose database stops answering while down is set.
type downTokenStore struct {
	*tokenStore
	down atomic.Bool
}

var errTokenStoreDown = errors.New("connection refused")

func (s *downTokenStore) DeviceTokenByHash(ctx context.Context, hash string) (*db.DeviceToken, error) {
	if s.down.Load() {
		return nil, errTokenStoreDown
	}
	return s.tokenStore.DeviceTokenByHash(ctx, hash)
}

func (s *downTokenStore) PairTokenByHash(context.Context, string) (*db.PairToken, error) {
	if s.down.Load() {
		return nil, errTokenStoreDown
	}
	return nil, nil
}

// Store outages are retryable. Only invalid credentials count against the source (#3217).
func TestTokenStoreOutageIsNotRevocation(t *testing.T) {
	h := newTestHub(t)
	s := &downTokenStore{tokenStore: &tokenStore{rows: map[string]db.DeviceToken{}, rev: map[string]bool{}}}
	h.store = s
	h.cfg.Security = SecurityConfig{AuthFailures: 1, AuthBlockSeconds: 120} // one counted failure blocks the source
	if err := s.CreateDeviceToken(context.Background(), db.DeviceToken{ID: "dev_phone", Role: roleFull}, hashToken("jd_phone")); err != nil {
		t.Fatal(err)
	}
	mux, source := h.routes(), "198.51.100.7:1"
	request := func(tok string, status int, code string) {
		t.Helper()
		w := securityRequest(mux, "GET", "/api/v1/machines", tok, "", source, true)
		requireCode(t, w, status, code)
		if (status == 401) != (w.Header().Get("X-Persona-Auth") == "rejected") || (status == 401 && (!strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") || w.Header().Get("X-Request-Id") == "")) || (status == 503 && (w.Header().Get("Retry-After") == "" || strings.Contains(w.Body.String(), "invalid token"))) {
			t.Fatalf("wrong auth marker, 401 JSON/request-id headers or 503 wording for %d: marker=%q request=%q content-type=%q headers=%v body=%s", status, w.Header().Get("X-Persona-Auth"), w.Header().Get("X-Request-Id"), w.Header().Get("Content-Type"), w.Header(), w.Body.String())
		}
	}

	h.store = nil
	for _, tok := range []string{"jd_phone", "jp_pairing", "jx_peer"} {
		request(tok, 503, codeTokenStoreUnavailable)
	}
	h.store = s

	// Nothing cached and the database down: device and pairing tokens alike.
	s.down.Store(true)
	for range 3 {
		request("jd_phone", 503, codeTokenStoreUnavailable)
	}
	request("jp_pairing", 503, codeTokenStoreUnavailable)
	if len(h.devtok.failures.buckets) != 0 {
		t.Fatal("an outage was counted as authentication failures")
	}
	if len(h.devtok.cache) != 0 {
		t.Fatal("an outage was cached as a lookup")
	}
	// Back up: the same credential works.
	s.down.Store(false)
	request("jd_phone", 200, "")

	// Its cache entry expired and the database down again: still no verdict.
	h.devtok.mu.Lock()
	for key, c := range h.devtok.cache {
		c.at = time.Now().Add(-tokenCacheFor - time.Second)
		h.devtok.cache[key] = c
	}
	h.devtok.mu.Unlock()
	s.down.Store(true)
	request("jd_phone", 503, codeTokenStoreUnavailable)

	// A block applies only to failed credentials, so a valid device still works (#25557).
	s.down.Store(false)
	request("jd_unknown", 401, "")
	request("jd_unknown", 429, "rate_limited")
	request("jd_phone", 200, "")
	h.store, source = nil, "203.0.113.7:1"
	request("invalid", 401, "invalid_token")
	request("invalid", 429, "rate_limited")
}
