package tunnel

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/tailscale/tailcat"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
)

// errSyntheticDialFailure stands in for the error a dial chain returns when
// its concrete connection pointer is nil. Everything here is synthetic: no
// real network, keys or addresses are involved.
var errSyntheticDialFailure = errors.New("synthetic dial failure")

// TestNormalizeDialConnKillsTypedNilInterfaces pins the boundary fix: a
// typed-nil concrete pointer boxed into net.Conn (the shape produced by the
// tailcat -> tsdial -> gVisor dial chain on a failed connect) must leave the
// Dial boundary as an untyped nil, and an error always drops the connection.
func TestNormalizeDialConnKillsTypedNilInterfaces(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()

	var nilTCPConn *gonet.TCPConn

	cases := []struct {
		name    string
		conn    net.Conn
		err     error
		wantNil bool
		wantErr error
	}{
		{name: "untyped nil without error", conn: nil, err: nil, wantNil: true},
		{name: "typed nil gonet conn with error", conn: nilTCPConn, err: errSyntheticDialFailure, wantNil: true, wantErr: errSyntheticDialFailure},
		{name: "typed nil gonet conn without error", conn: nilTCPConn, err: nil, wantNil: true},
		{name: "real conn without error", conn: a, err: nil, wantNil: false},
		{name: "real conn with error", conn: a, err: errSyntheticDialFailure, wantNil: true, wantErr: errSyntheticDialFailure},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeDialConn(tc.conn, tc.err)
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantNil && got != nil {
				t.Fatalf("conn = %#v, want untyped nil", got)
			}
			if !tc.wantNil && got != net.Conn(a) {
				t.Fatalf("conn was replaced: %#v", got)
			}
		})
	}
}

// TestDialerTypedNilConnWithErrorAndResetDoesNotPanic covers the SIGSEGV case:
// DialTCPPort returns a typed-nil *gonet.TCPConn together with a
// non-nil error, and the client generation is retired (Reset) while the dial
// is still in flight. The old cleanup closed the non-nil interface holding the
// typed-nil pointer, dispatching to (*gonet.TCPConn).Close on a nil receiver.
// The Dial must return an error (the generation fence rewrites it to
// net.ErrClosed) and the process must survive.
func TestDialerTypedNilConnWithErrorAndResetDoesNotPanic(t *testing.T) {
	entered := make(chan struct{})
	block, releaseBlock := gate(t)
	f := new(fakeTunnelClient)
	f.onDial = func(context.Context, uint16) (net.Conn, error) {
		close(entered)
		<-block
		f.markStarted()
		// The exact failure shape of the upstream chain: a nil concrete
		// *gonet.TCPConn boxed into the net.Conn result interface.
		var nilTCPConn *gonet.TCPConn
		return nilTCPConn, errSyntheticDialFailure
	}
	d := &Dialer{newClient: func(tailcat.Addr) tunnelClient { return f }}
	defer d.Close()

	done := startDial(d, "synthetic-node", NodePort)
	waitFor(t, entered, "typed-nil dial to enter")

	// Retire the generation while the dial call is blocked: the race window
	// in which the old deferred discard ran against the typed-nil result.
	d.Reset("synthetic-node")
	releaseBlock()

	err := waitFor(t, done, "typed-nil dial to return")
	if err == nil {
		t.Fatal("Dial returned nil error for a failed typed-nil dial")
	}
	if !errors.Is(err, net.ErrClosed) {
		t.Fatalf("Dial error = %v, want the generation-fence net.ErrClosed", err)
	}
	// The retired backend is closed exactly once, after the in-flight caller
	// exits; the failed dial's connection must not be closed (it is nil).
	f.checkClose(t, true, 1)
}

// TestDialerResetClosesSuccessfulConnOnRetire covers the other half of the
// race: DialTCPPort returns a real connection with no error, then Reset
// retires the generation before the Dial cleanup runs. The opened connection
// must be closed by the fence and Dial must report net.ErrClosed so the caller
// retries on a fresh client.
func TestDialerResetClosesSuccessfulConnOnRetire(t *testing.T) {
	entered := make(chan struct{})
	block, releaseBlock := gate(t)
	var wire *closeTrackingConn
	f := new(fakeTunnelClient)
	f.onDial = func(context.Context, uint16) (net.Conn, error) {
		close(entered)
		<-block
		f.markStarted()
		a, b := net.Pipe()
		_ = b.Close()
		wire = &closeTrackingConn{Conn: a}
		return wire, nil
	}
	d := &Dialer{newClient: func(tailcat.Addr) tunnelClient { return f }}
	defer d.Close()

	done := startDial(d, "synthetic-node", NodePort)
	waitFor(t, entered, "successful dial to enter")

	d.Reset("synthetic-node")
	releaseBlock()

	wantClosed(t, done, "successful dial after generation reset")
	if wire == nil || !wire.closed.Load() {
		t.Fatal("the successfully opened connection was not closed when its generation was retired")
	}
	f.checkClose(t, true, 1)
}
