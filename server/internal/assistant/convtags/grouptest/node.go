package grouptest

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/ports"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// One node's inventory on the real manager boundary. Nothing here implements an
// assistant route or a tool. A non-fleet manager publishes pending questions on Snapshot.
type Node struct {
	Machine string
	Rows    []proto.Session
	Cards   chan proto.Interaction
}

func Inventory(machine string, ids ...string) *Node {
	n := &Node{Machine: machine, Cards: make(chan proto.Interaction, 16)}
	for _, id := range ids {
		n.Rows = append(n.Rows, proto.Session{MachineID: machine, SessionID: id, Cwd: "/home/u/.persona/assistant", Title: id, Status: proto.StatusIdle, Assistant: true})
	}
	return n
}
func (n *Node) Hello(context.Context) (w.Hello, error) {
	return w.Hello{Locale: "en", Assistant: w.Placement{MachineID: n.Machine, Machines: []string{n.Machine}}}, nil
}
func (n *Node) DeviceCall(_ context.Context, p w.DeviceCall) (json.RawMessage, error) {
	switch p.Method {
	case w.DeviceDevicesList:
		return json.Marshal(map[string]any{"devices": []w.Device{{ID: n.Machine, Name: n.Machine, Home: "/home/u", Kind: "local", Online: true, Reachable: true}}})
	case w.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": n.Rows})
	case w.DeviceSessionGet, devicewire.MethodSessionsExists:
		var in struct {
			ID string `json:"session_id"`
		}
		if err := json.Unmarshal(p.Params, &in); err != nil {
			return nil, err
		}
		for _, s := range n.Rows {
			if s.SessionID == in.ID {
				return json.Marshal(map[string]any{"session": s, "ok": true, "exists": true})
			}
		}
		return json.RawMessage(`{"ok":false,"exists":false}`), nil
	}
	return json.RawMessage(`{}`), nil
}
func (n *Node) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (n *Node) AppCall(context.Context, w.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (n *Node) NotifyRequest(context.Context, w.NotifyRequest) (w.NotifyResult, error) {
	return w.NotifyResult{OK: true}, nil
}
func (n *Node) Broadcast(context.Context, w.Broadcast) {}
func (n *Node) Snapshot(_ context.Context, s w.Snapshot) (w.SnapshotResult, error) {
	for _, ix := range s.Interactions {
		if ix.ToolName == "conversation_tags_set" {
			select {
			case n.Cards <- ix:
			default:
			}
		}
	}
	return w.SnapshotResult{}, nil
}
func (n *Node) InboxChanged(context.Context, w.InboxChanged) {}
func (n *Node) Tell(string, any) error                       { return nil }

// The fleet routes decorate the inventory owned by Devices (rather than the hub RPC).
type fleet struct {
	*devices.Devices
	n       *Node
	aliases []string
}

func (d fleet) Has(id string) bool         { return id == d.n.Machine }
func (d fleet) Canonical(id string) string { return id }
func (d fleet) PhysicalAliases(id string) []string {
	if id == d.n.Machine && len(d.aliases) > 0 {
		return slices.Clone(d.aliases)
	}
	return []string{id}
}
func (d fleet) List() []devices.Summary {
	return []devices.Summary{{ID: d.n.Machine, Name: d.n.Machine, Home: "/home/u", Online: true, Reachable: true}}
}
func (d fleet) Summary(id string) (devices.Summary, bool) { v := d.List()[0]; return v, id == v.ID }
func (d fleet) ConnectedNodeIDs() []string                { return []string{d.n.Machine} }
func (d fleet) Sessions(id string) ([]proto.Session, bool) {
	return slices.Clone(d.n.Rows), id == d.n.Machine
}
func (d fleet) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	if !d.Has(id) {
		return dst, false
	}
	return append(dst, d.n.Rows...), true
}
func (d fleet) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	if !d.Has(id) {
		return nil, false
	}
	var out []proto.Session
	for _, s := range d.n.Rows {
		if keep(&s) {
			out = append(out, s)
		}
	}
	return out, true
}
func (d fleet) Session(id, sid string) (proto.Session, bool) {
	if d.Has(id) {
		for _, s := range d.n.Rows {
			if s.SessionID == sid {
				return s, true
			}
		}
	}
	return proto.Session{}, false
}
func (d fleet) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	return d.n.DeviceCall(ctx, w.DeviceCall{Device: id, Method: method, Params: params})
}

// Fleet exposes this inventory through the same indexed views as a manager's real Devices.
func (n *Node) Fleet(aliases ...string) ports.Devices {
	return fleet{Devices: devices.New(devices.Options{}), n: n, aliases: aliases}
}
