// Package fakeapp is a deterministic Codex-family "traex app-server"
// implementation used by the traex E2E suite. It is a library plus a process
// entry: the E2E test binary re-executes itself with TRAEX_FAKE_APP=1 and
// TestMain hands stdio to Serve. It implements just the JSON-RPC surface the
// plugin uses (initialize, thread/start|resume, turn/start|interrupt,
// approvals) with scripted, synchronization-friendly behavior.
package fakeapp

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Config controls scripted behavior.
type Config struct {
	// SlowTurn makes "long-run" turns stream a delta then wait for interrupt.
	SlowTurn bool
}

// Server is the fake app-server JSON-RPC endpoint.
type Server struct {
	in  io.Reader
	out io.Writer
	mu  sync.Mutex

	nextID  int64
	threads map[string]*thread
	turns   map[string]*turn
	pending map[string]chan frame
	// Approvals records every approval answer frame received.
	Approvals chan ApprovalRecord
	// Audit appends one JSON record per inbound request/response to this
	// path when non-empty (set from TRAEX_FAKE_AUDIT by ServeProcess).
	Audit string
}

// AuditRecord is one audited JSON-RPC exchange.
type AuditRecord struct {
	Dir    string          `json:"dir"` // "in" request/notification from client, "answer" response to our request
	Method string          `json:"method,omitempty"`
	ID     string          `json:"id,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
	At     string          `json:"at"`
}

type thread struct {
	ID  string
	CWD string
}

type turn struct {
	ID              string
	ThreadID        string
	cancel          chan struct{}
	done            chan struct{}
	ignoreInterrupt bool
}

// ApprovalRecord records one approval round trip.
type ApprovalRecord struct {
	Method string
	ID     string
	Result json.RawMessage
	Err    *RPCError
}

type frame struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// RPCError is a JSON-RPC error.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// New creates a server over stdin/stdout.
func New(in io.Reader, out io.Writer) *Server {
	return &Server{
		in:        in,
		out:       out,
		threads:   map[string]*thread{},
		turns:     map[string]*turn{},
		pending:   map[string]chan frame{},
		Approvals: make(chan ApprovalRecord, 16),
	}
}

// Run serves until stdin closes.
func (s *Server) Run() error {
	reader := bufio.NewReader(s.in)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			if perr := s.handle(line); perr != nil {
				// Protocol-level handling errors are answered per request; a
				// bad frame must not kill the server.
				_ = perr
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func (s *Server) write(f frame) {
	b, _ := json.Marshal(f)
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.out.Write(append(b, '\n'))
}

func (s *Server) reply(id json.RawMessage, result any, rpcErr *RPCError) {
	f := frame{JSONRPC: "2.0", ID: id, Error: rpcErr}
	if result != nil {
		raw, _ := json.Marshal(result)
		f.Result = raw
	}
	s.write(f)
}

func (s *Server) notify(method string, params any) {
	raw, _ := json.Marshal(params)
	s.write(frame{JSONRPC: "2.0", Method: method, Params: raw})
}

func (s *Server) handle(line []byte) error {
	var f frame
	if err := json.Unmarshal(line, &f); err != nil {
		return err
	}
	// Responses to our server requests (approval answers).
	if f.Method == "" && len(f.ID) > 0 {
		s.recordApproval(f)
		s.audit(AuditRecord{Dir: "answer", ID: string(f.ID), Result: f.Result, Error: f.Error})
		s.mu.Lock()
		ch := s.pending[string(f.ID)]
		if ch != nil {
			select {
			case ch <- f:
			default:
			}
		}
		s.mu.Unlock()
		return nil
	}
	s.audit(AuditRecord{Dir: "in", Method: f.Method, ID: string(f.ID), Params: f.Params})
	switch f.Method {
	case "initialize":
		s.reply(f.ID, map[string]any{
			"codexHome": os.Getenv("TRAEX_HOME"),
			"userAgent": "fake-traex-app-server/1.0",
		}, nil)
	case "initialized":
		// notification, no reply
	case "thread/start":
		var p struct {
			CWD string `json:"cwd"`
		}
		_ = json.Unmarshal(f.Params, &p)
		id := "thread-" + randomSuffix()
		s.mu.Lock()
		s.threads[id] = &thread{ID: id, CWD: p.CWD}
		s.mu.Unlock()
		s.reply(f.ID, map[string]any{"thread": map[string]any{"id": id, "path": ""}}, nil)
	case "thread/resume":
		var p struct {
			ThreadID string `json:"threadId"`
		}
		_ = json.Unmarshal(f.Params, &p)
		s.mu.Lock()
		t := s.threads[p.ThreadID]
		if t == nil {
			t = &thread{ID: p.ThreadID}
			s.threads[p.ThreadID] = t
		}
		s.mu.Unlock()
		s.reply(f.ID, map[string]any{"thread": map[string]any{"id": t.ID}}, nil)
	case "thread/close":
		s.reply(f.ID, map[string]any{}, nil)
	case "thread/settings/update":
		s.reply(f.ID, map[string]any{}, nil)
	case "turn/start":
		s.handleTurnStart(f)
	case "turn/interrupt":
		s.handleInterrupt(f)
	default:
		if f.ID != nil {
			s.reply(f.ID, nil, &RPCError{Code: -32601, Message: "method not found: " + f.Method})
		}
	}
	return nil
}

type turnStartParams struct {
	ThreadID string `json:"threadId"`
	Input    []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"input"`
}

func (s *Server) handleTurnStart(f frame) {
	var p turnStartParams
	if err := json.Unmarshal(f.Params, &p); err != nil {
		s.reply(f.ID, nil, &RPCError{Code: -32602, Message: err.Error()})
		return
	}
	text := ""
	for _, in := range p.Input {
		if in.Type == "text" {
			text += in.Text
		}
	}
	turnID := "turn-" + randomSuffix()
	t := &turn{ID: turnID, ThreadID: p.ThreadID, cancel: make(chan struct{}), done: make(chan struct{}),
		ignoreInterrupt: strings.Contains(text, "no-settle")}
	s.mu.Lock()
	s.turns[turnID] = t
	s.mu.Unlock()

	s.reply(f.ID, map[string]any{"turn": map[string]any{"id": turnID, "status": "in_progress"}}, nil)
	s.notify("turn/started", map[string]any{"threadId": p.ThreadID, "turnId": turnID,
		"turn": map[string]any{"id": turnID, "status": "in_progress"}})

	go s.runTurn(t, text)
}

func (s *Server) runTurn(t *turn, text string) {
	defer close(t.done)
	// Crash script: a turn whose prompt asks for a hard exit kills the fake
	// process without a turn/completed so the driver's crash recovery can be
	// exercised end to end.
	if strings.Contains(text, "crash-now") {
		time.Sleep(50 * time.Millisecond)
		os.Exit(3)
	}
	// Approval script: ask the client and wait for its answer.
	if strings.Contains(text, "approval-please") {
		s.askApproval(t)
	}

	// Gate script: pause before emitting any item so a test can place a
	// rollout predecessor on disk first, deterministically reproducing the
	// live-before-poll ordering race (P1-3). The test signals via
	// $TRAE_HOME/ark-gate.ready; the fake advertises readiness with
	// ark-gate.waiting.
	if strings.Contains(text, "ark-gate-before-item") {
		s.waitArkGate(t)
	}

	if strings.Contains(text, "long-run") {
		s.notify("item/agentMessage/delta", map[string]any{
			"threadId": t.ThreadID, "turnId": t.ID, "delta": "working…",
		})
		select {
		case <-t.cancel:
			s.notify("turn/completed", map[string]any{
				"threadId": t.ThreadID, "turnId": t.ID,
				"turn": map[string]any{"id": t.ID, "status": "interrupted"},
			})
			return
		case <-time.After(30 * time.Second):
		}
	}

	// no-settle ignores turn/interrupt and never emits turn/completed, letting
	// the driver's bounded wait report settled:false.
	if strings.Contains(text, "no-settle") {
		s.notify("item/agentMessage/delta", map[string]any{
			"threadId": t.ThreadID, "turnId": t.ID, "delta": "still running",
		})
		time.Sleep(30 * time.Second)
		return
	}

	reply := "fake answer for: " + text
	// Emit the reply as one delta so consumers can assert the complete text,
	// plus a couple of smaller chunks to exercise streaming accumulation.
	chunks := splitChunks(reply)
	if len(chunks) == 0 {
		chunks = []string{reply}
	}
	for _, chunk := range chunks {
		s.notify("item/agentMessage/delta", map[string]any{
			"threadId": t.ThreadID, "turnId": t.ID, "delta": chunk,
		})
	}
	// Also emit the whole reply as a final coalesced delta, matching app-server
	// behavior where the completed item text is available.
	s.notify("item/agentMessage/delta", map[string]any{
		"threadId": t.ThreadID, "turnId": t.ID, "delta": reply,
	})
	s.notify("item/completed", map[string]any{
		"threadId": t.ThreadID, "turnId": t.ID,
		"item": map[string]any{"type": "agentMessage", "id": "item-" + t.ID, "text": reply, "status": "completed"},
	})
	s.notify("turn/completed", map[string]any{
		"threadId": t.ThreadID, "turnId": t.ID,
		"turn": map[string]any{"id": t.ID, "status": "completed"},
	})
}

func (s *Server) askApproval(t *turn) {
	id := "appr-" + randomSuffix()
	key := `"` + id + `"`
	params := map[string]any{
		"threadId": t.ThreadID,
		"turnId":   t.ID,
		"itemId":   "cmd-1",
		"kind":     "command",
		"command":  []string{"echo", "hello"},
		"cwd":      "/work",
	}
	ch := make(chan frame, 1)
	s.mu.Lock()
	s.pending[key] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pending, key)
		s.mu.Unlock()
	}()
	s.write(frame{JSONRPC: "2.0", ID: json.RawMessage(key),
		Method: "item/commandExecution/requestApproval", Params: mustJSON(params)})
	select {
	case <-ch:
		// The answer was recorded by recordApproval; the turn continues.
	case <-t.cancel:
		return
	case <-time.After(10 * time.Second):
	}
}

func (s *Server) recordApproval(f frame) {
	rec := ApprovalRecord{ID: string(f.ID), Result: f.Result, Err: f.Error}
	select {
	case s.Approvals <- rec:
	default:
	}
}

// waitArkGate blocks a scripted turn until the test creates
// $TRAE_HOME/ark-gate.ready. It first writes ark-gate.waiting so the test can
// synchronize on the blocked point. A timeout or cancellation releases the
// turn rather than hanging the suite.
func (s *Server) waitArkGate(t *turn) {
	home := os.Getenv("TRAE_HOME")
	if home == "" {
		home = os.TempDir()
	}
	ready := filepath.Join(home, "ark-gate.ready")
	waiting := filepath.Join(home, "ark-gate.waiting")
	_ = os.Remove(ready)
	_ = os.WriteFile(waiting, []byte("waiting"), 0o644)
	defer os.Remove(waiting)

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-t.cancel:
			return
		default:
		}
		if _, err := os.Stat(ready); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *Server) handleInterrupt(f frame) {
	var p struct {
		ThreadID string `json:"threadId"`
		TurnID   string `json:"turnId"`
	}
	_ = json.Unmarshal(f.Params, &p)
	s.mu.Lock()
	t := s.turns[p.TurnID]
	s.mu.Unlock()
	if t != nil && !t.ignoreInterrupt {
		select {
		case <-t.cancel:
		default:
			close(t.cancel)
		}
	}
	s.reply(f.ID, map[string]any{}, nil)
}

// WaitApproval waits for the next recorded approval answer.
func (s *Server) WaitApproval(timeout time.Duration) (ApprovalRecord, bool) {
	select {
	case r := <-s.Approvals:
		return r, true
	case <-time.After(timeout):
		return ApprovalRecord{}, false
	}
}

func splitChunks(text string) []string {
	if text == "" {
		return nil
	}
	words := strings.Fields(text)
	var out []string
	for _, w := range words {
		out = append(out, w+" ")
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func randomSuffix() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ServeProcess is the re-exec entry: detects --version and otherwise serves
// the JSON-RPC protocol on stdio.
func ServeProcess(args []string, stdin io.Reader, stdout io.Writer, stderr io.Writer) int {
	for _, a := range args {
		if a == "--version" || a == "-v" {
			fmt.Fprintln(stdout, "traex 0.0.0-fake")
			return 0
		}
	}
	srv := New(stdin, stdout)
	srv.Audit = os.Getenv("TRAEX_FAKE_AUDIT")
	if err := srv.Run(); err != nil && err != io.EOF {
		fmt.Fprintln(stderr, "fakeapp:", err)
		return 1
	}
	return 0
}

func (s *Server) audit(rec AuditRecord) {
	if s.Audit == "" {
		return
	}
	rec.At = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(rec)
	f, err := os.OpenFile(s.Audit, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}
