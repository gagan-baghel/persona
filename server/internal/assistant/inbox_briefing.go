package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxread"
)

// What the Inbox tells a scheduled briefing's preflight (schedule_briefing_preflight.go) and web_publish origin checks,
// read under the book's own lock so callers outside the Inbox never reach s.inbox directly.

// inboxBookLoaded says whether what the database keeps has been read into the Inbox yet.
func (s *Service) inboxBookLoaded() bool { return s.inbox.loaded.Load() }

func (b *inboxBook) followingItemsLocked() []InboxItem {
	var out []InboxItem
	for _, it := range b.items {
		if !it.open() {
			continue
		}
		listed := it.listed()
		if listed.Now != NowWaiting && listed.Now != NowFollowUpAsk && listed.Now != NowCheckDue {
			continue
		}
		out = append(out, inboxread.Clone(listed))
	}
	return out
}

func (b *inboxBook) originAgentCopiesLocked() map[string]*InboxItem {
	out := map[string]*InboxItem{}
	for _, it := range b.items {
		if it.Agent != nil && it.Agent.SessionID != "" {
			cp := inboxread.Clone(*it)
			out[it.Agent.SessionID] = &cp
		}
	}
	return out
}

func (b *inboxBook) isGroupLocked(id string) bool {
	it := b.items[id]
	return it != nil && (it.Kind == KindGroup || it.Kind == KindMention || it.Lark != nil && it.Lark.IsGroup)
}

func (b *inboxBook) snapshotListedLocked(id string, now time.Time) (InboxItem, bool) {
	it, ok := b.items[id]
	if !ok || it.DoneAt != nil && it.DoneAt.Before(now.Add(-inboxKeepDone)) {
		return InboxItem{}, false
	}
	return inboxread.Clone(it.listed()), true
}

func (b *inboxBook) snapshotShownLocked(id string) (InboxItem, bool) {
	it, ok := b.items[id]
	if !ok {
		return InboxItem{}, false
	}
	if it.MergedInto != "" {
		if sv := b.items[it.MergedInto]; sv != nil {
			it = sv
		}
	}
	return inboxread.Clone(it.shown()), true
}

// inboxHasBriefingUpdates says whether the Inbox has something a briefing would report: an open, shown item past the
// noise tier that needs action, or that changed since since.
func (s *Service) inboxHasBriefingUpdates(since time.Time) bool {
	s.inbox.mu.Lock()
	defer s.inbox.mu.Unlock()
	for _, it := range s.inbox.items {
		if it.open() && !it.VisibilityExcluded && it.Tier != TierNoise &&
			(it.Tier == TierAction || !it.UpdatedAt.Before(since)) {
			return true
		}
	}
	return false
}

// inboxSessionLinked reports whether (machine, session) is linked to any Inbox item; fails closed on error.
func (s *Service) inboxSessionLinked(ctx context.Context, machine, session string, assistant bool) (bool, error) {
	if session == "" {
		return false, nil
	}
	if err := s.inboxReady(ctx); err != nil {
		return false, err
	}
	same := func(m string) bool { return machine == "" || m == "" || s.sameMachine(m, machine) }
	s.inbox.mu.Lock()
	defer s.inbox.mu.Unlock()
	for _, it := range s.inbox.items {
		if it == nil {
			continue
		}
		if (it.Agent != nil && it.Agent.SessionID == session && same(it.Agent.MachineID)) ||
			(it.Handling != nil && it.Handling.SessionID == session && same(it.Handling.MachineID)) {
			return true, nil
		}
		for _, e := range it.Chain {
			if (e.Kind == ChainAgent || e.Kind == ChainAgentStopped) && e.Link != nil && e.Link.SessionID == session && same(e.Link.MachineID) {
				return true, nil
			}
		}
		for _, ho := range it.Handoffs {
			if !assistant && ho.SessionID == session && same(ho.MachineID) {
				return true, nil
			}
		}
	}
	return false, nil
}
