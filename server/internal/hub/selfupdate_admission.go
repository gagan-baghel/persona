package hub

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/hubedge"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/update"
	installupgrade "github.com/nwverse/persona/server/internal/upgrade"
)

func (client requestClient) incompatibility(minAppBuild, minClientProtocol int) (string, error) {
	policy := installupgrade.HubPolicy{}.WithClientFloors(minAppBuild, minClientProtocol)
	result := policy.CheckClient(proto.Protocol, client.Build, client.ClientProtocol, client.MinHubProtocol, !strings.EqualFold(client.Platform, "web"))
	switch result {
	case installupgrade.ClientCompatible():
		return "", nil
	case installupgrade.HubTooOld():
		return "hub_too_old", i18n.Err("hub-selfupdate.hub_too_old")
	default:
		return "app_too_old", i18n.Err("hub-selfupdate.app_too_old")
	}
}

func installState(dir string) installupgrade.InstallState {
	return installupgrade.InstallStateAt(filepath.Dir(dir))
}

var errUpgradeRecovery = i18n.Err("hub-selfupdate.broadcast_recovery")

// admitUpdate is shared by scheduled, HTTP and final switch admission. Recovery details on disk are
// private. Only the phase and opaque IDs go into the update status.
func (u *updater) admitUpdate() error {
	status, err := installState(u.dir).Inspect()
	u.mu.Lock()
	old := u.upgradeStatus
	blocked := err != nil || status.Phase() != installupgrade.NoAttempt()
	var changed bool
	if blocked {
		attempt := &proto.HubUpgradeAttempt{Phase: proto.HubUpgradePhaseRecoveryBlocked, ID: proto.HubUpgradeAttemptID(status.AttemptID().String())}
		candidate := proto.HubUpgradeCandidateID(status.CandidateID().String())
		inFlight := err == nil && old != nil && old.Attempt != nil && old.Attempt.ID == attempt.ID &&
			((u.running && (status.Phase() == installupgrade.Prepared() || status.Phase() == installupgrade.Quiesced())) ||
				(old.Attempt.Phase == proto.HubUpgradePhaseConfirming && status.Phase() == installupgrade.Committed()))
		if inFlight {
			u.mu.Unlock()
			return errUpdateBusy
		}
		changed = old == nil || old.Attempt == nil || old.Attempt.Phase != attempt.Phase || old.Attempt.ID != attempt.ID || old.CandidateID != candidate
		if changed {
			u.setUpgradeStatusLocked(candidate, nil, attempt)
		}
	} else if old != nil && old.Attempt != nil && old.Attempt.Phase == proto.HubUpgradePhaseRecoveryBlocked {
		u.setUpgradeStatusLocked("", nil, nil)
		changed = true
	}
	u.mu.Unlock()
	if changed {
		u.broadcastStatus()
	}
	if blocked {
		return errUpgradeRecovery
	}
	return nil
}

func matchesAttempt(status installupgrade.InstallStatus, p update.Pending) bool {
	return p.ControlledAttempt != "" && p.ControlledAttempt == status.AttemptID().String()
}

func loadAdoption(dir string) (update.Pending, bool) {
	var p update.Pending
	ok, err := update.Load(update.DevelopmentAdoptionPath(dir), &p)
	return p, err == nil && ok && (p.Development != nil || p.ControlledAttempt != "" && p.InstallComplete)
}

func committedHubCandidate(dir string, status installupgrade.InstallStatus) (update.Pending, bool) {
	var p update.Pending
	if ok, err := update.Load(update.PendingPath(dir), &p); err == nil && ok && matchesCutoverCandidate(status, p) {
		return p, true
	}
	p, ok := loadAdoption(dir)
	return p, ok && p.InstallComplete && matchesCutoverCandidate(status, p)
}

func matchesCutoverCandidate(status installupgrade.InstallStatus, p update.Pending) bool {
	return matchesAttempt(status, p) && status.Intent().IsCutoverBuild(p.ToBuild)
}

// unfinishedInstall reads the same admission fence for direct switch and deploy. A retained adoption receipt
// owns its preimages and staged files until confirmation cleanup completes.
func unfinishedInstall(dir string) string {
	store := installState(dir)
	if status, err := store.Inspect(); err != nil || status.Phase() != installupgrade.NoAttempt() {
		return store.DiagnosticPath()
	}
	if adoptionUnresolved(dir) {
		return update.DevelopmentAdoptionPath(dir)
	}
	return ""
}

// The only program allowed to start from a prepared attempt is the staged switch's bound candidate.
// An ordinary start uses just the install journal's absent-directory probe.
func admitEdgeStart(dir, binary string, build int64) (controlled bool, err error) {
	status, err := installState(dir).Inspect()
	if err != nil {
		return false, err
	}
	switch status.Phase() {
	case installupgrade.NoAttempt():
		return false, nil
	case installupgrade.Committed():
		if p, ok := committedHubCandidate(dir, status); ok && p.RunPath() == binary && (build == 0 || build == p.ToBuild) {
			return false, nil
		}
	case installupgrade.Prepared(), installupgrade.Quiesced(), installupgrade.RollingBack():
		var p update.Pending
		ok, err := update.Load(update.PendingPath(dir), &p)
		if err == nil && ok && matchesAttempt(status, p) && p.RunPath() == binary && (build == 0 || p.ToBuild == build) &&
			(status.Intent().Cutover().Empty() || build == 0 || p.ControlledReady && status.Phase() != installupgrade.RollingBack()) {
			return status.Phase() == installupgrade.Quiesced() && !status.Intent().Cutover().Empty() && p.ControlledReady, nil
		}
	}
	return false, installupgrade.ErrInstallState
}

func admitEdgeSwitch(ctx context.Context, dir string, m hubedge.Msg) error {
	if m.Kind == hubedge.KindUpdate && m.Expect != 0 {
		_, err := admitEdgeStart(dir, m.Binary, m.Expect)
		return err
	}
	if m.Kind == hubedge.KindDeploy {
		return admitDirectSwitch(ctx, filepath.Dir(dir), m.Binary)
	}
	status, err := installState(dir).Inspect()
	if err != nil {
		return err
	}
	if status.Phase() != installupgrade.NoAttempt() {
		return installupgrade.ErrInstallState
	}
	return nil
}

// claimEdgeRollback reads the verdict before the Edge can stop a candidate. A claim on the matching attempt
// excludes a concurrent may_commit transition between this check and the signal to the process.
func claimEdgeRollback(dir string, build int64, controlled bool) error {
	store := installState(dir)
	status, err := store.Inspect()
	if err != nil || status.BlocksRollback() {
		return errors.Join(installupgrade.ErrInstallState, err)
	}
	if status.Phase() == installupgrade.NoAttempt() && !controlled {
		return nil
	}
	if !status.Intent().IsCutoverBuild(build) {
		return installupgrade.ErrInstallState
	}
	verdict, err := store.ClaimRollback(status.AttemptID())
	if err != nil || verdict != installupgrade.PreviousProgramRollback() {
		return errors.Join(installupgrade.ErrInstallState, err)
	}
	return nil
}

// AdmitDirectSwitch also protects an operator using a new CLI against an Edge started by an older build.
func AdmitDirectSwitch(ctx context.Context, binary string) error {
	return admitDirectSwitch(ctx, filepath.Dir(update.Dir()), binary)
}

func admitDirectSwitch(ctx context.Context, home, binary string) error {
	if path := unfinishedInstall(filepath.Join(home, "update")); path != "" {
		return fmt.Errorf("%s: %s", blockedRecovery.code, i18n.T(i18n.Terminal(), "upgrade-recovery.check_journal", i18n.Args{"path": path}))
	}
	ctx, cancel := context.WithTimeout(ctx, upgradeCheckLimit+time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "upgrade", "check")
	cmd.Env = append(os.Environ(), "PERSONA_HOME="+home)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	line := strings.TrimSpace(string(out))
	if err == nil && line == directStart.code {
		return nil
	}
	verdict, reason, _ := strings.Cut(line, ": ")
	switch (upgradeVerdict{verdict}) {
	case controlledUpdate, incompatibleStart, blockedRecovery, unknownStart:
		return fmt.Errorf("%s: %s", verdict, clitext.Inert(reason))
	default:
		return i18n.Err("upgrade-recovery.check_candidate")
	}
}

func (u *updater) confirmControlled(p update.Pending) (func() error, error) {
	store := installState(u.dir)
	status, err := store.Inspect()
	if err != nil {
		return nil, err
	}
	if p.ControlledAttempt == "" && status.Phase() == installupgrade.NoAttempt() {
		return nil, nil
	}
	if status.Phase() != installupgrade.Committed() || !matchesCutoverCandidate(status, p) || p.ToBuild != u.h.build.Number {
		return nil, installupgrade.ErrInstallState
	}
	return func() error { return store.Resolve(status.AttemptID()) }, nil
}

func (u *updater) restorePrograms(p update.Pending) error {
	err := installState(u.dir).RollbackPrograms(p.ControlledAttempt, func() error { return update.RestoreAll(p) })
	if errors.Is(err, installupgrade.ErrInstallState) {
		if p.ControlledReady {
			u.clearControlledProgress()
		}
		_ = u.admitUpdate()
	}
	return err
}
