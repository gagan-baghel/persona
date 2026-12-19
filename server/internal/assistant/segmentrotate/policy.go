// Package segmentrotate implements the opt-in idle automatic fresh-segment rotation
// policy, cooldown/backoff state book, and bounded UTF-8 cross-segment handoff
// sanitization used by the Assistant manager.
//
//persona:layer application
package segmentrotate

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	DefaultIdleMinutes             = 30
	DefaultTaskBoundaryIdleMinutes = 5
	DefaultMinCompactions          = 3
	DefaultMaxItems                = 1000
	DefaultMaxTokens               = 0
	DefaultCooldownMinutes         = 60
	DefaultFailureCooldownMinutes  = 30

	MinIdleMinutes            = 1
	MaxIdleMinutes            = 10080
	MaxMinCompactions         = 1000
	MaxItemsLimit             = 100000
	MaxTokensLimit            = int64(10_000_000_000)
	MaxCooldownMinutes        = 10080
	MaxFailureCooldownMinutes = 10080
	MaxSessionIDs             = 256
	MaxSessionIDLen           = 256

	MaxFailureBackoff = 6 * time.Hour
	ProbeRetryDelay   = 5 * time.Minute
	SweepTimeout      = 2 * time.Minute
	BatchKeep         = 7 * 24 * time.Hour

	// ProbeItemsLimit bounds the page read and fits the node's session.items limit.
	// The history tail can report positions beyond that page.
	ProbeItemsLimit = 500
)

type defaultTrueBool struct {
	set bool
	val bool
}

func (b *defaultTrueBool) UnmarshalJSON(data []byte) error {
	var raw json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if string(raw) == "null" {
		b.set, b.val = false, false
		return nil
	}
	var v bool
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	b.set, b.val = true, v
	return nil
}

type rawConfig struct {
	Enabled                 bool            `json:"enabled"`
	IdleMinutes             *int            `json:"idle_minutes,omitempty"`
	TaskBoundaryIdleMinutes *int            `json:"task_boundary_idle_minutes,omitempty"`
	MinCompactions          *int            `json:"min_compactions,omitempty"`
	MaxItems                *int            `json:"max_items,omitempty"`
	MaxTokens               *int64          `json:"max_tokens,omitempty"`
	CooldownMinutes         *int            `json:"cooldown_minutes,omitempty"`
	FailureCooldownMinutes  *int            `json:"failure_cooldown_minutes,omitempty"`
	IncludeMain             defaultTrueBool `json:"include_main"`
	IncludeLeaders          defaultTrueBool `json:"include_leaders"`
	SessionIDs              []string        `json:"session_ids,omitempty"`
	ExcludeSessionIDs       []string        `json:"exclude_session_ids,omitempty"`
}

// Config is the decoded assistant.auto_fresh_segment section of manager.json.
// The zero Config is disabled and preserves existing behavior unchanged.
type Config struct {
	enabled                 bool
	idleMinutes             *int
	taskBoundaryIdleMinutes *int
	minCompactions          *int
	maxItems                *int
	maxTokens               *int64
	cooldownMinutes         *int
	failureCooldownMinutes  *int
	includeMainSet          bool
	includeMain             bool
	includeLeadersSet       bool
	includeLeaders          bool
	sessionIDs              []string
	excludeSessionIDs       []string
}

// UnmarshalJSON decodes assistant.auto_fresh_segment from manager.json.
func (c *Config) UnmarshalJSON(data []byte) error {
	var raw rawConfig
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*c = Config{
		enabled:                 raw.Enabled,
		idleMinutes:             raw.IdleMinutes,
		taskBoundaryIdleMinutes: raw.TaskBoundaryIdleMinutes,
		minCompactions:          raw.MinCompactions,
		maxItems:                raw.MaxItems,
		maxTokens:               raw.MaxTokens,
		cooldownMinutes:         raw.CooldownMinutes,
		failureCooldownMinutes:  raw.FailureCooldownMinutes,
		sessionIDs:              slices.Clone(raw.SessionIDs),
		excludeSessionIDs:       slices.Clone(raw.ExcludeSessionIDs),
	}
	if raw.IncludeMain.set {
		c.includeMainSet, c.includeMain = true, raw.IncludeMain.val
	}
	if raw.IncludeLeaders.set {
		c.includeLeadersSet, c.includeLeaders = true, raw.IncludeLeaders.val
	}
	return nil
}

func validateSessionIDList(field string, list []string) error {
	if len(list) > MaxSessionIDs {
		return fmt.Errorf("assistant.auto_fresh_segment.%s must contain at most %d entries", field, MaxSessionIDs)
	}
	for i, raw := range list {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return fmt.Errorf("assistant.auto_fresh_segment.%s[%d] must not be empty", field, i)
		}
		if len(trimmed) > MaxSessionIDLen {
			return fmt.Errorf("assistant.auto_fresh_segment.%s[%d] exceeds %d bytes", field, i, MaxSessionIDLen)
		}
	}
	return nil
}

func normalizeSessionIDList(list []string) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		id := strings.TrimSpace(raw)
		if id == "" || slices.Contains(out, id) {
			continue
		}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Validate checks range bounds and fail-closed consistency rules for manager.json.
func (c Config) Validate() error {
	if c.idleMinutes != nil && (*c.idleMinutes < MinIdleMinutes || *c.idleMinutes > MaxIdleMinutes) {
		return fmt.Errorf("assistant.auto_fresh_segment.idle_minutes must be between %d and %d", MinIdleMinutes, MaxIdleMinutes)
	}
	if c.taskBoundaryIdleMinutes != nil && (*c.taskBoundaryIdleMinutes < 0 || *c.taskBoundaryIdleMinutes > MaxIdleMinutes) {
		return fmt.Errorf("assistant.auto_fresh_segment.task_boundary_idle_minutes must be between 0 and %d", MaxIdleMinutes)
	}
	if c.minCompactions != nil && (*c.minCompactions < 0 || *c.minCompactions > MaxMinCompactions) {
		return fmt.Errorf("assistant.auto_fresh_segment.min_compactions must be between 0 and %d", MaxMinCompactions)
	}
	if c.maxItems != nil && (*c.maxItems < 0 || *c.maxItems > MaxItemsLimit) {
		return fmt.Errorf("assistant.auto_fresh_segment.max_items must be between 0 and %d", MaxItemsLimit)
	}
	if c.maxTokens != nil && (*c.maxTokens < 0 || *c.maxTokens > MaxTokensLimit) {
		return fmt.Errorf("assistant.auto_fresh_segment.max_tokens must be between 0 and %d", MaxTokensLimit)
	}
	if c.cooldownMinutes != nil && (*c.cooldownMinutes < 1 || *c.cooldownMinutes > MaxCooldownMinutes) {
		return fmt.Errorf("assistant.auto_fresh_segment.cooldown_minutes must be between 1 and %d", MaxCooldownMinutes)
	}
	if c.failureCooldownMinutes != nil && (*c.failureCooldownMinutes < 1 || *c.failureCooldownMinutes > MaxFailureCooldownMinutes) {
		return fmt.Errorf("assistant.auto_fresh_segment.failure_cooldown_minutes must be between 1 and %d", MaxFailureCooldownMinutes)
	}
	if err := validateSessionIDList("session_ids", c.sessionIDs); err != nil {
		return err
	}
	if err := validateSessionIDList("exclude_session_ids", c.excludeSessionIDs); err != nil {
		return err
	}
	p := c.Resolve()
	if p.enabled {
		if p.minCompactions == 0 && p.maxItems == 0 && p.maxTokens == 0 {
			return fmt.Errorf("assistant.auto_fresh_segment: at least one of min_compactions, max_items, or max_tokens must be greater than 0 when enabled")
		}
		if !p.includeMain && !p.includeLeaders && len(p.sessionIDs) == 0 {
			return fmt.Errorf("assistant.auto_fresh_segment: at least one of include_main, include_leaders, or session_ids must be configured when enabled")
		}
	}
	return nil
}

// Resolve applies defaults to produce an immutable effective Policy.
func (c Config) Resolve() Policy {
	p := Policy{
		enabled:                 c.enabled,
		idleMinutes:             DefaultIdleMinutes,
		taskBoundaryIdleMinutes: DefaultTaskBoundaryIdleMinutes,
		minCompactions:          DefaultMinCompactions,
		maxItems:                DefaultMaxItems,
		maxTokens:               DefaultMaxTokens,
		cooldownMinutes:         DefaultCooldownMinutes,
		failureCooldownMinutes:  DefaultFailureCooldownMinutes,
		includeMain:             !c.includeMainSet || c.includeMain,
		includeLeaders:          !c.includeLeadersSet || c.includeLeaders,
		sessionIDs:              normalizeSessionIDList(c.sessionIDs),
		excludeSessionIDs:       normalizeSessionIDList(c.excludeSessionIDs),
	}
	if c.idleMinutes != nil {
		p.idleMinutes = *c.idleMinutes
	}
	if c.taskBoundaryIdleMinutes != nil {
		p.taskBoundaryIdleMinutes = *c.taskBoundaryIdleMinutes
	}
	if p.taskBoundaryIdleMinutes > p.idleMinutes {
		p.taskBoundaryIdleMinutes = p.idleMinutes
	}
	if c.minCompactions != nil {
		p.minCompactions = *c.minCompactions
	}
	if c.maxItems != nil {
		p.maxItems = *c.maxItems
	}
	if c.maxTokens != nil {
		p.maxTokens = *c.maxTokens
	}
	if c.cooldownMinutes != nil {
		p.cooldownMinutes = *c.cooldownMinutes
	}
	if c.failureCooldownMinutes != nil {
		p.failureCooldownMinutes = *c.failureCooldownMinutes
	}
	return p
}

// WithSettings applies the owner-facing settings to a copy of the file policy.
// Omitted overrides inherit the file values or built-in defaults.
func (c Config) WithSettings(patch assistantwire.AutoFreshSegmentPatch) Config {
	switch patch.Enabled {
	case assistantwire.AutoFreshSegmentEnabledOff:
		c.enabled = false
	case assistantwire.AutoFreshSegmentEnabledOn:
		c.enabled = true
	}
	c.idleMinutes = cmp.Or(patch.IdleMinutes, c.idleMinutes)
	c.minCompactions = cmp.Or(patch.MinCompactions, c.minCompactions)
	c.maxItems = cmp.Or(patch.MaxItems, c.maxItems)
	c.maxTokens = cmp.Or(patch.MaxTokens, c.maxTokens)
	return c
}

// Policy is the resolved runtime configuration for automatic idle and task-boundary fresh-segment rotation.
type Policy struct {
	enabled                 bool
	idleMinutes             int
	taskBoundaryIdleMinutes int
	minCompactions          int
	maxItems                int
	maxTokens               int64
	cooldownMinutes         int
	failureCooldownMinutes  int
	includeMain             bool
	includeLeaders          bool
	sessionIDs              []string
	excludeSessionIDs       []string
}

// NewPolicy constructs a Policy explicitly (used by tests).
func NewPolicy(enabled bool, idleMinutes, minCompactions, maxItems, cooldownMinutes, failureCooldownMinutes int, includeMain, includeLeaders bool) Policy {
	return Policy{
		enabled:                enabled,
		idleMinutes:            idleMinutes,
		minCompactions:         minCompactions,
		maxItems:               maxItems,
		cooldownMinutes:        cooldownMinutes,
		failureCooldownMinutes: failureCooldownMinutes,
		includeMain:            includeMain,
		includeLeaders:         includeLeaders,
	}
}

// WithTaskBoundary returns a copy of p configured with a shorter task-boundary idle window (minutes, 0 disables)
// and/or a sustained token threshold (0 disables).
func (p Policy) WithTaskBoundary(idleMinutes int, maxTokens int64) Policy {
	if idleMinutes < 0 {
		idleMinutes = 0
	}
	if p.idleMinutes > 0 && idleMinutes > p.idleMinutes {
		idleMinutes = p.idleMinutes
	}
	if maxTokens < 0 {
		maxTokens = 0
	}
	p.taskBoundaryIdleMinutes = idleMinutes
	p.maxTokens = maxTokens
	return p
}

// WithSessionFilters returns a copy of p with normalized session allowlist and denylist filters.
func (p Policy) WithSessionFilters(allow, exclude []string) Policy {
	p.sessionIDs = normalizeSessionIDList(allow)
	p.excludeSessionIDs = normalizeSessionIDList(exclude)
	return p
}

func (p Policy) Enabled() bool                { return p.enabled }
func (p Policy) IdleMinutes() int             { return p.idleMinutes }
func (p Policy) TaskBoundaryIdleMinutes() int { return p.taskBoundaryIdleMinutes }
func (p Policy) MinCompactions() int          { return p.minCompactions }
func (p Policy) MaxItems() int                { return p.maxItems }
func (p Policy) MaxTokens() int64             { return p.maxTokens }
func (p Policy) CooldownMinutes() int         { return p.cooldownMinutes }
func (p Policy) SessionIDs() []string         { return slices.Clone(p.sessionIDs) }
func (p Policy) ExcludeSessionIDs() []string  { return slices.Clone(p.excludeSessionIDs) }
func (p Policy) FailureCooldown() time.Duration {
	m := p.failureCooldownMinutes
	if m <= 0 {
		m = DefaultFailureCooldownMinutes
	}
	return time.Duration(m) * time.Minute
}
func (p Policy) Cooldown() time.Duration {
	m := p.cooldownMinutes
	if m <= 0 {
		m = DefaultCooldownMinutes
	}
	return time.Duration(m) * time.Minute
}
func (p Policy) IdleDuration() time.Duration { return time.Duration(p.idleMinutes) * time.Minute }
func (p Policy) TaskBoundaryIdleDuration() time.Duration {
	if p.taskBoundaryIdleMinutes <= 0 {
		return 0
	}
	return time.Duration(p.taskBoundaryIdleMinutes) * time.Minute
}
func (p Policy) IncludeMain() bool    { return p.includeMain }
func (p Policy) IncludeLeaders() bool { return p.includeLeaders }

// AllowsSession reports whether logical session sid is permitted by p.
// Precedence: exclude_session_ids (always denies) > non-empty session_ids allowlist > include_main / include_leaders.
func (p Policy) AllowsSession(sid string, isMain, isLeader bool) bool {
	if sid == "" {
		return false
	}
	if slices.Contains(p.excludeSessionIDs, sid) {
		return false
	}
	if len(p.sessionIDs) > 0 {
		return slices.Contains(p.sessionIDs, sid)
	}
	return (isMain && p.includeMain) || (isLeader && p.includeLeaders)
}

// SelectTargetSessions returns the deduplicated logical session IDs eligible under policy,
// applying exclude_session_ids > session_ids > include_main/include_leaders precedence
// and skipping sessions where skipDir(sid) is true (such as ended or outside directions).
func SelectTargetSessions(policy Policy, mainID string, leaders []string, skipDir func(sid string) bool) []string {
	var out []string
	add := func(sid string) {
		if sid == "" || slices.Contains(out, sid) {
			return
		}
		if skipDir != nil && skipDir(sid) {
			return
		}
		out = append(out, sid)
	}
	if len(policy.sessionIDs) > 0 {
		for _, sid := range policy.sessionIDs {
			if policy.AllowsSession(sid, sid == mainID, slices.Contains(leaders, sid)) {
				add(sid)
			}
		}
		return out
	}
	if mainID != "" && policy.AllowsSession(mainID, true, slices.Contains(leaders, mainID)) {
		add(mainID)
	}
	for _, leader := range leaders {
		if policy.AllowsSession(leader, leader == mainID, true) {
			add(leader)
		}
	}
	return out
}

// TriggerReason returns a concise observability string when active-segment metrics meet a
// configured threshold under full idle eligibility, or "" when rotation should not trigger.
func (p Policy) TriggerReason(compactions, itemCount int) string {
	return p.TriggerReasonFor(compactions, itemCount, 0, false)
}

// TriggerReasonFor returns a concise observability string when active-segment metrics meet a
// configured threshold. When taskBoundaryOnly is true (shorter idle window at a clean task
// boundary), only compaction-count and sustained token thresholds trigger early rotation.
func (p Policy) TriggerReasonFor(compactions, itemCount int, tokens int64, taskBoundaryOnly bool) string {
	if itemCount <= 0 && tokens <= 0 {
		return ""
	}
	prefix := ""
	if taskBoundaryOnly {
		prefix = "task_boundary:"
	}
	switch {
	case p.minCompactions > 0 && compactions >= p.minCompactions:
		return fmt.Sprintf("%scompactions=%d/%d", prefix, compactions, p.minCompactions)
	case p.maxTokens > 0 && tokens >= p.maxTokens:
		return fmt.Sprintf("%stokens=%d/%d", prefix, tokens, p.maxTokens)
	case !taskBoundaryOnly && p.maxItems > 0 && itemCount >= p.maxItems:
		return fmt.Sprintf("items=%d/%d", itemCount, p.maxItems)
	default:
		return ""
	}
}
