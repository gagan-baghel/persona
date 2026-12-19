package managerupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/secretkey"
	"github.com/nwverse/persona/server/internal/update"
	"github.com/nwverse/persona/server/internal/upgrade"
)

func admitManagerUpdate(dir string) error { return managerInstallState(dir).AdmitManagerChanges() }

func (c *Controller) prepareGuardianCutover(ctx context.Context, p Plan) (upgrade.CutoverPlan, string, error) {
	var plan upgrade.CutoverPlan
	from, err := publishedManagerGeneration()
	if err != nil || from == 0 {
		return plan, "", err
	}
	plan, err = preflightManagerCutover(ctx, p.Dir, from, "", p.Binary)
	if err != nil || plan.Empty() {
		return plan, "", err
	}
	output, err := update.BuildOf(ctx, p.Binary)
	version, _, _ := strings.Cut(output, "\n")
	return plan, version, err
}

// ObserveManagerShutdown matches the original service's live database to the guardian's selected target.
// The returned acknowledgement must be recorded after the pool closes.
func ObserveManagerShutdown(dir string, build update.Build, active *db.DB) (func() error, error) {
	state := managerInstallState(dir)
	status, err := state.Inspect()
	if err != nil || status.Phase() != upgrade.Prepared() || privateManagerCandidate(dir, status.Intent()) {
		return nil, err
	}
	intent := status.Intent()
	if intent.ManagerProgramPath() == "" {
		return nil, nil
	}
	from, _ := intent.ManagerVersions()
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if IsUpdateWorker(dir, build) {
		if intent.Cutover().ManagerChain() {
			if err := requireChainLauncher(dir); err != nil {
				return nil, err
			}
		}
	} else if from != build.Version || !sameProgram(exe, intent.ManagerProgramPath()) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	identity, err := active.Identity(ctx)
	if err != nil || !intent.Cutover().IncludesDatabase(db.ManagerMigrationTrack(), identity) {
		return nil, errors.Join(errors.New("the guardian's selected database differs from the serving Manager's database"), err)
	}
	return func() error { return state.MarkQuiesced(status.AttemptID()) }, nil
}

func (c *Controller) guardianCutover(p Plan) (managerCutover, error) {
	state := managerInstallState(p.Dir)
	status, err := state.Inspect()
	if err != nil || status.Phase() == upgrade.NoAttempt() {
		return managerCutover{}, err
	}
	_, _, previous := status.Intent().RecoveryMaterial()
	if !status.Intent().MatchesManagerProgram(c.Build, p.Binary, p.BinarySHA256) || len(previous) != 1 || previous[0] != filepath.Join(txDir(p), "previous") {
		return managerCutover{}, state.ManagerRecoveryError()
	}
	return managerCutover{state, status.AttemptID()}, nil
}

func (c *Controller) finishGuardianCutover(p Plan, r Receipt) (Receipt, error) {
	cutover, err := c.guardianCutover(p)
	if err != nil {
		return r, err
	}
	if cutover.active() {
		if err := cutover.confirmable(); err != nil {
			return r, err
		}
		if err := retirePackageSelection(p.Dir); err != nil {
			return r, err
		}
		if err := cutover.resolve(); err != nil {
			return r, err
		}
	}
	if err := clearActive(p); err != nil {
		return r, err
	}
	r.Phase = "confirmed"
	return r, writeJSON(filepath.Join(txDir(p), "receipt.json"), r)
}

func retirePackageSelection(dir string) error {
	path := developmentStatePath(dir)
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return secretkey.SyncDir(filepath.Dir(path))
}

func (c managerCutover) claimGuardianRollback() (bool, error) {
	verdict, err := c.state.ClaimRollback(c.id)
	return verdict == upgrade.PreviousProgramRollback(), err
}

func (c managerCutover) restoreGuardianProgram(restore func() error) error {
	if c.active() {
		return c.state.RollbackPrograms(c.id.String(), restore)
	}
	return restore()
}

func (c *Controller) stopForCutover(ctx context.Context, p Plan, cutover managerCutover) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// Unload the job so launchd cannot start another writer between the old process's exit and installation.
	if _, err := c.Command(ctx, "/bin/launchctl", "bootout", c.service(p)); err != nil {
		return err
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		status, err := cutover.state.Inspect()
		if err != nil || status.AttemptID() != cutover.id {
			return errors.Join(upgrade.ErrInstallTransition, err)
		}
		switch status.Phase() {
		case upgrade.Quiesced():
			// A previous Manager can rewrite the journal while acknowledging shutdown.
			return checkManagerHandoff(status.Intent().Cutover())
		case upgrade.Prepared():
		default:
			return upgrade.ErrInstallTransition
		}
		select {
		case <-ctx.Done():
			err := fmt.Errorf("previous Manager did not acknowledge that its database writers stopped: %w", ctx.Err())
			if status.Intent().Cutover().ManagerChain() {
				return errors.Join(errManagerBridge, err)
			}
			return err
		case <-tick.C:
		}
	}
}

func (c *Controller) bootstrapManager(ctx context.Context, p Plan) error {
	_, err := c.Command(ctx, "/bin/launchctl", "bootstrap", fmt.Sprintf("gui/%d", p.UID), p.PlistPath)
	return err
}

func (c *Controller) blockGuardianRollback(ctx context.Context, p Plan, cutover managerCutover, cause error) (Receipt, error) {
	blocked := blockManagerRollback(cutover.state, cutover.id, cause)
	// A rejected candidate might already be serving. Stop that exact job before the operator restores its data.
	if c.checkUnit(ctx, p, false) == nil {
		_, err := c.Command(ctx, "/bin/launchctl", "bootout", c.service(p))
		blocked = errors.Join(blocked, err)
	}
	r := receipt(p, "recovery_blocked", blocked)
	r.Controlled = true
	return r, writeJSON(filepath.Join(txDir(p), "receipt.json"), r)
}
