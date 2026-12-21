package mcpcatalog

import (
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestHasPersonaTool(t *testing.T) {
	cases := []struct {
		name  string
		tools []string
		want  bool
	}{
		{name: "nil"},
		{name: "builtins only", tools: []string{"Read", "Grep", "Bash"}},
		{name: "other MCP server", tools: []string{"mcp__other__kb_search", "mcp__jarvis__todo_list"}},
		{name: "persona present", tools: []string{"Read", "mcp__persona__kb_search"}, want: true},
		{name: "folded persona entry", tools: []string{"mcp__persona__persona_tool_call"}, want: true},
		{name: "prefix in the middle does not count", tools: []string{"x_mcp__persona__kb_search"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasPersonaTool(tc.tools); got != tc.want {
				t.Fatalf("HasPersonaTool(%v) = %v, want %v", tc.tools, got, tc.want)
			}
		})
	}
}

func TestDiffToolsPreservesStartupOrder(t *testing.T) {
	before := []string{"Read", "mcp__persona__agents_list", "mcp__persona__phone"}
	current := []string{"Read", "mcp__persona__kb_search"}
	added, gone := DiffTools(before, current)
	if want := []string{"mcp__persona__kb_search"}; !slices.Equal(added, want) {
		t.Fatalf("added = %v, want %v", added, want)
	}
	if want := []string{"mcp__persona__agents_list", "mcp__persona__phone"}; !slices.Equal(gone, want) {
		t.Fatalf("gone = %v, want %v", gone, want)
	}
	added, gone = DiffTools(before, slices.Clone(before))
	if len(added) != 0 || len(gone) != 0 {
		t.Fatalf("equal snapshots differ: added=%v gone=%v", added, gone)
	}
}

func TestMissingGuardRebuildsOncePerCooldownAndClearsOnTools(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	guard := MissingGuard{now: func() time.Time { return now }, cooldown: time.Minute}
	const id = "conversation"

	if guard.RebuildPending(id) {
		t.Fatal("an unknown conversation requested a rebuild")
	}
	if !guard.Observe(id, []string{"Read"}, true) {
		t.Fatal("the first zero-tool startup should warn")
	}
	if guard.Observe(id, []string{"Read"}, true) {
		t.Fatal("a repeated missing init must not warn again for the same incident")
	}
	if !guard.RebuildPending(id) {
		t.Fatal("the first idle send should rebuild immediately")
	}
	guard.MarkRebuildAttempted(id)
	now = now.Add(30 * time.Second)
	if guard.RebuildPending(id) {
		t.Fatal("a second rebuild happened inside the cooldown")
	}
	// A later init while the catalog is still empty preserves the last attempt.
	if guard.Observe(id, []string{"Read"}, true) {
		t.Fatal("a repeated missing startup reset the incident")
	}
	now = now.Add(31 * time.Second)
	if !guard.RebuildPending(id) {
		t.Fatal("the cooldown elapsed; the next idle send may retry")
	}
	guard.MarkRebuildAttempted(id)

	guard.Observe(id, []string{"Read", "mcp__persona__todo_list"}, true)
	if guard.RebuildPending(id) {
		t.Fatal("a successful startup did not clear the missing state")
	}
	if !guard.Observe(id, []string{"Read"}, true) {
		t.Fatal("a later fresh outage should warn as a new incident")
	}
	if !guard.RebuildPending(id) {
		t.Fatal("a fresh incident should be allowed an immediate rebuild")
	}
}

func TestMissingGuardAbortedRebuildDoesNotConsumeCooldown(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	guard := MissingGuard{now: func() time.Time { return now }, cooldown: time.Minute}
	const id = "conversation"
	if !guard.Observe(id, []string{"Read"}, true) {
		t.Fatal("setup did not mark the conversation missing")
	}

	// Busy/origin/detach/pre-delivery branches only peek. Repeated aborts and time
	// passing must not burn the one immediate rebuild opportunity.
	for range 3 {
		now = now.Add(20 * time.Second)
		if !guard.RebuildPending(id) {
			t.Fatal("an aborted send consumed the rebuild cooldown")
		}
	}
	guard.MarkRebuildAttempted(id)
	if guard.RebuildPending(id) {
		t.Fatal("the confirmed rebuild did not start the cooldown")
	}
}

func TestMissingGuardIneligibleStartupsClearAndNeverArm(t *testing.T) {
	for _, tc := range []struct {
		name     string
		eligible bool
	}{
		{name: "guest", eligible: false},
		{name: "tools disabled", eligible: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			guard := MissingGuard{}
			const id = "conversation"
			if guard.Observe(id, []string{"Read"}, true) != true {
				t.Fatal("setup did not arm the missing state")
			}
			if guard.Observe(id, []string{"Read"}, tc.eligible) {
				t.Fatal("an ineligible startup reported a new warning")
			}
			if guard.RebuildPending(id) {
				t.Fatal("an ineligible startup left a rebuild pending")
			}
		})
	}
}

func TestMissingGuardKeepsConversationsIndependent(t *testing.T) {
	guard := MissingGuard{}
	if !guard.Observe("a", nil, true) {
		t.Fatal("a was not marked")
	}
	if guard.Observe("b", []string{"mcp__persona__kb_get"}, true) {
		t.Fatal("b should be healthy")
	}
	if !guard.RebuildPending("a") {
		t.Fatal("a should be due")
	}
	if guard.RebuildPending("b") {
		t.Fatal("b must not inherit a's missing state")
	}
}

func TestMissingGuardConcurrentUse(t *testing.T) {
	var guard MissingGuard
	var wg sync.WaitGroup
	for worker := range 16 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			id := fmt.Sprintf("conversation-%d", worker%4)
			for step := range 200 {
				guard.Observe(id, []string{"Read"}, step%3 != 0)
				_ = guard.RebuildPending(id)
				if step%7 == 0 {
					guard.MarkRebuildAttempted(id)
				}
			}
		}(worker)
	}
	wg.Wait()
}
