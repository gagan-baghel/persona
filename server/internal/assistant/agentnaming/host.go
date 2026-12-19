// Package agentnaming is the assistant's naming of the user's coding Agents (docs/assistant/agent-work.md "Automatic
// session names"): the background pass that names a session from what was said in it, a name asked for on a request
// or by the agent_autoname tool, the receipt that tool's card leaves, the names of the sessions Claude's desktop app
// starts, and the ledger that keeps how often each session was named. It moved out of the root package as one
// component (#7891): it reaches the rest of the assistant only through its Host, and the root reaches it only
// through its exported methods.
//
//persona:layer application
package agentnaming

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the naming takes from the rest of the assistant: the platform's base, and what it asks of the other
// parts, each the root Service's member or helper it names (docs/server/architecture.md "The assistant root
// package"). The root's agentnaming_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes
	platform.SessionLookup

	// ArchivedRow is Service.archivedRow: machine's archived session sid as the archive keeps it (1 uses).
	ArchivedRow(ctx context.Context, machine string, sid string) (proto.Session, bool, error)
	// Ask is Service.ask: the card ix, answered (1 uses).
	Ask(ctx context.Context, ix proto.Interaction) (proto.Resolution, error)
	// FindAgent is Service.findAgent (1 uses).
	FindAgent(ctx context.Context, machine string, id string) (assistantwire.Device, proto.Session, error)
	// FleetMachine is Service.fleetMachine: the id of the machine id names (an id another one absorbed: that one),
	// and whether a session is one of this manager's assistant's conversations on it; false when there is none
	// (5 uses).
	FleetMachine(id string) (canonical string, isAssistant func(proto.Session) bool, found bool)
	// FleetOn is Service.fleetOn (5 uses).
	FleetOn() bool
	// InteractionPages is Service.fleetStore: the cards' history by time; nil when the store keeps none, and an
	// error from a store that does not keep it after all (1 uses).
	InteractionPages() InteractionPager
	// IsMain is Service.isMain (4 uses).
	IsMain(ctx context.Context, id string) bool
	// Models is Service.models (1 uses).
	Models() *models.Component
	// NamingPrefs is Service.savedSettings: what the user set for the naming; false when the settings could not be
	// read (4 uses).
	NamingPrefs(ctx context.Context) (Prefs, bool)
	// PublishSessions is Service.publishSessions (4 uses).
	PublishSessions(machine string)
	// UseHerdrTabName is Service.useHerdrTabName (2 uses).
	UseHerdrTabName(ctx context.Context) bool
	// UserSpoke says err is Service.ask's for a card withdrawn because the user wrote in the conversation (1 uses).
	UserSpoke(err error) bool
}

// InteractionPager pages the cards' history by time (db.DB).
type InteractionPager interface {
	InteractionsPage(ctx context.Context, q db.InteractionQuery) (db.InteractionPage, error)
}

// Prefs is what the user set for the naming: whether the background pass runs, how many times it renames a session
// and how many hours apart. The zero Prefs names nothing.
type Prefs struct {
	on       bool
	limit    int
	interval int
}

// NewPrefs is the naming on (on), renaming a session at most limit times, interval hours apart (0: once).
func NewPrefs(on bool, limit, interval int) Prefs {
	return Prefs{on: on, limit: limit, interval: interval}
}

// Component is the naming on a Host, with the book the Service's agentNames field held before the move (#7891). A
// Service gets it at its first use (the root's agentnaming_wire.go).
type Component struct {
	host Host

	agentNames agentNamingBook // agent_naming.go: the ledger, the names shown and the passes under way
}

// New is the naming on h, its book empty as the Service's was.
func New(h Host) *Component { return &Component{host: h} }

// Go runs f as one of the naming's background jobs, unless the assistant has stopped: a start's tab naming
// (the root's agent_tab_start.go) is counted with the passes, which a test waits for before its store closes.
func (c *Component) Go(f func()) {
	b := &c.agentNames
	b.mu.Lock()
	if c.host.RunCtx().Err() != nil {
		b.mu.Unlock()
		return
	}
	b.runs.Add(1)
	b.mu.Unlock()
	go func() {
		defer b.runs.Done()
		f()
	}()
}
