package closeoutgate

import "fmt"

// DoneScope is the decided binding channel for one done_evidence disposition
// during a findings review. Fields stay unexported with accessors so the
// package adds no exported-field record.
type DoneScope struct {
	appendCriterion   bool
	markScoped        bool
	skipContradiction bool
}

// PlanDoneScope decides what the review write boundary should do with a
// done_evidence disposition on an open task:
//   - contradictory (a met:false check exists): the gap report owns it, so
//     the write loop skips the auto-scope mutation;
//   - next already a done_when criterion: record the supervisor check only;
//   - capacity remains: append the exact next action to done_when;
//   - done_when is full: bind the evidence to the finding (finding-scoped).
func PlanDoneScope(nextAlreadyScoped, capacityAvailable, contradictory bool) DoneScope {
	return PlanDoneScopeForClosed(nextAlreadyScoped, capacityAvailable, false, contradictory)
}

// PlanDoneScopeForClosed extends PlanDoneScope for already-closed parent tasks
// whose brief (done_when) is frozen: when briefClosed is true and next is not
// already in done_when, it binds evidence directly to the finding instead of
// mutating done_when.
func PlanDoneScopeForClosed(nextAlreadyScoped, capacityAvailable, briefClosed, contradictory bool) DoneScope {
	d := DoneScope{}
	switch {
	case contradictory:
		d.skipContradiction = true
	case nextAlreadyScoped:
	case briefClosed:
		d.markScoped = true
	case capacityAvailable:
		d.appendCriterion = true
	default:
		d.markScoped = true
	}
	return d
}

// FindingsReviewReply formats the tool reply after recording a findings review.
func FindingsReviewReply(version uint64, closed bool) string {
	if closed {
		return fmt.Sprintf("Recorded investigation findings review version %d. The task remains closed.", version)
	}
	return fmt.Sprintf("Recorded investigation findings review version %d. The task state stays open for its next review.", version)
}

// AppendCriterion reports whether the exact next action should be appended.
func (d DoneScope) AppendCriterion() bool { return d.appendCriterion }

// MarkScoped reports whether the evidence should be bound to the finding.
func (d DoneScope) MarkScoped() bool { return d.markScoped }

// Skip reports whether the mutation is left to the gap report.
func (d DoneScope) Skip() bool { return d.skipContradiction }
