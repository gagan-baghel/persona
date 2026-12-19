package custody

import (
	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Action is an operation a caller wants to perform on a target agent session (design section 3.3.3).
// The zero Action is invalid; only its constructors make one, and every method raises a defect on it.
type Action struct{ action uint8 }

// ActionList lists agents.
func ActionList() Action { return Action{action: 1} }

// ActionRead reads an agent's recent transcript.
func ActionRead() Action { return Action{action: 2} }

// ActionSend sends a message to an agent.
func ActionSend() Action { return Action{action: 3} }

// ActionModes changes an agent's model, effort, or permission mode.
func ActionModes() Action { return Action{action: 4} }

// ActionInterrupt stops an agent's running or confirmation-blocked turn.
func ActionInterrupt() Action { return Action{action: 5} }

// ActionArchive archives or restores an agent session.
func ActionArchive() Action { return Action{action: 6} }

// ActionClose archives and closes an idle agent session.
func ActionClose() Action { return Action{action: 7} }

// ActionForceClose closes a confirmation-blocked agent and rejects its pending confirmations.
func ActionForceClose() Action { return Action{action: 8} }

// ActionSupervise transfers or attaches supervision for an agent.
func ActionSupervise() Action { return Action{action: 9} }

// ActionVisitor is told which action was requested.
type ActionVisitor interface {
	VisitList()
	VisitRead()
	VisitSend()
	VisitModes()
	VisitInterrupt()
	VisitArchive()
	VisitClose()
	VisitForceClose()
	VisitSupervise()
}

// Accept tells v which action x is; the zero Action is a defect.
func (x Action) Accept(v ActionVisitor) {
	switch x.action {
	case 1:
		v.VisitList()
	case 2:
		v.VisitRead()
	case 3:
		v.VisitSend()
	case 4:
		v.VisitModes()
	case 5:
		v.VisitInterrupt()
	case 6:
		v.VisitArchive()
	case 7:
		v.VisitClose()
	case 8:
		v.VisitForceClose()
	case 9:
		v.VisitSupervise()
	default:
		defect.Raise("custody.Action.Accept", "the zero Action")
	}
}

func (x Action) known(where string) {
	var zero Action
	if x == zero {
		defect.Raise(where, "the zero Action")
	}
}

// Access is the result of Authorize: allowed directly, requires user confirmation, or defers to space default scope.
// The zero Access is invalid; Authorize never returns one, and every method raises a defect on it.
type Access struct{ access uint8 }

// AccessAllow allows the action directly without a user confirmation card.
func AccessAllow() Access { return Access{access: 1} }

// AccessConfirm requires explicit user confirmation because the caller is not on the target's chain.
func AccessConfirm() Access { return Access{access: 2} }

// AccessSpaceDefault defers read/list visibility to the caller's space default when the caller is not on the chain.
func AccessSpaceDefault() Access { return Access{access: 3} }

// AccessVisitor is told the authorization decision.
type AccessVisitor interface {
	VisitAllow()
	VisitConfirm()
	VisitSpaceDefault()
}

// Accept tells v which decision x is; the zero Access is a defect.
func (x Access) Accept(v AccessVisitor) {
	switch x.access {
	case 1:
		v.VisitAllow()
	case 2:
		v.VisitConfirm()
	case 3:
		v.VisitSpaceDefault()
	default:
		defect.Raise("custody.Access.Accept", "the zero Access")
	}
}

// Allows says whether the caller may perform the action directly without a user confirmation card.
func (x Access) Allows() bool {
	x.known("custody.Access.Allows")
	return x == AccessAllow()
}

// NeedsConfirm says whether the action requires user confirmation.
func (x Access) NeedsConfirm() bool {
	x.known("custody.Access.NeedsConfirm")
	return x == AccessConfirm()
}

// UsesSpaceDefault says whether read/list visibility falls back to the caller's space default.
func (x Access) UsesSpaceDefault() bool {
	x.known("custody.Access.UsesSpaceDefault")
	return x == AccessSpaceDefault()
}

func (x Access) known(where string) {
	var zero Access
	if x == zero {
		defect.Raise(where, "the zero Access")
	}
}

// Release is how a caller releases a dispatched agent: stop its turn, archive and close it, or force-close it
// while rejecting pending confirmations (design section 3.3.4). The zero Release is invalid; only its constructors
// make one, and every method raises a defect on it.
type Release struct{ release uint8 }

// ReleaseStop stops the current turn (working or waiting for permission) while keeping the session open.
func ReleaseStop() Release { return Release{release: 1} }

// ReleaseClose archives and closes an idle agent session on its computer.
func ReleaseClose() Release { return Release{release: 2} }

// ReleaseForceClose closes a confirmation-blocked agent and rejects its pending confirmations.
func ReleaseForceClose() Release { return Release{release: 3} }

// ReleaseVisitor is told which release mode was requested.
type ReleaseVisitor interface {
	VisitStop()
	VisitClose()
	VisitForceClose()
}

// Accept tells v which mode x is; the zero Release is a defect.
func (x Release) Accept(v ReleaseVisitor) {
	switch x.release {
	case 1:
		v.VisitStop()
	case 2:
		v.VisitClose()
	case 3:
		v.VisitForceClose()
	default:
		defect.Raise("custody.Release.Accept", "the zero Release")
	}
}

// ReleaseAction is the Action that Authorize checks for release mode m.
func ReleaseAction(m Release) Action {
	switch m.release {
	case 1:
		return ActionInterrupt()
	case 2:
		return ActionClose()
	case 3:
		return ActionForceClose()
	default:
		defect.Raise("custody.ReleaseAction", "the zero Release")
		return Action{}
	}
}

// Target identifies the agent session an Authorize check inspects, along with the space it runs in when known.
// The zero Target is invalid; NewTarget never makes one, and Authorize raises a defect on it.
type Target struct {
	agent agentref.Ref
	space opt.Option[SpaceID]
}

// NewTarget is the target agent session agent running in optional space. A zero agent is a defect.
func NewTarget(agent agentref.Ref, space opt.Option[SpaceID]) Target {
	var zero agentref.Ref
	if agent == zero {
		defect.Raise("custody.NewTarget", "the zero Ref")
	}
	return Target{agent: agent, space: space}
}

// TargetVisitor is told the target's agent ref and optional space.
type TargetVisitor interface {
	VisitTarget(agentref.Ref, opt.Option[SpaceID])
}

// Accept tells v the target's agent ref and optional space; the zero Target is a defect.
func (t Target) Accept(v TargetVisitor) {
	t.known("custody.Target.Accept")
	v.VisitTarget(t.agent, t.space)
}

func (t Target) known(where string) {
	var zero agentref.Ref
	if t.agent == zero {
		defect.Raise(where, "the zero Target")
	}
}

// Authorize decides whether caller may perform action on target under ledger l (design section 3.3.3):
//   - the main conversation is allowed every action;
//   - any party on target's resolved custody chain (dispatching agent ancestors, dispatching conversation, or the
//     lead of that conversation's space) is allowed every action;
//   - the lead of target's own space is allowed every action on any agent in that space;
//   - any other caller defers to space defaults for list/read and requires user confirmation for mutating actions.
func Authorize(l Ledger, caller Party, target Target, action Action) Access {
	l.known("custody.Authorize")
	if caller == nil {
		defect.Raise("custody.Authorize", "a nil Party")
	}
	target.known("custody.Authorize")
	action.known("custody.Authorize")
	if caller == PartyConversation(l.main) {
		return AccessAllow()
	}
	if chain, f := outcome.Unpack(Resolve(l, target.agent)); f == nil && chain.Covers(caller) {
		return AccessAllow()
	}
	spaceLeadAllowed := false
	target.space.Match(func(sp SpaceID) {
		if lead, ok := l.leads[sp]; ok && caller == PartyConversation(lead) {
			spaceLeadAllowed = true
		}
	}, func() {})
	if spaceLeadAllowed {
		return AccessAllow()
	}
	if action == ActionList() || action == ActionRead() {
		return AccessSpaceDefault()
	}
	return AccessConfirm()
}
