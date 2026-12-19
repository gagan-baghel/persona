package streams

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// An early stream.close fences a dial that is still in progress.
func TestStreamCloseBeforeOpen(t *testing.T) {
	gate, asked, dialed := make(chan struct{}), make(chan struct{}, 1), make(chan struct{}, 1)
	closeSeen := make(chan string, 4)
	hub, node, hp := pairWith(t, nodeHooks{
		// The node holds the dial between connecting and Open, as a slow dial or a browser starting for a preview does.
		beforeOpen: func() { asked <- struct{}{}; <-gate },
		dialed:     func() { dialed <- struct{}{} },
		onEvent: func(e string, p json.RawMessage) {
			if e == EventClose {
				var m dataMsg
				_ = json.Unmarshal(p, &m)
				closeSeen <- m.ID
			}
		},
	})
	serverSaw := make(chan error, 1)
	addr := listen(t, func(c net.Conn) { // a server that waits for the client to speak
		_, err := c.Read(make([]byte, 1))
		serverSaw <- err
		c.Close()
	})
	requireNoError(t, hub.Open("p1"))
	ctx, cancel := context.WithCancel(context.Background())
	callErr := make(chan error, 1)
	go func() { callErr <- hp.Call(ctx, "port.dial", map[string]any{"id": "p1", "addr": addr}, nil) }()
	<-asked
	cancel()
	hub.Abort("p1", <-callErr)
	if id := <-closeSeen; id != "p1" {
		t.Fatalf("close for %q", id)
	}
	close(gate)
	<-dialed
	if node.Len() != 0 {
		t.Fatal("the node keeps a stream the hub closed before it was opened")
	}
	if err := receiveWithin(t, serverSaw, 5*time.Second, "the node's connection to the port stays open"); err == nil {
		t.Fatal("the server read a byte")
	}
}

// Unknown data must make the sending peer release its local socket.
func TestStreamDataForUnknownStreamIsClosed(t *testing.T) {
	_, node, _ := pair(t)
	serverSaw := make(chan error, 1)
	addr := listen(t, func(c net.Conn) { // a server that speaks first (VNC), then waits
		_, _ = c.Write([]byte("RFB 003.008\n"))
		_, err := c.Read(make([]byte, 1))
		serverSaw <- err
		c.Close()
	})
	c, err := net.Dial("tcp", addr)
	requireNoError(t, err)
	requireNoError(t, node.Open("p9"))
	node.Start("p9", c) // the hub never opened p9, or forgot it
	waitFor(t, func() bool { return node.Len() == 0 }, "the node keeps a stream the hub does not hold")
	receiveWithin(t, serverSaw, 5*time.Second, "the node's connection to the port stays open")
}

// Inspect the event log after synctest.Wait.
type sentLog []string

func (l *sentLog) send(event string, params any) error {
	m := params.(dataMsg)
	*l = append(*l, event+" "+m.ID+" "+m.Err)
	return nil
}

func event(t *testing.T, m *Mux, name, id string) {
	t.Helper()
	b, _ := json.Marshal(dataMsg{ID: id, Data: []byte("x"), N: 1})
	if !m.Event(name, b) {
		t.Fatalf("%s not taken", name)
	}
}

// elapse moves the bubble's clock on by d (no real wait) and lets what it woke run.
func elapse(d time.Duration) {
	<-time.After(d)
	synctest.Wait()
}

// Only an early close fences Open. Unknown data gets one close reply.
func TestStreamUnknownIDs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log sentLog
		m := New(log.send)
		for range 3 {
			event(t, m, EventData, "d1")
		}
		event(t, m, EventAck, "a1")
		event(t, m, EventClose, "c1")
		synctest.Wait()
		if got := log; len(got) != 1 || got[0] != "stream.close d1 streams: no such stream" {
			t.Fatalf("sent %q, want one close for d1", got)
		}
		if err := m.Open("d1"); err != nil {
			t.Fatalf("an id only written to: %v", err)
		}
		if err := m.Open("a1"); err != nil {
			t.Fatalf("an id only acknowledged: %v", err)
		}
		if err := m.Open("c1"); err == nil || !strings.Contains(err.Error(), "closed before it opened") {
			t.Fatalf("an id closed before it opened: %v", err)
		}

		// Written to first, then closed: refused too.
		event(t, m, EventData, "c2")
		event(t, m, EventClose, "c2")
		if err := m.Open("c2"); err == nil {
			t.Fatal("an id written to, then closed, opened")
		}

		// After goneFor the peer is long past its wait: the id opens.
		event(t, m, EventClose, "c3")
		elapse(goneFor - time.Second)
		event(t, m, EventClose, "c4")
		elapse(time.Second)
		if err := m.Open("c3"); err != nil {
			t.Fatalf("an id closed goneFor ago: %v", err)
		}
		if err := m.Open("c4"); err == nil {
			t.Fatal("an id closed a second ago opened")
		}

		// A Mux whose connection ended remembers nothing and answers nothing.
		sent := len(log)
		m.CloseAll()
		event(t, m, EventData, "d2")
		synctest.Wait()
		_, kept := m.gone["d2"]
		if kept || len(log) != sent {
			t.Fatalf("a closed Mux took d2: kept %v, sent %q", kept, log)
		}
	})
}

// Expired IDs must be purged and capacity eviction must remove the oldest first.
func TestStreamGoneStaysBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := New(func(string, any) error { return nil })
		event(t, m, EventClose, "first")
		elapse(time.Second)
		last := ""
		for i := range maxGone + 100 {
			last = fmt.Sprintf("p%d", i)
			event(t, m, EventClose, last)
			if n := len(m.gone); n > maxGone {
				t.Fatalf("%d ids remembered, more than %d", n, maxGone)
			}
		}
		if n := len(m.gone); n != maxGone {
			t.Fatalf("%d ids remembered, want %d", n, maxGone)
		}
		if err := m.Open("first"); err != nil {
			t.Fatalf("the oldest id was kept over newer ones: %v", err)
		}
		if err := m.Open(last); err == nil {
			t.Fatal("the newest id was dropped")
		}
		event(t, m, EventClose, "refill") // full again: the next id makes room
		elapse(goneFor)
		event(t, m, EventClose, "late")
		if n := len(m.gone); n != 1 {
			t.Fatalf("%d ids remembered after goneFor, want only the new one", n)
		}
	})
}
