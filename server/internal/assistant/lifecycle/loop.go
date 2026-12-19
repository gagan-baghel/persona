package lifecycle

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

const defaultSweepInterval = time.Minute

// ItemStore is the database side of the sweep. *db.DB satisfies it; test fakes implement the same small surface.
type ItemStore interface {
	ClaimDueLifecycleTodos(ctx context.Context, now time.Time, limit int) ([]db.TodoLifecycleClaim, error)
	GetTodo(ctx context.Context, id string) (*db.TodoRow, error)
	UpdateTodoLifecycle(ctx context.Context, id string, claimedReviewAt time.Time, u db.TodoLifecycleUpdate) (bool, error)
	ListTodoDecisions(ctx context.Context, todoID string, all bool) ([]db.TodoDecisionRow, error)
}

type FreshnessReviewer interface {
	Refresh(context.Context, string, time.Time) (db.TodoFreshnessReview, error)
}

type runnerDeps struct {
	items                   ItemStore
	settings                SettingsReader
	standby                 func(ctx context.Context) bool
	reconcileManualDecision func(ctx context.Context, row db.TodoDecisionRow)
	reconcile               func(ctx context.Context, row db.TodoRow, mode string, autoCloseGradeA bool) error
	freshness               FreshnessReviewer
	logf                    func(format string, args ...any)
}

// Runner performs serial sweeps; concurrent sweeps against other manager instances are protected by database claims.
type Runner struct {
	deps     runnerDeps
	now      func() time.Time
	interval time.Duration
}

// RunnerOption supplies an optional host capability or test clock.
type RunnerOption func(*Runner)

// WithStandby skips a mesh standby's sweep.
func WithStandby(standby func(ctx context.Context) bool) RunnerOption {
	return func(r *Runner) { r.deps.standby = standby }
}

// WithManualDecisionReconciler injects the root's existing askTodoDecided path, which owns delivery claims and the
// eventual close.
func WithManualDecisionReconciler(reconcile func(ctx context.Context, row db.TodoDecisionRow)) RunnerOption {
	return func(r *Runner) { r.deps.reconcileManualDecision = reconcile }
}

// WithReconciler installs deterministic external-evidence reconciliation after a successful lifecycle CAS renewal.
// The callback owns all close-safety policy; lifecycle continues to write no completion fields itself.
func WithReconciler(reconcile func(ctx context.Context, row db.TodoRow, mode string, autoCloseGradeA bool) error) RunnerOption {
	return func(r *Runner) { r.deps.reconcile = reconcile }
}

// WithFreshness adds deterministic source review before any needs_recheck transition.
func WithFreshness(reviewer FreshnessReviewer) RunnerOption {
	return func(r *Runner) { r.deps.freshness = reviewer }
}

// WithLogger supplies best-effort diagnostics.
func WithLogger(logf func(format string, args ...any)) RunnerOption {
	return func(r *Runner) {
		if logf != nil {
			r.deps.logf = logf
		}
	}
}

// WithNow injects a clock for tests.
func WithNow(now func() time.Time) RunnerOption {
	return func(r *Runner) {
		if now != nil {
			r.now = now
		}
	}
}

// WithInterval changes the tick period in tests.
func WithInterval(interval time.Duration) RunnerOption {
	return func(r *Runner) {
		if interval > 0 {
			r.interval = interval
		}
	}
}

// Result describes one sweep for tests and logs. Its fields are package-internal so the application package does not
// export another data record.
type Result struct {
	skipped          bool
	claimed          int
	completed        int
	expired          int
	needsRecheck     int
	decisionBacklog  int
	repairSignals    int
	freshnessRenewed int
}

// NewRunner wires the database and settings. Optional host behaviour comes through RunnerOption.
func NewRunner(items ItemStore, settings SettingsReader, opts ...RunnerOption) *Runner {
	r := &Runner{
		deps: runnerDeps{
			items:    items,
			settings: settings,
			logf:     func(string, ...any) {},
		},
		now:      time.Now,
		interval: defaultSweepInterval,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Run ticks until ctx ends. A slow sweep blocks the next tick instead of overlapping itself.
func (r *Runner) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			_, err := r.Sweep(sweepCtx, r.now())
			cancel()
			if err != nil {
				r.logf("sweep: %v", err)
			}
		}
	}
}

// Sweep claims at most one policy batch, rechecks every row, detects manual-decision writeback opportunities and renews
// each claimed clock. It never sets DoneAt, DoneBy or close_reason.
func (r *Runner) Sweep(ctx context.Context, now time.Time) (Result, error) {
	var result Result
	if r.deps.items == nil {
		return result, errors.New("item lifecycle needs a todo store")
	}
	if r.deps.standby != nil && r.deps.standby(ctx) {
		result.skipped = true
		return result, nil
	}
	policy, err := loadPolicy(ctx, r.deps.settings)
	if err != nil {
		return result, err
	}
	if policy.inactive() {
		result.skipped = true
		return result, nil
	}
	now = now.UTC()
	claims, err := r.deps.items.ClaimDueLifecycleTodos(ctx, now, policy.Batch)
	if err != nil {
		return result, err
	}
	result.claimed = len(claims)
	for i := range claims {
		if ctx.Err() != nil {
			break
		}
		r.processClaim(ctx, policy, now, &claims[i], &result)
	}
	return result, nil
}

func (r *Runner) processClaim(ctx context.Context, policy policy, now time.Time, claim *db.TodoLifecycleClaim, result *Result) {
	row, err := r.deps.items.GetTodo(ctx, claim.ID)
	if err != nil {
		if !errors.Is(err, db.ErrTodoNotFound) {
			r.logf("todo %s: lifecycle recheck: %v", claim.ID, err)
		}
		return
	}
	if row == nil || row.DoneAt != nil {
		return // closed or deleted after the claim; the done predicate remains the only open truth.
	}
	if row.ReviewAt == nil || claim.ReviewAt == nil || !row.ReviewAt.Equal(*claim.ReviewAt) {
		return // the lease changed after the claim; only its current owner may finish this round.
	}

	// A row whose pre-claim review_at was NULL (PreviousReviewAt nil), never reviewed and still in the initial
	// state reached the sweep through a path that bypassed creation defaults (e.g. a direct CreateTodoTx).
	// Establish its kind-based clocks from CreatedAt and stay Active: do not escalate it to needs_recheck or
	// expired within its first minute and do not skip the ask expiry that CreationDefaults would have set.
	firstClock := claim.PreviousReviewAt == nil && row.ReviewCount == 0 && row.LifecycleState == ""
	if firstClock {
		base := *row
		base.ReviewAt = nil // the claim lease is not the creation clock; ItemLifecycleDefaults fills from CreatedAt
		defaulted := ItemLifecycleDefaults(base, withPolicy(policy))
		updated, err := r.deps.items.UpdateTodoLifecycle(ctx, row.ID, *claim.ReviewAt, db.TodoLifecycleUpdate{
			ReviewAt:          *defaulted.ReviewAt,
			ExpiresAt:         defaulted.ExpiresAt,
			ReviewIntervalSec: defaulted.ReviewIntervalSec,
			LifecycleState:    db.ItemLifecycleActive,
			LastReviewedAt:    now,
		})
		if err != nil {
			r.logf("todo %s: first-clock repair: %v", row.ID, err)
			return
		}
		if updated {
			result.completed++
			row.LifecycleState = db.ItemLifecycleActive
			r.checkAskWriteback(ctx, row, result, policy.Mode != ModeObserve)
			r.runReconciler(ctx, *row, policy)
		}
		return
	}

	keepActive := false
	if r.deps.freshness != nil {
		review, err := r.deps.freshness.Refresh(ctx, row.ID, now)
		if err != nil {
			r.logf("todo %s: freshness inconclusive: %v", row.ID, err)
			return // leave the claim to expire; an unreadable source is never grounds for escalation.
		}
		keepActive = review.KeepActive
	}

	state := row.LifecycleState
	expired := IsAskTodo(row.ID) && row.ExpiresAt != nil && !row.ExpiresAt.After(now)
	if policy.Mode != ModeObserve && state != db.ItemLifecycleRecipientInvalid {
		switch {
		case expired:
			state = db.ItemLifecycleExpired
			result.expired++
		case IsAskTodo(row.ID) && keepActive:
			state = db.ItemLifecycleActive
			result.freshnessRenewed++
		case IsAskTodo(row.ID):
			state = db.ItemLifecycleNeedsRecheck
			result.needsRecheck++
		case state == "":
			state = db.ItemLifecycleActive
		}
	}

	intervalSec := row.ReviewIntervalSec
	if intervalSec <= 0 {
		hours := policy.WorkReviewHours
		if IsAskTodo(row.ID) {
			hours = policy.AskReviewHours
		}
		intervalSec = int((time.Duration(hours) * time.Hour) / time.Second)
	}
	updated, err := r.deps.items.UpdateTodoLifecycle(ctx, row.ID, *claim.ReviewAt, db.TodoLifecycleUpdate{
		ReviewAt:          now.Add(time.Duration(intervalSec) * time.Second),
		ExpiresAt:         row.ExpiresAt,
		ReviewIntervalSec: intervalSec,
		LifecycleState:    state,
		LastReviewedAt:    now,
	})
	if err != nil {
		r.logf("todo %s: lifecycle renewal: %v", row.ID, err)
		return
	}
	if updated {
		result.completed++
		row.LifecycleState = state
		r.checkAskWriteback(ctx, row, result, policy.Mode != ModeObserve)
		r.runReconciler(ctx, *row, policy)
	}
}

func (r *Runner) runReconciler(ctx context.Context, row db.TodoRow, policy policy) {
	if r.deps.reconcile == nil {
		return
	}
	if err := r.deps.reconcile(ctx, row, policy.Mode, policy.AutoCloseGradeA); err != nil {
		r.logf("todo %s: reconcile: %v", row.ID, err)
	}
}

func (r *Runner) logf(format string, args ...any) {
	if r.deps.logf != nil {
		r.deps.logf(format, args...)
	}
}
