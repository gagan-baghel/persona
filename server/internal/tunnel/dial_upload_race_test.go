package tunnel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tailscale/tailcat"
)

type fakeTunnelClient struct {
	mu            sync.Mutex
	started       bool
	backendClosed bool
	closeCalls    int
	inFlight      int
	closeWhileAct bool
	onDial        func(ctx context.Context, port uint16) (net.Conn, error)
	onPath        func(ctx context.Context) (string, error)
	onClose       func()
}

func (f *fakeTunnelClient) DialTCPPort(ctx context.Context, port uint16) (net.Conn, error) {
	f.mu.Lock()
	f.inFlight++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	if f.onDial != nil {
		return f.onDial(ctx, port)
	}
	f.mu.Lock()
	f.started = true
	f.mu.Unlock()
	a, b := net.Pipe()
	_ = b.Close()
	return a, nil
}

func (f *fakeTunnelClient) path(ctx context.Context) (string, error) {
	f.mu.Lock()
	f.inFlight++
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.inFlight--
		f.mu.Unlock()
	}()
	if f.onPath != nil {
		return f.onPath(ctx)
	}
	f.mu.Lock()
	f.started = true
	f.mu.Unlock()
	return "direct", nil
}

// Mirror lazy backend shutdown and record any close concurrent with a client call.
func (f *fakeTunnelClient) Close() error {
	f.mu.Lock()
	f.closeCalls++
	if f.inFlight > 0 {
		f.closeWhileAct = true
	}
	if f.started {
		f.backendClosed = true
	}
	onClose := f.onClose
	f.mu.Unlock()
	if onClose != nil {
		onClose()
	}
	return nil
}

type closeTrackingConn struct {
	net.Conn
	closed atomic.Bool
}

func (c *closeTrackingConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

func TestDialerClosePreventsNewClients(t *testing.T) {
	var created atomic.Int32
	d := &Dialer{
		newClient: func(tailcat.Addr) tunnelClient {
			created.Add(1)
			return &fakeTunnelClient{}
		},
	}
	d.Close()
	d.Close() // idempotent
	d.Reset("node-a")

	if _, err := d.Dial(context.Background(), "node-a", NodePort); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Dial after Close = %v, want net.ErrClosed", err)
	}
	if _, err := d.Path(context.Background(), "node-a"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Path after Close = %v, want net.ErrClosed", err)
	}
	if got := created.Load(); got != 0 {
		t.Fatalf("Dial/Path after Close created %d client(s), want 0", got)
	}
}

func waitFor[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

func startDial(d *Dialer, addr string, port uint16) <-chan error {
	done := make(chan error, 1)
	go func() { _, err := d.Dial(context.Background(), addr, port); done <- err }()
	return done
}

func wantClosed(t *testing.T, ch <-chan error, what string) {
	t.Helper()
	if err := waitFor(t, ch, what); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("%s: got %v, want net.ErrClosed", what, err)
	}
}

func gate(t *testing.T) (<-chan struct{}, func()) {
	ch := make(chan struct{})
	release := sync.OnceFunc(func() { close(ch) })
	t.Cleanup(release)
	return ch, release
}

func (f *fakeTunnelClient) markStarted() {
	f.mu.Lock()
	f.started = true
	f.mu.Unlock()
}

func (f *fakeTunnelClient) checkClose(t *testing.T, closed bool, calls int) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.backendClosed != closed || f.closeCalls != calls || f.closeWhileAct {
		t.Fatalf("backend closed=%t calls=%d while active=%t; want %t/%d/false", f.backendClosed, f.closeCalls, f.closeWhileAct, closed, calls)
	}
}

func TestDialerCloseWhileDialStartingClosesLateStartedBackend(t *testing.T) {
	entered := make(chan struct{})
	g, release := gate(t)
	var wire *closeTrackingConn
	f := new(fakeTunnelClient)
	f.onDial = func(context.Context, uint16) (net.Conn, error) {
		close(entered)
		<-g
		f.markStarted()
		a, b := net.Pipe()
		b.Close()
		wire = &closeTrackingConn{Conn: a}
		return wire, nil
	}
	d := &Dialer{newClient: func(tailcat.Addr) tunnelClient { return f }}
	done := startDial(d, "node-a", NodePort)
	waitFor(t, entered, "dial to enter")
	d.Close()
	f.checkClose(t, false, 0)
	release()
	wantClosed(t, done, "late dial")
	requiref(t, wire != nil && wire.closed.Load(), "late connection was not closed")
	f.checkClose(t, true, 1)
}

func TestDialerCloseCallsClientCloseOnceAfterAllConcurrentCallersExit(t *testing.T) {
	entered := make(chan struct{}, 2)
	first, releaseFirst := gate(t)
	last, releaseLast := gate(t)
	f := new(fakeTunnelClient)
	f.onDial = func(ctx context.Context, port uint16) (net.Conn, error) {
		entered <- struct{}{}
		if port == NodePort {
			<-first
		} else {
			<-last
		}
		f.markStarted()
		return nil, ctx.Err()
	}
	d := &Dialer{newClient: func(tailcat.Addr) tunnelClient { return f }}
	one, two := startDial(d, "node-a", NodePort), startDial(d, "node-a", UploadPort)
	for range 2 {
		waitFor(t, entered, "concurrent dial to enter")
	}
	d.Close()
	releaseFirst()
	wantClosed(t, one, "first caller")
	f.checkClose(t, false, 0)
	releaseLast()
	wantClosed(t, two, "second caller")
	f.checkClose(t, true, 1)
}

func TestDialerCloseCancelsAllBeforeClosingIdle(t *testing.T) {
	idle, active := make(chan struct{}), make(chan struct{})
	g, release := gate(t)
	d := &Dialer{newClient: func(addr tailcat.Addr) tunnelClient {
		if addr == "idle-node" {
			return &fakeTunnelClient{onClose: func() { close(idle); <-g }}
		}
		return &fakeTunnelClient{onDial: func(ctx context.Context, _ uint16) (net.Conn, error) {
			close(active)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
	}}
	conn, err := d.Dial(context.Background(), "idle-node", NodePort)
	requireNoError(t, err)
	conn.Close()
	done := startDial(d, "active-node", NodePort)
	waitFor(t, active, "active dial")
	closed := make(chan struct{})
	go func() { d.Close(); close(closed) }()
	waitFor(t, idle, "idle close")
	wantClosed(t, done, "active dial while idle close is blocked")
	release()
	waitFor(t, closed, "Close after releasing idle client")
}

// A retired entry cannot start a Dial or Path operation.
func TestDialerSkipsClientWhenEntryCanceledBeforeCall(t *testing.T) {
	var called atomic.Int32
	fake := &fakeTunnelClient{
		onDial: func(context.Context, uint16) (net.Conn, error) {
			called.Add(1)
			return nil, nil
		},
		onPath: func(context.Context) (string, error) {
			called.Add(1)
			return "direct", nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := &Dialer{
		clients: map[tailcat.Addr]*dialEntry{
			"node-a": {c: fake, ctx: ctx, cancel: cancel},
		},
	}
	if _, err := d.Dial(context.Background(), "node-a", NodePort); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Dial on pre-canceled entry = %v, want net.ErrClosed", err)
	}
	if _, err := d.Path(context.Background(), "node-a"); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Path on pre-canceled entry = %v, want net.ErrClosed", err)
	}
	if got := called.Load(); got != 0 {
		t.Fatalf("client called %d time(s) on pre-canceled entry, want 0", got)
	}
}

func TestDialerResetCancelsInFlightAndAllowsFreshClient(t *testing.T) {
	entered := make(chan struct{})
	first := new(fakeTunnelClient)
	first.onDial = func(ctx context.Context, _ uint16) (net.Conn, error) {
		first.markStarted()
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	var count atomic.Int32
	d := &Dialer{newClient: func(tailcat.Addr) tunnelClient {
		if count.Add(1) == 1 {
			return first
		}
		return new(fakeTunnelClient)
	}}
	defer d.Close()
	done := startDial(d, "node-a", NodePort)
	waitFor(t, entered, "first dial")
	d.Reset("node-a")
	wantClosed(t, done, "in-flight dial after reset")
	first.checkClose(t, true, 1)
	c, err := d.Dial(context.Background(), "node-a", NodePort)
	requireNoError(t, err)
	c.Close()
	if n := count.Load(); n != 2 {
		t.Fatalf("created %d clients, want 2", n)
	}
}

func TestDialerPathCancelsOnClose(t *testing.T) {
	entered := make(chan struct{})
	f := &fakeTunnelClient{onPath: func(ctx context.Context) (string, error) { close(entered); <-ctx.Done(); return "", ctx.Err() }}
	d := &Dialer{newClient: func(tailcat.Addr) tunnelClient { return f }}
	done := make(chan error, 1)
	go func() { _, err := d.Path(context.Background(), "node-a"); done <- err }()
	waitFor(t, entered, "path to enter")
	d.Close()
	wantClosed(t, done, "path after close")
}

func TestInstallRejectsOversizedHeaderLine(t *testing.T) {
	ln := listenLocal(t)
	defer ln.Close()
	go serveUpload(ln, fakeBinary(t, t.TempDir(), "v1"), nil, 2*time.Second)

	c := dialLocal(t, ln)
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))

	oversized := bytes.Repeat([]byte("a"), maxHeaderBytes+4096)
	_, _ = c.Write(oversized)
	line, err := bufio.NewReader(c).ReadString('\n')
	requiref(t, err == nil, "read refusal: %v", err)
	if !strings.Contains(line, errLineTooLong.Error()) {
		t.Fatalf("reply = %q, want %q", line, errLineTooLong.Error())
	}
}

func TestUploadRejectsOversizedReplyLine(t *testing.T) {
	ln := listenLocal(t)
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_, _ = c.Write(bytes.Repeat([]byte("x"), maxHeaderBytes+4096))
	}()

	bin := fakeBinary(t, t.TempDir(), "v2") // before the connection and its deadline: a build on Windows
	c := dialLocal(t, ln)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := Upload(ctx, c, bin)
	if err == nil || !strings.Contains(err.Error(), errLineTooLong.Error()) {
		t.Fatalf("Upload err = %v, want %q", err, errLineTooLong.Error())
	}
}

// An oversized reply must interrupt an in-flight send and preserve the refusal error.
func TestUploadOversizedReplyAbortsInFlightSend(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	go func() {
		// Write exact maxHeaderBytes without a newline while never draining a's writes (so send blocks).
		_, _ = b.Write(bytes.Repeat([]byte("z"), maxHeaderBytes))
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := Upload(ctx, a, bigBinary(t, 256<<10))
	requiref(t, errors.Is(err, errLineTooLong), "Upload err = %v, want %v", err, errLineTooLong)
}

func TestReadLineLimitedBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fill   byte
		length int
		tail   string
	}{
		{"multi_chunk_preserves_trailing_bytes", 'a', 9001, "GZIP-PAYLOAD-FOLLOWS"},
		{"exact_limit_with_newline_accepted", 'b', maxHeaderBytes, "NEXT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := append(bytes.Repeat([]byte{tc.fill}, tc.length-1), '\n')
			r := bufio.NewReaderSize(bytes.NewReader(append(line, tc.tail...)), 4096)
			got, err := readLineLimited(r, maxHeaderBytes)
			requiref(t, err == nil && bytes.Equal(got, line), "line length %d, error %v, want %d matching bytes", len(got), err, len(line))
			rest, err := io.ReadAll(r)
			if err != nil || string(rest) != tc.tail {
				t.Fatalf("remaining input %q, %v, want %q", rest, err, tc.tail)
			}
		})
	}

	t.Run("exact_limit_without_newline_fails_immediately_without_blocking", func(t *testing.T) {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()

		go func() {
			// Write exactly maxHeaderBytes bytes with no '\n' and keep the pipe open.
			_, _ = b.Write(bytes.Repeat([]byte("c"), maxHeaderBytes))
		}()

		errCh := make(chan error, 1)
		go func() {
			_, err := readLineLimited(bufio.NewReaderSize(a, 4096), maxHeaderBytes)
			errCh <- err
		}()

		select {
		case err := <-errCh:
			requiref(t, errors.Is(err, errLineTooLong), "err = %v, want %v", err, errLineTooLong)
		case <-time.After(2 * time.Second):
			t.Fatal("readLineLimited blocked waiting for byte maxHeaderBytes+1")
		}
	})

	t.Run("eof_mid_line", func(t *testing.T) {
		r := bufio.NewReaderSize(strings.NewReader("partial-without-newline"), 4096)
		if _, err := readLineLimited(r, maxHeaderBytes); !errors.Is(err, io.EOF) {
			t.Fatalf("err = %v, want io.EOF", err)
		}
	})
}

type writeFailTrackingConn struct {
	net.Conn
	failWrites  bool
	activeReads atomic.Int32
	readEntered chan struct{}
	enterOnce   sync.Once
}

func (c *writeFailTrackingConn) Read(p []byte) (int, error) {
	c.activeReads.Add(1)
	defer c.activeReads.Add(-1)
	c.enterOnce.Do(func() {
		if c.readEntered != nil {
			close(c.readEntered)
		}
	})
	return c.Conn.Read(p)
}

func (c *writeFailTrackingConn) Write(p []byte) (int, error) {
	if c.failWrites {
		return 0, errors.New("injected write failure")
	}
	return c.Conn.Write(p)
}

func TestUploadAnswerWaitTimeoutAndCancelJoinReaderGoroutine(t *testing.T) {
	bin := fakeBinary(t, t.TempDir(), "v2")

	t.Run("answer_wait_timeout", func(t *testing.T) {
		old := answerWait
		answerWait = 40 * time.Millisecond
		defer func() { answerWait = old }()

		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		tc := &writeFailTrackingConn{Conn: a, failWrites: true}

		err := Upload(context.Background(), tc, bin)
		requiref(t, err != nil && strings.Contains(err.Error(), "injected write failure"), "Upload err = %v, want injected write failure", err)
		if got := tc.activeReads.Load(); got != 0 {
			t.Fatalf("answer reader goroutine still active after Upload returned (activeReads=%d)", got)
		}
	})

	for _, tc := range []struct {
		name       string
		failWrites bool
		trials     int
	}{
		{"ctx_canceled_during_answer_wait", true, 10},
		{"ctx_canceled_after_send_waiting_for_reply", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range tc.trials {
				checkCanceledUpload(t, bin, tc.failWrites)
			}
		})
	}
}

func checkCanceledUpload(t *testing.T, bin string, failWrites bool) {
	t.Helper()
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	ready := make(chan struct{})
	tc := &writeFailTrackingConn{Conn: a, failWrites: failWrites}
	if failWrites {
		tc.readEntered = ready
	} else {
		go func() {
			r := bufio.NewReader(b)
			if _, err := r.ReadBytes('\n'); err != nil {
				return
			}
			z, err := gzip.NewReader(r)
			if err != nil {
				return
			}
			z.Multistream(false)
			io.Copy(io.Discard, z)
			z.Close()
			close(ready)
			io.Copy(io.Discard, r)
		}()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Upload(ctx, tc, bin) }()
	waitFor(t, ready, "peer or answer reader")
	start := time.Now()
	cancel()
	if err := waitFor(t, done, "canceled upload"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Upload returned %v, want context.Canceled", err)
	}
	if failWrites && time.Since(start) > 2*time.Second {
		t.Fatal("cancellation waited for answerWait")
	}
	if n := tc.activeReads.Load(); n != 0 {
		t.Fatalf("%d active reply reads after Upload returned", n)
	}
}
