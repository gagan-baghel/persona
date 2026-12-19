package devices

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

const terminalOutputCallLimit = 2 * time.Second

var errReservedTerminalOutput = &rpc.Error{
	Code: "forbidden", Message: "terminal output admission requires the hub's dedicated call",
}

// terminalOutput forwards the Hub's decision once, on the exact Node peer selected by the Hub's
// connection snapshot. The generic call path may wait for a Node or retry onto a new one.
func (d *Devices) terminalOutput(ctx context.Context, p devicewire.TerminalOutputCall) (devicewire.TerminalOutputGranted, error) {
	var out devicewire.TerminalOutputGranted
	if p.ConnectedAt.IsZero() || (p.Grant == nil) == (p.Lease == nil) {
		return out, &rpc.Error{Code: bus.CodeInvalidParams, Message: "terminal output requires a connection and one operation"}
	}
	method := devicewire.MethodTerminalOutputUpdate
	var params any
	var lease devicewire.TerminalOutputLeaseUpdate
	if p.Grant != nil {
		grant := *p.Grant
		method, params = devicewire.MethodTerminalOutputGrant, grant
		lease = devicewire.TerminalOutputLeaseUpdate{
			MachineID: grant.MachineID, SessionID: grant.SessionID, WatchID: grant.WatchID, Nonce: grant.Nonce, Proof: grant.Proof,
		}
	} else {
		lease = *p.Lease
		params = lease
	}
	machineID := lease.MachineID.String()
	m := d.machineByID(machineID)
	if m == nil || m.cfg.ID != machineID {
		return out, &rpc.Error{Code: devicewire.CodeNoDevice, Message: "terminal output requires the canonical machine"}
	}
	peer := m.terminalOutputPeer(p.ConnectedAt)
	if peer == nil {
		return out, wireError(errOffline)
	}
	epoch, live := peer.TransportEpoch()
	if !live {
		return out, wireError(errOffline)
	}
	conn := rpc.ConnContext(ctx)
	call, cancel := context.WithTimeout(ctx, terminalOutputCallLimit)
	defer cancel()
	err := peer.Call(call, method, params, &out)
	now, live := peer.TransportEpoch()
	current := live && now == epoch && m.terminalOutputPeer(p.ConnectedAt) == peer && conn.Err() == nil
	// A missing response can still mean that the Node admitted or renewed the viewer.
	var refused *rpc.Error
	if !lease.Revoke && (out.Admitted || err != nil && !errors.Is(err, rpc.ErrNotSent) && !errors.As(err, &refused)) {
		lease.Revoke = true
		if err != nil || !current {
			go revokeTerminalOutput(peer, epoch, lease)
		} else {
			revokeTerminalOutputOnBusLoss(conn, peer, epoch, lease)
		}
	}
	if err != nil {
		return devicewire.TerminalOutputGranted{}, wireError(err)
	}
	if !current {
		return devicewire.TerminalOutputGranted{}, wireError(rpc.ErrDropped)
	}
	return out, nil
}

func (m *Machine) terminalOutputPeer(connectedAt time.Time) *rpc.Peer {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.online || !connectedAt.Equal(m.connectedAt) || m.info.UpdateDraining != nil ||
		m.updateHandoff || m.isSwitchingLocked() || time.Now().Before(m.reloadUntil) {
		return nil
	}
	return m.peer
}

// The Hub's WS cleanup cannot reach the Manager across a lost bus. Each successful renewal is
// covered until its lease expires. Revocation with the same proof is idempotent.
func revokeTerminalOutputOnBusLoss(conn context.Context, peer *rpc.Peer, epoch uint64, lease devicewire.TerminalOutputLeaseUpdate) {
	if conn.Done() == nil {
		return
	}
	covered, cancel := context.WithTimeout(conn, devicewire.TerminalOutputLease)
	context.AfterFunc(covered, func() {
		defer cancel()
		if conn.Err() != nil {
			revokeTerminalOutput(peer, epoch, lease)
		}
	})
}

func revokeTerminalOutput(peer *rpc.Peer, epoch uint64, lease devicewire.TerminalOutputLeaseUpdate) {
	if now, live := peer.TransportEpoch(); !live || now != epoch {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), terminalOutputCallLimit)
	defer cancel()
	_ = peer.Call(ctx, devicewire.MethodTerminalOutputUpdate, lease, nil)
}
