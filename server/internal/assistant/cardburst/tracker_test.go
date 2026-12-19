package cardburst

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestTrackerStormCoalescesThenTripsFailClosed(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })

	const scope = "task:todo_storm_1"
	justTrippedCount := 0
	for i := 1; i <= 125; i++ {
		now = now.Add(time.Second)
		ix := bashPermission(fmt.Sprintf("ix-%d", i), "sess-1", fmt.Sprintf("curl -sL https://example.com/item/%d -o /tmp/item-%d.dat", i, i))
		v := tr.Observe(scope, ix)
		switch {
		case i <= 2:
			if !v.AllowNormal() || v.SuppressNotification() || v.Tripped() {
				t.Fatalf("card %d: expected normal verdict, got coalesced=%v tripped=%v", i, v.Coalesced(), v.Tripped())
			}
			if _, ok := v.FailClosedResolution(ix); ok {
				t.Fatalf("card %d: normal card must not produce fail-closed resolution", i)
			}
		case i <= 5:
			if !v.Coalesced() || !v.SuppressNotification() || v.Tripped() {
				t.Fatalf("card %d: expected coalesced verdict, got coalesced=%v tripped=%v", i, v.Coalesced(), v.Tripped())
			}
			if !strings.Contains(v.CoalesceNote(), fmt.Sprintf("%dx", i)) {
				t.Fatalf("card %d: coalesce note %q missing count", i, v.CoalesceNote())
			}
			if sv, ok := tr.ShouldSuppressNotification(ix.ID); !ok || sv.Count() != i {
				t.Fatalf("card %d: expected ShouldSuppressNotification true with count %d, got ok=%v count=%d", i, i, ok, sv.Count())
			}
		default:
			if !v.Tripped() || !v.SuppressNotification() {
				t.Fatalf("card %d: expected tripped verdict", i)
			}
			if sv, ok := tr.ShouldSuppressNotification(ix.ID); !ok || !sv.Tripped() || sv.Count() != i {
				t.Fatalf("card %d: expected ShouldSuppressNotification true while tripped with count %d, got ok=%v tripped=%v count=%d", i, i, ok, sv.Tripped(), sv.Count())
			}
			if v.JustTripped() {
				justTrippedCount++
			}
			res, ok := v.FailClosedResolution(ix)
			if !ok {
				t.Fatalf("card %d: expected fail-closed resolution for permission", i)
			}
			if res.Allow == nil || *res.Allow {
				t.Fatalf("card %d: SECURITY VIOLATION: breaker must fail closed with Allow=false, got %+v", i, res.Allow)
			}
			if !strings.Contains(res.Message, "fail-closed") || !strings.Contains(res.Message, fmt.Sprintf("item-%d.dat", i)) {
				t.Fatalf("card %d: denial message missing fail-closed explanation or latest sample: %q", i, res.Message)
			}
		}
	}
	if justTrippedCount != 1 {
		t.Fatalf("expected JustTripped exactly once across 125-card storm, got %d", justTrippedCount)
	}
}

func TestTrackerNeverAutoAllowsAnyKind(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 2, 3, func() time.Time { return now })

	kinds := []proto.Interaction{
		bashPermission("p", "s1", "curl https://example.com/1"),
		{ID: "pl", SessionID: "s1", Kind: proto.IxPlan, Plan: "Step 1: download files"},
		{ID: "q", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion", Questions: []proto.Question{{Question: "Continue batch 1?"}}},
		{ID: "sc", SessionID: "s1", Kind: proto.IxScreen, Screen: "Continue? [y/n]"},
		{ID: "el", SessionID: "s1", Kind: proto.IxElicitation, MCPServerName: "srv", Elicitation: &proto.Elicitation{Mode: "form", Message: "Confirm step 1"}},
	}
	for _, base := range kinds {
		for i := 1; i <= 5; i++ {
			ix := base
			ix.ID = fmt.Sprintf("%s-%d", base.ID, i)
			v := tr.Observe("session:s1", ix)
			res, ok := v.FailClosedResolution(ix)
			if res.Allow != nil && *res.Allow {
				t.Fatalf("kind %s card %d: never allowed to auto-allow", ix.Kind, i)
			}
			if res.Approve != nil && *res.Approve {
				t.Fatalf("kind %s card %d: never allowed to auto-approve plan", ix.Kind, i)
			}
			if i >= 3 {
				if !v.Tripped() {
					t.Fatalf("kind %s card %d: expected breaker tripped", ix.Kind, i)
				}
				switch ix.Kind {
				case proto.IxPermission:
					if !ok || res.Allow == nil || *res.Allow {
						t.Fatalf("permission must fail closed with Allow=false")
					}
				case proto.IxPlan:
					if !ok || res.Approve == nil || *res.Approve || res.Feedback == "" {
						t.Fatalf("plan must fail closed with Approve=false and Feedback")
					}
				default:
					if ok {
						t.Fatalf("kind %s must not synthesize bogus allow/deny resolution; only suppress noise", ix.Kind)
					}
					if !v.SuppressNotification() {
						t.Fatalf("kind %s must still suppress notifications while tripped", ix.Kind)
					}
				}
			}
		}
	}
}

func TestTrackerDoesNotInterfereWithDistinctPatternsOrScopes(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 2, 3, func() time.Time { return now })

	// Trip breaker for Bash curl GET on task A.
	for i := 1; i <= 4; i++ {
		tr.Observe("task:A", bashPermission(fmt.Sprintf("a-%d", i), "s1", fmt.Sprintf("curl https://example.com/%d", i)))
	}
	if !tr.Observe("task:A", bashPermission("a-check", "s1", "curl https://example.com/99")).Tripped() {
		t.Fatal("expected task:A curl GET to be tripped")
	}

	// 1. Different tool on same task A -> unaffected.
	if v := tr.Observe("task:A", proto.Interaction{ID: "w1", SessionID: "s1", Kind: proto.IxPermission, ToolName: "Write"}); !v.AllowNormal() {
		t.Fatalf("different tool on same task must be unaffected, got coalesced=%v tripped=%v", v.Coalesced(), v.Tripped())
	}
	// 2. Higher-risk command on same task A -> unaffected.
	if v := tr.Observe("task:A", bashPermission("del1", "s1", "curl -X DELETE https://example.com/99")); !v.AllowNormal() {
		t.Fatalf("distinct HTTP method on same task must be unaffected, got coalesced=%v tripped=%v", v.Coalesced(), v.Tripped())
	}
	// 3. Question interaction on same task A -> unaffected.
	if v := tr.Observe("task:A", proto.Interaction{
		ID: "q1", SessionID: "s1", Kind: proto.IxQuestion, ToolName: "AskUserQuestion",
		Questions: []proto.Question{{Question: "Pick deployment target?"}},
	}); !v.AllowNormal() {
		t.Fatalf("question card on same task must be unaffected")
	}
	// 4. Same curl GET on different task B -> unaffected.
	if v := tr.Observe("task:B", bashPermission("b1", "s2", "curl https://example.com/1")); !v.AllowNormal() {
		t.Fatalf("same command on different task must be unaffected")
	}
}

func TestTrackerResetOnApprovalAndWindowExpiryButNotOnDenial(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 5, func() time.Time { return now })

	const scope = "task:retry"
	deny := false
	allow := true

	// Sequential denied retry storm: denials must NOT reset the counter, so the breaker still trips!
	var firstIx proto.Interaction
	for i := 1; i <= 5; i++ {
		now = now.Add(5 * time.Second)
		ix := bashPermission(fmt.Sprintf("r-%d", i), "s1", fmt.Sprintf("curl https://restricted.example.com/%d", i))
		if i == 1 {
			firstIx = ix
		}
		v := tr.Observe(scope, ix)
		if i < 5 {
			if tr.OnResolved(scope, ix, proto.Resolution{Allow: &deny}, "resolved") {
				t.Fatalf("card %d: denial must not reset burst state", i)
			}
		} else if !v.Tripped() {
			t.Fatalf("card 5 after repeated denials must trip fail-closed breaker")
		}
	}

	// Positive resolution (user/supervisor approves) resets the open breaker immediately.
	if !tr.OnResolved(scope, firstIx, proto.Resolution{Allow: &allow}, "resolved") {
		t.Fatal("expected positive approval resolution to reset tripped breaker")
	}
	if v := tr.Observe(scope, bashPermission("after-approve", "s1", "curl https://restricted.example.com/100")); !v.AllowNormal() {
		t.Fatalf("expected normal verdict right after positive approval reset, got coalesced=%v tripped=%v", v.Coalesced(), v.Tripped())
	}

	// Trip again and verify automatic clean reset after cooldown expires.
	for i := 2; i <= 5; i++ {
		now = now.Add(2 * time.Second)
		tr.Observe(scope, bashPermission(fmt.Sprintf("again-%d", i), "s1", fmt.Sprintf("curl https://restricted.example.com/%d", 100+i)))
	}
	if !tr.Observe(scope, bashPermission("still-open", "s1", "curl https://restricted.example.com/200")).Tripped() {
		t.Fatal("expected breaker open before cooldown elapses")
	}
	now = now.Add(3*time.Minute + time.Second)
	if v := tr.Observe(scope, bashPermission("after-cooldown", "s1", "curl https://restricted.example.com/201")); !v.AllowNormal() || v.Count() != 1 {
		t.Fatalf("expected clean reset after cooldown, got normal=%v count=%d", v.AllowNormal(), v.Count())
	}
}

func TestTrackerIdempotentObservePerInteractionID(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 5, func() time.Time { return now })

	ix := bashPermission("resumable-1", "s1", "curl https://example.com/1")
	for i := 0; i < 10; i++ {
		v := tr.Observe("session:s1", ix)
		if !v.AllowNormal() || v.Count() != 1 {
			t.Fatalf("repeat %d of same interaction ID must not inflate count: normal=%v count=%d", i, v.AllowNormal(), v.Count())
		}
	}
}

func TestTrackerConcurrentSafety(t *testing.T) {
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, time.Now)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			scope := fmt.Sprintf("task:%d", worker%3)
			allow := true
			deny := false
			for i := 0; i < 40; i++ {
				ix := bashPermission(fmt.Sprintf("w%d-i%d", worker, i), fmt.Sprintf("s%d", worker%3),
					fmt.Sprintf("curl -s https://example.com/res/%d", i))
				v := tr.Observe(scope, ix)
				if v.Tripped() {
					res, ok := v.FailClosedResolution(ix)
					if !ok || res.Allow == nil || *res.Allow {
						t.Errorf("concurrent tripped verdict failed open: ok=%v res=%+v", ok, res)
						return
					}
				}
				_, _ = tr.ShouldSuppressNotification(ix.ID)
				if i%15 == 0 {
					tr.OnResolved(scope, ix, proto.Resolution{Allow: &allow}, "resolved")
				} else if i%5 == 0 {
					tr.OnResolved(scope, ix, proto.Resolution{Allow: &deny}, "resolved")
				} else {
					tr.OnFinished(ix.ID)
				}
			}
			if worker%4 == 0 {
				tr.ResetScope(scope)
			}
		}(g)
	}
	wg.Wait()
}

func TestTrackerAnnounceOnlyTrippedPermissionAndPlanStaySuppressed(t *testing.T) {
	cases := []struct {
		name      string
		makeIx    func(i int) proto.Interaction
		approve   proto.Resolution
		checkDeny func(t *testing.T, res proto.Resolution)
	}{
		{
			name: "codex_permission",
			makeIx: func(i int) proto.Interaction {
				return bashPermission(fmt.Sprintf("codex-perm-%d", i), "sess-codex", fmt.Sprintf("curl -sL https://example.com/pkg/%d -o /tmp/pkg-%d.tar.gz", i, i))
			},
			approve: func() proto.Resolution { allow := true; return proto.Resolution{Allow: &allow} }(),
			checkDeny: func(t *testing.T, res proto.Resolution) {
				if res.Allow == nil || *res.Allow {
					t.Fatalf("SECURITY VIOLATION: permission fail-closed resolution must set Allow=false, got %+v", res.Allow)
				}
			},
		},
		{
			name: "codex_plan",
			makeIx: func(i int) proto.Interaction {
				return proto.Interaction{
					ID:        fmt.Sprintf("codex-plan-%d", i),
					SessionID: "sess-codex",
					Kind:      proto.IxPlan,
					Plan:      fmt.Sprintf("Step %d: download batch archive", i),
				}
			},
			approve: func() proto.Resolution { approve := true; return proto.Resolution{Approve: &approve} }(),
			checkDeny: func(t *testing.T, res proto.Resolution) {
				if res.Approve == nil || *res.Approve {
					t.Fatalf("SECURITY VIOLATION: plan fail-closed resolution must set Approve=false, got %+v", res.Approve)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC)
			tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })
			const scope = "session:host-a\x00sess-codex"

			for i := 1; i <= 12; i++ {
				now = now.Add(time.Second)
				ix := tc.makeIx(i)
				v := tr.Observe(scope, ix)
				switch {
				case i <= 2:
					if !v.AllowNormal() {
						t.Fatalf("card %d: expected normal verdict", i)
					}
					if _, sup := tr.ShouldSuppressNotification(ix.ID); sup {
						t.Fatalf("card %d: normal card must not be suppressed", i)
					}
				case i <= 5:
					if !v.Coalesced() || v.Tripped() {
						t.Fatalf("card %d: expected coalesced (not tripped)", i)
					}
					if sv, sup := tr.ShouldSuppressNotification(ix.ID); !sup || !sv.Coalesced() || sv.Count() != i {
						t.Fatalf("card %d: expected coalesced suppression count=%d, got sup=%v count=%d", i, i, sup, sv.Count())
					}
				default:
					if !v.Tripped() || !v.SuppressNotification() {
						t.Fatalf("card %d: expected tripped verdict", i)
					}
					// Announce-only ingresses rely on ShouldSuppressNotification(ix.ID) after Observe.
					sv, sup := tr.ShouldSuppressNotification(ix.ID)
					if !sup || !sv.Tripped() || sv.Count() != i {
						t.Fatalf("card %d: announce-only tripped card must remain suppressed; got sup=%v tripped=%v count=%d", i, sup, sv.Tripped(), sv.Count())
					}
					// Fail-closed helper must still refuse (never auto-allow).
					res, ok := v.FailClosedResolution(ix)
					if !ok {
						t.Fatalf("card %d: expected deterministic fail-closed resolution", i)
					}
					tc.checkDeny(t, res)
					// Withdrawing a tripped announce-only card drops its ID entry without resetting the open breaker.
					tr.OnFinished(ix.ID)
					if _, still := tr.ShouldSuppressNotification(ix.ID); still {
						t.Fatalf("card %d: OnFinished should release per-ID entry", i)
					}
				}
			}

			// Explicit positive approval resets both the open breaker and suppression state cleanly.
			if !tr.OnResolved(scope, tc.makeIx(1), tc.approve, "resolved") {
				t.Fatal("expected positive approval to reset open breaker")
			}
			fresh := tc.makeIx(100)
			vFresh := tr.Observe(scope, fresh)
			if !vFresh.AllowNormal() || vFresh.Count() != 1 {
				t.Fatalf("expected clean reset after approval, got normal=%v count=%d", vFresh.AllowNormal(), vFresh.Count())
			}
			if _, sup := tr.ShouldSuppressNotification(fresh.ID); sup {
				t.Fatal("fresh card after approval reset must not be suppressed")
			}
		})
	}
}

func TestTrackerTrackedIDsBoundedAndPruned(t *testing.T) {
	now := time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })
	tr.maxTrackedIDs = 32

	const scope = "task:bounded"
	for i := 1; i <= 100; i++ {
		now = now.Add(time.Second)
		ix := bashPermission(fmt.Sprintf("hook-denied-%d", i), "sess-1", fmt.Sprintf("curl -s https://example.com/item/%d", i))
		v := tr.Observe(scope, ix)
		if i >= 6 && !v.Tripped() {
			t.Fatalf("card %d: expected tripped verdict", i)
		}
	}
	tr.mu.Lock()
	countDuringStorm := len(tr.byID)
	tr.mu.Unlock()
	if countDuringStorm > tr.maxTrackedIDs {
		t.Fatalf("byID exceeded maxTrackedIDs cap: got %d > %d", countDuringStorm, tr.maxTrackedIDs)
	}

	// After window + cooldown expire, observing a fresh card prunes all stale tracked IDs.
	now = now.Add(6 * time.Minute)
	fresh := bashPermission("after-expiry", "sess-1", "curl -s https://example.com/fresh")
	if v := tr.Observe(scope, fresh); !v.AllowNormal() {
		t.Fatalf("expected fresh card after expiry to be normal, got coalesced=%v tripped=%v", v.Coalesced(), v.Tripped())
	}
	tr.mu.Lock()
	countAfterPrune := len(tr.byID)
	tr.mu.Unlock()
	if countAfterPrune != 1 {
		t.Fatalf("expected stale byID entries pruned leaving only fresh card, got %d", countAfterPrune)
	}
}

// A card only the owner may allow is never refused on their behalf (#23403): past the breaker threshold it stays
// coalesced and shown with its repeat note, while an ordinary storm in the same scope still trips.
func TestTrackerNeverRefusesCardsOnlyTheOwnerMayDecide(t *testing.T) {
	now := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })
	const scope = "session:host-a\x00s1"
	owners := map[string]func(i int) proto.Interaction{
		"assistant message to one chat, a different text each time": func(i int) proto.Interaction {
			return proto.Interaction{ID: fmt.Sprintf("msg-%d", i), MachineID: "host-a", SessionID: "s1", Kind: proto.IxPermission,
				ToolName: "message_send", OutwardWrite: true, DecisionClass: proto.DecisionOutward,
				ToolInput: []byte(fmt.Sprintf(`{"channel":"chat","target":"oc_example_group","text":"Hello %d"}`, i))}
		},
		"the same connector mail again and again": func(i int) proto.Interaction {
			return proto.Interaction{ID: fmt.Sprintf("mail-%d", i), MachineID: "host-a", SessionID: "s1", Kind: proto.IxPermission,
				ToolName: "mail_send", ToolInput: []byte(`{"to":"a@example.test","body":"once"}`)}
		},
		"an Agent plan that deletes": func(i int) proto.Interaction {
			return proto.Interaction{ID: fmt.Sprintf("plan-%d", i), MachineID: "host-a", SessionID: "s1", Kind: proto.IxPlan,
				Plan: fmt.Sprintf("Delete the stale release branch %d", i)}
		},
	}
	for name, card := range owners {
		for i := 1; i <= 8; i++ {
			now = now.Add(time.Second)
			ix := card(i)
			if !ownerDecides(ix) {
				t.Fatalf("%s: ownercard.Approval does not reserve card %d for the owner", name, i)
			}
			v := tr.Observe(scope, ix)
			if res, ok := v.FailClosedResolution(ix); v.Tripped() || ok {
				t.Fatalf("%s card %d: refused on the owner's behalf: tripped=%v resolution=%+v", name, i, v.Tripped(), res)
			}
			if i >= 3 && (!v.Coalesced() || !strings.Contains(v.CoalesceNote(), fmt.Sprintf("%dx", i))) {
				t.Fatalf("%s card %d: want a coalesced card with its repeat note, got coalesced=%v note=%q", name, i, v.Coalesced(), v.CoalesceNote())
			}
		}
	}
	for i := 1; i <= 6; i++ {
		now = now.Add(time.Second)
		ix := bashPermission(fmt.Sprintf("curl-%d", i), "s1", fmt.Sprintf("curl -sL https://example.com/item/%d -o /tmp/item-%d.dat", i, i))
		v := tr.Observe(scope, ix)
		if res, ok := v.FailClosedResolution(ix); i == 6 && (!ok || res.Allow == nil || *res.Allow) {
			t.Fatalf("ordinary storm beside owner cards: card 6 must still fail closed, got ok=%v resolution=%+v", ok, res)
		}
	}
}

func TestTrackerSeparatesOwnerDecidesAndOrdinaryCardsWithSameShape(t *testing.T) {
	const scope = "session:host-a\x00s1"
	ordinaryBash := func(id string) proto.Interaction {
		return bashPermission(id, "s1", "python3 build.py")
	}
	ownerBash := func(id string) proto.Interaction {
		return bashPermission(id, "s1", "python3 delete.py")
	}
	if ownerDecides(ordinaryBash("check-ord")) {
		t.Fatal("precondition: python3 build.py must not be ownerDecides")
	}
	if !ownerDecides(ownerBash("check-own")) {
		t.Fatal("precondition: python3 delete.py must be ownerDecides")
	}

	t.Run("ordinary cards do not coalesce first owner-only card", func(t *testing.T) {
		now := time.Date(2026, 12, 5, 4, 0, 0, 0, time.UTC)
		tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })
		for i := 1; i <= 2; i++ {
			now = now.Add(time.Second)
			if v := tr.Observe(scope, ordinaryBash(fmt.Sprintf("ord-%d", i))); !v.AllowNormal() {
				t.Fatalf("ordinary card %d: expected normal verdict", i)
			}
		}
		now = now.Add(time.Second)
		v := tr.Observe(scope, ownerBash("own-1"))
		if !v.AllowNormal() || v.Coalesced() || v.SuppressNotification() || v.Count() != 1 {
			t.Fatalf("first owner-only card must not be coalesced by ordinary cards: normal=%v coalesced=%v sup=%v count=%d",
				v.AllowNormal(), v.Coalesced(), v.SuppressNotification(), v.Count())
		}
	})

	t.Run("owner-only cards do not prematurely trip breaker for first ordinary card", func(t *testing.T) {
		now := time.Date(2026, 12, 5, 4, 10, 0, 0, time.UTC)
		tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })
		for i := 1; i <= 5; i++ {
			now = now.Add(time.Second)
			v := tr.Observe(scope, ownerBash(fmt.Sprintf("own-%d", i)))
			if v.Tripped() {
				t.Fatalf("owner card %d must never trip breaker", i)
			}
		}
		now = now.Add(time.Second)
		v := tr.Observe(scope, ordinaryBash("ord-1"))
		if !v.AllowNormal() || v.Tripped() || v.Count() != 1 {
			t.Fatalf("first ordinary card must not trip breaker after owner-only cards: normal=%v tripped=%v count=%d",
				v.AllowNormal(), v.Tripped(), v.Count())
		}
	})

	t.Run("owner-only card during open ordinary breaker does not corrupt breaker counts", func(t *testing.T) {
		now := time.Date(2026, 12, 5, 4, 20, 0, 0, time.UTC)
		tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })
		for i := 1; i <= 8; i++ {
			now = now.Add(time.Second)
			v := tr.Observe(scope, ordinaryBash(fmt.Sprintf("ord-%d", i)))
			if i >= 6 && (!v.Tripped() || v.Count() != i) {
				t.Fatalf("ordinary card %d: expected tripped count=%d, got tripped=%v count=%d", i, i, v.Tripped(), v.Count())
			}
		}
		now = now.Add(time.Second)
		vOwn := tr.Observe(scope, ownerBash("own-mid-breaker"))
		if !vOwn.AllowNormal() || vOwn.Count() != 1 {
			t.Fatalf("owner card during ordinary breaker: expected normal count=1, got normal=%v count=%d", vOwn.AllowNormal(), vOwn.Count())
		}
		now = now.Add(time.Second)
		vOrd := tr.Observe(scope, ordinaryBash("ord-9"))
		if !vOrd.Tripped() || vOrd.Count() != 9 {
			t.Fatalf("ordinary card 9 after interleaved owner card: expected tripped count=9, got tripped=%v count=%d", vOrd.Tripped(), vOrd.Count())
		}
	})

	t.Run("plans sharing heading line stay separated by ownerDecides", func(t *testing.T) {
		now := time.Date(2026, 12, 5, 4, 30, 0, 0, time.UTC)
		tr := NewWith(5*time.Minute, 3*time.Minute, 3, 6, func() time.Time { return now })
		for i := 1; i <= 2; i++ {
			now = now.Add(time.Second)
			tr.Observe(scope, proto.Interaction{
				ID: fmt.Sprintf("plan-ord-%d", i), SessionID: "s1", Kind: proto.IxPlan,
				Plan: "Release checklist\n1. Run unit tests",
			})
		}
		now = now.Add(time.Second)
		v := tr.Observe(scope, proto.Interaction{
			ID: "plan-own-1", SessionID: "s1", Kind: proto.IxPlan,
			Plan: "Release checklist\n1. Delete old production records",
		})
		if !v.AllowNormal() || v.Count() != 1 {
			t.Fatalf("first destructive plan must not coalesce with benign plans: normal=%v count=%d", v.AllowNormal(), v.Count())
		}
	})
}
