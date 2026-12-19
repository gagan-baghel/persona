package streams

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

func tcpPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	requireNoError(t, err)
	defer ln.Close()
	requireNoError(t, ln.SetDeadline(time.Now().Add(5*time.Second)))
	outer, err := net.DialTCP("tcp", nil, ln.Addr().(*net.TCPAddr))
	requireNoError(t, err)
	t.Cleanup(func() { outer.Close() })
	inner, err := ln.AcceptTCP()
	requireNoError(t, err)
	t.Cleanup(func() { inner.Close() })
	for _, c := range []*net.TCPConn{outer, inner} {
		requireNoError(t, c.SetDeadline(time.Now().Add(5*time.Second)))
	}
	return outer, inner
}

func halfClosePair(t *testing.T) (hub, node *Mux, client, bridge, server *net.TCPConn) {
	t.Helper()
	hub, node, hp := pairWith(t, nodeHooks{halfClose: true})
	accepted := make(chan *net.TCPConn, 1)
	addr := listen(t, func(c net.Conn) { accepted <- c.(*net.TCPConn) })
	reserveRemote(t, hub, hp, "s1", addr)
	server = <-accepted
	t.Cleanup(func() { _ = server.Close() })
	requireNoError(t, server.SetDeadline(time.Now().Add(5*time.Second)))
	client, bridge = tcpPair(t)
	return
}

func TestTCPStreamHalfCloseBothDirections(t *testing.T) {
	for _, nodeFirst := range []bool{false, true} {
		name := "hub sends EOF first"
		if nodeFirst {
			name = "node sends EOF before hub starts"
		}
		t.Run(name, func(t *testing.T) {
			hub, node, client, bridge, server := halfClosePair(t)
			sender, receiver := client, server
			payload := bytes.Repeat([]byte("request"), window/2) // multiple windows
			if nodeFirst {
				sender, receiver = server, client
				payload = payload[:window/2] // fits in the hub's queue before Start
			} else {
				hub.StartHalfClose("s1", bridge, false)
			}
			sent := make(chan error, 1)
			go func() {
				_, err := sender.Write(payload)
				if err == nil {
					err = sender.CloseWrite()
				}
				sent <- err
			}()
			if nodeFirst {
				s := hub.lookup("s1")
				if s == nil {
					t.Fatal("hub stream closed before Start")
				}
				waitFor(t, func() bool {
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.peerEOF && s.queued == len(payload)
				}, "data and EOF did not queue before Start")
				hub.StartHalfClose("s1", bridge, false)
			}
			if got, err := io.ReadAll(receiver); err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("read through EOF: got %d/%d bytes, err %v", len(got), len(payload), err)
			}
			requireNoError(t, <-sent)
			if hub.Len() != 1 || node.Len() != 1 {
				t.Fatal("one EOF ended the stream")
			}
			if _, err := io.WriteString(receiver, "response"); err != nil {
				t.Fatal(err)
			}
			requireNoError(t, receiver.CloseWrite())
			if got, err := io.ReadAll(sender); err != nil || string(got) != "response" {
				t.Fatalf("reverse read through EOF: %q, %v", got, err)
			}
			waitFor(t, func() bool { return hub.Len() == 0 && node.Len() == 0 }, "both sides forget a completed stream")
		})
	}
}

func TestTCPStreamAbortAfterHalfClose(t *testing.T) {
	hub, node, client, bridge, server := halfClosePair(t)
	blocked := &blockedTCPWrite{TCPConn: bridge, writing: make(chan struct{}), closed: make(chan struct{})}
	hub.StartHalfClose("s1", blocked, false)
	requireNoError(t, client.CloseWrite())
	if _, err := io.ReadAll(server); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(server, "response"); err != nil {
		t.Fatal(err)
	}
	receiveWithin(t, blocked.writing, 5*time.Second, "the hub did not start writing the response")
	node.Abort("s1", context.Canceled)
	if got, err := io.ReadAll(client); err != nil || len(got) != 0 {
		t.Fatalf("read after abort: %q, %v", got, err)
	}
	waitFor(t, func() bool { return hub.Len() == 0 && node.Len() == 0 }, "aborted stream remains open")
}

// blockedTCPWrite stands in for a TCP receiver with a full buffer until the socket is closed.
type blockedTCPWrite struct {
	*net.TCPConn
	writing, closed chan struct{}
	once            sync.Once
}

func (c *blockedTCPWrite) Write([]byte) (int, error) {
	close(c.writing)
	<-c.closed
	return 0, net.ErrClosed
}

func (c *blockedTCPWrite) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.TCPConn.Close()
}
