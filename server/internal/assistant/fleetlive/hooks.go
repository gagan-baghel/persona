package fleetlive

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/proto"
)

// The live content's test hooks: what only the root's tests take of the component, because those tests still run it
// through the whole Service (the fake hub, the machines' lists, the cards) or check its rounds against the root's
// fixtures. Each goes when the last root test that uses it moves into this package (docs/server/architecture.md "The
// assistant root package"). The component's own code and tests keep its unexported names; a hook production code
// could name by accident can never be deleted.

// FleetRound is the round the root's tests keep from one of their rounds to the next, as Loop keeps its own.
type FleetRound = fleetRound

// FleetSnapshot computes the fleet from every machine's sessions and the pending interactions.
func (c *Component) FleetSnapshot() assistantwire.FleetState {
	agents, ixs, _ := c.fleetInputs()
	l := c.host.Lang(context.Background())
	c.book.roundMu.Lock()
	defer c.book.roundMu.Unlock()
	return c.book.round.buildFleet(l, agents, ixs)
}

// FleetInputs is fleetInputs.
func (c *Component) FleetInputs() ([]Input, []proto.Interaction, map[string]bool) {
	return c.fleetInputs()
}

// FleetInputsInto is fleetInputsInto.
func (c *Component) FleetInputsInto(kept map[string][]proto.Session) ([]Input, []proto.Interaction, map[string]bool) {
	return c.fleetInputsInto(kept)
}

// FleetInputsForRound is fleetInputsForRound.
func (c *Component) FleetInputsForRound(kept map[string][]proto.Session, quiet *[]Input) ([]Input, []proto.Interaction, map[string]bool) {
	return c.fleetInputsForRound(kept, quiet)
}

// TellLive is tellLive.
func (c *Component) TellLive(st assistantwire.FleetState) { c.tellLive(st) }

// BuildFleet is buildFleet.
func BuildFleet(agents []Input, ixs []proto.Interaction) assistantwire.FleetState {
	return buildFleet(agents, ixs)
}

// BuildFleetIn is buildFleetIn.
func BuildFleetIn(l i18n.Lang, agents []Input, ixs []proto.Interaction) assistantwire.FleetState {
	return buildFleetIn(l, agents, ixs)
}

// LinkAttention is linkAttention.
func LinkAttention(l i18n.Lang, agents []Input, ixs []proto.Interaction, told map[string]bool) link.Attention {
	return linkAttention(l, agents, ixs, told)
}

// HidingIntroducedRound is a round that leaves out agent-introduced unread rows, as the setting does.
func HidingIntroducedRound() *FleetRound { return &FleetRound{hideAgentIntroducedUnread: true} }

// BuildRound is the round's buildFleet.
func (r *fleetRound) BuildRound(l i18n.Lang, agents []Input, ixs []proto.Interaction) assistantwire.FleetState {
	return r.buildFleet(l, agents, ixs)
}

// LinkAndCounts is the round's linkAndCounts.
func (r *fleetRound) LinkAndCounts(l i18n.Lang, agents []Input, ixs []proto.Interaction, told map[string]bool, quiet []Input, todos opt.Option[assistantwire.TodoCounts]) (link.Attention, assistantwire.CountsView) {
	return r.linkAndCounts(l, agents, ixs, told, quiet, todos)
}
