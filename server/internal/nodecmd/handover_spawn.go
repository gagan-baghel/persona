package nodecmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

// SpawnSpawner adapts sessionhost/handover's Spawn and Rollback stages to a supervisor-managed
// platform without in-place exec (Windows):
//   - Spawn verifies Job breakaway capability (fail-closed), seals the restart mark and runtime
//     pipe handover record, tears down local sockets/pipes cleanly, and exits with
//     nodeproto.RestartExitCode (75) so persona-link-service restarts the replacement process
//     immediately.
//   - Rollback restores the previous executable and, when running inside a failed replacement
//     node (resumeMode=true), exits with code 75 so the supervisor relaunches the restored old
//     node to call Coordinator.TakeBack on the same snapshot.
type SpawnSpawner struct {
	exe            string
	resumeMode     bool
	checkBreakaway func() error
	prepareDirs    func() error
	markRestart    func() error
	savePipe       func() error
	clearPipe      func()
	teardown       func() error
	spawnExit      func(exe string) error
	rollbackUpdate func(updateID sessionhost.UpdateID, report sessionhost.Report) error
}

// SpawnSpawnerOption configures a SpawnSpawner.
type SpawnSpawnerOption func(*SpawnSpawner)

// WithSpawnExecutable sets the executable path passed to the Spawn exit hook.
func WithSpawnExecutable(exe string) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.exe = exe }
}

// WithSpawnResumeMode marks the spawner as running inside the newly spawned replacement node:
// Rollback then restores the prior binary and exits with code 75 so the old node can TakeBack.
func WithSpawnResumeMode(resume bool) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.resumeMode = resume }
}

// WithSpawnBreakawayCheck sets the fail-closed Windows Job breakaway check run before Spawn.
func WithSpawnBreakawayCheck(fn func() error) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.checkBreakaway = fn }
}

// WithSpawnPrepareDirs sets the hook that ensures DACL-isolated socket and handover directories exist.
func WithSpawnPrepareDirs(fn func() error) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.prepareDirs = fn }
}

// WithSpawnRestartMark sets the hook that writes the short-lived node-restarting marker before exit.
func WithSpawnRestartMark(fn func() error) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.markRestart = fn }
}

// WithSpawnPipeHandover sets hooks to persist or clear the active Windows runtime pipe name across Spawn.
func WithSpawnPipeHandover(save func() error, clear func()) SpawnSpawnerOption {
	return func(s *SpawnSpawner) {
		s.savePipe = save
		s.clearPipe = clear
	}
}

// WithSpawnTeardown sets the hook that closes local sockets, locks, and runtime pipe handles before exit.
func WithSpawnTeardown(fn func() error) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.teardown = fn }
}

// WithSpawnExit sets the process exit hook (nodeupdate.Restart on Windows, exiting with code 75).
func WithSpawnExit(fn func(exe string) error) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.spawnExit = fn }
}

// WithSpawnRollbackHook sets the callback that restores the prior executable on rollback.
func WithSpawnRollbackHook(fn func(updateID sessionhost.UpdateID, report sessionhost.Report) error) SpawnSpawnerOption {
	return func(s *SpawnSpawner) { s.rollbackUpdate = fn }
}

// NewSpawnSpawner constructs a SpawnSpawner; a non-nil spawnExit hook is required.
func NewSpawnSpawner(opts ...SpawnSpawnerOption) (*SpawnSpawner, error) {
	s := &SpawnSpawner{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.spawnExit == nil {
		return nil, errors.New("spawn spawner requires an exit hook")
	}
	return s, nil
}

// Spawn verifies Job breakaway capability (fail-closed), seals handover marks and runtime pipe
// state, cleanly tears down local listeners, and triggers a fast supervisor restart (exit code 75).
func (s *SpawnSpawner) Spawn(ctx context.Context, snap sessionhost.Snapshot) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if snap.Generation == 0 || snap.Digest == "" {
		return errors.New("spawn handover requires a sealed snapshot")
	}
	if s.checkBreakaway != nil {
		if err := s.checkBreakaway(); err != nil {
			return fmt.Errorf("job breakaway check: %w", err)
		}
	}
	if s.prepareDirs != nil {
		if err := s.prepareDirs(); err != nil {
			return fmt.Errorf("prepare private socket directories: %w", err)
		}
	}
	if s.markRestart != nil {
		if err := s.markRestart(); err != nil {
			return fmt.Errorf("write restart mark: %w", err)
		}
	}
	if s.savePipe != nil {
		if err := s.savePipe(); err != nil {
			return fmt.Errorf("save runtime pipe handover: %w", err)
		}
	}
	if s.teardown != nil {
		if err := s.teardown(); err != nil {
			if s.clearPipe != nil {
				s.clearPipe()
			}
			return fmt.Errorf("teardown local transport before spawn: %w", err)
		}
	}
	return s.spawnExit(s.exe)
}

// Rollback restores the prior executable. When called in the outgoing node before exit, it clears
// transient pipe handover state and returns so Coordinator.Run takes every session back in place.
// When called in a replacement node after Coordinator.Resume failed (resumeMode=true), it restores
// the old binary, tears down local listeners, and exits with code 75 so the supervisor relaunches
// the old node to TakeBack from the same snapshot.
func (s *SpawnSpawner) Rollback(ctx context.Context, snap sessionhost.Snapshot, report sessionhost.Report) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.resumeMode {
		if s.clearPipe != nil {
			s.clearPipe()
		}
		if s.rollbackUpdate != nil {
			return s.rollbackUpdate(snap.Update, report)
		}
		return nil
	}
	if s.rollbackUpdate != nil {
		if err := s.rollbackUpdate(snap.Update, report); err != nil {
			return err
		}
	}
	if s.markRestart != nil {
		_ = s.markRestart()
	}
	if s.savePipe != nil {
		_ = s.savePipe()
	}
	if s.teardown != nil {
		_ = s.teardown()
	}
	return s.spawnExit(s.exe)
}

// PendingHandover checks store for an uncommitted persona.handover/v2 snapshot written by an
// outgoing node before Spawn exit. It validates that the pending generation is exactly committed+1
// and that the snapshot's schema and SHA-256 digest match before returning it for Resume/TakeBack.
func PendingHandover(store handover.Store) (sessionhost.Snapshot, bool, error) {
	curGen, err := store.CurrentGeneration()
	if err != nil {
		return sessionhost.Snapshot{}, false, err
	}
	committed, err := store.Committed()
	if err != nil {
		return sessionhost.Snapshot{}, false, err
	}
	if curGen == 0 || curGen <= committed {
		return sessionhost.Snapshot{}, false, nil
	}
	if curGen != committed+1 {
		return sessionhost.Snapshot{}, false, fmt.Errorf("%w: pending generation %d after committed %d",
			handover.ErrGeneration, curGen, committed)
	}
	snap, err := store.Read(curGen)
	if err != nil {
		return sessionhost.Snapshot{}, false, err
	}
	return snap, true, nil
}
