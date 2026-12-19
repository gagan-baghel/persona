package memorylab

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// EnvMemoryLabTaskLoop is the switch for live task outcome correlation.
	EnvMemoryLabTaskLoop = memorycontrols.EnvTaskOutcomeEvidence

	// Task outcomes describe acceptance history, not the effect of any memory.
	OutcomeSmooth    = "smooth"
	OutcomeRework    = "rework"
	OutcomeNeedsUser = "needs-user"
)

// TaskLoopEnabled reports whether live outcome correlation may write state. A saved owner control decides directly;
// otherwise both legacy switches must be exactly "1" and a nil reader disables the experiment.
func TaskLoopEnabled(getenv func(string) string) bool {
	legacy := memorycontrols.ParseLegacyEnv(getenv).TaskOutcomeEvidence()
	return memorycontrols.TaskOutcomeEvidenceEnabled(legacy)
}

// LessonCheck is the evidence-bearing part of one acceptance check.
type LessonCheck struct{ met bool }

// NewLessonCheck constructs one checked result.
func NewLessonCheck(met bool) LessonCheck { return LessonCheck{met: met} }

// LessonReview is the lesson gate's read-only view of one task review.
type LessonReview struct {
	at      time.Time
	verdict string
	checks  []LessonCheck
}

// NewLessonReview constructs one review observation.
func NewLessonReview(at time.Time, verdict string, checks []LessonCheck) LessonReview {
	return LessonReview{at: at, verdict: verdict, checks: slices.Clone(checks)}
}

// LessonBriefEvent is the part of a brief event that can establish friction.
type LessonBriefEvent struct {
	at   time.Time
	kind string
}

// NewLessonBriefEvent constructs one brief event observation.
func NewLessonBriefEvent(at time.Time, kind string) LessonBriefEvent {
	return LessonBriefEvent{at: at, kind: kind}
}

// LessonBrief is the lesson gate's read-only view of a task brief.
type LessonBrief struct {
	log           []LessonBriefEvent
	expectNow     int
	actualMinutes int
}

// NewLessonBrief constructs one brief observation.
func NewLessonBrief(expectNow, actualMinutes int, log []LessonBriefEvent) *LessonBrief {
	return &LessonBrief{expectNow: expectNow, actualMinutes: actualMinutes, log: slices.Clone(log)}
}

// LessonDecision is one task decision before prompt-specific text shaping.
type LessonDecision struct {
	source    string
	question  string
	choice    string
	createdAt time.Time
}

// NewLessonDecision constructs one task decision observation.
func NewLessonDecision(source, question, choice string, createdAt time.Time) LessonDecision {
	return LessonDecision{source: source, question: question, choice: choice, createdAt: createdAt}
}

// Question returns the answered prompt for lesson-input conversion.
func (d LessonDecision) Question() string { return d.question }

// Choice returns the owner's explicit choice for lesson-input conversion.
func (d LessonDecision) Choice() string { return d.choice }

// LessonReviewWindow returns the start index of the current work stretch and
// the preceding close time. The returned suffix is bounded to at most most
// reviews; the acceptance being recorded is the last review.
func LessonReviewWindow(reviews []LessonReview, most int) (start int, since time.Time) {
	for i := len(reviews) - 2; i >= 0; i-- {
		if reviews[i].verdict == "accepted" || reviews[i].verdict == "cancelled" {
			start, since = i+1, reviews[i].at
			break
		}
	}
	if most >= 0 && len(reviews)-start > most {
		start = len(reviews) - most
	}
	return start, since
}

// LessonBriefChanged reports whether an event revised scope or estimate.
func LessonBriefChanged(kind string) bool {
	return kind == "scope" || kind == "estimate"
}

// LegacyLessonFriction preserves the original lesson trigger for callers whose
// live task-loop experiment is off.
func LegacyLessonFriction(reviews []LessonReview, brief *LessonBrief, since time.Time, answers int) bool {
	if answers > 0 {
		return true
	}
	for _, review := range reviews {
		if review.verdict == OutcomeRework || review.verdict == "needs_user" {
			return true
		}
		if slices.ContainsFunc(review.checks, func(check LessonCheck) bool { return !check.met }) {
			return true
		}
	}
	if brief == nil {
		return false
	}
	if slices.ContainsFunc(brief.log, func(event LessonBriefEvent) bool {
		return LessonBriefChanged(event.kind) && !event.at.Before(since)
	}) {
		return true
	}
	return brief.expectNow > 0 && brief.actualMinutes >= 2*brief.expectNow
}

// LessonEvidenceAllowed selects the legacy or evidence-gated lesson trigger.
// With both live-loop switches on, an explicit owner answer is sufficient;
// otherwise rework or an owner wait must accompany at least one unmet check.
// Scope edits and estimate overruns alone never pass the evidence gate.
func LessonEvidenceAllowed(getenv func(string) string, reviews []LessonReview, brief *LessonBrief, since time.Time, answers int) bool {
	if !TaskLoopEnabled(getenv) {
		return LegacyLessonFriction(reviews, brief, since, answers)
	}
	if answers > 0 {
		return true
	}
	friction, unmet := false, false
	for _, review := range reviews {
		friction = friction || review.verdict == OutcomeRework || review.verdict == "needs_user"
		unmet = unmet || slices.ContainsFunc(review.checks, func(check LessonCheck) bool { return !check.met })
	}
	return friction && unmet
}

// ClassifyTaskOutcome summarizes the latest adverse review in the accepted
// stretch. An unmet check without such a review is rework rather than smooth.
// The label records correlation only; it does not attribute the result to an
// injected entry.
func ClassifyTaskOutcome(reviews []LessonReview) string {
	for i := len(reviews) - 1; i >= 0; i-- {
		switch reviews[i].verdict {
		case "needs_user":
			return OutcomeNeedsUser
		case OutcomeRework:
			return OutcomeRework
		}
	}
	for _, review := range reviews {
		if slices.ContainsFunc(review.checks, func(check LessonCheck) bool { return !check.met }) {
			return OutcomeRework
		}
	}
	return OutcomeSmooth
}

// OwnerLessonDecisions keeps explicit owner answers at or after since, oldest
// first, capped to the newest most. Agent and outcome rows are not owner input.
func OwnerLessonDecisions(decisions []LessonDecision, since time.Time, most int) []LessonDecision {
	out := make([]LessonDecision, 0, len(decisions))
	for _, decision := range decisions {
		switch decision.source {
		case "card", "manual", "thread":
		default:
			continue
		}
		if decision.createdAt.Before(since) || strings.TrimSpace(decision.choice) == "" {
			continue
		}
		out = append(out, decision)
	}
	if most >= 0 && len(out) > most {
		out = out[len(out)-most:]
	}
	return slices.Clone(out)
}

// RecordTaskInjections adds new entry metadata to the live loop and returns
// only entries whose delivery should be journaled. It never retains entry
// text. With either switch off, or without a task ID, it returns entries
// unchanged and writes no experiment state.
func RecordTaskInjections(getenv func(string) string, taskID, scene string, entries []proto.AssistantEntry, at time.Time) []proto.AssistantEntry {
	if !TaskLoopEnabled(getenv) || taskID == "" {
		return entries
	}
	out := make([]proto.AssistantEntry, 0, len(entries))
	for _, entry := range entries {
		delivery := NewTaskDelivery(string(entry.ID), taskID, scene, int64(len(entry.Text)), at)
		if liveTaskLoop.RecordDelivery(delivery) {
			out = append(out, entry)
		}
	}
	return out
}

// RecordTaskOutcome correlates one accepted work stretch with earlier entries
// for the same task. No memory text or causal label is written.
func RecordTaskOutcome(getenv func(string) string, taskID string, at time.Time, reviews []LessonReview) {
	if !TaskLoopEnabled(getenv) {
		return
	}
	liveTaskLoop.RecordResult(NewTaskResult(taskID, ClassifyTaskOutcome(reviews), at))
}

// LiveTaskLoopReplay exports the process-local experiment as an S0 replay
// input. Injections remain unlabeled; only a smooth result counts as a smooth
// task outcome. The export never infers memory usefulness from task results.
func LiveTaskLoopReplay() ReplayBundle {
	return liveTaskLoop.ReplayBundle()
}
