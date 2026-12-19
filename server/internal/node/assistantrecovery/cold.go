package assistantrecovery

import "github.com/nwverse/persona/server/internal/proto"

// ColdState is the subset of session state the cold-restart identity reconstruction reads. A zero value means no
// session state is available.
type ColdState struct {
	launcher    string
	model       string
	effort      string
	fingerprint string
	has         bool
}

// NewColdState builds the session-state projection.
func NewColdState(launcher, model, effort, fingerprint string, has bool) ColdState {
	return ColdState{launcher: launcher, model: model, effort: effort, fingerprint: fingerprint, has: has}
}

// ReconstructCold restores the original configured execution identity from a persisted marker when the in-memory hold
// did not survive a restart. Recovery sends may have overwritten the session's current model and effort, so the
// marker's own choice is authoritative; older records fall back to the session state only while it still names the
// original model. It returns the reconstructed choice, its launcher and whether the asked request is a different
// choice (or comes from another launcher).
func ReconstructCold(marker *proto.ModelRecovery, asked Choice, launcher string, state ColdState) (choice Choice, oldLauncher string, newChoice bool) {
	from := markerFrom(marker)
	choice = NewChoice(from, asked.Effort(), asked.UseEffort(), asked.Fingerprint())
	if marker != nil && marker.Choice != nil {
		choice = NewChoice(marker.From, marker.Choice.Effort, marker.Choice.UseEffort, marker.Choice.Fingerprint)
		oldLauncher = marker.Choice.Launcher
	} else if state.has {
		oldLauncher = state.launcher
		if state.model == from {
			choice = NewChoice(from, state.effort, state.fingerprint != "", state.fingerprint)
		}
	}
	newChoice = !SameChoice(asked, choice) || oldLauncher != "" && oldLauncher != launcher
	return choice, oldLauncher, newChoice
}

func markerFrom(r *proto.ModelRecovery) string {
	if r == nil {
		return ""
	}
	return r.From
}
