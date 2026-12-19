package spendcap

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Option configures a Limiter created by New.
type Option func(*Limiter)

// WithClock sets the clock function used for window boundaries and timestamps (default time.Now).
func WithClock(fn func() time.Time) Option {
	return func(l *Limiter) {
		if fn != nil {
			l.clock = fn
		}
	}
}

// WithLocation sets the timezone resolver for daily/monthly calendar boundaries (default UTC).
func WithLocation(fn func() *time.Location) Option {
	return func(l *Limiter) {
		if fn != nil {
			l.location = fn
		}
	}
}

// WithPricer sets the model reference-price lookup used to estimate USD spend from token counts.
func WithPricer(fn func(model string) *proto.ModelPrice) Option {
	return func(l *Limiter) {
		l.price = fn
	}
}

// WithNotify sets the owner notification callback invoked at most once per breached window.
func WithNotify(fn func(context.Context, assistantwire.SpendingCapNotice)) Option {
	return func(l *Limiter) {
		l.onNotify = fn
	}
}

// WithLogf sets an optional logger for cap breach and policy updates.
func WithLogf(fn func(string, ...any)) Option {
	return func(l *Limiter) {
		l.logf = fn
	}
}

// WithPolicy sets the initial spending cap policy (validated; invalid policy is ignored).
func WithPolicy(p assistantwire.SpendingCapPolicy) Option {
	return func(l *Limiter) {
		if normalized, err := ValidatePolicy(p); err == nil {
			l.policy = normalized
		}
	}
}

type windowState struct {
	name             string
	periodStart      time.Time
	resetsAt         time.Time
	calls            int64
	inflightCalls    int64
	modelCalls       int64
	agentRuns        int64
	inputTokens      int64
	outputTokens     int64
	cacheReadTokens  int64
	cacheWriteTokens int64
	totalTokens      int64
	estimatedCostUSD float64
	breached         bool
	breachMetric     string
	ownerNotified    bool
	ownerNotifiedAt  *time.Time
}

// Limiter tracks cumulative model and Agent usage across daily and monthly
// calendar windows and enforces the configured SpendingCapPolicy.
type Limiter struct {
	mu        sync.Mutex
	clock     func() time.Time
	location  func() *time.Location
	price     func(model string) *proto.ModelPrice
	onNotify  func(context.Context, assistantwire.SpendingCapNotice)
	logf      func(string, ...any)
	policy    assistantwire.SpendingCapPolicy
	daily     windowState
	monthly   windowState
	bySource  map[string]assistantwire.SpendingCapSourceUsage
	updatedAt time.Time
}

// New constructs a Limiter with the supplied options. By default the policy is
// disabled until configured via SetPolicy, WithPolicy, or LoadPolicy.
func New(opts ...Option) *Limiter {
	l := &Limiter{
		clock:    time.Now,
		location: func() *time.Location { return time.UTC },
		policy:   assistantwire.SpendingCapPolicy{Action: assistantwire.SpendingCapActionStop},
		daily:    windowState{name: assistantwire.SpendingCapWindowDaily},
		monthly:  windowState{name: assistantwire.SpendingCapWindowMonthly},
		bySource: map[string]assistantwire.SpendingCapSourceUsage{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
	now := l.now()
	l.rolloverLocked(now)
	l.updatedAt = now
	return l
}

// Configure updates runtime dependencies (pricer, location, notifier, logger)
// on an existing Limiter (such as Default()) safely under lock.
func (l *Limiter) Configure(opts ...Option) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, opt := range opts {
		if opt != nil {
			opt(l)
		}
	}
}

// Policy returns a copy of the active spending cap policy.
func (l *Limiter) Policy() assistantwire.SpendingCapPolicy {
	l.mu.Lock()
	defer l.mu.Unlock()
	return clonePolicy(l.policy)
}

// SetPolicy validates and applies p. Raising a cap above current spend clears
// the window's breached flag while preserving accumulated usage counters.
func (l *Limiter) SetPolicy(p assistantwire.SpendingCapPolicy) error {
	normalized, err := ValidatePolicy(p)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.rolloverLocked(now)
	l.policy = normalized
	l.refreshBreachStateLocked()
	l.updatedAt = now
	return nil
}

// Reset clears counters and notification latches for window ("daily", "monthly",
// or "all"/"").
func (l *Limiter) Reset(window string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.rolloverLocked(now)
	switch window {
	case assistantwire.SpendingCapWindowDaily:
		dStart, dEnd := dailyBounds(now, l.loc())
		l.resetWindowLocked(&l.daily, dStart, dEnd)
		clear(l.bySource)
	case assistantwire.SpendingCapWindowMonthly:
		mStart, mEnd := monthlyBounds(now, l.loc())
		l.resetWindowLocked(&l.monthly, mStart, mEnd)
	default:
		dStart, dEnd := dailyBounds(now, l.loc())
		mStart, mEnd := monthlyBounds(now, l.loc())
		l.resetWindowLocked(&l.daily, dStart, dEnd)
		l.resetWindowLocked(&l.monthly, mStart, mEnd)
		clear(l.bySource)
	}
	l.updatedAt = now
}

// Snapshot returns the current policy, daily/monthly window usage, and
// daily per-source breakdown after rolling over any expired windows.
func (l *Limiter) Snapshot() assistantwire.SpendingCapSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.rolloverLocked(now)
	l.refreshBreachStateLocked()
	var sources map[string]assistantwire.SpendingCapSourceUsage
	if len(l.bySource) > 0 {
		sources = make(map[string]assistantwire.SpendingCapSourceUsage, len(l.bySource))
		maps.Copy(sources, l.bySource)
	}
	return assistantwire.SpendingCapSnapshot{
		Policy:    clonePolicy(l.policy),
		Daily:     l.daily.snapshot(),
		Monthly:   l.monthly.snapshot(),
		BySource:  sources,
		UpdatedAt: l.updatedAt,
	}
}

// BeginModelCall checks the global spending cap before a model call executes
// and reserves an in-flight call slot so concurrent callers cannot overshoot
// max_calls. The caller must invoke the returned finish function (typically via
// defer); passing ran=true records the completed/attempted call and its token
// usage (priced with resolvedModel when non-empty, else model), while ran=false
// releases the reservation without counting a call.
func (l *Limiter) BeginModelCall(ctx context.Context, model, route string) (func(resolvedModel string, usage aiwire.Usage, ran bool, failed bool), error) {
	_, ctxSource := CallerFromContext(ctx)
	source := cmp.Or(ctxSource, route, "model_api")
	priority := PriorityFromContext(ctx)

	l.mu.Lock()
	now := l.now()
	l.rolloverLocked(now)
	blockErr, notices, notifyFn, logf := l.admitLocked(now, priority, source)
	if blockErr != nil {
		l.mu.Unlock()
		l.dispatchNotices(ctx, notices, notifyFn, logf)
		return nil, blockErr
	}
	dailyStart := l.daily.periodStart
	monthlyStart := l.monthly.periodStart
	l.daily.inflightCalls++
	l.monthly.inflightCalls++
	l.mu.Unlock()
	l.dispatchNotices(ctx, notices, notifyFn, logf)

	var once sync.Once
	finish := func(resolvedModel string, usage aiwire.Usage, ran bool, failed bool) {
		once.Do(func() {
			l.mu.Lock()
			now := l.now()
			l.rolloverLocked(now)
			if l.daily.periodStart.Equal(dailyStart) && l.daily.inflightCalls > 0 {
				l.daily.inflightCalls--
			}
			if l.monthly.periodStart.Equal(monthlyStart) && l.monthly.inflightCalls > 0 {
				l.monthly.inflightCalls--
			}
			var postNotices []assistantwire.SpendingCapNotice
			var postNotify func(context.Context, assistantwire.SpendingCapNotice)
			var postLog func(string, ...any)
			if ran {
				postNotices, postNotify, postLog = l.recordModelLocked(now, cmp.Or(resolvedModel, model), source, usage)
			}
			l.mu.Unlock()
			l.dispatchNotices(ctx, postNotices, postNotify, postLog)
		})
	}
	return finish, nil
}

// CheckModelCall checks whether a model call may proceed under the active policy
// without reserving an in-flight slot. Prefer BeginModelCall for concurrent callers.
func (l *Limiter) CheckModelCall(ctx context.Context, model, route string) error {
	_, ctxSource := CallerFromContext(ctx)
	source := cmp.Or(ctxSource, route, "model_api")
	priority := PriorityFromContext(ctx)

	l.mu.Lock()
	now := l.now()
	l.rolloverLocked(now)
	blockErr, notices, notifyFn, logf := l.admitLocked(now, priority, source)
	l.mu.Unlock()
	l.dispatchNotices(ctx, notices, notifyFn, logf)
	return blockErr
}

// RecordModelCall records one completed or attempted model call and its usage.
func (l *Limiter) RecordModelCall(ctx context.Context, model, route string, usage aiwire.Usage, failed bool) {
	_, ctxSource := CallerFromContext(ctx)
	source := cmp.Or(ctxSource, route, "model_api")

	l.mu.Lock()
	now := l.now()
	l.rolloverLocked(now)
	notices, notifyFn, logf := l.recordModelLocked(now, model, source, usage)
	l.mu.Unlock()
	l.dispatchNotices(ctx, notices, notifyFn, logf)
}

// AdmitAgentRun atomically checks the global spending cap for an Agent start or
// turn dispatch on a computer and counts the admitted run in one critical section.
func (l *Limiter) AdmitAgentRun(ctx context.Context, machine, source string) error {
	_, ctxSource := CallerFromContext(ctx)
	attr := cmp.Or(ctxSource, source, "agent_run")
	priority := PriorityFromContext(ctx)

	l.mu.Lock()
	now := l.now()
	l.rolloverLocked(now)
	blockErr, notices, notifyFn, logf := l.admitLocked(now, priority, attr)
	if blockErr != nil {
		l.mu.Unlock()
		l.dispatchNotices(ctx, notices, notifyFn, logf)
		return blockErr
	}
	l.daily.calls++
	l.daily.agentRuns++
	l.monthly.calls++
	l.monthly.agentRuns++
	s := l.bySource[attr]
	s.Calls++
	l.bySource[attr] = s
	l.updatedAt = now
	postNotices := l.checkPostRecordLocked(now, attr)
	notices = append(notices, postNotices...)
	if notifyFn == nil {
		notifyFn = l.onNotify
	}
	if logf == nil {
		logf = l.logf
	}
	l.mu.Unlock()
	l.dispatchNotices(ctx, notices, notifyFn, logf)
	return nil
}

// RecordAgentUsage records positive token deltas reported by a computer's node
// for running coding Agents, adding tokens and estimated USD cost to both daily
// and monthly windows and firing the owner notification once if a cap is crossed.
func (l *Limiter) RecordAgentUsage(ctx context.Context, machine, model, agent string, input, output, cacheRead, cacheWrite, cacheWrite1h int64) {
	inTok := max(input, 0)
	outTok := max(output, 0)
	crTok := max(cacheRead, 0)
	cwTok := max(cacheWrite, 0)
	cw1h := min(max(cacheWrite1h, 0), cwTok)
	total := inTok + outTok + crTok + cwTok
	if total == 0 {
		return
	}
	source := "agent_usage"
	if agent != "" {
		source = "agent:" + agent
	}

	l.mu.Lock()
	now := l.now()
	l.rolloverLocked(now)
	var price *proto.ModelPrice
	if l.price != nil && model != "" {
		price = l.price(model)
	}
	cost := EstimateCostUSD(price, inTok, outTok, crTok, cwTok, cw1h)
	addTokens := func(w *windowState) {
		w.inputTokens += inTok
		w.outputTokens += outTok
		w.cacheReadTokens += crTok
		w.cacheWriteTokens += cwTok
		w.totalTokens += total
		w.estimatedCostUSD += cost
	}
	addTokens(&l.daily)
	addTokens(&l.monthly)
	s := l.bySource[source]
	s.Tokens += total
	s.EstimatedCostUSD += cost
	l.bySource[source] = s
	l.updatedAt = now
	notices := l.checkPostRecordLocked(now, source)
	notifyFn := l.onNotify
	logf := l.logf
	l.mu.Unlock()
	l.dispatchNotices(ctx, notices, notifyFn, logf)
}

func (l *Limiter) recordModelLocked(now time.Time, model, source string, usage aiwire.Usage) ([]assistantwire.SpendingCapNotice, func(context.Context, assistantwire.SpendingCapNotice), func(string, ...any)) {
	inTok := max(int64(usage.InputTokens), 0)
	outTok := max(int64(usage.OutputTokens), 0)
	crTok := max(int64(usage.CacheReadInputTokens), 0)
	cwTok := max(int64(usage.CacheCreationInputTokens), 0)
	total := inTok + outTok + crTok + cwTok

	var price *proto.ModelPrice
	if l.price != nil && model != "" {
		price = l.price(model)
	}
	cost := EstimateCostUSD(price, inTok, outTok, crTok, cwTok, 0)

	add := func(w *windowState) {
		w.calls++
		w.modelCalls++
		w.inputTokens += inTok
		w.outputTokens += outTok
		w.cacheReadTokens += crTok
		w.cacheWriteTokens += cwTok
		w.totalTokens += total
		w.estimatedCostUSD += cost
	}
	add(&l.daily)
	add(&l.monthly)
	s := l.bySource[source]
	s.Calls++
	s.Tokens += total
	s.EstimatedCostUSD += cost
	l.bySource[source] = s
	l.updatedAt = now
	notices := l.checkPostRecordLocked(now, source)
	return notices, l.onNotify, l.logf
}

func (l *Limiter) admitLocked(now time.Time, priority, source string) (*ExceededError, []assistantwire.SpendingCapNotice, func(context.Context, assistantwire.SpendingCapNotice), func(string, ...any)) {
	if !l.policy.Enabled {
		return nil, nil, nil, nil
	}
	var notices []assistantwire.SpendingCapNotice
	var firstErr *ExceededError

	eval := func(w *windowState, cfg assistantwire.SpendingCapWindowConfig) {
		metric, exceeded := checkWindowExceeded(w, cfg, true)
		if !exceeded {
			return
		}
		w.breached = true
		if w.breachMetric == "" {
			w.breachMetric = metric
		}
		if notice, ok := l.maybeMarkNotifiedLocked(w, cfg, metric, now, source); ok {
			notices = append(notices, notice)
		}
		if firstErr == nil {
			firstErr = buildExceededError(w, cfg, metric, l.policy.Action, source)
		}
	}

	eval(&l.daily, l.policy.Daily)
	eval(&l.monthly, l.policy.Monthly)

	if firstErr == nil {
		return nil, notices, l.onNotify, l.logf
	}
	if l.policy.Action == assistantwire.SpendingCapActionWarnOnly {
		return nil, notices, l.onNotify, l.logf
	}
	if l.policy.ExemptP0 && priority == assistantwire.SpendingCapPriorityP0 {
		return nil, notices, l.onNotify, l.logf
	}
	return firstErr, notices, l.onNotify, l.logf
}

func (l *Limiter) checkPostRecordLocked(now time.Time, source string) []assistantwire.SpendingCapNotice {
	if !l.policy.Enabled {
		return nil
	}
	var notices []assistantwire.SpendingCapNotice
	check := func(w *windowState, cfg assistantwire.SpendingCapWindowConfig) {
		metric, exceeded := checkWindowExceeded(w, cfg, false)
		if !exceeded {
			return
		}
		w.breached = true
		if w.breachMetric == "" {
			w.breachMetric = metric
		}
		if notice, ok := l.maybeMarkNotifiedLocked(w, cfg, metric, now, source); ok {
			notices = append(notices, notice)
		}
	}
	check(&l.daily, l.policy.Daily)
	check(&l.monthly, l.policy.Monthly)
	return notices
}

func (l *Limiter) refreshBreachStateLocked() {
	refresh := func(w *windowState, cfg assistantwire.SpendingCapWindowConfig) {
		if !l.policy.Enabled {
			w.breached = false
			w.breachMetric = ""
			return
		}
		metric, exceeded := checkWindowExceeded(w, cfg, false)
		w.breached = exceeded
		w.breachMetric = metric
	}
	refresh(&l.daily, l.policy.Daily)
	refresh(&l.monthly, l.policy.Monthly)
}

func checkWindowExceeded(w *windowState, cfg assistantwire.SpendingCapWindowConfig, includeInflight bool) (string, bool) {
	if cfg.MaxCostUSD != nil && *cfg.MaxCostUSD > 0 && w.estimatedCostUSD >= *cfg.MaxCostUSD {
		return assistantwire.SpendingCapMetricCostUSD, true
	}
	if cfg.MaxTokens != nil && *cfg.MaxTokens > 0 && w.totalTokens >= *cfg.MaxTokens {
		return assistantwire.SpendingCapMetricTokens, true
	}
	calls := w.calls
	if includeInflight {
		calls += w.inflightCalls
	}
	if cfg.MaxCalls != nil && *cfg.MaxCalls > 0 && calls >= *cfg.MaxCalls {
		return assistantwire.SpendingCapMetricCalls, true
	}
	return "", false
}

func (l *Limiter) maybeMarkNotifiedLocked(w *windowState, cfg assistantwire.SpendingCapWindowConfig, metric string, now time.Time, source string) (assistantwire.SpendingCapNotice, bool) {
	if w.ownerNotified {
		return assistantwire.SpendingCapNotice{}, false
	}
	ts := now.UTC()
	w.ownerNotified = true
	w.ownerNotifiedAt = &ts
	notice := buildNotice(w, cfg, metric, l.policy.Action, source)
	return notice, true
}

func buildExceededError(w *windowState, cfg assistantwire.SpendingCapWindowConfig, metric, action, source string) *ExceededError {
	e := &ExceededError{
		window:      w.name,
		metric:      metric,
		action:      cmp.Or(action, assistantwire.SpendingCapActionStop),
		resetsAt:    w.resetsAt,
		usedCostUSD: w.estimatedCostUSD,
		usedTokens:  w.totalTokens,
		usedCalls:   w.calls,
		source:      source,
	}
	if cfg.MaxCostUSD != nil {
		e.limitCostUSD = *cfg.MaxCostUSD
	}
	if cfg.MaxTokens != nil {
		e.limitTokens = *cfg.MaxTokens
	}
	if cfg.MaxCalls != nil {
		e.limitCalls = *cfg.MaxCalls
	}
	return e
}

func buildNotice(w *windowState, cfg assistantwire.SpendingCapWindowConfig, metric, action, source string) assistantwire.SpendingCapNotice {
	n := assistantwire.SpendingCapNotice{
		Window:      w.name,
		PeriodStart: w.periodStart,
		ResetsAt:    w.resetsAt,
		Metric:      metric,
		Action:      cmp.Or(action, assistantwire.SpendingCapActionStop),
		UsedCostUSD: w.estimatedCostUSD,
		UsedTokens:  w.totalTokens,
		UsedCalls:   w.calls,
		Source:      source,
	}
	if cfg.MaxCostUSD != nil {
		n.LimitCostUSD = *cfg.MaxCostUSD
	}
	if cfg.MaxTokens != nil {
		n.LimitTokens = *cfg.MaxTokens
	}
	if cfg.MaxCalls != nil {
		n.LimitCalls = *cfg.MaxCalls
	}
	detail := formatBreachDetail(metric, n.UsedCostUSD, n.LimitCostUSD, n.UsedTokens, n.LimitTokens, n.UsedCalls, n.LimitCalls)
	n.Summary = fmt.Sprintf("%s %s spending cap reached (%s); action=%s; resets_at=%s",
		n.Window, n.Metric, detail, n.Action, n.ResetsAt.UTC().Format(time.RFC3339))
	return n
}

func (l *Limiter) dispatchNotices(ctx context.Context, notices []assistantwire.SpendingCapNotice, notifyFn func(context.Context, assistantwire.SpendingCapNotice), logf func(string, ...any)) {
	for _, n := range notices {
		if logf != nil {
			logf("spendcap: %s source=%q", n.Summary, n.Source)
		}
		if notifyFn != nil {
			notifyFn(ctx, n)
		}
	}
}

func (l *Limiter) now() time.Time {
	if l.clock != nil {
		return l.clock()
	}
	return time.Now()
}

func (l *Limiter) loc() *time.Location {
	if l.location != nil {
		if loc := l.location(); loc != nil {
			return loc
		}
	}
	return time.UTC
}

func (l *Limiter) rolloverLocked(now time.Time) {
	loc := l.loc()
	dStart, dEnd := dailyBounds(now, loc)
	if l.daily.periodStart.IsZero() || !now.Before(l.daily.resetsAt) || !l.daily.periodStart.Equal(dStart) {
		l.resetWindowLocked(&l.daily, dStart, dEnd)
		clear(l.bySource)
	}
	mStart, mEnd := monthlyBounds(now, loc)
	if l.monthly.periodStart.IsZero() || !now.Before(l.monthly.resetsAt) || !l.monthly.periodStart.Equal(mStart) {
		l.resetWindowLocked(&l.monthly, mStart, mEnd)
	}
}

func (l *Limiter) resetWindowLocked(w *windowState, start, end time.Time) {
	name := w.name
	*w = windowState{
		name:        name,
		periodStart: start,
		resetsAt:    end,
	}
}

func dailyBounds(now time.Time, loc *time.Location) (time.Time, time.Time) {
	t := now.In(loc)
	start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

func monthlyBounds(now time.Time, loc *time.Location) (time.Time, time.Time) {
	t := now.In(loc)
	start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 1, 0)
}

func (w windowState) snapshot() assistantwire.SpendingCapWindowUsage {
	out := assistantwire.SpendingCapWindowUsage{
		Window:           w.name,
		PeriodStart:      w.periodStart,
		ResetsAt:         w.resetsAt,
		Calls:            w.calls,
		ModelCalls:       w.modelCalls,
		AgentRuns:        w.agentRuns,
		InputTokens:      w.inputTokens,
		OutputTokens:     w.outputTokens,
		CacheReadTokens:  w.cacheReadTokens,
		CacheWriteTokens: w.cacheWriteTokens,
		TotalTokens:      w.totalTokens,
		EstimatedCostUSD: w.estimatedCostUSD,
		Breached:         w.breached,
		BreachMetric:     w.breachMetric,
		OwnerNotified:    w.ownerNotified,
	}
	if w.ownerNotifiedAt != nil {
		ts := *w.ownerNotifiedAt
		out.OwnerNotifiedAt = &ts
	}
	return out
}
