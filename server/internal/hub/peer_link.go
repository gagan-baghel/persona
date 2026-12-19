package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
	"sync/atomic"
	"time"

	"cmp"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/streams"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Peers run RPC over a pinned WebSocket. The smaller dialer's connection wins a simultaneous dial.
const (
	peerPath                                = "/api/v1/peer"
	peerPairPath                            = "/api/v1/peer/pair"
	peerQueueLimit                          = 8192
	peerCloseDuplicate websocket.StatusCode = 4011
	peerCloseUnpaired  websocket.StatusCode = 4012
	peerCloseSlow      websocket.StatusCode = 4013

	peerMethodHello  = "hello"
	peerMethodUnpair = "unpair"
	peerMethodStream = "stream.open"
	peerMethodRelay  = "relay"
)

var (
	errLinkStopping  = errors.New("hub stopping")
	errLinkUnpaired  = errors.New("peer unpaired or credential revoked")
	errDuplicateLink = errors.New("the two hubs already have a link")

	peerHelloMethod  = buswire.Method[peerHello, peerHello]{Name: peerMethodHello}
	peerUnpairMethod = buswire.Method[buswire.None, buswire.None]{Name: peerMethodUnpair}
	peerStreamMethod = buswire.Method[peerStreamOpen, buswire.None]{Name: peerMethodStream}
	// relay carries a call for another hub of the group; its reply is whatever that call answers, passed on as it is.
	peerRelayMethod = buswire.Method[meshRelayReq, json.RawMessage]{Name: peerMethodRelay}
)

// peerHello is the first call each way on a link: the hub's id, its name, its version and its mesh epoch.
type peerHello struct {
	HubID   wireids.HubID `json:"hub_id"`
	Name    string        `json:"name"`
	Version string        `json:"version,omitempty"`
	Epoch   int64         `json:"epoch"`
}

func (hello peerHello) checkIdentity(expected string) error {
	if string(hello.HubID) != expected || expected == "" {
		return fmt.Errorf("the hub there is %q, not %q", hello.HubID, expected)
	}
	return nil
}

// peerStreamOpen asks the other hub to accept a new stream on the link.
type peerStreamOpen struct {
	ID string `json:"id"` // the stream on the link's multiplexer: the opening side's letter, a counter, a random suffix
}

type peerLink struct {
	h          *Hub
	hubID      string // the other hub
	dialer     string // the hub that dialed this link
	address    string // where it was dialed to, or (accepted) the masked source
	tokenID    string // the credential presented on an incoming link
	credential string // local credential of the expected pairing on either direction
	serial     uint64
	conn       *websocket.Conn
	rpc        *rpc.Peer
	mux        *streams.Mux
	out        chan peerOut
	ctx        context.Context
	cancel     context.CancelCauseFunc
	since      time.Time
	rtt        atomic.Int64 // the last ping round trip, ns
	every      time.Duration
	timeout    time.Duration
	info       peerHello // what the other hub said about itself

	streamN   atomic.Int64
	transport *http.Transport
	proxy     *httputil.ReverseProxy
	closeOnce sync.Once
}

// A link queues only immutable topology records.
type peerOut = *hubRecord

func (h *Hub) peerHello() peerHello {
	ms := &h.mesh
	ms.mu.Lock()
	epoch := ms.epoch
	ms.mu.Unlock()
	return peerHello{HubID: wireids.HubID(h.hubID()), Name: h.hubName(), Version: h.version, Epoch: epoch}
}

func (l *peerLink) rttMS() int {
	if d := l.rtt.Load(); d > 0 {
		return max(1, int(time.Duration(d).Milliseconds()))
	}
	return 0
}

// Drop slow links at the queue limit. They resync on reconnect.
func (l *peerLink) sendRecord(rec *hubRecord) {
	select {
	case l.out <- rec:
	default:
		l.close(peerCloseSlow, "peer link too slow")
	}
}

func (l *peerLink) writeLoop() {
	for {
		select {
		case <-l.ctx.Done():
			return
		case rec := <-l.out:
			if err := l.rpc.NotifyContext(l.ctx, "rec", rec); err != nil {
				if l.ctx.Err() == nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, rpc.ErrClosed) {
					l.cancel(fmt.Errorf("write: %w", err))
					_ = l.conn.CloseNow()
				}
				return
			}
		}
	}
}

// close ends the link with a close frame saying why.
func (l *peerLink) close(code websocket.StatusCode, reason string) {
	if code == peerCloseDuplicate && l.h != nil {
		ms := &l.h.mesh
		ms.mu.Lock()
		installed := ms.links[l.hubID] == l
		ms.mu.Unlock()
		if installed { // startDialer compares the committed pairing before retiring this link.
			return
		}
	}
	l.closeOnce.Do(func() {
		l.cancel(errors.New(reason))
		if l.mux != nil {
			l.mux.CloseAll()
		}
		if l.conn != nil {
			go l.conn.Close(code, reason)
		}
	})
}

func (l *peerLink) keepAlive(socketCtx context.Context) {
	err := bus.KeepaliveWithRTT(socketCtx, l.conn, l.every, l.timeout, func(rtt time.Duration) {
		l.rtt.Store(int64(rtt))
	})
	if socketCtx.Err() == nil && l.ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
		l.cancel(err)
		_ = l.conn.CloseNow()
	}
}

// runPeerLink serves one link until it ends, and says why.
func (h *Hub) runPeerLink(parent context.Context, conn *websocket.Conn, hubID, dialer, address, tokenID string) error {
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 20)
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)
	// The byte stream is not bound to ctx: a link closed with a reason must still get its close frame out.
	nctx, ncancel := context.WithCancel(context.Background())
	defer ncancel()
	l := &peerLink{h: h, hubID: hubID, dialer: dialer, address: address, credential: tokenID, conn: conn,
		ctx: ctx, cancel: cancel, since: time.Now().UTC(),
		every: link.PingEvery, timeout: link.PingTimeout}
	if dialer != h.hubID() {
		l.tokenID = tokenID
	}
	ms := &h.mesh
	ms.mu.Lock()
	ms.linkSerial++
	l.serial = ms.linkSerial
	if ms.ping[0] > 0 {
		l.every, l.timeout = ms.ping[0], ms.ping[1]
	}
	ms.mu.Unlock()
	nc := websocket.NetConn(nctx, conn, websocket.MessageBinary)
	l.rpc = rpc.New("p", nc)
	l.rpc.TrackReplies = true
	l.mux = streams.New(l.rpc.Notify)
	defer l.mux.CloseAll()
	// Buffer early records without blocking the reader that must deliver hello.
	ready := make(chan struct{})
	var earlyMu sync.Mutex
	early := []json.RawMessage{}
	var earlyBytes int
	l.rpc.OnEvent = func(event string, params json.RawMessage) {
		if event == "rec" {
			earlyMu.Lock()
			if early != nil {
				earlyBytes += len(params)
				if earlyBytes > 64<<20 || len(early) >= peerQueueLimit {
					l.close(peerCloseSlow, "too many records before hello")
				} else {
					early = append(early, params)
				}
				earlyMu.Unlock()
				return
			}
			earlyMu.Unlock()
			h.receivePeerRecord(l, params)
		} else {
			select {
			case <-ready:
				if h.activePeer(l) {
					l.mux.Event(event, params)
				}
			default:
			}
		}
	}
	l.rpc.OnRequest = func(rctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != peerMethodHello {
			select {
			case <-ready:
			default:
				return nil, &rpc.Error{Code: "handshake_pending", Message: "peer hello has not completed"}
			}
		}
		return h.peerRequest(rctx, l, method, params)
	}
	served := make(chan error, 1)
	go func() { served <- l.rpc.Serve(ctx, nc) }()

	hctx, hcancel := context.WithTimeout(ctx, 10*time.Second)
	info, err := buswire.Call(hctx, l.rpc, peerHelloMethod, h.peerHello())
	hcancel()
	if err == nil {
		l.info = info
		err = info.checkIdentity(hubID)
	}
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "hello failed")
		return fmt.Errorf("hello: %w", err)
	}
	l.out = make(chan peerOut, peerQueueLimit)
	h.setupPeerHTTP(l)
	defer l.transport.CloseIdleConnections()
	if err := h.registerLink(l); err != nil {
		switch {
		case errors.Is(err, errLinkStopping):
			_ = conn.Close(websocket.StatusGoingAway, "hub stopping")
		case errors.Is(err, errLinkUnpaired):
			_ = conn.Close(peerCloseUnpaired, "credential revoked")
		default:
			_ = conn.Close(peerCloseDuplicate, "the two hubs already have a link")
		}
		return err
	}
	defer h.unregisterLink(l)
	earlyMu.Lock()
	close(ready)
	records := early
	early = nil
	earlyMu.Unlock()
	var workers sync.WaitGroup
	workers.Go(l.writeLoop)
	// A ping write can close the socket when cancelled. Keep it under the socket lifetime so a close frame can go out.
	workers.Go(func() { l.keepAlive(nctx) })
	defer func() {
		cancel(nil)
		ncancel()
		workers.Wait()
	}()
	h.logf("mesh: link up with %q (%s), dialed by %s, via %s", l.info.Name, hubID, shortID(dialer), address)
	h.linkUp(l)
	for _, rec := range records {
		h.receivePeerRecord(l, rec)
	}
	select {
	case err = <-served:
	case <-l.ctx.Done():
		err = context.Cause(l.ctx)
		if parent.Err() != nil {
			l.close(websocket.StatusGoingAway, "hub stopping")
		}
		select { // Allow the peer to return its close frame.
		case <-served:
		case <-time.After(5 * time.Second):
		}
	}
	if errors.Is(err, context.Canceled) {
		err = errors.New("link closed")
	}
	h.logf("mesh: link down with %q (%s): %v", l.info.Name, hubID, err)
	return err
}

// registerLink checks the pairing again after hello, then keeps the preferred dialer and newest handshake.
func (h *Hub) registerLink(l *peerLink) error {
	preferred := min(h.hubID(), l.hubID)
	ms := &h.mesh
	ms.mu.Lock()
	if !ms.running {
		ms.mu.Unlock()
		return errLinkStopping
	}
	l.credential = cmp.Or(l.credential, l.tokenID, ms.peers[l.hubID].CredentialID)
	if !h.peerCredentialLocked(l.hubID, l.credential) {
		ms.mu.Unlock()
		return errLinkUnpaired
	}
	old := ms.links[l.hubID]
	if old != nil && old.ctx.Err() == nil && old.credential == l.credential &&
		(old.dialer == l.dialer && old.serial > l.serial || old.dialer != l.dialer && l.dialer != preferred) {
		ms.mu.Unlock()
		return errDuplicateLink
	}
	meshPut(&ms.links, l.hubID, l)
	ms.mu.Unlock()
	if old != nil {
		old.close(peerCloseDuplicate, "replaced by another link between the two hubs")
	}
	return nil
}

func (h *Hub) unregisterLink(l *peerLink) {
	ms := &h.mesh
	ms.mu.Lock()
	gone := ms.links[l.hubID] == l
	if gone {
		delete(ms.links, l.hubID)
	}
	ms.mu.Unlock()
	l.cancel(errors.New("link closed"))
	if gone {
		h.meshTouch()
		h.meshRebuild()
	}
}

// linkUp sends a new link every record this hub holds, and has the picture worked out again.
func (h *Hub) linkUp(l *peerLink) {
	self := h.hubID()
	ms := &h.mesh
	ms.mu.Lock()
	recs := make([]*hubRecord, 0, len(ms.records))
	for id, r := range ms.records {
		if r.HubID != self && time.Since(ms.seenAt[id]) < meshRecordKeep {
			recs = append(recs, r)
		}
	}
	if p, ok := ms.peers[l.hubID]; ok && ms.links[l.hubID] == l {
		if ms.records[l.hubID] != nil {
			ms.reconcilePeerRecord(p)
		} else if l.info.Name != p.Name {
			ms.queuePeerSeen(p, l.info.Name, p.Endpoints)
		}
	}
	ms.mu.Unlock()
	h.meshPublish(true) // the new neighbor, at once
	for _, r := range recs {
		l.sendRecord(r)
	}
}

// peerLinkTo is the live link to a direct peer.
func (h *Hub) peerLinkTo(hubID string) *peerLink {
	ms := &h.mesh
	ms.mu.Lock()
	defer ms.mu.Unlock()
	if l := ms.links[hubID]; l != nil && l.ctx.Err() == nil &&
		(ms.committedPeers == nil || h.peerCredentialLocked(hubID, l.credential)) {
		return l
	}
	return nil
}

// nextLink is the link to send something for hubID through.
func (h *Hub) nextLink(hubID string) *peerLink {
	next := h.meshView().next(hubID)
	if next == "" {
		return nil
	}
	return h.peerLinkTo(next)
}

// peerCredentialLocked requires the committed pairing even during a stale peerSaved callback.
func (h *Hub) peerCredentialLocked(id, credential string) bool {
	ms := &h.mesh
	p, paired := ms.peers[id]
	return paired && ms.confirmedPairing(id, p.CredentialID) &&
		(p.CredentialID == "" || p.CredentialID == credential) && !h.isDeviceRevoked(credential)
}

func (ms *meshState) confirmedPairing(id, credential string) bool {
	current, found := ms.committedPeers[id]
	return ms.committedPeers == nil || found && current == credential
}

// activePeer checks both the socket instance and the credential generation.
func (h *Hub) activePeer(l *peerLink) bool {
	ms := &h.mesh
	ms.mu.Lock()
	defer ms.mu.Unlock()
	return h.activePeerLocked(l)
}

func (h *Hub) activePeerLocked(l *peerLink) bool {
	ms := &h.mesh
	return ms.running && ms.links[l.hubID] == l && l.ctx.Err() == nil && h.peerCredentialLocked(l.hubID, l.credential)
}

func (h *Hub) peerRequest(ctx context.Context, l *peerLink, method string, params json.RawMessage) (any, error) {
	if method == peerMethodHello {
		return h.peerHello(), nil
	}
	if method == peerMethodUnpair {
		closeLink, err := h.unpairFromLink(l)
		if closeLink != nil && !rpc.AfterReply(ctx, closeLink) {
			closeLink()
		}
		return buswire.None{}, err
	}
	if !h.activePeer(l) {
		return nil, errLinkUnpaired
	}
	switch method {
	case peerMethodStream:
		var p peerStreamOpen
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, errors.New("stream.open needs an id")
		}
		return buswire.None{}, h.acceptPeerStream(l, p.ID)
	case peerMethodRelay:
		var req meshRelayReq
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		return h.meshRelay(ctx, l, req)

	}
	return nil, fmt.Errorf("unknown method %s", method)
}

// Admit an unpair on the live socket, then finish by pairing generation. A
// reconnect may replace the socket during the write without replacing the pairing.
func (h *Hub) unpairFromLink(l *peerLink) (func(), error) {
	ms := &h.mesh
	ms.mu.Lock()
	if !h.activePeerLocked(l) {
		ms.mu.Unlock()
		return nil, errLinkUnpaired
	}
	expected := ms.peers[l.hubID]
	ms.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	removed, err := h.dropPeerGeneration(ctx, expected)
	if err != nil {
		h.logf("mesh: remove the retired pairing with %s: %v", l.hubID, err)
		return nil, err
	}
	if !removed {
		row, exists, err := h.storedPeer(ctx, l.hubID)
		if err != nil {
			return nil, err
		}
		if exists {
			if samePairing(row, expected) {
				return nil, errors.New("pairing was not removed")
			}
			return nil, nil
		}
	}
	ms.mu.Lock()
	p, paired := ms.peers[l.hubID]
	current := ms.links[l.hubID]
	dialer := ms.dialers[l.hubID]
	if !paired || !samePairing(p, expected) || current != nil && current.credential != expected.CredentialID ||
		dialer != nil && dialer.credential != expected.CredentialID {
		ms.mu.Unlock()
		return nil, nil // a new pairing was published during the database write
	}
	delete(ms.peers, l.hubID)
	delete(ms.committedPeers, l.hubID)
	delete(ms.dialErr, l.hubID)
	delete(ms.seenPending, l.hubID)
	delete(ms.peerReadRetry, l.hubID)
	delete(ms.dialers, l.hubID)
	delete(ms.links, l.hubID)
	ms.mu.Unlock()
	h.meshTouch()
	h.meshRebuild()
	ms.mu.Lock()
	_, paired = ms.peers[l.hubID]
	if !paired && !ms.view.Load().reachable(l.hubID) {
		ms.forgetRecord(l.hubID)
	}
	ms.mu.Unlock()
	h.meshRebuild()
	h.leftGroup()
	h.fleetRegroup()
	h.logf("mesh: unpaired %q (%s)", expected.Name, l.hubID)
	return func() {
		if dialer != nil {
			dialer.cancel()
		}
		if current != nil {
			current.close(peerCloseUnpaired, "unpaired")
		}
	}, nil
}

func (h *Hub) receivePeerRecord(l *peerLink, raw json.RawMessage) {
	var rec hubRecord
	if json.Unmarshal(raw, &rec) == nil {
		h.meshRecord(l, &rec)
	}
}

// stopPeerLinks is part of the shutdown: every link gets a 1001, the dialers stop.
func (h *Hub) stopPeerLinks() {
	h.meshPersist(true) // the records keep the members' computers known across the restart
	ms := &h.mesh
	ms.mu.Lock()
	links := ms.linkList()
	dialers := ms.dialers
	ms.dialers = map[string]*peerDialer{}
	ms.running = false
	ms.stopHandoverRetry()
	ms.mu.Unlock()
	for _, d := range dialers {
		d.cancel()
	}
	for _, l := range links {
		l.close(websocket.StatusGoingAway, "hub stopping")
	}
}

// closePeerLinksOf closes the links that came with a revoked credential (an unpaired hub's).
func (h *Hub) closePeerLinksOf(tokenID string) int {
	ms := &h.mesh
	ms.mu.Lock()
	var gone []*peerLink
	for _, l := range ms.links {
		if tokenID != "" && (l.tokenID == tokenID || l.credential == tokenID) {
			gone = append(gone, l)
		}
	}
	ms.mu.Unlock()
	for _, l := range gone {
		l.close(peerCloseUnpaired, "credential revoked")
	}
	return len(gone)
}
