package assistant

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

func (b *inboxBook) inboxWakeCandidates(cfg InboxAgentConfig, due []*InboxItem) []inboxreconcile.Wake[*InboxItem] {
	if !cfg.Enabled {
		return nil
	}
	return inboxreconcile.OrderWakes(b.items, due, func(it *InboxItem) *time.Time {
		if it != nil && it.open() && it.Agent != nil && it.Agent.SessionID != "" && it.Agent.DeferredAt != nil && slices.ContainsFunc(it.Agent.Pending, func(n inboxNote) bool { return n.Deferred }) {
			return it.Agent.DeferredAt
		}
		return nil
	}, func(it *InboxItem) *time.Time {
		if it.Agent != nil && it.Agent.SessionID != "" && it.Follow.Checks < inboxFollowUpAskChecks {
			return it.Follow.CheckAt
		}
		return nil
	}, func(it *InboxItem) string { return it.ID })
}

func (b *inboxBook) inboxRunning() int {
	running := 0
	for _, it := range b.items {
		if b.closing.Held(it) || inboxConversationRunning(it) {
			running++
		}
	}
	return running
}

// Escalation handles unseen content before a due check can consume it.
func (b *inboxBook) dueChecks(now time.Time) []*InboxItem {
	return inboxreconcile.OrderedDue(b.items, func(it *InboxItem) bool {
		return inboxFollowCheckDue(it, now) && it.Agent != nil && it.Agent.Of == it.Last
	}, func(it *InboxItem) (time.Time, string) { return *it.Follow.CheckAt, it.ID })
}

// admitFreshInboxWakes preserves the old immediate source path only while doing so cannot overtake an older queue
// entry. Anything else is left for checkInboxFollowUps, whose writes also cover items outside the current source round.
// fresh contains only items whose current source write already covers the admission mutation. Under b.mu.
func (b *inboxBook) admitFreshInboxWakes(cfg InboxAgentConfig, now time.Time, fresh map[*InboxItem]bool) {
	if !cfg.Enabled || len(fresh) == 0 {
		return
	}
	due := b.dueChecks(now)
	running := b.inboxRunning()
	for _, c := range b.inboxWakeCandidates(cfg, due) {
		item, source, check := c.Parts()
		if check || !source || !fresh[item] || running >= agentConcurrency(cfg) {
			return
		}
		b.admitInboxSourceWake(item, now)
		if inboxConversationRunning(item) {
			running++
		}
	}
}

// checkInboxFollowUps is the unified worker admission pass. Deferred source wakes use their first-deferred time and
// due checks use Follow.CheckAt; item id breaks ties. Already active conversations count before either kind, and every
// new admission consumes capacity immediately. Non-waking terminal due-check outcomes retain their old behavior.
func (s *Service) checkInboxFollowUps(ctx context.Context, cfg InboxAgentConfig, now time.Time) {
	b := &s.inbox
	now = now.UTC()
	b.mu.Lock()
	due := b.dueChecks(now)
	running := b.inboxRunning()
	var changed []*inboxWrite
	checked := map[*InboxItem]bool{}
	sourceAdmitted := map[*InboxItem]bool{}
	for _, c := range b.inboxWakeCandidates(cfg, due) {
		item, source, check := c.Parts()
		if running >= agentConcurrency(cfg) {
			break
		}
		w := beginWrite(item)
		if source {
			b.admitInboxSourceWake(item, now)
			sourceAdmitted[item] = true
		}
		if check {
			f := item.Follow
			f.Checks++
			f.Due, f.CheckAt = false, nil
			b.addInboxCheckChain(item, "check_started", now)
			clearTurnRetry(item.Agent, false)
			b.tell(item, inboxNote{Name: prompts.NoteCheck, Who: f.Who, Next: f.Next, Checks: f.Checks}, true, now)
			b.setHandling(item, HandlingLooking, "", now)
			checked[item] = true
		}
		b.settle(w)
		changed = append(changed, w)
		if inboxConversationRunning(item) {
			running++
		}
	}
	for _, it := range due {
		if checked[it] || sourceAdmitted[it] {
			continue // an admitted source wake owns this pass's slot, including after the third empty check
		}
		f := it.Follow
		hasConversation := it.Agent != nil && it.Agent.SessionID != ""
		if cfg.Enabled && hasConversation && f.Checks < inboxFollowUpAskChecks {
			continue // admitted above, or still due behind capacity and the older queue entries
		}
		w := beginWrite(it)
		switch {
		case !cfg.Enabled || !hasConversation:
			f.Due, f.CheckAt = true, nil
			it.Tier = TierAction
			b.setHandling(it, HandlingDone, "", now)
			b.addInboxCheckChain(it, "check_due", now)
		default:
			f.Due, f.CheckAt = false, nil
			it.Tier = TierAction
			b.setHandling(it, HandlingDone, "", now)
			b.chainAdd(it, InboxChainEntry{Kind: ChainCheck, At: now, Via: ViaAssistant,
				Text: i18n.T(b.userLang(), "assistant-inbox_chain.check_follow_up_ask")})
		}
		b.settle(w)
		changed = append(changed, w)
	}
	b.mu.Unlock()
	s.saveWrites(ctx, changed, "its due follow-up checks")
}

// inboxFollowCheckDue is one open matter waiting for its scheduled look, with no suggestion already awaiting the user.
// The caller holds the inbox lock.
func inboxFollowCheckDue(it *InboxItem, now time.Time) bool {
	return it != nil && it.open() && it.Handling != nil && it.Handling.State == HandlingWaiting && it.Follow != nil &&
		it.Follow.CheckAt != nil && !it.Follow.CheckAt.After(now) && currentSuggestion(it) == nil
}

// addInboxCheckChain records a server-written due-check step, with the next step when there is one. Under b.mu.
func (b *inboxBook) addInboxCheckChain(it *InboxItem, key string, now time.Time) {
	var args i18n.Args
	if next := it.Follow.Next; next != "" {
		key += "_next"
		args = i18n.Args{"next": next}
	}
	b.chainAdd(it, InboxChainEntry{Kind: ChainCheck, At: now, Via: ViaAssistant, Detail: it.Follow.Next,
		Text: i18n.T(b.userLang(), "assistant-inbox_chain."+key, args)})
}

// resumeInboxWaiting ends a turn that came from waiting without a suggestion: a recap-only answer, a timeout or an
// idle conversation all wait again rather than fail. The number of the check already made stays; waiting always has a
// next time, so a check that cleared it gets the default 24 hours. Under b.mu.
func (b *inboxBook) resumeInboxWaiting(it *InboxItem, now time.Time) {
	ensureInboxFollowCheckAt(it, now)
	if it.Agent != nil {
		it.Agent.Wake, it.Agent.TurnRetries = false, 0
	}
	b.setHandling(it, HandlingWaiting, "", now)
}
