package handover

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhost"
)

// The default limit of each stage. A queued handover waits at most FreezeLimit for the one in flight.
const (
	FreezeLimit   = 3 * time.Second
	SnapshotLimit = 3 * time.Second
	SpawnLimit    = 30 * time.Second
	VerifyLimit   = 60 * time.Second
	RollbackLimit = 60 * time.Second
)

// The failures a handover can end in; each error wraps one (and a snapshot read's, from store.go).
var (
	// ErrBusy: another handover held the freeze for longer than the freeze limit.
	ErrBusy = errors.New("handover: another handover holds the freeze")
	// ErrFreeze: the locker did not freeze admission within the limit.
	ErrFreeze = errors.New("handover: admission did not freeze")
	// ErrGeneration: the snapshot is not the generation expected, or not the one after the last committed.
	ErrGeneration = errors.New("handover: snapshot generation out of order")
	// ErrVerify: the sessions after do not match the sessions before.
	ErrVerify = errors.New("handover: sessions before and after do not match")
	// ErrRolledBack: a stage failed and the handover was rolled back; the report says how far the rollback got.
	ErrRolledBack = errors.New("handover: rolled back")
)

// Spawner starts the next node and, when a handover fails, restores the old one. On Unix Spawn execs the new binary
// in place; on Windows it exits for the supervisor to start it. Either way the new node reattaches with Resume.
type Spawner interface {
	// Spawn starts the next node, which takes the sessions from snap.
	Spawn(ctx context.Context, snap sessionhost.Snapshot) error
	// Rollback restores the old node after a failed stage, with the report so far for deploy_error. snap is the
	// snapshot the old node takes the sessions back from; its Generation is 0 when the failure came before it was
	// written, and the sessions were then taken back from their cursors directly.
	Rollback(ctx context.Context, snap sessionhost.Snapshot, report sessionhost.Report) error
}

// Locker is the node's admission: during a handover new launches, host control calls and session input are queued,
// never refused, and running turns carry on. Nothing waits for a session to go idle.
type Locker interface {
	// Freeze starts queueing. It returns once nothing new reaches a host, or with ctx's error.
	Freeze(ctx context.Context) error
	// Thaw releases the queue. It is called after every Freeze, whether it succeeded or not, and must be idempotent.
	Thaw()
}

// VerifyFunc is a last check of a reattached generation before it commits (the hub's confirmation, or a fault
// injected in a drill); an error rolls the handover back. A rollback does not run it again.
type VerifyFunc func(ctx context.Context, report sessionhost.Report) error

// Option configures a Coordinator.
type Option func(*Coordinator)

// WithVerify adds the last check before a commit.
func WithVerify(f VerifyFunc) Option { return func(c *Coordinator) { c.verify = f } }

// WithClock replaces the clock that dates snapshots.
func WithClock(now func() time.Time) Option { return func(c *Coordinator) { c.now = now } }

// WithInstance names the node instance that writes snapshots (their from_instance).
func WithInstance(name string) Option { return func(c *Coordinator) { c.from = name } }

// WithLimit replaces one stage's time limit; a limit that is not positive is ignored.
func WithLimit(stage sessionhost.Stage, d time.Duration) Option {
	return func(c *Coordinator) {
		if d > 0 {
			c.limits[stage] = d
		}
	}
}

// Coordinator is the hot-handover state machine:
//
//	Idle → Freeze → Snapshot (generation N+1) → Spawn → Reattach & Verify → Commit → Idle
//	                     any failure ──────────────────────────────────────→ Rollback
//
// It never waits for a session to go idle and never skips one by runtime or platform. A handover commits only when
// every entry of the snapshot was reattached with its process unchanged or finished with exit evidence (before ==
// reattached + finished), the identifiers before and after are the same set, the digest the snapshot carries is the
// digest of its content and the generation is exactly one above the last committed. One handover runs at a time; a
// second waits for the freeze limit and is then refused. The zero Coordinator is not ready; New makes one.
type Coordinator struct {
	store   Store
	hosts   map[sessionhost.Kind]sessionhost.Host
	order   []sessionhost.Kind
	spawner Spawner
	locker  Locker
	verify  VerifyFunc
	now     func() time.Time
	from    string
	limits  map[sessionhost.Stage]time.Duration
	turn    chan struct{}

	mu    sync.Mutex
	stage sessionhost.Stage
}

// New is a coordinator over the hosts, at most one of each kind, keeping its snapshots in store.
func New(store Store, hosts []sessionhost.Host, spawner Spawner, locker Locker, opts ...Option) (*Coordinator, error) {
	if spawner == nil || locker == nil {
		return nil, errors.New("handover: a coordinator needs a spawner and a locker")
	}
	c := &Coordinator{
		store:   store,
		hosts:   map[sessionhost.Kind]sessionhost.Host{},
		spawner: spawner,
		locker:  locker,
		now:     time.Now,
		limits: map[sessionhost.Stage]time.Duration{
			sessionhost.StageFreeze:   FreezeLimit,
			sessionhost.StageSnapshot: SnapshotLimit,
			sessionhost.StageSpawn:    SpawnLimit,
			sessionhost.StageVerify:   VerifyLimit,
			sessionhost.StageRollback: RollbackLimit,
		},
		turn:  make(chan struct{}, 1),
		stage: sessionhost.StageIdle,
	}
	for _, h := range hosts {
		if h == nil {
			return nil, errors.New("handover: a host is nil")
		}
		k := h.Kind()
		if !k.Valid() {
			return nil, fmt.Errorf("handover: host kind %q is unknown", k)
		}
		if _, dup := c.hosts[k]; dup {
			return nil, fmt.Errorf("handover: two %s hosts", k)
		}
		c.hosts[k] = h
		c.order = append(c.order, k)
	}
	for _, o := range opts {
		o(c)
	}
	return c, nil
}

// Stage is the stage the coordinator is in.
func (c *Coordinator) Stage() sessionhost.Stage {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stage
}

func (c *Coordinator) setStage(s sessionhost.Stage) {
	c.mu.Lock()
	c.stage = s
	c.mu.Unlock()
}

// Run hands every session over: it freezes admission, detaches every session and writes the next generation's
// snapshot, spawns the next node, reattaches every session from the snapshot and verifies none was lost, then
// commits. Any failure rolls back: the spawner restores the old node, which takes every session back from the same
// snapshot. The report is complete whatever the outcome; the sessions held at the end come back attached, also
// after a rollback. A handover that did not commit returns an error wrapping ErrBusy, ErrFreeze or ErrRolledBack.
func (c *Coordinator) Run(ctx context.Context, update sessionhost.UpdateID) (sessionhost.Report, []sessionhost.Attached, error) {
	report := sessionhost.Report{Update: update}
	if err := c.acquire(ctx); err != nil {
		return refused(report, sessionhost.StageFreeze, err), nil, err
	}
	defer c.release()

	c.setStage(sessionhost.StageFreeze)
	fctx, cancel := context.WithTimeout(ctx, c.limits[sessionhost.StageFreeze])
	err := c.locker.Freeze(fctx)
	cancel()
	if err != nil {
		c.locker.Thaw()
		err = fmt.Errorf("%w: %w", ErrFreeze, err)
		return refused(report, sessionhost.StageFreeze, err), nil, err
	}
	defer c.locker.Thaw()

	c.setStage(sessionhost.StageSnapshot)
	snap, detached, err := c.snapshot(ctx, update)
	if err != nil {
		return c.undoSnapshot(ctx, report, detached, err)
	}
	report.Generation = snap.Generation
	report.DigestBefore = snap.Digest
	report.Before = len(snap.Entries) + len(snap.Companions)

	c.setStage(sessionhost.StageSpawn)
	sctx, cancel := context.WithTimeout(ctx, c.limits[sessionhost.StageSpawn])
	err = c.spawner.Spawn(sctx, snap)
	cancel()
	if err != nil {
		return c.rollback(ctx, report, snap, sessionhost.StageSpawn, fmt.Errorf("spawn: %w", err))
	}

	c.setStage(sessionhost.StageVerify)
	report, attached, stage, err := c.reattach(ctx, report, snap.Generation, true)
	if err != nil {
		return c.rollback(ctx, report, snap, stage, err)
	}
	report.Outcome = sessionhost.OutcomeCommitted
	return report, attached, nil
}

// Resume is the next node's half of a handover: it reattaches every session from the current snapshot, which must
// be generation expected, verifies none was lost and commits. When that fails it lets go of what it attached and
// hands the snapshot to the spawner's Rollback, which restores the old node; that node then calls TakeBack.
func (c *Coordinator) Resume(ctx context.Context, expected uint64) (sessionhost.Report, []sessionhost.Attached, error) {
	var report sessionhost.Report
	if err := c.acquire(ctx); err != nil {
		return refused(report, sessionhost.StageVerify, err), nil, err
	}
	defer c.release()

	c.setStage(sessionhost.StageVerify)
	report, attached, stage, err := c.reattach(ctx, report, expected, true)
	if err == nil {
		report.Outcome = sessionhost.OutcomeCommitted
		return report, attached, nil
	}
	report.FailedStage = stage
	report.Cause = err.Error()
	report.Outcome = sessionhost.OutcomeRolledBack
	c.setStage(sessionhost.StageRollback)
	snap, _, rerr := c.store.currentRaw()
	if rerr != nil {
		snap = sessionhost.Snapshot{Update: report.Update}
	}
	rctx, cancel := context.WithTimeout(ctx, c.limits[sessionhost.StageRollback])
	defer cancel()
	if herr := c.spawner.Rollback(rctx, snap, report); herr != nil {
		report.Outcome = sessionhost.OutcomeRollbackFailed
		report.RollbackCause = "rollback hook: " + herr.Error()
	}
	return report, nil, fmt.Errorf("%w at %s: %w", ErrRolledBack, stage, err)
}

// TakeBack is the old node's half of a rollback: it reattaches every session from the current snapshot, generation
// expected, under the same checks as Resume, without the VerifyFunc, and records the generation. A failure is final:
// the report names what could not be taken back.
func (c *Coordinator) TakeBack(ctx context.Context, expected uint64) (sessionhost.Report, []sessionhost.Attached, error) {
	var report sessionhost.Report
	if err := c.acquire(ctx); err != nil {
		return refused(report, sessionhost.StageRollback, err), nil, err
	}
	defer c.release()

	c.setStage(sessionhost.StageRollback)
	report, attached, _, err := c.reattach(ctx, report, expected, false)
	if err != nil {
		report.FailedStage = sessionhost.StageRollback
		report.Outcome = sessionhost.OutcomeRollbackFailed
		report.RollbackCause = err.Error()
		return report, nil, fmt.Errorf("%w: %w", ErrRolledBack, err)
	}
	report.Outcome = sessionhost.OutcomeRolledBack
	return report, attached, nil
}

// acquire takes the one handover turn, waiting at most the freeze limit for the handover in flight.
func (c *Coordinator) acquire(ctx context.Context) error {
	timer := time.NewTimer(c.limits[sessionhost.StageFreeze])
	defer timer.Stop()
	select {
	case c.turn <- struct{}{}:
		return nil
	case <-timer.C:
		return fmt.Errorf("%w for over %s", ErrBusy, c.limits[sessionhost.StageFreeze])
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrBusy, ctx.Err())
	}
}

func (c *Coordinator) release() {
	c.setStage(sessionhost.StageIdle)
	<-c.turn
}

// detachedEntry is a session the snapshot stage let go of, and where its client stood.
type detachedEntry struct {
	host   sessionhost.Host
	entry  sessionhost.Hosted
	cursor sessionhost.Cursor
}

// snapshot detaches every session of every host and writes them as the generation after the last committed.
func (c *Coordinator) snapshot(ctx context.Context, update sessionhost.UpdateID) (sessionhost.Snapshot, []detachedEntry, error) {
	sctx, cancel := context.WithTimeout(ctx, c.limits[sessionhost.StageSnapshot])
	defer cancel()
	committed, err := c.store.Committed()
	if err != nil {
		return sessionhost.Snapshot{}, nil, err
	}
	var entries, companions []sessionhost.Hosted
	var detached []detachedEntry
	for _, k := range c.order {
		host := c.hosts[k]
		listed, err := host.List(sctx)
		if err != nil {
			return sessionhost.Snapshot{}, detached, fmt.Errorf("list the %s host: %w", k, err)
		}
		for _, h := range listed {
			cur, err := host.Detach(h.Ref())
			if err != nil {
				return sessionhost.Snapshot{}, detached, fmt.Errorf("detach %s: %w", h.Conv, err)
			}
			h.OutSeq, h.InSeq = cur.OutSeq, cur.InSeq
			detached = append(detached, detachedEntry{host: host, entry: h, cursor: cur})
			if h.Companion {
				companions = append(companions, h)
			} else {
				entries = append(entries, h)
			}
		}
		if err := sctx.Err(); err != nil {
			return sessionhost.Snapshot{}, detached, fmt.Errorf("snapshot: %w", err)
		}
	}
	snap, err := c.store.Write(sessionhost.Snapshot{
		Update:       update,
		Generation:   committed + 1,
		FromInstance: c.from,
		CreatedAt:    c.now(),
		Entries:      entries,
		Companions:   companions,
	})
	if err != nil {
		return sessionhost.Snapshot{}, detached, err
	}
	return snap, detached, nil
}

// undoSnapshot rolls back a snapshot stage that failed before its snapshot was written: the old node attaches the
// sessions it already let go of again, from their cursors.
func (c *Coordinator) undoSnapshot(ctx context.Context, report sessionhost.Report, detached []detachedEntry, cause error) (sessionhost.Report, []sessionhost.Attached, error) {
	c.setStage(sessionhost.StageRollback)
	report.FailedStage = sessionhost.StageSnapshot
	report.Cause = cause.Error()
	rctx, cancel := context.WithTimeout(ctx, c.limits[sessionhost.StageRollback])
	defer cancel()
	var attached []sessionhost.Attached
	var failures []string
	for _, d := range detached {
		s, err := d.host.Attach(rctx, d.entry.Ref(), d.cursor)
		if err != nil {
			report.Missing = append(report.Missing, d.entry.Conv)
			failures = append(failures, fmt.Sprintf("reattach %s: %v", d.entry.Conv, err))
			continue
		}
		attached = append(attached, sessionhost.Attached{Entry: d.entry, Stream: s})
	}
	report.Before = len(detached)
	report.Reattached = len(attached)
	if err := c.spawner.Rollback(rctx, sessionhost.Snapshot{Update: report.Update}, report); err != nil {
		failures = append(failures, "rollback hook: "+err.Error())
	}
	report.Outcome = sessionhost.OutcomeRolledBack
	if len(failures) > 0 {
		report.Outcome = sessionhost.OutcomeRollbackFailed
		report.RollbackCause = strings.Join(failures, "; ")
	}
	return report, attached, fmt.Errorf("%w at %s: %w", ErrRolledBack, sessionhost.StageSnapshot, cause)
}

// rollback rolls back a handover whose snapshot was written: the spawner restores the old node, which takes every
// session back from the same snapshot. The report keeps the failed attempt's counts and lists; for a failure before
// the reattach, the rollback's.
func (c *Coordinator) rollback(ctx context.Context, report sessionhost.Report, snap sessionhost.Snapshot, stage sessionhost.Stage, cause error) (sessionhost.Report, []sessionhost.Attached, error) {
	c.setStage(sessionhost.StageRollback)
	report.FailedStage = stage
	report.Cause = cause.Error()
	rctx, cancel := context.WithTimeout(ctx, c.limits[sessionhost.StageRollback])
	defer cancel()
	var failures []string
	if err := c.spawner.Rollback(rctx, snap, report); err != nil {
		failures = append(failures, "rollback hook: "+err.Error())
	}
	back, attached, _, err := c.reattach(rctx, sessionhost.Report{Update: report.Update}, snap.Generation, false)
	if err != nil {
		failures = append(failures, "take back: "+err.Error())
	}
	if stage == sessionhost.StageSpawn {
		report.Reattached, report.Finished = back.Reattached, back.Finished
		report.Missing, report.Unexpected = back.Missing, back.Unexpected
		report.DigestAfter = back.DigestAfter
	}
	report.Outcome = sessionhost.OutcomeRolledBack
	if len(failures) > 0 {
		report.Outcome = sessionhost.OutcomeRollbackFailed
		report.RollbackCause = strings.Join(failures, "; ")
	}
	return report, attached, fmt.Errorf("%w at %s: %w", ErrRolledBack, stage, cause)
}

// entryKey tells a session from a companion of the same name.
type entryKey struct {
	conv      sessionhost.ConvID
	companion bool
}

func keyOf(h sessionhost.Hosted) entryKey { return entryKey{conv: h.Conv, companion: h.Companion} }

// reattach is Reattach & Verify and then Commit: it reads the current snapshot, checks its generation and digest,
// probes and attaches every entry, checks that the hosts hold nothing the snapshot does not list and that every
// entry is accounted for, runs the VerifyFunc when hook is set, and records the generation. On any failure it lets
// go of what it attached. It returns the stage that failed.
func (c *Coordinator) reattach(ctx context.Context, report sessionhost.Report, expected uint64, hook bool) (sessionhost.Report, []sessionhost.Attached, sessionhost.Stage, error) {
	vctx, cancel := context.WithTimeout(ctx, c.limits[sessionhost.StageVerify])
	defer cancel()
	snap, after, err := c.store.currentRaw()
	if err != nil {
		return report, nil, sessionhost.StageVerify, fmt.Errorf("read the snapshot: %w", err)
	}
	report.Update = snap.Update
	report.Generation = snap.Generation
	report.DigestBefore = snap.Digest
	report.DigestAfter = after
	report.Before = len(snap.Entries) + len(snap.Companions)
	report.Reattached, report.Finished = 0, 0
	report.Missing, report.Unexpected = nil, nil
	committed, err := c.store.Committed()
	if err != nil {
		return report, nil, sessionhost.StageVerify, err
	}
	if snap.Generation != expected || snap.Generation != committed+1 {
		return report, nil, sessionhost.StageVerify, fmt.Errorf("%w: the snapshot is generation %d, expected %d, last committed %d",
			ErrGeneration, snap.Generation, expected, committed)
	}
	if after != snap.Digest {
		return report, nil, sessionhost.StageVerify, fmt.Errorf("%w: it carries %s, its content is %s", ErrDigest, snap.Digest, after)
	}

	before := map[entryKey]bool{}
	accounted := map[entryKey]bool{}
	var attached []sessionhost.Attached
	var problems []string
	for _, h := range append(append([]sessionhost.Hosted{}, snap.Entries...), snap.Companions...) {
		before[keyOf(h)] = true
		stream, finished, err := c.reattachOne(vctx, h)
		switch {
		case err != nil:
			report.Missing = append(report.Missing, h.Conv)
			problems = append(problems, fmt.Sprintf("%s: %v", h.Conv, err))
		case finished:
			report.Finished++
			accounted[keyOf(h)] = true
		default:
			report.Reattached++
			accounted[keyOf(h)] = true
			attached = append(attached, sessionhost.Attached{Entry: h, Stream: stream})
		}
	}
	for _, k := range c.order {
		listed, err := c.hosts[k].List(vctx)
		if err != nil {
			c.letGo(attached)
			return report, nil, sessionhost.StageVerify, fmt.Errorf("list the %s host: %w", k, err)
		}
		for _, h := range listed {
			if !before[keyOf(h)] {
				report.Unexpected = append(report.Unexpected, h.Conv)
				problems = append(problems, fmt.Sprintf("%s: held by the %s host but not in the snapshot", h.Conv, k))
			}
		}
	}
	if len(problems) > 0 || len(accounted) != len(before) || report.Before != report.Reattached+report.Finished {
		c.letGo(attached)
		return report, nil, sessionhost.StageVerify, fmt.Errorf("%w: before %d, reattached %d, finished %d: %s",
			ErrVerify, report.Before, report.Reattached, report.Finished, strings.Join(problems, "; "))
	}
	if hook && c.verify != nil {
		if err := c.verify(vctx, report); err != nil {
			c.letGo(attached)
			return report, nil, sessionhost.StageVerify, fmt.Errorf("verify hook: %w", err)
		}
	}
	if hook {
		c.setStage(sessionhost.StageCommit)
	}
	if err := c.store.Commit(snap.Generation); err != nil {
		c.letGo(attached)
		return report, nil, sessionhost.StageCommit, err
	}
	return report, attached, sessionhost.StageCommit, nil
}

// reattachOne probes one entry and attaches it from its cursor. finished is a child that exited with evidence; a
// child the host cannot account for, or a different process under the same session, is an error.
func (c *Coordinator) reattachOne(ctx context.Context, h sessionhost.Hosted) (sessionhost.Stream, bool, error) {
	host := c.hosts[h.HostImpl.Kind()]
	if host == nil {
		return nil, false, fmt.Errorf("no host for %q", h.HostImpl)
	}
	health, err := host.Probe(ctx, h.Ref())
	if err != nil {
		return nil, false, fmt.Errorf("probe: %w", err)
	}
	if health.Exited {
		return nil, true, nil
	}
	if !health.Alive {
		return nil, false, errors.New("neither running nor exited with evidence")
	}
	if h.ChildPID != 0 && (health.ChildPID != h.ChildPID || health.ChildStart != h.ChildStart) {
		return nil, false, fmt.Errorf("child is pid %d started %q, the snapshot has pid %d started %q",
			health.ChildPID, health.ChildStart, h.ChildPID, h.ChildStart)
	}
	stream, err := host.Attach(ctx, h.Ref(), h.Cursor())
	if err != nil {
		return nil, false, fmt.Errorf("attach: %w", err)
	}
	return stream, false, nil
}

// letGo closes what a failed reattach attached and detaches it again, leaving the sessions running for the node that
// takes them next.
func (c *Coordinator) letGo(attached []sessionhost.Attached) {
	for _, a := range attached {
		_ = a.Stream.Close()
		if host := c.hosts[a.Entry.HostImpl.Kind()]; host != nil {
			_, _ = host.Detach(a.Entry.Ref())
		}
	}
}

func refused(r sessionhost.Report, stage sessionhost.Stage, err error) sessionhost.Report {
	r.Outcome = sessionhost.OutcomeRefused
	r.FailedStage = stage
	r.Cause = err.Error()
	return r
}
