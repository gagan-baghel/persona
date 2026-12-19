package recordingwire

import (
	"maps"
	"sync"
	"time"
)

// Knobs are the recording module's time overrides and attending feeder clock, supplied by the composition root at
// construction instead of being asked through the module's Host. The core builds one from assistant.Options and
// injects the same pointer; its tests change it while the module runs (the former Host.Timings / Host.FeedClock
// answers), so every read and write is locked. A nil *Knobs, like a zero one, means the defaults: the module's
// built-in timings, time.Now and time.AfterFunc.
type Knobs struct {
	mu      sync.Mutex
	timings map[string]time.Duration
	lists   map[string][]time.Duration
	now     func() time.Time
	after   func(time.Duration, func()) func() bool
}

// NewKnobs returns Knobs seeded with the core's overrides. Nil maps and functions leave the module's defaults; the
// maps are copied, so later changes to the caller's maps do not reach the module.
func NewKnobs(timings map[string]time.Duration, lists map[string][]time.Duration,
	now func() time.Time, after func(time.Duration, func()) func() bool) *Knobs {
	return &Knobs{timings: maps.Clone(timings), lists: maps.Clone(lists), now: now, after: after}
}

// Timings returns clones of the one-duration and list overrides by name (the module's timings.go). Nil maps mean none.
func (k *Knobs) Timings() (map[string]time.Duration, map[string][]time.Duration) {
	if k == nil {
		return nil, nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return maps.Clone(k.timings), maps.Clone(k.lists)
}

// FeedClock returns the overridden clock and timer (nil functions: the real time.Now and time.AfterFunc).
func (k *Knobs) FeedClock() (now func() time.Time, after func(time.Duration, func()) func() bool) {
	if k == nil {
		return nil, nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.now, k.after
}

// MergeTimings adds one and lists over the current overrides by name.
func (k *Knobs) MergeTimings(one map[string]time.Duration, lists map[string][]time.Duration) {
	if k == nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.timings == nil {
		k.timings = map[string]time.Duration{}
	}
	if k.lists == nil {
		k.lists = map[string][]time.Duration{}
	}
	maps.Copy(k.timings, one)
	maps.Copy(k.lists, lists)
}

// SetNow overrides the clock the attending feeder reads (nil restores time.Now).
func (k *Knobs) SetNow(now func() time.Time) {
	if k == nil {
		return
	}
	k.mu.Lock()
	k.now = now
	k.mu.Unlock()
}

// SetAfter overrides the timer the attending feeder schedules with (nil restores time.AfterFunc).
func (k *Knobs) SetAfter(after func(time.Duration, func()) func() bool) {
	if k == nil {
		return
	}
	k.mu.Lock()
	k.after = after
	k.mu.Unlock()
}

// Timing returns the one-duration override for name (0 when unset; tests read what they set).
func (k *Knobs) Timing(name string) time.Duration {
	if k == nil {
		return 0
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.timings[name]
}
