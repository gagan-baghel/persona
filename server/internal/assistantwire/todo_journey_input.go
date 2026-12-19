package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// Named identities and closed observation vocabularies keep the projection type-safe across clients.
type TodoJourneyID string
type TodoJourneyEventID string
type TodoJourneyNodeID string
type TodoJourneyError string
type TodoJourneyStageKind string
type TodoJourneyReviewState string
type TodoJourneyBlockerState string
type TodoJourneyBlockerKind string
type TodoJourneyPRState string
type TodoJourneyLifecycleState string
type TodoJourneyNodeStatus string
type TodoJourneyWaitingKind string

const (
	TodoJourneyWaitingNone          TodoJourneyWaitingKind = ""
	TodoJourneyWaitingOwnerDecision TodoJourneyWaitingKind = "owner_decision"
	TodoJourneyWaitingOwnerAction   TodoJourneyWaitingKind = "owner_action"
	TodoJourneyWaitingExternal      TodoJourneyWaitingKind = "external"
)

// Valid reports whether k matches the persisted waiting-kind contract enforced by db.ValidateTodoWaitingKind.
func (k TodoJourneyWaitingKind) Valid() bool {
	switch k {
	case TodoJourneyWaitingNone, TodoJourneyWaitingOwnerDecision, TodoJourneyWaitingOwnerAction, TodoJourneyWaitingExternal:
		return true
	default:
		return false
	}
}

const (
	TodoJourneyLifecycleActive           TodoJourneyLifecycleState = "active"
	TodoJourneyLifecycleNeedsRecheck     TodoJourneyLifecycleState = "needs_recheck"
	TodoJourneyLifecycleExpired          TodoJourneyLifecycleState = "expired"
	TodoJourneyLifecycleRecipientInvalid TodoJourneyLifecycleState = "recipient_invalid"
)

// TodoJourneyInput is the pure manager-to-projection snapshot seam. Only TodoJourney is served by the HTTP route.
// Todo and Neighbors decode from the manager's existing DTOs; the adapter fills lifecycle columns explicitly from db.TodoRow.
type TodoJourneyInput struct {
	Todo             TodoJourneyTodo
	Queue            []TodoJourneyQueueItem
	Blockers         []TodoJourneyBlocker
	Recovery         *TodoJourneyRecovery
	Decisions        []TodoJourneyDecision
	Neighbors        []TodoJourneyTodo // visible one-hop neighbors only
	Now              time.Time
	AskWaiting       bool // a current independent todo_ask/todo_od decision card, even when Supervision is nil
	AskAskedAt       time.Time
	AdaptiveVisual   *TodoAdaptiveVisual
	FreshnessSignals []TodoJourneyFreshnessSignal
}

type TodoJourneyTodo struct {
	ID                TodoJourneyID             `json:"id"`
	Title             string                    `json:"title"`
	CreatedAt         time.Time                 `json:"created_at"`
	UpdatedAt         time.Time                 `json:"updated_at"`
	ContentHash       string                    `json:"-"`
	DoneAt            time.Time                 `json:"done_at,omitzero"`
	DoneBy            string                    `json:"done_by"`
	DoneReason        string                    `json:"done_reason"`
	ReopenedAt        time.Time                 `json:"reopened_at,omitzero"`
	CancelledAt       time.Time                 `json:"cancelled_at,omitzero"`
	CancelledReason   string                    `json:"cancelled_reason"`
	SeenAt            time.Time                 `json:"seen_at,omitzero"`
	StartError        TodoJourneyError          `json:"start_error"`
	Origin            string                    `json:"origin"`
	ConversationID    TodoJourneyID             `json:"conversation_id"`
	PartOf            TodoJourneyID             `json:"part_of"`
	After             []TodoJourneyID           `json:"after"`
	SplitFrom         TodoJourneyID             `json:"split_from"`
	MergedInto        TodoJourneyID             `json:"merged_into"`
	Stage             string                    `json:"stage"`
	StageKind         TodoJourneyStageKind      `json:"stage_kind"`
	StageDone         bool                      `json:"stage_done"`
	Phase             TaskPhase                 `json:"phase,omitempty"`
	WaitState         *TaskWaitState            `json:"wait_state,omitempty"`
	WaitingKind       TodoJourneyWaitingKind    `json:"waiting_kind,omitempty"`
	WaitingOn         string                    `json:"waiting_on,omitempty"`
	Agents            []TodoJourneyAgent        `json:"agents"`
	Supervision       *TodoJourneySupervision   `json:"supervision"`
	PRStatus          *TodoJourneyPRStatus      `json:"pr_status"`
	OtherPRs          []TodoJourneyPRStatus     `json:"other_prs"`
	ExternalRun       *TodoExternalRun          `json:"external_run"`
	LifecycleState    TodoJourneyLifecycleState `json:"-"`
	LastReviewedAt    time.Time                 `json:"-"`
	ReviewCount       int                       `json:"-"`
	ReviewAt          time.Time                 `json:"-"`
	ExpiresAt         time.Time                 `json:"-"`
	ReviewIntervalSec int                       `json:"-"`
}

type TodoJourneyAgent struct {
	MachineID   TodoJourneyID    `json:"machine_id"`
	SessionID   TodoJourneyID    `json:"session_id"`
	LinkedAt    time.Time        `json:"linked_at"`
	ReleasedAt  time.Time        `json:"released_at,omitzero"`
	DismissedAt time.Time        `json:"dismissed_at,omitzero"`
	Title       string           `json:"title"`
	StartError  TodoJourneyError `json:"start_error"`
	// ObservedActive is manager-only evidence from the current session read, never decoded from a client DTO.
	ObservedActive bool `json:"-"`
}

type TodoJourneySupervision struct {
	State     TodoJourneyReviewState `json:"state"`
	UpdatedAt time.Time              `json:"updated_at"`
	Reviews   []TodoJourneyReview    `json:"reviews"`
	Parked    *TodoJourneyParked     `json:"parked"`
}

type TodoJourneyParked struct {
	Reason    string    `json:"reason"`
	WaitingOn string    `json:"waiting_on"`
	Until     time.Time `json:"until,omitzero"`
}

type TodoJourneyReview struct {
	At        time.Time `json:"at"`
	Verdict   string    `json:"verdict"`
	By        string    `json:"by"`
	Decided   string    `json:"decided"`
	Round     int       `json:"round"`
	Note      string    `json:"note"`
	Reason    string    `json:"reason"`
	WaitingOn string    `json:"waiting_on"`
	WhyOwner  string    `json:"why_owner"`
	Link      string    `json:"link"`
	UserCheck bool      `json:"user_check"`
	Until     time.Time `json:"until,omitzero"`
	RecheckAt time.Time `json:"recheck_at"`
	RestateAt time.Time `json:"restate_at"`
}

type TodoJourneyPRStatus struct {
	URL       string             `json:"url"`
	Title     string             `json:"title"`
	HeadOID   TodoJourneyID      `json:"head_oid"`
	State     TodoJourneyPRState `json:"state"`
	Checks    string             `json:"checks"`
	Review    string             `json:"review"`
	Conflicts bool               `json:"conflicts"`
	CheckedAt time.Time          `json:"checked_at"`
}

type TodoJourneyQueueItem struct {
	PlanID        TodoJourneyID
	PlanUpdatedAt time.Time
	TaskIndex     int
	TodoID        TodoJourneyID
	Queue         *TodoJourneyQueue
}

type TodoJourneyQueue struct {
	Key      string
	Reason   string
	QueuedAt time.Time
	Blockers []string
}

type TodoJourneyBlocker struct {
	ID         TodoJourneyID           `json:"id"`
	Kind       TodoJourneyBlockerKind  `json:"kind"`
	TargetRef  string                  `json:"target_ref"`
	State      TodoJourneyBlockerState `json:"state"`
	Attempts   int                     `json:"attempts"`
	CreatedAt  time.Time               `json:"created_at"`
	UpdatedAt  time.Time               `json:"updated_at"`
	ResolvedAt time.Time               `json:"resolved_at,omitzero"`
}

type TodoJourneyRecovery struct {
	MachineID           TodoJourneyID
	SessionID           TodoJourneyID
	LastActiveBootEpoch string
	RecoveryAttempts    int
	LastRecoveredAt     time.Time
	UpdatedAt           time.Time
}

type TodoJourneyDecision struct {
	ID        TodoJourneyID
	Question  string
	Choice    string
	Source    string
	CreatedAt time.Time
}

// TodoCausalTraceEvent is the legacy /trace compatibility contract. New journey events use Code+Params instead of Summary.
type TodoCausalTraceEvent struct {
	ID       TodoJourneyEventID       `json:"id"`
	At       time.Time                `json:"at"`
	Category TodoJourneyEventCategory `json:"category"`
	Kind     TodoJourneyEventCode     `json:"kind"`
	Summary  string                   `json:"summary"`
	Ref      string                   `json:"ref,omitempty"`
	URL      string                   `json:"url,omitempty"`
}

// TodoCausalTraceResponse is GET /api/v1/todos/{id}/trace's answer: the to-do, its legacy trace events and their count.
type TodoCausalTraceResponse struct {
	TodoID wireids.TodoID         `json:"todo_id"`
	Title  string                 `json:"title"`
	Events []TodoCausalTraceEvent `json:"events"`
	Count  int                    `json:"count"`
}
