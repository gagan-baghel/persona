package relay

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestPushReturns503WhenAPNsNotConfigured(t *testing.T) {
	s, err := New(Config{Topics: []string{topic}}, nil, bytes.Repeat([]byte{7}, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()

	// Health reports apns=false without panicking.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/relay/v1/health", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("health status = %d", w.Code)
	}
	var health map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health["apns"] != false {
		t.Fatalf("health apns = %v, want false", health["apns"])
	}

	// Register works with nil logf and produces valid grants.
	g := register(t, h)
	voipG := registerVoIP(t, h)

	// Invalid auth and unserved topics still fail with 401/403 before the 503 APNs check.
	req := PushRequest{Type: "alert", Sealed: sealed}
	expectStatus(t, h, "/relay/v1/push", "", req, http.StatusUnauthorized)
	expectStatus(t, h, "/relay/v1/push", s.seal(grant{Token: devTok, Env: "sandbox", Topic: "other.app"}), req, http.StatusForbidden)

	// Valid grant with nil APNs returns 503 cleanly without panicking or consuming rate-limit budget.
	for range pushBurst + 5 {
		expectStatus(t, h, "/relay/v1/push", g, req, http.StatusServiceUnavailable)
	}
	if len(s.pushLimit.buckets) != 0 {
		t.Fatalf("pushLimit consumed %d buckets while apns was nil", len(s.pushLimit.buckets))
	}

	// VoIP pushes also fail with 503 before touching voipLimit or pushLimit.
	expectStatus(t, h, "/relay/v1/push", voipG, PushRequest{Type: "voip", Sealed: sealed}, http.StatusServiceUnavailable)
	if len(s.voipLimit.buckets) != 0 {
		t.Fatalf("voipLimit consumed %d buckets while apns was nil", len(s.voipLimit.buckets))
	}
}

func TestLimiterHardCeilingFailsClosedAndRecoversAfterRefill(t *testing.T) {
	l, t0 := fullTestLimiter(t)
	// A 5th distinct key while the table is full fails closed without growing the map.
	requiref(t, !l.allowAt("ip:overflow", t0), "overflow key accepted past maxKeys")
	if len(l.buckets) != 4 {
		t.Fatalf("buckets = %d, want 4", len(l.buckets))
	}
	// Repeated unseen keys within the same refill window fail closed in O(1).
	for i, delta := range []time.Duration{l.refill / 2, l.refill - time.Millisecond} {
		requiref(t, !l.allowAt("ip:flood"+strconv.Itoa(i), t0.Add(delta)), "flood key %d accepted past maxKeys", i)
		if len(l.buckets) != 4 {
			t.Fatalf("flood %d: buckets = %d, want 4", i, len(l.buckets))
		}
	}
	// Existing tracked keys continue to be served from their own buckets.
	requiref(t, l.allowAt("ip:0", t0), "existing key rejected while table at cap")
	// Once past refill, stale seats can be reused and new keys are accepted again.
	t1 := t0.Add(l.refill + time.Millisecond)
	requiref(t, l.allowAt("ip:after", t1), "new key rejected after stale buckets refilled")
	if len(l.buckets) != 1 {
		t.Fatalf("buckets after recovery = %d, want 1", len(l.buckets))
	}
}

func TestLimiterFullTableRecoversAfterBackwardClockJump(t *testing.T) {
	l, t0 := fullTestLimiter(t)
	requiref(t, !l.allowAt("ip:overflow", t0), "overflow accepted at capacity")
	back := t0.Add(-time.Hour)
	requiref(t, !l.allowAt("ip:during-jump", back) && !l.allowAt("ip:early", back.Add(l.refill-time.Nanosecond)), "clock rollback issued fresh credit")
	requiref(t, !l.allowAt("ip:first-sweep", back.Add(l.refill)), "clock rollback evicted future-dated incumbents")
	requiref(t, l.allowAt("ip:recovered", back.Add(2*l.refill+time.Millisecond)) && len(l.buckets) == 1, "idle buckets survived the second sweep")
}

func TestLimiterBackwardClockStepDoesNotSubtractOrFreezeTokens(t *testing.T) {
	l := newLimiter(60, 2) // 1 token/sec, burst 2
	t0 := time.Unix(1_800_000_000, 0)
	requiref(t, l.allowAt("k", t0), "first token rejected")
	// Clock jumps backward by an hour: must neither go negative nor freeze refill for an hour.
	tBack := t0.Add(-time.Hour)
	requiref(t, l.allowAt("k", tBack), "remaining token lost on backward clock step")
	requiref(t, !l.allowAt("k", tBack), "backward clock step granted extra token")
	// After 1 second forward from the stepped clock, 1 token has refilled.
	requiref(t, l.allowAt("k", tBack.Add(time.Second)), "bucket stayed frozen after backward clock step")
}

func fullTestLimiter(t *testing.T) (*limiter, time.Time) {
	t.Helper()
	l := newLimiter(regPerMin, regBurst)
	l.maxKeys = 4
	t0 := time.Unix(1_800_000_000, 0)

	for i := range 4 {
		if !l.allowAt("ip:"+strconv.Itoa(i), t0) {
			t.Fatalf("key %d rejected below cap", i)
		}
	}
	return l, t0
}
