package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// TrayInput is what the manager sorts one conversation's tray from (assistant/tray, #25810): the to-dos, sessions,
// pending cards, plans, feed and task card slots as the clients get them, under the same JSON names, so a row of each
// decodes straight into it (spec/fixtures/entries writes its inputs this way). The tray reads only the fields below.
type TrayInput struct {
	// Conversation is the conversation whose tray this is; Main the main conversation, which watches every task and the
	// Agents opened by hand.
	Conversation wireids.ConversationID `json:"conversation"`
	Main         wireids.ConversationID `json:"main,omitempty"`
	// ConversationMachine is the machine the conversation's own session runs on, when its row is not in Sessions.
	ConversationMachine wireids.MachineID `json:"conversation_machine,omitempty"`
	// BackgroundSupervisor is the background supervisor's conversation, whose own asks the main conversation lists.
	BackgroundSupervisor wireids.SessionID `json:"background_supervisor,omitempty"`
	// Now is when the tray is sorted: the 48-hour shelving line and the 24-hour Finished window read it.
	Now time.Time `json:"now"`
	// SideFold says the hub folds side sessions into their parent (the sessions_side_fold feature).
	SideFold     bool                `json:"side_fold,omitempty"`
	Todos        []TrayTodo          `json:"todos"`
	Sessions     []proto.Session     `json:"sessions"`
	Interactions []proto.Interaction `json:"interactions"`
	// Plans are the task plans by id.
	Plans map[string]TrayPlan `json:"plans"`
	// Feed is the conversation's feed; Cards its task card slots (the feed route's task_cards).
	Feed  []FeedItem `json:"feed"`
	Cards []TaskCard `json:"cards,omitempty"`
}

// TrayTodoKind is a to-do's kind ("concern" is the only one the tray reads); TrayItemType its item type (personal,
// quick, concern, task, goal); TrayStartError why its Agent did not start.
type (
	TrayTodoKind   string
	TrayItemType   string
	TrayStartError string
)

// TrayTodo is one to-do as GET /api/v1/todos lists it, the fields the tray reads.
type TrayTodo struct {
	ID       wireids.TodoID `json:"id"`
	Title    string         `json:"title"`
	Kind     TrayTodoKind   `json:"kind,omitempty"`
	ItemType TrayItemType   `json:"item_type,omitempty"`
	Audience string         `json:"audience,omitempty"`
	// Origin is the conversation that handed it out; empty for a to-do made by hand.
	Origin string `json:"origin,omitempty"`
	// PlanID is its plan; PartOf its parent to-do; After and PrerequisiteBlockers the to-dos it waits for (the latter
	// strict: absent from an older hub, present and maybe empty from a newer one).
	PlanID               TrayPlanID          `json:"plan_id,omitempty"`
	PartOf               wireids.TodoID      `json:"part_of,omitempty"`
	After                []string            `json:"after,omitempty"`
	PrerequisiteBlockers []string            `json:"prerequisite_blockers"`
	CreatedAt            time.Time           `json:"created_at,omitzero"`
	UpdatedAt            time.Time           `json:"updated_at,omitzero"`
	DoneAt               time.Time           `json:"done_at,omitzero"`
	DoneBy               string              `json:"done_by,omitempty"`
	CancelledAt          time.Time           `json:"cancelled_at,omitzero"`
	ReopenedAt           time.Time           `json:"reopened_at,omitzero"`
	SeenAt               time.Time           `json:"seen_at,omitzero"`
	RestoredAt           time.Time           `json:"restored_at,omitzero"`
	SomedayUntil         time.Time           `json:"someday_until,omitzero"`
	DueAt                time.Time           `json:"due_at,omitzero"`
	DueDate              string              `json:"due_date,omitempty"`
	StartError           TrayStartError      `json:"start_error,omitempty"`
	Quiet                bool                `json:"quiet,omitempty"`
	Agents               []TrayAgent         `json:"agents"`
	Supervision          *TraySupervision    `json:"supervision,omitempty"`
	Ask                  *TrayAsk            `json:"ask,omitempty"`
	DecisionReview       *TrayDecisionReview `json:"decision_review,omitempty"`
	DecisionLater        *TodoDecisionLater  `json:"decision_later,omitempty"`
	Delivery             *TrayDelivery       `json:"delivery,omitempty"`
	ResultReport         *TrayResultReport   `json:"result_report,omitempty"`
	Wait                 *TodoWait           `json:"wait,omitempty"`
	PrimaryWait          *TodoPrimaryWait    `json:"primary_wait,omitempty"`
	Check                *TrayCheck          `json:"check,omitempty"`
	RepoGate             *RepoGate           `json:"repo_gate,omitempty"`
	PRURL                string              `json:"pr_url,omitempty"`
	PRStatus             *TrayPR             `json:"pr_status,omitempty"`
	OtherPRs             []TrayPR            `json:"other_prs,omitempty"`
	ActiveBlockers       []TodoActiveBlocker `json:"active_blockers,omitempty"`
	Brief                *TrayBrief          `json:"brief,omitempty"`
	Responsible          *TrayResponsible    `json:"responsible,omitempty"`
	ChildSummary         *TrayChildSummary   `json:"child_summary,omitempty"`
	// View is the manager's view of the to-do (#10226).
	View *TodoSummary `json:"view,omitempty"`
}

// TrayPlanID is a task plan's id.
type TrayPlanID string

// TrayAgent is one of a to-do's Agents.
type TrayAgent struct {
	MachineID   wireids.MachineID `json:"machine_id"`
	SessionID   wireids.SessionID `json:"session_id"`
	ReleasedAt  time.Time         `json:"released_at,omitzero"`
	DismissedAt time.Time         `json:"dismissed_at,omitzero"`
	StartError  TrayStartError    `json:"start_error,omitempty"`
}

// TrayReviewState is a supervision's state: pending_review, needs_user, user_check, accepted, parked, cancelled,
// rework, and later ones.
type TrayReviewState string

// TraySupervision is a supervised task's supervision.
type TraySupervision struct {
	Supervisor string          `json:"supervisor,omitempty"`
	State      TrayReviewState `json:"state,omitempty"`
	UpdatedAt  time.Time       `json:"updated_at,omitzero"`
	Parked     *TrayParked     `json:"parked,omitempty"`
	Reviews    []TrayReview    `json:"reviews,omitempty"`
	Progress   *TrayProgress   `json:"progress,omitempty"`
}

// TrayParkEvidenceKind is what a park rests on (external_event names the exact pending card).
type TrayParkEvidenceKind string

// TrayParked is a supervisor's hold.
type TrayParked struct {
	Evidence *TrayParkEvidence `json:"evidence,omitempty"`
}

// TrayParkEvidence is what a hold rests on.
type TrayParkEvidence struct {
	Kind          TrayParkEvidenceKind  `json:"kind,omitempty"`
	InteractionID wireids.InteractionID `json:"interaction_id,omitempty"`
}

// TrayReview is one supervisor review.
type TrayReview struct {
	At      time.Time `json:"at,omitzero"`
	Verdict string    `json:"verdict,omitempty"`
}

// TrayProgress is an Agent's latest progress report.
type TrayProgress struct {
	At time.Time `json:"at,omitzero"`
}

// TrayAsk is the ask a to-do waits on: a verdict line, its round and its outcome (decide, cannot, done, or none for a
// "please verify").
type TrayAsk struct {
	Verdict   string           `json:"verdict,omitempty"`
	AskedAt   time.Time        `json:"asked_at,omitzero"`
	Outcome   string           `json:"outcome,omitempty"`
	Questions []proto.Question `json:"questions,omitempty"`
}

// TrayDismissalID is the owner's Don't handle on a decision round.
type TrayDismissalID string

// TrayDecisionReview is the decision round the owner may have dismissed.
type TrayDecisionReview struct {
	DismissalID TrayDismissalID `json:"dismissal_id,omitempty"`
	ReviewAt    time.Time       `json:"review_at,omitzero"`
}

// TrayDeliveryState is where finished work stands: live, pr, merged, off, none, and later ones.
type TrayDeliveryState string

// TrayDelivery is where a task's finished work stands and who can unhold it (user, agent, other, supervisor).
type TrayDelivery struct {
	State   TrayDeliveryState `json:"state,omitempty"`
	Unblock string            `json:"unblock,omitempty"`
	At      time.Time         `json:"at,omitzero"`
}

// TrayReportState is where a result report stands (delivered, or not yet).
type TrayReportState string

// TrayResultReport is a task's result report.
type TrayResultReport struct {
	State TrayReportState `json:"state,omitempty"`
}

// TrayCheck is a completion check; the tray reads only that there is one.
type TrayCheck struct {
	Verdict string `json:"verdict,omitempty"`
}

// TrayBrief is a dispatch brief; the tray reads only that there is one.
type TrayBrief struct {
	Goal string `json:"goal,omitempty"`
}

// TrayPRState is a pull request's state (open, closed, merged).
type TrayPRState string

// TrayPR is one pull request's facts as the hub last checked them.
type TrayPR struct {
	URL       string      `json:"url,omitempty"`
	State     TrayPRState `json:"state,omitempty"`
	Draft     bool        `json:"draft,omitempty"`
	CheckedAt time.Time   `json:"checked_at,omitzero"`
}

// TrayResponsibleKind is who answers for a to-do: a session or a person.
type TrayResponsibleKind string

// TrayResponsible is who answers for a to-do.
type TrayResponsible struct {
	Kind TrayResponsibleKind `json:"kind,omitempty"`
	Name string              `json:"name,omitempty"`
}

// TrayChildSummary is the hub's count of a to-do's subtasks.
type TrayChildSummary struct {
	Working int `json:"working,omitempty"`
}

// TrayPlanState is a plan's state: open (waiting for Start), started, dismissed.
type TrayPlanState string

// TrayPlan is one task plan.
type TrayPlan struct {
	ID           TrayPlanID     `json:"id"`
	Conversation string         `json:"conversation"`
	State        TrayPlanState  `json:"state"`
	Space        string         `json:"space,omitempty"`
	CreatedAt    time.Time      `json:"created_at,omitzero"`
	Tasks        []TrayPlanTask `json:"tasks"`
}

// TrayPlanTask is one task of a plan: the to-do it made, and why it did not start.
type TrayPlanTask struct {
	TodoID wireids.TodoID `json:"todo_id,omitempty"`
	Error  TrayStartError `json:"error,omitempty"`
}
