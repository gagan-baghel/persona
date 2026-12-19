package agenthighlights

import (
	"slices"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/domainkit/slot"
)

// Candidate is one session with all signals needed for Highlights eligibility, tiering, and scoring.
// The zero Candidate is no candidate; only Build makes one, and NewCandidates raises a defect on it.
type Candidate struct {
	ref           agentref.Ref
	at            slot.Slot
	tie           TieKey
	role          Role
	archive       Archive
	lineage       Lineage
	visibility    Visibility
	activity      Activity
	needsYou      NeedsYou
	viewRank      ViewRank
	muting        Muting
	pin           Pin
	quiet         Quiet
	woke          Woke
	openEMA       OpenEMA
	todo          Todo
	direction     Direction
	delegation    Delegation
	updatedAt     instant.Instant
	lastOpenedAt  instant.Instant
	lastUserMsgAt instant.Instant
	seenAt        instant.Instant
}

// CandidateIdentityStep is the first stage of Candidate construction. The zero CandidateIdentityStep is a skipped stage refused by Build.
type CandidateIdentityStep struct{ candidateIdentityStep Candidate }

// CandidateStateStep is the second stage of Candidate construction. The zero CandidateStateStep is a skipped stage refused by Build.
type CandidateStateStep struct{ candidateStateStep Candidate }

// CandidateSignalsStep is the third stage of Candidate construction. The zero CandidateSignalsStep is a skipped stage refused by Build.
type CandidateSignalsStep struct{ candidateSignalsStep Candidate }

// CandidateContextStep is the fourth stage of Candidate construction. The zero CandidateContextStep is a skipped stage refused by Build.
type CandidateContextStep struct{ candidateContextStep Candidate }

// CandidateTimesStep is the fifth stage of Candidate construction. The zero CandidateTimesStep is a skipped stage refused by Build.
type CandidateTimesStep struct{ candidateTimesStep Candidate }

// CandidateBuilder is the final stage of Candidate construction. The zero CandidateBuilder is a skipped stage refused by Build.
type CandidateBuilder struct{ candidateBuilder Candidate }

// NewCandidateBuilder starts building a Candidate for session ref at adapter slot at with deterministic tie key tie.
func NewCandidateBuilder(ref agentref.Ref, at slot.Slot, tie TieKey) CandidateIdentityStep {
	return CandidateIdentityStep{candidateIdentityStep: Candidate{ref: ref, at: at, tie: tie}}
}

// Identity sets the session's eligibility traits (role, archive status, lineage, visibility).
func (s CandidateIdentityStep) Identity(role Role, archive Archive, lineage Lineage, visibility Visibility) CandidateStateStep {
	c := s.candidateIdentityStep
	c.role, c.archive, c.lineage, c.visibility = role, archive, lineage, visibility
	return CandidateStateStep{candidateStateStep: c}
}

// State sets the session's operational activity, authoritative needs-you status, view rank, and muting.
func (s CandidateStateStep) State(activity Activity, needsYou NeedsYou, rank ViewRank, muting Muting) CandidateSignalsStep {
	c := s.candidateStateStep
	c.activity, c.needsYou, c.viewRank, c.muting = activity, needsYou, rank, muting
	return CandidateSignalsStep{candidateSignalsStep: c}
}

// Signals sets pinning, background-noise flags, and visit-frequency EMA.
func (s CandidateSignalsStep) Signals(pin Pin, quiet Quiet, woke Woke, ema OpenEMA) CandidateContextStep {
	c := s.candidateSignalsStep
	c.pin, c.quiet, c.woke, c.openEMA = pin, quiet, woke, ema
	return CandidateContextStep{candidateContextStep: c}
}

// Context sets the session's open to-do link, standing direction membership, and whether Persona supervises it.
func (s CandidateContextStep) Context(todo Todo, direction Direction, delegation Delegation) CandidateTimesStep {
	c := s.candidateContextStep
	c.todo, c.direction, c.delegation = todo, direction, delegation
	return CandidateTimesStep{candidateTimesStep: c}
}

// Times sets the session's update, real open, user message, and read-receipt timestamps (any may be unknown).
func (s CandidateTimesStep) Times(updated, opened, userMsg, seen instant.Instant) CandidateBuilder {
	c := s.candidateTimesStep
	c.updatedAt, c.lastOpenedAt, c.lastUserMsgAt, c.seenAt = updated, opened, userMsg, seen
	return CandidateBuilder{candidateBuilder: c}
}

// Build returns the validated Candidate, or every missing required part in order.
func (b CandidateBuilder) Build() (out outcome.Of[Candidate, Fail]) {
	c := b.candidateBuilder
	var parts []fail.Invalid
	var noRef agentref.Ref
	parts = appendWrong(parts, c.ref != noRef, "agenthighlights.candidate.no_ref", "ref")
	parts = appendWrong(parts, c.tie != (TieKey{}), "agenthighlights.candidate.no_tie_key", "tieKey")
	parts = appendWrong(parts, c.role != (Role{}), "agenthighlights.candidate.no_role", "role")
	parts = appendWrong(parts, c.archive != (Archive{}), "agenthighlights.candidate.no_archive", "archive")
	parts = appendWrong(parts, c.lineage != (Lineage{}), "agenthighlights.candidate.no_lineage", "lineage")
	parts = appendWrong(parts, c.visibility != (Visibility{}), "agenthighlights.candidate.no_visibility", "visibility")
	parts = appendWrong(parts, c.activity != (Activity{}), "agenthighlights.candidate.no_activity", "activity")
	parts = appendWrong(parts, c.needsYou != (NeedsYou{}), "agenthighlights.candidate.no_needs_you", "needsYou")
	parts = appendWrong(parts, c.muting != (Muting{}), "agenthighlights.candidate.no_muting", "muting")
	parts = appendWrong(parts, c.pin != (Pin{}), "agenthighlights.candidate.no_pin", "pin")
	parts = appendWrong(parts, c.quiet != (Quiet{}), "agenthighlights.candidate.no_quiet", "quiet")
	parts = appendWrong(parts, c.woke != (Woke{}), "agenthighlights.candidate.no_woke", "woke")
	parts = appendWrong(parts, c.todo != (Todo{}), "agenthighlights.candidate.no_todo", "todo")
	parts = appendWrong(parts, c.direction != (Direction{}), "agenthighlights.candidate.no_direction", "direction")
	parts = appendWrong(parts, c.delegation != (Delegation{}), "agenthighlights.candidate.no_delegation", "delegation")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(c)
}

func (c Candidate) known(op string) {
	if c.role == (Role{}) {
		defect.Raise(op, "the zero Candidate")
	}
}

// Candidates is an immutable set of validated sessions handed to Rank. The zero Candidates is empty, a real set.
type Candidates struct{ candidates []Candidate }

// NewCandidates copies list after verifying every element is a valid non-zero Candidate.
func NewCandidates(list []Candidate) Candidates {
	for i := range list {
		list[i].known("agenthighlights.NewCandidates")
	}
	return Candidates{candidates: slices.Clone(list)}
}
