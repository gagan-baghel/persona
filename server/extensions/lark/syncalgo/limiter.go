// Package syncalgo computes Lark sync quotas, queue order, progress and
// document representations. The caller owns the clock, waits, I/O and cursors.
//
//persona:layer library
package syncalgo

import "time"

// API families: each has its own token bucket, as the platform limits each API on its own.
const (
	FamIM            = "im"
	FamSearch        = "search"
	FamDrive         = "drive"
	FamDriveDownload = "drive_download"
	FamDocx          = "docx"
	FamSheets        = "sheets"
	FamBitable       = "bitable"
	FamWiki          = "wiki"
	FamMinutes       = "minutes"
	FamDocSearch     = "doc_search"     // search/v2/doc_wiki/search: 100 a minute per user
	FamMinuteSearch  = "minutes_search" // minutes/v1/minutes/search
)

// FamilyRates returns the requests per second a binding makes to each family: about half of what the platform documents
// for a user token (most read APIs allow 10 to 20 a second per app and user; drive file downloads allow 5; message
// search far less), since every binding of one app shares the app's quota and the owner's other tools (lark-cli, the
// gateway) use it too.
func FamilyRates() map[string]float64 {
	return map[string]float64{
		FamIM:            5,
		FamSearch:        1,
		FamDrive:         5,
		FamDriveDownload: 2,
		FamDocx:          5,
		FamSheets:        5,
		FamBitable:       5,
		FamWiki:          5,
		FamMinutes:       2,
		FamDocSearch:     0.8,
		FamMinuteSearch:  1,
	}
}

// Backoff on a rate limit or a passing failure.
const (
	MaxLimitedRetries   = 4 // a 429 is waited out at most this many times before the resource gives up
	MaxTransientRetries = 2 // a 5xx or a broken connection
	backoffBase         = time.Second
	backoffMax          = 60 * time.Second
)

// Bucket holds up to one second of requests (rate tokens), refilled continuously.
type Bucket struct {
	rate   float64
	tokens float64
	last   time.Time
}

// Reserve charges one request at now. The first reservation fixes the rate.
// A negative balance includes earlier requests still waiting for their turn.
func (b *Bucket) Reserve(now time.Time, rate float64) time.Duration {
	if b.rate == 0 {
		if rate <= 0 {
			rate = 1
		}
		*b = Bucket{rate: rate, tokens: rate, last: now}
	}
	if el := now.Sub(b.last).Seconds(); el > 0 {
		b.tokens = min(b.rate, b.tokens+el*b.rate)
		b.last = now
	}
	b.tokens--
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens / b.rate * float64(time.Second))
}

// Backoff is the wait before retry number n (0 first): the wait the platform named (Retry-After or
// x-ogw-ratelimit-reset) when it named one, else 1 s, 2 s, 4 s… plus jitter; never above a minute.
func Backoff(n int, named time.Duration, jitter func(time.Duration) time.Duration) time.Duration {
	if named > 0 {
		return min(named, backoffMax)
	}
	d := backoffBase << min(n, 6)
	d = min(d, backoffMax)
	return min(d+jitter(d/4), backoffMax)
}
