package taskapp

import (
	"strings"
	"testing"
	"time"
)

func TestAgentWaitActive(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Minute)

	cases := []struct {
		name         string
		outcome      string
		wakeSentAt   time.Time
		until        time.Time
		fallback     bool
		watchStopped bool
		want         bool
	}{
		{"active before deadline", "", time.Time{}, future, false, false, true},
		{"active without deadline", "", time.Time{}, time.Time{}, false, false, true},
		{"expired at exact deadline", "", time.Time{}, now, false, false, false},
		{"expired past deadline", "", time.Time{}, past, false, false, false},
		{"recorded timeout", "timeout", time.Time{}, future, false, false, false},
		{"recorded cancelled", "cancelled", time.Time{}, future, false, false, false},
		{"wake already sent", "", now, future, false, false, false},
		{"fallback escalated", "", time.Time{}, future, true, false, false},
		{"watch stopped", "", time.Time{}, future, false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AgentWaitActive(tc.outcome, tc.wakeSentAt, tc.until, now, tc.fallback, tc.watchStopped); got != tc.want {
				t.Fatalf("AgentWaitActive = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestClassifyAgentWaitPark(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Minute)

	cases := []struct {
		name         string
		hasAgentWait bool
		sameWorker   bool
		callerBound  bool
		ownerRetired bool
		outcome      string
		wakeSentAt   time.Time
		until        time.Time
		fallback     bool
		watchStopped bool
		want         int
	}{
		{"bound worker adopts supervisor park", false, false, true, false, "", time.Time{}, future, false, false, AgentWaitSupersede},
		{"unbound caller rejected on supervisor park", false, false, false, false, "", time.Time{}, future, false, false, AgentWaitRejectSupervisorOwned},
		{"same worker active wait returns already waiting", true, true, true, false, "", time.Time{}, future, false, false, AgentWaitAlreadyWaiting},
		{"other active worker rejected while wait active", true, false, true, false, "", time.Time{}, future, false, false, AgentWaitRejectSupervisorOwned},
		{"same worker expired wait supersedes", true, true, true, false, "", time.Time{}, past, false, false, AgentWaitSupersede},
		{"same worker stopped watch supersedes", true, true, true, false, "", time.Time{}, future, false, true, AgentWaitSupersede},
		{"same worker timed out wait supersedes", true, true, true, false, "timeout", now, future, false, false, AgentWaitSupersede},
		{"replacement worker supersedes retired worker", true, false, true, true, "", time.Time{}, future, false, false, AgentWaitSupersede},
		{"replacement worker supersedes expired wait", true, false, true, false, "", time.Time{}, past, false, false, AgentWaitSupersede},
		{"unbound caller rejected even if retired", true, false, false, true, "", time.Time{}, future, false, false, AgentWaitRejectSupervisorOwned},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyAgentWaitPark(tc.hasAgentWait, tc.sameWorker, tc.callerBound, tc.ownerRetired,
				tc.outcome, tc.wakeSentAt, tc.until, now, tc.fallback, tc.watchStopped)
			if got != tc.want {
				t.Fatalf("ClassifyAgentWaitPark = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSupersededOutcomeAndFencing(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	if got := SupersededAgentWaitOutcome(now.Add(-time.Second), now); got != "timeout" {
		t.Fatalf("expired outcome = %q, want timeout", got)
	}
	if got := SupersededAgentWaitOutcome(now, now); got != "timeout" {
		t.Fatalf("at-deadline outcome = %q, want timeout", got)
	}
	if got := SupersededAgentWaitOutcome(now.Add(time.Minute), now); got != "cancelled" {
		t.Fatalf("future outcome = %q, want cancelled", got)
	}
	if !FenceSupersededAgentWait("", time.Time{}, now.Add(time.Hour), now) {
		t.Fatal("unexpired undecided wait must be fenced when a newer review ends its park")
	}
	if FenceSupersededAgentWait("", time.Time{}, now.Add(-time.Minute), now) {
		t.Fatal("already-expired wait below a newer review must remain eligible for its timeout wake")
	}
	if FenceSupersededAgentWait("cancelled", time.Time{}, now.Add(time.Hour), now) {
		t.Fatal("already-cancelled wait must not be re-fenced before its cancellation wake")
	}
}

func TestAgentWaitMessageIDAndWakeText(t *testing.T) {
	at := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	id1 := AgentWaitMessageID("todo_1", at, "s1@1")
	id2 := AgentWaitMessageID("todo_1", at, "s1@1")
	id3 := AgentWaitMessageID("todo_1", at, "s1@2")
	if !strings.HasPrefix(id1, "wait-until:") || id1 != id2 || id1 == id3 {
		t.Fatalf("unexpected message IDs: %q %q %q", id1, id2, id3)
	}
	wake := AgentWaitWakeText("PR 42\nmerges", "failed", "node\noffline")
	if !strings.Contains(wake, "The wait on PR 42 merges ended (failed).") || !strings.Contains(wake, ": node offline") {
		t.Fatalf("wake text = %q", wake)
	}
	if target, err := ValidateWaitUntilCondition(true, "box", "", "", false, false, "", ""); err != nil || target != "command watch on box" {
		t.Fatalf("watch target = %q, err=%v", target, err)
	}
	if target, err := ValidateWaitUntilCondition(false, "", "", "", false, true, "abc123", ""); err != nil || target != "served build abc123" {
		t.Fatalf("deploy target = %q, err=%v", target, err)
	}
	if _, err := ValidateWaitUntilCondition(false, "", "", "", false, false, "", ""); err == nil {
		t.Fatal("missing condition should fail")
	}
	if _, err := ValidateWaitUntilCondition(false, "", "https://example.com/x", "", false, false, "", ""); err == nil {
		t.Fatal("url without pr_event or issue should fail")
	}
}
