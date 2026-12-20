package codexask

import (
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestRapidAskOccurrenceLifecycle models the timestamp-less occurrence state
// machine. It drives scans with a clock that may stay frozen or run backwards
// and checks the independent invariants: an open occurrence keeps its first
// time, a reopened one is strictly later, times never decrease, timestamped
// asks create no state, and sessions are independent.
func TestRapidAskOccurrenceLifecycle(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		book := &AskOccurrenceBook{}
		base := time.Unix(1_700_000_000, 0).UTC()

		sessions := []string{"s1", "s2"}
		calls := []string{"c1", "c2", "c3"}
		// Each call has a stable kind for the whole check.
		timestamped := map[string]bool{}
		for _, c := range calls {
			timestamped[c] = rapid.Bool().Draw(t, "kind-"+c)
		}

		wasOpen := map[string]map[string]bool{}
		lastAt := map[string]map[string]time.Time{}
		for _, s := range sessions {
			wasOpen[s] = map[string]bool{}
			lastAt[s] = map[string]time.Time{}
		}

		clock := base
		for step := 0; step < rapid.IntRange(1, 200).Draw(t, "steps"); step++ {
			// The clock advances, freezes, or moves backwards by whole ms.
			switch rapid.IntRange(0, 2).Draw(t, "clock") {
			case 0:
				clock = clock.Add(time.Duration(rapid.IntRange(1, 1000).Draw(t, "ms")) * time.Millisecond)
			case 1:
				// frozen
			default:
				clock = clock.Add(-time.Duration(rapid.IntRange(1, 1000).Draw(t, "ms")) * time.Millisecond)
			}
			now := clock

			for _, s := range sessions {
				var stamps []AskStamp
				current := map[string]bool{}
				for _, c := range calls {
					open := wasOpen[s][c]
					if rapid.Bool().Draw(t, "toggle-"+s+"-"+c) {
						open = !open
					}
					if !open {
						continue
					}
					current[c] = true
					if timestamped[c] {
						stamps = append(stamps, NewAskStamp(c, now))
					} else {
						stamps = append(stamps, NewAskStamp(c, time.Time{}))
					}
				}
				results := book.Stamp(s, stamps, now)
				if len(results) != len(stamps) {
					t.Fatalf("results length %d != stamps %d", len(results), len(stamps))
				}
				for i, st := range stamps {
					res := results[i]
					if res.Call() != st.Call() {
						t.Fatalf("result call %q != stamp %q", res.Call(), st.Call())
					}
					if timestamped[st.Call()] {
						if res.Synthetic() {
							t.Fatalf("timestamped call %s reported synthetic", st.Call())
						}
						continue
					}
					if !res.Synthetic() {
						t.Fatalf("synthetic call %s not marked", st.Call())
					}
					prev, had := lastAt[s][st.Call()]
					switch {
					case had && wasOpen[s][st.Call()]:
						// Still open across scans: the first time is stable.
						if !res.At().Equal(prev) {
							t.Fatalf("open occurrence %s/%s moved %v -> %v", s, st.Call(), prev, res.At())
						}
					case had:
						// Reopened after a disappearance: strictly newer.
						if !res.At().After(prev) {
							t.Fatalf("reopened occurrence %s/%s %v not after %v", s, st.Call(), res.At(), prev)
						}
					}
					lastAt[s][st.Call()] = res.At()
				}
				for _, c := range calls {
					wasOpen[s][c] = current[c]
				}
			}

			if book.Len() > len(sessions)*len(calls) {
				t.Fatalf("book grew beyond the known keys: %d", book.Len())
			}
		}
	})
}

// TestRapidAskOccurrenceCloseReopenStrictlyNewer is the focused invariant the
// mutation probe targets: a disappeared and reopened timestamp-less question
// must receive a time strictly newer than its previous occurrence even when
// the clock is frozen, and the nanosecond bump must survive repeated reopen.
func TestRapidAskOccurrenceCloseReopenStrictlyNewer(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		book := &AskOccurrenceBook{}
		now := time.Unix(1_700_000_000, 0).UTC()
		const session, call = "s", "c"

		first := book.Stamp(session, []AskStamp{NewAskStamp(call, time.Time{})}, now)
		if !first[0].Synthetic() || first[0].At() != now {
			t.Fatalf("first stamp = %+v, want synthetic at %v", first[0], now)
		}
		again := book.Stamp(session, []AskStamp{NewAskStamp(call, time.Time{})}, now)
		if again[0].At() != now {
			t.Fatalf("open occurrence moved %v -> %v", now, again[0].At())
		}
		book.Stamp(session, nil, now)
		reopen := book.Stamp(session, []AskStamp{NewAskStamp(call, time.Time{})}, now)
		if !reopen[0].At().After(now) {
			t.Fatalf("reopen at frozen clock = %v, want after %v", reopen[0].At(), now)
		}
		book.Stamp(session, nil, now)
		reopen2 := book.Stamp(session, []AskStamp{NewAskStamp(call, time.Time{})}, now)
		if !reopen2[0].At().After(reopen[0].At()) {
			t.Fatalf("second reopen %v not after %v", reopen2[0].At(), reopen[0].At())
		}
	})
}

// TestRapidAskOccurrenceSweepSessions checks session eviction.
func TestRapidAskOccurrenceSweepSessions(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		book := &AskOccurrenceBook{}
		now := time.Unix(1_700_000_000, 0).UTC()
		alive := map[string]bool{}
		want := 0
		for _, s := range []string{"a", "b", "c"} {
			book.Stamp(s, []AskStamp{NewAskStamp("x", time.Time{})}, now)
			alive[s] = rapid.Bool().Draw(t, "alive-"+s)
			if alive[s] {
				want++
			}
		}
		book.SweepSessions(alive)
		if got := book.Len(); got != want {
			t.Fatalf("Len after sweep = %d, want %d", got, want)
		}
	})
}
