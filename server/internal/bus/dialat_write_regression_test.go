package bus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/rpc"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRefusalAtDiagnosticBoundary(t *testing.T) {
	const code = `{"code":"token_revoked"}`
	padded := code + strings.Repeat(" ", 1024-len(code))
	for _, tc := range []struct {
		name, body                 string
		chunked, truncate, revoked bool
	}{
		{"length", padded, false, false, true},
		{"chunked", padded, true, false, true},
		{"trailing whitespace", padded + "\r\n\t ", true, false, true},
		{"trailing value", padded + "{}", true, false, false},
		{"missing final chunk", padded, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if !tc.chunked {
					w.Header().Set("Content-Length", strconv.Itoa(len(tc.body)))
				}
				w.WriteHeader(http.StatusUnauthorized)
				if tc.chunked {
					w.(http.Flusher).Flush()
				}
				_, _ = io.WriteString(w, tc.body)
				if tc.truncate {
					w.(http.Flusher).Flush()
					panic(http.ErrAbortHandler)
				}
			}))
			defer srv.Close()
			_, busErr := Dial(t.Context(), srv.URL, "t", nil)
			_, relayErr := DialAt(t.Context(), srv.URL, "t", nil, "/relay", "")
			for _, err := range []error{busErr, relayErr} {
				if !errors.Is(err, ErrRejected) || errors.Is(err, ErrRevoked) != tc.revoked {
					t.Fatalf("refusal = %v, want revoked %t", err, tc.revoked)
				}
			}
		})
	}
}

func TestPrefixedEndpointPaths(t *testing.T) {
	const hub = "https://hub.example/tenant"
	for _, tc := range []struct{ path, want string }{{"/", ""}, {"", ""}, {"/api/item", "/api/item"}} {
		want := hub + tc.want
		u, err := HTTPURL(hub, tc.path)
		if err != nil || u != want {
			t.Fatalf("HTTPURL(%q) = %q, %v; want %q", tc.path, u, err, want)
		}
		var target string
		hc := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			target = r.URL.String()
			return nil, io.ErrClosedPipe
		})}
		_, _ = DialAt(t.Context(), hub, "t", hc, tc.path, "")
		if target != want {
			t.Fatalf("DialAt(%q) requested %q, want %q", tc.path, target, want)
		}
	}
}

func TestDialAtSchemeTimeoutAndRevokedToken(t *testing.T) {
	for _, tc := range []struct {
		hub               string
		status            int
		payload, reason   string
		rejected, revoked bool
	}{
		{hub: "ftp://hub.example", reason: "want http(s)://"},
		{hub: "file://hub.example/tmp", reason: "want http(s)://"},
		{hub: "https://hub.example", status: 403, payload: `{"error":"summary","detail":"relay closed"}`, reason: "relay closed"},
		{hub: "https://hub.example", status: 401, payload: `{"code":"token_revoked"}`, rejected: true, revoked: true},
		{hub: "https://hub.example", status: 401, payload: `{"error":"unauthorized"}`, rejected: true},
	} {
		calls := 0
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls++
			if _, ok := r.Context().Deadline(); !ok {
				t.Fatal("unbounded upgrade")
			}
			return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.payload))}, nil
		})}
		_, err := DialAt(context.Background(), tc.hub, "test", client, "/relay", "id=1")
		if err == nil || !strings.Contains(err.Error(), tc.reason) || errors.Is(err, ErrRevoked) != tc.revoked || errors.Is(err, ErrRejected) != tc.rejected {
			t.Fatalf("%s, status %d: %v", tc.hub, tc.status, err)
		}
		if tc.status == 0 && (calls != 0 || !strings.Contains(err.Error(), "bad hub url")) || tc.status != 0 && calls != 1 {
			t.Fatalf("%s: %d calls, %v", tc.hub, calls, err)
		}
	}
}

func TestConnWriteBoundsPartialBufferAndReportsWrittenBytes(t *testing.T) {
	const limit = 64
	over := strings.Repeat("x", limit+1)
	for _, tc := range []struct{ name, partial, input, accepted string }{
		{"growing partial", over[:40], over[40:], ""},
		{"single partial", "", over, ""},
		{"complete after good line", "", "first\n" + over + "\n", "first\n"},
		{"partial after good line", "", "first\n" + over, "first\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, peer := wsPair(t, false)
			c := newConn(t.Context(), client, limit)
			if n, err := c.Write([]byte(tc.partial)); err != nil || n != len(tc.partial) {
				t.Fatalf("partial: %d, %v", n, err)
			}
			n, err := c.Write([]byte(tc.input))
			if n != len(tc.accepted) || !errors.Is(err, rpc.ErrMessageTooLarge) || len(c.wbuf) != 0 {
				t.Fatalf("rejected: %d, %v, %d bytes retained", n, err, len(c.wbuf))
			}
			if n, err := c.Write([]byte("after\n")); err != nil || n != 6 {
				t.Fatalf("recovery: %d, %v", n, err)
			}
			for _, want := range strings.Split(tc.accepted+"after", "\n") {
				if _, got, err := peer.Read(t.Context()); err != nil || string(got) != want {
					t.Fatalf("frame %q, %v; want %q", got, err, want)
				}
			}
		})
	}
}

func TestConnWriteBlankAndTerminalLines(t *testing.T) {
	ws, peer := wsPair(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := newConn(ctx, ws, keptLine)
	_, err := c.Write([]byte(" "))
	requireNoError(t, err)
	capacity := cap(c.wbuf)
	blank := append(bytes.Repeat([]byte(" "), keptLine-1), '\n')
	if n, err := c.Write(blank); n != len(blank) || err != nil || cap(c.wbuf) != capacity {
		t.Fatalf("split blank: consumed %d, retained %d, error %v", n, cap(c.wbuf), err)
	}
	peer.CloseRead(t.Context())
	requireNoError(t, c.Close())
	for _, input := range []string{"", "\n \t\n", strings.Repeat(" ", keptLine+1) + "\n"} {
		if n, err := c.Write([]byte(input)); n != len(input) || err != nil {
			t.Fatalf("closed blank write: %d/%d, %v", n, len(input), err)
		}
	}
	if n, err := c.Write([]byte("line\n")); n != 0 || err == nil || !strings.HasPrefix(err.Error(), "failed to write msg:") {
		t.Fatalf("closed message: %d, %v", n, err)
	}
	cancel()
	if n, err := c.Write(nil); n != 0 || err != nil {
		t.Fatalf("canceled empty write: %d, %v", n, err)
	}
	if n, err := c.Write([]byte("\n" + strings.Repeat("x", keptLine+1) + "\n")); n != 1 || !errors.Is(err, rpc.ErrMessageTooLarge) {
		t.Fatalf("closed oversized message: %d, %v", n, err)
	}
}

// A real bus peer records handshakes and supports requests in both directions.
func testPeerServer(t *testing.T, limit int, configure func(*rpc.Peer)) (string, *atomic.Int32) {
	t.Helper()
	var dials atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc(Path, func(w http.ResponseWriter, r *http.Request) {
		dials.Add(1)
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn := newConn(r.Context(), ws, int64(orDefault(limit, MaxMessage)))
		p := rpc.New("h", conn)
		if limit > 0 {
			p.ReadLimit, p.WriteLimit = limit, limit
		}
		p.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			if method == "manager.hello" {
				return map[string]any{"name": "assistant"}, nil
			}
			return map[string]any{"ok": true, "method": method}, nil
		}
		if configure != nil {
			configure(p)
		}
		_ = p.Serve(r.Context(), conn)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, &dials
}

func limitClient(hub string, log *logLines) *Client {
	return &Client{Hub: hub, Token: "t", HelloMethod: "manager.hello", Uncompressed: true, Logf: log.logf,
		HelloParams: func() any { return map[string]any{"id": "assistant"} }}
}

func TestClientOversizedEventDoesNotDisconnectBus(t *testing.T) {
	hub, dials := testPeerServer(t, 0, nil)
	var log logLines
	c := limitClient(hub, &log)
	c.Backoff, c.MaxBackoff = 50*time.Millisecond, 100*time.Millisecond
	ctx, _, _ := runClient(t, c)
	requireNoError(t, c.Wait(ctx))
	firstPeer := c.Peer()
	if firstPeer == nil {
		t.Fatal("expected connected peer")
	}

	// An oversized payload marker must never appear in diagnostics.
	const secretMarker = "PRIVATE_PAYLOAD_CONTENT_DO_NOT_LOG"
	payload := make([]byte, 0, MaxMessage+64)
	payload = append(payload, `{"machine_id":"box","pad":"`...)
	payload = append(payload, secretMarker...)
	payload = append(payload, bytes.Repeat([]byte("a"), MaxMessage)...)
	payload = append(payload, `"}`...)

	err := c.Notify("fleet.sessions", rpc.Marshaled(payload))
	if !errors.Is(err, rpc.ErrMessageTooLarge) {
		t.Fatalf("oversized fleet.sessions event err = %v, want rpc.ErrMessageTooLarge", err)
	}

	// The exact same connection must stay alive and keep answering RPCs.
	var out struct {
		OK     bool   `json:"ok"`
		Method string `json:"method"`
	}
	if err := c.Call(ctx, "ping", nil, &out); err != nil || !out.OK || out.Method != "ping" {
		t.Fatalf("ping after oversized event failed: out=%+v err=%v logs=%q", out, err, log.all())
	}
	if got := c.Peer(); got != firstPeer {
		t.Fatalf("bus peer changed after oversized event (%p -> %p, dials=%d, logs=%q)", firstPeer, got, dials.Load(), log.all())
	}
	if got := dials.Load(); got != 1 {
		t.Fatalf("dials = %d, want 1 (connection must not disconnect)", got)
	}
	joined := strings.Join(log.all(), "\n")
	if !strings.Contains(joined, "fleet.sessions") || strings.Contains(joined, secretMarker) {
		t.Fatalf("expected diagnostic with operation name and without payload contents; logs=%q", joined)
	}
}

// The same bus connection must carry bidirectional RPC after each limit rejection.
func TestClientWriteLimitExactBoundaryAndRecovery(t *testing.T) {
	const limit = 2048
	const secretMarker = "SECRET_BUS_CONTENT_MUST_NOT_APPEAR"

	var serverPeer atomic.Pointer[rpc.Peer]
	gotEvents := make(chan int, 4)
	hub, dials := testPeerServer(t, limit, func(p *rpc.Peer) {
		p.OnEvent = func(event string, params json.RawMessage) {
			if event == "fleet.sessions" {
				gotEvents <- len(params)
			}
		}
		serverPeer.Store(p)
	})
	var log logLines
	c := limitClient(hub, &log)
	c.maxMessage = limit
	c.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == "devices.big" {
			return map[string]string{"secret": secretMarker, "pad": strings.Repeat("r", limit)}, nil
		}
		return map[string]any{"ok": true, "method": method}, nil
	}
	ctx, _, _ := runClient(t, c)
	requireNoError(t, c.Wait(ctx))
	firstPeer := c.Peer()

	// Exact limit line (including trailing '\n') passes end-to-end through bus.Conn and rpc.Peer.Serve.
	const eventPrefix = `{"event":"fleet.sessions","params":`
	const eventSuffix = "}\n"
	const bodyHead = `{"p":"`
	const bodyTail = `"}`
	exactPad := limit - len(eventPrefix) - len(eventSuffix) - len(bodyHead) - len(bodyTail)
	exactParams := rpc.Marshaled(bodyHead + strings.Repeat("x", exactPad) + bodyTail)
	if err := c.Notify("fleet.sessions", exactParams); err != nil {
		t.Fatalf("exact-limit event failed: %v", err)
	}
	if n := receiveWithin(t, gotEvents, 5*time.Second, "exact-limit event did not arrive"); n != len(exactParams) {
		t.Fatalf("received event params length = %d, want %d", n, len(exactParams))
	}

	// One byte over the limit is rejected locally without touching the socket.
	overParams := rpc.Marshaled(bodyHead + secretMarker + strings.Repeat("x", exactPad-len(secretMarker)+1) + bodyTail)
	if err := c.Notify("fleet.sessions", overParams); !errors.Is(err, rpc.ErrMessageTooLarge) {
		t.Fatalf("over-limit event err = %v, want ErrMessageTooLarge", err)
	}

	// Oversized outgoing Call is rejected locally.
	if err := c.Call(ctx, "devices.push", map[string]string{"secret": secretMarker, "pad": strings.Repeat("q", limit)}, nil); !errors.Is(err, rpc.ErrMessageTooLarge) {
		t.Fatalf("over-limit Call err = %v, want ErrMessageTooLarge", err)
	}

	// Oversized handler reply from client -> server returns a bounded RPC error without dropping the bus.
	sp := serverPeer.Load()
	err := sp.Call(ctx, "devices.big", nil, nil)
	var re *rpc.Error
	if !errors.As(err, &re) {
		t.Fatalf("over-limit reply err = %T %v, want *rpc.Error", err, err)
	}
	if !strings.Contains(re.Message, "devices.big") || strings.Contains(re.Message, secretMarker) {
		t.Fatalf("unexpected over-limit reply error: %q", re.Message)
	}

	// Normal calls in both directions continue on the exact same connection.
	var out struct {
		OK bool `json:"ok"`
	}
	if err := c.Call(ctx, "ping", nil, &out); err != nil || !out.OK {
		t.Fatalf("client->server ping failed: out=%+v err=%v", out, err)
	}
	out.OK = false
	if err := sp.Call(ctx, "devices.ping", nil, &out); err != nil || !out.OK {
		t.Fatalf("server->client ping failed: out=%+v err=%v", out, err)
	}
	if c.Peer() != firstPeer || dials.Load() != 1 {
		t.Fatalf("connection did not stay intact: samePeer=%v dials=%d", c.Peer() == firstPeer, dials.Load())
	}
	joined := strings.Join(log.all(), "\n")
	for _, want := range []string{"fleet.sessions", "devices.push", "devices.big", strconv.Itoa(limit + 1)} {
		if !strings.Contains(joined, want) {
			t.Errorf("logs missing %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, secretMarker) {
		t.Fatalf("logs leaked secret payload content:\n%s", joined)
	}
}

// Conn.Write rejects a line larger than its limit before calling ws.Write, leaving the WebSocket usable.
func TestConnSendRejectsOverLimitWithoutClosing(t *testing.T) {
	ctx := context.Background()
	const limit = 512
	cws, sws := wsPair(t, false)
	sws.SetReadLimit(limit)
	c := newConn(ctx, cws, limit)

	exact := bytes.Repeat([]byte("a"), limit)
	if _, err := c.Write(append(bytes.Clone(exact), '\n')); err != nil {
		t.Fatalf("Write at exact limit failed: %v", err)
	}
	if _, got, err := sws.Read(ctx); err != nil || !bytes.Equal(got, exact) {
		t.Fatalf("read exact message: len=%d err=%v", len(got), err)
	}

	over := append(bytes.Repeat([]byte("b"), limit+1), '\n')
	if _, err := c.Write(over); !errors.Is(err, rpc.ErrMessageTooLarge) {
		t.Fatalf("Write over limit err = %v, want ErrMessageTooLarge", err)
	}

	// Connection stays open for subsequent messages.
	if _, err := c.Write([]byte("after\n")); err != nil {
		t.Fatalf("Write after rejection failed: %v", err)
	}
	if _, got, err := sws.Read(ctx); err != nil || string(got) != "after" {
		t.Fatalf("read after rejection = %q, %v", got, err)
	}
}
