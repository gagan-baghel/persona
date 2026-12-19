package voice

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// The link's read loop never waits on a listener: one whose events are full is marked dirty (its next check reads
// everything again), and the rest still get theirs.
func TestHubLinkDispatchNeverBlocks(t *testing.T) {
	h := newHubLink(newHubClient("http://127.0.0.1:1", "t"), log.New(io.Discard, "", 0).Printf)
	slow, quick := h.listen(), h.listen()
	defer slow.close()
	defer quick.close()
	k := linkKey{"m", "s"}
	slow.watch(k, 0)
	quick.watch(k, 0)
	done := make(chan struct{})
	go func() {
		for range listenerEvents + 10 {
			h.dispatch(linkEvent{key: k, ended: true})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("dispatch waited on a full listener")
	}
	if !slow.dirty.Load() {
		t.Fatal("the full listener was not marked dirty")
	}
	if ev := <-quick.events; ev.key != k || !ev.ended {
		t.Fatalf("%+v", ev)
	}
	// Only the listeners watching a conversation hear of it.
	other := h.listen()
	defer other.close()
	h.dispatch(linkEvent{key: k})
	select {
	case ev := <-other.events:
		t.Fatalf("an unwatched conversation's event: %+v", ev)
	default:
	}
}

// What the hub pushes: a turn's end (turn_duration, the main conversation's empty delta, a Stop hook), a changed
// state; not every step, not what nobody watches.
func TestHubLinkReadsTheHubsEvents(t *testing.T) {
	h := newHubLink(newHubClient("http://127.0.0.1:1", "t"), log.New(io.Discard, "", 0).Printf)
	l := h.listen()
	defer l.close()
	l.watch(linkKey{"m", "s"}, 0)
	next := func() (linkEvent, bool) {
		select {
		case ev := <-l.events:
			return ev, true
		default:
			return linkEvent{}, false
		}
	}
	h.handle([]byte(`{"type":"hello","locale":"ja","hub_id":"h1"}`))
	if h.language() != "ja" {
		t.Fatalf("locale %q", h.language())
	}
	for _, raw := range []string{
		`{"type":"items","machine_id":"m","session_id":"s","items":[{"seq":3,"kind":"text"},{"seq":4,"kind":"turn_duration","turn_duration":{"duration_ms":5}}]}`,
		`{"type":"delta","machine_id":"m","session_id":"s","text":""}`,
		`{"type":"hook_event","machine_id":"m","session_id":"s","event":"Stop"}`,
	} {
		h.handle([]byte(raw))
		if ev, ok := next(); !ok || !ev.ended {
			t.Errorf("%s: %+v %v", raw, ev, ok)
		}
	}
	for _, raw := range []string{
		`{"type":"items","machine_id":"m","session_id":"s","items":[{"seq":5,"kind":"text"}]}`,
		`{"type":"delta","machine_id":"m","session_id":"s","text":"写到一半"}`,
		`{"type":"items","machine_id":"m","session_id":"other","items":[{"seq":4,"turn_duration":{"duration_ms":5}}]}`,
	} {
		h.handle([]byte(raw))
		if ev, ok := next(); ok {
			t.Errorf("%s: %+v", raw, ev)
		}
	}
	working := `{"type":"sessions","machine_id":"m","sessions":[{"session_id":"s","status":"working","updated_at":"2026-11-06T00:00:01Z"}]}`
	h.handle([]byte(working))
	if _, ok := next(); !ok {
		t.Fatal("a changed state was not told")
	}
	h.handle([]byte(`{"type":"sessions","machine_id":"m","sessions":[{"session_id":"s","status":"working","updated_at":"2026-11-06T00:00:09Z"}]}`))
	if ev, ok := next(); ok {
		t.Fatalf("a step that changed nothing a run looks at: %+v", ev)
	}
}

// A subscription catches up, after a reconnect, from the last line the link saw of the conversation (a batch's to_seq
// or its last item), not from where the call or a run began: what is replayed is only what it missed.
func TestHubLinkCatchesUpFromWhatItSaw(t *testing.T) {
	h := newHubLink(newHubClient("http://127.0.0.1:1", "t"), log.New(io.Discard, "", 0).Printf)
	l := h.listen()
	defer l.close()
	k := linkKey{"m", "s"}
	l.watch(k, 5)
	since := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.since[k]
	}
	for _, c := range []struct {
		raw  string
		want int
	}{
		{`{"type":"items","machine_id":"m","session_id":"s","items":[{"seq":6},{"seq":7,"turn_duration":{"duration_ms":5}}]}`, 7},
		{`{"type":"items","machine_id":"m","session_id":"s","items":[],"to_seq":9}`, 9},
		{`{"type":"items","machine_id":"m","session_id":"s","items":[{"seq":8}],"backlog":true}`, 9}, // never back
		{`{"type":"items","machine_id":"m","session_id":"other","items":[{"seq":40}]}`, 9},
	} {
		h.handle([]byte(c.raw))
		if got := since(); got != c.want {
			t.Fatalf("%s: since %d, want %d", c.raw, got, c.want)
		}
	}
	h.mu.Lock()
	_, other := h.since[linkKey{"m", "other"}]
	h.mu.Unlock()
	if other {
		t.Fatal("an unwatched conversation got a catch-up point")
	}
	l.watch(k, 3) // a run's base before what was seen: its turn's end is caught up too
	if got := since(); got != 3 {
		t.Fatalf("since %d after a watch from 3", got)
	}
}

type hubWSFrame struct {
	Type      string `json:"type"`
	MachineID string `json:"machine_id"`
	SessionID string `json:"session_id"`
}

type hubWSConn struct {
	frames chan hubWSFrame
	closed chan struct{}
}

func startFakeHubWS(t *testing.T, reject func(n int) bool) (*httptest.Server, chan *hubWSConn) {
	t.Helper()
	srvCtx, srvCancel := context.WithCancel(context.Background())
	conns := make(chan *hubWSConn, 8)
	var dials atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/ws" {
			http.NotFound(w, r)
			return
		}
		n := int(dials.Add(1))
		if reject != nil && reject(n) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		hc := &hubWSConn{frames: make(chan hubWSFrame, 32), closed: make(chan struct{})}
		conns <- hc
		defer close(hc.closed)
		defer c.CloseNow()
		for {
			_, b, err := c.Read(srvCtx)
			if err != nil {
				return
			}
			var f hubWSFrame
			if json.Unmarshal(b, &f) == nil {
				hc.frames <- f
			}
		}
	}))
	t.Cleanup(func() {
		srvCancel()
		srv.Close()
	})
	return srv, conns
}

func waitHubFrame(t *testing.T, ch <-chan hubWSFrame, typ, session string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case f := <-ch:
			if f.Type == typ && f.SessionID == session {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s frame for session %q", typ, session)
		}
	}
}

// A superseded session finishing its dial after the last listener closed and a new listener established a fresh
// connection must not overwrite h.conn, wipe h.seen, write frames on the stale socket, or clear h.conn back to nil
// on exit.
func TestHubLinkSupersededSessionDoesNotClobberActiveConn(t *testing.T) {
	srv, conns := startFakeHubWS(t, nil)
	h := newHubLink(newHubClient(srv.URL, "t"), log.New(io.Discard, "", 0).Printf)

	l := h.listen()
	defer l.close()
	k1 := linkKey{"m", "s1"}
	l.watch(k1, 0)

	liveWS := <-conns
	waitHubFrame(t, liveWS.frames, "subscribe", "s1")

	// Populate h.seen for k1 so we can verify a stale session does not clear it.
	h.handle([]byte(`{"type":"sessions","machine_id":"m","sessions":[{"session_id":"s1","status":"working"}]}`))

	// Simulate an older run's session finishing websocket.Dial after l's active connection is already installed.
	staleCtx, staleCancel := context.WithCancel(context.Background())
	defer staleCancel()
	staleDone := make(chan struct{})
	go func() {
		defer close(staleDone)
		_, _ = h.session(staleCtx)
	}()

	staleWS := <-conns
	staleGotSubscribe := false
	select {
	case <-staleDone:
	case f := <-staleWS.frames:
		if f.Type == "subscribe" {
			staleGotSubscribe = true
		}
		staleCancel()
		<-staleDone
	case <-time.After(3 * time.Second):
		staleCancel()
		t.Fatal("superseded session did not finish")
	}

	select {
	case <-staleWS.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("superseded WebSocket was not closed")
	}

	if staleGotSubscribe {
		t.Errorf("superseded session sent subscribe frames on the stale connection")
	}

	h.mu.Lock()
	activeConn := h.conn
	seenK1 := h.seen[k1]
	h.mu.Unlock()
	if activeConn == nil {
		t.Fatalf("active h.conn was clobbered to nil by the superseded session")
	}
	if seenK1 == "" {
		t.Errorf("active h.seen entry was cleared by the superseded session")
	}

	// New watches on the live listener must still subscribe over the live connection.
	l.watch(linkKey{"m", "s2"}, 0)
	waitHubFrame(t, liveWS.frames, "subscribe", "s2")
}

// Closing the last listener clears h.conn immediately under mu, and a superseded run whose dial fails must exit
// without setting h.down or logging a bogus disconnect for the active run.
func TestHubLinkCloseClearsConnAndSupersededRunDoesNotMarkDown(t *testing.T) {
	srv, conns := startFakeHubWS(t, func(n int) bool {
		return n == 3 // third dial is the superseded run's failed dial
	})
	var logMu sync.Mutex
	var logs strings.Builder
	h := newHubLink(newHubClient(srv.URL, "t"), func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		logs.WriteString(format)
		logs.WriteByte('\n')
	})

	// 1. Closing the last listener clears h.conn immediately before a replacement listener runs.
	l1 := h.listen()
	ws1 := <-conns
	waitFor(t, "first connection installed", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.conn != nil
	})
	l1.close()
	h.mu.Lock()
	afterClose := h.conn
	h.mu.Unlock()
	if afterClose != nil {
		t.Fatalf("h.conn was not cleared when the last listener closed")
	}
	select {
	case <-ws1.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("first connection was not closed after last listener closed")
	}

	// 2. Start a healthy replacement listener, then run a superseded run whose dial gets 503.
	l2 := h.listen()
	defer l2.close()
	ws2 := <-conns
	l2.watch(linkKey{"m", "s1"}, 0)
	waitHubFrame(t, ws2.frames, "subscribe", "s1")

	staleCtx, staleCancel := context.WithCancel(context.Background())
	defer staleCancel()
	staleDone := make(chan struct{})
	go func() {
		defer close(staleDone)
		h.run(staleCtx, []time.Duration{time.Hour})
	}()

	select {
	case <-staleDone:
	case <-time.After(2 * time.Second):
		staleCancel()
		<-staleDone
		t.Fatalf("superseded run did not exit after failed dial (entered backoff for an inactive generation)")
	}

	h.mu.Lock()
	down := h.down
	h.mu.Unlock()
	if down {
		t.Fatalf("superseded run clobbered h.down to true while active link is healthy")
	}
	logMu.Lock()
	gotLogs := logs.String()
	logMu.Unlock()
	if strings.Contains(gotLogs, "reconnecting") {
		t.Fatalf("superseded run logged a bogus reconnect error: %s", gotLogs)
	}
}

// Rapid unwatch/watch transitions on the same conversation key must arrive on the hub WebSocket in the exact
// order h.subs changed, never allowing a later subscribe to overtake an earlier unsubscribe and leave the
// hub unsubscribed while the listener still watches the key.
func TestHubLinkSubscribeUnsubscribePreservesOrder(t *testing.T) {
	srv, conns := startFakeHubWS(t, nil)
	h := newHubLink(newHubClient(srv.URL, "t"), log.New(io.Discard, "", 0).Printf)

	l := h.listen()
	defer l.close()
	k := linkKey{"m", "s1"}
	l.watch(k, 0)

	ws := <-conns
	waitHubFrame(t, ws.frames, "subscribe", "s1")

	readFrame := func() hubWSFrame {
		t.Helper()
		select {
		case f := <-ws.frames:
			return f
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for hub frame")
			return hubWSFrame{}
		}
	}

	for i := range 20 {
		l.unwatch(k)
		l.watch(k, i+1)

		first := readFrame()
		second := readFrame()
		if first.Type != "unsubscribe" || second.Type != "subscribe" {
			t.Fatalf("iteration %d: got wire order [%s, %s], want [unsubscribe, subscribe]", i, first.Type, second.Type)
		}
	}

	// Verify the reverse transition (watch then unwatch) also preserves FIFO wire order.
	k2 := linkKey{"m", "s2"}
	for i := range 20 {
		l.watch(k2, i)
		l.unwatch(k2)

		first := readFrame()
		second := readFrame()
		if first.Type != "subscribe" || second.Type != "unsubscribe" {
			t.Fatalf("reverse iteration %d: got wire order [%s, %s], want [subscribe, unsubscribe]", i, first.Type, second.Type)
		}
	}
}
