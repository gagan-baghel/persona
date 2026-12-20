package assistant

import (
	"context"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistant/agentprefs"
	"github.com/nwverse/persona/server/internal/assistant/botmuxowner"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Agents display settings, with the hub's pins and deleted-session notes, are internal/assistant/agentprefs.
// agentPrefs is the fleet book's: made at its first use, a Service a test builds as a literal too.
func (s *Service) agentPrefs() *agentprefs.Component {
	if c := s.fleet.prefs.Load(); c != nil {
		return c
	}
	s.fleet.prefs.CompareAndSwap(nil, agentprefs.New(agentPrefsHost{s, s, s}, agentprefs.WithCanonicalMachine(s.canonical), agentprefs.WithLiveSession(s.decoratedSession)))
	return s.fleet.prefs.Load()
}

// agentPrefsHost is the Agents display settings' Host: the Service it forwards to, held in a field (platform_host.go
// says why). Each method reads the Service when it is called, never when the component is made.
type agentPrefsHost struct {
	platform.Base
	platform.Routes
	s *Service
}

func (h agentPrefsHost) FleetOn() bool                 { return h.s.fleetOn() }
func (h agentPrefsHost) BotmuxOwner() agentprefs.Owner { return h.s.botmuxOwner() }

func (h agentPrefsHost) UnreadChanged(list bool) {
	if !list {
		h.s.fleetLive().LiveChanged(false)
		return
	}
	for _, machine := range h.s.fleetMachines() {
		h.s.publishSessions(machine.ID)
	}
}

// Forwarding wrappers for root files calling agentprefs.
func (s *Service) useHerdrTabName(ctx context.Context) bool {
	return s.agentPrefs().UseHerdrTabName(ctx)
}
func (s *Service) hideAgentIntroducedUnread(ctx context.Context) bool {
	return s.agentPrefs().HideAgentIntroducedUnread(ctx)
}
func (s *Service) setPins(p assistantwire.Pins) { s.agentPrefs().SetPins(p) }
func (s *Service) pinsNow() assistantwire.Pins  { return s.agentPrefs().PinsNow() }
func (s *Service) setHubDeleted(d assistantwire.DeletedSessions) bool {
	return s.agentPrefs().SetHubDeleted(d)
}
func (s *Service) sessionHiddenByHubDeletion(machine string, row proto.Session) bool {
	return s.agentPrefs().SessionHiddenByHubDeletion(machine, row)
}
func (s *Service) withoutHubDeleted(machine string, list []proto.Session) []proto.Session {
	return s.agentPrefs().WithoutHubDeleted(machine, list)
}
func (s *Service) filterHubDeletedInPlace(machine string, list []proto.Session) []proto.Session {
	return s.agentPrefs().FilterHubDeletedInPlace(machine, list)
}

// The BotMux Owner Union ID (internal/assistant/botmuxowner) is kept with these settings. botmuxOwnerRef is the Service
// field that holds it (Service.botmuxOwnerComp).
type botmuxOwnerRef = atomic.Pointer[botmuxowner.Component]

// botmuxOwner is the Service's BotMux Owner Union ID: made at its first use (New's agentRoutes), a Service a test builds
// as a literal too.
func (s *Service) botmuxOwner() *botmuxowner.Component {
	if c := s.botmuxOwnerComp.Load(); c != nil {
		return c
	}
	s.botmuxOwnerComp.CompareAndSwap(nil, botmuxowner.New(botmuxownerHost{s, s, s}))
	return s.botmuxOwnerComp.Load()
}

// botmuxownerHost is the BotMux Owner Union ID's Host: the Service it forwards to, held in a field (platform_host.go
// says why). Each method reads the Service when it is called, never when the component is made: tests set s.devs after
// New.
type botmuxownerHost struct {
	platform.Base
	platform.Routes
	s *Service
}

func (h botmuxownerHost) FleetOn() bool { return h.s.fleetOn() }
func (h botmuxownerHost) MachinePending(ctx context.Context, machine string) bool {
	return h.s.machinePending(ctx, machine)
}

// Nodes is the Service's devs: nil when it has none (a nil Devices converts to a nil Nodes).
func (h botmuxownerHost) Nodes() botmuxowner.Nodes { return h.s.devs }
