package assistantwire

import "time"

// RouteAttentionMetrics is a manager-owned read in Routes, relayed by the hub with the chosen-manager
// routing used by other assistant routes. Hub push delivery counts remain a separate web read.
const RouteAttentionMetrics = "GET /api/v1/overview/attention-metrics"

func init() {
	Routes = append(Routes, RouteAttentionMetrics)
}

// AttentionSourceState describes the coverage of one source in a window.
type AttentionSourceState string

const (
	AttentionSourceAvailable   AttentionSourceState = "available"
	AttentionSourcePartial     AttentionSourceState = "partial"
	AttentionSourceUnavailable AttentionSourceState = "unavailable"
)

// AttentionMetrics is the complete read-only answer. Window30 remains useful when a source
// is unavailable or retained for less than 30 days; Sources makes that limitation explicit.
type AttentionMetrics struct {
	GeneratedAt time.Time       `json:"generated_at,omitzero"`
	Window7     AttentionWindow `json:"window_7d"`
	Window30    AttentionWindow `json:"window_30d"`
}

// AttentionWindow uses UTC calendar days: Since is midnight days-1 days ago, Until is GeneratedAt.
type AttentionWindow struct {
	Days          int                    `json:"days"`
	Since         time.Time              `json:"since,omitzero"`
	Until         time.Time              `json:"until,omitzero"`
	Sources       AttentionSources       `json:"sources"`
	Interruptions AttentionInterruptions `json:"interruptions"`
	Confirmations AttentionConfirmations `json:"confirmations"`
	Todos         AttentionTodos         `json:"todos"`
	Queue         AttentionQueue         `json:"queue"`
	Guardrails    AttentionGuardrails    `json:"guardrails"`
}

// AttentionSources lets clients distinguish a real zero from missing or truncated data.
type AttentionSources struct {
	Interruptions AttentionSourceState `json:"interruptions,omitempty"`
	Confirmations AttentionSourceState `json:"confirmations,omitempty"`
	Todos         AttentionSourceState `json:"todos,omitempty"`
	Decisions     AttentionSourceState `json:"decisions,omitempty"`
	Acceptance    AttentionSourceState `json:"acceptance,omitempty"`
	Reopens       AttentionSourceState `json:"reopens,omitempty"`
	Reconcile     AttentionSourceState `json:"reconcile,omitempty"`
}

// AttentionInterruptions counts notifications the owner did not have to process as pushes.
type AttentionInterruptions struct {
	Total    int                    `json:"total"`
	Held     int                    `json:"held"`
	Silenced int                    `json:"silenced"`
	ByReason []AttentionReasonCount `json:"by_reason,omitempty"`
	Daily    []AttentionDay         `json:"daily,omitempty"`
	// CoveredSince is later than the window start when the 14-day intercept store truncates a 30-day read.
	CoveredSince time.Time `json:"covered_since,omitzero"`
}

type AttentionReasonCount struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type AttentionDay struct {
	Date     string `json:"date"`
	Total    int    `json:"total"`
	Held     int    `json:"held"`
	Silenced int    `json:"silenced"`
}

// AttentionConfirmations counts successful automatic authorizations separately from cards sent to the owner.
type AttentionConfirmations struct {
	AutoAuthorized int `json:"auto_authorized"`
	UserNotified   int `json:"user_notified"`
}

// AttentionTodos classifies non-failed closures by persisted done_by.
type AttentionTodos struct {
	TotalClosed  int `json:"total_closed"`
	OwnerClosed  int `json:"owner_closed"`
	AutoClosed   int `json:"auto_closed"`
	ReviewClosed int `json:"review_closed"`
	OtherClosed  int `json:"other_closed"`
}

// AttentionQueue describes the current decision/acceptance backlog and first valid owner response
// per todo ask round in this window. Duplicate ledger/acceptance writes and superseded card rows
// share one sample; defaults, withdrawals, agent decisions and invalid/missing clocks are excluded.
type AttentionQueue struct {
	DecisionPending                 int64                `json:"decision_pending"`
	AcceptancePending               int64                `json:"acceptance_pending"`
	ExpiredDecisionPending          int                  `json:"expired_decision_pending,omitempty"`
	AgeBuckets                      []AttentionAgeBucket `json:"age_buckets,omitempty"`
	ResponseSamples                 int                  `json:"response_samples"`
	MedianResponseSeconds           int64                `json:"median_response_seconds,omitzero"`
	DecisionResponseSamples         int                  `json:"decision_response_samples"`
	MedianDecisionResponseSeconds   int64                `json:"median_decision_response_seconds,omitzero"`
	AcceptanceResponseSamples       int                  `json:"acceptance_response_samples"`
	MedianAcceptanceResponseSeconds int64                `json:"median_acceptance_response_seconds,omitzero"`
}

type AttentionAgeBucket struct {
	Key        string `json:"key"`
	Decision   int    `json:"decision"`
	Acceptance int    `json:"acceptance"`
	Total      int    `json:"total"`
}

// AttentionGuardrails prevent the savings readout from rewarding unsafe automation.
type AttentionGuardrails struct {
	AutoClose AttentionAutoCloseGuardrail `json:"auto_close"`
	Reconcile AttentionReconcileGuardrail `json:"reconcile"`
}

// AttentionAutoCloseGuardrail is a unique-todo rate over the observed auto/review-close cohort:
// currently recorded closes plus todo_reopened events whose prior done_by was auto or review.
type AttentionAutoCloseGuardrail struct {
	Available  bool     `json:"available"`
	Closed     int      `json:"closed"`
	Reopened   int      `json:"reopened"`
	ReopenRate *float64 `json:"reopen_rate,omitempty"`
}

// AttentionReconcileGuardrail counts proposals created in the window. DismissalRate uses
// only terminal confirmed+dismissed proposals as its denominator, never pending proposals.
type AttentionReconcileGuardrail struct {
	Available     bool     `json:"available"`
	Proposed      int      `json:"proposed"`
	Confirmed     int      `json:"confirmed"`
	Dismissed     int      `json:"dismissed"`
	Pending       int      `json:"pending"`
	DismissalRate *float64 `json:"dismissal_rate,omitempty"`
}
