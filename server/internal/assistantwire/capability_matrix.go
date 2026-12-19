package assistantwire

const (
	// RouteCapabilityMatrix reads the assistant's current capability matrix.
	RouteCapabilityMatrix = "GET /api/v1/assistant/capability-matrix"
	// CapabilityMatrixSettingKey is the default-off opt-in for client exposure.
	CapabilityMatrixSettingKey = "assistant.capability_matrix"
	// CapabilityMatrixVersion is the additive wire contract version.
	CapabilityMatrixVersion = 1
)

func init() { Routes = append(Routes, RouteCapabilityMatrix) }

// NotifyPushReadyResult is AppNotify/NotifyPushReady's read-only readiness answer.
type NotifyPushReadyResult struct {
	Enabled bool `json:"enabled"`
}

// CapabilityMatrixSnapshot is the already-known adapter input. It deliberately contains only
// readiness facts, never configuration values, endpoint addresses, credentials or error text.
// The zero value describes a new installation with none of the five capabilities ready.
type CapabilityMatrixSnapshot struct {
	ModelConfigured   bool `json:"model_configured"`
	LauncherInstalled bool `json:"launcher_installed"`
	HubOnline         bool `json:"hub_online"`
	PushEnabled       bool `json:"push_enabled"`
	ChannelConnected  bool `json:"channel_connected"`
	WorkQueued        bool `json:"work_queued"`
}

// CapabilityMatrixState is the server-decided state of one capability or of the whole matrix.
type CapabilityMatrixState string

const (
	// CapabilityMatrixOK means the capability is ready to use.
	CapabilityMatrixOK CapabilityMatrixState = "ok"
	// CapabilityMatrixDegraded means the capability is limited or waiting, without blocking the whole assistant.
	CapabilityMatrixDegraded CapabilityMatrixState = "degraded"
	// CapabilityMatrixBlocked means the capability needs setup before it can work.
	CapabilityMatrixBlocked CapabilityMatrixState = "blocked"
)

// Valid reports whether s is a known capability matrix state.
func (s CapabilityMatrixState) Valid() bool {
	switch s {
	case CapabilityMatrixOK, CapabilityMatrixDegraded, CapabilityMatrixBlocked:
		return true
	}
	return false
}

// CapabilityMatrixID identifies one row of the capability matrix.
type CapabilityMatrixID string

const (
	CapabilityMatrixModel    CapabilityMatrixID = "model"
	CapabilityMatrixLauncher CapabilityMatrixID = "launcher"
	CapabilityMatrixHub      CapabilityMatrixID = "hub"
	CapabilityMatrixPush     CapabilityMatrixID = "push"
	CapabilityMatrixChannel  CapabilityMatrixID = "channel"
)

// CapabilityMatrixReason is a stable, non-sensitive explanation of a non-ok row.
type CapabilityMatrixReason string

const (
	CapabilityMatrixNoModel      CapabilityMatrixReason = "no_model"
	CapabilityMatrixNoLauncher   CapabilityMatrixReason = "no_launcher"
	CapabilityMatrixHubOffline   CapabilityMatrixReason = "hub_offline"
	CapabilityMatrixPushDisabled CapabilityMatrixReason = "push_disabled"
	CapabilityMatrixNoChannel    CapabilityMatrixReason = "no_channel"
)

// CapabilityMatrixAction identifies the client-owned next step for a non-ok row.
// Clients localize the step; the wire carries no raw configuration or error text.
type CapabilityMatrixAction string

const (
	CapabilityMatrixConfigureModel  CapabilityMatrixAction = "configure_model"
	CapabilityMatrixInstallLauncher CapabilityMatrixAction = "install_launcher"
	CapabilityMatrixReconnectHub    CapabilityMatrixAction = "reconnect_hub"
	CapabilityMatrixEnablePush      CapabilityMatrixAction = "enable_push"
	CapabilityMatrixConnectChannel  CapabilityMatrixAction = "connect_channel"
)

// CapabilityMatrixEntry is one capability's server-decided state. Queued is set only when work is waiting for the hub.
type CapabilityMatrixEntry struct {
	ID     CapabilityMatrixID     `json:"id"`
	State  CapabilityMatrixState  `json:"state"`
	Code   CapabilityMatrixReason `json:"code,omitempty"`
	Next   CapabilityMatrixAction `json:"next,omitempty"`
	Queued bool                   `json:"queued,omitempty"`
}

// CapabilityMatrix is a read-only snapshot for clients. State is the most severe row state:
// blocked, then degraded, then ok. Rows have a stable order and carry no secret-bearing source fields.
type CapabilityMatrix struct {
	Version      int                     `json:"version"`
	State        CapabilityMatrixState   `json:"state"`
	Capabilities []CapabilityMatrixEntry `json:"capabilities"`
}
