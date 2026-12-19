package acceptloop

import (
	"context"
	"io"
	"math/rand/v2"
	"net"
	"reflect"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

type historyListener struct {
	net.Listener
	accept func() (net.Conn, error)
}

func (l historyListener) Accept() (net.Conn, error) { return l.accept() }
func (historyListener) Addr() net.Addr              { return &net.TCPAddr{} }

// ACCEPTLOOP-RETRY (#329, 7aca0ecbfa04). F is a transient error, S a handoff,
// C cancellation during backoff, H cancellation inside Accept, X listener close.
func TestAcceptLoopHistory(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x05c9fb20b90b594b, 0x4e45542d41554431))
	traces := []string{"FFSFC", "FFFFFFFFFFFFSFX", "H", "X", "SSX"}
	for range 128 {
		trace := make([]byte, 1+rng.IntN(32))
		for i := range trace {
			trace[i] = "FFS"[rng.IntN(3)]
		}
		traces = append(traces, string(trace)+string("CHX"[rng.IntN(3)]))
	}
	synctest.Test(t, func(t *testing.T) {
		for _, trace := range traces {
			ctx, cancel := context.WithCancel(t.Context())
			var got, want []net.Conn
			var peers []net.Conn
			var counts, logs, wantLogs int
			var delay time.Duration
			start, next := time.Now(), time.Now()
			exhausted := [...]error{syscall.EMFILE, syscall.ENFILE}
			ln := historyListener{accept: func() (net.Conn, error) {
				if counts == len(trace) || time.Now() != next {
					t.Fatalf("trace %q, accept %d at %v, expected %v", trace, counts, time.Since(start), next.Sub(start))
				}
				action := trace[counts]
				counts++
				switch action {
				case 'X':
					return nil, net.ErrClosed
				case 'F', 'C':
					if delay == 0 {
						wantLogs++
						delay = 5 * time.Millisecond
					} else {
						delay = min(2*delay, time.Second)
					}
					next = next.Add(delay)
					if action == 'C' {
						time.AfterFunc(delay/2, cancel)
					}
					return nil, exhausted[(counts-1)%len(exhausted)]
				}
				a, b := net.Pipe()
				peers = append(peers, b)
				delay = 0
				if action == 'H' {
					cancel()
				} else {
					want = append(want, a)
				}
				return a, nil
			}}
			Run(ctx, ln, func(string, ...any) { logs++ }, func(c net.Conn) { got = append(got, c); c.Close() })
			cancel()
			if len(trace) != counts || logs != wantLogs || !reflect.DeepEqual(got, want) {
				t.Fatalf("trace %q: %d accepts, %d logs, %d handoffs, expected %d/%d/%d", trace, counts, logs, len(got), len(trace), wantLogs, len(want))
			}
			if trace[len(trace)-1] == 'C' && !time.Now().Before(next) {
				t.Fatalf("trace %q waited out canceled backoff", trace)
			}
			for _, peer := range peers {
				var b [1]byte
				if _, err := peer.Read(b[:]); err != io.EOF {
					t.Fatalf("trace %q: peer read = %v", trace, err)
				}
				peer.Close()
			}
			// R22 also covers a context that has already ended on loop entry.
			Run(ctx, ln, func(string, ...any) { t.Fatal(trace) }, func(net.Conn) { t.Fatal(trace) })
		}
	})
}
