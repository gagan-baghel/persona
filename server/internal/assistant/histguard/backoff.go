package histguard

import "time"

const (
	// OpenScanBaseBackoff is the initial cooldown once a key remains unsettled across
	// consecutive scans with an unchanged snapshot signature.
	OpenScanBaseBackoff = 30 * time.Second
	// OpenScanMaxBackoff caps the exponential cooldown for persistently unsettled snapshots.
	OpenScanMaxBackoff = 5 * time.Minute

	openBackoffPruneLimit = 1024
)

type openBackoffEntry[S comparable] struct {
	sig       S
	count     int
	nextAt    time.Time
	updatedAt time.Time
}

// OpenBackoff rate-limits repeated scans of an unsettled state whose snapshot signature S has not
// changed. One immediate retry is permitted (to catch a single-tick flush race); subsequent
// unchanged observations back off exponentially from OpenScanBaseBackoff to OpenScanMaxBackoff.
// Any signature change resets the backoff immediately. Callers synchronize access externally.
type OpenBackoff[S comparable] struct {
	entries map[string]openBackoffEntry[S]
}

// Allow reports whether a scan for (key, sig) may proceed at now.
func (b *OpenBackoff[S]) Allow(key string, sig S, now time.Time) bool {
	if b.entries == nil {
		return true
	}
	e, ok := b.entries[key]
	return !ok || e.sig != sig || !now.Before(e.nextAt)
}

// Note records that a scan for (key, sig) completed without settling. It returns true when
// backoff is now active for that unchanged signature.
func (b *OpenBackoff[S]) Note(key string, sig S, now time.Time) bool {
	if b.entries == nil {
		b.entries = map[string]openBackoffEntry[S]{}
	}
	if len(b.entries) > openBackoffPruneLimit {
		for k, e := range b.entries {
			if k == key {
				continue
			}
			expiredBackoff := !e.nextAt.IsZero() && !now.Before(e.nextAt)
			staleSingle := e.nextAt.IsZero() && !e.updatedAt.IsZero() && now.Sub(e.updatedAt) > OpenScanMaxBackoff
			if expiredBackoff || staleSingle {
				delete(b.entries, k)
			}
		}
	}
	e := b.entries[key]
	if e.sig == sig {
		e.count++
	} else {
		e = openBackoffEntry[S]{sig: sig, count: 1}
	}
	e.updatedAt = now
	backedOff := false
	if e.count >= 2 {
		delay := min(OpenScanBaseBackoff<<min(e.count-2, 4), OpenScanMaxBackoff)
		e.nextAt = now.Add(delay)
		backedOff = true
	}
	b.entries[key] = e
	return backedOff
}

// Clear removes any recorded backoff state for key (for example once its revision settles).
func (b *OpenBackoff[S]) Clear(key string) {
	delete(b.entries, key)
}
