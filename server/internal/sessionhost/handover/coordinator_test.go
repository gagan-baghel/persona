package handover_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

func TestRunCommitsWhenEverySessionIsReattached(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()

	report, attached, err := r.c.Run(ctx, "update-1")
	if err != nil {
		t.Fatalf("Run: %v (%+v)", err, report)
	}
	if !report.Committed() || report.Generation != 1 || report.Update != "update-1" {
		t.Fatalf("report = %+v, want generation 1 of update-1 committed", report)
	}
	if report.Before != 4 || report.Reattached != 4 || report.Finished != 0 {
		t.Errorf("before %d reattached %d finished %d, want 4 4 0", report.Before, report.Reattached, report.Finished)
	}
	if report.DigestBefore == "" || report.DigestBefore != report.DigestAfter {
		t.Errorf("digests %q and %q, want the same", report.DigestBefore, report.DigestAfter)
	}
	if len(report.Missing)+len(report.Unexpected) != 0 || report.FailedStage != "" || report.Cause != "" {
		t.Errorf("a committed report carries a failure: %+v", report)
	}
	if got := convs(attached); !slices.Equal(got, everyone) {
		t.Errorf("attached %v, want %v", got, everyone)
	}
	if spawned, rolledBack := r.spawner.counts(); spawned != 1 || rolledBack != 0 {
		t.Errorf("spawned %d rolled back %d, want 1 0", spawned, rolledBack)
	}
	if freezes, thaws := r.locker.counts(); freezes != 1 || thaws != 1 {
		t.Errorf("froze %d thawed %d, want 1 1", freezes, thaws)
	}
	if got := r.c.Stage(); got != sessionhost.StageIdle {
		t.Errorf("stage after the handover = %q, want idle", got)
	}
	snap, err := r.store.Current()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Entries) != 3 || len(snap.Companions) != 1 || snap.Companions[0].Conv != "agy-companion" ||
		snap.FromInstance != "node-old" || !snap.CreatedAt.Equal(clock) {
		t.Errorf("snapshot = %+v", snap)
	}

	report, _, err = r.c.Run(ctx, "update-2")
	if err != nil || report.Generation != 2 || !report.Committed() {
		t.Fatalf("second Run = %+v, %v; want generation 2 committed", report, err)
	}
	if got := committed(t, r.store); got != 2 {
		t.Errorf("committed generation %d, want 2", got)
	}
	names := dirNames(t, r.dir)
	if !slices.Equal(names, []string{"committed", "current", "gen-2.json"}) {
		t.Errorf("handover directory holds %v, want only the current generation", names)
	}
}

func TestRunCountsASessionThatFinishedDuringTheHandover(t *testing.T) {
	r := newRig(t)
	r.spawner.spawn = func(context.Context, sessionhost.Snapshot) error {
		r.stdio.exit("conv-b")
		return nil
	}
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if err != nil {
		t.Fatalf("Run: %v (%+v)", err, report)
	}
	if report.Before != 4 || report.Reattached != 3 || report.Finished != 1 || !report.Committed() {
		t.Errorf("report = %+v, want before 4 = reattached 3 + finished 1, committed", report)
	}
	if got := convs(attached); slices.Contains(got, "conv-b") || len(got) != 3 {
		t.Errorf("attached %v, want the three still running", got)
	}
}

func TestRunRollsBackWhenAnAttachFails(t *testing.T) {
	r := newRig(t)
	r.stdio.failAttach("conv-a", 1) // the next node cannot attach it; the old one can
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if !errors.Is(err, handover.ErrRolledBack) || !errors.Is(err, handover.ErrVerify) {
		t.Fatalf("Run error = %v, want a rollback after a failed verify", err)
	}
	if report.Outcome != sessionhost.OutcomeRolledBack || report.FailedStage != sessionhost.StageVerify ||
		report.RollbackCause != "" {
		t.Errorf("report = %+v, want rolled back from verify", report)
	}
	if !slices.Equal(report.Missing, []sessionhost.ConvID{"conv-a"}) || report.Reattached != 3 {
		t.Errorf("missing %v reattached %d, want conv-a missing and three reattached", report.Missing, report.Reattached)
	}
	if !strings.Contains(report.Cause, "conv-a") {
		t.Errorf("cause %q does not name conv-a", report.Cause)
	}
	if got := convs(attached); !slices.Equal(got, everyone) {
		t.Errorf("the old node holds %v after the rollback, want %v", got, everyone)
	}
	if _, rolledBack := r.spawner.counts(); rolledBack != 1 {
		t.Errorf("rollback hook ran %d times, want 1", rolledBack)
	}
	if got := committed(t, r.store); got != 1 {
		t.Errorf("committed generation %d, want 1: the old node took the sessions back from it", got)
	}
}

func TestRunReportsARollbackThatCannotTakeASessionBack(t *testing.T) {
	for name, lose := range map[string]func(*rig){
		"vanished": func(r *rig) { r.stdio.vanish("conv-a") },
		"replaced": func(r *rig) { r.stdio.replace("conv-a") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.spawner.spawn = func(context.Context, sessionhost.Snapshot) error {
				lose(r)
				return nil
			}
			report, attached, err := r.c.Run(context.Background(), "update-1")
			if !errors.Is(err, handover.ErrRolledBack) || !errors.Is(err, handover.ErrVerify) {
				t.Fatalf("Run error = %v, want a rollback after a failed verify", err)
			}
			if report.Outcome != sessionhost.OutcomeRollbackFailed || report.FailedStage != sessionhost.StageVerify {
				t.Errorf("report = %+v, want a failed rollback from verify", report)
			}
			if !slices.Equal(report.Missing, []sessionhost.ConvID{"conv-a"}) || report.Before != 4 ||
				report.Reattached+report.Finished == report.Before {
				t.Errorf("report = %+v, want conv-a missing", report)
			}
			if !strings.Contains(report.RollbackCause, "conv-a") {
				t.Errorf("rollback cause %q does not name conv-a", report.RollbackCause)
			}
			if attached != nil {
				t.Errorf("a failed rollback hands back %v", convs(attached))
			}
			if got := committed(t, r.store); got != 0 {
				t.Errorf("committed generation %d, want none", got)
			}
		})
	}
}

func TestRunRollsBackOnASessionTheSnapshotDoesNotList(t *testing.T) {
	r := newRig(t)
	r.spawner.spawn = func(ctx context.Context, _ sessionhost.Snapshot) error {
		_, err := r.stdio.Launch(ctx, sessionhost.LaunchSpec{Conv: "conv-stray", Runtime: "codex"})
		return err
	}
	r.spawner.rollback = func(ctx context.Context, _ sessionhost.Snapshot) error {
		return r.stdio.Release(ctx, sessionhost.Ref{Conv: "conv-stray", Impl: sessionhost.ImplNodeRunner}, "rollback")
	}
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if !errors.Is(err, handover.ErrRolledBack) || !errors.Is(err, handover.ErrVerify) {
		t.Fatalf("Run error = %v, want a rollback after a failed verify", err)
	}
	if !slices.Equal(report.Unexpected, []sessionhost.ConvID{"conv-stray"}) || len(report.Missing) != 0 {
		t.Errorf("unexpected %v missing %v, want conv-stray unexpected", report.Unexpected, report.Missing)
	}
	if report.Outcome != sessionhost.OutcomeRolledBack {
		t.Errorf("outcome %q (%s), want rolled back", report.Outcome, report.RollbackCause)
	}
	if got := convs(attached); !slices.Equal(got, everyone) {
		t.Errorf("the old node holds %v, want %v", got, everyone)
	}
}

func TestRunRollsBackWhenTheSnapshotDigestDoesNotMatch(t *testing.T) {
	r := newRig(t)
	path := filepath.Join(r.dir, "gen-1.json")
	var original []byte
	r.spawner.spawn = func(context.Context, sessionhost.Snapshot) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		original = data
		patched := bytes.Replace(data, []byte(`"runtime": "codex"`), []byte(`"runtime": "codex-patched"`), 1)
		if bytes.Equal(patched, data) {
			return errors.New("the snapshot has no codex session to patch")
		}
		return os.WriteFile(path, patched, 0o600)
	}
	r.spawner.rollback = func(context.Context, sessionhost.Snapshot) error {
		return os.WriteFile(path, original, 0o600) // the old node's copy
	}
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if !errors.Is(err, handover.ErrRolledBack) || !errors.Is(err, handover.ErrDigest) {
		t.Fatalf("Run error = %v, want a rollback after a digest mismatch", err)
	}
	if report.DigestBefore == "" || report.DigestAfter == "" || report.DigestBefore == report.DigestAfter {
		t.Errorf("digests %q and %q, want two different ones", report.DigestBefore, report.DigestAfter)
	}
	if report.FailedStage != sessionhost.StageVerify || report.Outcome != sessionhost.OutcomeRolledBack {
		t.Errorf("report = %+v, want rolled back from verify", report)
	}
	if got := convs(attached); !slices.Equal(got, everyone) {
		t.Errorf("the old node holds %v, want %v", got, everyone)
	}
}

func TestRunRollsBackWhenSpawnFails(t *testing.T) {
	r := newRig(t)
	r.spawner.spawn = func(context.Context, sessionhost.Snapshot) error { return errors.New("exec failed") }
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if !errors.Is(err, handover.ErrRolledBack) || !strings.Contains(err.Error(), "exec failed") {
		t.Fatalf("Run error = %v, want a rollback naming the spawn failure", err)
	}
	if report.FailedStage != sessionhost.StageSpawn || report.Outcome != sessionhost.OutcomeRolledBack ||
		report.Before != 4 || report.Reattached != 4 {
		t.Errorf("report = %+v, want every session taken back after the spawn failed", report)
	}
	if got := convs(attached); !slices.Equal(got, everyone) {
		t.Errorf("the old node holds %v, want %v", got, everyone)
	}
	if len(r.spawner.rollbacks) != 1 || r.spawner.snaps[0].Generation != 1 {
		t.Errorf("rollback hook got %d calls, want one with generation 1", len(r.spawner.rollbacks))
	}
	// The next handover, with the new node starting, is the generation after the one taken back.
	r.spawner.spawn = nil
	report, _, err = r.c.Run(context.Background(), "update-2")
	if err != nil || report.Generation != 2 || !report.Committed() {
		t.Errorf("next Run = %+v, %v; want generation 2 committed", report, err)
	}
}

func TestRunRollsBackWhenTheVerifyHookRefuses(t *testing.T) {
	calls := 0
	r := newRig(t, handover.WithVerify(func(_ context.Context, report sessionhost.Report) error {
		calls++
		if report.Before != 4 || report.Reattached != 4 {
			return fmt.Errorf("the hook saw %+v", report)
		}
		return errors.New("injected verify failure")
	}))
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if !errors.Is(err, handover.ErrRolledBack) || !strings.Contains(err.Error(), "injected verify failure") {
		t.Fatalf("Run error = %v, want the injected failure rolled back", err)
	}
	if report.Outcome != sessionhost.OutcomeRolledBack || report.FailedStage != sessionhost.StageVerify {
		t.Errorf("report = %+v, want rolled back from verify", report)
	}
	if calls != 1 {
		t.Errorf("verify hook ran %d times, want once: a rollback does not run it", calls)
	}
	if got := convs(attached); !slices.Equal(got, everyone) {
		t.Errorf("the old node holds %v, want %v", got, everyone)
	}
}

func TestRunUndoesASnapshotThatFailed(t *testing.T) {
	r := newRig(t)
	r.stdio.failDetach("conv-b", errors.New("detach refused"))
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if !errors.Is(err, handover.ErrRolledBack) || !strings.Contains(err.Error(), "detach refused") {
		t.Fatalf("Run error = %v, want a rollback naming the detach failure", err)
	}
	if report.FailedStage != sessionhost.StageSnapshot || report.Outcome != sessionhost.OutcomeRolledBack ||
		report.Before != 1 || report.Reattached != 1 {
		t.Errorf("report = %+v, want the one detached session taken back", report)
	}
	if got := convs(attached); !slices.Equal(got, []sessionhost.ConvID{"conv-a"}) {
		t.Errorf("taken back %v, want conv-a", got)
	}
	if spawned, rolledBack := r.spawner.counts(); spawned != 0 || rolledBack != 1 || r.spawner.snaps[0].Generation != 0 {
		t.Errorf("spawned %d rolled back %d, want 0 and 1 with no snapshot", spawned, rolledBack)
	}
	if gen, err := r.store.CurrentGeneration(); err != nil || gen != 0 || committed(t, r.store) != 0 {
		t.Errorf("current generation %d (%v), want none written", gen, err)
	}
}

// snapshotOf is a snapshot of what the rig's hosts hold now.
func snapshotOf(t *testing.T, r *rig, gen uint64) sessionhost.Snapshot {
	t.Helper()
	snap := sessionhost.Snapshot{Update: "update-x", Generation: gen}
	for _, h := range []*fakeHost{r.stdio, r.pty} {
		listed, err := h.List(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range listed {
			if e.Companion {
				snap.Companions = append(snap.Companions, e)
			} else {
				snap.Entries = append(snap.Entries, e)
			}
		}
	}
	return snap
}

func TestResumeRefusesAGenerationOutOfOrder(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.store.Write(snapshotOf(t, r, 3)); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []uint64{3, 2} { // skips a generation; not the one written
		report, _, err := r.c.Resume(ctx, expected)
		if !errors.Is(err, handover.ErrGeneration) || !errors.Is(err, handover.ErrRolledBack) {
			t.Errorf("Resume(%d) error = %v, want a refused generation", expected, err)
		}
		if report.Outcome != sessionhost.OutcomeRolledBack || report.Generation != 3 {
			t.Errorf("Resume(%d) report = %+v", expected, report)
		}
	}

	if _, err := r.store.Write(snapshotOf(t, r, 1)); err != nil {
		t.Fatal(err)
	}
	report, attached, err := r.c.Resume(ctx, 1)
	if err != nil || !report.Committed() || len(attached) != 4 {
		t.Fatalf("Resume(1) = %+v, %d attached, %v; want committed", report, len(attached), err)
	}

	// A generation already committed is never taken twice.
	if _, err := r.store.Write(snapshotOf(t, r, 1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.c.Resume(ctx, 1); !errors.Is(err, handover.ErrGeneration) {
		t.Errorf("Resume of a committed generation = %v, want refused", err)
	}
	if _, rolledBack := r.spawner.counts(); rolledBack != 3 {
		t.Errorf("rollback hook ran %d times, want once per refused Resume", rolledBack)
	}
	if got := committed(t, r.store); got != 1 {
		t.Errorf("committed generation %d, want 1", got)
	}
}

func TestTakeBackAfterTheNextNodeRolledBack(t *testing.T) {
	calls := 0
	r := newRig(t, handover.WithVerify(func(context.Context, sessionhost.Report) error {
		calls++
		return errors.New("the hub did not confirm")
	}))
	ctx := context.Background()
	if _, err := r.store.Write(snapshotOf(t, r, 1)); err != nil {
		t.Fatal(err)
	}
	report, attached, err := r.c.Resume(ctx, 1)
	if !errors.Is(err, handover.ErrRolledBack) || attached != nil || report.FailedStage != sessionhost.StageVerify {
		t.Fatalf("Resume = %+v, %v; want handed back for a rollback", report, err)
	}
	if got := committed(t, r.store); got != 0 {
		t.Fatalf("committed %d before the old node took the sessions back", got)
	}

	report, attached, err = r.c.TakeBack(ctx, 1)
	if err != nil || report.Outcome != sessionhost.OutcomeRolledBack || report.Reattached != 4 {
		t.Fatalf("TakeBack = %+v, %v; want every session taken back", report, err)
	}
	if got := convs(attached); !slices.Equal(got, everyone) {
		t.Errorf("the old node holds %v, want %v", got, everyone)
	}
	if calls != 1 {
		t.Errorf("verify hook ran %d times, want once", calls)
	}
	if got := committed(t, r.store); got != 1 {
		t.Errorf("committed %d, want 1", got)
	}
}

// blockFirstSpawn makes the first handover wait in its spawn stage until release is closed.
func blockFirstSpawn(r *rig) (started, release chan struct{}) {
	started, release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	r.spawner.spawn = func(context.Context, sessionhost.Snapshot) error {
		first := false
		once.Do(func() { first = true })
		if first {
			close(started)
			<-release
		}
		return nil
	}
	return started, release
}

type runResult struct {
	report sessionhost.Report
	err    error
}

func runAsync(r *rig, update sessionhost.UpdateID) chan runResult {
	done := make(chan runResult, 1)
	go func() {
		report, _, err := r.c.Run(context.Background(), update)
		done <- runResult{report: report, err: err}
	}()
	return done
}

func TestASecondHandoverWaitsForTheFirst(t *testing.T) {
	r := newRig(t, handover.WithLimit(sessionhost.StageFreeze, 5*time.Second))
	started, release := blockFirstSpawn(r)
	first := runAsync(r, "update-1")
	<-started
	if got := r.c.Stage(); got != sessionhost.StageSpawn {
		t.Errorf("stage while spawning = %q", got)
	}
	second := runAsync(r, "update-2")
	select {
	case early := <-second:
		t.Fatalf("the second handover finished while the first held its turn: %+v", early)
	default:
	}
	close(release)
	a, b := <-first, <-second
	if a.err != nil || b.err != nil {
		t.Fatalf("Run errors: %v, %v", a.err, b.err)
	}
	gens := []uint64{a.report.Generation, b.report.Generation}
	slices.Sort(gens)
	if !slices.Equal(gens, []uint64{1, 2}) || committed(t, r.store) != 2 {
		t.Errorf("generations %v, committed %d; want 1 then 2", gens, committed(t, r.store))
	}
	if freezes, thaws := r.locker.counts(); freezes != 2 || thaws != 2 {
		t.Errorf("froze %d thawed %d, want 2 2", freezes, thaws)
	}
}

func TestASecondHandoverIsRefusedAfterTheFreezeLimit(t *testing.T) {
	r := newRig(t, handover.WithLimit(sessionhost.StageFreeze, 100*time.Millisecond))
	started, release := blockFirstSpawn(r)
	first := runAsync(r, "update-1")
	<-started

	began := time.Now()
	report, attached, err := r.c.Run(context.Background(), "update-2")
	waited := time.Since(began)
	if !errors.Is(err, handover.ErrBusy) {
		t.Fatalf("second Run error = %v, want busy", err)
	}
	if report.Outcome != sessionhost.OutcomeRefused || report.FailedStage != sessionhost.StageFreeze || attached != nil {
		t.Errorf("report = %+v, want refused at freeze", report)
	}
	if waited < 100*time.Millisecond || waited > 2*time.Second {
		t.Errorf("waited %s, want about the 100ms freeze limit", waited)
	}
	if freezes, _ := r.locker.counts(); freezes != 1 {
		t.Errorf("froze %d times, want only the first handover's", freezes)
	}

	close(release)
	if res := <-first; res.err != nil || !res.report.Committed() {
		t.Errorf("first Run = %+v, %v; want committed", res.report, res.err)
	}
}

func TestAFreezeThatDoesNotTakeIsRefused(t *testing.T) {
	r := newRig(t, handover.WithLimit(sessionhost.StageFreeze, 50*time.Millisecond))
	r.locker.freeze = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	report, attached, err := r.c.Run(context.Background(), "update-1")
	if !errors.Is(err, handover.ErrFreeze) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error = %v, want the freeze limit", err)
	}
	if report.Outcome != sessionhost.OutcomeRefused || report.FailedStage != sessionhost.StageFreeze || attached != nil {
		t.Errorf("report = %+v, want refused at freeze", report)
	}
	if _, thaws := r.locker.counts(); thaws != 1 {
		t.Errorf("thawed %d times, want 1", thaws)
	}
	if r.stdio.detachCount() != 0 || r.pty.detachCount() != 0 {
		t.Error("a refused handover detached a session")
	}
	if spawned, rolledBack := r.spawner.counts(); spawned != 0 || rolledBack != 0 || committed(t, r.store) != 0 {
		t.Errorf("spawned %d rolled back %d, want nothing", spawned, rolledBack)
	}
}

func TestQueuedInputsReachTheChildOnceAcrossARollback(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	const conv = sessionhost.ConvID("conv-a")
	ref := sessionhost.Ref{Conv: conv, Impl: sessionhost.ImplNodeRunner}
	client := handover.NewInSeqTracker()
	input := func() sessionhost.Input { return sessionhost.Input{Seq: client.Assign(conv), Data: []byte("x")} }

	stream, err := r.stdio.Attach(ctx, ref, sessionhost.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := stream.Write(ctx, input()); err != nil {
			t.Fatal(err)
		}
	}
	queued := []sessionhost.Input{input(), input(), input()} // 3, 4 and 5 arrive during the freeze

	r.spawner.spawn = func(ctx context.Context, snap sessionhost.Snapshot) error {
		i := slices.IndexFunc(snap.Entries, func(h sessionhost.Hosted) bool { return h.Conv == conv })
		if i < 0 || snap.Entries[i].InSeq != 2 {
			return fmt.Errorf("the snapshot does not hold %s at input 2: %+v", conv, snap.Entries)
		}
		next, err := r.stdio.Attach(ctx, ref, snap.Entries[i].Cursor())
		if err != nil {
			return err
		}
		for _, in := range queued[:2] { // the next node replays part of the queue, then dies
			if err := next.Write(ctx, in); err != nil {
				return err
			}
		}
		return errors.New("the next node crashed")
	}
	report, attached, err := r.c.Run(ctx, "update-1")
	if !errors.Is(err, handover.ErrRolledBack) || report.Outcome != sessionhost.OutcomeRolledBack {
		t.Fatalf("Run = %+v, %v; want rolled back", report, err)
	}
	i := slices.IndexFunc(attached, func(a sessionhost.Attached) bool { return a.Entry.Conv == conv })
	if i < 0 {
		t.Fatalf("the old node did not take %s back", conv)
	}
	for _, in := range queued { // the old node replays the whole queue
		if err := attached[i].Stream.Write(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.stdio.received(conv); !slices.Equal(got, []uint64{1, 2, 3, 4, 5}) {
		t.Errorf("the child received %v, want each input once", got)
	}

	// A client that restores its watermark from the host skips what the child already has.
	health, err := r.stdio.Probe(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	client.Restore(conv, health.InSeq)
	wrote, err := client.Replay(conv, queued, func(sessionhost.Input) error {
		return errors.New("nothing should be written again")
	})
	if err != nil || wrote != 0 {
		t.Errorf("Replay wrote %d (%v), want nothing", wrote, err)
	}
}

func TestNewRefusesHostsItCannotTellApart(t *testing.T) {
	st := handover.NewStore(t.TempDir())
	a := newFakeHost(sessionhost.KindStdio, sessionhost.ImplNodeRunner, 1)
	b := newFakeHost(sessionhost.KindStdio, sessionhost.ImplNodeRunner, 50)
	odd := newFakeHost("socket", "other", 90)
	for name, hosts := range map[string][]sessionhost.Host{
		"two of a kind": {a, b},
		"unknown kind":  {odd},
		"nil host":      {nil},
	} {
		if _, err := handover.New(st, hosts, &fakeSpawner{}, &fakeLocker{}); err == nil {
			t.Errorf("%s: New accepted the hosts", name)
		}
	}
	if _, err := handover.New(st, []sessionhost.Host{a}, nil, &fakeLocker{}); err == nil {
		t.Error("New accepted no spawner")
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}
