// The extension scheduler's arm/pause loop (#13402, design sections 7.1, 7.2 and 12).
//
// One scheduler lives on the extension Manager. It keeps the rows of the `extension_schedules` table in step with
// the registry: a declared job is armed when its extension is installed and on, compatible (no Problem), fully set up
// (Registry.Missing empty), its manifest speaks the protocol and the job's own contribution switch is on; it is
// paused (row and run history kept) when the extension is disabled, needs setup or cannot run on this hub, is dormant
// because its module is off, the job's contribution is switched off, or an upgrade drops the job. A job that comes
// back, or whose timing changed, is armed again from the current instant with no catch-up; a reinstall with a new
// installed_at resets the history; an uninstall or a rename deletes the rows.
//
// This file owns the loop skeleton and the reconcile transitions. Claiming due rows under the database lease,
// dispatching `schedule.run` and finishing the fenced run are in schedules_run.go; the pure occurrence planning
// and outcome classification are in schedule_plan.go. The loop wakes immediately on a registry change
// (schedulesChanged) and otherwise reconciles every scheduleTick (30 s); its sleep is the earliest due time capped
// to that tick. A mesh member reconciles the same way and skips claims in runDue (design 7.8).
package extmgr

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
)

// scheduleStore is the subset of *db.DB the scheduler uses. The signatures are exactly those of the package db
// methods (server/internal/db/extension_schedules.go); tests supply memScheduleStore.
type scheduleStore interface {
	ExtensionSchedules(ctx context.Context, extension string) ([]db.ExtensionScheduleRow, error)
	ArmExtensionSchedule(ctx context.Context, row db.ExtensionScheduleRow) error
	PauseExtensionSchedule(ctx context.Context, key db.ExtensionScheduleKey, at time.Time) error
	DeleteExtensionSchedules(ctx context.Context, extension string) error
	ClaimExtensionSchedule(ctx context.Context, key db.ExtensionScheduleKey, token string, lease time.Duration,
		decide func(now time.Time, row db.ExtensionScheduleRow) (db.ExtensionScheduleClaim, bool)) (db.ExtensionScheduleRow, bool, error)
	StartExtensionScheduleRun(ctx context.Context, key db.ExtensionScheduleKey, token string, at time.Time) (time.Duration, bool, error)
	FinishExtensionScheduleRun(ctx context.Context, key db.ExtensionScheduleKey, token string,
		record json.RawMessage, retryAt time.Time) (bool, error)
}

var _ scheduleStore = (*db.DB)(nil)

// scheduler reconciles declared extension jobs with their stored rows and runs due occurrences (schedules_run.go)
// through the extension programs. It owns no process itself: the Manager's extensions map owns the host.Proc values.
type scheduler struct {
	h *Manager
	// store is the scheduleStore the loop and the registry-change deletes use. It is published through
	// storeFor/setStore under storeMu: the loop resolves the Manager's database store once after the started gate,
	// while a registry change (uninstall/rename) can call deleteExtensionSchedules concurrently with that first
	// resolution. A bare interface field written by one goroutine and read by another is a data race (#22929 review).
	storeMu sync.RWMutex
	store   scheduleStore
	// wake is a one-slot kick delivered by every registry change; a non-blocking send coalesces bursts.
	wake chan struct{}
	// now is the clock for arming and pause stamps (time.Now in production; tests inject a fixed clock).
	now func() time.Time

	// opMu serializes one reconcile's row decision/arm/pause phase with the uninstall/rename delete in
	// Manager.deleteExtensionSchedules. The registry walk snapshots before this phase, so without the lock
	// (and the revalidation before each arm) an in-flight reconcile could arm a stale snapshot after the
	// change hook deleted the rows and resurrect a row the uninstall/rename transition removed (#22929).
	// It is never held while calling back into the registry change machinery, so the OnChange hook that
	// takes it cannot deadlock against a reconcile.
	opMu sync.Mutex

	mu   sync.Mutex
	jobs map[db.ExtensionScheduleKey]scheduleJob
	// inflight is the runner's per-key and global concurrency budget (design 7.4): at most
	// scheduleMostRunning dispatches across all extensions and at most one run per job key. Slots are
	// reserved in runDue before the claim and released by dispatch after the fenced finish.
	inflight map[db.ExtensionScheduleKey]struct{}
	// stopping is set once Manager.Run's context ends (beginShutdown); runDue then admits no
	// new claims so a planned stop cannot start a dispatch after the drain begins. Existing
	// claims and dispatches are still joined through runWG. Guarded by mu.
	stopping bool

	// offGen[key] is a monotonic generation bumped whenever the scheduler observes a key stop being
	// runnable or change identity (trigger or installed_at): the registry Change hook's synchronous
	// settleOff pass and reconcile's pause/identity pass both bump it before (or instead of) writing
	// the row. settledGen[key] is the highest offGen already durably reflected in the row — a Pause or
	// an Arm-from-now. A key is settled when the two are equal; an unsettled key is unclaimable and
	// reconcile forces a pause or a re-arm. This generation is the fence that closes the manifest-pointer
	// ABA hole: an off→on pair that restores the same manifest pointer still moves offGen and the
	// settings epoch, and the synchronous pause leaves the row non-claimable until an Arm from now
	// (#23098 round-3 finding B2/I4/I5). Guarded by mu; never held across a store or registry call.
	offGen     map[db.ExtensionScheduleKey]uint64
	settledGen map[db.ExtensionScheduleKey]uint64

	// reconciled is set once the first reconcile has published s.jobs. The Change hook uses it to
	// decide whether its synchronous settle pass is needed: before the first reconcile the initial
	// reconcile settles every row from the loaded registry.
	reconciled atomic.Bool

	// runWG tracks the scheduleLoop goroutine (counted by Manager.Run before it starts) and
	// every dispatch goroutine (counted at its launch in runDue). Manager.Run calls waitRuns
	// during shutdown before returning, so the loop and every fenced Finish have completed
	// before the outer manager releases its writer lease and closes the database (#23098
	// review finding 2). The loop's own count stays outstanding until scheduleLoop returns,
	// which is after its final runDue has issued every Add for the dispatches it launched.
	runWG sync.WaitGroup

	// call is the schedule.run transport (schedules_run.go). Nil in production and in the loop path, where
	// dispatch defaults to callProgram; tests inject a fake to classify outcomes without a real program.
	call scheduleCallFunc

	// snapshotGap is a deterministic test seam invoked by wantedJobs for each listed id AFTER the list snapshot
	// (Registry.Snapshots) returns and BEFORE the paired exact-slot-plus-epoch read
	// (SnapshotExactWithSettingsEpoch). Production leaves it nil. A regression uses it to complete a real registry
	// mutation (whose synchronous Change hook pauses the row) inside that window, proving the walk derives each job
	// from the exact snapshot paired with its epoch rather than labeling the older list snapshot with the newer
	// epoch (#23098 round-5 blocking finding). The seam must be re-entrancy-safe: the mutation's hook runs
	// settleOff, which walks wantedJobs again.
	snapshotGap func(id string)
}

// beginShutdown marks the scheduler as stopping: runDue stops admitting claims. It is called
// from Manager.Run as soon as its context ends, before the program teardown and the drain wait.
func (s *scheduler) beginShutdown() {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
}

// isStopping reports whether shutdown has begun.
func (s *scheduler) isStopping() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopping
}

// waitRuns joins the schedule loop and every dispatched run through its fenced finish. It
// returns only after all tracked goroutines have exited; Manager.Run calls it on shutdown.
func (s *scheduler) waitRuns() { s.runWG.Wait() }

// scheduleJob is one runnable declared job as of the last reconcile, kept for the runner. The binding fence is the
// registry settings epoch (F1), not a manifest pointer: the epoch is monotonic per extension, odd while a mutation is
// running and +2 per completed mutation, so an off→on ABA pair that restores the same immutable Manifest pointer still
// moves the epoch and is rejected by bound() until the next reconcile re-binds at the new even epoch. key is the row
// identity and epoch is the even settings epoch the reconcile walk derived this job at.
type scheduleJob struct {
	key         db.ExtensionScheduleKey
	epoch       uint64
	trigger     scheduleTrigger
	installedAt time.Time
	ext         string
	item        wire.ScheduleItem
}

// newScheduler builds the Manager's scheduler with its wake channel and clock. The store is resolved on first use
// through storeFor (the Manager's store is the database in production; tests inject an in-memory store with setStore).
func newScheduler(h *Manager) *scheduler {
	return &scheduler{
		h:          h,
		wake:       make(chan struct{}, 1),
		now:        time.Now,
		jobs:       map[db.ExtensionScheduleKey]scheduleJob{},
		inflight:   map[db.ExtensionScheduleKey]struct{}{},
		offGen:     map[db.ExtensionScheduleKey]uint64{},
		settledGen: map[db.ExtensionScheduleKey]uint64{},
	}
}

// setStore publishes the scheduler's store. Tests inject the in-memory double before starting the loop; production
// resolves the Manager's store lazily through storeFor.
func (s *scheduler) setStore(ss scheduleStore) {
	s.storeMu.Lock()
	s.store = ss
	s.storeMu.Unlock()
}

// storeFor returns the published store, resolving the Manager's database store once when none was injected. The
// double-checked resolution is synchronized so the loop's startup publish and a concurrent registry-change delete
// cannot race on the interface. It returns nil when the Manager store does not keep extension_schedules.
func (s *scheduler) storeFor(h *Manager) scheduleStore {
	s.storeMu.RLock()
	ss := s.store
	s.storeMu.RUnlock()
	if ss != nil {
		return ss
	}
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.store == nil {
		if candidate, ok := h.store.(scheduleStore); ok {
			s.store = candidate
		}
	}
	return s.store
}

// scheduleLoop is the scheduler's background loop. It starts only after Run has loaded the extensions and closed
// h.started, so the first reconcile sees the full registry. A Manager whose store has no schedule table (a test
// store, or a build without the migration) logs once and idles; nothing else in the manager depends on it.
func (h *Manager) scheduleLoop(ctx context.Context) {
	select {
	case <-h.started:
	case <-ctx.Done():
		return
	}
	// The loop is the manager's own work, not a request: every store call borrows the background pool so a stuck
	// reconcile cannot consume the connections request work needs (db.Background; the same helper the assistant
	// scheduler and the other manager loops mark their contexts with).
	ctx = db.Background(ctx)
	s := h.schedules
	if s == nil {
		return
	}
	ss := s.storeFor(h)
	if ss == nil {
		h.logf("extension schedules: the manager store does not keep extension_schedules; the scheduler is idle")
		return
	}
	for {
		s.reconcile(ctx)
		// Run the due claims under the fenced lease (schedules_run.go). runDue only starts dispatch
		// goroutines and returns; the loop's wait below is recomputed from the post-claim rows so a freshly
		// leased occurrence wakes the next tick at its lease boundary.
		s.runDue(ctx)
		wait := scheduleTick
		if rows, err := ss.ExtensionSchedules(ctx, ""); err != nil {
			h.logf("extension schedules: list rows for the next wait: %v", err)
		} else {
			wait = scheduleWait(s.now(), rows)
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-s.wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// scheduleWait is the sleep until the next reconcile: the earliest wake of a non-paused row — its next_due, or its
// lease_until while an occurrence is leased (so a crashed run is claimed at lease expiry) — minus now, capped to
// scheduleTick so the loop still reconciles on the 30 s beat, and floored at one second. Rows with neither a due
// nor a lease wait the full tick.
func scheduleWait(now time.Time, rows []db.ExtensionScheduleRow) time.Duration {
	var earliest time.Time
	for _, row := range rows {
		if !row.PausedAt.IsZero() {
			continue
		}
		var wake time.Time
		switch {
		case row.LeaseToken != "" && !row.LeaseUntil.IsZero():
			wake = row.LeaseUntil
		case !row.NextDue.IsZero():
			wake = row.NextDue
		}
		if wake.IsZero() {
			continue
		}
		if earliest.IsZero() || wake.Before(earliest) {
			earliest = wake
		}
	}
	if earliest.IsZero() {
		return scheduleTick
	}
	d := earliest.Sub(now)
	if d > scheduleTick {
		return scheduleTick
	}
	if d < time.Second {
		return time.Second
	}
	return d
}

// schedulesChanged kicks the scheduler after a registry change (install, upgrade, remove, enable/disable or
// contribution switch). The send is non-blocking: a pending kick already wakes the loop and the next reconcile reads
// the whole registry, so coalescing loses no transition.
func (h *Manager) schedulesChanged() {
	s := h.schedules
	if s == nil || s.wake == nil {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// deleteExtensionSchedules removes every schedule row of one extension (uninstall or a rename's old id). It uses the
// scheduler's injected store in tests and otherwise the Manager's database store; a store without the table is a
// no-op. The delete is manager-owned bookkeeping from a registry change, so its context carries the background pool
// role rather than a request role. A failure is logged with ids only, never the row contents.
//
// The delete takes the scheduler's opMu, the same lock reconcile holds across its arm/pause decision phase, so an
// in-flight reconcile cannot write a stale snapshot after this delete. The registry entry is already gone when the
// Change hook runs (OnChange fires after the registry lock and the mutation), and reconcile revalidates the live
// registry before arming, so the two orderings both end with the rows deleted.
func (h *Manager) deleteExtensionSchedules(ctx context.Context, id string) {
	s := h.schedules
	if s == nil {
		return
	}
	ss := s.storeFor(h)
	if ss == nil {
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	if err := ss.DeleteExtensionSchedules(db.Background(ctx), id); err != nil {
		h.logf("extension schedules: delete rows for extension %q: %v", id, err)
	}
}

// reconcile brings every stored row in line with the registry once. It builds the wanted jobs through the single
// tri-state runnable predicate scheduleJobsReadiness (each bound at the registry's even settings epoch), and the
// definitive manifest identity set (declared) independently of setup readiness, lists the rows, and under opMu
// arms missing/changed/paused/unsettled rows from now (armBound revalidates the epoch and exact slot) and pauses
// every unpaused row whose job is no longer wanted or whose identity changed (pauseObserved bumps offGen and writes
// the pause synchronously). Rows of an extension whose readiness read was unknown are left exactly as they are when
// the manifest still declares the same identity: a transient store failure must not pause a healthy job or close an
// open occurrence; the next tick retries the walk. A row that is proven absent or identity-changed from the
// manifest during that same outage is still paused (and its generation bumped), so an off→on pair inside an
// outage leaves durable no-catch-up evidence instead of reusing a stale overdue pointer on recovery (#23098
// round-2 blocking finding). It then publishes the bound map and marks the first reconcile done. Registry or store
// errors are logged and leave the next tick to retry.
func (s *scheduler) reconcile(ctx context.Context) {
	ps := s.h.extensions
	store := s.storeFor(s.h)
	if ps == nil || ps.reg == nil || store == nil {
		return
	}
	now := s.now()
	loc := s.h.userLocation()

	wanted, declared, unknownExts := s.wantedJobs(ctx)

	rows, err := store.ExtensionSchedules(ctx, "")
	if err != nil {
		s.h.logf("extension schedules: list rows: %v", err)
		return
	}
	byKey := make(map[db.ExtensionScheduleKey]db.ExtensionScheduleRow, len(rows))
	for _, row := range rows {
		byKey[row.ExtensionScheduleKey] = row
	}

	// The arm/pause decision phase is serialized with the uninstall/rename deletion and the Change hook's settle
	// pass on opMu. The wanted set and row list were read before this phase, so either can be stale: each arm
	// revalidates the live registry epoch/slot inside armBound, and the lock closes the TOCTOU between that
	// recheck and the write because the delete and the hook's pause take opMu too.
	s.opMu.Lock()
	defer s.opMu.Unlock()

	bound := make(map[db.ExtensionScheduleKey]scheduleJob, len(wanted))
	for key, job := range wanted {
		row, exists := byKey[key]
		needsArm := false
		switch {
		case !exists:
			// No row: arm with the first occurrence after now.
			needsArm = true
		case !row.InstalledAt.Equal(job.installedAt):
			// A reinstall under the same id: Arm resets the run history because installed_at changed.
			needsArm = true
		case row.Trigger != job.trigger.canonical():
			// The timing rule changed: re-arm from now; Arm keeps the history (installed_at unchanged).
			needsArm = true
		case !row.PausedAt.IsZero():
			// The job was paused and is runnable again: re-arm from now with no catch-up.
			needsArm = true
		}
		// An off-generation not yet written to the row (a pause write failed, or the hook's list failed) forces a
		// re-arm/pause decision from the current state so the key cannot stay claimable on a stale row (I4).
		if !s.settled(key) {
			needsArm = true
		}
		if needsArm {
			if !s.armBound(ctx, store, key, job, now, loc) {
				// The registry moved on after the walk (a mutation in flight at an odd epoch, an off→on that moved
				// the epoch, uninstall/rename removing the exact slot). Do not bind the stale job; the Change hook's
				// settle pass or the next reconcile owns the row transition.
				continue
			}
		} else if job.epoch&1 != 0 {
			// A registry mutation is active for this extension (odd epoch): publish no binding until it completes
			// and the hook/next reconcile observes the final even epoch. The job stays in wanted for pause decisions.
			continue
		}
		bound[key] = job
	}

	for _, row := range rows {
		key := row.ExtensionScheduleKey
		if _, wantedOK := wanted[key]; wantedOK {
			// Wanted keys are owned by the arm loop above: an identity (trigger/installed_at) change or a paused
			// re-arm is written there. The rows slice is the pre-arm snapshot, so comparing its stale identity here
			// and pausing would undo the arm this same reconcile just wrote.
			continue
		}
		if !row.PausedAt.IsZero() {
			// Already paused: the first pause time and history are kept.
			continue
		}
		if _, unknown := unknownExts[key.Extension]; unknown {
			// Readiness for this extension could not be established (a transient secret/store error). The manifest
			// identity is still authoritative: pause only a row the effective manifest proves absent or
			// identity-changed (an off/on pair completed inside the outage must leave the durable pause/generation
			// fence); a row whose declared identity matches is left untouched so an infrastructure failure never
			// produces a false persistent off or discards an open occurrence. The next tick retries the walk.
			if scheduleRowProvenOff(row, declared) {
				s.pauseObserved(ctx, store, key, now)
			}
			continue
		}
		// The job is gone from the effective registry (extension disabled or has a problem or needs setup, the
		// contribution switched off, the module dormant, or the upgrade dropped it): bump offGen and pause once,
		// keeping the row and history.
		s.pauseObserved(ctx, store, key, now)
	}

	s.mu.Lock()
	s.jobs = bound
	s.mu.Unlock()
	s.reconciled.Store(true)
}

// scheduleDeclaredJobs derives the definitive schedule identity set from one exact registry snapshot at settings
// epoch, applying only the gates that need no setup/readiness-store read: the slot and manifest exist, the
// extension is enabled, has no compatibility Problem and its runtime speaks the RPC protocol. The snapshot manifest
// is the EFFECTIVE manifest: a switched-off contribution has already been removed by Manifest.Without in
// Registry.SetContribution, so its schedule item is absent here even while the setup-readiness store is failing.
// It returns the bound jobs (one per declared, parseable schedule item, with the normalized microsecond
// installed_at and the captured epoch) and gateOK=false when the extension is definitively not a schedule host
// (nil slot/manifest, disabled, Problem or non-RPC). The setup-missing answer is evaluated separately by
// scheduleJobsReadiness / wantedJobs so the identity survives a readiness outage (#23098 round-2 blocking finding).
func (s *scheduler) scheduleDeclaredJobs(p *extension.Extension, epoch uint64) ([]scheduleJob, bool) {
	if p == nil || p.Manifest == nil {
		return nil, false
	}
	if !p.Record.Enabled || p.Problem != "" || !p.Manifest.Runtime.SpeaksRPC() {
		return nil, false
	}
	extID := p.Record.ID
	// Normalize InstalledAt to PostgreSQL timestamptz precision (microseconds) exactly as the store scans it; see
	// the same normalization in the old reconcile walk for why nanosecond precision caused a re-arm every tick.
	installedAt := p.Record.InstalledAt.Truncate(time.Microsecond)
	jobs := make([]scheduleJob, 0, len(p.Manifest.Schedules()))
	for _, item := range p.Manifest.Schedules() {
		trigger, err := scheduleTriggerFromItem(item)
		if err != nil {
			// Validation rejects unparsable rules at install/upgrade; a rule that still fails here is skipped.
			continue
		}
		key := db.ExtensionScheduleKey{Extension: extID, Contribution: item.ID.String()}
		jobs = append(jobs, scheduleJob{
			key:         key,
			epoch:       epoch,
			trigger:     trigger,
			installedAt: installedAt,
			ext:         extID,
			item:        item,
		})
	}
	return jobs, true
}

// scheduleRowProvenOff reports whether a stored row's schedule identity is definitively gone or changed in the
// registry walk's manifest-derived declared set, independent of setup readiness. A key absent from declared means
// the effective manifest no longer declares the job (the contribution was switched off and filtered out, the
// extension was disabled or has a Problem/non-RPC runtime, or an upgrade dropped the item). A present key whose
// canonical trigger or normalized installed_at differs from the row is an identity change (timing upgrade or
// reinstall). The row's own PausedAt is not consulted: callers own the already-paused and race-ordering policy.
func scheduleRowProvenOff(row db.ExtensionScheduleRow, declared map[db.ExtensionScheduleKey]scheduleJob) bool {
	job, ok := declared[row.ExtensionScheduleKey]
	if !ok {
		return true
	}
	return row.Trigger != job.trigger.canonical() || !row.InstalledAt.Equal(job.installedAt)
}

// scheduleJobsReadiness is the single runnable predicate for one exact registry snapshot at settings epoch, with a
// tri-state readiness result encoded as (jobs, unknown):
//
//   - ready: unknown is false and the returned jobs are the bound candidates (every definitive gate passes and the
//     setup answer is concretely complete);
//   - not ready: unknown is false and jobs is nil (the registry definitively says the job cannot run: extension
//     absent/disabled, a compatibility Problem, the protocol is not spoken, or setup is incomplete with a concrete
//     missing answer);
//   - unknown: unknown is true and jobs is nil (the readiness read itself failed — a secret-store or database error
//     surfaced by Registry.MissingWithReadError). The answer is not known; the runner blocks a pre-call dispatch
//     without pausing or closing the occurrence, while finalization keeps a durable interrupted occurrence open
//     for a later retry (#13402 round blocking finding 2).
//
// The manifest identity is derived first by scheduleDeclaredJobs; only the setup read is tri-state. This predicate
// keeps the runner-facing contract (unknown yields no jobs) while reconcile/settleOff use the walk's declared map
// to pause proven-absent/identity-changed rows during an outage. It performs no logging and no writes so the
// runner's per-claim/per-call fence (bound/finalReadiness) can call it without side effects or log spam; reconcile
// owns the needs-setup and parse diagnostics. The unknown signal is a bool rather than a named enum so the
// package's archguard app-named-primitive baseline does not grow.
func (s *scheduler) scheduleJobsReadiness(ctx context.Context, reg *extension.Registry, p *extension.Extension, epoch uint64) ([]scheduleJob, bool) {
	jobs, gateOK := s.scheduleDeclaredJobs(p, epoch)
	if !gateOK {
		return nil, false
	}
	missing, readErr := reg.MissingWithReadError(ctx, p)
	if readErr != nil {
		// A secret/database read failed: the setup answer is unknown, not "missing". Treating the appended error
		// text as a concrete Missing would make reconcile pause a healthy job and finalization drop a durable retry.
		return nil, true
	}
	if len(missing) > 0 {
		return nil, false
	}
	return jobs, false
}

// wantedJobs walks every registry id and returns three maps keyed by row identity:
//
//   - wanted: the definitively READY runnable jobs (every extension-level gate passes and setup readiness is
//     concretely complete), each carrying the exact slot's settings epoch (possibly odd while a mutation is
//     active). These are the only jobs reconcile arms and binds; odd-epoch entries are used for pause decisions but
//     never bound.
//   - declared: the definitive manifest identity derived from each exact slot by scheduleDeclaredJobs WITHOUT the
//     setup-readiness store, so it also contains the jobs of extensions whose setup read was unknown or concretely
//     incomplete. It is the identity fence for the pause pass during a readiness outage.
//   - unknown: the set of extension ids whose setup-readiness read failed transiently (a secret/store error).
//
// The job is built from the snapshot returned by the SAME SnapshotExactWithSettingsEpoch call that returns its
// epoch: that read holds the registry lock and copies the slot and epoch together, so a mutation completing before
// the read is reflected in both and one completing after the read leaves the consistent previous pair. The earlier
// Snapshots() list supplies only the id set; using its older snapshot with the newer epoch would let a
// disable/switch-off that completes between the two reads label the old runnable job with the stable new epoch, and
// the stale reconcile could then Arm (clear the hook's pause) a row the registry no longer wants. A nil exact slot
// (uninstall/rename in the gap) skips the id.
//
// The unknown signal must not suppress the manifest-derived pause decision: while readiness is unknown reconcile
// and settleOff leave a declared, identity-matching row untouched but still pause a row the effective manifest
// proves absent or identity-changed, so an off→on pair inside the outage leaves durable evidence and recovery
// re-arms from now (#23098 round-2 blocking finding).
func (s *scheduler) wantedJobs(ctx context.Context) (
	wanted map[db.ExtensionScheduleKey]scheduleJob,
	declared map[db.ExtensionScheduleKey]scheduleJob,
	unknown map[string]struct{},
) {
	wanted = make(map[db.ExtensionScheduleKey]scheduleJob)
	declared = make(map[db.ExtensionScheduleKey]scheduleJob)
	unknown = make(map[string]struct{})
	ps := s.h.extensions
	if ps == nil || ps.reg == nil {
		return wanted, declared, unknown
	}
	reg := ps.reg
	for _, listed := range reg.Snapshots() {
		id := listed.Record.ID
		if s.snapshotGap != nil {
			s.snapshotGap(id)
		}
		p, epoch := reg.SnapshotExactWithSettingsEpoch(id)
		if p == nil {
			continue
		}
		jobs, gateOK := s.scheduleDeclaredJobs(p, epoch)
		for _, job := range jobs {
			declared[job.key] = job
		}
		if !gateOK {
			// Definitive extension-level off/problem/incompatible/no-manifest: declared has no keys for this id,
			// so its rows are proven absent and the pause pass transitions them.
			continue
		}
		missing, readErr := reg.MissingWithReadError(ctx, p)
		if readErr != nil {
			unknown[id] = struct{}{}
			s.h.logf("extension schedules: readiness for extension %q is unknown (a readiness store read failed); pausing only rows the manifest proves absent or changed", id)
			continue
		}
		if len(missing) > 0 {
			// Concrete setup missing: not ready for arming/binding, but declared keeps the identity so the pause
			// pass can compare and the existing needs-setup pause behavior is unchanged.
			continue
		}
		for _, job := range jobs {
			wanted[job.key] = job
		}
	}
	return wanted, declared, unknown
}

// offGenOf returns the current off-generation for a key (zero when never observed).
func (s *scheduler) offGenOf(key db.ExtensionScheduleKey) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.offGen[key]
}

// settled reports whether every observed off-generation for key has been written to the row (a Pause or an Arm). A
// key with no generation history is settled (0 == 0).
func (s *scheduler) settled(key db.ExtensionScheduleKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.offGen[key] == s.settledGen[key]
}

// pauseObserved records that key has stopped being runnable or changed identity: it bumps offGen under s.mu, writes
// the pause to the store (first-pause-wins), and on success advances settledGen to the new generation. A write
// failure leaves offGen ahead of settledGen so the key stays unclaimable (bound/settled) and the next reconcile
// forces the pause or a re-arm. Callers hold opMu; s.mu is never held across the store call.
func (s *scheduler) pauseObserved(ctx context.Context, store scheduleStore, key db.ExtensionScheduleKey, now time.Time) {
	s.mu.Lock()
	s.offGen[key]++
	gen := s.offGen[key]
	s.mu.Unlock()
	if err := store.PauseExtensionSchedule(ctx, key, now); err != nil {
		// I7: ids only, never row contents or the registry payload.
		s.h.logf("extension schedules: pause %s/%s: %v", key.Extension, key.Contribution, err)
		return
	}
	s.mu.Lock()
	if gen > s.settledGen[key] {
		s.settledGen[key] = gen
	}
	s.mu.Unlock()
}

// armBound writes the Arm (upsert that clears the pause and re-arms next_due from now) for a wanted job, but only
// while the job's captured epoch is even and the exact registry slot has not moved since the walk (SettingsMoved
// rejects an odd in-flight epoch, a completed mutation including off→on, a rename or an uninstall). On success it
// settles the key's current off-generation: Arm is the durable re-arm-from-now write. It returns false when the arm
// must be skipped because the binding is stale or the write failed; the caller then does not publish the job.
func (s *scheduler) armBound(ctx context.Context, store scheduleStore, key db.ExtensionScheduleKey, job scheduleJob,
	now time.Time, loc *time.Location) bool {
	ps := s.h.extensions
	if ps == nil || ps.reg == nil || job.epoch&1 != 0 || ps.reg.SettingsMoved(job.ext, job.epoch) {
		return false
	}
	row := db.ExtensionScheduleRow{
		ExtensionScheduleKey: key,
		InstalledAt:          job.installedAt,
		Trigger:              job.trigger.canonical(),
		NextDue:              job.trigger.first(now, loc),
	}
	if err := store.ArmExtensionSchedule(ctx, row); err != nil {
		s.h.logf("extension schedules: arm %s/%s: %v", key.Extension, key.Contribution, err)
		return false
	}
	gen := s.offGenOf(key)
	s.mu.Lock()
	if gen > s.settledGen[key] {
		s.settledGen[key] = gen
	}
	s.mu.Unlock()
	return true
}

// settleOff is the registry Change hook's synchronous pause pass (F2/I4). It builds the wanted view outside opMu,
// then under opMu pauses every row that is no longer wanted or whose trigger/installed identity differs from the
// wanted job. This makes the off state durable BEFORE the mutating registry call returns, so a coalesced off→on
// pair between reconcile and runDue cannot leave a due unpaused row: the off transition paused it and the on
// transition does not un-pause without a reconcile Arm from now. If the row list fails, it bumps offGen for the
// scheduler's known jobs that are no longer wanted or changed identity so the runner refuses them and the next
// reconcile forces the write.
//
// The pause decision is deliberately unconditional for every off/identity-changed key rather than skipping rows
// whose pre-lock snapshot already shows PausedAt set: the row list is read before opMu, while a reconcile Arm holds
// opMu across its write and can clear paused_at in that window. Consuming the stale "already paused" flag let a
// racing disable hook skip its Pause after the Arm won, returning from SetEnabled(false) with the row unpaused and
// allowing a later enable to reuse an overdue next_due (#13402 round blocking finding 1). Pause is idempotent and
// first-pause-wins in the store, and the pause write here is ordered after that Arm by opMu, so it re-pauses the
// post-Arm row. For an extension whose setup readiness is unknown the pass still uses the manifest identity: it
// pauses a row proven absent or identity-changed (the off→on pair inside the outage must leave durable evidence)
// and leaves a declared, identity-matching row untouched (#23098 round-2 blocking finding).
func (s *scheduler) settleOff(ctx context.Context) {
	wanted, declared, unknownExts := s.wantedJobs(ctx)
	store := s.storeFor(s.h)
	if store == nil {
		return
	}
	rows, err := store.ExtensionSchedules(ctx, "")
	if err != nil {
		s.h.logf("extension schedules: change settle list rows: %v", err)
		s.mu.Lock()
		for key, job := range s.jobs {
			w, ok := wanted[key]
			if !ok || w.trigger.canonical() != job.trigger.canonical() || !w.installedAt.Equal(job.installedAt) {
				s.offGen[key]++
			}
		}
		s.mu.Unlock()
		return
	}
	s.opMu.Lock()
	defer s.opMu.Unlock()
	now := s.now()
	for _, row := range rows {
		key := row.ExtensionScheduleKey
		if w, ok := wanted[key]; ok && row.Trigger == w.trigger.canonical() && row.InstalledAt.Equal(w.installedAt) {
			// Definitively ready and the stored identity matches the wanted job: the stable on state.
			continue
		}
		if _, unknown := unknownExts[key.Extension]; unknown {
			// Setup readiness is unknown, but the effective manifest identity is authoritative. Pause only a row
			// proven absent or identity-changed; an unchanged declared job is left for the next reconcile.
			if scheduleRowProvenOff(row, declared) {
				s.pauseObserved(ctx, store, key, now)
			}
			continue
		}
		s.pauseObserved(ctx, store, key, now)
	}
}

// scheduleRegistryChanged is the scheduler's only entry from the extension registry Change hook (installed, upgraded,
// removed, renamed, enabled/disabled or contribution switch). It runs as the FIRST statement of extensions.changed,
// before applyRuntime stops or restarts the program, so the off generation and the durable pause are recorded before
// the owner's mutating request returns. It performs the uninstall/rename row deletes (opMu-serialized), runs the
// synchronous settle pass once the first reconcile has published (or Run has started), and finally kicks the wake-only
// loop. Changes before the first reconcile are settled by that reconcile.
func (h *Manager) scheduleRegistryChanged(ctx context.Context, c extension.Change) {
	s := h.schedules
	if s == nil {
		return
	}
	ctx = db.Background(ctx)
	ps := h.extensions
	var reg *extension.Registry
	if ps != nil {
		ps.mu.Lock()
		reg = ps.reg
		ps.mu.Unlock()
	}
	// Uninstall (the id is gone from the registry) deletes the host bookkeeping rows; a rename moves the public id,
	// so the old id's rows go with it. The delete takes opMu like reconcile's arm/pause phase.
	if c.Kind == "removed" && reg != nil && reg.Get(c.ID) == nil {
		h.deleteExtensionSchedules(ctx, c.ID)
	}
	if c.Old != nil && c.Old.Record.ID != c.ID {
		h.deleteExtensionSchedules(ctx, c.Old.Record.ID)
	}
	startedClosed := false
	select {
	case <-h.started:
		startedClosed = true
	default:
	}
	if s.reconciled.Load() || startedClosed {
		s.settleOff(ctx)
	}
	h.schedulesChanged()
}

// scheduleTriggerFromItem builds the parsed trigger for one manifest item. Exactly one timing is present by
// validation; an interval keeps its minutes, a cron expression is parsed with the same minimum gap as the manifest
// validation and the assistant's Scheduled tasks.
func scheduleTriggerFromItem(item wire.ScheduleItem) (scheduleTrigger, error) {
	trig := scheduleTrigger{durable: item.Durable}
	if item.EveryMinutes > 0 {
		trig.every = item.EveryMinutes
		return trig, nil
	}
	rule, err := cronrule.Parse(item.Cron, extension.ScheduleMinMinutes)
	if err != nil {
		return scheduleTrigger{}, err
	}
	trig.cron = rule
	trig.isCron = true
	return trig, nil
}
