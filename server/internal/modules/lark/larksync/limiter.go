package larksync

import (
	"context"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/syncalgo"
)

const (
	famIM               = syncalgo.FamIM
	famSearch           = syncalgo.FamSearch
	famDrive            = syncalgo.FamDrive
	famDriveDownload    = syncalgo.FamDriveDownload
	famDocx             = syncalgo.FamDocx
	famSheets           = syncalgo.FamSheets
	famBitable          = syncalgo.FamBitable
	famWiki             = syncalgo.FamWiki
	famMinutes          = syncalgo.FamMinutes
	famDocSearch        = syncalgo.FamDocSearch
	famMinuteSearch     = syncalgo.FamMinuteSearch
	maxLimitedRetries   = syncalgo.MaxLimitedRetries
	maxTransientRetries = syncalgo.MaxTransientRetries
)

var familyRates = syncalgo.FamilyRates()

// limiter is a binding's token buckets, one per API family, on an injectable clock. A request reserves its token at
// once and then waits out the debt, so a clock that does not move (tests) can never spin the wait.
type limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	rates   map[string]float64 // requests per second by family (familyRates; tests raise them)
	buckets map[string]*syncalgo.Bucket
}

// unthrottledEnv set to "1" lifts every family's rate, so that no request waits for the limiter. It is for the
// extension manager's tests (their TestMain sets it): they run this module's real sync through the manager's routes
// against a fake open platform, which has no quota, and they are about what the sync reads, not its pace. The
// limiter's own tests here set the rates they need. A hub never sets it.
const unthrottledEnv = "PERSONA_TEST_LARKSYNC_UNTHROTTLED"

func newLimiter(now func() time.Time) *limiter {
	rates := familyRates
	if os.Getenv(unthrottledEnv) == "1" {
		rates = map[string]float64{}
		for fam := range familyRates {
			rates[fam] = 1e6
		}
	}
	return &limiter{now: now, rates: rates, buckets: map[string]*syncalgo.Bucket{}}
}

// reserve takes one token from family's bucket and returns how long to wait before the request may go.
func (l *limiter) reserve(family string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	b := l.buckets[family]
	if b == nil {
		b = &syncalgo.Bucket{}
		l.buckets[family] = b
	}
	return b.Reserve(now, l.rates[family])
}

// wait reserves a token of family and sleeps out the wait, ending early with ctx's error.
func (l *limiter) wait(ctx context.Context, family string, sleep func(context.Context, time.Duration) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d := l.reserve(family); d > 0 {
		return sleep(ctx, d)
	}
	return nil
}

func (s *Syncer) backoff(n int, named time.Duration) time.Duration {
	return syncalgo.Backoff(n, named, s.jitter)
}

// sleepCtx waits d or until ctx ends.
func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// randJitter is a random duration in [0, d).
func randJitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d)))
}
