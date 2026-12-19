package node

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"net"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	terminalFrameEvent      = "terminal.frame"
	terminalOutputOpen      = "terminal.output.open"
	terminalOutputFrameMax  = 256 << 10
	terminalOutputQueueMax  = 1 << 20
	terminalOutputQueueSize = 64
	terminalOutputViewerMax = 64
	terminalOutputNonceMax  = 16 << 10
)

// Only a negotiated streaming watch on the current Manager transport may carry local output.
type localTermWatch struct {
	id        devicewire.TerminalOutputWatchID
	machineID string
	conn      context.Context
	epoch     uint64
	revoked   bool // guarded by localTermOutput.mu
}

func (w *localTermWatch) live(machineID string, epoch uint64) bool {
	return w != nil && !w.revoked && w.machineID == machineID && w.epoch == epoch && w.conn.Err() == nil
}

func (n *Node) terminalOutputWatch(ctx context.Context, watchID devicewire.TerminalOutputWatchID) *localTermWatch {
	if !devicewire.ValidTerminalOutputSecret(string(watchID)) || n.peer == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	epoch, live := n.peer.TransportEpoch()
	conn := rpc.ConnContext(ctx)
	if !live || n.machineID == "" || conn.Err() != nil {
		return nil
	}
	return &localTermWatch{id: watchID, machineID: n.machineID, conn: conn, epoch: epoch}
}

type localTermOutput struct {
	mu      sync.Mutex
	viewers map[string]*localTermViewer
	// Keep reservations for the lifetime of the Node connection. A delayed grant
	// must never attach to a different socket that reused its nonce.
	used map[string]struct{}
}

// Mutable fields are guarded by localTermOutput.mu. Proof and watch are set once
// on admission and published to the reader by closing ready.
type localTermViewer struct {
	nonce     string
	machineID string
	epoch     uint64
	ctx       context.Context
	cancel    context.CancelFunc
	ready     chan struct{}
	frames    chan []byte
	watch     *localTermWatch
	proof     string
	deadline  time.Time
	timer     *time.Timer
	queued    int
	size      int
}

// reserveTerminalOutput is available only while the Manager has installed a
// compatible watch. The local socket only reserves a nonce until a grant arrives.
func (n *Node) reserveTerminalOutput(ctx context.Context, nonce string) *localTermViewer {
	if !devicewire.ValidTerminalOutputSecret(nonce) || n.peer == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	o := &n.termOutput
	o.mu.Lock()
	defer o.mu.Unlock()
	epoch, live := n.peer.TransportEpoch()
	if !live || ctx.Err() != nil || n.reload.terminalOutputPaused() {
		return nil
	}
	for _, s := range n.terms {
		if s.output.live(n.machineID, epoch) {
			return o.reserveLocked(ctx, nonce, n.machineID, epoch)
		}
	}
	return nil
}

func (o *localTermOutput) reserveLocked(ctx context.Context, nonce, machineID string, epoch uint64) *localTermViewer {
	if _, used := o.used[nonce]; used || len(o.used) >= terminalOutputNonceMax || len(o.viewers) >= terminalOutputViewerMax {
		return nil
	}
	if o.used == nil {
		o.used = make(map[string]struct{})
		o.viewers = make(map[string]*localTermViewer)
	}
	o.used[nonce] = struct{}{}
	ctx, cancel := context.WithCancel(ctx)
	v := &localTermViewer{nonce: nonce, machineID: machineID, epoch: epoch, ctx: ctx, cancel: cancel,
		ready: make(chan struct{}), frames: make(chan []byte, terminalOutputQueueSize)}
	o.viewers[nonce] = v
	v.deadline = time.Now().Add(devicewire.TerminalOutputLease)
	v.timer = time.AfterFunc(devicewire.TerminalOutputLease, func() {
		o.mu.Lock()
		defer o.mu.Unlock()
		if !time.Now().Before(v.deadline) {
			o.removeLocked(v)
		}
	})
	return v
}

func (o *localTermOutput) removeLocked(v *localTermViewer) {
	if o.viewers[v.nonce] == v {
		delete(o.viewers, v.nonce)
		v.timer.Stop()
		v.cancel()
	}
}

func (o *localTermOutput) remove(v *localTermViewer) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.removeLocked(v)
}

func (o *localTermOutput) revokeWatch(watch *localTermWatch) {
	if watch == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	watch.revoked = true
	for _, v := range o.viewers {
		if v.watch == watch {
			o.removeLocked(v)
		}
	}
}

func (o *localTermOutput) revokeAll() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, v := range o.viewers {
		o.removeLocked(v)
	}
}

// The resumable peer reports a transport loss asynchronously. A new socket on
// a replacement transport is left alone if the old callback arrives late.
func (n *Node) revokeLostTerminalOutput() {
	o := &n.termOutput
	o.mu.Lock()
	defer o.mu.Unlock()
	epoch, live := n.peer.TransportEpoch()
	for _, v := range o.viewers {
		if !live || v.epoch != epoch {
			o.removeLocked(v)
		}
	}
}

func (o *localTermOutput) activeLocked(v *localTermViewer) bool {
	if o.viewers[v.nonce] != v {
		return false
	}
	if v.ctx.Err() != nil || !time.Now().Before(v.deadline) {
		o.removeLocked(v)
		return false
	}
	return true
}

func (n *Node) terminalOutputRPC(ctx context.Context, method string, raw json.RawMessage) (devicewire.TerminalOutputGranted, error) {
	var update devicewire.TerminalOutputLeaseUpdate
	var grant bool
	if method == devicewire.MethodTerminalOutputGrant {
		var p devicewire.TerminalOutputGrant
		if err := json.Unmarshal(raw, &p); err != nil {
			return devicewire.TerminalOutputGranted{}, err
		}
		update = devicewire.TerminalOutputLeaseUpdate{MachineID: p.MachineID, SessionID: p.SessionID, WatchID: p.WatchID,
			Nonce: p.Nonce, Proof: p.Proof}
		grant = true
	} else if err := json.Unmarshal(raw, &update); err != nil {
		return devicewire.TerminalOutputGranted{}, err
	}
	return devicewire.TerminalOutputGranted{Admitted: n.applyTerminalOutput(ctx, update, grant)}, nil
}

func (n *Node) applyTerminalOutput(ctx context.Context, u devicewire.TerminalOutputLeaseUpdate, grant bool) bool {
	if !devicewire.ValidTerminalOutputSecret(u.Nonce) || !devicewire.ValidTerminalOutputSecret(u.Proof) || n.peer == nil {
		return false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	machineID := u.MachineID.String()
	s := n.terms[u.SessionID.String()]
	if s == nil || s.output == nil || s.output.conn != rpc.ConnContext(ctx) ||
		s.output.id != u.WatchID || s.output.machineID != machineID || n.machineID != machineID {
		return false
	}
	o := &n.termOutput
	o.mu.Lock()
	defer o.mu.Unlock()
	epoch, live := n.peer.TransportEpoch()
	if !live || !s.output.live(n.machineID, epoch) || n.reload.terminalOutputPaused() || ctx.Err() != nil {
		return false
	}
	v := o.viewers[u.Nonce]
	if v == nil || v.epoch != epoch || v.machineID != machineID || !o.activeLocked(v) {
		return false
	}
	switch {
	case grant:
		if v.watch != nil {
			return false
		}
		v.watch, v.proof = s.output, u.Proof
		close(v.ready)
	case v.watch != nil:
		if v.watch != s.output || subtle.ConstantTimeCompare([]byte(v.proof), []byte(u.Proof)) != 1 {
			return false
		}
	case !u.Revoke:
		return false
	}
	if u.Revoke {
		o.removeLocked(v)
		return true
	}
	v.deadline = time.Now().Add(devicewire.TerminalOutputLease)
	v.timer.Reset(devicewire.TerminalOutputLease)
	return true
}

// offer passes the same serialized frame to every admitted socket on this
// watch. The queue charges the in-flight write too, and never waits for a reader.
func (n *Node) offerTerminalOutput(watch *localTermWatch, frame []byte) {
	if watch == nil {
		return
	}
	o := &n.termOutput
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.viewers) == 0 {
		return
	}
	epoch, live := n.peer.TransportEpoch()
	for _, v := range o.viewers {
		if v.watch != watch || !o.activeLocked(v) {
			continue
		}
		if !live || epoch != v.epoch || len(frame) > terminalOutputFrameMax ||
			v.queued == terminalOutputQueueSize || v.size+len(frame) > terminalOutputQueueMax {
			o.removeLocked(v)
			continue
		}
		select {
		case v.frames <- frame:
			v.queued++ // includes the frame the writer is writing
			v.size += len(frame)
		default:
			o.removeLocked(v)
		}
	}
}

func (n *Node) canWriteTerminalOutput(v *localTermViewer) bool {
	o := &n.termOutput
	o.mu.Lock()
	defer o.mu.Unlock()
	epoch, live := n.peer.TransportEpoch()
	return live && epoch == v.epoch && o.activeLocked(v)
}

func (o *localTermOutput) wrote(v *localTermViewer, size int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	v.queued--
	v.size -= size
}

type terminalOutputOpenReply struct {
	Pending   bool   `json:"pending,omitempty"`
	Proof     string `json:"proof,omitempty"`
	MachineID string `json:"machine_id,omitempty"`
	LeaseMS   int64  `json:"lease_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

func refuseTerminalOutput(c net.Conn) {
	_ = c.SetWriteDeadline(time.Now().Add(time.Second))
	_ = json.NewEncoder(c).Encode(terminalOutputOpenReply{Error: "terminal_output_unavailable"})
}

func (n *Node) serveTerminalOutput(ctx context.Context, c net.Conn, input json.RawMessage) {
	var req struct {
		Nonce string `json:"nonce"`
	}
	check, cancelCheck := context.WithTimeout(ctx, devicewire.TerminalOutputLease)
	defer cancelCheck()
	out := json.NewEncoder(c)
	var v *localTermViewer
	if len(input) <= 256 && json.Unmarshal(input, &req) == nil && devicewire.ValidTerminalOutputSecret(req.Nonce) &&
		n.awaitStateLoaded(check) == nil && !n.guestCaller(c) && !n.closedRuntimeWorkerCaller(c) {
		v = n.reserveTerminalOutput(ctx, req.Nonce)
	}
	if v == nil {
		refuseTerminalOutput(c)
		return
	}
	defer n.termOutput.remove(v)
	// Interrupt a blocked write as soon as a lease stops or the caller sends an
	// extra byte, including while the initial response is being written.
	stopClose := context.AfterFunc(v.ctx, func() { _ = c.Close() })
	defer stopClose()
	if out.Encode(terminalOutputOpenReply{Pending: true}) != nil {
		return
	}
	select {
	case <-v.ready:
	case <-v.ctx.Done():
		return
	}
	if !n.canWriteTerminalOutput(v) || out.Encode(terminalOutputOpenReply{
		Proof: v.proof, MachineID: v.machineID, LeaseMS: devicewire.TerminalOutputLease.Milliseconds(),
	}) != nil {
		return
	}
	for {
		select {
		case <-v.ctx.Done():
			return
		case frame := <-v.frames:
			if !n.canWriteTerminalOutput(v) {
				return
			}
			written, err := c.Write(frame)
			if err != nil || written != len(frame) {
				return
			}
			n.termOutput.wrote(v, written)
		}
	}
}

// Terminal frames have already been scrubbed before becoming immutable. Keep
// the normal transport scrubber for every other outbound RPC or event.
func (n *Node) scrubRPCLine(line []byte) []byte {
	const framePrefix = `{"event":"` + terminalFrameEvent + `","params":`
	if bytes.HasPrefix(line, []byte(framePrefix)) {
		return line
	}
	return n.handoffs().scrub.Filter(line)
}
