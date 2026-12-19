package assistant

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistant/agentnaming"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// The naming's side of the root package (#7891, internal/assistant/agentnaming): the Host the component reaches the
// rest of the assistant through, the settings it reads, and the name the rows of the apps' lists are named by, which
// dispatch_test.go, which #19908's lane owns, calls too.

// agentNamingRef is the Service's agentNames field: the naming component, made at its first use.
type agentNamingRef = atomic.Pointer[agentnaming.Component]

// agentNaming is the Service's naming component (internal/assistant/agentnaming). A Service gets it at its first use,
// a Service a test builds as a literal too, with the empty book the Service's own field had before the move (#7891).
func (s *Service) agentNaming() *agentnaming.Component {
	if c := s.agentNames.Load(); c != nil {
		return c
	}
	s.agentNames.CompareAndSwap(nil, agentnaming.New(agentNamingHost{s, s, s, s}))
	return s.agentNames.Load()
}

// nameAgentRow puts the manager's name on a row the apps get (agentnaming.Component.NameRow).
func (s *Service) nameAgentRow(machine string, c *proto.Session) { s.agentNaming().NameRow(machine, c) }

// namingPrefs is what v sets for the naming (agent_naming_settings.go).
func namingPrefs(v Settings) agentnaming.Prefs {
	return agentnaming.NewPrefs(quietOn(v.AgentAutoNaming), agentNamingLimit(v), agentNamingInterval(v))
}

// agentNamingHost is the naming component's Host: the Service it forwards to, held in a field (platform_host.go says
// why).
type agentNamingHost struct {
	platform.Base
	platform.Routes
	platform.SessionLookup
	s *Service
}

var _ agentnaming.Host = agentNamingHost{}

func (h agentNamingHost) ArchivedRow(ctx context.Context, machine string, sid string) (proto.Session, bool, error) {
	return h.s.archivedRow(ctx, machine, sid)
}

func (h agentNamingHost) Ask(ctx context.Context, ix proto.Interaction) (proto.Resolution, error) {
	return h.s.ask(ctx, ix)
}

func (h agentNamingHost) FindAgent(ctx context.Context, machine string, id string) (Device, proto.Session, error) {
	return h.s.findAgent(ctx, machine, id)
}

func (h agentNamingHost) FleetMachine(id string) (string, func(proto.Session) bool, bool) {
	m, ok := h.s.fleetMachine(id)
	if !ok {
		return "", nil, false
	}
	return m.ID, m.isAssistant, true
}

func (h agentNamingHost) FleetOn() bool { return h.s.fleetOn() }

// InteractionPages guards the fleet's store once more, as the receipt always read it.
func (h agentNamingHost) InteractionPages() agentnaming.InteractionPager {
	st := h.s.fleetStore()
	if st == nil {
		return nil
	}
	return guardedStore{st}
}

func (h agentNamingHost) IsMain(ctx context.Context, id string) bool { return h.s.isMain(ctx, id) }

func (h agentNamingHost) Models() *models.Component { return h.s.models() }

func (h agentNamingHost) NamingPrefs(ctx context.Context) (agentnaming.Prefs, bool) {
	v, ok := h.s.savedSettings(ctx)
	return namingPrefs(v), ok
}

func (h agentNamingHost) PublishSessions(machine string) { h.s.publishSessions(machine) }

func (h agentNamingHost) UseHerdrTabName(ctx context.Context) bool { return h.s.useHerdrTabName(ctx) }

func (h agentNamingHost) UserSpoke(err error) bool { return errors.Is(err, errUserSpoke) }
