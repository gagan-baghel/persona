package assistant

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetinventory"
	"github.com/nwverse/persona/server/internal/proto"
)

// attachViews attaches five-phase views, projects opt-in Unread quiet rules, and returns any pending settle due time. sentMu is held.
func (s *Service) attachViews(machine string, list []proto.Session) time.Time {
	cards, _ := s.visiblePendingCards()
	s.fleet.views.Attach(list, func(sess *proto.Session) bool { return s.mutedAs(machine, sess.SessionID, sess.SpaceName) }, cards)
	cfg, cfgOK := s.cachedSettingsRead()
	return s.agentPrefs().ProjectQuietUnread(machine, list, time.Now(), func(id string) (time.Time, bool) {
		s.fleet.mu.Lock()
		defer s.fleet.mu.Unlock()
		return s.fleet.engagement[[2]string{machine, id}].LastUserMsgAt, s.fleet.engagementLoaded
	}, func(id string) (bool, bool) {
		s.fleet.rep.mu.RLock()
		defer s.fleet.rep.mu.RUnlock()
		v, inBook := s.fleet.rep.sessions[id]
		_, ow := s.fleet.rep.originWork[id]
		return fleetinventory.AssistantProtected(id, cfg.Main, cfg.BackgroundSupervisor, mainTitle, cfg.PinnedConversations, s.fleet.rep.profile, s.fleet.rep.got && !s.fleet.rep.stalePartial, cfgOK, inBook, s.fleet.rep.inbox[id], ow, v)
	})
}

func (s *Service) attachArchivedViews(machine string, rows []proto.Session) {
	cards, _ := s.visiblePendingCards()
	s.fleet.archViews.Attach(rows, func(sess *proto.Session) bool { return s.mutedAs(machine, sess.SessionID, sess.SpaceName) }, cards)
}
