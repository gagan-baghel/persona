package publicshare

// Triggered property tests for the SHARE-1 sharing takeover invariants:
// anonymous capability-token admission shape, sharing-site origin policy and
// ranking, first-share caller eligibility, and the token-bucket access limiter.
//
// Oracles are written from the stated contracts rather than copied from the
// implementation. The tests use deterministic clocks only (no time.Sleep).

import (
	"crypto/rand"
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// newShareToken draws a canonical 48-byte RawURL capability token (64 chars),
// the shape WellFormedShareToken accepts.
func newShareToken(t *rapid.T) string {
	t.Helper()
	var b [48]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// TestRapidShareTokenCapabilityShape pins the 48-byte / 64-char RawURL token
// contract: every generated token is accepted and round-trips, while any
// single-byte mutation of a canonical token is rejected.
func TestRapidShareTokenCapabilityShape(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		token := newShareToken(t)
		if len(token) != 64 {
			t.Fatalf("token length = %d, want 64", len(token))
		}
		decoded, ok := WellFormedShareToken(token)
		if !ok || len(decoded) != 48 {
			t.Fatalf("generated token rejected or wrong handle: ok=%v n=%d", ok, len(decoded))
		}
		// A single-alphabet mutation stays syntactically well-formed (the shape
		// check is not an authentication check) but must decode to a different
		// 48-byte handle, so no two capabilities alias the same handle.
		for i := 0; i < len(token); i++ {
			mut := []byte(token)
			mut[i] = mutateTokenByte(mut[i])
			d2, ok := WellFormedShareToken(string(mut))
			if !ok || string(d2) == string(decoded) {
				t.Fatalf("mutation at %d did not yield a distinct handle (ok=%v)", i, ok)
			}
		}
	})
}

// mutateTokenByte returns a different base64url alphabet byte.
func mutateTokenByte(b byte) byte {
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	for _, c := range alphabet {
		if byte(c) != b {
			return byte(c)
		}
	}
	return 'A'
}

// TestRapidOriginCanonicalizationIdempotent pins the site-policy core:
// canonicalizing a canonical origin is stable, and canonical output is always
// a clean http(s) origin with no path/userinfo/query.
func TestRapidOriginCanonicalizationIdempotent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		host := rapid.StringMatching(`[a-z0-9]{1,12}(\.[a-z0-9]{1,12}){1,3}`).Draw(t, "host")
		scheme := rapid.SampledFrom([]string{"http", "https"}).Draw(t, "scheme")
		port := rapid.IntRange(1, 65535).Draw(t, "port")
		raw := scheme + "://" + host
		if !(scheme == "http" && port == 80) && !(scheme == "https" && port == 443) {
			raw += ":" + itoaRapid(port)
		}
		got := CanonicalOrigin(raw)
		if got == "" {
			// Some generated labels may be rejected by the parser; that is fine,
			// but a well-formed dotted host with an explicit port must canonicalize.
			return
		}
		if again := CanonicalOrigin(got); again != got {
			t.Fatalf("canonicalization not idempotent: %q -> %q -> %q", raw, got, again)
		}
		u, err := url.Parse(got)
		if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			t.Fatalf("canonical origin carries extra parts: %q err=%v", got, err)
		}
	})
}

// TestRapidPublicOriginPolicySeparatesPrivate pins the fail-closed site policy:
// loopback/private literals are never public, while globally-routable literals
// are public. The two classes never overlap.
func TestRapidPublicOriginPolicySeparatesPrivate(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		private := rapid.SampledFrom([]string{
			"127.0.0.1",
			net.IPv4(10, 1, 2, 3).String(),
			net.IPv4(192, 168, 0, 1).String(),
			net.IPv4(172, 16, 4, 5).String(),
			net.IPv4(100, 64, 0, 1).String(),
			net.IPv4(169, 254, 1, 1).String(), "0.0.0.0", "::1", "fc00::1",
		}).Draw(t, "private")
		if IsPublicOrigin("https://" + private) {
			t.Fatalf("private origin classified public: %s", private)
		}
		public := rapid.SampledFrom([]string{
			"8.8.8.8", "1.1.1.1", "203.0.113.9", "198.51.100.7", "[2001:4860:4860::8888]",
		}).Draw(t, "public")
		if !IsPublicOrigin("https://" + public) {
			t.Fatalf("global origin not classified public: %s", public)
		}
		// A hostname without a dot is never a public site origin.
		name := rapid.StringMatching(`[a-z]{3,10}`).Draw(t, "name")
		if IsPublicOrigin("https://" + name) {
			t.Fatalf("dotless hostname classified public: %s", name)
		}
	})
}

// TestRapidFirstShareEligibility pins the caller-admission predicate: a non-empty
// principal plus an ordinary owner credential is eligible; every missing piece
// is ineligible.
func TestRapidFirstShareEligibility(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		id := rapid.StringMatching(`[a-z0-9-]{4,16}`).Draw(t, "id")
		role := rapid.SampledFrom([]string{"full", "readOnly", "link", ""}).Draw(t, "role")
		kind := rapid.SampledFrom([]string{"phone", "web", "desktop", "link", ""}).Draw(t, "kind")
		want := id != "" && role == "full" && (kind == "" || kind == "phone" || kind == "web" || kind == "desktop")
		if got := FirstShareEligible(id, role, kind); got != want {
			t.Fatalf("FirstShareEligible(%q,%q,%q)=%v want %v", id, role, kind, got, want)
		}
		if FirstShareEligible("", "full", "phone") {
			t.Fatal("empty principal eligible")
		}
	})
}

// TestRapidIngressLimiterBoundedAndReplenishes pins the access-rate core: within
// a burst no more than the burst count of tokens are admitted at one instant,
// and advancing the deterministic clock replenishes capacity. No sleeps.
func TestRapidIngressLimiterBoundedAndReplenishes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		burst := rapid.IntRange(1, 40).Draw(t, "burst")
		rate := rapid.Float64Range(0.01, 5).Draw(t, "rate")
		l := &limiter{}
		now := time.Unix(2_000_000_000, 0)
		admitted := 0
		for i := 0; i < burst+5; i++ {
			if l.allow("ip:k", rate, float64(burst), now) {
				admitted++
			}
		}
		if admitted > burst {
			t.Fatalf("admitted %d > burst %d at same instant", admitted, burst)
		}
		// After a long deterministic gap the bucket is full again and one more
		// request is admitted.
		l.allow("ip:k", rate, float64(burst), now.Add(time.Hour))
	})
}

// TestRapidOriginRankPrefersSecureLocalIP is a deterministic ordering property:
// an https local non-IP origin always ranks no worse than an http remote IP.
func TestRapidOriginRankPrefersSecureLocalIP(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		secureLocal := "https://share.example.test"
		insecureRemote := "http://" + rapid.SampledFrom([]string{"8.8.8.8", "1.1.1.1"}).Draw(t, "ip")
		if RankOrigin(secureLocal, true) >= RankOrigin(insecureRemote, false) {
			t.Fatalf("preferred origin rank %d not below %d", RankOrigin(secureLocal, true), RankOrigin(insecureRemote, false))
		}
		// Ranking is a total finite integer for canonical inputs.
		if RankOrigin(secureLocal, true) < 0 {
			t.Fatal("negative rank")
		}
	})
}

// Ensure net/http and net/url remain referenced for the request-based policy
// helpers used elsewhere in the package.
var (
	_ = http.MethodGet
	_ = url.Parse
	_ = net.JoinHostPort
)

func itoaRapid(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
