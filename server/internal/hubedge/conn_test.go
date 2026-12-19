package hubedge

import (
	"bytes"
	"io"
	"net"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proxyproto"
)

type singleConnListener struct {
	ch     chan net.Conn
	closed chan struct{}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *singleConnListener) Close() error {
	select {
	case <-l.closed:
	default:
		close(l.closed)
	}
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
}

// A silent slot peer cannot stall an outer listener in RemoteAddr (#22224).
func TestRelayedHeaderDeadlineUnblocksAcceptRemoteAddr(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	rc := proxyproto.WrapConn(server, 50*time.Millisecond)
	ln := &singleConnListener{ch: make(chan net.Conn, 1), closed: make(chan struct{})}
	defer ln.Close()
	ln.ch <- rc

	pl := &proxyproto.Listener{
		Listener: ln,
		Trusted:  []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		Timeout:  time.Second,
	}

	done := make(chan net.Addr, 1)
	go func() {
		c, err := pl.Accept()
		if err != nil {
			done <- nil
			return
		}
		done <- c.RemoteAddr()
	}()

	select {
	case addr := <-done:
		if addr == nil {
			t.Fatal("Accept returned nil addr / error")
		}
		// Timed-out relayed conn reports empty TCPAddr and closes the underlying connection.
		if ta, ok := addr.(*net.TCPAddr); !ok || len(ta.IP) != 0 {
			t.Fatalf("expected empty TCPAddr on header timeout, got %#v", addr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("proxyproto.Listener.Accept() hung waiting on relayed RemoteAddr()")
	}

	// Underlying conn was closed on timeout.
	buf := make([]byte, 1)
	if _, err := client.Read(buf); err == nil {
		t.Fatal("expected stalled peer conn to be closed after header timeout")
	}
}

func TestRelayedHeaderClearsInternalDeadlineAndPreservesCallerDeadline(t *testing.T) {
	src, dst := netip.MustParseAddrPort("203.0.113.10:54321"), netip.MustParseAddrPort("127.0.0.1:8080")
	header := proxyproto.AppendV2(nil, src, dst)
	for _, tc := range []struct {
		name                         string
		headerTimeout, callerTimeout time.Duration
	}{{"clear internal deadline", 80 * time.Millisecond, 0}, {"restore caller deadline", time.Second, 60 * time.Millisecond}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client, server := net.Pipe()
				defer client.Close()
				defer server.Close()
				c := proxyproto.WrapConn(server, tc.headerTimeout)
				if tc.callerTimeout > 0 {
					requireNoError(t, c.SetReadDeadline(time.Now().Add(tc.callerTimeout)))
				}
				go client.Write(header)
				if c.RemoteAddr().String() != src.String() || c.LocalAddr().String() != dst.String() {
					t.Fatalf("relay endpoints %v -> %v", c.RemoteAddr(), c.LocalAddr())
				}
				if tc.callerTimeout > 0 {
					_, err := c.Read(make([]byte, 1))
					if ne, ok := err.(net.Error); !ok || !ne.Timeout() {
						t.Fatalf("caller deadline returned %v", err)
					}
					return
				}
				payload := []byte("hello-after-header")
				written := make(chan error, 1)
				time.AfterFunc(120*time.Millisecond, func() { _, err := client.Write(payload); written <- err })
				guard := time.AfterFunc(2*time.Second+120*time.Millisecond, func() { _ = c.Close() })
				defer guard.Stop()
				buf := make([]byte, len(payload))
				_, err := io.ReadFull(c, buf)
				requireNoError(t, err)
				requireNoError(t, <-written)
				if !bytes.Equal(buf, payload) {
					t.Fatalf("read %q, want %q", buf, payload)
				}
			})
		})
	}
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func receiveWithin[T any](t *testing.T, ch <-chan T, timeout time.Duration, failure string) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(timeout):
		t.Fatal(failure)
		var zero T
		return zero
	}
}
