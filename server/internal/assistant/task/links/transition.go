package links

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// InitialState returns the initial lifecycle state for a newly recorded source kind:
// fuzzy model judgment starts as suggested; manual, plan, handoff, binding, url, and forward start as confirmed.
func InitialState(source SourceKind) State {
	if source == (SourceKind{}) {
		defect.Raise("links.InitialState", "the zero SourceKind")
	}
	if source == SourceKindJudge() {
		return StateSuggested()
	}
	return StateConfirmed()
}

// DefaultAuthority returns the write authority implied by source: judge, url, and forward are automatic
// and obey tombstones; manual, handoff, plan, and binding are explicit owner actions.
func DefaultAuthority(source SourceKind) Authority {
	if source == (SourceKind{}) {
		defect.Raise("links.DefaultAuthority", "the zero SourceKind")
	}
	if source.IsAutomatic() {
		return AuthorityAutomatic()
	}
	return AuthorityExplicit()
}

// Transition is the pure decision produced by evaluating a task link governance rule.
// The zero Transition is invalid and every method raises a defect on it.
type Transition struct {
	kind       TransitionKind
	state      State
	source     SourceKind
	confidence Confidence
	rejection  RejectionChange
}

// TransitionVisitor receives the resulting state, provenance, confidence, and rejection-timestamp change.
type TransitionVisitor interface {
	VisitTransition(state State, source SourceKind, confidence Confidence, rejection RejectionChange)
}

// Accept tells v the transition's resulting lifecycle attributes.
func (t Transition) Accept(v TransitionVisitor) {
	if t.kind == (TransitionKind{}) {
		defect.Raise("links.Transition.Accept", "the zero Transition")
	}
	v.VisitTransition(t.state, t.source, t.confidence, t.rejection)
}

// ShouldWrite reports whether the transition should persist a change.
func (t Transition) ShouldWrite() bool {
	if t.kind == (TransitionKind{}) {
		defect.Raise("links.Transition.ShouldWrite", "the zero Transition")
	}
	return t.kind != TransitionKindBlockedByTombstone() && t.kind != TransitionKindKeepConfirmed()
}

// BlockedByTombstone reports whether an automatic write was refused because a rejected tombstone exists.
func (t Transition) BlockedByTombstone() bool {
	if t.kind == (TransitionKind{}) {
		defect.Raise("links.Transition.BlockedByTombstone", "the zero Transition")
	}
	return t.kind == TransitionKindBlockedByTombstone()
}

// PreservedConfirmed reports whether an automatic write or downgrade was refused because the link is already confirmed.
func (t Transition) PreservedConfirmed() bool {
	if t.kind == (TransitionKind{}) {
		defect.Raise("links.Transition.PreservedConfirmed", "the zero Transition")
	}
	return t.kind == TransitionKindKeepConfirmed()
}

// ClearsRejection reports whether the transition clears rejected_at back to NULL.
func (t Transition) ClearsRejection() bool {
	if t.kind == (TransitionKind{}) {
		defect.Raise("links.Transition.ClearsRejection", "the zero Transition")
	}
	return t.rejection == RejectionChangeClear()
}

// SetsRejection reports whether the transition records a rejection tombstone timestamp.
func (t Transition) SetsRejection() bool {
	if t.kind == (TransitionKind{}) {
		defect.Raise("links.Transition.SetsRejection", "the zero Transition")
	}
	return t.rejection == RejectionChangeSet()
}

// AllowsAutomation reports whether the resulting link state permits automation side effects.
func (t Transition) AllowsAutomation() bool {
	if t.kind == (TransitionKind{}) {
		defect.Raise("links.Transition.AllowsAutomation", "the zero Transition")
	}
	return t.state.AllowsAutomation()
}

// DecideUpsert evaluates inserting or updating a link given any existing state, source kind, authority, and confidence.
func DecideUpsert(current opt.Option[State], source SourceKind, authority Authority, confidence Confidence) Transition {
	if source == (SourceKind{}) {
		defect.Raise("links.DecideUpsert", "the zero SourceKind")
	}
	if authority == (Authority{}) {
		defect.Raise("links.DecideUpsert", "the zero Authority")
	}
	if confidence == (Confidence{}) {
		defect.Raise("links.DecideUpsert", "the zero Confidence")
	}
	target := InitialState(source)
	if authority.IsExplicit() {
		target = StateConfirmed()
	}
	return opt.Fold(current, func(cur State) Transition {
		if cur == (State{}) {
			defect.Raise("links.DecideUpsert", "the zero State")
		}
		if cur.IsRejected() {
			if !authority.IsExplicit() {
				return Transition{
					kind:       TransitionKindBlockedByTombstone(),
					state:      StateRejected(),
					source:     source,
					confidence: confidence,
					rejection:  RejectionChangeKeep(),
				}
			}
			return Transition{
				kind:       TransitionKindRevive(),
				state:      StateConfirmed(),
				source:     source,
				confidence: confidence,
				rejection:  RejectionChangeClear(),
			}
		}
		if cur.IsConfirmed() {
			if !authority.IsExplicit() || target.IsSuggested() {
				return Transition{
					kind:       TransitionKindKeepConfirmed(),
					state:      StateConfirmed(),
					source:     source,
					confidence: confidence,
					rejection:  RejectionChangeKeep(),
				}
			}
			return Transition{
				kind:       TransitionKindApply(),
				state:      StateConfirmed(),
				source:     source,
				confidence: confidence,
				rejection:  RejectionChangeClear(),
			}
		}
		if target.IsConfirmed() {
			return Transition{
				kind:       TransitionKindPromote(),
				state:      StateConfirmed(),
				source:     source,
				confidence: confidence,
				rejection:  RejectionChangeClear(),
			}
		}
		return Transition{
			kind:       TransitionKindApply(),
			state:      StateSuggested(),
			source:     source,
			confidence: confidence,
			rejection:  RejectionChangeKeep(),
		}
	}, func() Transition {
		return Transition{
			kind:       TransitionKindApply(),
			state:      target,
			source:     source,
			confidence: confidence,
			rejection:  RejectionChangeKeep(),
		}
	})
}

// DecideConfirm explicitly promotes a suggested, rejected, or missing link to confirmed and clears rejected_at.
func DecideConfirm(current opt.Option[State], source SourceKind, confidence Confidence) Transition {
	return DecideUpsert(current, source, AuthorityExplicit(), confidence)
}

// DecideReject transitions any link state (including a missing row) into a durable rejected tombstone.
func DecideReject(current opt.Option[State]) Transition {
	return opt.Fold(current, func(cur State) Transition {
		if cur == (State{}) {
			defect.Raise("links.DecideReject", "the zero State")
		}
		rejection := RejectionChangeSet()
		if cur.IsRejected() {
			rejection = RejectionChangeKeep()
		}
		return Transition{
			kind:       TransitionKindReject(),
			state:      StateRejected(),
			source:     SourceKindManual(),
			confidence: ConfidenceNone(),
			rejection:  rejection,
		}
	}, func() Transition {
		return Transition{
			kind:       TransitionKindReject(),
			state:      StateRejected(),
			source:     SourceKindManual(),
			confidence: ConfidenceNone(),
			rejection:  RejectionChangeSet(),
		}
	})
}
