package rpc

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// holdReadConn wraps a net.Conn so a test can hold Read blocked across a resume
// takeover (simulating an old transport whose Read unwinds after AcceptResume
// installs the next generation), while writes are dropped silently.
type holdReadConn struct {
	net.Conn
	hold        atomic.Bool
	readBlocked chan struct{}
	blockOnce   sync.Once
	releaseRead chan struct{}
	releaseOnce sync.Once
}

func newHoldReadConn(c net.Conn) *holdReadConn {
	return &holdReadConn{
		Conn:        c,
		readBlocked: make(chan struct{}),
		releaseRead: make(chan struct{}),
	}
}

func (c *holdReadConn) Read(b []byte) (int, error) {
	var n int
	var err error
	if !c.hold.Load() {
		n, err = c.Conn.Read(b)
	}
	if c.hold.Load() {
		c.blockOnce.Do(func() { close(c.readBlocked) })
		<-c.releaseRead
		return 0, io.EOF
	}
	return n, err
}

func (c *holdReadConn) Write(b []byte) (int, error) {
	if c.hold.Load() {
		return len(b), nil
	}
	return c.Conn.Write(b)
}

func (c *holdReadConn) release() {
	c.releaseOnce.Do(func() { close(c.releaseRead) })
}

func TestWatchStaleIgnoresUnwindingOldTransportAcrossResume(t *testing.T) {
	resumeTimings(t, 120*time.Millisecond, 15*time.Millisecond, 20*time.Millisecond)
	rawA, rawB := net.Pipe()
	a := newHoldReadConn(rawA)
	defer a.release()
	b := rawB

	h, n := New("h", a), New("n", b)
	hLost := make(chan error, 8)
	nLost := make(chan error, 8)
	for _, side := range []struct {
		p    *Peer
		lost chan error
	}{{h, hLost}, {n, nLost}} {
		side.p.EnableLanes([]string{"ping"}, []string{"bulk"})
		side.p.EnableResume(5 * time.Second)
		lost := side.lost
		side.p.OnLost = func(err error) { lost <- err }
		side.p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
			return map[string]any{}, nil
		}
	}

	hServed := make(chan error, 1)
	nServed := make(chan error, 1)
	go func() { hServed <- h.Serve(context.Background(), a) }()
	go func() { nServed <- n.Serve(context.Background(), b) }()
	t.Cleanup(func() {
		a.release()
		h.Close(ErrClosed)
		n.Close(ErrClosed)
		_ = a.Close()
		_ = b.Close()
		<-hServed
		<-nServed
	})

	ctx := testTimeout(t, 5*time.Second)
	requireOK(t, h.UpgradeLanes(ctx))
	eventually(t, func() bool { return n.Framed() && h.readsResumable() && n.readsResumable() })

	// Put transport gen 1 into silent hold so h's swapReader.Read blocks on a.Read
	// without receiving ACKs for the frame h writes next.
	a.hold.Store(true)
	_ = b.Close()
	receiveWithin(t, nLost, 3*time.Second, "node side did not notice cut")

	// Send a frame from h so lw.oldestKept() is non-zero; h's a.Read will block on releaseRead.
	requireOK(t, h.Notify("ev", map[string]int{"n": 1}))
	receiveWithin(t, a.readBlocked, 3*time.Second, "old transport Read did not enter blocked state")

	// Wait for watchStale to declare gen 1 silent (proving gen 1's wait timestamp > resumeStale).
	if err := receiveWithin(t, hLost, 3*time.Second, "watchStale did not detect silent gen 1"); err == nil || !strings.Contains(err.Error(), errStale.Error()) {
		t.Fatalf("gen 1 lost err = %v, want %v", err, errStale)
	}

	// Resume on a new transport (a2, b2) while a.Read (gen 1) is STILL unwinding!
	a2, b2 := net.Pipe()
	t.Cleanup(func() {
		_ = a2.Close()
		_ = b2.Close()
	})
	accepted := async(func() error { return acceptOn(h, a2) })
	requireOK(t, n.Resume(ctx, b2, b2))
	requireOK(t, <-accepted)

	// While gen 1's a.Read is STILL blocked and h has an unacked frame (a2 has not been read
	// by h yet), watchStale must NOT attribute gen 1's old waiting timestamp to gen 2.
	select {
	case err := <-hLost:
		t.Fatalf("watchStale falsely lost newly resumed gen 2 while gen 1 Read was unwinding: %v", err)
	case <-time.After(resumeStale + 4*resumeCheck):
	}

	// Now let gen 1's Read finish unwinding; h switches to a2 and normal RPC calls succeed.
	a.release()
	var out map[string]any
	requireOK(t, h.Call(ctx, "ping", map[string]any{}, &out))
	require(t, !h.Lost(), "hub peer unexpectedly lost after resume")
}

func TestSwapReaderWaitingTimestampPreservesMonotonicClockAndGeneration(t *testing.T) {
	p := New("h", io.Discard)
	p.EnableLanes(nil, nil)
	p.EnableResume(time.Second)

	r, w := io.Pipe()
	defer w.Close()
	sr := newSwapReader(p, r)

	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 16)
		_, _ = sr.Read(buf)
	}()

	var st time.Time
	eventually(t, func() bool {
		st = sr.waitingSince(0)
		return !st.IsZero()
	})
	if !strings.Contains(st.String(), " m=") {
		t.Fatalf("waitingSince timestamp %q lost monotonic clock reading", st.String())
	}
	require(t, sr.waitingSince(1).IsZero(), "expected a zero timestamp")

	// Installing generation 1 immediately clears generation 0's wait stamp.
	r2, w2 := io.Pipe()
	defer r2.Close()
	defer w2.Close()
	sr.install(r2, 1)
	require(t, sr.waitingSince(0).IsZero(), "expected a zero timestamp")
	require(t, sr.waitingSince(1).IsZero(), "expected a zero timestamp")

	_ = r.Close()
	<-done
}

func (s *swapReader) waitingSince(gen uint64) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waitGen != gen {
		return time.Time{}
	}
	return s.waitSince
}
