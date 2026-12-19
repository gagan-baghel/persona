package relaypriority

import (
	"context"
	"time"
)

// IdleBackoff scales a polling delay exponentially while a loop finds no work
// and resets immediately to min when work arrives or an explicit wake fires.
type IdleBackoff struct {
	min, max, cur time.Duration
}

// NewIdleBackoff creates a backoff starting at min and capped at max.
func NewIdleBackoff(min, max time.Duration) IdleBackoff {
	if max < min {
		max = min
	}
	return IdleBackoff{min: min, max: max, cur: min}
}

// Next returns the delay after a pass that found work when active is true.
func (b *IdleBackoff) Next(active bool) time.Duration {
	if active || b.cur <= 0 {
		b.cur = b.min
		return b.cur
	}
	next := b.cur * 2
	if next > b.max || next <= 0 {
		next = b.max
	}
	b.cur = next
	return b.cur
}

// Reset restores the minimum delay after an explicit wake signal.
func (b *IdleBackoff) Reset() time.Duration {
	b.cur = b.min
	return b.cur
}

// Wait blocks for the current delay or until wake or ctx cancellation fires.
// A wake signal resets the delay to min and returns true; ctx cancellation returns false.
func (b *IdleBackoff) Wait(ctx context.Context, wake <-chan struct{}) bool {
	d := b.cur
	if d <= 0 {
		d = b.min
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	case <-wake:
		b.Reset()
		return true
	}
}
