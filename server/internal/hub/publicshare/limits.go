package publicshare

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

type Access struct {
	unlockLimit limiter
	writeLimit  limiter
	saltOnce    sync.Once
	salt        string
}

type bucket struct {
	credit   float64
	at, seen time.Time
}

type limiter struct {
	mu      sync.Mutex
	buckets map[string]bucket
}

func (l *limiter) allow(key string, rate, burst float64, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = map[string]bucket{}
	}
	for k, b := range l.buckets {
		if now.Sub(b.seen) > 10*time.Minute {
			delete(l.buckets, k)
		}
	}
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= 4096 {
			oldest, at := "", now
			for k, v := range l.buckets {
				if !v.seen.After(at) {
					oldest, at = k, v.seen
				}
			}
			delete(l.buckets, oldest)
		}
		b = bucket{credit: burst, at: now}
	}
	b.credit = min(burst, b.credit+now.Sub(b.at).Seconds()*rate)
	b.at, b.seen = now, now
	if b.credit < 1 {
		l.buckets[key] = b
		return false
	}
	b.credit--
	l.buckets[key] = b
	return true
}

func (access *Access) ipSalt(hubID func() string) string {
	access.saltOnce.Do(func() {
		if id := hubID(); id != "" {
			access.salt = id
			return
		}
		var b [16]byte
		_, _ = rand.Read(b[:])
		access.salt = hex.EncodeToString(b[:])
	})
	return access.salt
}

func (access *Access) IPHash(sourceKey string, hubID func() string) string {
	sum := sha256.Sum256([]byte("persona-review-ip/v1:" + access.ipSalt(hubID) + ":" + sourceKey))
	return hex.EncodeToString(sum[:])
}
