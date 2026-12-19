package runtimesdk

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

type recordedEvent struct {
	Event  string
	Params json.RawMessage
}

type recordedRequest struct {
	Method string
	Params json.RawMessage
}

type fakeNodeOptions struct {
	Features     []string
	HubConnected *bool
	KeepSessions []string
	RefuseHello  *RPCError
	OnRequest    RequestHandler
}

// fakeNode simulates personad's runtime.sock listener for protocol conformance
// and fault-tolerance tests without any untyped payload maps.
type fakeNode struct {
	t          *testing.T
	dir        string
	socketPath string
	ln         net.Listener

	mu           sync.Mutex
	features     []string
	hubConnected bool
	keepSessions []string
	refuseHello  *RPCError
	onRequest    RequestHandler
	helloCount   int
	hellos       []HelloRequest
	events       []recordedEvent
	requests     []recordedRequest
	activePeer   *peer
	peers        map[*peer]struct{}
	closed       bool

	helloCh chan HelloRequest
	eventCh chan recordedEvent
}

func startFakeNode(t *testing.T, opts fakeNodeOptions) *fakeNode {
	t.Helper()

	dir, err := os.MkdirTemp("/tmp", "prtsdk-")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	sockPath := filepath.Join(dir, "runtime.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		_ = os.RemoveAll(dir)
		t.Fatalf("listen unix %s: %v", sockPath, err)
	}

	hubConn := true
	if opts.HubConnected != nil {
		hubConn = *opts.HubConnected
	}
	features := slices.Clone(opts.Features)
	if features == nil {
		features = []string{
			FeaturePreferRunning,
			FeatureSessionLive,
			FeatureKeepSessions,
			FeatureDriverSPI,
		}
	}

	fn := &fakeNode{
		t:            t,
		dir:          dir,
		socketPath:   sockPath,
		ln:           ln,
		features:     features,
		hubConnected: hubConn,
		keepSessions: slices.Clone(opts.KeepSessions),
		refuseHello:  opts.RefuseHello,
		onRequest:    opts.OnRequest,
		peers:        make(map[*peer]struct{}),
		helloCh:      make(chan HelloRequest, 32),
		eventCh:      make(chan recordedEvent, 256),
	}

	go fn.acceptLoop()
	t.Cleanup(fn.Close)
	return fn
}

func (n *fakeNode) acceptLoop() {
	for {
		conn, err := n.ln.Accept()
		if err != nil {
			return
		}
		var p *peer
		p = newPeer(
			conn,
			"n",
			defaultMaxFrameBytes,
			func(ctx context.Context, method string, params json.RawMessage) (any, error) {
				return n.handleRequest(ctx, p, method, params)
			},
			func(event string, params json.RawMessage) {
				n.handleEvent(event, params)
			},
		)

		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			p.close(ErrClosed)
			return
		}
		n.peers[p] = struct{}{}
		n.mu.Unlock()
		p.start()

		go func(cur *peer) {
			<-cur.done
			n.mu.Lock()
			delete(n.peers, cur)
			if n.activePeer == cur {
				n.activePeer = nil
			}
			n.mu.Unlock()
		}(p)
	}
}

func (n *fakeNode) handleRequest(ctx context.Context, p *peer, method string, params json.RawMessage) (any, error) {
	n.mu.Lock()
	n.requests = append(n.requests, recordedRequest{Method: method, Params: slices.Clone(params)})
	refuse := n.refuseHello
	features := slices.Clone(n.features)
	hub := n.hubConnected
	keep := slices.Clone(n.keepSessions)
	custom := n.onRequest
	n.mu.Unlock()

	if method == MethodRuntimeHello {
		var req HelloRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, NewRPCError(ErrCodeInvalidParams, err.Error(), nil)
		}
		n.mu.Lock()
		n.helloCount++
		n.hellos = append(n.hellos, req)
		n.mu.Unlock()

		if refuse != nil {
			select {
			case n.helloCh <- req:
			default:
			}
			return nil, refuse
		}

		n.mu.Lock()
		n.activePeer = p
		n.mu.Unlock()

		select {
		case n.helloCh <- req:
		default:
		}
		return HelloResponse{
			Protocol:     ProtocolVersion,
			NodeVersion:  "fake-node-1",
			Hub:          &hub,
			Features:     features,
			KeepSessions: keep,
		}, nil
	}

	if custom != nil {
		return custom(ctx, method, params)
	}
	return nil, NewRPCError(ErrCodeUnsupported, "unexpected method: "+method, nil)
}

func (n *fakeNode) handleEvent(event string, params json.RawMessage) {
	rec := recordedEvent{Event: event, Params: slices.Clone(params)}
	n.mu.Lock()
	n.events = append(n.events, rec)
	n.mu.Unlock()
	select {
	case n.eventCh <- rec:
	default:
	}
}

func (n *fakeNode) WaitHello(ctx context.Context) (HelloRequest, error) {
	select {
	case req := <-n.helloCh:
		return req, nil
	case <-ctx.Done():
		return HelloRequest{}, ctx.Err()
	}
}

func (n *fakeNode) WaitEvent(ctx context.Context, wantEvent string) (recordedEvent, error) {
	for {
		select {
		case ev := <-n.eventCh:
			if wantEvent == "" || ev.Event == wantEvent {
				return ev, nil
			}
		case <-ctx.Done():
			return recordedEvent{}, ctx.Err()
		}
	}
}

func (n *fakeNode) SetFeatures(features []string) {
	n.mu.Lock()
	n.features = slices.Clone(features)
	n.mu.Unlock()
}

func (n *fakeNode) SetRefuseHello(err *RPCError) {
	n.mu.Lock()
	n.refuseHello = err
	n.mu.Unlock()
}

func (n *fakeNode) SetOnRequest(h RequestHandler) {
	n.mu.Lock()
	n.onRequest = h
	n.mu.Unlock()
}

func (n *fakeNode) DropActive() {
	n.mu.Lock()
	p := n.activePeer
	n.activePeer = nil
	n.mu.Unlock()
	if p != nil {
		p.close(ErrClosed)
	}
}

func (n *fakeNode) CallClient(ctx context.Context, method string, params any, result any) error {
	n.mu.Lock()
	p := n.activePeer
	n.mu.Unlock()
	if p == nil {
		return ErrNotConnected
	}
	return p.call(ctx, method, params, result)
}

func (n *fakeNode) NotifyClient(event string, params any) error {
	n.mu.Lock()
	p := n.activePeer
	n.mu.Unlock()
	if p == nil {
		return ErrNotConnected
	}
	return p.notify(event, params)
}

func (n *fakeNode) EventsNamed(event string) []recordedEvent {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []recordedEvent
	for _, ev := range n.events {
		if ev.Event == event {
			out = append(out, ev)
		}
	}
	return out
}

func (n *fakeNode) DriverFramesReceived() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	count := 0
	for _, req := range n.requests {
		if strings.HasPrefix(req.Method, "driver.") {
			count++
		}
	}
	for _, ev := range n.events {
		if strings.HasPrefix(ev.Event, "driver.") {
			count++
		}
	}
	return count
}

func (n *fakeNode) Close() {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	n.closed = true
	peers := make([]*peer, 0, len(n.peers))
	for p := range n.peers {
		peers = append(peers, p)
	}
	n.activePeer = nil
	n.mu.Unlock()

	_ = n.ln.Close()
	for _, p := range peers {
		p.close(ErrClosed)
	}
	_ = os.RemoveAll(n.dir)
}
