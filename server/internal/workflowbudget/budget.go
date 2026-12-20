// Package workflowbudget enforces durable per-workflow/lineage budgets across retries,
// nested spawns, model switches, and Manager restarts, defaulting to non-blocking shadow mode.
//
//persona:layer application
package workflowbudget

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/breakerreg"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	maxCostUSD       = 1e9
	maxDigestPending = 256
)

type (
	Mode      struct{ code string }
	State     struct{ code string }
	Dimension struct{ code string }
	ScopeKind struct{ code string }
)

var (
	ModeShadow, ModeEnforce, ModeOff                        = Mode{"shadow"}, Mode{"enforce"}, Mode{"off"}
	StateActive, StatePaused, StateCompleted                = State{"active"}, State{"paused"}, State{"completed"}
	DimNone, DimTokens, DimCostUSD, DimDeadline             = Dimension{""}, Dimension{"tokens"}, Dimension{"cost_usd"}, Dimension{"deadline"}
	DimAttempts, DimDepth, DimChildren, DimGlobalDailySpend = Dimension{"attempts"}, Dimension{"depth"}, Dimension{"children"}, Dimension{"global_daily_spend"}
	ScopeTodoTree, ScopeA2ATree, ScopeLineage               = ScopeKind{"todo_tree"}, ScopeKind{"a2a_tree"}, ScopeKind{"lineage"}
	modesMap                                                = map[string]Mode{"shadow": ModeShadow, "enforce": ModeEnforce, "off": ModeOff}
	statesMap                                               = map[string]State{"active": StateActive, "paused": StatePaused, "completed": StateCompleted}
	dimsMap                                                 = map[string]Dimension{"tokens": DimTokens, "cost_usd": DimCostUSD, "deadline": DimDeadline, "attempts": DimAttempts, "depth": DimDepth, "children": DimChildren, "global_daily_spend": DimGlobalDailySpend}
)

func ParseMode(s string) Mode {
	return cmp.Or(modesMap[strings.ToLower(strings.TrimSpace(s))], ModeShadow)
}
func ParseState(s string) State         { return statesMap[strings.ToLower(strings.TrimSpace(s))] }
func ParseDimension(s string) Dimension { return dimsMap[strings.ToLower(strings.TrimSpace(s))] }
func (m Mode) String() string           { return cmp.Or(m.code, "shadow") }
func (s State) String() string          { return s.code }
func (d Dimension) String() string      { return d.code }
func (k ScopeKind) String() string      { return cmp.Or(k.code, "lineage") }

type Limits struct {
	policy   assistantwire.WorkflowBudgetPolicy
	deadline time.Time
}

func DefaultLimits() Limits {
	return Limits{policy: assistantwire.WorkflowBudgetPolicy{MaxTokens: 20_000_000, MaxCostUSD: 50, DefaultDeadlineSeconds: 86400, MaxAttempts: 20, MaxDepth: 3, MaxChildren: 12}}
}
func NewLimits(p assistantwire.WorkflowBudgetPolicy, deadline time.Time) Limits {
	p.MaxTokens, p.DefaultDeadlineSeconds, p.MaxAttempts, p.MaxDepth, p.MaxChildren = max(p.MaxTokens, 0), max(p.DefaultDeadlineSeconds, 0), max(p.MaxAttempts, 0), max(p.MaxDepth, 0), max(p.MaxChildren, 0)
	if math.IsNaN(p.MaxCostUSD) || math.IsInf(p.MaxCostUSD, 0) || p.MaxCostUSD < 0 {
		p.MaxCostUSD = 0
	} else if p.MaxCostUSD > maxCostUSD {
		p.MaxCostUSD = maxCostUSD
	}
	return Limits{policy: p, deadline: deadline.UTC()}
}
func (l Limits) Policy() assistantwire.WorkflowBudgetPolicy { return l.policy }
func (l Limits) Deadline() time.Time                        { return l.deadline }
func (l Limits) isZero() bool {
	return l.policy == (assistantwire.WorkflowBudgetPolicy{}) && l.deadline.IsZero()
}
func (l Limits) Narrow(c Limits) Limits {
	a, b := l.policy, c.policy
	nar := func(x, y int64) int64 {
		if x > 0 && y > 0 {
			return min(x, y)
		}
		return max(x, y, 0)
	}
	cost := max(a.MaxCostUSD, b.MaxCostUSD, 0)
	if a.MaxCostUSD > 0 && b.MaxCostUSD > 0 {
		cost = min(a.MaxCostUSD, b.MaxCostUSD)
	}
	dead := cmp.Or(l.deadline, c.deadline).UTC()
	if !l.deadline.IsZero() && !c.deadline.IsZero() && c.deadline.Before(l.deadline) {
		dead = c.deadline.UTC()
	}
	return Limits{deadline: dead, policy: assistantwire.WorkflowBudgetPolicy{MaxTokens: nar(a.MaxTokens, b.MaxTokens), MaxCostUSD: cost, DefaultDeadlineSeconds: nar(a.DefaultDeadlineSeconds, b.DefaultDeadlineSeconds), MaxAttempts: int(nar(int64(a.MaxAttempts), int64(b.MaxAttempts))), MaxDepth: int(nar(int64(a.MaxDepth), int64(b.MaxDepth))), MaxChildren: int(nar(int64(a.MaxChildren), int64(b.MaxChildren)))}}
}

type Scope struct {
	workflow       assistantwire.WorkflowID
	lineage        string
	rootTodo       wireids.TodoID
	originConv     wireids.ConversationID
	scopeKind      ScopeKind
	depth          int
	rootLimits     Limits
	overrideLimits Limits
	hasOverride    bool
}

func NewScope(workflow assistantwire.WorkflowID, kind ScopeKind, lineage string, rootTodo wireids.TodoID, originConv wireids.ConversationID) Scope {
	return Scope{workflow: workflow, scopeKind: kind, lineage: lineage, rootTodo: rootTodo, originConv: originConv}
}
func (s Scope) WithLimits(l Limits) Scope { s.rootLimits = l; return s }
func (s Scope) Child(tighter Limits) Scope {
	s.depth++
	if !tighter.isZero() {
		s.overrideLimits = s.overrideLimits.Narrow(tighter)
		s.hasOverride = true
	}
	return s
}
func (s Scope) WorkflowID() assistantwire.WorkflowID       { return s.workflow }
func (s Scope) Lineage() string                            { return s.lineage }
func (s Scope) RootTodoID() wireids.TodoID                 { return s.rootTodo }
func (s Scope) OriginConversation() wireids.ConversationID { return s.originConv }
func (s Scope) ScopeKind() ScopeKind                       { return s.scopeKind }
func (s Scope) Depth() int                                 { return s.depth }
func (s Scope) Limits() Limits                             { return s.rootLimits.Narrow(s.overrideLimits) }

type scopeCtxKey struct{}

func WithScope(ctx context.Context, s Scope) context.Context {
	return context.WithValue(cmp.Or(ctx, context.Background()), scopeCtxKey{}, s)
}
func ScopeFromContext(ctx context.Context) (Scope, bool) {
	if ctx == nil {
		return Scope{}, false
	}
	s, ok := ctx.Value(scopeCtxKey{}).(Scope)
	return s, ok && s.workflow != ""
}

type ReservationRequest struct {
	scope                    Scope
	reserveTokens            int64
	addAttempts, addChildren int
}

func NewReservation(scope Scope, reserveTokens int64, addAttempts, addChildren int) ReservationRequest {
	return ReservationRequest{scope: scope, reserveTokens: max(reserveTokens, 0), addAttempts: max(addAttempts, 0), addChildren: max(addChildren, 0)}
}
func (r ReservationRequest) Scope() Scope { return r.scope }

type ReservationResult struct {
	allowed, shadowBreached, justPaused bool
	dimension                           Dimension
	snapshot                            Snapshot
}

func (r ReservationResult) Allowed() bool        { return r.allowed }
func (r ReservationResult) ShadowBreached() bool { return r.shadowBreached }
func (r ReservationResult) JustPaused() bool     { return r.justPaused }
func (r ReservationResult) Dimension() Dimension { return r.dimension }
func (r ReservationResult) Snapshot() Snapshot   { return r.snapshot }

type UsageDelta struct{ inTok, outTok, crTok, cwTok, costMicro, relRes int64 }

func NewUsageDelta(in, out, cr, cw int64, costUSD float64, releaseReserved int64) UsageDelta {
	var micro int64
	if !math.IsNaN(costUSD) && !math.IsInf(costUSD, 0) && costUSD > 0 {
		micro = int64(math.Round(min(costUSD, maxCostUSD) * 1e6))
	}
	return UsageDelta{inTok: max(in, 0), outTok: max(out, 0), crTok: max(cr, 0), cwTok: max(cw, 0), costMicro: micro, relRes: max(releaseReserved, 0)}
}
func (u UsageDelta) TotalTokens() int64 { return u.inTok + u.outTok + u.crTok + u.cwTok }

type Snapshot struct {
	dto assistantwire.WorkflowBudgetSnapshot
}

func (s Snapshot) DTO() assistantwire.WorkflowBudgetSnapshot { return s.dto }
func (s Snapshot) WorkflowID() assistantwire.WorkflowID      { return s.dto.WorkflowID }
func (s Snapshot) State() State                              { return ParseState(string(s.dto.State)) }
func (s Snapshot) PausedDimension() Dimension                { return ParseDimension(string(s.dto.PausedDimension)) }

type PausedError struct {
	workflow  assistantwire.WorkflowID
	dimension Dimension
	reason    string
	snapshot  Snapshot
}

func (e *PausedError) Error() string {
	if e == nil {
		return "workflow budget paused"
	}
	return fmt.Sprintf("workflow budget paused (%s: %s)", e.dimension.String(), cmp.Or(e.reason, "limit reached"))
}
func (e *PausedError) WorkflowID() assistantwire.WorkflowID {
	if e == nil {
		return ""
	}
	return e.workflow
}
func (e *PausedError) Dimension() Dimension {
	if e == nil {
		return DimNone
	}
	return e.dimension
}
func (e *PausedError) Reason() string {
	if e == nil {
		return ""
	}
	return e.reason
}
func (e *PausedError) Snapshot() Snapshot {
	if e == nil {
		return Snapshot{}
	}
	return e.snapshot
}
func (e *PausedError) RPCError() *rpc.Error {
	return &rpc.Error{Code: assistantwire.CodeWorkflowBudgetPaused, Message: e.Error()}
}
func IsPaused(err error) bool {
	if err == nil {
		return false
	}
	var pe *PausedError
	if errors.As(err, &pe) && pe != nil {
		return true
	}
	var re *rpc.Error
	return errors.As(err, &re) && re != nil && re.Code == assistantwire.CodeWorkflowBudgetPaused
}
func AsPaused(err error) (*PausedError, bool) {
	var pe *PausedError
	return pe, errors.As(err, &pe) && pe != nil
}

type DigestStore interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}
type DigestEntry struct {
	workflow  assistantwire.WorkflowID
	dimension Dimension
	reason    string
	at        time.Time
}

func NewDigestEntry(wf assistantwire.WorkflowID, dim Dimension, reason string, at time.Time) DigestEntry {
	return DigestEntry{workflow: wf, dimension: dim, reason: reason, at: at.UTC()}
}
func (e DigestEntry) WorkflowID() assistantwire.WorkflowID { return e.workflow }
func (e DigestEntry) Dimension() Dimension                 { return e.dimension }
func (e DigestEntry) Reason() string                       { return e.reason }
func (e DigestEntry) At() time.Time                        { return e.at }

type Digest struct {
	flushMu     sync.Mutex
	mu          sync.Mutex
	store       DigestStore
	interval    time.Duration
	lastFlushed time.Time
	loaded      bool
	pending     map[assistantwire.WorkflowID]DigestEntry
}

func NewDigest(store DigestStore, interval time.Duration) *Digest {
	return &Digest{store: store, interval: cmp.Or(max(interval, 0), time.Hour), pending: map[assistantwire.WorkflowID]DigestEntry{}}
}
func (d *Digest) Record(mode Mode, e DigestEntry) {
	if d == nil || mode != ModeEnforce || e.workflow == "" {
		return
	}
	d.mu.Lock()
	if _, exists := d.pending[e.workflow]; !exists && len(d.pending) >= maxDigestPending {
		var oldestWF assistantwire.WorkflowID
		var oldestAt time.Time
		for wf, cur := range d.pending {
			if oldestWF == "" || cur.at.Before(oldestAt) || (cur.at.Equal(oldestAt) && wf < oldestWF) {
				oldestWF, oldestAt = wf, cur.at
			}
		}
		delete(d.pending, oldestWF)
	}
	d.pending[e.workflow] = e
	d.mu.Unlock()
}
func (d *Digest) PendingCount() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.pending)
}
func (d *Digest) FlushDue(ctx context.Context, now time.Time) ([]DigestEntry, bool) {
	if d == nil {
		return nil, false
	}
	d.flushMu.Lock()
	defer d.flushMu.Unlock()
	now = cmp.Or(now, time.Now()).UTC()
	d.mu.Lock()
	if len(d.pending) == 0 {
		d.mu.Unlock()
		return nil, false
	}
	needLoad, st := !d.loaded && d.store != nil, d.store
	d.mu.Unlock()
	if needLoad {
		var ts string
		ok, err := st.Setting(ctx, assistantwire.WorkflowBudgetLastDigestSettingKey, &ts)
		if err != nil {
			return nil, false // fail closed on settings store failure
		}
		d.mu.Lock()
		if ok {
			if parsed, perr := time.Parse(time.RFC3339Nano, ts); perr == nil && d.lastFlushed.IsZero() {
				d.lastFlushed = parsed.UTC()
			}
		}
		d.loaded = true
		d.mu.Unlock()
	}
	d.mu.Lock()
	if len(d.pending) == 0 || (!d.lastFlushed.IsZero() && now.Sub(d.lastFlushed) < d.interval) {
		d.mu.Unlock()
		return nil, false
	}
	out := make([]DigestEntry, 0, len(d.pending))
	flushed := make(map[assistantwire.WorkflowID]time.Time, len(d.pending))
	for wf, e := range d.pending {
		out = append(out, e)
		flushed[wf] = e.at
	}
	d.mu.Unlock()
	slices.SortFunc(out, func(a, b DigestEntry) int {
		return cmp.Or(a.at.Compare(b.at), strings.Compare(string(a.workflow), string(b.workflow)))
	})
	if st != nil {
		if err := st.PutSetting(ctx, assistantwire.WorkflowBudgetLastDigestSettingKey, now.Format(time.RFC3339Nano)); err != nil {
			return nil, false // fail closed: retain pending until setting write succeeds
		}
	}
	d.mu.Lock()
	for wf, at := range flushed {
		if cur, ok := d.pending[wf]; ok && !cur.at.After(at) {
			delete(d.pending, wf)
		}
	}
	d.lastFlushed, d.loaded = now, true
	d.mu.Unlock()
	return out, true
}

type Store interface {
	ReserveWorkflowBudget(ctx context.Context, p db.WorkflowBudgetReserveParams) (db.WorkflowBudgetResult, error)
	RecordWorkflowUsage(ctx context.Context, p db.WorkflowUsageParams) (db.WorkflowBudgetResult, error)
	ReconcileWorkflowSessionUsage(ctx context.Context, p db.WorkflowUsageParams) (db.WorkflowBudgetResult, error)
	ReleaseWorkflowReservation(ctx context.Context, workflowID assistantwire.WorkflowID, tokens int64) (assistantwire.WorkflowBudgetSnapshot, bool, error)
	LoadWorkflowBudget(ctx context.Context, workflowID assistantwire.WorkflowID) (assistantwire.WorkflowBudgetSnapshot, bool, error)
	ListWorkflowBudgets(ctx context.Context, stateFilter assistantwire.BudgetState, limit int) ([]assistantwire.WorkflowBudgetSnapshot, error)
	ResumeWorkflowBudget(ctx context.Context, workflowID assistantwire.WorkflowID, req assistantwire.WorkflowBudgetResumeRequest) (assistantwire.WorkflowBudgetSnapshot, bool, error)
}

type Option func(*Controller)

func WithMode(m Mode) Option     { return func(c *Controller) { c.mode = ParseMode(m.String()) } }
func WithLimits(l Limits) Option { return func(c *Controller) { c.limits = l } }
func WithClock(fn func() time.Time) Option {
	return func(c *Controller) {
		if fn != nil {
			c.clock = fn
		}
	}
}
func WithDigest(st DigestStore, d time.Duration) Option {
	return func(c *Controller) { c.digestStore, c.digestInterval = st, d }
}

type breakerCacheEntry struct {
	state    breakerreg.State
	since    time.Time
	reason   string
	revision int64
}

type Controller struct {
	mu             sync.Mutex
	store          Store
	mode           Mode
	limits         Limits
	clock          func() time.Time
	log            *slog.Logger
	digestStore    DigestStore
	digestInterval time.Duration
	digest         *Digest
	breakers       map[assistantwire.WorkflowID]breakerCacheEntry
	clearedRev     map[assistantwire.WorkflowID]int64
}

func NewController(store Store, opts ...Option) *Controller {
	c := &Controller{
		store: store, mode: ParseMode(os.Getenv("PERSONA_WORKFLOW_BUDGET_MODE")),
		limits: DefaultLimits(), clock: time.Now, log: slog.Default(),
		breakers:   map[assistantwire.WorkflowID]breakerCacheEntry{},
		clearedRev: map[assistantwire.WorkflowID]int64{},
	}
	for _, o := range opts {
		if o != nil {
			o(c)
		}
	}
	c.digest = NewDigest(c.digestStore, c.digestInterval)
	return c
}
func (c *Controller) Mode() Mode {
	if c == nil {
		return ModeOff
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mode
}
func (c *Controller) SetMode(m Mode) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.mode = ParseMode(m.String())
	if c.mode == ModeOff {
		clear(c.breakers)
	} else if c.mode == ModeEnforce {
		for wf, e := range c.breakers {
			if e.state == breakerreg.StateDegraded {
				delete(c.breakers, wf)
			}
		}
	}
	c.mu.Unlock()
}
func (c *Controller) Digest() *Digest {
	if c == nil {
		return nil
	}
	return c.digest
}
func (c *Controller) Policy() assistantwire.WorkflowBudgetPolicy {
	if c == nil {
		return assistantwire.WorkflowBudgetPolicy{Mode: assistantwire.BudgetModeOff}
	}
	c.mu.Lock()
	p := c.limits.policy
	p.Mode = assistantwire.BudgetMode(c.mode.String())
	c.mu.Unlock()
	return p
}

func (c *Controller) dbScope(sc Scope, mode Mode, defaults Limits) db.WorkflowBudgetScope {
	eff := defaults.Narrow(sc.rootLimits)
	pol := eff.policy
	pol.Mode = assistantwire.BudgetMode(mode.String())
	return db.WorkflowBudgetScope{WorkflowID: sc.workflow, Lineage: sc.lineage, RootTodoID: sc.rootTodo, OriginConversation: sc.originConv, ScopeKind: assistantwire.BudgetScopeKind(sc.scopeKind.String()), Policy: pol, DeadlineAt: eff.deadline}
}

func (c *Controller) putBreakerLocked(wf assistantwire.WorkflowID, entry breakerCacheEntry) {
	if prev, ok := c.breakers[wf]; ok && entry.revision < prev.revision {
		return
	}
	if minRev, ok := c.clearedRev[wf]; ok && entry.revision <= minRev {
		return
	}
	delete(c.clearedRev, wf)
	c.breakers[wf] = entry
	for len(c.breakers) > breakerreg.DefaultMaxActive {
		var victim assistantwire.WorkflowID
		var vEntry breakerCacheEntry
		for k, e := range c.breakers {
			if victim == "" || e.state.Severity() < vEntry.state.Severity() ||
				(e.state.Severity() == vEntry.state.Severity() && (e.since.Before(vEntry.since) || (e.since.Equal(vEntry.since) && k < victim))) {
				victim, vEntry = k, e
			}
		}
		delete(c.breakers, victim)
	}
}

func (c *Controller) afterMutation(mode Mode, s assistantwire.WorkflowBudgetSnapshot, dim Dimension, shadowBreached, justPaused bool) {
	if s.WorkflowID != "" {
		c.mu.Lock()
		if c.mode != ModeOff {
			switch {
			case s.State == assistantwire.BudgetStatePaused:
				c.putBreakerLocked(s.WorkflowID, breakerCacheEntry{state: breakerreg.StatePaused, since: s.PausedAt, reason: cmp.Or(string(s.PausedDimension), "budget_paused"), revision: s.Revision})
			case c.mode == ModeShadow && mode == ModeShadow && s.ShadowBreachCount > 0:
				c.putBreakerLocked(s.WorkflowID, breakerCacheEntry{state: breakerreg.StateDegraded, since: s.ShadowLastAt, reason: "shadow:" + cmp.Or(string(s.ShadowLastDimension), "limit"), revision: s.Revision})
			default:
				if prev, ok := c.breakers[s.WorkflowID]; !ok || s.Revision >= prev.revision {
					delete(c.breakers, s.WorkflowID)
				}
			}
		}
		c.mu.Unlock()
	}
	if shadowBreached && c.log != nil {
		c.log.Warn("workflow budget shadow breach", "workflow_id", s.WorkflowID, "dimension", dim.String())
	}
	if justPaused {
		c.digest.Record(mode, NewDigestEntry(s.WorkflowID, dim, s.PausedReason, cmp.Or(s.PausedAt, c.clock().UTC())))
	}
}

func (c *Controller) Reserve(ctx context.Context, req ReservationRequest) (ReservationResult, error) {
	if c == nil || c.store == nil || req.scope.workflow == "" {
		return ReservationResult{allowed: true}, nil
	}
	c.mu.Lock()
	mode, defaults := c.mode, c.limits
	c.mu.Unlock()
	if mode == ModeOff {
		return ReservationResult{allowed: true}, nil
	}
	res, err := c.store.ReserveWorkflowBudget(ctx, db.WorkflowBudgetReserveParams{
		Scope: c.dbScope(req.scope, mode, defaults), Override: req.scope.overrideLimits.policy, OverrideDeadline: req.scope.overrideLimits.deadline,
		HasOverride: req.scope.hasOverride, ReserveTokens: req.reserveTokens, AddAttempts: req.addAttempts, Depth: req.scope.depth, AddChildren: req.addChildren,
	})
	if err != nil {
		return ReservationResult{}, err
	}
	snap, dim := Snapshot{dto: res.Snapshot}, ParseDimension(string(res.BreachedDimension))
	c.afterMutation(mode, res.Snapshot, dim, res.ShadowBreached, res.JustPaused)
	out := ReservationResult{allowed: res.Allowed, shadowBreached: res.ShadowBreached, justPaused: res.JustPaused, dimension: dim, snapshot: snap}
	if !res.Allowed {
		return out, &PausedError{workflow: res.Snapshot.WorkflowID, dimension: dim, reason: cmp.Or(res.Reason, res.Snapshot.PausedReason), snapshot: snap}
	}
	return out, nil
}

func (c *Controller) RecordSessionUsage(ctx context.Context, sc Scope, m wireids.MachineID, s wireids.SessionID, d UsageDelta, inc bool) (Snapshot, error) {
	return c.recordUsage(ctx, sc, "node_session", m, s, d, inc)
}
func (c *Controller) ReconcileTranscriptUsage(ctx context.Context, sc Scope, m wireids.MachineID, s wireids.SessionID, d UsageDelta) (Snapshot, error) {
	return c.recordUsage(ctx, sc, "transcript_session", m, s, d, false)
}
func (c *Controller) RecordModelUsage(ctx context.Context, sc Scope, d UsageDelta) (Snapshot, error) {
	return c.recordUsage(ctx, sc, "", "", "", d, false)
}
func (c *Controller) recordUsage(ctx context.Context, sc Scope, src string, m wireids.MachineID, s wireids.SessionID, d UsageDelta, inc bool) (Snapshot, error) {
	if c == nil || c.store == nil || sc.workflow == "" {
		return Snapshot{}, nil
	}
	c.mu.Lock()
	mode, defaults := c.mode, c.limits
	c.mu.Unlock()
	if mode == ModeOff {
		return Snapshot{}, nil
	}
	p := db.WorkflowUsageParams{Scope: c.dbScope(sc, mode, defaults), Source: src, MachineID: m, SessionID: s, Incremental: inc, InputTokens: d.inTok, OutputTokens: d.outTok, CacheReadTokens: d.crTok, CacheWriteTokens: d.cwTok, CostMicroUSD: d.costMicro, ReleaseTokens: d.relRes}
	var res db.WorkflowBudgetResult
	var err error
	if src != "" {
		res, err = c.store.ReconcileWorkflowSessionUsage(ctx, p)
	} else {
		res, err = c.store.RecordWorkflowUsage(ctx, p)
	}
	if err != nil {
		return Snapshot{}, err
	}
	c.afterMutation(mode, res.Snapshot, ParseDimension(string(res.BreachedDimension)), res.ShadowBreached, res.JustPaused)
	return Snapshot{dto: res.Snapshot}, nil
}

// ReleaseReservation decrements reserved_tokens for a failed/cancelled dispatch or turn-end excess.
func (c *Controller) ReleaseReservation(ctx context.Context, sc Scope, tokens int64) (Snapshot, bool, error) {
	if c == nil || c.store == nil || sc.workflow == "" || tokens <= 0 {
		return Snapshot{}, false, nil
	}
	snap, ok, err := c.store.ReleaseWorkflowReservation(ctx, sc.workflow, tokens)
	return Snapshot{dto: snap}, ok, err
}

// HydratePaused loads persisted paused workflows into the lock-light breaker cache at Manager startup.
func (c *Controller) HydratePaused(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	rows, err := c.store.ListWorkflowBudgets(ctx, assistantwire.BudgetStatePaused, breakerreg.DefaultMaxActive)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.mode != ModeOff {
		for _, r := range rows {
			if r.State == assistantwire.BudgetStatePaused {
				c.putBreakerLocked(r.WorkflowID, breakerCacheEntry{state: breakerreg.StatePaused, since: r.PausedAt, reason: cmp.Or(string(r.PausedDimension), "budget_paused"), revision: r.Revision})
			}
		}
	}
	c.mu.Unlock()
	return nil
}

func (c *Controller) Resume(ctx context.Context, wf assistantwire.WorkflowID, req assistantwire.WorkflowBudgetResumeRequest) (Snapshot, bool, error) {
	if c == nil || c.store == nil || wf == "" {
		return Snapshot{}, false, nil
	}
	if req.AddTokens < 0 || req.AddCostUSD < 0 || math.IsNaN(req.AddCostUSD) || math.IsInf(req.AddCostUSD, 0) || req.AddAttempts < 0 || req.AddChildren < 0 || req.ExtendDeadlineSeconds < 0 {
		return Snapshot{}, false, errors.New("workflowbudget: resume bumps must be finite and non-negative")
	}
	snap, ok, err := c.store.ResumeWorkflowBudget(ctx, wf, req)
	if err == nil && ok {
		c.mu.Lock()
		delete(c.breakers, wf)
		if len(c.clearedRev) >= breakerreg.DefaultMaxActive {
			clear(c.clearedRev)
		}
		c.clearedRev[wf] = snap.Revision
		c.mu.Unlock()
	}
	return Snapshot{dto: snap}, ok, err
}
func (c *Controller) Load(ctx context.Context, wf assistantwire.WorkflowID) (Snapshot, bool, error) {
	if c == nil || c.store == nil || wf == "" {
		return Snapshot{}, false, nil
	}
	snap, ok, err := c.store.LoadWorkflowBudget(ctx, wf)
	return Snapshot{dto: snap}, ok, err
}
func (c *Controller) List(ctx context.Context, stateFilter State, limit int) ([]Snapshot, error) {
	if c == nil || c.store == nil {
		return nil, nil
	}
	rows, err := c.store.ListWorkflowBudgets(ctx, assistantwire.BudgetState(stateFilter.String()), limit)
	if err != nil {
		return nil, err
	}
	out := make([]Snapshot, len(rows))
	for i, r := range rows {
		out[i] = Snapshot{dto: r}
	}
	return out, nil
}
func (c *Controller) BreakerSnapshots(_ time.Time) []breakerreg.Snapshot {
	if c == nil {
		return breakerreg.SummarizeClosed("workflow.budget", nil, breakerreg.DefaultMaxActive)
	}
	c.mu.Lock()
	if c.mode == ModeOff {
		c.mu.Unlock()
		return breakerreg.SummarizeClosed("workflow.budget", nil, breakerreg.DefaultMaxActive)
	}
	var active []breakerreg.Snapshot
	for wf, e := range c.breakers {
		active = append(active, breakerreg.NewSnapshot("workflow.budget", string(wf), e.state, e.since, e.reason))
	}
	c.mu.Unlock()
	return breakerreg.SummarizeClosed("workflow.budget", active, breakerreg.DefaultMaxActive)
}
