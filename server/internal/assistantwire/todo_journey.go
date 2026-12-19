package assistantwire

import (
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

const RouteTodoJourney = "GET /api/v1/todos/{id}/journey"
const RouteTodoVisual = "PUT /api/v1/todos/{id}/visual"

func init() { Routes = append(Routes, RouteTodoJourney, RouteTodoVisual) }

// TodoJourney is the on-demand, read-only projection of one to-do's causes, progress and current next action.
// Events contain machine-readable codes and typed parameters; clients render their own localized text.
type TodoJourney struct {
	TodoID           TodoJourneyID                `json:"todo_id"`
	Title            string                       `json:"title"`
	Events           []TodoJourneyEvent           `json:"events"`
	Count            int                          `json:"count"`
	Lifecycle        TodoJourneyLifecycle         `json:"lifecycle"`
	Progress         TodoJourneyProgress          `json:"progress"`
	NextAction       TodoJourneyNextAction        `json:"next_action"`
	Graph            TodoJourneyGraph             `json:"graph"`
	HistoryLimits    []TodoJourneyHistoryLimit    `json:"history_limits"`
	AdaptiveVisual   *TodoAdaptiveVisual          `json:"adaptive_visual,omitempty"`
	FreshnessSignals []TodoJourneyFreshnessSignal `json:"freshness_signals,omitzero"`
}

// TodoAdaptiveVisual is a validated UI v14 view with its mandatory text fallback and source freshness.
type TodoAdaptiveVisual struct {
	View        wire.View `json:"view"`
	Summary     string    `json:"summary"`
	Stale       bool      `json:"stale"`
	UpdatedAt   time.Time `json:"updated_at"`
	Sensitivity string    `json:"sensitivity"`
}

// UIV14ViewJSON preserves the submitted native UI v14 JSON for schema and semantic validation.
type UIV14ViewJSON []byte

func (j *UIV14ViewJSON) UnmarshalJSON(raw []byte) error {
	*j = append((*j)[:0], raw...)
	return nil
}

func (j UIV14ViewJSON) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return j, nil
}

// TodoVisualInput is the full-credential Agent write payload. SourceRev defaults to the latest external observation.
type TodoVisualInput struct {
	View                 UIV14ViewJSON `json:"view"`
	Summary              string        `json:"summary"`
	SourceRev            time.Time     `json:"source_rev,omitzero"`
	SourceConversationID *string       `json:"source_conversation_id,omitempty"`
	GeneratedBy          string        `json:"generated_by,omitempty"`
	// ExpectedHash is the manager-only material snapshot the Agent rendered. HTTP clients
	// cannot forge it through JSON; legacy explicit writes stay uncertified until a hash-aware refresh.
	ExpectedHash string `json:"-"`
}

// TodoJourneyFreshnessSourceKind is the closed set of deterministic local observations.
type TodoJourneyFreshnessSourceKind string

const (
	TodoJourneyFreshnessSourcePRStatus        TodoJourneyFreshnessSourceKind = "pr_status"
	TodoJourneyFreshnessSourceExternalRun     TodoJourneyFreshnessSourceKind = "external_run"
	TodoJourneyFreshnessSourceBlockerResolved TodoJourneyFreshnessSourceKind = "blocker_resolved"
	TodoJourneyFreshnessSourceMachineOnline   TodoJourneyFreshnessSourceKind = "machine_online"
)

// TodoJourneyFreshnessSignal exposes deterministic local progress without its internal fingerprint or raw payload.
type TodoJourneyFreshnessSignal struct {
	SourceKind        TodoJourneyFreshnessSourceKind `json:"source_kind"`
	SourceRef         string                         `json:"source_ref"`
	Summary           string                         `json:"summary"`
	ObservedAt        time.Time                      `json:"observed_at"`
	MaterialChangedAt time.Time                      `json:"material_changed_at"`
}

type TodoJourneyEventCategory string

const (
	TodoJourneyCategoryLifecycle   TodoJourneyEventCategory = "lifecycle"
	TodoJourneyCategoryQueue       TodoJourneyEventCategory = "queue"
	TodoJourneyCategoryBlocker     TodoJourneyEventCategory = "blocker"
	TodoJourneyCategoryRecovery    TodoJourneyEventCategory = "recovery"
	TodoJourneyCategorySupervision TodoJourneyEventCategory = "supervision"
	TodoJourneyCategoryPR          TodoJourneyEventCategory = "pr"
	TodoJourneyCategoryRun         TodoJourneyEventCategory = "run"
)

type TodoJourneyEventCode string

const (
	TodoJourneyEventCreated            TodoJourneyEventCode = "created"
	TodoJourneyEventReopened           TodoJourneyEventCode = "reopened"
	TodoJourneyEventSeen               TodoJourneyEventCode = "seen"
	TodoJourneyEventStartError         TodoJourneyEventCode = "start_error"
	TodoJourneyEventCancelled          TodoJourneyEventCode = "cancelled"
	TodoJourneyEventCompleted          TodoJourneyEventCode = "completed"
	TodoJourneyEventQueued             TodoJourneyEventCode = "queued"
	TodoJourneyEventQueuedBlocker      TodoJourneyEventCode = "queued_blocker"
	TodoJourneyEventQueuedPlacement    TodoJourneyEventCode = "queued_placement"
	TodoJourneyEventQueuedWorkspace    TodoJourneyEventCode = "queued_workspace"
	TodoJourneyEventQueuedRequestGate  TodoJourneyEventCode = "queued_request_gate"
	TodoJourneyEventBlockerAdded       TodoJourneyEventCode = "blocker_added"
	TodoJourneyEventBlockerResolved    TodoJourneyEventCode = "blocker_resolved"
	TodoJourneyEventBlockerCancelled   TodoJourneyEventCode = "blocker_cancelled"
	TodoJourneyEventRecoveryCheckpoint TodoJourneyEventCode = "recovery_checkpoint"
	TodoJourneyEventRecoveryAttempted  TodoJourneyEventCode = "recovery_attempted"
	TodoJourneyEventReview             TodoJourneyEventCode = "review"
	TodoJourneyEventReviewAccepted     TodoJourneyEventCode = "review_accepted"
	TodoJourneyEventReviewRework       TodoJourneyEventCode = "review_rework"
	TodoJourneyEventParked             TodoJourneyEventCode = "parked"
	TodoJourneyEventNeedsUser          TodoJourneyEventCode = "needs_user"
	TodoJourneyEventDecisionRecorded   TodoJourneyEventCode = "decision_recorded"
	TodoJourneyEventPRObserved         TodoJourneyEventCode = "pr_observed"
	TodoJourneyEventPRMerged           TodoJourneyEventCode = "pr_merged"
	TodoJourneyEventPRConflict         TodoJourneyEventCode = "pr_conflict"
	TodoJourneyEventLifecycleObserved  TodoJourneyEventCode = "lifecycle_observed"
	TodoJourneyEventRunStarted         TodoJourneyEventCode = "run_started"
	TodoJourneyEventRunFailed          TodoJourneyEventCode = "run_failed"
	TodoJourneyEventRunFinished        TodoJourneyEventCode = "run_finished"
)

// TodoJourneyEventParams is a closed, typed parameter set. Empty fields are omitted; no pre-rendered human summary crosses the wire.
type TodoJourneyEventParams struct {
	Error             TodoJourneyError          `json:"error,omitempty"`
	Reason            string                    `json:"reason,omitempty"`
	DoneBy            string                    `json:"done_by,omitempty"`
	DoneReason        string                    `json:"done_reason,omitempty"`
	QueueKey          string                    `json:"queue_key,omitempty"`
	QueueReason       string                    `json:"queue_reason,omitempty"`
	Attempts          int                       `json:"attempts,omitempty"`
	BlockerKind       TodoJourneyBlockerKind    `json:"blocker_kind,omitempty"`
	TargetRef         string                    `json:"target_ref,omitempty"`
	MachineID         TodoJourneyID             `json:"machine_id,omitempty"`
	SessionID         TodoJourneyID             `json:"session_id,omitempty"`
	BootEpoch         string                    `json:"boot_epoch,omitempty"`
	Round             int                       `json:"round,omitempty"`
	Verdict           string                    `json:"verdict,omitempty"`
	Note              string                    `json:"note,omitempty"`
	WaitingOn         string                    `json:"waiting_on,omitempty"`
	Source            string                    `json:"source,omitempty"`
	Question          string                    `json:"question,omitempty"`
	Choice            string                    `json:"choice,omitempty"`
	PRTitle           string                    `json:"pr_title,omitempty"`
	PRState           TodoJourneyPRState        `json:"pr_state,omitempty"`
	Checks            string                    `json:"checks,omitempty"`
	Review            string                    `json:"review,omitempty"`
	UserCheck         bool                      `json:"user_check,omitempty"`
	LifecycleState    TodoJourneyLifecycleState `json:"lifecycle_state,omitempty"`
	ReviewCount       int                       `json:"review_count,omitempty"`
	ReviewIntervalSec int                       `json:"review_interval_sec,omitempty"`
}

type TodoJourneyEvent struct {
	ID       TodoJourneyEventID       `json:"id"`
	At       time.Time                `json:"at"`
	Category TodoJourneyEventCategory `json:"category"`
	Code     TodoJourneyEventCode     `json:"code"`
	Params   TodoJourneyEventParams   `json:"params"`
	Ref      string                   `json:"ref,omitempty"`
	URL      string                   `json:"url,omitempty"`
	DeepLink string                   `json:"deep_link,omitempty"`
}

// TodoJourneyLifecycle is read from db.TodoRow by the manager adapter. The main to-do DTO does not carry these columns.
type TodoJourneyLifecycle struct {
	State             TodoJourneyLifecycleState `json:"state,omitempty"`
	LastReviewedAt    time.Time                 `json:"last_reviewed_at,omitzero"`
	ReviewCount       int                       `json:"review_count"`
	ReviewAt          time.Time                 `json:"review_at,omitzero"`
	ExpiresAt         time.Time                 `json:"expires_at,omitzero"`
	ReviewIntervalSec int                       `json:"review_interval_sec,omitempty"`
}

type TodoJourneyRunCounts struct {
	Total      int `json:"total"`
	Active     int `json:"active"`
	Unreleased int `json:"unreleased,omitempty"`
	Succeeded  int `json:"succeeded"`
	Failed     int `json:"failed"`
}

type TodoJourneyProgress struct {
	Stage     string               `json:"stage,omitempty"`
	StageKind TodoJourneyStageKind `json:"stage_kind,omitempty"`
	StageDone bool                 `json:"stage_done"`
	Runs      TodoJourneyRunCounts `json:"runs"`
	Reviews   int                  `json:"reviews"`
	Decisions int                  `json:"decisions"`
}

type TodoJourneyAction string

const (
	TodoJourneyActionRecipientInvalid TodoJourneyAction = "recipient_invalid"
	TodoJourneyActionExpired          TodoJourneyAction = "expired"
	TodoJourneyActionVerifyWork       TodoJourneyAction = "verify_work"
	TodoJourneyActionAnswerDecision   TodoJourneyAction = "answer_decision"
	TodoJourneyActionUnblock          TodoJourneyAction = "unblock"
	TodoJourneyActionRecheckStale     TodoJourneyAction = "recheck_stale"
	TodoJourneyActionReviewWait       TodoJourneyAction = "review_wait"
	TodoJourneyActionMonitorRunning   TodoJourneyAction = "monitor_running"
	TodoJourneyActionStartOrPlan      TodoJourneyAction = "start_or_plan"
	TodoJourneyActionClosed           TodoJourneyAction = "closed"
)

type TodoJourneyReason string

const (
	TodoJourneyReasonRecipientInvalid TodoJourneyReason = "lifecycle_recipient_invalid"
	TodoJourneyReasonExpired          TodoJourneyReason = "lifecycle_expired"
	TodoJourneyReasonUserCheck        TodoJourneyReason = "accepted_user_check"
	TodoJourneyReasonDecision         TodoJourneyReason = "owner_decision_pending"
	TodoJourneyReasonBlocker          TodoJourneyReason = "active_blocker"
	TodoJourneyReasonNeedsRecheck     TodoJourneyReason = "lifecycle_needs_recheck"
	TodoJourneyReasonParked           TodoJourneyReason = "supervision_parked"
	TodoJourneyReasonWaiting          TodoJourneyReason = "task_waiting"
	TodoJourneyReasonRunning          TodoJourneyReason = "agent_running"
	TodoJourneyReasonStartFailed      TodoJourneyReason = "start_failed"
	TodoJourneyReasonQueued           TodoJourneyReason = "execution_queued"
	TodoJourneyReasonOpenIdle         TodoJourneyReason = "open_without_active_run"
	TodoJourneyReasonCancelled        TodoJourneyReason = "cancelled"
	TodoJourneyReasonCompleted        TodoJourneyReason = "completed"
)

type TodoJourneyTarget string

const (
	TodoJourneyTargetNone         TodoJourneyTarget = ""
	TodoJourneyTargetVerification TodoJourneyTarget = "verification"
	TodoJourneyTargetDecision     TodoJourneyTarget = "decision"
	TodoJourneyTargetBlockers     TodoJourneyTarget = "blockers"
	TodoJourneyTargetWait         TodoJourneyTarget = "wait"
	TodoJourneyTargetAgents       TodoJourneyTarget = "agents"
	TodoJourneyTargetPlan         TodoJourneyTarget = "plan"
)

// TodoJourneyWaitDetails carries the recorded reason and wake clock for review_wait; clients render no raw wait kind.
type TodoJourneyWaitDetails struct {
	Reason string    `json:"reason,omitempty"`
	Target string    `json:"target,omitempty"`
	WakeAt time.Time `json:"wake_at,omitzero"`
	Until  time.Time `json:"until,omitzero"`
}

type TodoJourneyNextAction struct {
	Action     TodoJourneyAction       `json:"action"`
	Reason     TodoJourneyReason       `json:"reason"`
	Target     TodoJourneyTarget       `json:"target,omitempty"`
	Since      time.Time               `json:"since,omitzero"`
	AgeSeconds int64                   `json:"age_seconds"`
	Ref        string                  `json:"ref,omitempty"`
	Wait       *TodoJourneyWaitDetails `json:"wait,omitempty"`
}

type TodoJourneyNodeKind string

const (
	TodoJourneyNodeTodo         TodoJourneyNodeKind = "todo"
	TodoJourneyNodeConversation TodoJourneyNodeKind = "conversation"
	TodoJourneyNodePR           TodoJourneyNodeKind = "pr"
	TodoJourneyNodeSession      TodoJourneyNodeKind = "session"
)

type TodoJourneyRelation string

const (
	TodoJourneyRelationPartOf     TodoJourneyRelation = "part_of"
	TodoJourneyRelationAfter      TodoJourneyRelation = "after"
	TodoJourneyRelationSplitFrom  TodoJourneyRelation = "split_from"
	TodoJourneyRelationMergedInto TodoJourneyRelation = "merged_into"
	TodoJourneyRelationOrigin     TodoJourneyRelation = "origin"
	TodoJourneyRelationPR         TodoJourneyRelation = "pr"
	TodoJourneyRelationRun        TodoJourneyRelation = "run"
)

type TodoJourneyNode struct {
	ID       TodoJourneyNodeID     `json:"id"`
	Kind     TodoJourneyNodeKind   `json:"kind"`
	Label    string                `json:"label"`
	Status   TodoJourneyNodeStatus `json:"status,omitempty"`
	DeepLink string                `json:"deep_link,omitempty"`
}

type TodoJourneyEdge struct {
	From     TodoJourneyNodeID   `json:"from"`
	To       TodoJourneyNodeID   `json:"to"`
	Relation TodoJourneyRelation `json:"relation"`
}

type TodoJourneyGraph struct {
	Nodes     []TodoJourneyNode `json:"nodes"`
	Edges     []TodoJourneyEdge `json:"edges"`
	Truncated bool              `json:"truncated"`
}

type TodoJourneyHistoryLimit string

const (
	TodoJourneyHistoryReopensLatestOnly TodoJourneyHistoryLimit = "reopens_latest_only"
	TodoJourneyHistoryReviewsBounded    TodoJourneyHistoryLimit = "reviews_bounded"
	TodoJourneyHistoryFieldEdits        TodoJourneyHistoryLimit = "field_edits_unavailable"
	TodoJourneyHistoryRunOutcomes       TodoJourneyHistoryLimit = "run_outcomes_from_current_links"
	TodoJourneyHistoryRunActivity       TodoJourneyHistoryLimit = "run_activity_from_current_sessions"
	TodoJourneyHistoryTopologyCurrent   TodoJourneyHistoryLimit = "topology_current_only"
)
