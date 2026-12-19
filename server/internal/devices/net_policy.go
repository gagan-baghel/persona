package devices

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/streams"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Tunnel policy, exposed-port tracking, net.dial and net.list (#18406).

var (
	// netExposedWait bounds the initial net.exposed call after a capable node connects.
	netExposedWait = 10 * time.Second
	// netAcceptWait bounds the manager's wait for a target node's net.accept answer (nodeproto.NetAcceptWaitSeconds).
	netAcceptWait = time.Duration(nodeproto.NetAcceptWaitSeconds) * time.Second
)

// normalizeNetPorts returns valid TCP ports (1–65535), sorted ascending and deduplicated.
func normalizeNetPorts(ports []int) []int {
	if len(ports) == 0 {
		return []int{}
	}
	out := make([]int, 0, len(ports))
	for _, p := range ports {
		if p >= 1 && p <= 65535 {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// forgetNetExposedLocked drops the machine's last reported exposed ports; m.mu is held.
func (m *Machine) forgetNetExposedLocked() {
	m.netExposed = nil
	m.netExposedRev++
}

// fetchNetExposed asks a newly connected node with NetTunnel capability for its exposed loopback ports.
func (m *Machine) fetchNetExposed(ctx context.Context, peer *rpc.Peer) {
	m.mu.Lock()
	if m.peer != peer {
		m.mu.Unlock()
		return
	}
	rev := m.netExposedRev
	m.mu.Unlock()

	ectx, cancel := context.WithTimeout(ctx, netExposedWait)
	defer cancel()
	var res nodeproto.NetExposed
	if err := peer.Call(ectx, nodeproto.MethodNetExposed, struct{}{}, &res); err != nil {
		if ctx.Err() == nil {
			m.d.logf("[%s] net.exposed: %v", m.cfg.ID, err)
		}
		return
	}
	m.setNetExposed(peer, rev, res.Ports, false)
}

// setNetExposed records the machine's exposed ports and cuts any live tunnels to ports dropped from the list.
// For an initial fetch (fromEvent false), a stale reply is ignored if a newer net.exposed event arrived first or the
// connection changed.
func (m *Machine) setNetExposed(peer *rpc.Peer, wantRev uint64, ports []int, fromEvent bool) {
	norm := normalizeNetPorts(ports)
	m.mu.Lock()
	if peer != nil && m.peer != peer {
		m.mu.Unlock()
		return
	}
	if !fromEvent && m.netExposedRev != wantRev {
		m.mu.Unlock()
		return
	}
	m.netExposed = norm
	m.netExposedRev++
	m.mu.Unlock()
	m.d.netCutUnexposed(m, norm)
}

// netTargetState reads a target machine's live connection peer, handshake info, and last reported exposed ports.
func (m *Machine) netTargetState() (peer *rpc.Peer, info proto.NodeInfo, exposed []int, connected bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	peer = m.peer
	info = m.info
	if !m.online || peer == nil || peer.Lost() {
		return nil, info, nil, false
	}
	select {
	case <-peer.Done():
		return nil, info, nil, false
	default:
	}
	return peer, info, slices.Clone(m.netExposed), true
}

// netIsPending reports whether m (or any of its physical aliases) is in the hub's pending list.
func (d *Devices) netIsPending(m *Machine, pending []string) bool {
	if m == nil || len(pending) == 0 {
		return false
	}
	for _, alias := range d.PhysicalAliases(m.cfg.ID) {
		if slices.Contains(pending, alias) {
			return true
		}
	}
	return false
}

// onNetDial validates a node's net.dial request in contract order, registers the tunnel before calling net.accept on
// the target, writes the audit row, and returns NetDialReply or an *rpc.Error with a nodeproto.NetCode.
func (m *Machine) onNetDial(ctx context.Context, params json.RawMessage) (any, error) {
	d := m.d
	fromResolved := d.machineByID(m.cfg.ID)
	if fromResolved == nil {
		fromResolved = m
	}
	fromMachine := fromResolved.cfg.ID

	var req nodeproto.NetDial
	unmarshalErr := json.Unmarshal(params, &req)
	targetID := strings.TrimSpace(string(req.Machine))
	toMachine := textfmt.Clip(targetID, 128)
	if toMachine == "" {
		toMachine = "unknown"
	}
	auditPort := 0
	if req.Port >= 1 && req.Port <= 65535 {
		auditPort = req.Port
	}
	var auditVia nodeproto.NetVia
	if req.Via.Valid() {
		auditVia = req.Via
	}

	refuseWithID := func(id nodeproto.NetTunnelID, code nodeproto.NetCode, msg string) (any, error) {
		d.netWriteRefusedAudit(m, id, fromMachine, toMachine, auditPort, auditVia, code, msg)
		return nil, &rpc.Error{Code: string(code), Message: msg}
	}
	refuse := func(code nodeproto.NetCode, msg string) (any, error) {
		return refuseWithID(nodeproto.NetTunnelID(randomHex(12)), code, msg)
	}

	// 1. Malformed request.
	if unmarshalErr != nil {
		return refuse(nodeproto.NetCodeBadRequest, "The tunnel request is malformed.")
	}
	if !strings.HasPrefix(string(req.ID), nodeproto.NetInitiatorPrefix) || len(req.ID) == len(nodeproto.NetInitiatorPrefix) {
		return refuse(nodeproto.NetCodeBadRequest, "The tunnel stream id must start with "+nodeproto.NetInitiatorPrefix+".")
	}
	if targetID == "" {
		return refuse(nodeproto.NetCodeBadRequest, "A target computer is required.")
	}
	if req.Port < 1 || req.Port > 65535 {
		return refuse(nodeproto.NetCodeBadRequest, fmt.Sprintf("Port %d is outside the valid TCP port range (1-65535).", req.Port))
	}
	if !req.Via.Valid() {
		return refuse(nodeproto.NetCodeBadRequest, fmt.Sprintf("Unknown tunnel caller %q.", req.Via))
	}
	if req.StreamVersion != nodeproto.NetStreamVersion {
		return refuse(nodeproto.NetCodeBadRequest, fmt.Sprintf("Unsupported tunnel stream version %d.", req.StreamVersion))
	}

	// 2. Asking computer policy (pending / pending unknown). A computer's trust label is no tunnel gate (#18462): a
	// tunnel only reaches ports the target exposes on its loopback.
	pending, err := d.PendingMachineIDs(ctx)
	if err != nil {
		return refuse(nodeproto.NetCodePending, "The hub has not confirmed which computers are pending; tunnels are refused until it does.")
	}
	if d.netIsPending(fromResolved, pending) || d.netIsPending(m, pending) {
		return refuse(nodeproto.NetCodePending, fmt.Sprintf("%s is waiting to be confirmed and cannot open tunnels.", fromResolved.name()))
	}

	// 3. Target computer lookup and policy.
	to := d.netTargetByID(targetID)
	if to == nil {
		return refuse(nodeproto.NetCodeUnknownMachine, fmt.Sprintf("No computer named %q is known to this manager.", targetID))
	}
	toMachine = to.cfg.ID
	fromUID := fromResolved.nodeUID()
	if fromUID == "" {
		fromUID = m.nodeUID()
	}
	toUID := to.nodeUID()
	if to == fromResolved || to == m || (fromUID != "" && fromUID == toUID) {
		return refuse(nodeproto.NetCodeSameComputer, fmt.Sprintf("%s cannot open a tunnel to itself.", fromResolved.name()))
	}
	if d.netIsPending(to, pending) {
		return refuse(nodeproto.NetCodePending, fmt.Sprintf("%s is waiting to be confirmed and cannot be reached by a tunnel.", to.name()))
	}
	toPeer, toInfo, toExposed, connected := to.netTargetState()
	if !connected {
		return refuse(nodeproto.NetCodeOffline, fmt.Sprintf("%s is offline and cannot be reached by a tunnel.", to.name()))
	}
	if !nodeHas(toInfo, nodeproto.NetTunnel) {
		return refuse(nodeproto.NetCodeOutdated, fmt.Sprintf("%s does not support tunnels yet; update Persona there.", to.name()))
	}

	// 4. Target exposed port check.
	if !slices.Contains(toExposed, req.Port) {
		return refuse(nodeproto.NetCodeNotExposed, fmt.Sprintf("Port %d is not exposed on %s.", req.Port, to.name()))
	}

	// 5. Limits and registration before calling net.accept so early bytes from the target are relayed.
	startedAt := time.Now().UTC()
	tun, limCode, limMsg := d.net.register(m, to, req.ID, req.Port, req.Via, startedAt)
	if limCode != "" {
		return refuse(limCode, limMsg)
	}
	d.net.mu.Lock()
	tun.fromMachine = fromMachine
	d.net.mu.Unlock()

	acceptCtx, cancel := context.WithTimeout(ctx, netAcceptWait)
	var reply nodeproto.NetAcceptReply
	err = toPeer.Call(acceptCtx, nodeproto.MethodNetAccept, nodeproto.NetAccept{
		ID:            tun.toID,
		Port:          req.Port,
		From:          nodeproto.NetMachineID(fromMachine),
		Tunnel:        tun.id,
		StreamVersion: nodeproto.NetStreamVersion,
	}, &reply)
	cancel()

	// Check if a policy or disconnect cut retired this tunnel while net.accept was in flight.
	d.net.mu.Lock()
	cutDuringDial := tun.cutDuringDial
	cutCode, cutErr := tun.endCode, tun.endErr
	d.net.mu.Unlock()
	if cutDuringDial {
		return refuseWithID(tun.id, cutCode, cutErr)
	}

	if err != nil {
		d.net.mu.Lock()
		d.net.removeLocked(tun)
		tun.ended = true
		d.net.mu.Unlock()

		var re *rpc.Error
		if errors.As(err, &re) && (re.Code == string(nodeproto.NetCodeNotExposed) || re.Code == string(nodeproto.NetCodePortClosed)) {
			msg := strings.TrimSpace(re.Message)
			if msg == "" {
				if re.Code == string(nodeproto.NetCodeNotExposed) {
					msg = fmt.Sprintf("Port %d is not exposed on %s.", req.Port, to.name())
				} else {
					msg = fmt.Sprintf("Nothing is listening on port %d on %s.", req.Port, to.name())
				}
			}
			return refuseWithID(tun.id, nodeproto.NetCode(re.Code), msg)
		}
		if !errors.As(err, &re) {
			to.queueNote(streams.EventClose, netCloseParams(tun.toID, string(nodeproto.NetCodeFailed)))
		}
		msg := fmt.Sprintf("Failed to open tunnel to %s:%d: %v", to.name(), req.Port, err)
		if errors.Is(err, context.DeadlineExceeded) {
			msg = fmt.Sprintf("Timed out waiting for %s to accept the tunnel to port %d.", to.name(), req.Port)
		}
		return refuseWithID(tun.id, nodeproto.NetCodeFailed, msg)
	}

	if reply.StreamVersion != nodeproto.NetStreamVersion {
		d.net.mu.Lock()
		d.net.removeLocked(tun)
		tun.ended = true
		d.net.mu.Unlock()
		to.queueNote(streams.EventClose, netCloseParams(tun.toID, string(nodeproto.NetCodeOutdated)))
		return refuseWithID(tun.id, nodeproto.NetCodeOutdated, fmt.Sprintf("%s did not negotiate tunnel stream version %d; update Persona there.", to.name(), nodeproto.NetStreamVersion))
	}

	// Mark accepted before writing the open audit row so any concurrent cut from here on ends the open row instead of
	// treating it as a refusal.
	d.net.mu.Lock()
	if tun.cutDuringDial {
		code, msg := tun.endCode, tun.endErr
		d.net.mu.Unlock()
		return refuseWithID(tun.id, code, msg)
	}
	tun.accepted = true
	d.net.mu.Unlock()

	d.netWriteOpenAudit(m, tun)

	var endPayload *netAuditEnd
	d.net.mu.Lock()
	tun.auditOpen = true
	if tun.ended && !tun.auditEnded {
		tun.auditEnded = true
		p := tun.endSnapshotLocked()
		endPayload = &p
	}
	d.net.mu.Unlock()
	if endPayload != nil {
		d.netEndAudit(*endPayload)
	}

	return nodeproto.NetDialReply{
		Tunnel:        tun.id,
		StreamVersion: nodeproto.NetStreamVersion,
	}, nil
}

// onNetList answers a computer's net.list request with the manager's other confirmed computers, sorted by id.
func (m *Machine) onNetList(ctx context.Context, _ json.RawMessage) (any, error) {
	d := m.d
	fromResolved := d.machineByID(m.cfg.ID)
	if fromResolved == nil {
		fromResolved = m
	}
	pending, err := d.PendingMachineIDs(ctx)
	if err != nil {
		return nil, &rpc.Error{Code: string(nodeproto.NetCodePending), Message: "The hub has not confirmed which computers are pending; tunnel peers cannot be listed until it does."}
	}
	if d.netIsPending(fromResolved, pending) || d.netIsPending(m, pending) {
		return nil, &rpc.Error{Code: string(nodeproto.NetCodePending), Message: fmt.Sprintf("%s is waiting to be confirmed and cannot list tunnel peers.", fromResolved.name())}
	}

	fromUID := fromResolved.nodeUID()
	if fromUID == "" {
		fromUID = m.nodeUID()
	}
	out := nodeproto.NetList{
		Self:      nodeproto.NetMachineID(fromResolved.cfg.ID),
		Computers: []nodeproto.NetComputer{},
	}
	for _, other := range d.machinesNow() {
		if other == fromResolved || other == m {
			continue
		}
		if otherUID := other.nodeUID(); fromUID != "" && fromUID == otherUID {
			continue
		}
		if d.netIsPending(other, pending) {
			continue
		}
		_, _, exposed, online := other.netTargetState()
		ports := []int{}
		if online && len(exposed) > 0 {
			ports = exposed
		}
		out.Computers = append(out.Computers, nodeproto.NetComputer{
			ID:     nodeproto.NetMachineID(other.cfg.ID),
			Name:   other.name(),
			Online: online,
			Ports:  ports,
		})
	}
	slices.SortFunc(out.Computers, func(a, b nodeproto.NetComputer) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

// netTargetByID finds a tunnel's target computer. The CLI lower-cases the id it is given (parseNetMachineArg) while
// machine ids taken from host names can be upper case (#30064), so after an exact match it takes the one computer
// whose id matches ignoring case; two such computers are ambiguous and match neither.
func (d *Devices) netTargetByID(id string) *Machine {
	if m := d.machineByID(id); m != nil {
		return m
	}
	var found *Machine
	for _, m := range d.fleetAll() {
		if !strings.EqualFold(m.cfg.ID, id) {
			continue
		}
		if found != nil && found.cfg.ID != m.cfg.ID {
			return nil
		}
		if found == nil {
			found = d.machineByID(m.cfg.ID)
		}
	}
	return found
}
