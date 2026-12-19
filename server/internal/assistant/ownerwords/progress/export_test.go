package progress

import (
	"context"
	"time"
)

// Running says the progress's loop runs: for tests, which must not ask for a run to find out.
func Running(p *Progress) bool { return p.loop.Load() != nil }

// Quiet makes the run under way look quiet for d and lets the loop's check end it, as its ticker would.
func Quiet(p *Progress, d time.Duration) {
	p.mu.Lock()
	r := p.run
	p.mu.Unlock()
	if r == nil {
		return
	}
	r.mu.Lock()
	r.last = time.Now().Add(-d)
	r.mu.Unlock()
	p.lapse(context.Background())
}

// Settle returns once the loop has handled every run asked for before it (a test's way to know nothing is pending).
func Settle(p *Progress) {
	b := make(chan struct{})
	p.loop.Load().kicks <- kick{barrier: b}
	<-b
}

// Refresh is the loop's tick keeping the card current (refresh), as its ticker would.
func Refresh(p *Progress) { p.refresh(context.Background()) }

// SortQuiet makes the sort under way look quiet for d and lets the loop's check end it, as its ticker would.
func SortQuiet(p *Progress, d time.Duration) {
	ctx := context.Background()
	p.updateState(ctx, func(s *state) {
		if s.Sort != nil {
			s.Sort.Last = s.Sort.Last.Add(-d)
		}
	})
	p.sortLapse(ctx)
}
