package acceptloop

import (
	"context"
	"net"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func goRun(ctx context.Context, ln net.Listener, logf func(string, ...any), handle func(net.Conn)) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, ln, logf, handle)
	}()
	return done
}

func waitClosed(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

// Two runs of failures get separate log entries and start at the same minimum delay.
func TestRunResetsBackoffAfterSuccess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := net.Pipe()
		defer a.Close()
		defer b.Close()
		var calls, logs int
		var handled []time.Time
		ln := historyListener{accept: func() (net.Conn, error) {
			calls++
			switch calls {
			case 9, 11:
				return a, nil
			case 12:
				return nil, net.ErrClosed
			default:
				return nil, syscall.ECONNABORTED
			}
		}}
		Run(t.Context(), ln, func(string, ...any) { logs++ }, func(c net.Conn) {
			if c != a {
				t.Fatalf("unexpected connection %v", c)
			}
			handled = append(handled, time.Now())
		})
		if len(handled) != 2 || handled[1].Sub(handled[0]) != backoffMin || logs != 2 {
			t.Fatalf("handoffs %v, logs %d", handled, logs)
		}
	})
}

// Closing a real listener ends Run at once: its error wraps net.ErrClosed, which is not retried or logged.
func TestRunEndsWhenARealListenerCloses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() }) // a failed check below must not leave Run blocked in Accept
	served := make(chan struct{}, 1)
	var logs atomic.Int64
	done := goRun(context.Background(), ln, func(string, ...any) { logs.Add(1) }, func(c net.Conn) {
		c.Close()
		served <- struct{}{}
	})
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	waitClosed(t, served, "a connection to the listener was never handled")
	ln.Close()
	waitClosed(t, done, "Run did not end when its listener closed")
	if n := logs.Load(); n != 0 {
		t.Fatalf("%d log lines for a closed listener, want 0", n)
	}
}

// An immediately successful listener isolates the cost of handing off an
// accepted connection while a cancelable serving context is still live.
func BenchmarkAcceptLoopDispatch(b *testing.B) {
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	ctx, cancel := context.WithCancel(b.Context())
	defer cancel()
	left := b.N
	ln := historyListener{accept: func() (net.Conn, error) {
		if left == 0 {
			return nil, net.ErrClosed
		}
		left--
		return c, nil
	}}
	handled := 0
	b.ResetTimer()
	Run(ctx, ln, func(string, ...any) {}, func(net.Conn) { handled++ })
	b.StopTimer()
	if handled != b.N {
		b.Fatalf("handled %d of %d connections", handled, b.N)
	}
}
