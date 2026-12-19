//go:build windows

package nodecmd

import (
	"log"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/nodeupdate"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

// adoptWindowsHandoverStartup runs once the resident node is past startup rollback recovery: it
// checks enclosing Job breakaway support (logging clearly if persona-link-service.exe needs an
// upgrade), validates any uncommitted persona.handover/v2 snapshot in run/handover, and consumes
// any one-shot Windows runtime named pipe handover record so surviving companions can reconnect.
func adoptWindowsHandoverStartup(dataDir string, logger *log.Logger) string {
	if err := osproc.CheckRunnerBreakaway(); err != nil {
		logger.Printf("windows hot handover preflight: %v", err)
	}
	handoverDir := node.WindowsHandoverDir(dataDir)
	store := handover.NewStore(handoverDir)
	snap, pending, err := PendingHandover(store)
	if err != nil {
		logger.Printf("windows handover snapshot check failed: %v", err)
	} else if pending {
		logger.Printf("windows handover snapshot ready: generation=%d update=%q sessions=%d companions=%d digest=%s",
			snap.Generation, snap.Update, len(snap.Entries), len(snap.Companions), snap.Digest)
	}
	pipe, err := node.TakeRuntimePipeHandover(handoverDir)
	if err != nil {
		logger.Printf("windows runtime pipe handover read failed: %v", err)
		return ""
	}
	if pipe != "" {
		logger.Printf("windows runtime pipe handover: reclaiming %s", pipe)
	}
	return pipe
}

func configureResidentRuntimeHost(rh *node.RuntimeHost, handoverPipe string) {
	if rh != nil && handoverPipe != "" {
		rh.SetHandoverPipe(handoverPipe)
	}
}

// spawnResidentReplacement performs a clean Windows Spawn handover exit: it writes the restart
// mark, saves the active runtime pipe name for the replacement node, waits for the runtime pipe
// listener to close, closes the attach listener and sweeps stale AF_UNIX socket files under the run lock, and exits with nodeproto.RestartExitCode (75) so the supervisor
// restarts the replacement executable immediately.
func spawnResidentReplacement(exe, dataDir string, transport *node.ResidentTransport, rh *node.RuntimeHost, logger *log.Logger) error {
	handoverDir := node.WindowsHandoverDir(dataDir)
	return nodeupdate.SpawnRestart(exe, func() error {
		markRestart(logger)
		if pipe := rh.PipeName(); pipe != "" {
			if err := node.SaveRuntimePipeHandover(handoverDir, pipe); err != nil {
				logger.Printf("windows runtime pipe handover save failed: %v", err)
			}
		}
		if rh != nil {
			rh.WaitClosed()
		}
		if transport != nil {
			transport.PrepareSpawnClose()
		}
		return nil
	})
}

// NewWindowsHandoverSpawner wires a SpawnSpawner for the Windows sessionhost/handover state machine.
func NewWindowsHandoverSpawner(
	exe, dataDir string,
	resumeMode bool,
	transport *node.ResidentTransport,
	rh *node.RuntimeHost,
	updater *nodeupdate.Manager,
	logger *log.Logger,
) (*SpawnSpawner, error) {
	handoverDir := node.WindowsHandoverDir(dataDir)
	return NewSpawnSpawner(
		WithSpawnExecutable(exe),
		WithSpawnResumeMode(resumeMode),
		WithSpawnBreakawayCheck(osproc.CheckRunnerBreakaway),
		WithSpawnPrepareDirs(func() error { return node.PrepareWindowsSocketDirs(dataDir) }),
		WithSpawnRestartMark(func() error { return node.MarkRestart() }),
		WithSpawnPipeHandover(
			func() error {
				if pipe := rh.PipeName(); pipe != "" {
					return node.SaveRuntimePipeHandover(handoverDir, pipe)
				}
				return nil
			},
			func() { node.ClearRuntimePipeHandover(handoverDir) },
		),
		WithSpawnTeardown(func() error {
			if rh != nil {
				rh.WaitClosed()
			}
			if transport != nil {
				transport.PrepareSpawnClose()
			}
			return nil
		}),
		WithSpawnExit(nodeupdate.Restart),
		WithSpawnRollbackHook(func(updateID sessionhost.UpdateID, _ sessionhost.Report) error {
			if updater == nil || updateID == "" {
				return nil
			}
			if err := updater.RollbackKeepCurrent(string(updateID)); err != nil {
				if logger != nil {
					logger.Printf("windows handover rollback: %v", err)
				}
				return err
			}
			return nil
		}),
	)
}
