package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	machineprobe "github.com/nwverse/persona/server/internal/machineops/probe"
	"github.com/nwverse/persona/server/internal/proto"
)

type machineProcsOps struct {
	inspect    func(context.Context, int) (proto.MachineProcess, bool, string, error)
	sendSignal func(int, string) error
}

func init() {
	nodeRPC(proto.MethodMachineProcessKill, (*Node).machineProcessKill)
}

// machineProcessKill handles machine.process.kill with strict ownership and
// Persona self-protection guardrails.
func (n *Node) machineProcessKill(ctx context.Context, params json.RawMessage) (any, error) {
	var p proto.MachineProcessKillParams
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, errors.New("bad machine.process.kill params")
	}
	sig := strings.ToUpper(strings.TrimSpace(p.Signal))
	switch sig {
	case "SIGTERM", "SIGKILL":
	default:
		return nil, refusal(proto.CodeInvalidSignal, "signal must be SIGTERM or SIGKILL", map[string]any{"signal": p.Signal})
	}
	if p.PID <= 1 {
		return nil, refusal(proto.CodeProcessProtected, "refusing to signal system or invalid PID", map[string]any{"pid": p.PID, "reason": "system_pid"})
	}

	ops := n.machineProcs
	if ops == nil {
		ops = &machineProcsOps{inspect: machineprobe.InspectProcess, sendSignal: osSendProcessSignal}
	}
	target, supported, unsupported, err := ops.inspect(ctx, p.PID)
	if err != nil {
		return nil, err
	}
	if !supported {
		return nil, refusal(proto.CodeProcessUnsupported, unsupported, nil)
	}

	if target.PID == 0 {
		return nil, refusal(proto.CodeProcessNotFound, fmt.Sprintf("process %d was not found", p.PID), map[string]any{"pid": p.PID})
	}

	if !target.Owned {
		return nil, refusal(proto.CodeProcessNotOwned, fmt.Sprintf("process %d is owned by another user", p.PID), map[string]any{"pid": p.PID})
	}

	if reason := target.ProtectedReason; reason != "" {
		return nil, refusal(proto.CodeProcessProtected, fmt.Sprintf("process %d is protected (%s)", p.PID, reason), map[string]any{"pid": p.PID, "reason": reason})
	}

	if err := ops.sendSignal(p.PID, sig); err != nil {
		if errors.Is(err, os.ErrProcessDone) || strings.Contains(strings.ToLower(err.Error()), "no such process") {
			return nil, refusal(proto.CodeProcessNotFound, fmt.Sprintf("process %d has already exited", p.PID), map[string]any{"pid": p.PID})
		}
		if errors.Is(err, os.ErrPermission) {
			return nil, refusal(proto.CodeProcessNotOwned, fmt.Sprintf("permission denied signaling process %d", p.PID), map[string]any{"pid": p.PID})
		}
		return nil, err
	}
	return proto.MachineProcessKillResult{
		PID:    p.PID,
		Signal: sig,
		Sent:   true,
	}, nil
}
