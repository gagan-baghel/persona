// limiter.go holds the in-memory token-bucket rate limiters of the published-artifact serving path: the
// public page-open ingress (HTML page opens versus generous subresource ceilings) and the platform-route
// state limiter. They are pure concurrency state with no *Hub, store or config dependency; the Hub root
// supplies the effective numeric limits and the already-grouped source key.
//
// Lane H7 (#34788) moved these from artifacts_public.go and artifacts_state.go into the existing
// artifactrules package; thresholds, bursts, bucket eviction and refusal semantics are unchanged.

package artifactrules

import (
	"math"
	"net"
	"net/netip"
	"sync"
	"time"
)

// SourceKey groups an IPv6 source by its /64, the unit one subscriber usually controls, so rotating addresses
// inside it buys no extra budget. IPv4 addresses and unparseable hosts stay as they are.
func SourceKey(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	a = a.Unmap()
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

// bucket is one token bucket's credit state.
type bucket struct {
	credit       float64
	at, timeSeen time.Time
}

const (
	// ingressMaxActive bounds concurrent page opens.
	ingressMaxActive = 64
	// ingressBucketsLimit caps the ingress bucket map; beyond it the least recently seen bucket is evicted.
	ingressBucketsLimit = 8192
	// ingressBucketTTL drops idle buckets older than this on every admission.
	ingressBucketTTL = 5 * time.Minute
)

// IngressLimits are the effective per-minute page-open limits the root configuration supplies.
type IngressLimits struct {
	ipPerMin    int
	tokenPerMin int
}

// NewIngressLimits builds the effective ingress limit values (the root has already applied defaults).
func NewIngressLimits(ipPerMin, tokenPerMin int) IngressLimits {
	return IngressLimits{ipPerMin: ipPerMin, tokenPerMin: tokenPerMin}
}

// Ingress rate-limits public artifact opens without tripping on normal multi-file subresource bursts
// (JS/CSS/images/fonts).
type Ingress struct {
	mu      sync.Mutex
	buckets map[string]bucket
	active  int
}

// Enter admits one page open. remoteAddr is the request's remote address (grouped to its /64 source key
// internally); tokenHash is the page token hash when the request carries one. It returns a release function and
// whether the request is allowed.
func (a *Ingress) Enter(remoteAddr, tokenHash string, isHTML bool, limits IngressLimits, now time.Time) (func(), bool) {
	ipKey := SourceKey(remoteAddr)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.buckets == nil {
		a.buckets = map[string]bucket{}
	}
	for k, b := range a.buckets {
		if now.Sub(b.timeSeen) > ingressBucketTTL {
			delete(a.buckets, k)
		}
	}
	if a.active >= ingressMaxActive {
		return nil, false
	}
	prepare := func(key string, ratePerSec, burst float64) (bucket, bool) {
		b, ok := a.buckets[key]
		if !ok {
			b = bucket{credit: burst, at: now}
		}
		if elapsed := now.Sub(b.at); elapsed > 0 {
			b.credit = min(burst, b.credit+elapsed.Seconds()*ratePerSec)
		}
		b.at, b.timeSeen = now, now
		return b, ok
	}
	store := func(key string, b bucket, existed bool, keepKey string) {
		if !existed && len(a.buckets) >= ingressBucketsLimit {
			var oldest string
			var at time.Time
			for k, v := range a.buckets {
				if k == keepKey {
					continue
				}
				if oldest == "" || v.timeSeen.Before(at) {
					oldest, at = k, v.timeSeen
				}
			}
			if oldest != "" {
				delete(a.buckets, oldest)
			}
		}
		a.buckets[key] = b
	}

	if isHTML {
		ipKeyFull := "html:ip:" + ipKey
		ipRate := float64(limits.ipPerMin) / 60.0
		ipBurst := max(10.0, float64(limits.ipPerMin)/4.0)
		ipB, ipExisted := prepare(ipKeyFull, ipRate, ipBurst)
		if ipB.credit < 1 {
			store(ipKeyFull, ipB, ipExisted, "")
			return nil, false
		}
		if tokenHash != "" {
			tokKeyFull := "html:tok:" + tokenHash
			tokRate := float64(limits.tokenPerMin) / 60.0
			tokBurst := max(15.0, float64(limits.tokenPerMin)/4.0)
			tokB, tokExisted := prepare(tokKeyFull, tokRate, tokBurst)
			if tokB.credit < 1 {
				store(tokKeyFull, tokB, tokExisted, "")
				return nil, false
			}
			ipB.credit--
			tokB.credit--
			store(ipKeyFull, ipB, ipExisted, "")
			store(tokKeyFull, tokB, tokExisted, ipKeyFull)
		} else {
			ipB.credit--
			store(ipKeyFull, ipB, ipExisted, "")
		}
	} else {
		// Subresources do not consume the HTML page-open bucket; guard with a generous safety ceiling.
		assetKeyFull := "asset:ip:" + ipKey
		b, existed := prepare(assetKeyFull, 20.0, 200.0)
		if b.credit < 1 {
			store(assetKeyFull, b, existed, "")
			return nil, false
		}
		b.credit--
		store(assetKeyFull, b, existed, "")
	}

	a.active++
	return func() {
		a.mu.Lock()
		a.active--
		a.mu.Unlock()
	}, true
}

// Rate is one token-bucket rate: per-minute refill and initial burst.
type Rate struct {
	perMin float64
	burst  float64
}

// NewRate builds a rate limit.
func NewRate(perMin, burst float64) Rate { return Rate{perMin: perMin, burst: burst} }

// Burst reports the initial/maximum burst.
func (r Rate) Burst() float64 { return r.burst }

// The page storage limits (docs/server/web-publishing.md "Rate limits"), separate from page opens (Ingress).
var (
	RateAnonIP   = NewRate(60, 30)
	RateAnonPage = NewRate(300, 100)
	RateOwner    = NewRate(120, 40)
	RateAuthIP   = NewRate(20, 10)
	RatePreview  = NewRate(60, 20)
	// RateGuestAppend bounds appends per client address (IPv6 per /64) per page, on top of the limits above.
	RateGuestAppend = NewRate(10, 5)
)

// RateKey pairs a bucket key with its rate.
type RateKey struct {
	key  string
	rate Rate
}

// NewRateKey builds one rate-limited bucket key.
func NewRateKey(key string, rate Rate) RateKey { return RateKey{key: key, rate: rate} }

const (
	stateMaxActive    = 64
	stateBucketsLimit = 8192
)

// StateLimiter is the token-bucket limiter of the publishing origin's platform routes.
type StateLimiter struct {
	mu      sync.Mutex
	buckets map[string]bucket
	active  int
}

// Enter bounds concurrent platform requests; release when done.
func (l *StateLimiter) Enter() (func(), bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active >= stateMaxActive {
		return nil, false
	}
	l.active++
	return func() {
		l.mu.Lock()
		l.active--
		l.mu.Unlock()
	}, true
}

// Take spends one request from every bucket, or from none: it returns how long to wait when one is empty.
func (l *StateLimiter) Take(now time.Time, keys ...RateKey) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = map[string]bucket{}
	}
	if len(l.buckets) >= stateBucketsLimit {
		for k, b := range l.buckets {
			if now.Sub(b.timeSeen) > 5*time.Minute {
				delete(l.buckets, k)
			}
		}
	}
	next := make([]bucket, len(keys))
	for i, k := range keys {
		rate := k.rate.perMin / 60
		b, ok := l.buckets[k.key]
		if !ok {
			b = bucket{credit: k.rate.burst, at: now}
		}
		b.credit = min(k.rate.burst, b.credit+now.Sub(b.at).Seconds()*rate)
		b.at, b.timeSeen = now, now
		if b.credit < 1 {
			l.buckets[k.key] = b
			return time.Duration(math.Ceil((1-b.credit)/rate)) * time.Second, false
		}
		b.credit--
		next[i] = b
	}
	if len(l.buckets)+len(keys) > stateBucketsLimit {
		for k := range l.buckets { // still full of live buckets: start over rather than grow without bound
			delete(l.buckets, k)
			if len(l.buckets)+len(keys) <= stateBucketsLimit {
				break
			}
		}
	}
	for i, k := range keys {
		l.buckets[k.key] = next[i]
	}
	return 0, true
}
