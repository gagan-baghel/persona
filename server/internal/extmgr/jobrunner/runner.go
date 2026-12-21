package jobrunner

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	hmguard "github.com/nwverse/persona/server/internal/extmgr/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

const (
	// MethodDispatch is the hub -> program RPC method invoked for a due job.
	MethodDispatch = "storage.queue.dispatch"
	// PermissionDispatch is the hostmodule permission required for dispatch.
	PermissionDispatch = contract.Permission("storage.queues.dispatch")
	// TargetHubOnCall is the only V1 dispatch target. Machine/node dispatch is
	// explicitly unsupported in V1.
	TargetHubOnCall = "hub_on_call"

	DefaultLeaseSeconds   = 30
	MaxLeaseSeconds       = int(storage.LeaseMost / time.Second)
	DefaultMaxConcurrency = 1
	MaxQueueConcurrency   = 4
	MaxQueuesPerExtension = 64

	settleBudget    = 2 * time.Second
	maxWakeDelay    = 30 * time.Second
	minWakeDelay    = time.Second
	maxPassPerQueue = storage.JobsMost
)

var (
	// ErrRunnerDisabled means the job runner itself is disabled.
	ErrRunnerDisabled = errors.New("jobrunner: runner is disabled")
	// ErrInvalidQueue means a queue declaration is malformed or out of bounds.
	ErrInvalidQueue = errors.New("jobrunner: invalid queue declaration")
	// ErrUnsupportedTarget means a queue requested a non-hub_on_call target.
	ErrUnsupportedTarget = errors.New("jobrunner: only hub_on_call target is supported")
	// ErrTargetUnavailable means no eligible hub on_call runtime is available.
	ErrTargetUnavailable = errors.New("jobrunner: hub on_call target unavailable")
	// ErrInvalidOutcome means an extension returned a malformed dispatch result.
	ErrInvalidOutcome = errors.New("jobrunner: invalid dispatch outcome")
	// ErrFenced means disable or generation replacement fenced a dispatch.
	ErrFenced = errors.New("jobrunner: dispatch fenced")
)

// HubOnCallTarget delivers a claimed storage queue job to a hub-hosted
// on_call extension process, starting an idle process on demand.
type HubOnCallTarget interface {
	IsHubOnCall(ext contract.ModuleExtensionID, queue string) bool
	DispatchJob(ctx context.Context, claimed ClaimedJob) (Outcome, error)
}

// QueueDeclaration captures the validated dispatch policy for one logical
// storage queue key. Dispatch defaults to false (pull-only); only explicit
// dispatch=true opts into automatic host dispatch.
type QueueDeclaration struct {
	extension      contract.ModuleExtensionID
	key            string
	dispatch       bool
	leaseSeconds   int
	maxConcurrency int
	target         string
}

// NewQueueDeclaration validates and constructs one QueueDeclaration.
func NewQueueDeclaration(ext contract.ModuleExtensionID, key string, dispatch bool, leaseSeconds, maxConcurrency int, target string) (QueueDeclaration, error) {
	if !ext.Valid() || !extension.ValidStorageKey(key) {
		return QueueDeclaration{}, ErrInvalidQueue
	}
	if target == "" {
		target = TargetHubOnCall
	}
	if target != TargetHubOnCall {
		return QueueDeclaration{}, ErrUnsupportedTarget
	}
	if leaseSeconds == 0 {
		leaseSeconds = DefaultLeaseSeconds
	}
	if leaseSeconds < 1 || leaseSeconds > MaxLeaseSeconds {
		return QueueDeclaration{}, ErrInvalidQueue
	}
	if maxConcurrency == 0 {
		maxConcurrency = DefaultMaxConcurrency
	}
	if maxConcurrency < 1 || maxConcurrency > MaxQueueConcurrency {
		return QueueDeclaration{}, ErrInvalidQueue
	}
	return QueueDeclaration{
		extension:      ext,
		key:            key,
		dispatch:       dispatch,
		leaseSeconds:   leaseSeconds,
		maxConcurrency: maxConcurrency,
		target:         target,
	}, nil
}

// Extension returns the owning extension identifier.
func (d QueueDeclaration) Extension() contract.ModuleExtensionID { return d.extension }

// Key returns the logical storage queue key.
func (d QueueDeclaration) Key() string { return d.key }

// Dispatch reports whether this queue opted into automatic host dispatch.
func (d QueueDeclaration) Dispatch() bool { return d.dispatch }

// LeaseSeconds returns the bounded lease duration in seconds.
func (d QueueDeclaration) LeaseSeconds() int { return d.leaseSeconds }

// MaxConcurrency returns the bounded per-queue dispatch concurrency.
func (d QueueDeclaration) MaxConcurrency() int { return d.maxConcurrency }

// Target returns the dispatch target (always TargetHubOnCall in V1).
func (d QueueDeclaration) Target() string { return d.target }

type runnerOptions struct {
	now   func() time.Time
	owner string
	guard *hmguard.Guard
	audit hmguard.Audit
}

// Option customizes a Runner at construction time.
type Option func(*runnerOptions)

// WithClock injects a deterministic clock; defaults to time.Now.
func WithClock(clock func() time.Time) Option {
	return func(o *runnerOptions) { o.now = clock }
}

// WithOwner sets the runner's lease owner token; defaults to a random token.
func WithOwner(owner string) Option {
	return func(o *runnerOptions) { o.owner = owner }
}

// WithGuard injects an existing hostmodule.Guard instead of creating a private one.
func WithGuard(guard *hmguard.Guard) Option {
	return func(o *runnerOptions) { o.guard = guard }
}

// WithAudit supplies an optional hostmodule.Audit sink when no Guard is passed.
func WithAudit(audit hmguard.Audit) Option {
	return func(o *runnerOptions) { o.audit = audit }
}

type queueSlot struct {
	extension contract.ModuleExtensionID
	queue     string
}

type dispatchCandidate struct {
	decl       QueueDeclaration
	generation contract.Generation
}

// Runner coordinates event-driven dispatch of due pending jobs for storage
// queues that explicitly declare dispatch: true. A new Runner starts disabled
// and runs no background goroutines until Run or RunOnce is called.
type Runner struct {
	store  Store
	target HubOnCallTarget
	guard  *hmguard.Guard
	nowFn  func() time.Time
	owner  string
	wake   chan struct{}
	seq    atomic.Uint64

	mu          sync.Mutex
	enabled     bool
	queues      map[contract.ModuleExtensionID]map[string]QueueDeclaration
	generations map[contract.ModuleExtensionID]contract.Generation
	inflight    map[queueSlot]int
}

// NewRunner returns a disabled Runner. Queues remain pull-only until explicitly
// declared with dispatch: true and the runner and extension are enabled.
func NewRunner(store Store, target HubOnCallTarget, opts ...Option) *Runner {
	var cfg runnerOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.owner == "" {
		cfg.owner = "jobrunner-" + rand.Text()
	}
	if cfg.guard == nil {
		cfg.guard = hmguard.NewGuard(cfg.audit)
	}
	return &Runner{
		store:       store,
		target:      target,
		guard:       cfg.guard,
		nowFn:       cfg.now,
		owner:       cfg.owner,
		wake:        make(chan struct{}, 1),
		queues:      make(map[contract.ModuleExtensionID]map[string]QueueDeclaration),
		generations: make(map[contract.ModuleExtensionID]contract.Generation),
		inflight:    make(map[queueSlot]int),
	}
}

// Owner returns the lease owner token bound to this Runner instance.
func (r *Runner) Owner() string { return r.owner }

// SetEnabled turns the runner and its hostmodule guard on or off. Turning off
// withdraws every active extension generation and cancels in-flight dispatches.
func (r *Runner) SetEnabled(enabled bool) {
	r.mu.Lock()
	r.enabled = enabled
	if !enabled {
		clear(r.generations)
	}
	r.mu.Unlock()
	r.guard.SetEnabled(enabled)
	if enabled {
		r.Wake()
	}
}

// Enabled reports whether the runner is currently enabled.
func (r *Runner) Enabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enabled
}

// DeclareQueue registers or updates one queue's dispatch policy. Only a
// declaration with Dispatch() == true enters the automatic dispatch set;
// Dispatch() == false explicitly leaves or returns the queue to pull-only mode.
func (r *Runner) DeclareQueue(decl QueueDeclaration) error {
	if !decl.extension.Valid() || !extension.ValidStorageKey(decl.key) {
		return ErrInvalidQueue
	}
	if decl.target != TargetHubOnCall {
		return ErrUnsupportedTarget
	}
	if decl.leaseSeconds < 1 || decl.leaseSeconds > MaxLeaseSeconds || decl.maxConcurrency < 1 || decl.maxConcurrency > MaxQueueConcurrency {
		return ErrInvalidQueue
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !decl.dispatch {
		if byKey := r.queues[decl.extension]; byKey != nil {
			delete(byKey, decl.key)
			if len(byKey) == 0 {
				delete(r.queues, decl.extension)
			}
		}
		return nil
	}
	byKey := r.queues[decl.extension]
	if byKey == nil {
		byKey = make(map[string]QueueDeclaration)
		r.queues[decl.extension] = byKey
	}
	if _, exists := byKey[decl.key]; !exists && len(byKey) >= MaxQueuesPerExtension {
		return ErrInvalidQueue
	}
	byKey[decl.key] = decl
	r.wakeNonBlocking()
	return nil
}

// EnableExtension admits ext with a fresh hostmodule generation. Calling
// EnableExtension again replaces the prior generation and cancels its calls.
func (r *Runner) EnableExtension(ext contract.ModuleExtensionID) (contract.Generation, error) {
	r.mu.Lock()
	if !r.enabled {
		r.mu.Unlock()
		return 0, ErrRunnerDisabled
	}
	r.mu.Unlock()

	gen, err := r.guard.Enable(ext, PermissionDispatch)
	if err != nil {
		return 0, err
	}
	r.mu.Lock()
	if !r.enabled {
		r.mu.Unlock()
		r.guard.Disable(ext)
		return 0, ErrRunnerDisabled
	}
	r.generations[ext] = gen
	r.mu.Unlock()
	r.Wake()
	return gen, nil
}

// DisableExtension immediately withdraws ext's generation, cancels any
// in-flight dispatch calls, and blocks any pending dispatch from running.
func (r *Runner) DisableExtension(ext contract.ModuleExtensionID) {
	r.mu.Lock()
	delete(r.generations, ext)
	r.mu.Unlock()
	r.guard.Disable(ext)
}

// RemoveExtension disables ext and clears its declared queue dispatch policies.
func (r *Runner) RemoveExtension(ext contract.ModuleExtensionID) {
	r.mu.Lock()
	delete(r.generations, ext)
	delete(r.queues, ext)
	r.mu.Unlock()
	r.guard.Disable(ext)
}

// FencePreviousRuns freezes any leased jobs for ext owned by a prior dead run
// as unknown so a restarted single-writer manager never auto-replays them.
func (r *Runner) FencePreviousRuns(ctx context.Context, ext contract.ModuleExtensionID) error {
	if r.store == nil {
		return nil
	}
	return r.store.FenceRun(ctx, ext, r.owner)
}

// Wake requests an immediate pass when Run is active.
func (r *Runner) Wake() { r.wakeNonBlocking() }

func (r *Runner) wakeNonBlocking() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// NextWake returns the earliest pending not_before across all enabled
// extensions' dispatch-enabled queues. Undeclared and pull-only queues are
// ignored.
func (r *Runner) NextWake(ctx context.Context) (time.Time, bool, error) {
	if r.store == nil {
		return time.Time{}, false, nil
	}
	candidates := r.snapshotCandidates()
	var (
		earliest time.Time
		found    bool
	)
	for _, cand := range candidates {
		due, ok, err := r.store.NextPendingDue(ctx, cand.decl.extension, cand.decl.key)
		if err != nil {
			return time.Time{}, false, err
		}
		if !ok {
			continue
		}
		if !found || due.Before(earliest) {
			earliest = due
			found = true
		}
	}
	return earliest, found, nil
}

// RunOnce runs one deterministic dispatch pass at the runner's current clock
// instant across all enabled extensions and their dispatch: true queues. It
// returns the number of jobs handed to the target in this pass.
func (r *Runner) RunOnce(ctx context.Context) (int, error) {
	if ctx == nil {
		return 0, hmguard.ErrInvalidCall
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if r.store == nil || r.target == nil {
		return 0, nil
	}
	candidates := r.snapshotCandidates()
	if len(candidates) == 0 {
		return 0, nil
	}
	dispatched := 0
	var firstErr error
	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return dispatched, err
		}
		if !r.target.IsHubOnCall(cand.decl.extension, cand.decl.key) {
			continue
		}
		count, err := r.drainQueue(ctx, cand)
		dispatched += count
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return dispatched, firstErr
}

// Run executes event-driven dispatches until ctx is canceled, sleeping until
// NextWake or Wake without tight polling.
func (r *Runner) Run(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		dispatched, _ := r.RunOnce(ctx)
		nextDue, hasDue, err := r.NextWake(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			timer := time.NewTimer(minWakeDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-r.wake:
				timer.Stop()
			case <-timer.C:
			}
			continue
		}
		if !hasDue {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-r.wake:
			}
			continue
		}
		delay := nextDue.Sub(r.nowFn())
		if delay <= 0 {
			if dispatched > 0 {
				continue
			}
			delay = minWakeDelay
		}
		if delay > maxWakeDelay {
			delay = maxWakeDelay
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-r.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (r *Runner) drainQueue(ctx context.Context, cand dispatchCandidate) (int, error) {
	dispatched := 0
	for i := 0; i < maxPassPerQueue; i++ {
		if !r.generationCurrent(cand.decl.extension, cand.generation) {
			return dispatched, nil
		}
		if !r.acquireSlot(cand.decl.extension, cand.decl.key, cand.decl.maxConcurrency) {
			return dispatched, nil
		}
		ran, more, err := r.dispatchOne(ctx, cand)
		r.releaseSlot(cand.decl.extension, cand.decl.key)
		if ran {
			dispatched++
		}
		if err != nil {
			if errors.Is(err, hmguard.ErrDisabled) || errors.Is(err, hmguard.ErrStaleGeneration) || errors.Is(err, hmguard.ErrRevoked) || errors.Is(err, ErrFenced) {
				return dispatched, nil
			}
			return dispatched, err
		}
		if !more {
			return dispatched, nil
		}
	}
	return dispatched, nil
}

func (r *Runner) dispatchOne(ctx context.Context, cand dispatchCandidate) (ran bool, more bool, err error) {
	invID := contract.InvocationID(fmt.Sprintf("job-%d", r.seq.Add(1)))
	hmCtx, err := contract.NewContext(cand.decl.extension, invID, MethodDispatch, cand.generation, PermissionDispatch)
	if err != nil {
		return false, false, err
	}
	var (
		claimed    ClaimedJob
		hasClaimed bool
		invoked    bool
		dispatchEr error
		outcome    Outcome
	)
	invokeErr := r.guard.Invoke(ctx, hmCtx, func(callCtx context.Context) error {
		if callCtx.Err() != nil || !r.generationCurrent(cand.decl.extension, cand.generation) {
			return ErrFenced
		}
		now := r.nowFn()
		job, ok, claimErr := r.store.ClaimDue(callCtx, cand.decl.extension, cand.decl.key, r.owner, cand.decl.leaseSeconds, now)
		if claimErr != nil {
			return claimErr
		}
		if !ok {
			return nil
		}
		claimed = job
		hasClaimed = true

		// Re-check fencing before touching the extension process: if Disable
		// raced with ClaimDue, release the unstarted lease cleanly without
		// invoking the extension.
		if callCtx.Err() != nil || !r.generationCurrent(cand.decl.extension, cand.generation) {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleBudget)
			_ = r.store.ReleaseUnstarted(releaseCtx, claimed, r.nowFn())
			cancel()
			return ErrFenced
		}
		if !r.target.IsHubOnCall(cand.decl.extension, cand.decl.key) {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleBudget)
			_ = r.store.ReleaseUnstarted(releaseCtx, claimed, r.nowFn())
			cancel()
			return ErrTargetUnavailable
		}

		// Bound the live RPC wait using a relative duration so injected clocks
		// in the past or future do not collide with wall-clock deadlines.
		dispatchCtx := callCtx
		remaining := time.UnixMilli(claimed.job.LeaseUntil).Sub(r.nowFn())
		if remaining <= 0 {
			settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleBudget)
			_ = r.store.Settle(settleCtx, claimed, UnknownOutcome(), r.nowFn())
			cancel()
			return storage.ErrStale
		}
		var cancelCall context.CancelFunc
		dispatchCtx, cancelCall = context.WithTimeout(callCtx, remaining)
		defer cancelCall()

		invoked = true
		outcome, dispatchEr = r.target.DispatchJob(dispatchCtx, claimed)

		settleCtx, cancelSettle := context.WithTimeout(context.WithoutCancel(ctx), settleBudget)
		defer cancelSettle()
		settleNow := r.nowFn()
		if dispatchEr != nil || callCtx.Err() != nil || !r.generationCurrent(cand.decl.extension, cand.generation) {
			_ = r.store.Settle(settleCtx, claimed, UnknownOutcome(), settleNow)
			if dispatchEr != nil {
				return dispatchEr
			}
			return ErrFenced
		}
		if settleErr := r.store.Settle(settleCtx, claimed, outcome, settleNow); settleErr != nil {
			return settleErr
		}
		return nil
	})
	if invokeErr != nil {
		// If the guard revoked/disabled the extension after the target was
		// already invoked and before Settle ran, ensure the lease is frozen as
		// unknown rather than left dangling.
		if hasClaimed && invoked {
			settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleBudget)
			_ = r.store.Settle(settleCtx, claimed, UnknownOutcome(), r.nowFn())
			cancel()
		}
		return invoked, false, invokeErr
	}
	return invoked, hasClaimed, nil
}

func (r *Runner) snapshotCandidates() []dispatchCandidate {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.enabled || len(r.generations) == 0 {
		return nil
	}
	exts := make([]contract.ModuleExtensionID, 0, len(r.generations))
	for ext := range r.generations {
		if len(r.queues[ext]) > 0 {
			exts = append(exts, ext)
		}
	}
	slices.Sort(exts)
	var out []dispatchCandidate
	for _, ext := range exts {
		gen := r.generations[ext]
		byKey := r.queues[ext]
		keys := make([]string, 0, len(byKey))
		for key, decl := range byKey {
			if decl.dispatch {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		for _, key := range keys {
			out = append(out, dispatchCandidate{decl: byKey[key], generation: gen})
		}
	}
	return out
}

func (r *Runner) generationCurrent(ext contract.ModuleExtensionID, gen contract.Generation) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enabled && r.generations[ext] == gen
}

func (r *Runner) acquireSlot(ext contract.ModuleExtensionID, queue string, limit int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	slot := queueSlot{extension: ext, queue: queue}
	if r.inflight[slot] >= limit {
		return false
	}
	r.inflight[slot]++
	return true
}

func (r *Runner) releaseSlot(ext contract.ModuleExtensionID, queue string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	slot := queueSlot{extension: ext, queue: queue}
	if r.inflight[slot] <= 1 {
		delete(r.inflight, slot)
		return
	}
	r.inflight[slot]--
}
