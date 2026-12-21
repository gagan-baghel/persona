package capabilitymatrix

import "github.com/nwverse/persona/server/internal/assistantwire"

const (
	// SettingKey is the opt-in setting that controls client exposure of the matrix.
	SettingKey = assistantwire.CapabilityMatrixSettingKey
	// DefaultEnabled keeps the matrix absent until a future composition root explicitly enables it.
	DefaultEnabled = false
)

// Build computes the shared client contract from an already-known snapshot without reading
// or changing live state. Row order and reason codes are stable; the overall state is the most severe row state.
func Build(s assistantwire.CapabilityMatrixSnapshot) assistantwire.CapabilityMatrix {
	rows := []assistantwire.CapabilityMatrixEntry{
		row(assistantwire.CapabilityMatrixModel, s.ModelConfigured, assistantwire.CapabilityMatrixBlocked,
			assistantwire.CapabilityMatrixNoModel, assistantwire.CapabilityMatrixConfigureModel, false),
		row(assistantwire.CapabilityMatrixLauncher, s.LauncherInstalled, assistantwire.CapabilityMatrixBlocked,
			assistantwire.CapabilityMatrixNoLauncher, assistantwire.CapabilityMatrixInstallLauncher, false),
		row(assistantwire.CapabilityMatrixHub, s.HubOnline, assistantwire.CapabilityMatrixDegraded,
			assistantwire.CapabilityMatrixHubOffline, assistantwire.CapabilityMatrixReconnectHub, s.WorkQueued && !s.HubOnline),
		row(assistantwire.CapabilityMatrixPush, s.PushEnabled, assistantwire.CapabilityMatrixDegraded,
			assistantwire.CapabilityMatrixPushDisabled, assistantwire.CapabilityMatrixEnablePush, false),
		row(assistantwire.CapabilityMatrixChannel, s.ChannelConnected, assistantwire.CapabilityMatrixDegraded,
			assistantwire.CapabilityMatrixNoChannel, assistantwire.CapabilityMatrixConnectChannel, false),
	}
	state := assistantwire.CapabilityMatrixOK
	for _, entry := range rows {
		if entry.State == assistantwire.CapabilityMatrixDegraded {
			state = assistantwire.CapabilityMatrixDegraded
		}
		if entry.State == assistantwire.CapabilityMatrixBlocked {
			state = assistantwire.CapabilityMatrixBlocked
			break
		}
	}
	return assistantwire.CapabilityMatrix{Version: assistantwire.CapabilityMatrixVersion, State: state, Capabilities: rows}
}

func row(id assistantwire.CapabilityMatrixID, ready bool, failureState assistantwire.CapabilityMatrixState,
	code assistantwire.CapabilityMatrixReason, next assistantwire.CapabilityMatrixAction, queued bool,
) assistantwire.CapabilityMatrixEntry {
	if ready {
		return assistantwire.CapabilityMatrixEntry{ID: id, State: assistantwire.CapabilityMatrixOK}
	}
	return assistantwire.CapabilityMatrixEntry{ID: id, State: failureState, Code: code, Next: next, Queued: queued}
}
