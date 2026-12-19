package proxyproto

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// observedDeadlineConn signals each actual socket deadline change without delaying a pending read.
type observedDeadlineConn struct {
	net.Conn
	deadlines chan time.Time
	reads     chan struct{}
}

func (c *observedDeadlineConn) Read(p []byte) (int, error) {
	select {
	case c.reads <- struct{}{}:
	default:
	}
	return c.Conn.Read(p)
}

func (c *observedDeadlineConn) SetReadDeadline(deadline time.Time) error {
	err := c.Conn.SetReadDeadline(deadline)
	c.deadlines <- deadline
	return err
}

func pendingHeader(t *testing.T) (*Conn, net.Conn, time.Time, <-chan time.Time, <-chan error) {
	t.Helper()
	listener, _ := listen(t, 0)
	client, server := dial(t, listener, "")
	under := &observedDeadlineConn{Conn: server, deadlines: make(chan time.Time, 16), reads: make(chan struct{}, 1)}
	c := &Conn{Conn: under, timeout: 30 * time.Second}
	done := make(chan error, 1)
	go func() { var b [1]byte; _, err := c.Read(b[:]); done <- err }()
	headerDeadline := receiveWithin(t, under.deadlines, time.Second, "header read did not start")
	receiveWithin(t, under.reads, time.Second, "header reader did not reach the socket")
	return c, client, headerDeadline, under.deadlines, done
}

func TestPendingHeaderHonorsShortenedReadDeadline(t *testing.T) {
	for _, setter := range []string{"read", "both"} {
		t.Run(setter, func(t *testing.T) {
			c, _, _, _, done := pendingHeader(t)
			var err error
			if setter == "read" {
				err = c.SetReadDeadline(time.Now())
			} else {
				err = c.SetDeadline(time.Now())
			}
			requireNoError(t, err)
			if err := receiveWithin(t, done, time.Second, "shortened deadline did not interrupt pending header"); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("read: %v, want deadline", err)
			}
		})
	}
}

func TestPendingHeaderKeepsItsLimitAndRestoresCallerDeadline(t *testing.T) {
	checkRestoredDeadline(t, true)
}

func TestPendingHeaderRestoresExtendedCallerDeadline(t *testing.T) {
	checkRestoredDeadline(t, false)
}

func checkRestoredDeadline(t *testing.T, clear bool) {
	t.Helper()
	c, client, header, deadlines, done := pendingHeader(t)
	expect := func(want time.Time) {
		t.Helper()
		if got := receiveWithin(t, deadlines, time.Second, "socket deadline unchanged"); !got.Equal(want) {
			t.Fatalf("socket deadline %v, want %v", got, want)
		}
	}
	if clear {
		short := time.Now().Add(5 * time.Second)
		requireNoError(t, c.SetReadDeadline(short))
		expect(short)
	}
	caller := time.Now().Add(time.Minute)
	requireNoError(t, c.SetReadDeadline(caller))
	expect(header)
	if clear {
		caller = time.Time{}
		requireNoError(t, c.SetReadDeadline(caller))
		expect(header)
	}
	_, err := client.Write([]byte("PROXY TCP4 203.0.113.7 192.0.2.10 1 443\r\nx"))
	requireNoError(t, err)
	requireNoError(t, receiveWithin(t, done, time.Second, "header read did not complete"))
	expect(caller)
}

func TestHeaderTimeoutStillRefusesTheConnection(t *testing.T) {
	c, _, _, _, done := pendingHeader(t)
	requireNoError(t, c.SetReadDeadline(time.Now()))
	if err := receiveWithin(t, done, time.Second, "short deadline did not interrupt header"); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read: %v, want deadline", err)
	}
	// A header timeout has always refused this connection; extending a deadline cannot retry its header.
	_ = c.SetReadDeadline(time.Now().Add(time.Minute))
	var b [1]byte
	if _, err := c.Read(b[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read after header timeout: %v, want the original deadline error", err)
	}
}
