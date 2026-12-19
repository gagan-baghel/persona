package stallpolicy

import (
	"time"
)

// Deadline sources, matching the root package's plan-task provenance.
const (
	SourceExplicit = "explicit" // task_plan's due
	SourceKept     = "kept"     // the reused to-do's own deadline
	SourceAuto     = "auto"     // derived from the estimate
)

// AutoDueMin / AutoDueMax bound the estimate-derived deadline.
var (
	AutoDueMin = 2 * time.Hour
	AutoDueMax = 48 * time.Hour
)

// DefaultEstimateMinutes is the estimate used when a task carries none.
const DefaultEstimateMinutes = 60

// AutoDueSpan is how long after its start a task with estimate expect (minutes;
// 0 for the default) is due: twice the estimate, within [AutoDueMin, AutoDueMax].
func AutoDueSpan(expect int) time.Duration {
	if expect <= 0 {
		expect = DefaultEstimateMinutes
	}
	return min(max(2*time.Duration(expect)*time.Minute, AutoDueMin), AutoDueMax)
}

// AgentLink is the round evidence the deadline anchor needs from one linked
// Agent.
type AgentLink struct {
	linkedAt time.Time
	active   bool
}

// NewAgentLink builds a link.
func NewAgentLink(linkedAt time.Time, active bool) AgentLink {
	return AgentLink{linkedAt: linkedAt, active: active}
}

// RoundInput is the to-do's round evidence.
type RoundInput struct {
	reopenedAt *time.Time
	resumedAt  *time.Time
	agents     []AgentLink
}

// NewRoundInput starts an empty round input.
func NewRoundInput() RoundInput { return RoundInput{} }

func (r RoundInput) WithReopened(at *time.Time) RoundInput {
	r.reopenedAt = at
	return r
}

func (r RoundInput) WithResumed(at *time.Time) RoundInput {
	r.resumedAt = at
	return r
}

func (r RoundInput) AddAgent(a AgentLink) RoundInput {
	r.agents = append(r.agents, a)
	return r
}

// RoundAnchor is when the current work round began: a reopen, a resume stamp, or
// the link time of the newest active Agent. The zero time means no evidence.
func RoundAnchor(in RoundInput) time.Time {
	var anchor time.Time
	consider := func(at time.Time) {
		if at.After(anchor) {
			anchor = at
		}
	}
	if in.reopenedAt != nil {
		consider(in.reopenedAt.UTC())
	}
	if in.resumedAt != nil {
		consider(in.resumedAt.UTC())
	}
	for _, a := range in.agents {
		if a.active {
			consider(a.linkedAt.UTC())
		}
	}
	return anchor
}

// ResetDue is the fresh estimate-derived deadline for the current round. ok is
// false when no round anchor is known. The result is truncated to the minute,
// as applyPlanTaskDue stores it.
func ResetDue(in RoundInput, expectMinutes int) (time.Time, bool) {
	anchor := RoundAnchor(in)
	if anchor.IsZero() {
		return time.Time{}, false
	}
	return anchor.Add(AutoDueSpan(expectMinutes)).UTC().Truncate(time.Minute), true
}

// PlanRecord is one plan task's deadline provenance, flattened from the root
// PlanTask.
type PlanRecord struct {
	todoID    string
	source    string
	due       string
	createdAt time.Time
}

// NewPlanRecord builds a provenance record.
func NewPlanRecord(todoID, source, due string, createdAt time.Time) PlanRecord {
	return PlanRecord{todoID: todoID, source: source, due: due, createdAt: createdAt}
}

func (p PlanRecord) TodoID() string       { return p.todoID }
func (p PlanRecord) Source() string       { return p.source }
func (p PlanRecord) Due() string          { return p.due }
func (p PlanRecord) CreatedAt() time.Time { return p.createdAt }

// NewestRecord returns the newest plan record for todoID. The owner's latest
// commitment wins: an older auto record must not override a later explicit/kept
// one carrying the same moment.
func NewestRecord(plans []PlanRecord, todoID string) (PlanRecord, bool) {
	var best PlanRecord
	found := false
	for _, p := range plans {
		if p.todoID != todoID {
			continue
		}
		if !found || p.createdAt.After(best.createdAt) {
			best, found = p, true
		}
	}
	return best, found
}

// IsHubDerived reports whether the to-do's stored deadline is the hub's
// estimate-derived one: the newest plan record for the to-do is auto and records
// the very same deadline string. A later explicit/kept record (even with the
// same value) makes it committed and is never moved.
func IsHubDerived(storedDue string, plans []PlanRecord, todoID string) bool {
	if storedDue == "" {
		return false
	}
	rec, ok := NewestRecord(plans, todoID)
	return ok && rec.source == SourceAuto && rec.due == storedDue
}

// CurrentTask is the to-do's task record in its current plan.
type CurrentTask struct {
	todoID string
	source string
	due    string
}

// NewCurrentTask builds the current-plan task view.
func NewCurrentTask(todoID, source, due string) CurrentTask {
	return CurrentTask{todoID: todoID, source: source, due: due}
}

// CarryDueSource returns the provenance a re-dispatched task inherits from its
// predecessor: a known source is preserved; anything else defaults to kept.
func CarryDueSource(prev string) string {
	switch prev {
	case SourceAuto, SourceExplicit, SourceKept:
		return prev
	default:
		return SourceKept
	}
}

// OwnerDueCommit classifies an owner/API due edit landing on the unified edit path.
// The hub's own estimate-derived deadline (auto=true) keeps auto provenance so a
// later round may reset it; every other SetDue is an owner commitment marked
// explicit and mirrored to the stored deadline string, which is "" when the owner
// clears the deadline (so a takeover neither carries auto nor re-derives one).
func OwnerDueCommit(set, auto bool, stored string) (source, due string, commit bool) {
	if !set || auto {
		return "", "", false
	}
	return SourceExplicit, stored, true
}

// EffectiveCurrentDue applies the round reset only when the current plan task is
// the hub-derived auto record carrying the stored deadline. An explicit/kept
// current record is the owner's latest commitment and is never moved.
func EffectiveCurrentDue(stored time.Time, storedString string, cur CurrentTask, round RoundInput, expect int) time.Time {
	if stored.IsZero() {
		return time.Time{}
	}
	if cur.source != SourceAuto || cur.due != storedString {
		return stored
	}
	if reset, ok := ResetDue(round, expect); ok && reset.After(stored) {
		return reset
	}
	return stored
}

// EffectiveDueFor is the deadline the overdue arm judges against for todoID. An
// explicit or owner-committed deadline is stored as-is. A hub-derived deadline
// is restarted from the current round anchor when that moves it later; without
// provenance the stored value stands (fail safe).
func EffectiveDueFor(stored time.Time, storedString, todoID string, plans []PlanRecord, round RoundInput, expect int) (time.Time, bool) {
	if stored.IsZero() {
		return time.Time{}, false
	}
	reset, ok := ResetDue(round, expect)
	if ok && reset.After(stored) && IsHubDerived(storedString, plans, todoID) {
		return reset, true
	}
	return stored, true
}
