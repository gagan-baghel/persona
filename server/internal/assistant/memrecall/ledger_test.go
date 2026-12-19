package memrecall

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
)

type synthEntry struct {
	id   string
	text string
}

func normSynthLine(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// TestTurnRecallLedgerConcurrent8WayRace verifies ledger concurrency under -race:
// 8 concurrent decisions_query calls on the same session produce 0 duplicate IDs,
// preserve the unchanged 3,072 B per-call recall budget, and partition all entries cleanly.
func TestTurnRecallLedgerConcurrent8WayRace(t *testing.T) {
	const (
		recallBudget = 3072
		workers      = 8
	)
	pool := make([]synthEntry, 0, 24)
	for i := 1; i <= 24; i++ {
		pool = append(pool, synthEntry{
			id:   fmt.Sprintf("memory-extension:conc-%02d", i),
			text: fmt.Sprintf("proj-alpha release checklist item %02d (%s)", i, strings.Repeat("k", 240)),
		})
	}

	led := NewTurnRecallLedger(DefaultMaxSessions)
	if gen := led.BeginTurn("sess-race-8way", NewTurnDedup()); gen != 1 {
		t.Fatalf("BeginTurn gen = %d, want 1", gen)
	}

	results := make([][]synthEntry, workers)
	usedBytes := make([]int, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for w := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			left := recallBudget
			var picked []synthEntry
			active := led.SelectAndCommit("sess-race-8way", func(delivered func(string, string) bool, commit func(string, string)) {
				for _, e := range pool {
					norm := normSynthLine(e.text)
					if delivered(e.id, norm) || len(e.text) > left {
						continue
					}
					left -= len(e.text)
					commit(e.id, norm)
					picked = append(picked, e)
					if left == 0 {
						break
					}
				}
			})
			if !active {
				t.Errorf("worker %d: expected active turn ledger", idx)
			}
			results[idx] = picked
			usedBytes[idx] = recallBudget - left
		}(w)
	}
	close(start)
	wg.Wait()

	seen := map[string]int{}
	total := 0
	for w, picked := range results {
		if usedBytes[w] > recallBudget {
			t.Fatalf("worker %d: used %d bytes > %d", w, usedBytes[w], recallBudget)
		}
		for _, e := range picked {
			if prev, dup := seen[e.id]; dup {
				t.Fatalf("duplicate entry %q returned by workers %d and %d", e.id, prev, w)
			}
			seen[e.id] = w
			total++
		}
	}
	if total != len(pool) {
		t.Fatalf("total delivered = %d, want %d across %d concurrent workers", total, len(pool), workers)
	}
}

// TestTurnRecallLedgerLRUEviction1024 verifies the bounded 1,024-session LRU table.
func TestTurnRecallLedgerLRUEviction1024(t *testing.T) {
	t.Run("touch_via_BeginTurn", func(t *testing.T) {
		var led TurnRecallLedger // zero value defaults to 1,024 sessions
		for i := range DefaultMaxSessions {
			sess := fmt.Sprintf("sess-%04d", i)
			d := NewTurnDedup()
			d.Add("memory-extension:e1", "standing rule")
			if gen := led.BeginTurn(sess, d); gen != 1 {
				t.Fatalf("sess %s: gen = %d, want 1", sess, gen)
			}
		}
		if got := led.SessionCount(); got != DefaultMaxSessions {
			t.Fatalf("SessionCount = %d, want %d", got, DefaultMaxSessions)
		}

		// Touch sess-0000 so sess-0001 becomes the least recently used session.
		if gen := led.BeginTurn("sess-0000", nil); gen != 2 {
			t.Fatalf("sess-0000 gen = %d, want 2", gen)
		}

		// Inserting the 1,025th session evicts sess-0001 and keeps count at 1,024.
		if gen := led.BeginTurn("sess-1024", nil); gen != 1 {
			t.Fatalf("sess-1024 gen = %d, want 1", gen)
		}
		if got := led.SessionCount(); got != DefaultMaxSessions {
			t.Fatalf("SessionCount after evict = %d, want %d", got, DefaultMaxSessions)
		}
		if gen := led.SessionGen("sess-0001"); gen != 0 {
			t.Fatalf("evicted sess-0001 gen = %d, want 0", gen)
		}
		if gen := led.SessionGen("sess-0000"); gen != 2 {
			t.Fatalf("touched sess-0000 gen = %d, want 2", gen)
		}
		if gen := led.SessionGen("sess-1024"); gen != 1 {
			t.Fatalf("new sess-1024 gen = %d, want 1", gen)
		}
	})

	t.Run("touch_via_SelectAndCommit", func(t *testing.T) {
		led := NewTurnRecallLedger(3)
		led.BeginTurn("sess-a", nil)
		led.BeginTurn("sess-b", nil)
		led.BeginTurn("sess-c", nil)

		// Reading sess-a promotes it to most-recently-used so sess-b is evicted next.
		if !led.SelectAndCommit("sess-a", func(_ func(string, string) bool, _ func(string, string)) {}) {
			t.Fatal("expected sess-a to be active")
		}
		led.BeginTurn("sess-d", nil)

		if led.SessionCount() != 3 {
			t.Fatalf("SessionCount = %d, want 3", led.SessionCount())
		}
		if led.SessionGen("sess-b") != 0 {
			t.Fatalf("expected sess-b evicted, got gen %d", led.SessionGen("sess-b"))
		}
		if led.SessionGen("sess-a") != 1 || led.SessionGen("sess-c") != 1 || led.SessionGen("sess-d") != 1 {
			t.Fatalf("unexpected remaining gens: a=%d c=%d d=%d",
				led.SessionGen("sess-a"), led.SessionGen("sess-c"), led.SessionGen("sess-d"))
		}
	})
}

// TestTurnRecallLedgerCrossChannelTurnResetAndRestart verifies cross-channel seeding
// (standing, leader rulebook, entity, leader project), intra-call text dedup, session
// isolation, turn reset on next BeginTurn, and empty-ledger degradation after restart.
func TestTurnRecallLedgerCrossChannelAndRestart(t *testing.T) {
	pool := []synthEntry{
		{id: "memory-extension:e-stand", text: "Always run smoke verification before rollout"},
		{id: "memory-extension:e-rulebook-mirror", text: "Require two reviewers on schema migrations"},
		{id: "memory-extension:e-entity", text: "proj-alpha canary cluster runs in region-west"},
		{id: "memory-extension:e-leader-proj", text: "proj-alpha freezes releases on Friday"},
		{id: "memory-extension:e-recall-1", text: "Verify backup checksum before cutover"},
		{id: "memory-extension:e-recall-1-dup-text", text: "  verify   backup checksum before cutover "},
		{id: "memory-extension:e-recall-2", text: "Rotate API credentials quarterly"},
	}
	runRecall := func(led *TurnRecallLedger, session string) ([]string, bool) {
		var ids []string
		active := led.SelectAndCommit(session, func(delivered func(string, string) bool, commit func(string, string)) {
			for _, e := range pool {
				norm := normSynthLine(e.text)
				if delivered(e.id, norm) {
					continue
				}
				commit(e.id, norm)
				ids = append(ids, e.id)
			}
		})
		return ids, active
	}

	// Empty ledger (e.g. right after Hub restart before next Context()) degrades to legacy unfiltered recall.
	var led TurnRecallLedger
	idsBefore, active := runRecall(&led, "sess-main")
	if active || len(idsBefore) != len(pool) {
		t.Fatalf("empty ledger recall: active=%v len=%d, want active=false len=%d", active, len(idsBefore), len(pool))
	}

	// Turn 1: seed all four Context() channels (standing, leader rulebook by text/id, entity, leader project).
	dedup := NewTurnDedup()
	dedup.Add("memory-extension:e-stand", normSynthLine("Always run smoke verification before rollout"))
	dedup.Add("entry_rule_42", normSynthLine("Require two reviewers on schema migrations"))
	dedup.Add("memory-extension:e-entity", normSynthLine("proj-alpha canary cluster runs in region-west"))
	dedup.Add("memory-extension:e-leader-proj", normSynthLine("proj-alpha freezes releases on Friday"))

	if gen := led.BeginTurn("sess-main", dedup); gen != 1 {
		t.Fatalf("turn 1 gen = %d, want 1", gen)
	}

	// First recall returns only the undelivered entries and suppresses intra-call duplicate text.
	got1, active := runRecall(&led, "sess-main")
	want1 := []string{"memory-extension:e-recall-1", "memory-extension:e-recall-2"}
	if !active || !slices.Equal(got1, want1) {
		t.Fatalf("turn 1 call 1 = %v (active=%v), want %v", got1, active, want1)
	}

	// Second recall in the same turn returns zero duplicates.
	got2, active := runRecall(&led, "sess-main")
	if !active || len(got2) != 0 {
		t.Fatalf("turn 1 call 2 = %v (active=%v), want empty", got2, active)
	}

	// Another session is isolated and still receives entries in its own turn.
	led.BeginTurn("sess-other", nil)
	gotOther, active := runRecall(&led, "sess-other")
	if !active || !slices.Contains(gotOther, "memory-extension:e-recall-1") {
		t.Fatalf("other session recall = %v (active=%v), want e-recall-1", gotOther, active)
	}

	// Turn 2: BeginTurn increments turnGen and resets delivered set to turn 2's Context() seed.
	dedup2 := NewTurnDedup()
	dedup2.Add("memory-extension:e-stand", normSynthLine("Always run smoke verification before rollout"))
	if gen := led.BeginTurn("sess-main", dedup2); gen != 2 {
		t.Fatalf("turn 2 gen = %d, want 2", gen)
	}
	gotTurn2, active := runRecall(&led, "sess-main")
	if !active || slices.Contains(gotTurn2, "memory-extension:e-stand") || !slices.Contains(gotTurn2, "memory-extension:e-recall-1") {
		t.Fatalf("turn 2 recall = %v, want e-stand excluded and e-recall-1 recallable again", gotTurn2)
	}

	// Blank session and nil ledger/dedup are safe no-ops.
	var nilLedger *TurnRecallLedger
	var nilDedup *TurnDedup
	nilDedup.Add("x", "y")
	if nilDedup.Has("x", "y") {
		t.Fatal("nil TurnDedup.Has must be false")
	}
	if nilLedger.BeginTurn("sess-main", dedup) != 0 || nilLedger.SessionGen("sess-main") != 0 || nilLedger.SessionCount() != 0 {
		t.Fatal("nil TurnRecallLedger must be a no-op")
	}
	if led.BeginTurn("   ", dedup) != 0 || led.SessionGen("   ") != 0 {
		t.Fatal("blank session must be ignored")
	}
}

func TestTurnRecallLedgerTurnContext(t *testing.T) {
	var nilLedger *TurnRecallLedger
	if q, cwd := nilLedger.TurnContext("sess-a"); q != "" || cwd != "" {
		t.Fatalf("nil ledger TurnContext = (%q, %q), want empty", q, cwd)
	}
	led := NewTurnRecallLedger(4)
	if q, cwd := led.TurnContext("sess-a"); q != "" || cwd != "" {
		t.Fatalf("untracked session TurnContext = (%q, %q), want empty", q, cwd)
	}
	led.BeginTurnWithContext("sess-a", nil, "  check proj-alpha  ", " /work/proj-alpha ")
	if q, cwd := led.TurnContext("sess-a"); q != "check proj-alpha" || cwd != "/work/proj-alpha" {
		t.Fatalf("turn 1 TurnContext = (%q, %q)", q, cwd)
	}
	// A new turn replaces query and cwd so previous turn context never leaks forward.
	led.BeginTurnWithContext("sess-a", nil, "general question", "")
	if q, cwd := led.TurnContext("sess-a"); q != "general question" || cwd != "" {
		t.Fatalf("turn 2 TurnContext = (%q, %q), want replaced values", q, cwd)
	}
	// Plain BeginTurn clears both fields.
	led.BeginTurn("sess-a", nil)
	if q, cwd := led.TurnContext("sess-a"); q != "" || cwd != "" {
		t.Fatalf("turn 3 TurnContext = (%q, %q), want cleared", q, cwd)
	}
}
