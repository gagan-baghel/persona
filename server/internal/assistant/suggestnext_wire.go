package assistant

import (
	"context"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/suggestnext"
	"github.com/nwverse/persona/server/internal/proto"
)

// The next-message suggestion's side of the root package (internal/assistant/suggestnext): the component on first use
// and its Host, and the root's names for what the rest of the package calls, so that fleet_sessions.go stays as it is
// and service.go changes only its field's line (Service.nextSug).

// suggestNextRef is the Service field that holds the component (Service.nextSug), made on first use.
type suggestNextRef = atomic.Pointer[suggestnext.Component]

// suggestNext is the Service's next-message suggestion (internal/assistant/suggestnext). A Service gets it at its first
// use, a Service a test builds as a literal too.
func (s *Service) suggestNext() *suggestnext.Component {
	if c := s.nextSug.Load(); c != nil {
		return c
	}
	s.nextSug.CompareAndSwap(nil, suggestnext.New(suggestNextHost{s, s}))
	return s.nextSug.Load()
}

// suggestDrop forgets the session's suggestion and cancels a call still on its way, and reports whether there was one
// to drop (fleet_sessions.go, service.go).
func (s *Service) suggestDrop(machine, sid string) bool { return s.suggestNext().Drop(machine, sid) }

// suggestTurnEnded starts the ended turn's one suggestion when the rules say so (fleet_sessions.go).
func (s *Service) suggestTurnEnded(machine string, sess proto.Session) bool {
	return s.suggestNext().TurnEnded(machine, sess)
}

// hubSuggestions snapshots the machine's current suggestions by session (fleet_sessions.go).
func (s *Service) hubSuggestions(machine string) map[string]suggestnext.Reply {
	return s.suggestNext().Suggestions(machine)
}

// decorateSuggestion shows the hub's suggestion on sess and marks a risky one, in the risky words the work agents'
// reports are read with (fleet_sessions.go).
func decorateSuggestion(sess *proto.Session, hub map[string]suggestnext.Reply) {
	suggestnext.Decorate(sess, hub, func(t string) bool { return risky(t) })
}

// suggestNextHost is the next-message suggestion's Host: the Service it forwards to, held in a field (platform_host.go
// says why).
type suggestNextHost struct {
	platform.Base
	s *Service
}

var _ suggestnext.Host = suggestNextHost{}

func (h suggestNextHost) DeliveryCloseout(text string) string { return deliveryCloseout(text) }

func (h suggestNextHost) FullItem(ctx context.Context, machine, sid, id string) (proto.Item, error) {
	return busTranscript{s: h.s, machine: machine, session: sid}.Full(ctx, id)
}

func (h suggestNextHost) LastTurn(items []proto.Item) []proto.Item {
	_, last := splitLastTurn(items)
	return last
}

func (h suggestNextHost) Models() *models.Component { return h.s.models() }

func (h suggestNextHost) NextSuggestionsOn(ctx context.Context) bool {
	v := h.s.settings(ctx).NextSuggestions
	return v != nil && *v
}

func (h suggestNextHost) PublishSessions(machine string) { h.s.publishSessions(machine) }

func (h suggestNextHost) SessionWatched(machine, sid string) bool {
	return h.s.devs != nil && h.s.devs.Watched(machine, sid)
}

func (h suggestNextHost) TurnFailed(sess proto.Session) bool {
	text, _ := latestTurnError(sess)
	return text != ""
}
