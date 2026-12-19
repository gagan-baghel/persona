package assistant

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/rpc"
)

func managerRestartSupervised(id, deploy string, pid int) bool {
	if deploy == "child" { // only the hub stops its own child
		return false
	}
	if identity.HasServiceSupervisor() || deploy == "docker" && pid == 1 {
		return true
	}
	// The installed launch agents are KeepAlive. Matching the label excludes Terminal and unrelated services.
	label := os.Getenv("XPC_SERVICE_NAME")
	return deploy == DeployService && (label == managerconf.LaunchdLabel(id) || label == compat.LegacyManagerLabel(id))
}

// answerFromHub keeps process control on the authenticated Hub connection. Local extension calls use answer.
func (b *BusHub) answerFromHub(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if method != assistantwire.MethodManagerRestart {
		return b.answer(ctx, method, params)
	}
	if b.opts.StopForRestart == nil {
		return nil, &rpc.Error{Code: assistantwire.CodeNotSupervised, Message: i18n.T(i18n.En, "hub-manager_restart.not_supervised")}
	}
	time.AfterFunc(300*time.Millisecond, b.opts.StopForRestart) // allow the restart receipt to leave the bus first
	return buswire.None{}, nil
}
