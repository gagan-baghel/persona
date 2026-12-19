// Package fleetlive is the fleet's live content: the "Fleet" Live Activity's content and the island's numbers the
// manager tells the hub (docs/apple/live-activity.md), Persona Link's "Needs you" summary it hands the devices
// (docs/operations/link.md "Needs you"), and the counts view of the same agents (docs/protocol/counts.md), worked out
// by one loop from every machine's agents and the pending cards. It moved out of the root package as one component
// (#7891): it reaches the rest of the assistant only through its Host, and the root reaches it only through its
// exported methods. The fleet's report, the machines' lists and the cards stay in the root (fleet.go,
// fleet_snapshot.go, fleet_ix.go), and so do the counts view's and the trays' tellers (counts_view.go,
// fleetlive_wire.go).
//
//persona:layer application
package fleetlive

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the live content takes from the rest of the assistant: the platform's base, the hub and the devices
// it tells, and what it reads of the fleet, each in its own words (docs/server/architecture.md "The assistant root
// package"). The root's fleetlive_wire.go implements it.
type Host interface {
	platform.Base

	// Computers is the manager's own connections to the computers: they take Persona Link's summary and give the
	// usage the island's numbers come from; nil when the manager has none.
	Computers() ports.Devices
	// ReadRound takes one view of to-do ownership for all session lists and visible cards in this round.
	ReadRound() RoundReader
	// FleetMachines are the machines the fleet publishes and shows, in their order.
	FleetMachines() []Machine
	// FleetOn is whether the manager carries the machines (its process has the devices; unit tests without them have
	// no fleet): without them the loop tells nothing.
	FleetOn() bool
	// ForgetCountsTold has the next round tell the hub the counts view again, changed or not.
	ForgetCountsTold()
	// HideAgentIntroducedUnread is whether quiet mode for Agent-introduced Unread is on (#19545).
	HideAgentIntroducedUnread(ctx context.Context) bool
	// Hub is the connection to the hub the Live Activity's content is told on.
	Hub() ports.Hub
	// MachineName is the machine's name, its id when there is none.
	MachineName(id string) string
	// MutedAs is whether the user muted an agent, by its machine under the id the apps know, its session and its
	// space (empty: none known).
	MutedAs(machineID, sessionID, space string) bool
	// PruneRemovedFoldMachines drops the cross-machine fold entries of the machines the fleet no longer has.
	PruneRemovedFoldMachines()
	// TellCounts tells the hub the counts view when it changed (counts_view.go).
	TellCounts(v assistantwire.CountsView)
	// TellTrays tells the apps each conversation's tray that changed this round, from the round's agents, quiet
	// tasks' agents and cards (counts_view.go).
	TellTrays(agents, quiet []Input, ixs []proto.Interaction)
	// TodoCounts are the to-do list's counts as the manager last worked them out; none before it has.
	TodoCounts() opt.Option[assistantwire.TodoCounts]
	// TurnStarts says when the turn in progress of a "machine/session" started (zero: unknown), from one look at the
	// fleet's turns for a whole round.
	TurnStarts() func(key string) time.Time
}

// RoundReader reads a round's rows and visible cards. The caller must start a new read each round,
// even when reusing the previous round's row buffers.
type RoundReader interface {
	// DecoratedInto copies machine's decorated sessions into buf's array. An unreadable list is left out of the round.
	DecoratedInto(machine string, buf []proto.Session) []proto.Session
	// VisiblePendingCards are the pending cards as the apps see them (not the authoritative inventory the nodes are
	// told), oldest first, and which of them are the user's.
	VisiblePendingCards() ([]proto.Interaction, map[string]bool)
}

// Component is the live content on a Host, with the state the Service held before the move: what was told the hub
// last, and the round linkCovers and the root's tests work out between the loop's. A Service gets it at its first use
// (the root's fleetlive_wire.go).
type Component struct {
	host Host
	book liveBook
}

// New is the live content on h.
func New(h Host) *Component { return &Component{host: h} }
