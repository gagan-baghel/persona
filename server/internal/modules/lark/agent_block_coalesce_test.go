package lark

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// blockTestService builds a paired, pushes-on bot with a controllable clock and distinct post ids.
func blockTestService(t *testing.T, agentDone bool, now *time.Time) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			PublicURL: "https://hub.example",
			Features:  FeishuFeatures{Main: true, Cards: true, Pushes: true, AgentDone: agentDone}}, nil
	})
	n := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		n++
		return map[string]any{"message_id": fmt.Sprintf("om_blk_%d", n)}, nil
	})
	f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) {
		return map[string]any{}, nil
	})
	s := newTestService(t, f)
	s.lang = string(i18n.En)
	s.chans.now = func() time.Time { return *now }
	return s, f
}

func blockView(head, text string, flags ...func(*assistantwire.LarkAgentDone)) func(context.Context) (assistantwire.LarkAgentDone, bool) {
	v := assistantwire.LarkAgentDone{Head: head, Text: text, Place: "Mac", ThreadTitle: "build · mac"}
	for _, set := range flags {
		set(&v)
	}
	return func(context.Context) (assistantwire.LarkAgentDone, bool) { return v, true }
}

var (
	asBlocked = func(v *assistantwire.LarkAgentDone) { v.Blocked = true }
	asAsks    = func(v *assistantwire.LarkAgentDone) { v.AwaitsReply = true }
	asFailed  = func(v *assistantwire.LarkAgentDone) { v.Failed = true }
)

func blockRef() assistantwire.SessionRef {
	return assistantwire.SessionRef{MachineID: "mac", SessionID: "sup-1"}
}

func postCards(f *fakeHub) []map[string]any { return f.appParams(AppFeishu, FeishuPost) }
func updateCards(f *fakeHub) []map[string]any {
	return f.appParams(AppFeishu, FeishuUpdateCard)
}

// The first blocked event is still posted immediately as the full actionable orange card.
func TestBlockCoalescerFirstBlockPostsOneCard(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)

	s.layer.AgentDone(blockRef(), blockView("⏳ Waiting on approval", "Need owner to approve #12", asBlocked))

	posts := postCards(f)
	if len(posts) != 1 {
		t.Fatalf("first block posted %d cards, want 1", len(posts))
	}
	if got := updateCards(f); len(got) != 0 {
		t.Fatalf("first block edited %d cards, want 0", len(got))
	}
	card, _ := posts[0]["card"].(string)
	if !strings.Contains(card, `"template":"orange"`) {
		t.Fatalf("first block card is not orange: %s", card)
	}
	if !strings.Contains(card, "Need owner to approve #12") {
		t.Fatalf("first block card lost the actionable body: %s", card)
	}
	if got := s.layer.blocks.count(blockRef()); got != 1 {
		t.Fatalf("coalescer count = %d, want 1", got)
	}
	if mid := s.layer.blocks.messageID(blockRef()); mid != "om_blk_1" {
		t.Fatalf("tracked message id = %q, want om_blk_1", mid)
	}
}

// Repeated identical blocked states within the window edit the same card and bump the count; they
// never create a second message.
func TestBlockCoalescerIdenticalRepeatsUpdateOneCard(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()
	view := blockView("⏳ Waiting on approval", "Need owner to approve #12", asBlocked)

	for i := 0; i < 5; i++ {
		s.layer.AgentDone(ref, view)
		now = now.Add(time.Minute)
	}

	if posts := postCards(f); len(posts) != 1 {
		t.Fatalf("identical repeats produced %d posts, want 1", len(posts))
	}
	ups := updateCards(f)
	if len(ups) != 4 {
		t.Fatalf("identical repeats produced %d edits, want 4", len(ups))
	}
	for i, u := range ups {
		if u["message_id"] != "om_blk_1" {
			t.Fatalf("edit %d targeted %v, want om_blk_1", i, u["message_id"])
		}
		card, _ := u["card"].(string)
		if !strings.Contains(card, "Need owner to approve #12") {
			t.Fatalf("edit %d dropped the latest body", i)
		}
	}
	last, _ := ups[len(ups)-1]["card"].(string)
	if !strings.Contains(last, "Same state seen 5 times") {
		t.Fatalf("last edit missing repeat count: %s", last)
	}
	if got := s.layer.blocks.count(ref); got != 5 {
		t.Fatalf("count = %d, want 5", got)
	}
}

// Whitespace-only re-renders of the same condition still coalesce.
func TestBlockCoalescerWhitespaceTolerantIdentity(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()
	s.layer.AgentDone(ref, blockView("⏳  Waiting\n on approval ", "Need   owner\tto approve #12", asBlocked))
	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need owner to approve #12", asBlocked))

	if posts := postCards(f); len(posts) != 1 {
		t.Fatalf("whitespace variants posted %d cards, want 1", len(posts))
	}
	if ups := updateCards(f); len(ups) != 1 {
		t.Fatalf("whitespace variants produced %d edits, want 1", len(ups))
	}
}

// A changed reason is a transition: it posts a fresh card rather than rewriting the old one.
func TestBlockCoalescerChangedReasonPostsTransitionCard(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()

	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need owner to approve #12", asBlocked))
	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Now waiting on CI to finish", asBlocked))

	posts := postCards(f)
	if len(posts) != 2 {
		t.Fatalf("changed reason posted %d cards, want 2", len(posts))
	}
	if ups := updateCards(f); len(ups) != 0 {
		t.Fatalf("changed reason produced %d edits, want 0", len(ups))
	}
	second, _ := posts[1]["card"].(string)
	if !strings.Contains(second, "Now waiting on CI to finish") {
		t.Fatalf("transition card missing new reason: %s", second)
	}
	if mid := s.layer.blocks.messageID(ref); mid != "om_blk_2" {
		t.Fatalf("tracked id after transition = %q, want om_blk_2", mid)
	}
}

// blocked -> awaits-reply is a kind transition and keeps its own immediate orange card.
func TestBlockCoalescerKindChangePostsTransitionCard(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()

	s.layer.AgentDone(ref, blockView("⏳ Blocked", "Awaiting approval", asBlocked))
	s.layer.AgentDone(ref, blockView("Which branch?", "Pick a branch", asAsks))

	if posts := postCards(f); len(posts) != 2 {
		t.Fatalf("kind transition posted %d cards, want 2", len(posts))
	}
	if ups := updateCards(f); len(ups) != 0 {
		t.Fatalf("kind transition produced %d edits, want 0", len(ups))
	}
}

// After the sliding bound, an identical state starts a fresh card (bounded episodes).
func TestBlockCoalescerIdleExpiryStartsFreshCard(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()
	view := blockView("⏳ Waiting on approval", "Same reason", asBlocked)

	s.layer.AgentDone(ref, view)
	now = now.Add(blockCoalesceIdle + time.Minute)
	s.layer.AgentDone(ref, view)

	if posts := postCards(f); len(posts) != 2 {
		t.Fatalf("after idle expiry posted %d cards, want 2", len(posts))
	}
	if ups := updateCards(f); len(ups) != 0 {
		t.Fatalf("expired episode produced %d edits, want 0", len(ups))
	}
	if mid := s.layer.blocks.messageID(ref); mid != "om_blk_2" {
		t.Fatalf("new episode id = %q, want om_blk_2", mid)
	}
}

// A genuine failure is never coalesced: it posts a red card immediately, closes the blocked
// episode, and the next block starts a fresh card.
func TestBlockCoalescerFailureIsNotLostAndRetiresEpisode(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()
	blocked := blockView("⏳ Waiting on approval", "Need approval", asBlocked)

	for i := 0; i < 3; i++ {
		s.layer.AgentDone(ref, blocked)
		now = now.Add(time.Minute)
	}
	if posts := postCards(f); len(posts) != 1 {
		t.Fatalf("setup: %d posts, want 1", len(posts))
	}

	s.layer.AgentDone(ref, blockView("⚠️ Build failed", "Upstream returned 503", asFailed))

	posts := postCards(f)
	if len(posts) != 2 {
		t.Fatalf("failure produced %d total posts, want 2 (block + failure)", len(posts))
	}
	failCard, _ := posts[1]["card"].(string)
	if !strings.Contains(failCard, `"template":"red"`) || !strings.Contains(failCard, "Upstream returned 503") {
		t.Fatalf("failure card missing red template/body: %s", failCard)
	}
	if got := s.layer.blocks.count(ref); got != 0 {
		t.Fatalf("failure did not retire episode: count=%d", got)
	}

	// A later block is a brand-new immediate card, not an edit of the old one.
	s.layer.AgentDone(ref, blocked)
	if posts := postCards(f); len(posts) != 3 {
		t.Fatalf("block after failure posted %d total cards, want 3", len(posts))
	}
	if ups := updateCards(f); len(ups) != 2 {
		t.Fatalf("block after failure edited %d cards, want 2 (only the pre-failure repeats)", len(ups))
	}
}

// A completion transition is not swallowed: with agent_done enabled it reaches the digest card,
// and the blocked episode is retired so a later block is fresh.
func TestBlockCoalescerCompletionTransitionNotLostWhenDigestOn(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, true, &now)
	ref := blockRef()

	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need approval", asBlocked))
	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need approval", asBlocked))
	s.layer.AgentDone(ref, blockView("Build service", "All checks passed.")) // normal completion

	posts := postCards(f)
	if len(posts) != 2 {
		t.Fatalf("block+completion posted %d cards, want 2", len(posts))
	}
	doneCard, _ := posts[1]["card"].(string)
	if !strings.Contains(doneCard, "All checks passed.") {
		t.Fatalf("completion transition lost: %s", doneCard)
	}
	if got := s.layer.blocks.count(ref); got != 0 {
		t.Fatalf("completion did not retire blocked episode: count=%d", got)
	}

	// Next block starts fresh.
	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need approval", asBlocked))
	if posts := postCards(f); len(posts) != 3 {
		t.Fatalf("block after completion posted %d cards, want 3", len(posts))
	}
}

// With agent_done off (the default), the green completion stays suppressed by the existing gate,
// but it still retires the blocked episode so a later block does not edit a stale card.
func TestBlockCoalescerCompletionRetiresEvenWhenDigestOff(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()

	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need approval", asBlocked))
	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need approval", asBlocked))
	s.layer.AgentDone(ref, blockView("Build service", "All checks passed.")) // suppressed

	if posts := postCards(f); len(posts) != 1 {
		t.Fatalf("default-off completion should not post: %d posts", len(posts))
	}
	if got := s.layer.blocks.count(ref); got != 0 {
		t.Fatalf("suppressed completion still retired episode: count=%d", got)
	}
	s.layer.AgentDone(ref, blockView("⏳ Waiting on approval", "Need approval", asBlocked))
	if posts := postCards(f); len(posts) != 2 {
		t.Fatalf("block after suppressed completion posted %d cards, want a fresh one (2)", len(posts))
	}
	if ups := updateCards(f); len(ups) != 1 {
		t.Fatalf("expected only the first repeat edit, got %d", len(ups))
	}
}

// A rate-limited edit must not spawn a replacement card (that would recreate the noise); the next
// successful edit catches up the count.
func TestBlockCoalescerRateLimitedEditDoesNotDuplicate(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			Features: FeishuFeatures{Main: true, Cards: true, Pushes: true}}, nil
	})
	n := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		n++
		return map[string]any{"message_id": fmt.Sprintf("om_rl_%d", n)}, nil
	})
	updates := 0
	f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) {
		updates++
		if updates == 1 {
			return nil, &botcard.APIError{Op: "update", Code: 429}
		}
		return map[string]any{}, nil
	})
	s := newTestService(t, f)
	s.lang = string(i18n.En)
	s.chans.now = func() time.Time { return now }
	ref := blockRef()
	view := blockView("⏳ Blocked", "Same", asBlocked)

	s.layer.AgentDone(ref, view) // post
	s.layer.AgentDone(ref, view) // edit rate limited
	if posts := postCards(f); len(posts) != 1 {
		t.Fatalf("rate-limited edit caused %d posts, want 1", len(posts))
	}
	s.layer.AgentDone(ref, view) // edit succeeds with caught-up count
	ups := updateCards(f)
	if len(ups) != 2 {
		t.Fatalf("edits = %d, want 2", len(ups))
	}
	last, _ := ups[1]["card"].(string)
	if !strings.Contains(last, "Same state seen 3 times") {
		t.Fatalf("catch-up edit missing count 3: %s", last)
	}
}

// A failed edit does not renew the sliding window. If edits keep failing until the last successful
// delivery is older than the idle bound, the next event posts a fresh card instead of staying silent.
func TestBlockCoalescerFailedEditDoesNotRenewIdleWindow(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			Features: FeishuFeatures{Main: true, Cards: true, Pushes: true}}, nil
	})
	n := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		n++
		return map[string]any{"message_id": fmt.Sprintf("om_retry_%d", n)}, nil
	})
	f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) {
		return nil, &botcard.APIError{Op: "update", Code: 429}
	})
	s := newTestService(t, f)
	s.lang = string(i18n.En)
	s.chans.now = func() time.Time { return now }
	ref := blockRef()
	view := blockView("⏳ Blocked", "Same", asBlocked)

	s.layer.AgentDone(ref, view)
	now = now.Add(time.Minute)
	s.layer.AgentDone(ref, view) // transient edit failure; last successful delivery stays at t0
	now = now.Add(blockCoalesceIdle)
	s.layer.AgentDone(ref, view) // beyond idle since the successful post

	if posts := postCards(f); len(posts) != 2 {
		t.Fatalf("posts=%d, want fresh card after failed-edit window expiry", len(posts))
	}
	if ups := updateCards(f); len(ups) != 1 {
		t.Fatalf("edits=%d, want only the failed attempt", len(ups))
	}
}

// A gone card is forgotten and replaced with a fresh post so the block is not lost.
func TestBlockCoalescerGoneCardReposts(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return FeishuStatus{Ready: true, Enabled: true, Owner: "ou_a", PairedAt: time.Unix(100, 0),
			Features: FeishuFeatures{Main: true, Cards: true, Pushes: true}}, nil
	})
	n := 0
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
		n++
		return map[string]any{"message_id": fmt.Sprintf("om_gone_%d", n)}, nil
	})
	f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) {
		return nil, &botcard.APIError{Op: "update", Code: 230110} // message deleted
	})
	s := newTestService(t, f)
	s.lang = string(i18n.En)
	s.chans.now = func() time.Time { return now }
	ref := blockRef()
	view := blockView("⏳ Blocked", "Same", asBlocked)

	s.layer.AgentDone(ref, view) // om_gone_1
	s.layer.AgentDone(ref, view) // edit -> gone -> repost om_gone_2

	posts := postCards(f)
	if len(posts) != 2 {
		t.Fatalf("gone card produced %d posts, want 2", len(posts))
	}
	if mid := s.layer.blocks.messageID(ref); mid != "om_gone_2" {
		t.Fatalf("tracked id = %q, want om_gone_2", mid)
	}
}

// Concurrent identical arrivals for one session still produce exactly one post; the rest edit it.
func TestBlockCoalescerConcurrentSameSessionOneCard(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	ref := blockRef()
	view := blockView("⏳ Blocked", "Same", asBlocked)

	const goroutines = 12
	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.layer.AgentDone(ref, view)
		}()
	}
	wg.Wait()

	if posts := postCards(f); len(posts) != 1 {
		t.Fatalf("concurrent arrivals produced %d posts, want exactly 1", len(posts))
	}
	if ups := updateCards(f); len(ups) != goroutines-1 {
		t.Fatalf("concurrent arrivals produced %d edits, want %d", len(ups), goroutines-1)
	}
	if got := s.layer.blocks.count(ref); got != goroutines {
		t.Fatalf("count = %d, want %d", got, goroutines)
	}
}

// Permission/question interaction cards are on the independent ask path: they post immediately,
// are never coalesced into a blocked card, and their message id is never an edit target of the
// block coalescer even for the same session.
func TestBlockCoalescerDoesNotTouchPermissionQuestionCards(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	s, f := blockTestService(t, false, &now)
	s.ch().route = func(proto.Interaction) assistantwire.AskRoute {
		return assistantwire.AskRoute{Private: &assistantwire.AskRun{ReplyTo: "om_ask_dm"}}
	}
	s.ch().direct = func(proto.Interaction) bool { return false }

	ix := proto.Interaction{ID: "ix_perm", Kind: proto.IxPermission, MachineID: "mac", SessionID: "sup-1",
		ToolName: "Bash", Summary: "rm -rf build"}
	s.layer.AskPost(context.Background(), ix)

	posts := postCards(f)
	if len(posts) != 1 {
		t.Fatalf("permission card posted %d, want 1 immediate card", len(posts))
	}
	askCard, _ := posts[0]["card"].(string)
	if !strings.Contains(askCard, "rm -rf build") {
		t.Fatalf("permission card missing tool summary: %s", askCard)
	}
	askID := "om_blk_1" // the first post id from the block harness counter

	// Repeated blocked events for the same session must not route through or edit the ask card.
	ref := blockRef() // mac/sup-1, the same session as the permission interaction
	blocked := blockView("⏳ Waiting on approval", "Need owner", asBlocked)
	for i := 0; i < 3; i++ {
		s.layer.AgentDone(ref, blocked)
	}

	allPosts := postCards(f)
	if len(allPosts) != 2 {
		t.Fatalf("ask + block posted %d cards, want 2", len(allPosts))
	}
	for _, u := range updateCards(f) {
		if u["message_id"] == askID {
			t.Fatalf("block coalescer edited the permission card %s", askID)
		}
	}
	// The permission card is the first post and keeps its own identity; the block card is second.
	if got := s.layer.blocks.messageID(ref); got != "om_blk_2" {
		t.Fatalf("block card id = %q, want om_blk_2 (ask took om_blk_1)", got)
	}
}
