// Package pinneddial races prevalidated numeric addresses and preserves them through HTTP or SOCKS proxies.
package pinneddial

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/netproxy"
	"golang.org/x/net/proxy"
)

func validZone(zone string) bool {
	for i := range len(zone) {
		b := zone[i]
		if b <= 0x20 || b >= 0x7f || b == '%' || b == '[' || b == ']' || b == '/' || b == '\\' {
			return false
		}
	}
	return true
}

func validNumericTarget(target string, allowZone bool) bool {
	host, port, err := net.SplitHostPort(target)
	if err != nil || !netproxy.ValidPort(port) {
		return false
	}
	addr, err := netip.ParseAddr(host)
	z := addr.Zone()
	return err == nil && (z == "" || allowZone && !addr.Is4In6() && validZone(z))
}

// ContextDial is a dial function that is also a proxy.Dialer and proxy.ContextDialer (for a SOCKS5 proxy).
type ContextDial func(context.Context, string, string) (net.Conn, error)

func (d ContextDial) Dial(network, address string) (net.Conn, error) {
	return d(context.Background(), network, address)
}

func (d ContextDial) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return d(ctx, network, address)
}

// Pinned races validated addresses, staggering attempts by 250 ms with at most four in flight.
func Pinned(parent context.Context, network, port string, ips []net.IPAddr, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if !netproxy.ValidPort(port) {
		return nil, errors.New("invalid port")
	}
	// Freeze the DNS answers before a worker starts. net.IP itself is a mutable slice.
	var single [1]netip.Addr
	targets := single[:0]
	if len(ips) > 1 {
		targets = make([]netip.Addr, 0, len(ips))
	}
	for _, ip := range ips {
		a, ok := netip.AddrFromSlice(ip.IP)
		a = a.Unmap()
		if !ok || ip.Zone != "" && (!a.Is6() || !validZone(ip.Zone)) {
			continue
		}
		targets = append(targets, a.WithZone(ip.Zone))
	}
	if len(targets) == 0 {
		return nil, errors.New("no address to dial")
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	attempt := func(ip netip.Addr) (net.Conn, error) {
		c, err := dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if c == nil && err == nil {
			err = errors.New("dial returned nil connection")
		}
		if c != nil && err != nil {
			c.Close()
			c = nil
		}
		return c, err
	}
	// A single target without caller cancellation needs neither a worker nor a result channel.
	if len(targets) == 1 && parent.Done() == nil {
		return attempt(targets[0])
	}
	results := make(chan result)
	next, active := 0, 0
	start := func() {
		ip := targets[next]
		next++
		active++
		go func() {
			c, err := attempt(ip)
			select {
			case results <- result{c, err}:
			case <-ctx.Done():
				if c != nil {
					c.Close()
				}
			}
		}()
	}
	start()
	var tick <-chan time.Time
	if len(targets) > 1 {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	for {
		select {
		case r := <-results:
			active--
			if err := ctx.Err(); err != nil {
				if r.conn != nil {
					r.conn.Close()
				}
				return nil, err
			}
			if r.err == nil || next == len(targets) && active == 0 {
				return r.conn, r.err
			}
		case <-tick:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if next < len(targets) && active < 4 {
			start()
		}
	}
}

// ThroughProxy dials the checked numeric target directly or through a bounded proxy handshake.
func ThroughProxy(ctx context.Context, upstream *url.URL, network, target string, dial ContextDial) (net.Conn, error) {
	if !validNumericTarget(target, upstream == nil) {
		return nil, errors.New("invalid target address")
	}
	if upstream == nil {
		return dial(ctx, network, target)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	scheme := strings.ToLower(upstream.Scheme)
	address, err := netproxy.DialAddress(upstream)
	if err != nil {
		return nil, err
	}
	if scheme == "socks5" || scheme == "socks5h" {
		d, err := proxy.FromURL(&url.URL{Scheme: scheme, Host: address, User: upstream.User}, dial)
		if err != nil {
			return nil, err
		}
		return d.(proxy.ContextDialer).DialContext(ctx, network, target)
	}
	conn, err := dial(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	connected := false
	closeWire := sync.OnceFunc(func() { _ = conn.Close() })
	stop := context.AfterFunc(ctx, closeWire)
	defer func() {
		stop()
		if !connected {
			closeWire()
		}
	}()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	// Keep the cancellation callback on the raw connection while TLS wraps it.
	wire := conn
	if scheme == "https" {
		secure := tls.Client(conn, &tls.Config{ServerName: upstream.Hostname()})
		if err := secure.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		wire = secure
	}
	req := &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: target}, Host: target}
	if upstream.User != nil {
		password, _ := upstream.User.Password()
		req.Header = make(http.Header)
		req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(upstream.User.Username()+":"+password)))
	}
	if err := req.Write(wire); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(io.LimitReader(wire, 16<<10))
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("proxy refused CONNECT")
	}
	stop()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	_ = wire.SetDeadline(time.Time{})
	connected = true
	// Return prefetched tunnel bytes before reading more from the live connection.
	if n := reader.Buffered(); n > 0 {
		pre, _ := reader.Peek(n)
		return &proxyConn{Conn: wire, prefix: pre}, nil
	}
	return wire, nil
}

type proxyConn struct {
	net.Conn
	mu     sync.Mutex
	prefix []byte
}

func (c *proxyConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	if len(c.prefix) != 0 {
		n := copy(b, c.prefix)
		c.prefix = c.prefix[n:]
		if len(c.prefix) == 0 {
			c.prefix = nil
		}
		c.mu.Unlock()
		return n, nil
	}
	c.mu.Unlock()
	return c.Conn.Read(b)
}
