package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

// AdmitManagerChanges gates configuration and provisioning commands. Only the bound cutover candidate can
// use a live attempt, and only from the service startup path.
func (s InstallState) AdmitManagerChanges() error {
	status, err := s.Inspect()
	if err != nil {
		return err
	}
	if status.Phase() != NoAttempt() {
		return s.ManagerRecoveryError()
	}
	return nil
}

func (s InstallState) ManagerRecoveryError() error {
	return fmt.Errorf("%w: %s", ErrInstallState, i18n.T(s.lang, "upgrade-recovery.manager_blocked", i18n.Args{"path": s.DiagnosticPath()}))
}

// RequireManagerDatabase checks an existing Manager ledger with a read-only transaction. An absent database can
// still be provisioned on first use. A shared Hub with no Manager data has no Manager ledger to check.
func (s InstallState) RequireManagerDatabase(ctx context.Context, url string, shared bool) error {
	if url == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err := db.RequireExistingManagerCompatibility(ctx, url, shared)
	switch {
	case errors.Is(err, db.ErrUnsupportedGeneration) && s.home != "":
		// This is independent of the install attempt. Correcting the database or using a compatible program
		// permits startup without retiring an unrelated, previously recorded diagnostic.
		path := s.path("compatibility.json")
		diagnostic := struct {
			Reason   string `json:"reason"`
			NextStep string `json:"next_step"`
		}{err.Error(), i18n.T(s.lang, "upgrade-recovery.manager_compatibility_next_step")}
		if mkdirErr := os.MkdirAll(s.home, 0o700); mkdirErr != nil {
			return errors.Join(err, mkdirErr)
		}
		unlock, lockErr := s.lock(true)
		if lockErr != nil {
			return errors.Join(err, lockErr)
		}
		defer unlock()
		return errors.Join(fmt.Errorf("%s: %w", i18n.T(s.lang, "upgrade-recovery.manager_compatibility", i18n.Args{"path": path}), err),
			writeInstallJSON(path, diagnostic))
	default:
		return err
	}
}

// A standalone Manager has no Hub CLI. Its read-only probe attests only to
// the checked range, never to a list of steps or permission to run them.
type managerChainProof struct {
	Format  int            `json:"format"`
	Checked bool           `json:"checked_chain"`
	Manager databaseChange `json:"manager"`
}

func (p CutoverPlan) WriteManagerChainProof(out io.Writer) error {
	if !p.ManagerChain() {
		return ErrInstallTransition
	}
	return json.NewEncoder(out).Encode(managerChainProof{preflightFormat, true, p.changeFor(db.ManagerMigrationTrack().String())})
}

// VerifyManagerChain runs the staged Manager's read-only check. An unsupported
// command, including exit 2, cannot fall back to a generation-only check.
func (p CutoverPlan) VerifyManagerChain(ctx context.Context, binary, dir string) error {
	cmd := exec.CommandContext(ctx, binary, "manager", "update", "check-chain", "--dir", dir)
	var out candidateOutput
	cmd.Stdout, cmd.WaitDelay = &out, time.Second
	if err := cmd.Run(); err != nil {
		return err
	}
	var proof managerChainProof
	if decodePreflight(out.buffer.Bytes(), &proof) != nil || proof.Format != preflightFormat ||
		!proof.Checked || proof.Manager != p.changeFor(db.ManagerMigrationTrack().String()) {
		return errors.New("candidate did not verify the Manager migration range")
	}
	return nil
}
