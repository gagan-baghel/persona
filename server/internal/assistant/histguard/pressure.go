package histguard

import (
	"sync"
	"time"
)

const (
	// strikes durable reads running out of their bound within window put the database under pressure.
	strikes = 3
	window  = time.Minute
	// firstHold is how long the first hold lasts; each hold that starts within maxHold of the previous one's end lasts
	// twice as long as that one, up to maxHold.
	firstHold = 30 * time.Second
	maxHold   = 5 * time.Minute
)

// Pressure tells the background history work whether to leave the database alone: while durable reads keep timing
// out, a background store or sweep would only add writes to a database already too slow for its readers, and hold a
// page in memory while it waits. The zero Pressure is ready to use; the caller passes the time, so tests choose it.
type Pressure struct {
	mu     sync.Mutex
	recent []time.Time   // the timeouts within window, oldest first
	until  time.Time     // the end of the current or last hold; zero: none yet
	hold   time.Duration // the current or last hold's length
}

// Failed records a durable read that ran out of its bound at now. It returns the length of the hold it starts, 0
// when it starts none (too few timeouts yet, or a hold already runs).
func (p *Pressure) Failed(now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	keep := p.recent[:0]
	for _, at := range p.recent {
		if now.Sub(at) < window {
			keep = append(keep, at)
		}
	}
	p.recent = append(keep, now)
	if len(p.recent) < strikes || now.Before(p.until) {
		return 0
	}
	switch {
	case p.hold == 0 || now.Sub(p.until) > maxHold:
		p.hold = firstHold
	default:
		p.hold = min(2*p.hold, maxHold)
	}
	p.until, p.recent = now.Add(p.hold), p.recent[:0]
	return p.hold
}

// Holding says whether background history work waits at now.
func (p *Pressure) Holding(now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return now.Before(p.until)
}
