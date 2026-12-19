package links

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// State is the lifecycle governance state of a task link: suggested by an uncertain classifier,
// confirmed as authoritative, or rejected as a durable tombstone. The zero State is invalid and
// every method raises a defect on it.
type State struct{ state uint8 }

const (
	stateSuggested uint8 = iota + 1
	stateConfirmed
	stateRejected
)

// StateSuggested marks an inferred association that awaits owner confirmation and cannot trigger automation.
func StateSuggested() State { return State{state: stateSuggested} }

// StateConfirmed marks an authoritative association that permits automation side effects.
func StateConfirmed() State { return State{state: stateConfirmed} }

// StateRejected marks a durable tombstone that blocks automatic resurrection.
func StateRejected() State { return State{state: stateRejected} }

// ParseState decodes a persisted or wire lifecycle state.
func ParseState(raw string) (out outcome.Of[State, Fail]) {
	switch raw {
	case "suggested":
		return out.Ok(StateSuggested())
	case "confirmed":
		return out.Ok(StateConfirmed())
	case "rejected":
		return out.Ok(StateRejected())
	default:
		return out.Err(invalidValue("links.state.invalid", "state"))
	}
}

// StateVisitor handles each lifecycle state.
type StateVisitor interface {
	VisitSuggested()
	VisitConfirmed()
	VisitRejected()
}

// Accept visits the lifecycle state.
func (s State) Accept(v StateVisitor) {
	switch s.state {
	case stateSuggested:
		v.VisitSuggested()
	case stateConfirmed:
		v.VisitConfirmed()
	case stateRejected:
		v.VisitRejected()
	default:
		defect.Raise("links.State.Accept", "the zero State")
	}
}

// AllowsAutomation reports whether a link in state s may trigger automated forwarding, supervision wakes, or auto-filing.
// Only confirmed links allow automation; suggested and rejected links never do.
func (s State) AllowsAutomation() bool {
	if s.state == 0 {
		defect.Raise("links.State.AllowsAutomation", "the zero State")
	}
	return s.state == stateConfirmed
}

// IsSuggested reports whether s is suggested.
func (s State) IsSuggested() bool {
	if s.state == 0 {
		defect.Raise("links.State.IsSuggested", "the zero State")
	}
	return s.state == stateSuggested
}

// IsConfirmed reports whether s is confirmed.
func (s State) IsConfirmed() bool {
	if s.state == 0 {
		defect.Raise("links.State.IsConfirmed", "the zero State")
	}
	return s.state == stateConfirmed
}

// IsRejected reports whether s is a rejected tombstone.
func (s State) IsRejected() bool {
	if s.state == 0 {
		defect.Raise("links.State.IsRejected", "the zero State")
	}
	return s.state == stateRejected
}

// BlocksAutomaticWrite reports whether s forbids automatic writers from modifying or resurrecting the link.
func (s State) BlocksAutomaticWrite() bool {
	if s.state == 0 {
		defect.Raise("links.State.BlocksAutomaticWrite", "the zero State")
	}
	return s.state == stateRejected
}

// SourceKind identifies how a task link was discovered or created. The zero SourceKind is invalid and
// every method raises a defect on it.
type SourceKind struct{ sourceKind uint8 }

const (
	sourceManual uint8 = iota + 1
	sourceURL
	sourceJudge
	sourceForward
	sourceHandoff
	sourcePlan
	sourceBinding
)

// SourceKindManual is an explicit owner link, confirm, rebind, or undo action.
func SourceKindManual() SourceKind { return SourceKind{sourceKind: sourceManual} }

// SourceKindURL is a deterministic canonical URL or repository entity match.
func SourceKindURL() SourceKind { return SourceKind{sourceKind: sourceURL} }

// SourceKindJudge is a model-inferred Inbox-to-Task match.
func SourceKindJudge() SourceKind { return SourceKind{sourceKind: sourceJudge} }

// SourceKindForward is a link recorded alongside deterministic auto-forwarding.
func SourceKindForward() SourceKind { return SourceKind{sourceKind: sourceForward} }

// SourceKindHandoff is an explicit handoff link between an Inbox item and a task.
func SourceKindHandoff() SourceKind { return SourceKind{sourceKind: sourceHandoff} }

// SourceKindPlan is a link recorded when creating or updating a task from a plan or from-inbox flow.
func SourceKindPlan() SourceKind { return SourceKind{sourceKind: sourcePlan} }

// SourceKindBinding is a link mirrored from an external entity binding.
func SourceKindBinding() SourceKind { return SourceKind{sourceKind: sourceBinding} }

// ParseSourceKind decodes a persisted or wire link source kind.
func ParseSourceKind(raw string) (out outcome.Of[SourceKind, Fail]) {
	switch raw {
	case "manual":
		return out.Ok(SourceKindManual())
	case "url":
		return out.Ok(SourceKindURL())
	case "judge":
		return out.Ok(SourceKindJudge())
	case "forward":
		return out.Ok(SourceKindForward())
	case "handoff":
		return out.Ok(SourceKindHandoff())
	case "plan":
		return out.Ok(SourceKindPlan())
	case "binding":
		return out.Ok(SourceKindBinding())
	default:
		return out.Err(invalidValue("links.source_kind.invalid", "sourceKind"))
	}
}

// SourceKindVisitor handles each provenance source kind.
type SourceKindVisitor interface {
	VisitManual()
	VisitURL()
	VisitJudge()
	VisitForward()
	VisitHandoff()
	VisitPlan()
	VisitBinding()
}

// Accept visits the link's source kind.
func (k SourceKind) Accept(v SourceKindVisitor) {
	switch k.sourceKind {
	case sourceManual:
		v.VisitManual()
	case sourceURL:
		v.VisitURL()
	case sourceJudge:
		v.VisitJudge()
	case sourceForward:
		v.VisitForward()
	case sourceHandoff:
		v.VisitHandoff()
	case sourcePlan:
		v.VisitPlan()
	case sourceBinding:
		v.VisitBinding()
	default:
		defect.Raise("links.SourceKind.Accept", "the zero SourceKind")
	}
}

// IsAutomatic reports whether k defaults to automatic write authority that must respect rejected tombstones.
func (k SourceKind) IsAutomatic() bool {
	if k.sourceKind == 0 {
		defect.Raise("links.SourceKind.IsAutomatic", "the zero SourceKind")
	}
	return k.sourceKind == sourceJudge || k.sourceKind == sourceURL || k.sourceKind == sourceForward
}

// Authority distinguishes automatic background passes from explicit owner actions.
// The zero Authority is invalid and every method raises a defect on it.
type Authority struct{ authority uint8 }

const (
	authorityAutomatic uint8 = iota + 1
	authorityExplicit
)

// AuthorityAutomatic is a background matcher or classifier that must never resurrect rejected tombstones.
func AuthorityAutomatic() Authority { return Authority{authority: authorityAutomatic} }

// AuthorityExplicit is an explicit owner confirmation, link, rebind, undo, or plan action.
func AuthorityExplicit() Authority { return Authority{authority: authorityExplicit} }

// AuthorityVisitor handles each write authority.
type AuthorityVisitor interface {
	VisitAutomatic()
	VisitExplicit()
}

// Accept visits the write authority.
func (a Authority) Accept(v AuthorityVisitor) {
	switch a.authority {
	case authorityAutomatic:
		v.VisitAutomatic()
	case authorityExplicit:
		v.VisitExplicit()
	default:
		defect.Raise("links.Authority.Accept", "the zero Authority")
	}
}

// IsExplicit reports whether a represents explicit owner authority.
func (a Authority) IsExplicit() bool {
	if a.authority == 0 {
		defect.Raise("links.Authority.IsExplicit", "the zero Authority")
	}
	return a.authority == authorityExplicit
}

// Confidence records an optional classifier confidence tier for a link.
// The zero Confidence is invalid and every method raises a defect on it.
type Confidence struct{ confidence uint8 }

const (
	confidenceNone uint8 = iota + 1
	confidenceHigh
	confidenceMedium
	confidenceLow
)

// ConfidenceNone represents an unspecified or non-probabilistic confidence level.
func ConfidenceNone() Confidence { return Confidence{confidence: confidenceNone} }

// ConfidenceHigh represents a high-confidence match.
func ConfidenceHigh() Confidence { return Confidence{confidence: confidenceHigh} }

// ConfidenceMedium represents a medium-confidence match.
func ConfidenceMedium() Confidence { return Confidence{confidence: confidenceMedium} }

// ConfidenceLow represents a low-confidence match.
func ConfidenceLow() Confidence { return Confidence{confidence: confidenceLow} }

// ParseConfidence decodes a persisted or model confidence string.
func ParseConfidence(raw string) (out outcome.Of[Confidence, Fail]) {
	switch raw {
	case "":
		return out.Ok(ConfidenceNone())
	case "high":
		return out.Ok(ConfidenceHigh())
	case "medium":
		return out.Ok(ConfidenceMedium())
	case "low":
		return out.Ok(ConfidenceLow())
	default:
		return out.Err(invalidValue("links.confidence.invalid", "confidence"))
	}
}

// ConfidenceVisitor handles each confidence level.
type ConfidenceVisitor interface {
	VisitNone()
	VisitHigh()
	VisitMedium()
	VisitLow()
}

// Accept visits the confidence level.
func (c Confidence) Accept(v ConfidenceVisitor) {
	switch c.confidence {
	case confidenceNone:
		v.VisitNone()
	case confidenceHigh:
		v.VisitHigh()
	case confidenceMedium:
		v.VisitMedium()
	case confidenceLow:
		v.VisitLow()
	default:
		defect.Raise("links.Confidence.Accept", "the zero Confidence")
	}
}

// StrongerThan reports whether c represents a strictly higher confidence tier than other (high > medium > low > none).
func (c Confidence) StrongerThan(other Confidence) bool {
	return c.strength() > other.strength()
}

func (c Confidence) strength() uint8 {
	switch c.confidence {
	case confidenceNone:
		return 0
	case confidenceLow:
		return 1
	case confidenceMedium:
		return 2
	case confidenceHigh:
		return 3
	default:
		defect.Raise("links.Confidence.StrongerThan", "the zero Confidence")
		return 0
	}
}

// TransitionKind classifies the outcome of evaluating a link governance rule.
// The zero TransitionKind is invalid and Accept raises a defect on it.
type TransitionKind struct{ transitionKind uint8 }

const (
	transitionApply uint8 = iota + 1
	transitionPromote
	transitionRevive
	transitionReject
	transitionKeepConfirmed
	transitionBlockedByTombstone
)

// TransitionKindApply writes a new link or updates an equivalent state.
func TransitionKindApply() TransitionKind { return TransitionKind{transitionKind: transitionApply} }

// TransitionKindPromote upgrades a suggested link to confirmed.
func TransitionKindPromote() TransitionKind { return TransitionKind{transitionKind: transitionPromote} }

// TransitionKindRevive explicitly restores a rejected tombstone to confirmed.
func TransitionKindRevive() TransitionKind { return TransitionKind{transitionKind: transitionRevive} }

// TransitionKindReject records or keeps a rejected tombstone.
func TransitionKindReject() TransitionKind { return TransitionKind{transitionKind: transitionReject} }

// TransitionKindKeepConfirmed refuses an automatic write or downgrade on an already confirmed link.
func TransitionKindKeepConfirmed() TransitionKind {
	return TransitionKind{transitionKind: transitionKeepConfirmed}
}

// TransitionKindBlockedByTombstone refuses an automatic write against a rejected tombstone.
func TransitionKindBlockedByTombstone() TransitionKind {
	return TransitionKind{transitionKind: transitionBlockedByTombstone}
}

// TransitionKindVisitor handles each transition outcome kind.
type TransitionKindVisitor interface {
	VisitApply()
	VisitPromote()
	VisitRevive()
	VisitReject()
	VisitKeepConfirmed()
	VisitBlockedByTombstone()
}

// Accept visits the transition kind.
func (k TransitionKind) Accept(v TransitionKindVisitor) {
	switch k.transitionKind {
	case transitionApply:
		v.VisitApply()
	case transitionPromote:
		v.VisitPromote()
	case transitionRevive:
		v.VisitRevive()
	case transitionReject:
		v.VisitReject()
	case transitionKeepConfirmed:
		v.VisitKeepConfirmed()
	case transitionBlockedByTombstone:
		v.VisitBlockedByTombstone()
	default:
		defect.Raise("links.TransitionKind.Accept", "the zero TransitionKind")
	}
}

// RejectionChange says how a transition modifies rejected_at.
// The zero RejectionChange is invalid and Accept raises a defect on it.
type RejectionChange struct{ rejectionChange uint8 }

const (
	rejectionKeep uint8 = iota + 1
	rejectionSet
	rejectionClear
)

// RejectionChangeKeep leaves rejected_at unchanged.
func RejectionChangeKeep() RejectionChange { return RejectionChange{rejectionChange: rejectionKeep} }

// RejectionChangeSet records rejected_at if not already set.
func RejectionChangeSet() RejectionChange { return RejectionChange{rejectionChange: rejectionSet} }

// RejectionChangeClear clears rejected_at back to NULL.
func RejectionChangeClear() RejectionChange { return RejectionChange{rejectionChange: rejectionClear} }

// RejectionChangeVisitor handles each rejected_at transition directive.
type RejectionChangeVisitor interface {
	VisitKeepRejection()
	VisitSetRejection()
	VisitClearRejection()
}

// Accept visits the rejection timestamp directive.
func (r RejectionChange) Accept(v RejectionChangeVisitor) {
	switch r.rejectionChange {
	case rejectionKeep:
		v.VisitKeepRejection()
	case rejectionSet:
		v.VisitSetRejection()
	case rejectionClear:
		v.VisitClearRejection()
	default:
		defect.Raise("links.RejectionChange.Accept", "the zero RejectionChange")
	}
}
