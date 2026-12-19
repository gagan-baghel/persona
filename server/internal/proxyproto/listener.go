package proxyproto

import (
	"bufio"
	"errors"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultTimeout bounds the first header from a trusted proxy.
const DefaultTimeout = 5 * time.Second

// ErrNoAddress refuses a relayed connection that would inherit the upstream’s address.
var ErrNoAddress = errors.New("proxyproto: the header names no client address")

// ErrLocalAddress is the refusal of a LOCAL header or loopback source when RejectLocal is set.
var ErrLocalAddress = errors.New("proxyproto: LOCAL and loopback sources are refused on this listener")

// Listener lazily requires a valid header from trusted peers and leaves other connections untouched.
type Listener struct {
	net.Listener
	Trusted []netip.Prefix
	Timeout time.Duration
	// RejectLocal requires a client address that cannot confer loopback trust. It refuses v2 LOCAL and loopback sources.
	RejectLocal bool
	// Report receives one header or refusal per trusted connection.
	Report func(peer netip.AddrPort, h Header, err error)
}

// Accept wraps connections from trusted upstreams; others are returned as they are.
func (l *Listener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	t, ok := c.RemoteAddr().(*net.TCPAddr)
	if !ok {
		return c, nil
	}
	ap := t.AddrPort()
	peer := netip.AddrPortFrom(ap.Addr().Unmap().WithZone(""), ap.Port())
	for _, prefix := range l.Trusted {
		if prefix.Contains(peer.Addr()) {
			timeout := l.Timeout
			if timeout <= 0 {
				timeout = DefaultTimeout
			}
			return &Conn{Conn: c, peer: peer, timeout: timeout, rejectLocal: l.RejectLocal, report: l.Report}, nil
		}
	}
	return c, nil
}

// Conn is a connection from a trusted upstream; RemoteAddr is the client its header names.
type Conn struct {
	net.Conn
	peer        netip.AddrPort
	timeout     time.Duration
	rejectLocal bool
	relay       bool // the private slot socket reports both TCP endpoints from the edge
	report      func(netip.AddrPort, Header, error)

	once          sync.Once
	header        Header
	remote, local net.Addr
	err           error

	mu             sync.Mutex
	prefix         atomic.Pointer[bufio.Reader] // non-nil while read-ahead remains
	headerDeadline time.Time                    // fixed limit while the header is being read
	readDeadline   time.Time                    // the caller's, applied when the header is in
}

// NetConn returns the underlying transport without triggering a header read.
func (c *Conn) NetConn() net.Conn { return c.Conn }

// SetKeepAliveConfig forwards TCP tuning through the wrapper.
func (c *Conn) SetKeepAliveConfig(config net.KeepAliveConfig) error {
	if tcp, ok := c.Conn.(interface {
		SetKeepAliveConfig(net.KeepAliveConfig) error
	}); ok {
		return tcp.SetKeepAliveConfig(config)
	}
	return nil
}

// WrapConn reads the mandatory slot header without marking a slot as a trusted TCP proxy.
// A nonpositive timeout uses the private slot's two-second budget.
func WrapConn(c net.Conn, timeout time.Duration) net.Conn {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return &relayConn{Conn{Conn: c, timeout: timeout, relay: true}}
}

// WrapRelay is the original name for WrapConn.
func WrapRelay(c net.Conn, timeout time.Duration) net.Conn { return WrapConn(c, timeout) }

type relayConn struct{ Conn }

func tcpEndpoint(ap netip.AddrPort) *net.TCPAddr {
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()))
}

func (c *relayConn) LocalAddr() net.Addr {
	c.once.Do(c.readHeader)
	return c.local
}

func (c *relayConn) CloseWrite() error {
	if cw, ok := c.NetConn().(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return nil
}

// Header is the connection's PROXY header, once read (Read, Write or RemoteAddr), and why it was refused.
func (c *Conn) Header() (Header, error) {
	c.once.Do(c.readHeader)
	return c.header, c.err
}

func (c *Conn) readHeader() {
	c.limitHeader(time.Now().Add(c.timeout))

	br := headerReaders.Get().(*bufio.Reader)
	br.Reset(c.Conn)
	h, err := Read(br)
	if err == nil && !h.Source.IsValid() && (!h.Local || c.relay) {
		err = ErrNoAddress
	}
	if err == nil && c.rejectLocal && (h.Local || h.Source.Addr().Unmap().IsLoopback()) {
		err = ErrLocalAddress
	}

	c.limitHeader(time.Time{})
	if err == nil && br.Buffered() != 0 {
		c.prefix.Store(br)
	} else {
		putReader(br)
	}
	if err == nil {
		c.header = h
	}
	if c.relay {
		c.remote, c.local = tcpEndpoint(c.header.Source), tcpEndpoint(c.header.Destination)
	} else if err == nil && !h.Local && (!h.Source.Addr().Unmap().IsLoopback() || c.peer.Addr().IsLoopback()) {
		// Only an on-host proxy can identify a client on this host’s loopback.
		c.remote = net.TCPAddrFromAddrPort(h.Source)
	} else {
		c.remote = c.Conn.RemoteAddr()
	}
	if err != nil {
		c.err = err
		_ = c.Conn.Close()
	}
	if c.report != nil {
		c.report(c.peer, h, err)
	}
}

// RemoteAddr is the client the header names; the upstream's own address for a LOCAL header or a refused connection.
func (c *Conn) RemoteAddr() net.Addr {
	c.once.Do(c.readHeader)
	return c.remote
}

func (c *Conn) Read(p []byte) (int, error) {
	c.once.Do(c.readHeader)
	if c.err != nil {
		return 0, c.err
	}
	if c.prefix.Load() == nil {
		return c.Conn.Read(p)
	}
	c.mu.Lock()
	if br := c.prefix.Load(); br != nil {
		n, _ := br.Read(p[:min(len(p), br.Buffered())])
		if br.Buffered() == 0 {
			c.prefix.Store(nil)
			putReader(br)
		}
		c.mu.Unlock()
		return n, nil
	}
	c.mu.Unlock()
	return c.Conn.Read(p)
}

var headerReaders = sync.Pool{New: func() any { return bufio.NewReaderSize(nil, 512) }}

func putReader(br *bufio.Reader) {
	br.Reset(nil)
	headerReaders.Put(br)
}

// Write waits for the header too: nothing goes out before it is known whom to.
func (c *Conn) Write(p []byte) (int, error) {
	c.once.Do(c.readHeader)
	if c.err != nil {
		return 0, c.err
	}
	return c.Conn.Write(p)
}

func (c *Conn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.Conn.SetWriteDeadline(t)
}

// SetReadDeadline also bounds an in-progress header without extending its original limit.
func (c *Conn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readDeadline = t
	return c.applyReadDeadline()
}

func (c *Conn) limitHeader(limit time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.headerDeadline = limit
	_ = c.applyReadDeadline()
}

// The earlier deadline owns a pending header read. Caller holds mu.
func (c *Conn) applyReadDeadline() error {
	t := c.readDeadline
	if !c.headerDeadline.IsZero() && (t.IsZero() || c.headerDeadline.Before(t)) {
		t = c.headerDeadline
	}
	return c.Conn.SetReadDeadline(t)
}
