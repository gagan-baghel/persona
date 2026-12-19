package assistant

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// settingsAssistIdleRetention is how long a settings aside must stay free of cards, queued work, offline replies and
// unfinished turns before its transcript is deleted. Adjust with product review.
const settingsAssistIdleRetention = 24 * time.Hour

const settingsAssistCleanupInterval = 15 * time.Minute

type settingsAssistIdle struct {
	since   time.Time
	updated time.Time
}

type settingsAssistCleanupBook struct {
	mu   sync.Mutex
	idle map[string]settingsAssistIdle
}

func (b *settingsAssistCleanupBook) observe(key string, now, updated time.Time, canIdle bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !canIdle {
		delete(b.idle, key)
		return false
	}
	if b.idle == nil {
		b.idle = map[string]settingsAssistIdle{}
	}
	previous, ok := b.idle[key]
	since := now
	if ok && previous.updated.Equal(updated) && !previous.since.IsZero() {
		since = previous.since
	}
	b.idle[key] = settingsAssistIdle{since: since, updated: updated}
	return settingsAssistDeleteDue(now, since, updated)
}

func (b *settingsAssistCleanupBook) forget(key string) {
	b.mu.Lock()
	delete(b.idle, key)
	b.mu.Unlock()
}

func settingsAssistDeleteDue(now, since, updated time.Time) bool {
	if since.IsZero() || now.Sub(since) < settingsAssistIdleRetention {
		return false
	}
	return updated.IsZero() || now.Sub(updated) >= settingsAssistIdleRetention
}

func settingsAssistSessionIdle(c proto.Session, pendingCards int, inflight, relayWaiting, relayReadable, keptWaiting bool) bool {
	if !relayReadable || inflight || relayWaiting || keptWaiting {
		return false
	}
	if c.Starting || c.AwaitsReply || c.PendingInteractions > 0 || pendingCards > 0 || len(c.Queued) > 0 ||
		(c.Undelivered != nil && len(*c.Undelivered) > 0) {
		return false
	}
	if c.Status != proto.StatusIdle && c.Status != proto.StatusDone {
		return false
	}
	switch c.State {
	case proto.StateWorking, proto.StateNeedsYou, proto.StateOffline, proto.StateUnknown:
		return false
	}
	if c.Compaction != nil && c.Compaction.State == proto.CompactionRunning {
		return false
	}
	return !backgroundRunning(c)
}

type settingsAssistRef struct {
	machine string
	id      string
}

func (s *Service) settingsAssistConversations(ctx context.Context) ([]settingsAssistRef, bool) {
	b := &s.origins
	b.mu.Lock()
	defer b.mu.Unlock()
	if !s.originsLocked(ctx) {
		return nil, false
	}
	var out []settingsAssistRef
	for id, o := range b.m {
		if o != nil && o.Origin == OriginSettingsAssist {
			out = append(out, settingsAssistRef{machine: o.MachineID, id: id})
		}
	}
	return out, true
}

func (s *Service) settingsAssistCleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(settingsAssistCleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			s.sweepSettingsAssistConversations(ctx, now)
		}
	}
}

func (s *Service) sweepSettingsAssistConversations(ctx context.Context, now time.Time) {
	rows, ok := s.settingsAssistConversations(ctx)
	if !ok {
		return
	}
	for _, row := range rows {
		machine, id := row.machine, row.id
		if machine == "" {
			machine = s.settings(ctx).MachineID
		}
		key := runtimeListID(machine, id)
		if _, deleted, err := s.deletedConversation(ctx, machine, id); err != nil {
			continue
		} else if deleted {
			s.settingsAssistCleanup.forget(key)
			continue
		}
		c, found := s.session(ctx, machine, id)
		if !found {
			s.settingsAssistCleanup.forget(key)
			continue
		}
		pendingCards := 0
		for _, ix := range s.pendingInteractions() {
			if ix.SessionID == id && (ix.MachineID == "" || ix.MachineID == machine) {
				pendingCards++
			}
		}
		waiting, readable := s.relayWaitingFor(id)
		canIdle := settingsAssistSessionIdle(c, pendingCards, s.conversationsOut.busy(id), waiting, readable, s.keptMessages().HasWaiting(id))
		if !s.settingsAssistCleanup.observe(key, now, c.UpdatedAt, canIdle) {
			continue
		}
		err := s.deleteConversation(ctx, machine, id)
		if err == nil {
			s.settingsAssistCleanup.forget(key)
			s.logf("assistant: deleted idle settings aside %s", short(id))
			continue
		}
		var re *rpc.Error
		if errors.As(err, &re) {
			switch re.Code {
			case "conversation_busy", "conversation_protected", "not_found":
				s.settingsAssistCleanup.forget(key)
				continue
			}
		}
		s.logf("assistant: settings aside cleanup %s: %v", short(id), err)
	}
}
