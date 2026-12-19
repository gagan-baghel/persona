package collabwire

import "time"

// Review panel contract (collab Phase 2): two or three heterogeneous reviewers judge the same artifact in parallel and
// their independent opinions are reduced into one structured result. The types are hand-written rather than generated
// because the panel is server-side orchestration; nothing here crosses the client wire yet. ReviewPanelCheck has the
// same shape as the assistant's ReviewCheck (criterion, met, evidence) so a panel result can feed task review directly.

// Review panel bounds. A panel always has at least ReviewPanelMinReviewers reviewers and never more than
// ReviewPanelMaxReviewers; the per-reviewer timeout, attempts and the divergence threshold default as below.
const (
	ReviewPanelMinReviewers             = 2
	ReviewPanelMaxReviewers             = 3
	ReviewPanelMaxAttemptsCap           = 3
	DefaultReviewPanelReviewerTimeoutMs = int64(120_000)
	DefaultReviewPanelTimeoutMs         = int64(180_000)
	DefaultReviewPanelMaxAttempts       = 1
	DefaultReviewPanelDivergenceSpread  = 30
	ReviewPanelMaxScore                 = 100
)

// ReviewVerdict is one reviewer's, or the panel's, conclusion about the artifact.
type ReviewVerdict string

const (
	ReviewVerdictAccept       ReviewVerdict = "accept"
	ReviewVerdictRework       ReviewVerdict = "rework"
	ReviewVerdictInconclusive ReviewVerdict = "inconclusive"
)

// Valid reports whether v is a known ReviewVerdict.
func (v ReviewVerdict) Valid() bool {
	switch v {
	case ReviewVerdictAccept, ReviewVerdictRework, ReviewVerdictInconclusive:
		return true
	}
	return false
}

// ReviewerStatus is how one reviewer's slot in a panel ended.
type ReviewerStatus string

const (
	// ReviewerStatusCompleted: the reviewer returned a valid opinion that counts toward the result.
	ReviewerStatusCompleted ReviewerStatus = "completed"
	// ReviewerStatusFailed: every attempt returned an error.
	ReviewerStatusFailed ReviewerStatus = "failed"
	// ReviewerStatusTimedOut: the reviewer or the panel deadline passed before an opinion arrived.
	ReviewerStatusTimedOut ReviewerStatus = "timed_out"
	// ReviewerStatusInvalid: the reviewer answered, but the opinion had no valid verdict.
	ReviewerStatusInvalid ReviewerStatus = "invalid"
	// ReviewerStatusCancelled: the panel stopped (token budget spent) before this reviewer finished.
	ReviewerStatusCancelled ReviewerStatus = "cancelled"
)

// ReviewerErrorCode is the closed reason a seat ended without a valid opinion.
type ReviewerErrorCode string

const (
	// ReviewerErrorBudgetExhausted: the panel's token budget was spent before this seat finished.
	ReviewerErrorBudgetExhausted ReviewerErrorCode = "budget_exhausted"
	// ReviewerErrorTimeout: the attempt or the panel deadline passed before an opinion arrived.
	ReviewerErrorTimeout ReviewerErrorCode = "timeout"
	// ReviewerErrorInvalidOpinion: the reviewer answered without a valid verdict.
	ReviewerErrorInvalidOpinion ReviewerErrorCode = "invalid_opinion"
	// ReviewerErrorFailed: the runner returned an error on every attempt.
	ReviewerErrorFailed ReviewerErrorCode = "failed"
)

// ReviewerErrorCodes are the values of ReviewerErrorCode, in order.
var ReviewerErrorCodes = []ReviewerErrorCode{
	ReviewerErrorBudgetExhausted, ReviewerErrorTimeout, ReviewerErrorInvalidOpinion, ReviewerErrorFailed,
}

// Valid reports whether v is one of ReviewerErrorCodes.
func (v ReviewerErrorCode) Valid() bool {
	switch v {
	case ReviewerErrorBudgetExhausted, ReviewerErrorTimeout, ReviewerErrorInvalidOpinion, ReviewerErrorFailed:
		return true
	}
	return false
}

// ReviewerFailure is why a seat produced no opinion: a closed code callers branch on, and a message for people.
type ReviewerFailure struct {
	Code    ReviewerErrorCode `json:"code"`
	Message string            `json:"message,omitempty"`
}

// ReviewDisagreementKind names what the reviewers disagreed about.
type ReviewDisagreementKind string

const (
	ReviewDisagreementVerdict   ReviewDisagreementKind = "verdict"
	ReviewDisagreementCriterion ReviewDisagreementKind = "criterion"
	ReviewDisagreementDimension ReviewDisagreementKind = "dimension"
)

// ReviewPanelLimits are the guardrails of one panel. Zero values take the defaults above; NormalizedReviewPanelLimits
// fills them in and clamps attempts.
type ReviewPanelLimits struct {
	// ReviewerTimeoutMs bounds one reviewer attempt.
	ReviewerTimeoutMs int64 `json:"reviewer_timeout_ms,omitempty"`
	// PanelTimeoutMs bounds the whole panel; reviewers still running when it passes count as timed out.
	PanelTimeoutMs int64 `json:"panel_timeout_ms,omitempty"`
	// MaxAttempts is how many times a failing reviewer is retried in total (1..ReviewPanelMaxAttemptsCap).
	MaxAttempts int `json:"max_attempts,omitempty"`
	// MaxTotalTokens stops the panel once the reviewers together report more tokens; 0 means no token budget.
	MaxTotalTokens int `json:"max_total_tokens,omitempty"`
	// MinQuorum is how many valid opinions a conclusion needs; 0 means a majority of the scheduled reviewers.
	MinQuorum int `json:"min_quorum,omitempty"`
	// DivergenceSpread is the score spread (max - min) on a dimension that counts as a disagreement.
	DivergenceSpread int `json:"divergence_spread,omitempty"`
}

// NormalizedReviewPanelLimits returns l with defaults filled in for a panel of reviewers reviewers.
func NormalizedReviewPanelLimits(l ReviewPanelLimits, reviewers int) ReviewPanelLimits {
	out := l
	if out.ReviewerTimeoutMs <= 0 {
		out.ReviewerTimeoutMs = DefaultReviewPanelReviewerTimeoutMs
	}
	if out.MaxAttempts <= 0 {
		out.MaxAttempts = DefaultReviewPanelMaxAttempts
	}
	out.MaxAttempts = min(out.MaxAttempts, ReviewPanelMaxAttemptsCap)
	if out.PanelTimeoutMs <= 0 {
		// Reviewers run in parallel lanes, so the panel needs room for every attempt of one lane.
		out.PanelTimeoutMs = max(DefaultReviewPanelTimeoutMs, out.ReviewerTimeoutMs*int64(out.MaxAttempts))
	}
	if out.MaxTotalTokens < 0 {
		out.MaxTotalTokens = 0
	}
	majority := reviewers/2 + reviewers%2
	if out.MinQuorum <= 0 {
		out.MinQuorum = max(1, majority)
	}
	out.MinQuorum = min(out.MinQuorum, max(1, reviewers))
	if out.DivergenceSpread <= 0 {
		out.DivergenceSpread = DefaultReviewPanelDivergenceSpread
	}
	return out
}

// ReviewPanelReviewer is one seat on the panel: a group member and the model it reviews with. Non-empty models on one
// panel must differ, which is what makes the panel heterogeneous; an empty model means the runtime's default.
type ReviewPanelReviewer struct {
	ParticipantID ParticipantID `json:"participant_id"`
	DisplayName   string        `json:"display_name,omitempty"`
	Model         string        `json:"model,omitempty"`
}

// ReviewPanelRequest starts a review panel in a group.
type ReviewPanelRequest struct {
	GroupID GroupID `json:"group_id"`
	// ActorID is the member who asks for the review; observers cannot.
	ActorID ParticipantID `json:"actor_id"`
	// Subject is a one-line title of what is reviewed; it becomes the run topic.
	Subject string `json:"subject"`
	// Artifact is the content under review (a diff, a document, a plan) or a reference to it.
	Artifact     string   `json:"artifact"`
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
	// Criteria are the acceptance criteria every reviewer checks, in order.
	Criteria []string `json:"criteria,omitempty"`
	// Dimensions are the axes every reviewer scores from 0 to ReviewPanelMaxScore (for example correctness, risk).
	Dimensions []string `json:"dimensions,omitempty"`
	// Reviewers picks the seats; empty means the review_panel policy's eligible members (reviewers first).
	Reviewers []ReviewPanelReviewer `json:"reviewers,omitempty"`
	Limits    ReviewPanelLimits     `json:"limits,omitzero"`
}

// ReviewAssignment is what one reviewer receives for one attempt.
type ReviewAssignment struct {
	Reviewer     ReviewPanelReviewer `json:"reviewer"`
	Subject      string              `json:"subject"`
	Artifact     string              `json:"artifact"`
	EvidenceRefs []string            `json:"evidence_refs,omitempty"`
	Criteria     []string            `json:"criteria,omitempty"`
	Dimensions   []string            `json:"dimensions,omitempty"`
	// Context is the scoped room context, carrying the reviewer's own TurnPermit.
	Context TurnContextPack `json:"context"`
	// Attempt counts from 1.
	Attempt int `json:"attempt"`
	// TokenBudget is the tokens left for this reviewer's share of the panel budget; 0 means no budget.
	TokenBudget int       `json:"token_budget,omitempty"`
	Deadline    time.Time `json:"deadline"`
}

// ReviewPanelCheck is one acceptance criterion judged: the same shape as the assistant's ReviewCheck.
type ReviewPanelCheck struct {
	Criterion string `json:"criterion"`
	Met       bool   `json:"met"`
	Evidence  string `json:"evidence,omitempty"`
}

// ReviewDimensionScore is one reviewer's score on one dimension.
type ReviewDimensionScore struct {
	Dimension string `json:"dimension"`
	Score     int    `json:"score"`
	Note      string `json:"note,omitempty"`
}

// ReviewOpinion is one reviewer's independent opinion.
type ReviewOpinion struct {
	Verdict      ReviewVerdict          `json:"verdict"`
	Summary      string                 `json:"summary,omitempty"`
	Checks       []ReviewPanelCheck     `json:"checks,omitempty"`
	Scores       []ReviewDimensionScore `json:"scores,omitempty"`
	EvidenceRefs []string               `json:"evidence_refs,omitempty"`
	// TokensUsed is what the reviewer reports it spent; it counts against ReviewPanelLimits.MaxTotalTokens.
	TokensUsed int `json:"tokens_used,omitempty"`
}

// ReviewerOutcome is how one seat ended, with its opinion when it completed.
type ReviewerOutcome struct {
	Reviewer ReviewPanelReviewer `json:"reviewer"`
	Status   ReviewerStatus      `json:"status"`
	Attempts int                 `json:"attempts"`
	// Failure is set when the seat did not complete.
	Failure    *ReviewerFailure `json:"failure,omitempty"`
	Opinion    *ReviewOpinion   `json:"opinion,omitempty"`
	StartedAt  time.Time        `json:"started_at"`
	FinishedAt time.Time        `json:"finished_at"`
}

// ReviewCriterionTally is the panel's vote on one criterion.
type ReviewCriterionTally struct {
	Criterion  string   `json:"criterion"`
	Met        bool     `json:"met"`
	MetVotes   int      `json:"met_votes"`
	UnmetVotes int      `json:"unmet_votes"`
	Evidence   []string `json:"evidence,omitempty"`
	Divergent  bool     `json:"divergent,omitempty"`
}

// ReviewDimensionSummary is the panel's scores on one dimension. Mean is rounded half away from zero.
type ReviewDimensionSummary struct {
	Dimension string `json:"dimension"`
	Votes     int    `json:"votes"`
	Mean      int    `json:"mean"`
	Min       int    `json:"min"`
	Max       int    `json:"max"`
	Spread    int    `json:"spread"`
	Divergent bool   `json:"divergent,omitempty"`
}

// ReviewPosition is one reviewer's stance in a disagreement.
type ReviewPosition struct {
	ParticipantID ParticipantID `json:"participant_id"`
	Model         string        `json:"model,omitempty"`
	Stance        string        `json:"stance"`
}

// ReviewDisagreement is a point the reviewers did not agree on.
type ReviewDisagreement struct {
	Kind      ReviewDisagreementKind `json:"kind"`
	Topic     string                 `json:"topic"`
	Positions []ReviewPosition       `json:"positions"`
}

// ReviewPanelResult is the panel's structured conclusion.
type ReviewPanelResult struct {
	GroupID GroupID       `json:"group_id"`
	RunID   GroupRunID    `json:"run_id,omitempty"`
	Verdict ReviewVerdict `json:"verdict"`
	// QuorumMet reports whether at least MinQuorum reviewers returned a valid opinion; without it the verdict is
	// inconclusive.
	QuorumMet bool `json:"quorum_met"`
	// Degraded reports that at least one seat did not complete, so the result rests on fewer opinions than asked for.
	Degraded bool `json:"degraded,omitempty"`
	// Checks has one entry per criterion, met only when a strict majority of valid opinions met it.
	Checks        []ReviewPanelCheck       `json:"checks,omitempty"`
	Criteria      []ReviewCriterionTally   `json:"criteria,omitempty"`
	Dimensions    []ReviewDimensionSummary `json:"dimensions,omitempty"`
	Disagreements []ReviewDisagreement     `json:"disagreements,omitempty"`
	Reviewers     []ReviewerOutcome        `json:"reviewers"`
	Summary       string                   `json:"summary,omitempty"`
	// StopReason is completed, or the guardrail that ended the panel early (timeout_guardrail,
	// causal_budget_exhausted for the token budget, owner_takeover).
	StopReason RunStopReason `json:"stop_reason"`
	TokensUsed int           `json:"tokens_used,omitempty"`
	StartedAt  time.Time     `json:"started_at"`
	FinishedAt time.Time     `json:"finished_at"`
}
