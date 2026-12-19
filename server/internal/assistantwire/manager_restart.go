package assistantwire

import "github.com/nwverse/persona/server/internal/buswire"

const (
	CapabilityManagerRestart = "manager_restart_v1"
	MethodManagerRestart     = "manager.restart"
	CodeNotSupervised        = "not_supervised"
)

// ManagerRestartMethod asks the selected manager's process to exit under its supervisor.
var ManagerRestartMethod = buswire.Method[buswire.None, buswire.None]{Name: MethodManagerRestart}

// ManagerRestartResponse confirms that a restart was requested. Mode is the manager's deployment mode.
type ManagerRestartResponse struct {
	OK      bool   `json:"ok"`
	Manager string `json:"manager"`
	Mode    string `json:"mode"`
}
