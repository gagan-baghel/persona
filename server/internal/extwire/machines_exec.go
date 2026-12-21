package extwire

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
)

// machines.exec bounds (schema/extension/machines.schema.json, #16741).
const (
	MachinesExecDefaultTimeoutMs   = 20000
	MachinesExecMaxTimeoutMs       = 60000
	MachinesExecDefaultOutputBytes = 16384
	MachinesExecMaxOutputBytes     = 65536
	MachinesExecMaxArgvItems       = 64
	MachinesExecMaxArgvBytes       = 4096
	MachinesExecMaxCommandRunes    = 1024
	MachinesExecMaxReasonRunes     = 200
)

// NodeMachinesExec is the node method the hub calls for machines.exec, announced as nodeproto.MachinesExec.
const NodeMachinesExec = "machines.exec"

// ValidateMachinesExecParams checks the bounds and the mutual exclusivity of machines.exec params (#16741), trimming
// machine_id in place. The manager, the hub and the node each hold a call to it, so a call that slips past one stops at
// the next; each answers a failure as invalid_params.
func ValidateMachinesExecParams(p *wire.MachinesExecParams) error {
	p.MachineID = wire.HubMachineID(strings.TrimSpace(string(p.MachineID)))
	if p.MachineID == "" {
		return errors.New("machine_id is required")
	}
	hasArgv := len(p.Argv) > 0
	hasCmd := p.Command != ""
	if hasArgv && hasCmd {
		return errors.New("argv and command are mutually exclusive")
	}
	if !hasArgv && strings.TrimSpace(p.Command) == "" {
		return errors.New("either argv or command is required")
	}
	if hasArgv {
		if len(p.Argv) > MachinesExecMaxArgvItems {
			return fmt.Errorf("argv has at most %d items", MachinesExecMaxArgvItems)
		}
		if p.Argv[0] == "" {
			return errors.New("argv[0] must not be empty")
		}
		totalBytes := 0
		for _, a := range p.Argv {
			if strings.IndexByte(a, 0) >= 0 {
				return errors.New("argv must not contain NUL bytes")
			}
			totalBytes += len(a)
		}
		if totalBytes > MachinesExecMaxArgvBytes {
			return fmt.Errorf("argv total length exceeds %d bytes", MachinesExecMaxArgvBytes)
		}
	}
	if hasCmd {
		if strings.IndexByte(p.Command, 0) >= 0 {
			return errors.New("command must not contain NUL bytes")
		}
		if utf8.RuneCountInString(p.Command) > MachinesExecMaxCommandRunes {
			return fmt.Errorf("command exceeds %d characters", MachinesExecMaxCommandRunes)
		}
	}
	if strings.IndexByte(p.Cwd, 0) >= 0 || len(p.Cwd) > 4096 {
		return errors.New("invalid cwd")
	}
	if p.TimeoutMs < 0 || p.TimeoutMs > MachinesExecMaxTimeoutMs {
		return fmt.Errorf("timeout_ms must be between 0 and %d", MachinesExecMaxTimeoutMs)
	}
	if p.MaxOutputBytes < 0 || p.MaxOutputBytes > MachinesExecMaxOutputBytes {
		return fmt.Errorf("max_output_bytes must be between 0 and %d", MachinesExecMaxOutputBytes)
	}
	if strings.IndexByte(p.Reason, 0) >= 0 || utf8.RuneCountInString(p.Reason) > MachinesExecMaxReasonRunes {
		return fmt.Errorf("reason exceeds %d characters", MachinesExecMaxReasonRunes)
	}
	return nil
}
