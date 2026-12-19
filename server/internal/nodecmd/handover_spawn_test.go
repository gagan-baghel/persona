package nodecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

type stubStream struct{}

func (stubStream) Next(ctx context.Context) (sessionhost.Frame, error) {
	<-ctx.Done()
	return sessionhost.Frame{}, ctx.Err()
}
func (stubStream) Write(context.Context, sessionhost.Input) error { return nil }
func (stubStream) Close() error                                   { return nil }

type stubHost struct {
	mu      sync.Mutex
	kind    sessionhost.Kind
	entries map[sessionhost.ConvID]sessionhost.Hosted
}

func newStubHost(kind sessionhost.Kind, entries ...sessionhost.Hosted) *stubHost {
	m := make(map[sessionhost.ConvID]sessionhost.Hosted, len(entries))
	for _, e := range entries {
		m[e.Conv] = e
	}
	return &stubHost{kind: kind, entries: m}
}

func (h *stubHost) Kind() sessionhost.Kind { return h.kind }
func (h *stubHost) Launch(_ context.Context, spec sessionhost.LaunchSpec) (sessionhost.Ref, error) {
	return sessionhost.Ref{Conv: spec.Conv, Impl: sessionhost.ImplNodeRunner}, nil
}
func (h *stubHost) List(context.Context) ([]sessionhost.Hosted, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]sessionhost.Hosted, 0, len(h.entries))
	for _, e := range h.entries {
		out = append(out, e)
	}
	return out, nil
}
func (h *stubHost) Attach(_ context.Context, ref sessionhost.Ref, _ sessionhost.Cursor) (sessionhost.Stream, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.entries[ref.Conv]; !ok {
		return nil, errors.New("missing session")
	}
	return stubStream{}, nil
}
func (h *stubHost) Detach(ref sessionhost.Ref) (sessionhost.Cursor, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.entries[ref.Conv]
	if !ok {
		return sessionhost.Cursor{}, errors.New("missing session")
	}
	return e.Cursor(), nil
}
func (h *stubHost) Probe(_ context.Context, ref sessionhost.Ref) (sessionhost.Health, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.entries[ref.Conv]
	if !ok {
		return sessionhost.Health{}, nil
	}
	return sessionhost.Health{
		Alive:      true,
		ChildPID:   e.ChildPID,
		ChildStart: e.ChildStart,
		OutSeq:     e.OutSeq,
		InSeq:      e.InSeq,
	}, nil
}
func (h *stubHost) Release(_ context.Context, ref sessionhost.Ref, _ string) error {
	h.mu.Lock()
	delete(h.entries, ref.Conv)
	h.mu.Unlock()
	return nil
}

type stubLocker struct{}

func (stubLocker) Freeze(context.Context) error { return nil }
func (stubLocker) Thaw()                        {}

// TestSpawnHandoverFullWindowsCycle verifies the two-process Windows Spawn handover path:
// outgoing node snapshots gen 1 -> Spawn verifies breakaway, marks restart, saves runtime pipe,
// tears down listeners cleanly and exits with code 75 -> replacement node detects gen 1 via
// PendingHandover and commits through Coordinator.Resume.
func TestSpawnHandoverFullWindowsCycle(t *testing.T) {
	store := handover.NewStore(filepath.Join(t.TempDir(), "run", "handover"))
	stdio := newStubHost(
		sessionhost.KindStdio,
		sessionhost.Hosted{
			Conv: "conv-claude", Runtime: "claude", HostImpl: sessionhost.ImplNodeRunner,
			HostPID: 100, HostStart: "s100", ChildPID: 101, ChildStart: "s101",
			OutSeq: 12, InSeq: 4, Phase: sessionhost.PhaseRunning,
		},
		sessionhost.Hosted{
			Conv: "agy-companion", Runtime: "agy", HostImpl: sessionhost.ImplNodeRunner,
			HostPID: 200, HostStart: "s200", ChildPID: 201, ChildStart: "s201",
			OutSeq: 3, InSeq: 1, Phase: sessionhost.PhaseRunning, Companion: true,
		},
	)
	pty := newStubHost(
		sessionhost.KindPTY,
		sessionhost.Hosted{
			Conv: "pane-codex", Runtime: "terminal:codex", HostImpl: sessionhost.ImplHerdr,
			HostPID: 300, HostStart: "s300", OutSeq: 7, Phase: sessionhost.PhaseRunning,
		},
	)
	hosts := []sessionhost.Host{stdio, pty}

	var events []string
	errSimulatedExit75 := errors.New("simulated exit 75")
	exitCode := 0

	spawner1, err := NewSpawnSpawner(
		WithSpawnExecutable(`C:\persona\personad.exe`),
		WithSpawnBreakawayCheck(func() error {
			events = append(events, "breakaway")
			return nil
		}),
		WithSpawnPrepareDirs(func() error {
			events = append(events, "dirs")
			return nil
		}),
		WithSpawnRestartMark(func() error {
			events = append(events, "mark")
			return nil
		}),
		WithSpawnPipeHandover(
			func() error {
				events = append(events, "save-pipe")
				return nil
			},
			func() { events = append(events, "clear-pipe") },
		),
		WithSpawnTeardown(func() error {
			events = append(events, "teardown")
			return nil
		}),
		WithSpawnExit(func(exe string) error {
			events = append(events, "exit-75:"+exe)
			exitCode = nodeproto.RestartExitCode
			// In real Windows, os.Exit(75) never returns. Return a sentinel so we can verify the
			// outgoing sequence and then run the replacement node's Resume against the same store.
			return errSimulatedExit75
		}),
	)
	if err != nil {
		t.Fatalf("NewSpawnSpawner: %v", err)
	}

	// Snapshot via store directly and drive Spawn as the outgoing node's Spawn stage does.
	snap, err := store.Write(sessionhost.Snapshot{
		Update:       "win-upd-1",
		Generation:   1,
		FromInstance: "node-win-old",
		CreatedAt:    time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC),
		Entries: []sessionhost.Hosted{
			{
				Conv: "conv-claude", Runtime: "claude", HostImpl: sessionhost.ImplNodeRunner,
				HostPID: 100, HostStart: "s100", ChildPID: 101, ChildStart: "s101",
				OutSeq: 12, InSeq: 4, Phase: sessionhost.PhaseRunning,
			},
			{
				Conv: "pane-codex", Runtime: "terminal:codex", HostImpl: sessionhost.ImplHerdr,
				HostPID: 300, HostStart: "s300", OutSeq: 7, Phase: sessionhost.PhaseRunning,
			},
		},
		Companions: []sessionhost.Hosted{
			{
				Conv: "agy-companion", Runtime: "agy", HostImpl: sessionhost.ImplNodeRunner,
				HostPID: 200, HostStart: "s200", ChildPID: 201, ChildStart: "s201",
				OutSeq: 3, InSeq: 1, Phase: sessionhost.PhaseRunning, Companion: true,
			},
		},
	})
	if err != nil {
		t.Fatalf("store.Write: %v", err)
	}

	if err := spawner1.Spawn(context.Background(), snap); !errors.Is(err, errSimulatedExit75) {
		t.Fatalf("Spawn = %v, want simulated exit 75", err)
	}
	if exitCode != nodeproto.RestartExitCode {
		t.Fatalf("exitCode = %d, want %d", exitCode, nodeproto.RestartExitCode)
	}
	wantOrder := []string{"breakaway", "dirs", "mark", "save-pipe", "teardown", `exit-75:C:\persona\personad.exe`}
	if !slices.Equal(events, wantOrder) {
		t.Fatalf("spawn order = %v, want %v", events, wantOrder)
	}

	// Replacement node starts after supervisor relaunch and discovers the pending generation.
	pendingSnap, ok, err := PendingHandover(store)
	if err != nil || !ok || pendingSnap.Generation != 1 || pendingSnap.Digest != snap.Digest {
		t.Fatalf("PendingHandover = (%+v, %v, %v), want gen 1 with matching digest", pendingSnap, ok, err)
	}

	spawner2, err := NewSpawnSpawner(
		WithSpawnExecutable(`C:\persona\personad.exe`),
		WithSpawnResumeMode(true),
		WithSpawnExit(func(string) error { return nil }),
	)
	if err != nil {
		t.Fatal(err)
	}
	coord2, err := handover.New(store, hosts, spawner2, stubLocker{})
	if err != nil {
		t.Fatal(err)
	}
	report, attached, err := coord2.Resume(context.Background(), pendingSnap.Generation)
	if err != nil || !report.Committed() || report.Before != 3 || report.Reattached != 3 || len(attached) != 3 {
		t.Fatalf("Resume = (%+v, len=%d, err=%v), want 3/3 committed", report, len(attached), err)
	}
	if _, stillPending, err := PendingHandover(store); err != nil || stillPending {
		t.Fatalf("PendingHandover after commit = (pending=%v, err=%v), want false/nil", stillPending, err)
	}
}

// TestSpawnHandoverFailsClosedWithoutBreakaway verifies that a missing JOB_OBJECT_LIMIT_BREAKAWAY_OK
// aborts Spawn immediately before writing marks, closing sockets, or exiting, and Coordinator.Run
// rolls back cleanly in the outgoing node.
func TestSpawnHandoverFailsClosedWithoutBreakaway(t *testing.T) {
	store := handover.NewStore(filepath.Join(t.TempDir(), "run", "handover"))
	stdio := newStubHost(
		sessionhost.KindStdio,
		sessionhost.Hosted{
			Conv: "conv-a", Runtime: "codex", HostImpl: sessionhost.ImplNodeRunner,
			HostPID: 10, HostStart: "s10", ChildPID: 11, ChildStart: "s11", Phase: sessionhost.PhaseRunning,
		},
	)

	exited := false
	toreDown := false
	rolledBackUpdate := sessionhost.UpdateID("")
	wantBreakawayErr := errors.New("windows job object does not allow breakaway: limit_flags=0x00002000")

	spawner, err := NewSpawnSpawner(
		WithSpawnExecutable(`C:\persona\personad.exe`),
		WithSpawnBreakawayCheck(func() error { return wantBreakawayErr }),
		WithSpawnTeardown(func() error { toreDown = true; return nil }),
		WithSpawnExit(func(string) error { exited = true; return nil }),
		WithSpawnRollbackHook(func(id sessionhost.UpdateID, _ sessionhost.Report) error {
			rolledBackUpdate = id
			return nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	coord, err := handover.New(store, []sessionhost.Host{stdio}, spawner, stubLocker{})
	if err != nil {
		t.Fatal(err)
	}
	report, attached, err := coord.Run(context.Background(), "win-upd-blocked")
	if !errors.Is(err, handover.ErrRolledBack) || !strings.Contains(err.Error(), "limit_flags=0x00002000") {
		t.Fatalf("Run err = %v, want rollback naming 0x00002000", err)
	}
	if report.Outcome != sessionhost.OutcomeRolledBack || report.FailedStage != sessionhost.StageSpawn {
		t.Fatalf("report = %+v, want rolled_back at spawn", report)
	}
	if exited || toreDown {
		t.Fatalf("fail-closed violated: exited=%v toreDown=%v, want false/false", exited, toreDown)
	}
	if rolledBackUpdate != "win-upd-blocked" || len(attached) != 1 || attached[0].Entry.Conv != "conv-a" {
		t.Fatalf("rollback did not keep session: rolledBackUpdate=%q attached=%d", rolledBackUpdate, len(attached))
	}
}

// TestSpawnHandoverResumeRollbackTriggersOldNodeTakeBack verifies that when a replacement node's
// Resume fails verification, Rollback restores the old binary and exits with code 75, after which
// the old node reads the same pending snapshot and succeeds via TakeBack.
func TestSpawnHandoverResumeRollbackTriggersOldNodeTakeBack(t *testing.T) {
	store := handover.NewStore(filepath.Join(t.TempDir(), "run", "handover"))
	entry := sessionhost.Hosted{
		Conv: "conv-win", Runtime: "claude", HostImpl: sessionhost.ImplNodeRunner,
		HostPID: 50, HostStart: "s50", ChildPID: 51, ChildStart: "s51", Phase: sessionhost.PhaseRunning,
	}
	stdio := newStubHost(sessionhost.KindStdio, entry)
	if _, err := store.Write(sessionhost.Snapshot{
		Update:     "win-upd-bad",
		Generation: 1,
		CreatedAt:  time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
		Entries:    []sessionhost.Hosted{entry},
	}); err != nil {
		t.Fatal(err)
	}

	restoredOld := false
	rollbackExited := false
	spawnerNew, err := NewSpawnSpawner(
		WithSpawnExecutable(`C:\persona\personad.exe`),
		WithSpawnResumeMode(true),
		WithSpawnRollbackHook(func(id sessionhost.UpdateID, _ sessionhost.Report) error {
			if id != "win-upd-bad" {
				t.Errorf("rollback update id = %q, want win-upd-bad", id)
			}
			restoredOld = true
			return nil
		}),
		WithSpawnExit(func(string) error {
			rollbackExited = true
			return nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	coordNew, err := handover.New(store, []sessionhost.Host{stdio}, spawnerNew, stubLocker{},
		handover.WithVerify(func(context.Context, sessionhost.Report) error {
			return errors.New("injected hub confirm refusal")
		}),
	)
	if err != nil {
		t.Fatal(err)
	}

	report, attached, err := coordNew.Resume(context.Background(), 1)
	if !errors.Is(err, handover.ErrRolledBack) || attached != nil || report.FailedStage != sessionhost.StageVerify {
		t.Fatalf("Resume = (%+v, %v, %v), want rolled_back from verify", report, attached, err)
	}
	if !restoredOld || !rollbackExited {
		t.Fatalf("replacement rollback state: restoredOld=%v rollbackExited=%v, want true/true", restoredOld, rollbackExited)
	}

	// Old node restarts via supervisor (exit 75), still sees gen 1 uncommitted, and runs TakeBack.
	pendingSnap, ok, err := PendingHandover(store)
	if err != nil || !ok || pendingSnap.Generation != 1 {
		t.Fatalf("PendingHandover for TakeBack = (%+v, %v, %v), want gen 1", pendingSnap, ok, err)
	}
	spawnerOld, err := NewSpawnSpawner(WithSpawnExit(func(string) error { return nil }))
	if err != nil {
		t.Fatal(err)
	}
	coordOld, err := handover.New(store, []sessionhost.Host{stdio}, spawnerOld, stubLocker{})
	if err != nil {
		t.Fatal(err)
	}
	tbReport, tbAttached, err := coordOld.TakeBack(context.Background(), pendingSnap.Generation)
	if err != nil || tbReport.Outcome != sessionhost.OutcomeRolledBack || tbReport.Reattached != 1 || len(tbAttached) != 1 {
		t.Fatalf("TakeBack = (%+v, len=%d, err=%v), want 1 session taken back", tbReport, len(tbAttached), err)
	}
}

func TestPendingHandoverRefusesTamperedDigestAndSkippedGeneration(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run", "handover")
	store := handover.NewStore(dir)
	entry := sessionhost.Hosted{
		Conv: "c1", Runtime: "claude", HostImpl: sessionhost.ImplNodeRunner,
		HostPID: 1, HostStart: "s1", ChildPID: 2, ChildStart: "s2", Phase: sessionhost.PhaseRunning,
	}
	if _, err := store.Write(sessionhost.Snapshot{Generation: 3, CreatedAt: time.Now().UTC(), Entries: []sessionhost.Hosted{entry}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PendingHandover(store); !errors.Is(err, handover.ErrGeneration) {
		t.Fatalf("PendingHandover with skipped generation = %v, want ErrGeneration", err)
	}

	if _, err := store.Write(sessionhost.Snapshot{Generation: 1, CreatedAt: time.Now().UTC(), Entries: []sessionhost.Hosted{entry}}); err != nil {
		t.Fatal(err)
	}
	genPath := filepath.Join(dir, "gen-1.json")
	raw, err := os.ReadFile(genPath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(raw), `"claude"`, `"codex"`, 1)
	if err := os.WriteFile(genPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PendingHandover(store); !errors.Is(err, handover.ErrDigest) {
		t.Fatalf("PendingHandover with tampered snapshot = %v, want ErrDigest", err)
	}
}
