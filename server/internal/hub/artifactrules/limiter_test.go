package artifactrules

import (
	"fmt"
	"testing"
	"time"
)

func TestIngressBackwardClockAndEviction(t *testing.T) {
	var lim Ingress
	limits := NewIngressLimits(60, 60) // ipRate = 1/s, ipBurst = 15; tokRate = 1/s, tokBurst = 15

	base := time.Unix(1700000000, 0)
	// First request succeeds and leaves 14 credits in html:ip and html:tok.
	rel, ok := lim.Enter("203.0.113.10:1234", "tok-a", true, limits, base)
	if !ok {
		t.Fatal("initial enter unexpectedly denied")
	}
	rel()

	// Wall clock steps backward by 60 seconds: credit must NOT go negative.
	steppedBack := base.Add(-60 * time.Second)
	rel, ok = lim.Enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack)
	if !ok {
		t.Fatal("enter after 60s backward clock step was spuriously denied")
	}
	rel()

	// Exhaust remaining credits at steppedBack, then advance 1 second: refill must resume immediately.
	for i := 0; i < 13; i++ {
		rel, ok = lim.Enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack)
		if !ok {
			t.Fatalf("expected burst request %d to succeed after backward clock step", i)
		}
		rel()
	}
	if _, ok := lim.Enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack); ok {
		t.Fatal("expected bucket to be exhausted after 15 requests")
	}
	rel, ok = lim.Enter("203.0.113.10:1234", "tok-a", true, limits, steppedBack.Add(time.Second))
	if !ok {
		t.Fatal("expected bucket to refill 1s after backward clock step")
	}
	rel()

	// Fill bucket map to cap 8192 with future timestamps relative to a backward-stepped now.
	var capped Ingress
	future := base.Add(30 * time.Second)
	capped.buckets = make(map[string]bucket, 8192)
	for i := 0; i < 8192; i++ {
		capped.buckets[fmt.Sprintf("seed:%d", i)] = bucket{
			credit:   10,
			at:       future,
			timeSeen: future.Add(time.Duration(i) * time.Millisecond),
		}
	}
	rel, ok = capped.Enter("203.0.113.99:4321", "tok-new", true, limits, base)
	if !ok {
		t.Fatal("enter at bucket cap unexpectedly denied")
	}
	rel()
	if got := len(capped.buckets); got > 8192 {
		t.Fatalf("buckets grew past 8192 cap after backward clock step: got %d", got)
	}
	if _, hasIP := capped.buckets["html:ip:"+SourceKey("203.0.113.99:4321")]; !hasIP {
		t.Fatal("newly inserted IP bucket was evicted by its own token bucket insertion")
	}
	if _, hasTok := capped.buckets["html:tok:tok-new"]; !hasTok {
		t.Fatal("newly inserted token bucket missing")
	}
}

func TestIngressRejectedTokenDoesNotDrainIPBucket(t *testing.T) {
	var lim Ingress
	limits := NewIngressLimits(40, 60) // ipBurst = max(10, 10) = 10; tokBurst = max(15, 15) = 15
	now := time.Unix(1700000000, 0)

	// Exhaust hot token from other IPs so html:tok:hot has 0 credit.
	for i := 0; i < 15; i++ {
		rel, ok := lim.Enter(fmt.Sprintf("198.51.100.%d:1000", i+1), "hot", true, limits, now)
		if !ok {
			t.Fatalf("priming request %d failed", i)
		}
		rel()
	}

	// Victim IP hits the already-exhausted hot token 12 times (> ipBurst=10).
	const victimIP = "203.0.113.50:5555"
	for i := 0; i < 12; i++ {
		if _, ok := lim.Enter(victimIP, "hot", true, limits, now); ok {
			t.Fatalf("expected request %d to exhausted token to be denied", i)
		}
	}

	// Victim IP must still have its full IP burst (10) available for another artifact token.
	for i := 0; i < 10; i++ {
		rel, ok := lim.Enter(victimIP, "other-tok", true, limits, now)
		if !ok {
			t.Fatalf("victim IP request %d to unrelated artifact was denied after rejected hot-token hits", i)
		}
		rel()
	}
}

func TestIngressRateLimitExcludesSubresources(t *testing.T) {
	var lim Ingress
	now := time.Unix(1700000000, 0)
	limits := NewIngressLimits(60, 120)

	// 50 asset requests must NOT exhaust the HTML page-open bucket.
	for i := range 50 {
		rel, ok := lim.Enter("2001:db8:abcd:0012::"+fmt.Sprintf("%x", i+1), "tokhash", false, limits, now)
		if !ok {
			t.Fatalf("asset request %d unexpectedly rate-limited", i)
		}
		rel()
	}
	// HTML page open must still succeed immediately afterwards.
	rel, ok := lim.Enter("2001:db8:abcd:0012::99", "tokhash", true, limits, now)
	if !ok {
		t.Fatal("HTML page open after 50 assets should not be rate-limited")
	}
	rel()
}

func TestStateLimiterSpendsAllBucketsOrNone(t *testing.T) {
	var l StateLimiter
	now := time.Now()
	small := Rate{perMin: 60, burst: 1}
	if _, ok := l.Take(now, RateKey{"a", small}, RateKey{"b", small}); !ok {
		t.Fatal("first take")
	}
	if _, ok := l.Take(now, RateKey{"c", small}, RateKey{"b", small}); ok {
		t.Fatal("b should be empty")
	}
	if _, ok := l.Take(now, RateKey{"c", small}); !ok {
		t.Fatal("c was spent by a refused take")
	}
}

func TestSourceKeyGroupsIPv6ByPrefix(t *testing.T) {
	if got := SourceKey("2001:db8:1:2:aaaa::1:443"); got != "2001:db8:1:2::/64" {
		t.Fatalf("ipv6 source key = %q", got)
	}
	if got := SourceKey("[2001:db8:1:2:bbbb::9]:443"); got != "2001:db8:1:2::/64" {
		t.Fatalf("bounded ipv6 source key = %q", got)
	}
	if got := SourceKey("192.0.2.4:1234"); got != "192.0.2.4" {
		t.Fatalf("ipv4 source key = %q", got)
	}
	if got := SourceKey("[::ffff:192.0.2.4]:1"); got != "192.0.2.4" {
		t.Fatalf("mapped ipv4 source key = %q", got)
	}
}
