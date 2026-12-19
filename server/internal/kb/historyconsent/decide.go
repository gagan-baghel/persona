package historyconsent

import (
	"slices"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Command is one consent action asked of a plan: refresh the listed chats from the source, record the owner's
// approval of what the selection reads now, or take the approval back. The zero Command is nil; Decide raises a
// defect on it.
type Command interface {
	decide(p Plan) outcome.Of[Decided, Fail]
}

// Event is what a consent decision changed. The zero Event is nil; only Decide makes one.
type Event interface {
	Accept(v EventVisitor)
	eventMarker()
}

// EventVisitor is told what a decision changed.
type EventVisitor interface {
	VisitRegenerated(at instant.Instant)
	VisitApproved(at instant.Instant)
	VisitRevoked()
}

// regeneratedEvent says the list was laid over the plan at at.
type regeneratedEvent struct{ at instant.Instant }

func (e regeneratedEvent) Accept(v EventVisitor) { v.VisitRegenerated(e.at) }
func (regeneratedEvent) eventMarker()            {}

// approvedEvent says the owner approved the current reads at at.
type approvedEvent struct{ at instant.Instant }

func (e approvedEvent) Accept(v EventVisitor) { v.VisitApproved(e.at) }
func (approvedEvent) eventMarker()            {}

// revokedEvent says the approval was taken back.
type revokedEvent struct{}

func (revokedEvent) Accept(v EventVisitor) { v.VisitRevoked() }
func (revokedEvent) eventMarker()          {}

// regenerateCommand lays a fresh source list over the plan.
type regenerateCommand struct {
	list []PlanChat
	at   instant.Instant
}

// NewRegenerateCommand is the command that lays list (the source's current chats, mapped to consent values) over the
// plan at at. Chats the list no longer carries stay (a search may still find them); matching chats take the list's
// facts; new chats are appended.
func NewRegenerateCommand(list []PlanChat, at instant.Instant) Command {
	return regenerateCommand{list: list, at: at}
}

func (c regenerateCommand) decide(p Plan) (out outcome.Of[Decided, Fail]) {
	p.known("historyconsent.Decide")
	return out.Ok(decided(evolveRegenerate(p, c.list, c.at), regeneratedEvent{at: c.at}))
}

type discoveryCommand struct {
	prior    Count
	defaults CurrentReads
}

// NewDiscoveryCommand completes a staged refresh using the reviewed default reads.
// Only the appended suffix is eligible. Previously excluded chats lack an
// approval too, but must never inherit the discovery rule.
func NewDiscoveryCommand(prior Count, defaults CurrentReads) Command {
	return discoveryCommand{prior: prior, defaults: defaults}
}

func (c discoveryCommand) decide(p Plan) (out outcome.Of[Decided, Fail]) {
	p.known("historyconsent.Decide")
	next := p
	if p.IsApproved() && c.prior.count < len(p.chats) {
		p.unlisted.Match(func(scope Read) {
			if !scope.IsRead() || scope.IsWhole() || !scope.IsPersonal() {
				return
			}
			next.approvals = slices.Clone(p.approvals)
			for _, chat := range p.chats[c.prior.count:] {
				need, ok := c.defaults.forChat(chat.id)
				if ok && need.IsRead() && need.IsPersonal() && !need.IsWhole() && scope.Covers(need) {
					next.approvals = append(next.approvals, NewApproval(chat.id, need))
				}
			}
		}, func() {})
	}
	return out.Ok(decided(next, regeneratedEvent{at: p.generatedAt}))
}

// approveCommand records the owner's approval of the current reads at at.
type approveCommand struct {
	reads CurrentReads
	at    instant.Instant
}

// NewApproveCommand is the command that approves what the selection reads of the plan's chats now.
func NewApproveCommand(reads CurrentReads, at instant.Instant) Command {
	return approveCommand{reads: reads, at: at}
}

func (c approveCommand) decide(p Plan) (out outcome.Of[Decided, Fail]) {
	p.known("historyconsent.Decide")
	return out.Ok(decided(evolveApprove(p, c.reads, c.at), approvedEvent{at: c.at}))
}

// revokeCommand takes the approval back; the plan's chats and list stay.
type revokeCommand struct{}

// CommandRevoke is the command that takes the owner's approval back (a widening the owner must see first, a stop, or
// the owner's own action).
func CommandRevoke() Command { return revokeCommand{} }

func (revokeCommand) decide(p Plan) (out outcome.Of[Decided, Fail]) {
	p.known("historyconsent.Decide")
	return out.Ok(decided(evolveRevoke(p), revokedEvent{}))
}

// Decided is a plan after a command, with the event that took it there. The zero Decided is no decision; only Decide
// makes one, and Accept raises a defect on it.
type Decided struct {
	plan   Plan
	events []Event
}

// DecidedVisitor is told the plan as decided, then the event.
type DecidedVisitor interface {
	VisitDecidedPlan(Plan)
	VisitEvent(Event)
}

// Accept tells v the decided plan and its event.
func (d Decided) Accept(v DecidedVisitor) {
	d.known("historyconsent.Decided.Accept")
	v.VisitDecidedPlan(d.plan)
	for _, e := range d.events {
		v.VisitEvent(e)
	}
}

func (d Decided) known(op string) {
	if len(d.events) == 0 {
		defect.Raise(op, "the zero Decided")
	}
}

// Decide applies cmd to p and returns the next plan with its event.
func Decide(p Plan, cmd Command) (out outcome.Of[Decided, Fail]) {
	p.known("historyconsent.Decide")
	if cmd == nil {
		defect.Raise("historyconsent.Decide", "the zero Command")
	}
	return cmd.decide(p)
}

// decided bundles the evolved plan with its event.
func decided(p Plan, e Event) Decided { return Decided{plan: p, events: []Event{e}} }

// evolveRegenerate is the list-overlay transition (the rule the old Plan.Regenerate carried). It clones the chat
// slice so the plan handed in keeps its array.
func evolveRegenerate(p Plan, list []PlanChat, at instant.Instant) Plan {
	chats := slices.Clone(p.chats)
	for _, c := range list {
		if c.id == (ChatID{}) {
			continue
		}
		idx := -1
		for i := range chats {
			if chats[i].id == c.id {
				idx = i
				break
			}
		}
		if idx >= 0 {
			chats[idx] = c
		} else {
			chats = append(chats, c)
		}
	}
	p.chats = chats
	p.generatedAt = at
	return p
}

// evolveApprove is the approval transition: record the reads of every chat read now and the unlisted group's read.
func evolveApprove(p Plan, reads CurrentReads, at instant.Instant) Plan {
	p.approvedAt = opt.Some(at)
	approvals := make([]Approval, 0, len(p.chats))
	for _, c := range p.chats {
		if need, ok := reads.forChat(c.id); ok && need.IsRead() {
			approvals = append(approvals, NewApproval(c.id, need))
		}
	}
	p.approvals = approvals
	// The unlisted approval is recorded even when the group reads nothing now: the record's presence is what the
	// widening comparison checks against (the stored pointer was always written).
	p.unlisted = opt.Some(reads.unlisted)
	return p
}

// evolveRevoke is the approval-removal transition.
func evolveRevoke(p Plan) Plan {
	p.approvedAt = opt.None[instant.Instant]()
	p.approvals = nil
	p.unlisted = opt.None[Read]()
	return p
}
