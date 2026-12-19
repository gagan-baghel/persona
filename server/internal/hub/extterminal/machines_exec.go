package extterminal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Machines is what machines.exec reads of the hub's computers.
type Machines struct {
	owner   func(id string) (owner string, known bool)
	pending func(id string) bool
	machine func(id string) (Machine, bool)
}

// NewMachines reads the hub's computers through owner (the manager a computer belongs to, and whether the hub has a
// record of it), pending (the owner has not confirmed it yet) and machine (the computer connected to this hub, if it is).
func NewMachines(owner func(string) (string, bool), pending func(string) bool, machine func(string) (Machine, bool)) Machines {
	return Machines{owner: owner, pending: pending, machine: machine}
}

// Machine is one computer connected to the hub.
type Machine struct {
	id     string
	online bool
	has    func(capability string) bool
	call   func(ctx context.Context, method string, params, out any) error
}

// NewMachine is computer id, online or not, with its node's capabilities (has) and its calls (call).
func NewMachine(id string, online bool, has func(string) bool, call func(context.Context, string, any, any) error) Machine {
	return Machine{id: id, online: online, has: has, call: call}
}

// MachinesExec handles extwire.HubMachinesExec for extension extID of manager caller (#16741). The manager has checked
// the machines.exec permission and the owner approved the command on a card before it calls; this holds the params to
// their bounds again and refuses another manager's computer, one the owner has not confirmed, an offline one and a node
// without machines.exec, then runs it there.
func MachinesExec(ctx context.Context, extID string, raw json.RawMessage, caller string, ms Machines) (wire.MachinesExecResult, error) {
	var none wire.MachinesExecResult
	invalid := func(msg string) error { return &rpc.Error{Code: "invalid_params", Message: msg} }
	if extID == "" {
		return none, invalid("extension id is required")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return none, invalid("params are required")
	}
	var p wire.MachinesExecParams
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return none, invalid(err.Error())
	}
	if err := extwire.ValidateMachinesExecParams(&p); err != nil {
		return none, invalid(err.Error())
	}
	otherManager := &rpc.Error{Code: "other_manager", Message: "this extension's manager does not own it"}
	pending := &rpc.Error{Code: "machine_pending", Message: "computer is pending owner confirmation"}
	outdated := &rpc.Error{Code: proto.CodeNodeOutdated, Message: "node does not support machines.exec; upgrade the node"}
	id := string(p.MachineID)
	if owner, known := ms.owner(id); known && owner != caller {
		return none, otherManager
	}
	if ms.pending(id) {
		return none, pending
	}
	m, ok := ms.machine(id)
	if !ok {
		return none, &rpc.Error{Code: "not_found", Message: "unknown machine"}
	}
	if owner, _ := ms.owner(m.id); owner != caller {
		return none, otherManager
	}
	switch {
	case ms.pending(m.id):
		return none, pending
	case !m.online:
		return none, &rpc.Error{Code: "machine_offline", Message: "computer is offline"}
	case !m.has(nodeproto.MachinesExec):
		return none, outdated
	}
	p.MachineID = wire.HubMachineID(m.id)
	timeout := time.Duration(p.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = extwire.MachinesExecDefaultTimeoutMs * time.Millisecond
	}
	// Headroom past the command's own timeout, so the node answers timed_out rather than the call failing.
	callCtx, cancel := context.WithTimeout(ctx, timeout+5*time.Second)
	defer cancel()
	var res wire.MachinesExecResult
	if err := m.call(callCtx, extwire.NodeMachinesExec, p, &res); err != nil {
		var re *rpc.Error
		if errors.As(err, &re) && strings.HasPrefix(re.Message, "unknown method") {
			return none, outdated
		}
		return none, err
	}
	if res.MachineID == "" {
		res.MachineID = p.MachineID
	}
	return res, nil
}
