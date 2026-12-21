package models

import (
	"sync"
	"testing"
	"time"
)

// At cooldown expiry, many concurrent Acquire calls must admit exactly one half-open probe and
// route every other caller to fallback while that probe is in flight. Acquire performs the
// state transition under the book lock, so the single-probe invariant is serialized here.
func TestTerminalCooldownConcurrentAcquireAdmitsOneProbe(t *testing.T) {
	now := time.Date(2026, 12, 15, 3, 0, 0, 0, time.UTC)
	book := terminalCooldownBook{Now: func() time.Time { return now }, Cooldown: time.Minute}
	key := terminalCooldownKey{Provider: "launcher.cdmock", Model: "codex/gpt-6.1-sol"}
	book.Trip(key)
	now = now.Add(time.Minute + time.Second) // term elapsed

	const n = 32
	var wg sync.WaitGroup
	start := make(chan struct{})
	var mu sync.Mutex
	decisions := map[int]int{}
	var tokens []uint64
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			d, tok := book.Acquire(key)
			mu.Lock()
			decisions[d]++
			if d == PurposeRouteProbe {
				tokens = append(tokens, tok)
			}
			mu.Unlock()
		}()
	}
	close(start)
	wg.Wait()

	if decisions[PurposeRouteProbe] != 1 {
		t.Fatalf("probe decisions = %d, want exactly 1; full=%v", decisions[PurposeRouteProbe], decisions)
	}
	if decisions[purposeRouteFallback] != n-1 {
		t.Fatalf("fallback decisions = %d, want %d; full=%v", decisions[purposeRouteFallback], n-1, decisions)
	}
	if len(tokens) != 1 || tokens[0] == 0 {
		t.Fatalf("probe tokens = %v, want one nonzero token", tokens)
	}

	// While the probe is still in flight, CooldownError must stay non-nil so the resolve path
	// fails/fallbacks instead of sending a second request.
	if err := book.CooldownError(key); err == nil {
		t.Fatal("CooldownError must be non-nil while the single probe is in flight")
	}
}
