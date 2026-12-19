package screenlink

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestStartTransportAfterSessionEndClosesPipe(t *testing.T) {
	reg := NewRegistry(testLimits, nil)
	local, _ := screenSharing(t)
	s, relay := reg.Open("pair1", local)
	defer relay.Close()

	// Reproduce the window between addTransportLocked (in Reattach/Video) and startTransport
	// where Session.End runs while t.conn is still nil.
	s.mu.Lock()
	tr := s.addTransportLocked(true, RFB, true)
	s.mu.Unlock()

	s.End()

	theirs := s.startTransport(tr)
	defer theirs.Close()

	conn, ok := theirs.(net.Conn)
	if !ok {
		t.Fatalf("expected net.Conn from startTransport, got %T", theirs)
	}
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	var buf [1]byte
	_, err := conn.Read(buf[:])
	if !errors.Is(err, io.EOF) {
		t.Fatalf("read from dead session's transport pipe = %v, want io.EOF", err)
	}
	s.mu.Lock()
	attached := tr.conn != nil
	s.mu.Unlock()
	if attached {
		t.Fatal("startTransport attached a pipe to an already-ended session's transport")
	}
}

func TestStartTransportAfterTransportDeadClosesPipe(t *testing.T) {
	reg := NewRegistry(testLimits, nil)
	local, _ := screenSharing(t)
	s, relay := reg.Open("pair1", local)
	defer s.End()
	defer relay.Close()

	// Reproduce the window where a transport is marked dead (e.g. lose or Video evicting a stale relay)
	// before startTransport sets t.conn.
	s.mu.Lock()
	tr := s.addTransportLocked(true, RFB, true)
	s.mu.Unlock()

	s.lose(tr)

	theirs := s.startTransport(tr)
	defer theirs.Close()

	conn, ok := theirs.(net.Conn)
	if !ok {
		t.Fatalf("expected net.Conn from startTransport, got %T", theirs)
	}
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	var buf [1]byte
	_, err := conn.Read(buf[:])
	if !errors.Is(err, io.EOF) {
		t.Fatalf("read from dead transport pipe = %v, want io.EOF", err)
	}
	s.mu.Lock()
	attached := tr.conn != nil
	s.mu.Unlock()
	if attached {
		t.Fatal("startTransport attached a pipe to an already-dead transport")
	}
}
