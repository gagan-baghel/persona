package upgrade

import (
	"errors"
	"os"

	"github.com/nwverse/persona/server/internal/update"
)

// ReconcileNoAttemptPending finishes the residual cleanup of a controlled pending marker once the install journal
// has no active attempt (Inspect exposes a retired resolved attempt as NoAttempt). It is the single strict gate for
// the crash window between retiring the attempt and removing pending.json.
//
// It returns handled=true when the caller must stop the normal startup matching and return err (nil after a completed
// idempotent cleanup, ErrInstallState when the evidence is present but does not match). handled=false means the marker
// is not a NoAttempt residual this function owns and the caller keeps its ordinary boot flow.
//
// A retired attempt is cleaned only when its durable receipt proves a pre-commit rollback (never a commit
// confirmation), the running build is the saved FromBuild, and VerifyRestoredGroup proves the whole program group
// is the saved previous group. A ready marker or a retired attempt without such a receipt (committed then resolved)
// fails closed. A not-ready marker with no retired attempt is the unpublished reserve that never replaced programs;
// its historical idempotent cleanup is retained.
func ReconcileNoAttemptPending(status InstallStatus, updateDir string, p update.Pending, loadErr error, runningBuild int64) (bool, error) {
	if status.Phase() != NoAttempt() || p.ControlledAttempt == "" || loadErr != nil {
		return false, nil
	}
	id, err := ParseAttemptID(p.ControlledAttempt)
	if err != nil {
		return true, ErrInstallState
	}
	if status.resolvedAttempt != (AttemptID{}) {
		// The journal retired a concrete attempt. The marker must name that exact attempt and carry
		// a verifiable pre-commit rollback receipt, the saved build and a matching program group.
		// A mismatched id, a post-commit resolution, or any identity mismatch is ambiguous and fails
		// closed rather than cleaning a marker that may belong to another attempt.
		if !status.RetiredPreCommitRollback(id) || runningBuild != p.FromBuild || update.VerifyRestoredGroup(p) != nil {
			return true, ErrInstallState
		}
	} else {
		// No attempt was retired: the marker reserved an attempt before the intent was journaled and
		// no program was replaced. Retain the historical idempotent cleanup for that unpublished
		// reserve, and leave anything not in that shape to the ordinary boot flow.
		if p.ControlledReady || !p.RecoveryReady || runningBuild != p.FromBuild {
			return false, nil
		}
	}
	if err := os.Remove(update.PendingPath(updateDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return true, err
	}
	update.ClearDevelopmentAdoption(updateDir, p)
	return true, nil
}
