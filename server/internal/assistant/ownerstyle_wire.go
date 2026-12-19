package assistant

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/knowledge"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/ownerstyle"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// The owner style component's side of the root package (internal/assistant/ownerstyle): the component on first use and
// its Host. The inbox's side of owner style (the target an inbox item names, ownerStyleTargetLocked, and the visibility
// rules the Host answers) reads the inbox's book under its lock, so it stays with the inbox.

// ownerstyle is the Service's owner style component (internal/assistant/ownerstyle). A Service gets it at its first
// use, a Service a test builds as a literal too, with no tone adaptation in flight and the purpose's model, as the
// Service's fields had before the move, and the tone cards' resolver for the card bound where a draft goes.
func (s *Service) ownerstyle() *ownerstyle.Component {
	if c := s.ownerstyleComponent.Load(); c != nil {
		return c
	}
	s.ownerstyleComponent.CompareAndSwap(nil, ownerstyle.New(ownerstyleHost{s, s, s}).SetTone(s.tonecards().Resolve))
	return s.ownerstyleComponent.Load()
}

// ownerstyleHost is the owner style component's Host: the Service it forwards to, held in a field (platform_host.go
// says why).
type ownerstyleHost struct {
	platform.Base
	platform.Routes
	s *Service
}

var _ ownerstyle.Host = ownerstyleHost{}

func (h ownerstyleHost) ConversationVisibilityExcluded(ctx context.Context, target ownerstyle.Target, chats []*kb.Chat, targetIDs map[string]bool, visCfg *assistantwire.InboxVisibilityConfig) bool {
	return h.s.inboxConversationVisibilityExcluded(ctx, target, chats, targetIDs, visCfg)
}

func (h ownerstyleHost) InboxConfigFresh(ctx context.Context) (assistantwire.InboxConfig, error) {
	return h.s.inboxConfigFresh(ctx)
}

func (h ownerstyleHost) Knowledge() *knowledge.Component { return h.s.knowledge }

func (h ownerstyleHost) Models() *models.Component { return h.s.models() }

func (h ownerstyleHost) RepositoryConfig() string { return h.s.repositoryConfig }

func (h ownerstyleHost) VisibilityProviderAllowed(cfg *assistantwire.InboxVisibilityConfig, source string) bool {
	return h.s.inboxVisibilityProviderAllowed(cfg, source)
}
