package codexask

import (
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestRapidHoldBookSuspendResume models phone-answer holds: a held card is
// suppressed until its deadline, survives an equal-clock look, and is swept
// only strictly after the deadline; session-prefix clearing releases exactly
// that session's approval cards.
func TestRapidHoldBookSuspendResume(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		book := &HoldBook{}
		base := time.Unix(1_700_000_000, 0).UTC()
		ttl := time.Duration(rapid.IntRange(1, 10).Draw(t, "ttl-s")) * time.Second

		sessions := []string{"s1", "s2"}
		ids := []string{"cxa_1", "cxa_2", "cxq_3"}
		deadline := map[string]time.Time{}
		owner := map[string]string{}

		now := base
		for step := 0; step < rapid.IntRange(1, 200).Draw(t, "steps"); step++ {
			now = now.Add(time.Duration(rapid.IntRange(0, 500).Draw(t, "ms")) * time.Millisecond)
			switch rapid.IntRange(0, 3).Draw(t, "op") {
			case 0: // Hold a card.
				id := rapid.SampledFrom(ids).Draw(t, "id")
				session := rapid.SampledFrom(sessions).Draw(t, "session")
				book.Hold(session, id, now, ttl)
				deadline[id] = now.Add(ttl)
				owner[id] = session
			case 1: // Active must match the deadline rule (Before, not BeforeEqual).
				for _, id := range ids {
					want := now.Before(deadline[id])
					if got := book.Active(id, now); got != want {
						t.Fatalf("Active(%s) at %v = %v, want %v (deadline %v)", id, now, got, want, deadline[id])
					}
				}
			case 2: // Sweep strictly after deadlines.
				book.Sweep(now)
				for id, until := range deadline {
					if now.After(until) {
						if book.Active(id, now) {
							t.Fatalf("swept hold %s still active after %v", id, until)
						}
						if book.Session(id) != "" {
							t.Fatalf("swept hold %s still reports session %q", id, book.Session(id))
						}
						delete(deadline, id)
						delete(owner, id)
					}
				}
			case 3: // ClearSessionPrefix for the approval prefix.
				session := rapid.SampledFrom(sessions).Draw(t, "clear-session")
				book.ClearSessionPrefix(session, "cxa_")
				for id, s := range owner {
					if s == session && len(id) >= 4 && id[:4] == "cxa_" {
						if book.Active(id, now) {
							t.Fatalf("ClearSessionPrefix did not release %s", id)
						}
						delete(deadline, id)
						delete(owner, id)
					}
				}
			}
		}
	})
}

// TestRapidDismissBookTouchSweep models the hand-back lifecycle with a map the
// node owns directly. Touch refreshes only known cards; sweep uses strict
// greater-than TTL; prefix clearing is session scoped.
func TestRapidDismissBookTouchSweep(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := map[string]DismissedCard{}
		base := time.Unix(1_700_000_000, 0).UTC()
		ttl := time.Duration(rapid.IntRange(1, 8).Draw(t, "ttl-s")) * time.Second
		ids := []string{"cxa_a", "cxa_b", "cxq_c"}
		sessions := []string{"s1", "s2"}
		seen := map[string]time.Time{}

		now := base
		for step := 0; step < rapid.IntRange(1, 200).Draw(t, "steps"); step++ {
			now = now.Add(time.Duration(rapid.IntRange(0, 400).Draw(t, "ms")) * time.Millisecond)
			switch rapid.IntRange(0, 4).Draw(t, "op") {
			case 0:
				id := rapid.SampledFrom(ids).Draw(t, "id")
				session := rapid.SampledFrom(sessions).Draw(t, "session")
				Dismiss(m, session, id, now)
				seen[id] = now
			case 1:
				id := rapid.SampledFrom(ids).Draw(t, "id")
				TouchDismissed(m, id, now)
				if _, ok := m[id]; ok {
					seen[id] = now
				}
			case 2:
				SweepDismissed(m, now, ttl)
				for id, at := range seen {
					if now.Sub(at) > ttl {
						if _, ok := m[id]; ok {
							t.Fatalf("dismissed %s not swept after %v > %v", id, now.Sub(at), ttl)
						}
						delete(seen, id)
					}
				}
			case 3:
				session := rapid.SampledFrom(sessions).Draw(t, "session")
				ClearDismissedPrefix(m, session, "cxa_")
				for id, d := range m {
					if d.Session() == session && len(id) >= 4 && id[:4] == "cxa_" {
						t.Fatalf("ClearDismissedPrefix left %s", id)
					}
				}
			case 4:
				// The map and the model stay in sync for every surviving entry.
				for id, d := range m {
					if d.Seen() != seen[id] {
						t.Fatalf("dismissed %s seen %v want %v", id, d.Seen(), seen[id])
					}
				}
			}
		}
	})
}

// TestHoldBookConcurrentBarrier exercises the lock-serialized book the way the
// node adapter uses it. Goroutines wait on a start barrier and report through a
// done channel; there is no sleep, so the race detector gives a deterministic
// answer about map safety under concurrent hold/active/sweep.
func TestHoldBookConcurrentBarrier(t *testing.T) {
	book := &HoldBook{}
	var mu sync.Mutex
	const writers = 8
	start := make(chan struct{})
	done := make(chan struct{})
	for w := 0; w < writers; w++ {
		go func(w int) {
			<-start
			now := time.Unix(1_700_000_000, int64(w)).UTC()
			for i := 0; i < 200; i++ {
				id := "card-" + string(rune('a'+w%26)) + "-" + time.Duration(i).String()
				mu.Lock()
				book.Hold("s", id, now, time.Minute)
				_ = book.Active(id, now.Add(time.Second))
				if i%7 == 0 {
					book.Sweep(now.Add(2 * time.Minute))
				}
				mu.Unlock()
			}
			done <- struct{}{}
		}(w)
	}
	close(start)
	for w := 0; w < writers; w++ {
		<-done
	}
}
