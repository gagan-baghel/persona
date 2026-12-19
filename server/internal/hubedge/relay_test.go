//go:build unix

package hubedge

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proxyproto"
)

type writeErrConn struct {
	net.Conn
	writeErr error
	onWrite  func([]byte) error
}

func (c *writeErrConn) Write(p []byte) (int, error) {
	if c.onWrite != nil {
		if err := c.onWrite(p); err != nil {
			return 0, err
		}
	}
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return c.Conn.Write(p)
}

type closeNotifyConn struct {
	net.Conn
	once   sync.Once
	closed chan struct{}
}

func (c *closeNotifyConn) Close() error {
	c.once.Do(func() { close(c.closed) })
	return c.Conn.Close()
}

// runPump signals completion independently for each direction of a relay.
func runPump(f func()) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	return done
}

func writeBytes(t *testing.T, c net.Conn, p []byte) {
	t.Helper()
	n, err := c.Write(p)
	if err != nil || n != len(p) {
		t.Fatalf("write: %d of %d bytes, %v", n, len(p), err)
	}
}

func expectBytes(t *testing.T, c net.Conn, want []byte) {
	t.Helper()
	requireNoError(t, c.SetReadDeadline(time.Now().Add(5*time.Second)))
	got := make([]byte, len(want))
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("read: %q, %v; want %q", got, err, want)
	}
	requireNoError(t, c.SetReadDeadline(time.Time{}))
}

func TestRelayFastUpstreamResponseStopsKeepingAndPropagatesWriteErrors(t *testing.T) {
	client, edgeClient := tcpPair(t)
	up, slot := tcpPair(t)
	failed := make(chan struct{})
	r := &relay{client: edgeClient, up: &writeErrConn{Conn: up, onWrite: func([]byte) error {
		close(failed)
		return errors.New("upstream write failed")
	}}}
	toDone := runPump(func() { r.toClient(func() net.Conn { return nil }) })
	writeBytes(t, slot, []byte("ready"))
	expectBytes(t, client, []byte("ready"))
	fromDone := runPump(r.fromClient)
	writeBytes(t, client, []byte("after-first-byte"))
	receiveWithin(t, failed, 5*time.Second, "upstream write was never attempted")
	receiveWithin(t, fromDone, 2*time.Second, "client pump ignored upstream write error")
	receiveWithin(t, toDone, 2*time.Second, "upstream pump did not exit")
	if len(r.kept) != 0 {
		t.Fatalf("retained %d bytes after the reply", len(r.kept))
	}
}

func TestRelayOverflowStopsKeepingAndPropagatesWriteErrors(t *testing.T) {
	client, edgeClient := tcpPair(t)
	up, slot := tcpPair(t)
	go io.Copy(io.Discard, slot)
	var seen int
	failed := make(chan struct{})
	r := &relay{client: edgeClient, up: &writeErrConn{Conn: up, onWrite: func(p []byte) error {
		seen += len(p)
		if seen > replayLimit {
			close(failed)
			return errors.New("upstream write failed after overflow")
		}
		return nil
	}}}
	fromDone := runPump(r.fromClient)
	toDone := runPump(func() { r.toClient(func() net.Conn { return nil }) })
	go client.Write(bytes.Repeat([]byte("B"), replayLimit+4096))
	receiveWithin(t, failed, 5*time.Second, "upstream write never crossed replayLimit")
	receiveWithin(t, fromDone, 2*time.Second, "client pump ignored write error after overflow")
	receiveWithin(t, toDone, 2*time.Second, "upstream pump did not exit")
}

func TestRelayDoesNotReplayAfterOverflowDuringSlotSwitch(t *testing.T) {
	checkRejectedReplay(t, []byte("GET / HTTP/1.1\r\nHost: example\r\n"), bytes.Repeat([]byte("A"), replayLimit+1024))
}

func TestRelayDoesNotReplayNonReplayableRequestArrivingDuringSwitch(t *testing.T) {
	checkRejectedReplay(t, nil, []byte("POST /api/v1/send HTTP/1.1\r\nHost: example\r\n\r\n"))
}

// Bytes arriving during next() must be reclassified before priming the replacement.
func checkRejectedReplay(t *testing.T, prefix, late []byte) {
	t.Helper()
	client, edgeClient := tcpPair(t)
	up, old := tcpPair(t)
	replacement, next := tcpPair(t)
	nextClosed, observed := make(chan struct{}), make(chan struct{})
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	seen := 0
	markSeen := sync.OnceFunc(func() { close(observed) })
	r := &relay{client: edgeClient, up: &writeErrConn{Conn: up, onWrite: func(p []byte) error {
		seen += len(p)
		if len(prefix) == 0 || seen > replayLimit {
			markSeen()
		}
		return nil
	}}}
	fromDone := runPump(r.fromClient)
	toDone := runPump(func() {
		r.toClient(func() net.Conn {
			close(entered)
			<-resume
			return &closeNotifyConn{Conn: replacement, closed: nextClosed}
		})
	})
	if len(prefix) > 0 {
		writeBytes(t, client, prefix)
		expectBytes(t, old, prefix)
	}
	go io.Copy(io.Discard, old)
	requireNoError(t, old.CloseWrite())
	receiveWithin(t, entered, 5*time.Second, "no replacement requested")
	writeBytes(t, client, late)
	receiveWithin(t, observed, 5*time.Second, "late data did not reach the relay")
	if len(late) > replayLimit {
		r.mu.Lock()
		overflow, closed := r.overflow, r.closed
		r.mu.Unlock()
		if !overflow || closed {
			t.Fatalf("before replacement: overflow %v, closed %v", overflow, closed)
		}
	}
	release()
	receiveWithin(t, nextClosed, 2*time.Second, "replacement was not closed")
	requireNoError(t, next.SetReadDeadline(time.Now().Add(2*time.Second)))
	if leaked, err := io.ReadAll(next); err != nil || len(leaked) != 0 {
		t.Fatalf("replacement received %q, %v", leaked, err)
	}
	receiveWithin(t, toDone, 2*time.Second, "upstream pump did not exit")
	receiveWithin(t, fromDone, 2*time.Second, "client pump did not exit")
}

func TestReplayableProxyPrefixedAndPartialHeaders(t *testing.T) {
	v2Hdr := proxyproto.AppendV2(nil, netip.MustParseAddrPort("203.0.113.7:50000"), netip.MustParseAddrPort("127.0.0.1:443"))
	v2BadVer := append([]byte(nil), v2Hdr...)
	v2BadVer[12] = 0x31
	v2TooLong := append([]byte(nil), v2Hdr[:16]...)
	binary.BigEndian.PutUint16(v2TooLong[14:16], proxyproto.V2MaxPayload+1)

	tlsHello := []byte{0x16, 0x03, 0x01, 0x00, 0x20}
	v1Hdr := []byte("PROXY TCP4 203.0.113.7 127.0.0.1 50000 443\r\n")

	for _, tc := range []struct {
		name string
		sent []byte
		want bool
	}{
		{"empty", nil, true},
		{"direct_tls", tlsHello, true},
		{"direct_get", []byte("GET / HTTP/1.1\r\n"), true},
		{"direct_head", []byte("HEAD / HTTP/1.1\r\n"), true},
		{"direct_options", []byte("OPTIONS * HTTP/1.1\r\n"), true},
		{"direct_post", []byte("POST /api HTTP/1.1\r\n"), false},
		{"ambiguous_P", []byte("P"), false},
		{"ambiguous_PR", []byte("PR"), false},
		{"ambiguous_crlf", []byte("\r\n\r\n"), false},
		// PROXY v1
		{"v1_tls", append(append([]byte(nil), v1Hdr...), tlsHello...), true},
		{"v1_get", append(append([]byte(nil), v1Hdr...), []byte("GET / HTTP/1.1\r\n")...), true},
		{"v1_head", append(append([]byte(nil), v1Hdr...), []byte("HEAD / HTTP/1.1\r\n")...), true},
		{"v1_options", append(append([]byte(nil), v1Hdr...), []byte("OPTIONS / HTTP/1.1\r\n")...), true},
		{"v1_post", append(append([]byte(nil), v1Hdr...), []byte("POST /api HTTP/1.1\r\n")...), false},
		{"v1_bare", v1Hdr, true},
		{"v1_partial", []byte("PROXY TCP4 203.0.113.7 "), true},
		{"v1_bare_lf_malformed", []byte("PROXY TCP4 203.0.113.7 127.0.0.1 50000 443\nGET / HTTP/1.1\r\n"), false},
		{"v1_overlong", []byte("PROXY " + strings.Repeat("x", proxyproto.V1MaxLen)), false},
		// PROXY v2
		{"v2_tls", append(append([]byte(nil), v2Hdr...), tlsHello...), true},
		{"v2_get", append(append([]byte(nil), v2Hdr...), []byte("GET / HTTP/1.1\r\n")...), true},
		{"v2_post", append(append([]byte(nil), v2Hdr...), []byte("POST /api HTTP/1.1\r\n")...), false},
		{"v2_bare", v2Hdr, true},
		{"v2_partial_sig_after_nul", v2Hdr[:7], true},
		{"v2_partial_fixed_hdr", v2Hdr[:14], true},
		{"v2_partial_addr_payload", v2Hdr[:20], true},
		{"v2_bad_version", v2BadVer, false},
		{"v2_too_long", v2TooLong, false},
	} {
		if got := replayable(tc.sent); got != tc.want {
			t.Errorf("%s: replayable=%v, want %v", tc.name, got, tc.want)
		}
	}
}

// A PROXY v2 + TLS ClientHello arriving across a slot switch must replay cleanly onto the replacement slot (#22224).
func TestRelayReplaysProxyPrefixedTLSAcrossSlotSwitch(t *testing.T) {
	client, edgeClient := tcpPair(t)
	edgeUp1, slot1 := tcpPair(t)
	edgeUp2, slot2 := tcpPair(t)

	v2Hdr := proxyproto.AppendV2(nil, netip.MustParseAddrPort("203.0.113.7:50000"), netip.MustParseAddrPort("127.0.0.1:443"))
	prefix := append(v2Hdr, 0x16, 0x03, 0x01, 0x00, 0x05, 0x01, 0x02, 0x03, 0x04, 0x05)

	r := &relay{client: edgeClient, up: edgeUp1}
	fromDone := runPump(r.fromClient)
	toDone := runPump(func() { r.toClient(func() net.Conn { return edgeUp2 }) })

	writeBytes(t, client, prefix)
	expectBytes(t, slot1, prefix)
	_ = slot1.Close()
	expectBytes(t, slot2, prefix)
	writeBytes(t, slot2, []byte("server-hello"))
	expectBytes(t, client, []byte("server-hello"))
	_ = client.Close()
	_ = slot2.Close()
	receiveWithin(t, toDone, 2*time.Second, "toClient did not exit")
	receiveWithin(t, fromDone, 2*time.Second, "fromClient did not exit")
}

type notifyWriteConn struct {
	net.Conn
	once    sync.Once
	entered chan struct{}
}

func (c *notifyWriteConn) Write(p []byte) (int, error) {
	c.once.Do(func() { close(c.entered) })
	return c.Conn.Write(p)
}

// During slot-switch replay, nc.Write must not hold r.mu and must time out cleanly if the replacement slot stalls (#22224).
func TestRelaySwitchReplayWriteDoesNotHoldLockAndTimesOut(t *testing.T) {
	client, edgeClient := tcpPair(t)
	edgeUp1, slot1 := tcpPair(t)
	// net.Pipe has zero buffer so Write blocks until a reader reads or the write deadline fires.
	edgeUp2Raw, slot2 := net.Pipe()
	defer slot2.Close()
	writeEntered := make(chan struct{})
	edgeUp2 := &notifyWriteConn{Conn: edgeUp2Raw, entered: writeEntered}

	r := &relay{client: edgeClient, up: edgeUp1, writeTimeout: 80 * time.Millisecond}
	fromDone := runPump(r.fromClient)
	toDone := runPump(func() { r.toClient(func() net.Conn { return edgeUp2 }) })

	req := []byte("GET /health HTTP/1.1\r\nHost: example\r\n\r\n")
	writeBytes(t, client, req)
	expectBytes(t, slot1, req)
	_ = slot1.Close()

	receiveWithin(t, writeEntered, 2*time.Second, "toClient did not attempt replay write to replacement slot")

	// r.mu must be acquirable immediately while edgeUp2.Write is blocked.
	lockOK := make(chan struct{})
	go func() {
		r.mu.Lock()
		r.mu.Unlock()
		close(lockOK)
	}()
	receiveWithin(t, lockOK, 500*time.Millisecond, "r.mu was held across blocking replacement-slot Write")

	// Replay write must time out via writeTimeout and close the relay promptly.
	receiveWithin(t, toDone, 2*time.Second, "toClient hung on stalled replacement-slot Write")
	receiveWithin(t, fromDone, 2*time.Second, "fromClient did not exit after timed-out replay write")
}
