package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// RouteOverviewDigest is the read-only server-owned overview digest (PR-D2): deterministic categorization,
// explainable priority Top-N and switchable theme clusters for /overview and the other surfaces that share the
// same口径. The manager derives it in internal/assistant/overviewdigest; the hub relays the pattern like the
// other assistant routes.
const RouteOverviewDigest = "GET /api/v1/assistant/overview-digest"

// FeishuCardChartsSetting is the manager setting that disables native VChart
// blocks independently of their deterministic table/text fallbacks.
const FeishuCardChartsSetting = "feishu.card_charts.enabled"

func init() {
	Routes = append(Routes, RouteOverviewDigest)
}

// OverviewDigestID is the typed id of one ranked digest item: a to-do/ask/decision id or a scheduled task id
// (the Kind field says which). It is a named contract type so the bare-id ratchet keeps ids typed.
type OverviewDigestID string

// OverviewDigestKind is the closed set of ranked-item kinds.
type OverviewDigestKind string

const (
	OverviewDigestKindTodo       OverviewDigestKind = "todo"
	OverviewDigestKindAsk        OverviewDigestKind = "ask"
	OverviewDigestKindAcceptance OverviewDigestKind = "acceptance"
	OverviewDigestKindDecision   OverviewDigestKind = "decision"
	OverviewDigestKindTask       OverviewDigestKind = "task"
)

// OverviewDigestWaitKind distinguishes an owner decision from owner verification of accepted work.
type OverviewDigestWaitKind string

const (
	OverviewDigestWaitNone       OverviewDigestWaitKind = ""
	OverviewDigestWaitDecision   OverviewDigestWaitKind = "decision"
	OverviewDigestWaitAcceptance OverviewDigestWaitKind = "acceptance"
)

// OverviewLifecycleState is the persisted item-lifecycle observation state (PR #22879).
type OverviewLifecycleState string

const (
	OverviewLifecycleActive           OverviewLifecycleState = "active"
	OverviewLifecycleNeedsRecheck     OverviewLifecycleState = "needs_recheck"
	OverviewLifecycleExpired          OverviewLifecycleState = "expired"
	OverviewLifecycleRecipientInvalid OverviewLifecycleState = "recipient_invalid"
	OverviewLifecycleUnset            OverviewLifecycleState = "unset"
)

// OverviewDigest is the whole answer of GET /api/v1/assistant/overview-digest. Every field is omitempty so an
// older client or a newer manager rolling back keeps parsing the parts it knows.
type OverviewDigest struct {
	// GeneratedAt is the deterministic as-of instant the scoring used (the request clock, UTC); always set.
	GeneratedAt time.Time `json:"generated_at,omitzero"`
	// Axis is the grouping axis Clusters was built with: category, direction or project.
	Axis string `json:"axis,omitempty"`
	// TopN is the ranked priority list, highest score first; only items carrying a hard signal qualify.
	TopN []OverviewPriorityItem `json:"top_n,omitempty"`
	// Clusters are the theme groups on Axis, ordered by urgency then key.
	Clusters []OverviewCluster `json:"clusters,omitempty"`
	// Totals are the population counts behind the digest.
	Totals *OverviewDigestTotals `json:"totals,omitempty"`
}

// OverviewDigestTotals summarizes the input population.
type OverviewDigestTotals struct {
	// Items is every row the root wired in (open and closed).
	Items int `json:"items,omitempty"`
	// Open is the number of still-open items.
	Open int `json:"open,omitempty"`
	// WaitingOnOwner is the number of open ask/decision cards waiting on an owner decision.
	WaitingOnOwner int `json:"waiting_on_owner,omitempty"`
	// AcceptancePending is the number of open accepted-work cards waiting on owner verification.
	AcceptancePending int `json:"acceptance_pending,omitempty"`
	// TopN is the number of ranked items returned.
	TopN int `json:"top_n,omitempty"`
	// Clusters is the number of non-empty clusters returned.
	Clusters int `json:"clusters,omitempty"`
}

// OverviewPriorityItem is one ranked thing the owner should handle, with the stable machine-readable reasons
// that produced its score. The web renders reason labels from Code via its catalog; Params carry the numbers.
type OverviewPriorityItem struct {
	// ID is the todo/ask/decision id, or the scheduled task id for Kind "task".
	ID OverviewDigestID `json:"id"`
	// Kind is one of the OverviewDigestKind closed set.
	Kind OverviewDigestKind `json:"kind,omitempty"`
	// Title is the persisted title (never model-generated in this baseline).
	Title string `json:"title,omitempty"`
	// ClusterKey/ClusterLabel name the theme cluster this item belongs to on the requested axis.
	ClusterKey   string `json:"cluster_key,omitempty"`
	ClusterLabel string `json:"cluster_label,omitempty"`
	// Score is the deterministic additive score; higher ranks first.
	Score int `json:"score"`
	// Reasons are the hard signals behind the score, in canonical precedence order.
	Reasons []OverviewReason `json:"reasons,omitempty"`
	// AgeSeconds is the item's age since creation where relevant.
	AgeSeconds int64 `json:"age_seconds,omitempty"`
	// WaitingSeconds is how long an owner decision or verification has been waiting (AskedAt or creation).
	WaitingSeconds int64 `json:"waiting_seconds,omitempty"`
	// WaitKind says whether WaitingSeconds belongs to a decision or accepted-work verification.
	WaitKind OverviewDigestWaitKind `json:"wait_kind,omitempty"`
	// ObservedAt is when the underlying owner decision or verification was asked. It dates the values in Title;
	// it does not claim they were refreshed at GeneratedAt. Older managers omit it, and older clients ignore it.
	ObservedAt time.Time `json:"observed_at,omitzero"`
	// BoardBucket is the server board projection section key (needs_you, in_progress, ...).
	BoardBucket string `json:"board_bucket,omitempty"`
	// LifecycleState is the persisted lifecycle observation state.
	LifecycleState OverviewLifecycleState `json:"lifecycle_state,omitempty"`
	// Priority is the persisted owner priority ("high"/"low"/"").
	Priority string `json:"priority,omitempty"`
	// BlockedChildren is the number of open part_of children this item blocks.
	BlockedChildren int `json:"blocked_children,omitempty"`
	// DueAt is the business due clock when set (zero omitted via omitzero).
	DueAt time.Time `json:"due_at,omitzero"`
	// DeepLink carries the ids the clients click through with.
	DeepLink *OverviewDeepLink `json:"deep_link,omitempty"`
}

// OverviewReason is one stable scoring signal. Code values are a contract: clients map them to localized labels
// and must ignore codes they do not know. Params is the typed detail set for the code; nil when the signal carries
// no numbers or strings.
type OverviewReason struct {
	Code   string                `json:"code"`
	Params *OverviewReasonParams `json:"params,omitempty"`
}

// OverviewReasonParams is the closed, typed detail set a reason may attach. Every field is omitempty so the JSON
// object carries only what the code produced; the web reads the snake_case keys it knows.
type OverviewReasonParams struct {
	AgeSeconds       int64                  `json:"age_seconds,omitempty"`
	AgeHours         int64                  `json:"age_hours,omitempty"`
	AgeDays          int64                  `json:"age_days,omitempty"`
	Children         int                    `json:"children,omitempty"`
	Fails            int                    `json:"fails,omitempty"`
	Active           bool                   `json:"active,omitempty"`
	Enabled          bool                   `json:"enabled,omitempty"`
	Source           string                 `json:"source,omitempty"`
	Field            string                 `json:"field,omitempty"`
	Level            string                 `json:"level,omitempty"`
	Kind             OverviewDigestKind     `json:"kind,omitempty"`
	State            OverviewLifecycleState `json:"state,omitempty"`
	OverdueSeconds   int64                  `json:"overdue_seconds,omitempty"`
	RemainingSeconds int64                  `json:"remaining_seconds,omitempty"`
	BackoffUntil     string                 `json:"backoff_until,omitempty"`
	ExpiresAt        string                 `json:"expires_at,omitempty"`
	ReviewAt         string                 `json:"review_at,omitempty"`
	Irreversible     bool                   `json:"irreversible,omitempty"`
	Outward          bool                   `json:"outward,omitempty"`
}

// OverviewDeepLink are the click-through hints for a priority item. The web builds its /todos?id= or /routines
// route from them; session/conversation hints are for surfaces that can open the originating chat.
type OverviewDeepLink struct {
	TodoID         OverviewDigestID       `json:"todo_id,omitempty"`
	TaskID         OverviewDigestID       `json:"task_id,omitempty"`
	SessionID      wireids.SessionID      `json:"session_id,omitempty"`
	ConversationID wireids.ConversationID `json:"conversation_id,omitempty"`
}

// OverviewCluster is one theme group on the requested axis.
type OverviewCluster struct {
	// Key is the axis value: a category id, direction id, project slug, or the ungrouped sentinel.
	Key string `json:"key"`
	// Label is the resolved category/direction name or the project slug; empty for the ungrouped sentinel so the
	// client can localize the fallback.
	Label string `json:"label,omitempty"`
	// Axis echoes the axis this cluster was built on.
	Axis string `json:"axis,omitempty"`
	// Total is every wired item in the group (open and closed).
	Total int `json:"total"`
	// Open is the number of still-open items in the group (the card's primary active count).
	Open int `json:"open"`
	// Score is the sum of the open items' priority scores, for deterministic urgency ordering.
	Score int `json:"score,omitempty"`
	// NeedsYou is the count in the needs_you board bucket.
	NeedsYou int `json:"needs_you,omitempty"`
	// Buckets maps board section key -> count.
	Buckets map[string]int `json:"buckets,omitempty"`
	// Lifecycle maps persisted lifecycle state -> count (the "unset" sentinel covers empty state).
	Lifecycle map[string]int `json:"lifecycle,omitempty"`
	// AgeBuckets maps the stable age-bucket keys (lt_1d, d1_7, d7_30, gt_30d) -> count.
	AgeBuckets map[string]int `json:"age_buckets,omitempty"`
	// TopItemIDs are the up-to-three highest-ranked item ids in the cluster.
	TopItemIDs []OverviewDigestID `json:"top_item_ids,omitempty"`
}

// OverviewDigestInput is what the assistant root wires into the pure overviewdigest builder. The subpackage never
// imports the assistant root: the root maps its projected listedTodo rows, category catalog/assignments, direction
// labels and schedule tasks into these DTOs with thin calls. Time is supplied by the caller (the handler passes the
// request clock; tests pass a fixed instant) so scoring is deterministic. These fields are an in-process wiring
// seam, not a bus contract, so they carry no JSON tags.
type OverviewDigestInput struct {
	Now            time.Time
	Axis           string
	TopNLimit      int
	CategoryNames  map[string]string
	DirectionNames map[string]string
	Items          []OverviewDigestItem
	Tasks          []OverviewDigestTask
}

// OverviewDigestItem is one to-do/ask/decision row's hard signals, already projected and classified by the root.
type OverviewDigestItem struct {
	ID    OverviewDigestID
	Kind  OverviewDigestKind
	Title string
	Open  bool

	// BoardBucket is classifyBoardSection's section key for the hydrated row.
	BoardBucket string

	// Grouping axes.
	CategoryID  TodoCategoryID
	DirectionID wireids.ConversationID
	Project     string

	CreatedAt time.Time
	// MergedInto is the existing explicit topology edge, never an inferred prose/title relationship. ReopenedAt
	// keeps an owner's later reopen fail-open as a separate current matter.
	MergedInto OverviewDigestID
	ReopenedAt time.Time

	// WaitingSince is when the owner decision/verification started waiting (TodoDecisionAsk.AskedAt); the zero value
	// falls back to CreatedAt for waiting cards.
	WaitingSince time.Time
	// WaitingKind is the typed owner wait. AskWaiting is the legacy decision-only fallback for existing in-process
	// callers; production hydration sets WaitingKind explicitly so acceptance never becomes a decision.
	WaitingKind OverviewDigestWaitKind
	AskWaiting  bool

	// Priority is the persisted todo priority; PushLevel is a readily available push-grading level ("p0"/"p1")
	// when the root has one, else empty.
	Priority  string
	PushLevel string

	// Business clocks (zero when unset).
	DueAt    time.Time
	RemindAt time.Time

	// Lifecycle observation columns from PR #22879.
	LifecycleState OverviewLifecycleState
	ExpiresAt      time.Time
	ReviewAt       time.Time

	// Persisted irreversible/outward hints (LifecycleProtected is creation-only and not a column): the root
	// derives these from the ask risk/origin/kind/decision rows.
	Irreversible bool
	Outward      bool

	// Blocking edges.
	PartOf string
	After  []string

	// Deep-link hints.
	ConversationID wireids.ConversationID
	Origin         string
	SessionID      wireids.SessionID
}

// OverviewDigestTask is one scheduled routine with its deterministic-backoff state (PR #22859).
type OverviewDigestTask struct {
	ID                  OverviewDigestID
	Title               string
	Enabled             bool
	DeterministicFails  int
	FailureBackoffUntil time.Time
	NextRun             time.Time
}
