package hub

import (
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/hub/artifactrules"
	"github.com/nwverse/persona/server/internal/shareproof"
)

// This file keeps the sharing runtime primitives that are shared with the public
// review surface (review_shares.go) and asserted by the package-hub white-box
// tests. SHARE-1 (#34788) moved the sharing orchestration into hub/publicshare;
// the moved handlers reach these instances through the publicshare.Host port.

// shareManagementSlots bounds concurrent owner-admitted management relays.
var shareManagementSlots = make(chan struct{}, 2)

type shareBucket struct {
	credit       float64
	at, timeSeen time.Time
}

type shareIngress struct {
	mu      sync.Mutex
	buckets map[string]shareBucket
	active  int
}

func (s *shareIngress) enter(ip, token string, now time.Time) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.buckets == nil {
		s.buckets = map[string]shareBucket{}
	}
	for k, b := range s.buckets {
		if now.Sub(b.timeSeen) > 5*time.Minute {
			delete(s.buckets, k)
		}
	}
	if s.active >= 32 {
		return nil, false
	}
	consume := func(key string, rate, burst float64) bool {
		b, ok := s.buckets[key]
		if !ok {
			// A full table evicts its least recently seen bucket instead of
			// refusing everyone, so a flood of new sources cannot lock readers out.
			if len(s.buckets) >= 4096 {
				oldest, at := "", now
				for k, v := range s.buckets {
					if !v.timeSeen.After(at) {
						oldest, at = k, v.timeSeen
					}
				}
				delete(s.buckets, oldest)
			}
			b = shareBucket{credit: burst, at: now}
		}
		b.credit = min(burst, b.credit+now.Sub(b.at).Seconds()*rate)
		b.at, b.timeSeen = now, now
		if b.credit < 1 {
			s.buckets[key] = b
			return false
		}
		b.credit--
		s.buckets[key] = b
		return true
	}
	if !consume("ip:"+ip, 1, 20) || (token != "" && !consume("token:"+token, 2, 30)) {
		return nil, false
	}
	s.active++
	return func() { s.mu.Lock(); s.active--; s.mu.Unlock() }, true
}

// shareSourceKey groups an IPv6 source by its /64, the unit one subscriber
// usually controls, so rotating addresses inside it buys no extra budget. The
// canonical pure implementation lives with the artifact limiters; this root
// forwarder keeps the sharing and review call sites unchanged.
func shareSourceKey(remote string) string {
	return artifactrules.SourceKey(remote)
}

func (h *Hub) sharingPeer(r *http.Request, now time.Time) (string, bool) {
	if h.cfg != nil && h.cfg.Sharing != nil {
		if ip, ok := shareproof.Verify(shareproof.DecodeKey(h.cfg.Sharing.IngressKey), r, now); ok {
			return net.JoinHostPort(ip.String(), "0"), true
		}
	}
	return r.RemoteAddr, false
}
