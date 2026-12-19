package node

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/node/netdiag"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/streams"
)

// Tunnels between computers (#18406, docs/protocol/protocol.md "Tunnels between computers (net.*)"):
// the node answers net.accept (loopback-only TCP dial for an exposed port) and net.exposed from the
// manager, and answers net.dial / net.list / net.audit / net.expose from `persona-node net` over
// node.sock.

func init() {
	nodeRPC(nodeproto.MethodNetAccept, (*Node).netAcceptRPC)
	nodeRPC(nodeproto.MethodNetExposed, (*Node).netExposedRPC)
}

var (
	netProcTokenOnce sync.Once
	netProcTokenVal  string
	netStreamSeq     atomic.Uint64
)

// netInitiatorStreamID allocates a process-unique initiator stream id (NetInitiatorPrefix + 6 random
// bytes as hex + "-" + sequence number) so streams.Mux never sees an id reused across calls.
func netInitiatorStreamID() nodeproto.NetStreamID {
	netProcTokenOnce.Do(func() {
		var b [6]byte
		_, _ = rand.Read(b[:])
		netProcTokenVal = hex.EncodeToString(b[:])
	})
	return nodeproto.NetStreamID(fmt.Sprintf("%s%s-%d", nodeproto.NetInitiatorPrefix, netProcTokenVal, netStreamSeq.Add(1)))
}

// netLoopbackDial dials a single TCP address for net.accept; tests swap it to capture dialed addresses.
var netLoopbackDial = func(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", addr)
}

// dialNetLoopback dials port on this computer's loopback only (127.0.0.1, then ::1), each bounded by
// NetLoopbackDialSeconds. It accepts only a port so no host or address from a request can reach the dialer.
func dialNetLoopback(ctx context.Context, port int) (streams.HalfCloseConn, error) {
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("port %d is not a TCP port (1-65535)", port)
	}
	p := strconv.Itoa(port)
	addrs := [2]string{
		net.JoinHostPort("127.0.0.1", p),
		net.JoinHostPort("::1", p),
	}
	perAddr := time.Duration(nodeproto.NetLoopbackDialSeconds) * time.Second
	var lastErr error
	for _, addr := range addrs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dctx, cancel := context.WithTimeout(ctx, perAddr)
		c, err := netLoopbackDial(dctx, addr)
		cancel()
		if err == nil {
			hc, ok := c.(streams.HalfCloseConn)
			if !ok {
				_ = c.Close()
				return nil, errors.New("loopback connection does not support half-close")
			}
			return hc, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// netTunnelState keeps the live accepted streams and the last exposed port list reported on one
// manager connection. Its zero value is ready; reset clears it on connection boundaries.
type netTunnelState struct {
	mu          sync.Mutex
	accepted    map[string]int // live net.accept stream id -> target loopback port
	lastExposed []int
	hasExposed  bool
	exposeGen   uint64
}

func (s *netTunnelState) reset() {
	s.mu.Lock()
	s.accepted = nil
	s.lastExposed = nil
	s.hasExposed = false
	s.exposeGen++
	s.mu.Unlock()
}

func (s *netTunnelState) gen() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.exposeGen
}

// track records id -> port and reports whether net.expose updated the list since gen was read.
func (s *netTunnelState) track(id string, port int, gen uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.accepted == nil {
		s.accepted = map[string]int{}
	}
	s.accepted[id] = port
	return s.exposeGen != gen
}

func (s *netTunnelState) untrack(id string) {
	s.mu.Lock()
	delete(s.accepted, id)
	s.mu.Unlock()
}

func (s *netTunnelState) acceptedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.accepted)
}

func (s *netTunnelState) noteReported(ports []int) {
	s.mu.Lock()
	s.lastExposed = slices.Clone(ports)
	s.hasExposed = true
	s.mu.Unlock()
}

// syncExposed advances the expose generation, returns the live accepted stream ids whose ports are
// no longer in ports, and reports whether ports differs from the last list reported to the manager.
func (s *netTunnelState) syncExposed(ports []int) (toAbort []string, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exposeGen++
	for id, port := range s.accepted {
		if !slices.Contains(ports, port) {
			toAbort = append(toAbort, id)
		}
	}
	changed = !s.hasExposed || !slices.Equal(s.lastExposed, ports)
	return toAbort, changed
}

// netTrackedConn runs onClose once when streams.Mux closes the underlying half-close connection.
type netTrackedConn struct {
	streams.HalfCloseConn
	onClose func()
	once    sync.Once
}

func (c *netTrackedConn) Close() error {
	err := c.HalfCloseConn.Close()
	c.once.Do(c.onClose)
	return err
}

func netRPCError(code nodeproto.NetCode, message string) *rpc.Error {
	return &rpc.Error{Code: string(code), Message: message}
}

func (n *Node) loadNetExpose() ([]int, error) {
	if n.dir == "" {
		return []int{}, nil
	}
	ports, err := netdiag.LoadNetExpose(netdiag.NetExposePath(n.dir))
	if err != nil {
		return nil, err
	}
	if ports == nil {
		return []int{}, nil
	}
	return ports, nil
}

func (n *Node) netManagerConnected() bool {
	if n.peer == nil {
		return false
	}
	select {
	case <-n.peer.Done():
		return false
	default:
		return true
	}
}

// netAcceptRPC handles manager -> node net.accept requests: validates parameters, re-checks
// net-expose.json, dials loopback only, opens the half-close stream, and logs one line per attempt.
func (n *Node) netAcceptRPC(ctx context.Context, raw json.RawMessage) (nodeproto.NetAcceptReply, error) {
	var p nodeproto.NetAccept
	refuse := func(code nodeproto.NetCode, msg string) (nodeproto.NetAcceptReply, error) {
		n.logf("net.accept: refused from=%q port=%d tunnel=%q stream=%q code=%s", p.From, p.Port, p.Tunnel, p.ID, code)
		return nodeproto.NetAcceptReply{}, netRPCError(code, msg)
	}
	if len(raw) == 0 || json.Unmarshal(raw, &p) != nil {
		return refuse(nodeproto.NetCodeBadRequest, "invalid net.accept request")
	}
	id := string(p.ID)
	if !strings.HasPrefix(id, nodeproto.NetTargetPrefix) || len(id) <= len(nodeproto.NetTargetPrefix) {
		return refuse(nodeproto.NetCodeBadRequest, "invalid tunnel stream id")
	}
	if p.Port < 1 || p.Port > 65535 {
		return refuse(nodeproto.NetCodeBadRequest, "port must be between 1 and 65535")
	}
	if p.StreamVersion != nodeproto.NetStreamVersion {
		return refuse(nodeproto.NetCodeBadRequest, "unsupported tunnel stream version")
	}
	gen := n.netTunnels.gen()
	ports, err := n.loadNetExpose()
	if err != nil || !slices.Contains(ports, p.Port) {
		return refuse(nodeproto.NetCodeNotExposed, fmt.Sprintf("port %d is not exposed on this computer", p.Port))
	}
	if n.streams == nil {
		return refuse(nodeproto.NetCodeFailed, "tunnel streams are not available")
	}
	tcp, err := dialNetLoopback(ctx, p.Port)
	if err != nil {
		if ctx.Err() != nil {
			return refuse(nodeproto.NetCodeFailed, ctx.Err().Error())
		}
		return refuse(nodeproto.NetCodePortClosed, fmt.Sprintf("nothing listens on 127.0.0.1:%d or [::1]:%d", p.Port, p.Port))
	}
	if err := n.streams.Open(id); err != nil {
		_ = tcp.Close()
		return refuse(nodeproto.NetCodeFailed, err.Error())
	}
	if n.netTunnels.track(id, p.Port, gen) {
		// net.expose ran while we dialed: re-check so a removed port cannot survive the race.
		recheck, rerr := n.loadNetExpose()
		if rerr != nil || !slices.Contains(recheck, p.Port) {
			n.netTunnels.untrack(id)
			n.streams.Abort(id, errors.New(string(nodeproto.NetCodeNotExposed)))
			_ = tcp.Close()
			return refuse(nodeproto.NetCodeNotExposed, fmt.Sprintf("port %d is not exposed on this computer", p.Port))
		}
	}
	tracked := &netTrackedConn{
		HalfCloseConn: tcp,
		onClose:       func() { n.netTunnels.untrack(id) },
	}
	n.streams.StartHalfClose(id, tracked, true)
	n.logf("net.accept: accepted from=%q port=%d tunnel=%q stream=%q", p.From, p.Port, p.Tunnel, p.ID)
	return nodeproto.NetAcceptReply{StreamVersion: nodeproto.NetStreamVersion}, nil
}

// netExposedRPC handles manager -> node net.exposed requests, returning the current list ([] not null).
func (n *Node) netExposedRPC(_ context.Context, _ json.RawMessage) (nodeproto.NetExposed, error) {
	ports, err := n.loadNetExpose()
	if err != nil {
		n.logf("net.exposed: expose list unreadable: %v", err)
		ports = []int{}
	}
	n.netTunnels.noteReported(ports)
	return nodeproto.NetExposed{Ports: ports}, nil
}

func netSockFailure(code nodeproto.NetCode, message string) nodeproto.NetSockReply {
	return nodeproto.NetSockReply{
		OK:    false,
		Error: &nodeproto.NetFailure{Code: code, Message: message},
	}
}

func netSockRPCErr(err error) nodeproto.NetSockReply {
	var rpcErr *rpc.Error
	if errors.As(err, &rpcErr) {
		code := nodeproto.NetCode(rpcErr.Code)
		if code == "" {
			code = nodeproto.NetCodeFailed
		}
		return netSockFailure(code, rpcErr.Message)
	}
	if errors.Is(err, rpc.ErrClosed) {
		return netSockFailure(nodeproto.NetCodeOffline, standbyAway)
	}
	return netSockFailure(nodeproto.NetCodeFailed, err.Error())
}

func writeNetSockReply(c net.Conn, reply nodeproto.NetSockReply) error {
	b, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	_, err = c.Write(append(b, '\n'))
	return err
}

func validNetMachineID(id nodeproto.NetMachineID) bool {
	s := string(id)
	if s == "" || len(s) > 256 || strings.TrimSpace(s) != s {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return true
}

// serveNetSock handles net.* requests on node.sock before serveSock's cancel-on-byte goroutine runs,
// so tunnel bytes on net.dial are never read or discarded by serveSock.
func (n *Node) serveNetSock(ctx context.Context, c net.Conn, r *bufio.Reader, line []byte) {
	if err := n.awaitStateLoaded(ctx); err != nil || n.guestCaller(c) || n.closedRuntimeWorkerCaller(c) {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeFailed, asideScriptRefusal))
		return
	}
	var req nodeproto.NetSockRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeBadRequest, "invalid net socket request"))
		return
	}
	switch req.Kind {
	case nodeproto.SockNetDial:
		n.serveNetDialSock(ctx, c, r, req)
	case nodeproto.SockNetList:
		n.serveNetListSock(ctx, c)
	case nodeproto.SockNetAudit:
		n.serveNetAuditSock(ctx, c, req)
	case nodeproto.SockNetExpose:
		n.serveNetExposeSock(c)
	default:
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeBadRequest, "unknown net socket request kind"))
	}
}

func (n *Node) serveNetDialSock(ctx context.Context, c net.Conn, r *bufio.Reader, req nodeproto.NetSockRequest) {
	if r.Buffered() > 0 {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeBadRequest, "tunnel bytes must not be sent before reading the net.dial reply"))
		return
	}
	if !n.netManagerConnected() || n.streams == nil {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeOffline, standbyAway))
		return
	}
	if !n.managerNetTunnel.Load() {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeOutdated, "the connected manager does not support tunnels between computers"))
		return
	}
	if !validNetMachineID(req.Machine) {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeBadRequest, "a target computer id is required"))
		return
	}
	if req.Port < 1 || req.Port > 65535 {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeBadRequest, "port must be between 1 and 65535"))
		return
	}
	if !req.Via.Valid() {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeBadRequest, "via must be ssh-proxy, forward or socks"))
		return
	}
	hc, ok := c.(streams.HalfCloseConn)
	if !ok {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeFailed, "node socket connection does not support half-close"))
		return
	}
	id := netInitiatorStreamID()
	if err := n.streams.Open(string(id)); err != nil {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeFailed, err.Error()))
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(nodeproto.NetDialWaitSeconds)*time.Second)
	defer cancel()
	var reply nodeproto.NetDialReply
	err := n.peer.Call(callCtx, nodeproto.MethodNetDial, nodeproto.NetDial{
		ID:            id,
		Machine:       req.Machine,
		Port:          req.Port,
		Via:           req.Via,
		StreamVersion: nodeproto.NetStreamVersion,
	}, &reply)
	if err != nil {
		n.streams.Abort(string(id), err)
		_ = writeNetSockReply(c, netSockRPCErr(err))
		return
	}
	if reply.StreamVersion != nodeproto.NetStreamVersion {
		n.streams.Abort(string(id), errors.New("unsupported tunnel stream version"))
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeFailed, "the manager answered an unsupported tunnel stream version"))
		return
	}
	if err := writeNetSockReply(c, nodeproto.NetSockReply{OK: true}); err != nil {
		n.streams.Abort(string(id), err)
		return
	}
	done := make(chan struct{})
	tracked := &netTrackedConn{
		HalfCloseConn: hc,
		onClose:       func() { close(done) },
	}
	n.streams.StartHalfClose(string(id), tracked, false)
	select {
	case <-done:
	case <-ctx.Done():
		n.streams.Abort(string(id), ctx.Err())
		<-done
	}
}

func (n *Node) serveNetListSock(ctx context.Context, c net.Conn) {
	if !n.netManagerConnected() {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeOffline, standbyAway))
		return
	}
	if !n.managerNetTunnel.Load() {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeOutdated, "the connected manager does not support tunnels between computers"))
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(nodeproto.NetDialWaitSeconds)*time.Second)
	defer cancel()
	var list nodeproto.NetList
	if err := n.peer.Call(callCtx, nodeproto.MethodNetList, nodeproto.NetListQuery{}, &list); err != nil {
		_ = writeNetSockReply(c, netSockRPCErr(err))
		return
	}
	if list.Computers == nil {
		list.Computers = []nodeproto.NetComputer{}
	}
	_ = writeNetSockReply(c, nodeproto.NetSockReply{OK: true, List: &list})
}

func (n *Node) serveNetAuditSock(ctx context.Context, c net.Conn, req nodeproto.NetSockRequest) {
	if !n.netManagerConnected() {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeOffline, standbyAway))
		return
	}
	if !n.managerNetTunnel.Load() {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeOutdated, "the connected manager does not support tunnels between computers"))
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(nodeproto.NetDialWaitSeconds)*time.Second)
	defer cancel()
	var audit nodeproto.NetAudit
	if err := n.peer.Call(callCtx, nodeproto.MethodNetAudit, nodeproto.NetAuditQuery{Limit: req.Limit}, &audit); err != nil {
		_ = writeNetSockReply(c, netSockRPCErr(err))
		return
	}
	if audit.Rows == nil {
		audit.Rows = []nodeproto.NetAuditRow{}
	}
	_ = writeNetSockReply(c, nodeproto.NetSockReply{OK: true, Audit: &audit})
}

func (n *Node) serveNetExposeSock(c net.Conn) {
	ports, loadErr := n.loadNetExpose()
	if loadErr != nil {
		n.logf("net.expose: expose list unreadable: %v", loadErr)
		ports = []int{}
	}
	toAbort, changed := n.netTunnels.syncExposed(ports)
	for _, id := range toAbort {
		if n.streams != nil {
			n.streams.Abort(id, errors.New(string(nodeproto.NetCodeNotExposed)))
		}
	}
	if changed && n.netManagerConnected() && n.managerNetTunnel.Load() {
		if err := n.peer.Notify(nodeproto.MethodNetExposed, nodeproto.NetExposed{Ports: ports}); err != nil {
			n.logf("net.expose: notify failed: %v", err)
		} else {
			n.netTunnels.noteReported(ports)
		}
	}
	if loadErr != nil {
		_ = writeNetSockReply(c, netSockFailure(nodeproto.NetCodeFailed, loadErr.Error()))
		return
	}
	_ = writeNetSockReply(c, nodeproto.NetSockReply{
		OK:      true,
		Exposed: &nodeproto.NetExposed{Ports: ports},
	})
}

// standbyNetAnswer replies to net.* requests when the resident node has no manager connection.
func standbyNetAnswer(kind string) nodeproto.NetSockReply {
	switch nodeproto.NetSockKind(kind) {
	case nodeproto.SockNetDial, nodeproto.SockNetList, nodeproto.SockNetAudit:
		return netSockFailure(nodeproto.NetCodeOffline, standbyAway)
	case nodeproto.SockNetExpose:
		ports, err := netdiag.LoadNetExpose(netdiag.NetExposePath(identity.HomeDir()))
		if err != nil {
			return netSockFailure(nodeproto.NetCodeFailed, err.Error())
		}
		if ports == nil {
			ports = []int{}
		}
		return nodeproto.NetSockReply{OK: true, Exposed: &nodeproto.NetExposed{Ports: ports}}
	default:
		return netSockFailure(nodeproto.NetCodeBadRequest, "unknown net socket request kind")
	}
}
