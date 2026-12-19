package assistantwire

import "time"

// CodeSpendingCapExceeded is the coded RPC / API error returned when a global
// spending cap blocks a model call or Agent run (#22316).
const CodeSpendingCapExceeded = "spending_cap_exceeded"

// SpendingCapSettingKey is the settings table key holding the persisted
// SpendingCapPolicy JSON.
const SpendingCapSettingKey = "spending_cap.policy"

// EventSpendingCapExceeded is the WebSocket event type broadcast when a window
// first crosses its spending cap.
const EventSpendingCapExceeded = "spending_cap_exceeded"

// Actions a SpendingCapPolicy takes when a window limit is reached.
const (
	// SpendingCapActionStop rejects non-exempt callers immediately and tells the owner once.
	SpendingCapActionStop = "stop"
	// SpendingCapActionAskOwner stops background/autonomous callers and asks the owner
	// to raise or reset the cap before interactive callers proceed.
	SpendingCapActionAskOwner = "ask_owner"
	// SpendingCapActionWarnOnly records spend and tells the owner once per window without blocking.
	SpendingCapActionWarnOnly = "warn_only"
)

// Caller priority levels carried on context for P0 exemption.
const (
	SpendingCapPriorityNormal = "normal"
	SpendingCapPriorityP0     = "p0"
)

// Caller classes recorded for observability and ask_owner / stop policy decisions.
const (
	SpendingCapCallerInteractive = "interactive"
	SpendingCapCallerBackground  = "background"
	SpendingCapCallerExtension   = "extension"
	SpendingCapCallerAgent       = "agent"
)

// Budget window names.
const (
	SpendingCapWindowDaily   = "daily"
	SpendingCapWindowMonthly = "monthly"
	SpendingCapWindowAll     = "all"
)

// Metric names reported when a window breaches its cap.
const (
	SpendingCapMetricCostUSD = "cost_usd"
	SpendingCapMetricTokens  = "tokens"
	SpendingCapMetricCalls   = "calls"
)

// SpendingCapWindowConfig bounds total spend within one calendar window.
// Nil or non-positive limits leave that dimension uncapped.
type SpendingCapWindowConfig struct {
	MaxCostUSD *float64 `json:"max_cost_usd,omitempty"`
	MaxTokens  *int64   `json:"max_tokens,omitempty"`
	MaxCalls   *int64   `json:"max_calls,omitempty"`
}

// SpendingCapPolicy is the owner-configured global spending cap covering both
// direct/CLI model calls and Agent usage across all computers (#22316).
type SpendingCapPolicy struct {
	Enabled  bool                    `json:"enabled"`
	Action   string                  `json:"action,omitempty"` // stop (default) | ask_owner | warn_only
	ExemptP0 bool                    `json:"exempt_p0,omitempty"`
	Daily    SpendingCapWindowConfig `json:"daily,omitempty"`
	Monthly  SpendingCapWindowConfig `json:"monthly,omitempty"`
}

// SpendingCapWindowUsage is the current accounting state for one calendar window.
type SpendingCapWindowUsage struct {
	Window           string     `json:"window"` // daily | monthly
	PeriodStart      time.Time  `json:"period_start"`
	ResetsAt         time.Time  `json:"resets_at"`
	Calls            int64      `json:"calls"`
	ModelCalls       int64      `json:"model_calls"`
	AgentRuns        int64      `json:"agent_runs"`
	InputTokens      int64      `json:"input_tokens"`
	OutputTokens     int64      `json:"output_tokens"`
	CacheReadTokens  int64      `json:"cache_read_tokens"`
	CacheWriteTokens int64      `json:"cache_write_tokens"`
	TotalTokens      int64      `json:"total_tokens"`
	EstimatedCostUSD float64    `json:"estimated_cost_usd"`
	Breached         bool       `json:"breached"`
	BreachMetric     string     `json:"breach_metric,omitempty"`
	OwnerNotified    bool       `json:"owner_notified"`
	OwnerNotifiedAt  *time.Time `json:"owner_notified_at,omitempty"`
}

// SpendingCapSourceUsage aggregates spend for one caller source within the current daily window.
type SpendingCapSourceUsage struct {
	Calls            int64   `json:"calls"`
	Tokens           int64   `json:"tokens"`
	EstimatedCostUSD float64 `json:"estimated_cost_usd"`
}

// SpendingCapSnapshot is the response payload of GET/PUT /api/v1/settings/spending-cap
// and POST /api/v1/settings/spending-cap/reset.
type SpendingCapSnapshot struct {
	Policy    SpendingCapPolicy                 `json:"policy"`
	Daily     SpendingCapWindowUsage            `json:"daily"`
	Monthly   SpendingCapWindowUsage            `json:"monthly"`
	BySource  map[string]SpendingCapSourceUsage `json:"by_source,omitempty"`
	UpdatedAt time.Time                         `json:"updated_at"`
}

// SpendingCapResetRequest is the optional request body of POST /api/v1/settings/spending-cap/reset.
type SpendingCapResetRequest struct {
	Window string `json:"window,omitempty"` // daily | monthly | all (default)
}

// SpendingCapNotice describes a first-time cap breach in a window, delivered to the owner once.
type SpendingCapNotice struct {
	Window       string    `json:"window"`
	PeriodStart  time.Time `json:"period_start"`
	ResetsAt     time.Time `json:"resets_at"`
	Metric       string    `json:"metric"`
	Action       string    `json:"action"`
	UsedCostUSD  float64   `json:"used_cost_usd,omitempty"`
	LimitCostUSD float64   `json:"limit_cost_usd,omitempty"`
	UsedTokens   int64     `json:"used_tokens,omitempty"`
	LimitTokens  int64     `json:"limit_tokens,omitempty"`
	UsedCalls    int64     `json:"used_calls,omitempty"`
	LimitCalls   int64     `json:"limit_calls,omitempty"`
	Source       string    `json:"source,omitempty"`
	Summary      string    `json:"summary"`
}

var spendingCapRoutes = []string{
	"GET /api/v1/settings/spending-cap",
	"PUT /api/v1/settings/spending-cap",
	"POST /api/v1/settings/spending-cap/reset",
}

func init() { Routes = append(Routes, spendingCapRoutes...) }
