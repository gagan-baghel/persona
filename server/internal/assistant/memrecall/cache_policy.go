package memrecall

import (
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

// cacheCommitGuardEnabled opts into rejecting reads whose generation or
// invalidation token changed before commit. Both gates are required; unset or
// non-"1" values preserve the original BatchCache behavior.
func cacheCommitGuardEnabled() bool {
	return memorycontrols.ParseLegacyEnv(os.Getenv).CacheGuard()
}

const (
	// CacheFresh is how long a healthy memory-extension batch is reused before a
	// background refresh runs.
	CacheFresh = time.Minute
	// CacheRetryBase is the initial retry interval after a failed memory-extension read.
	CacheRetryBase = 10 * time.Second
	// CacheRetryMax caps the exponential retry backoff (10s -> 20s -> 30s).
	CacheRetryMax = 30 * time.Second
	// CacheStaleMax is the longest a previous good batch is served stale while refresh
	// reads continue to fail on the same generation.
	CacheStaleMax = 15 * time.Minute
)

// RetryBackoff returns the bounded exponential retry interval for consecutive failures:
// 1st failure -> 10s, 2nd -> 20s, 3rd and beyond -> 30s.
func RetryBackoff(failures int) time.Duration {
	switch {
	case failures <= 1:
		return CacheRetryBase
	case failures == 2:
		return 2 * CacheRetryBase
	default:
		return CacheRetryMax
	}
}

// CacheRefreshWindow returns the refresh interval for the current cache state:
// CacheFresh when healthy, or RetryBackoff(failures) after a failed read.
func CacheRefreshWindow(failed bool, failures int) time.Duration {
	if !failed {
		return CacheFresh
	}
	return RetryBackoff(failures)
}

// CacheShouldKeepStale reports whether a failed read on generation gen should keep the
// existing non-empty good batch instead of overwriting it with an empty/partial batch.
func CacheShouldKeepStale(sameGen, hasPrevBatch bool, goodAt, now time.Time) bool {
	return sameGen && hasPrevBatch && !goodAt.IsZero() && now.Sub(goodAt) <= CacheStaleMax
}

// CacheStaleExpired reports whether a retained batch during ongoing failures has exceeded
// CacheStaleMax since goodAt and must be cleared to avoid unbounded staleness.
func CacheStaleExpired(failed bool, goodAt, now time.Time) bool {
	return failed && !goodAt.IsZero() && now.Sub(goodAt) > CacheStaleMax
}
