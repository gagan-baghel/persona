// Package fakenode is an in-process runtime.sock node for the traex E2E
// suite. It speaks the newline-delimited JSON-RPC envelope the runtime SDK
// speaks, negotiates driver_spi, records runtime→node frames and can call
// node→runtime methods. It is a helper imported by the external E2E test
// package.
package fakenode

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Frame is one JSON-lines runtime.sock envelope.
type Frame struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Event  string          `json:"event,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

// RPCError mirrors the wire error object.
type RPCError struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string { return e.Code + ": " + e.Message }

// Event is a recorded runtime→node notification or request.
type Event struct {
	Kind   string // "event" or "request"
	Name   string
	Params json.RawMessage
}

// RequestFunc answers a runtime→node request other than runtime.hello.
type RequestFunc func(method string, params json.RawMessage) (any, error)

// Options tunes the fake node.
type Options struct {
	Features  []string
	OnRequest RequestFunc
	// Dir, when non-empty, is used directly as the socket directory instead of
	// a t.TempDir. It must be short enough for a unix socket path.
	Dir string
}

// Node is the fake runtime.sock server.
type Node struct {
	t          *testing.T
	dir        string
	SocketPath string
	ln         net.Listener

	mu       sync.Mutex
	events   []Event
	hello    int
	hellos   []json.RawMessage
	conn     net.Conn
	connDone chan struct{}
	nextID   int64
	pending  map[string]chan Frame
	closed   bool

	features  []string
	onRequest RequestFunc
}

// Start listens on a unix socket in a fresh temp directory.
func Start(t *testing.T, opts Options) *Node {
	t.Helper()
	dir := opts.Dir
	if dir == "" {
		dir = t.TempDir()
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("fakenode mkdir: %v", err)
	}
	path := filepath.Join(dir, "runtime.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("fakenode listen: %v", err)
	}
	features := opts.Features
	if features == nil {
		features = []string{"driver_spi", "session_live", "keep_sessions", "history"}
	}
	n := &Node{
		t:          t,
		dir:        dir,
		SocketPath: path,
		ln:         ln,
		pending:    map[string]chan Frame{},
		features:   features,
		onRequest:  opts.OnRequest,
	}
	go n.acceptLoop()
	t.Cleanup(n.Close)
	return n
}

func (n *Node) acceptLoop() {
	for {
		conn, err := n.ln.Accept()
		if err != nil {
			return
		}
		n.mu.Lock()
		if n.closed {
			n.mu.Unlock()
			_ = conn.Close()
			return
		}
		// A new connection supersedes the previous one (reconnect test).
		old := n.conn
		n.conn = conn
		n.connDone = make(chan struct{})
		n.mu.Unlock()
		if old != nil {
			_ = old.Close()
		}
		go n.serveConn(conn)
	}
}

func (n *Node) serveConn(conn net.Conn) {
	reader := bufio.NewReader(conn)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			n.handleLine(line)
		}
		if err != nil {
			n.mu.Lock()
			if n.conn == conn {
				n.conn = nil
				if n.connDone != nil {
					close(n.connDone)
				}
			}
			n.mu.Unlock()
			return
		}
	}
}

func (n *Node) handleLine(line []byte) {
	var f Frame
	if err := json.Unmarshal(line, &f); err != nil {
		return
	}
	// Response to a node→runtime call. IDs are raw JSON tokens, so key by
	// the exact raw bytes rather than a Go-decoded string.
	if len(f.ID) > 0 && f.Method == "" && f.Event == "" {
		key := string(f.ID)
		n.mu.Lock()
		ch := n.pending[key]
		n.mu.Unlock()
		if ch != nil {
			select {
			case ch <- f:
			default:
			}
		}
		return
	}
	if f.Event != "" {
		n.record(Event{Kind: "event", Name: f.Event, Params: f.Params})
		return
	}
	if f.Method == "runtime.hello" {
		n.mu.Lock()
		n.hello++
		n.hellos = append(n.hellos, append(json.RawMessage(nil), f.Params...))
		n.mu.Unlock()
		n.reply(f.ID, map[string]any{
			"protocol":     1,
			"node_version": "fake-node",
			"hub":          true,
			"features":     n.features,
		}, nil)
		n.record(Event{Kind: "request", Name: f.Method, Params: f.Params})
		return
	}

	n.record(Event{Kind: "request", Name: f.Method, Params: f.Params})

	var (
		result any
		err    error
		rpcErr *RPCError
	)
	if n.onRequest != nil {
		result, err = n.onRequest(f.Method, f.Params)
		if err != nil {
			rpcErr = &RPCError{Code: "internal", Message: err.Error()}
			var re *RPCError
			if errors.As(err, &re) {
				rpcErr = re
			}
		}
	} else {
		rpcErr = &RPCError{Code: "unsupported", Message: "fake node: unsupported method " + f.Method}
	}
	n.reply(f.ID, result, rpcErr)
}

func (n *Node) record(ev Event) {
	n.mu.Lock()
	n.events = append(n.events, ev)
	n.mu.Unlock()
}

func (n *Node) reply(id json.RawMessage, result any, rpcErr *RPCError) {
	resp := Frame{ID: id, Error: rpcErr}
	if result != nil {
		raw, _ := json.Marshal(result)
		resp.Result = raw
	}
	b, _ := json.Marshal(resp)
	n.writeLine(b)
}

func (n *Node) writeLine(b []byte) {
	n.mu.Lock()
	conn := n.conn
	n.mu.Unlock()
	if conn == nil {
		return
	}
	_, _ = conn.Write(append(b, '\n'))
}

// HelloCount reports how many runtime.hello frames arrived.
func (n *Node) HelloCount() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.hello
}

// HelloParams returns a copy of the i-th hello params.
func (n *Node) HelloParams(i int) json.RawMessage {
	n.mu.Lock()
	defer n.mu.Unlock()
	if i < 0 || i >= len(n.hellos) {
		return nil
	}
	return append(json.RawMessage(nil), n.hellos[i]...)
}

// EventsNamed returns all recorded events/requests with the name.
func (n *Node) EventsNamed(name string) []Event {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []Event
	for _, ev := range n.events {
		if ev.Name == name {
			out = append(out, ev)
		}
	}
	return out
}

// WaitFor blocks until an event/request named want arrives or ctx ends.
func (n *Node) WaitFor(ctx context.Context, want string) (Event, error) {
	return n.waitMatch(ctx, want, false)
}

// WaitForEvent waits for an event notification (not a request) named want.
func (n *Node) WaitForEvent(ctx context.Context, want string) (Event, error) {
	return n.waitMatch(ctx, want, true)
}

func (n *Node) waitMatch(ctx context.Context, want string, eventOnly bool) (Event, error) {
	deadline, hasDeadline := ctx.Deadline()
	for {
		n.mu.Lock()
		for _, ev := range n.events {
			if ev.Name != want {
				continue
			}
			if eventOnly && ev.Kind != "event" {
				continue
			}
			n.mu.Unlock()
			return ev, nil
		}
		n.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return Event{}, err
		}
		timeout := 20 * time.Millisecond
		if hasDeadline {
			if d := time.Until(deadline); d < timeout {
				timeout = d
			}
		}
		timer := time.NewTimer(timeout)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Event{}, ctx.Err()
		case <-timer.C:
		}
	}
}

// Call sends a node→runtime request and decodes the result.
func (n *Node) Call(ctx context.Context, method string, params any, out any) error {
	n.mu.Lock()
	if n.closed || n.conn == nil {
		n.mu.Unlock()
		return errors.New("fakenode: no active connection")
	}
	n.nextID++
	id := fmt.Sprintf("n%d", n.nextID)
	// pending keys are raw JSON id tokens (including the quote bytes).
	key := string(json.RawMessage(`"` + id + `"`))
	ch := make(chan Frame, 1)
	n.pending[key] = ch
	conn := n.conn
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.pending, key)
		n.mu.Unlock()
	}()

	rawParams, _ := json.Marshal(params)
	frame := Frame{ID: json.RawMessage(key), Method: method, Params: rawParams}
	b, _ := json.Marshal(frame)
	if _, err := conn.Write(append(b, '\n')); err != nil {
		return err
	}
	select {
	case f := <-ch:
		if f.Error != nil {
			return f.Error
		}
		if out != nil && len(f.Result) > 0 {
			return json.Unmarshal(f.Result, out)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// DropActive closes the current runtime connection to force a reconnect.
func (n *Node) DropActive() {
	n.mu.Lock()
	conn := n.conn
	n.conn = nil
	done := n.connDone
	n.connDone = nil
	n.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
}

// WaitForConnection waits until a runtime connection is active.
func (n *Node) WaitForConnection(ctx context.Context) error {
	for {
		n.mu.Lock()
		conn := n.conn
		n.mu.Unlock()
		if conn != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Close shuts the node down and removes its socket directory.
func (n *Node) Close() {
	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return
	}
	n.closed = true
	conn := n.conn
	n.mu.Unlock()
	_ = n.ln.Close()
	if conn != nil {
		_ = conn.Close()
	}
	_ = os.RemoveAll(n.dir)
}
