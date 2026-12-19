package hub

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// largePrompt is a new conversation's body with n bytes in base64 as its prompt (an attached file): 16 MiB make the
// 22.4 MB body of a large upload.
func largePrompt(n int) []byte {
	raw := make([]byte, n)
	for i := range raw {
		raw[i] = byte(i*7 + i>>8)
	}
	b, _ := json.Marshal(map[string]string{"prompt": base64.StdEncoding.EncodeToString(raw), "purpose": "none"})
	return b
}

// answeringManager is a hub whose manager answers every request at once with a 400 and nothing else, reading no more
// of the line than its id: what a relay costs is the hub's side alone.
func answeringManager(tb testing.TB) *Hub {
	tb.Helper()
	in, out := io.Pipe()
	hp := rpc.New("h", answerAtOnce{out})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = hp.Serve(ctx, in) }()
	tb.Cleanup(func() { cancel(); hp.Close(io.EOF); _ = out.Close(); _ = in.Close() })
	h := &Hub{logger: log.New(io.Discard, "", 0)}
	h.bus.current = map[string]*busConn{busAssistant: {peer: hp}}
	return h
}

// answerAtOnce answers each request line written to it with {"id":…,"result":{"status":400}}.
type answerAtOnce struct{ w io.Writer }

func (a answerAtOnce) Write(line []byte) (int, error) {
	id, _, _ := bytes.Cut(bytes.TrimPrefix(line, []byte(`{"id":"`)), []byte(`"`))
	_, err := fmt.Fprintf(a.w, `{"id":%q,"result":{"status":400}}`+"\n", id)
	return len(line), err
}

// relayOnce relays body as an app's POST of a new conversation, with its Content-Length.
func relayOnce(tb testing.TB, h *Hub, body []byte) {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.relayHTTP(w, r, busAssistant, true, false)
	if w.Code != http.StatusBadRequest {
		tb.Fatalf("relayed: %d %s", w.Code, w.Body)
	}
}

// BenchmarkRelay22MB relays a 22.4 MB request body (16 MiB of base64 in its prompt) to a manager that answers at
// once: the slot's side of one large upload.
func BenchmarkRelay22MB(b *testing.B) {
	h, body := answeringManager(b), largePrompt(16<<20)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		relayOnce(b, h, body)
	}
}

// BenchmarkRelay1K relays a 1 KiB request body, as most requests have: the relay of a large upload must not cost
// the small ones.
func BenchmarkRelay1K(b *testing.B) {
	h, body := answeringManager(b), largePrompt(700)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for b.Loop() {
		relayOnce(b, h, body)
	}
}

// The manager reads on the negotiated relay, discarding each frame after
// counting it. This isolates body staging from a manager's full-body allocation.
func BenchmarkRelayNegotiated22MB(b *testing.B) {
	h := &Hub{cfg: &Config{}, logger: log.New(io.Discard, "", 0)}
	h.bus.idents = &memIdents{}
	token, err := h.createBusToken(b.Context(), busAssistant, "fixture")
	if err != nil {
		b.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(h.serveRelay))
	defer srv.Close()
	a, z := net.Pipe()
	defer a.Close()
	defer z.Close()
	hp, mp := rpc.New("h", a), rpc.New("m", z)
	h.bus.current = map[string]*busConn{busAssistant: {peer: hp, presence: busPresence{Capabilities: []string{assistantwire.CapabilityHTTPBodyStream}}}}
	mp.OnRequest = func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		var req assistantwire.HTTPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		if req.BodyStream == nil {
			return nil, errors.New("expected negotiated upload")
		}
		ws, err := bus.DialAt(ctx, srv.URL, token, nil, devicewire.RelayPath, url.Values{"id": {req.BodyStream.ID}}.Encode())
		if err != nil {
			return nil, err
		}
		defer ws.CloseNow()
		ws.SetReadLimit(bus.BodyChunk)
		var size int64
		for {
			typ, r, err := ws.Reader(ctx)
			if err != nil {
				if websocket.CloseStatus(err) == websocket.StatusNormalClosure && size == req.BodyStream.Size {
					break
				}
				return nil, err
			}
			if typ != websocket.MessageBinary {
				return nil, errors.New("expected body frame")
			}
			n, err := io.Copy(io.Discard, r)
			if err != nil {
				return nil, err
			}
			size += n
		}
		return assistantwire.HTTPResponse{Status: 400}, nil
	}
	go hp.Serve(b.Context(), a)
	go mp.Serve(b.Context(), z)
	body := largePrompt(16 << 20)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		relayOnce(b, h, body)
	}
}

func BenchmarkSparseSessionFanout(b *testing.B) {
	h := &Hub{clients: make(map[*client]struct{})}
	for range 4096 {
		c := &client{}
		addTestClient(h, c)
	}
	c := &client{subs: map[[2]string]bool{{"m", "s"}: true}, out: make(chan []byte, 1)}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	msg := deltaPush{Type: "delta", MachineID: "m", SessionID: "s", Text: "text"}
	for b.Loop() {
		h.toSubscribers("m", "s", msg)
		<-c.out
	}
}

func BenchmarkLegacySocketFanout(b *testing.B) {
	h := &Hub{clients: make(map[*client]struct{})}
	var clients []*client
	for range 48 {
		c := &client{out: make(chan []byte, 1)}
		clients = append(clients, c)
		h.mu.Lock()
		h.clients[c] = struct{}{}
		h.mu.Unlock()
	}
	data := append([]byte(`{"type":"notice","link":"persona://session/x","body":"`), bytes.Repeat([]byte("x"), 8192)...)
	data = append(data, '"', '}')
	for b.Loop() {
		h.broadcastRaw("notice", data)
		for _, c := range clients {
			<-c.out
		}
	}
}
