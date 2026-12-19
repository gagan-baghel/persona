package pinneddial

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// A finite, local CONNECT transcript. The single header read can coincide with
// cancellation; subsequent reads record the destination buffer offered by the caller.
type transcriptConn struct {
	net.Conn
	header   []byte
	body     bytes.Reader
	onHeader func()
	liveRead int
	closes   atomic.Int32
}

func (c *transcriptConn) Read(p []byte) (int, error) {
	if len(c.header) > 0 {
		n := copy(p, c.header)
		c.header = c.header[n:]
		if len(c.header) == 0 && c.onHeader != nil {
			c.onHeader()
		}
		return n, nil
	}
	c.liveRead = len(p)
	return c.body.Read(p)
}
func (c *transcriptConn) Write(p []byte) (int, error) { return len(p), nil }
func (c *transcriptConn) Close() error                { c.closes.Add(1); return nil }
func (c *transcriptConn) SetDeadline(time.Time) error { return nil }

func TestPinnedHistory(t *testing.T) {
	const accepted = "HTTP/1.1 200 OK\r\n\r\n"
	upstream := &url.URL{Scheme: "http", Host: "proxy.example:3128"}
	stopped := errors.New("recorded approved dial")

	t.Run("PINNEDDIAL-BUFFERED-TUNNEL", func(t *testing.T) { // 205b0c6fad3e
		rng := rand.New(rand.NewPCG(0xf0b7be4b8835c827, 1))
		for n := 0; n <= 32; n++ {
			pre := bytes.Repeat([]byte{byte(n)}, n)
			live := bytes.Repeat([]byte("live"), 8192)
			wire := &transcriptConn{header: append([]byte(accepted), pre...)}
			wire.body.Reset(live)
			c, err := ThroughProxy(t.Context(), upstream, "tcp", "192.0.2.1:443", func(context.Context, string, string) (net.Conn, error) { return wire, nil })
			if err != nil {
				t.Fatal(err)
			}
			var got []byte
			for len(got) < n {
				buf := make([]byte, 1+rng.IntN(n-len(got)))
				if _, err := io.ReadFull(c, buf); err != nil {
					t.Fatal(err)
				}
				got = append(got, buf...)
			}
			tail := make([]byte, len(live))
			count, err := c.Read(tail)
			if err != nil || count != len(live) || wire.liveRead != len(tail) || !bytes.Equal(pre, got) || !bytes.Equal(tail, live) {
				t.Fatalf("incorrect handoff, prefix size %d", n)
			}
			c.Close()
		}
	})
	t.Run("PINNEDDIAL-DIRECT-ZONE", func(t *testing.T) { // 1b8ac4924e5c, 32243c633dca; B3
		rng := rand.New(rand.NewPCG(0x7c1c1f4bdef8ee44, 1))
		for i := 0; i < 80; i++ {
			ip := net.IPAddr{IP: net.ParseIP("fe80::" + strconv.FormatUint(uint64(rng.Uint32N(65535)+1), 16)), Zone: "eth" + strconv.Itoa(i)}
			ok := true
			switch i % 5 {
			case 1:
				ip.IP = net.IPv4(192, 0, 2, 1)
				ok = false
			case 2:
				ip.IP = make(net.IP, 1+rng.IntN(3))
				ok = false
			case 3:
				ip.Zone = "bad]scope"
				ok = false
			case 4:
				ip.IP = net.IP{192, 0, 2, 1}
				ip.Zone = ""
			}
			var got string
			_, err := Pinned(t.Context(), "tcp", "00443", []net.IPAddr{ip}, func(_ context.Context, _, s string) (net.Conn, error) {
				got = s
				return nil, stopped
			})
			if errors.Is(err, stopped) != ok || (got != "") != ok || ok && got != net.JoinHostPort(ip.String(), "00443") {
				t.Fatalf("case %d: target %q, err %v", i, got, err)
			}
		}
	})
	t.Run("PINNEDDIAL-PROXY-TARGET", func(t *testing.T) { // 205b0c6fad3e, 32243c633dca
		rng := rand.New(rand.NewPCG(0xb0c9ad49fb778f3a, 1))
		for _, route := range []string{"", "http", "https", "socks5", "socks5h"} {
			for _, i := range rng.Perm(7) {
				target := []string{"192.0.2.1:443", "[2001:db8::1]:80", "[fe80::2%eth0]:9", "example.test:80", "[::1]:0", "[::1]:65536", "[::ffff:192.0.2.1%eth0]:80"}[i]
				var up *url.URL
				if route != "" {
					up = &url.URL{Scheme: route, Host: "proxy.example:88"}
				}
				var addr string
				_, err := ThroughProxy(t.Context(), up, "tcp", target, func(_ context.Context, _, s string) (net.Conn, error) {
					addr = s
					return nil, stopped
				})
				ok := i < 2 || i == 2 && route == ""
				if (addr != "") != ok || errors.Is(err, stopped) != ok {
					t.Fatalf("%s target %s: %q, %v", route, target, addr, err)
				}
				if ok && (route == "" && addr != target || route != "" && addr != up.Host) {
					t.Fatal("unexpected destination", addr)
				}
			}
		}
	})
	t.Run("PINNEDDIAL-PROXY-SCHEME", func(t *testing.T) { // 1b8ac4924e5c
		rng := rand.New(rand.NewPCG(0x77e8f2e875ac131a, 1))
		for _, s := range []struct{ scheme, port string }{{"http", "80"}, {"https", "443"}, {"socks5", "1080"}, {"socks5h", "1080"}, {"unknown", ""}} {
			for range 16 {
				name := []byte(s.scheme)
				for i, b := range name {
					if b >= 'a' && rng.IntN(2) == 0 {
						name[i] -= 32
					}
				}
				var addr string
				up := &url.URL{Scheme: string(name), Host: "proxy.example"}
				_, err := ThroughProxy(t.Context(), up, "tcp", "192.0.2.1:7", func(_ context.Context, _, a string) (net.Conn, error) {
					addr = a
					return nil, stopped
				})
				if (s.port != "") != errors.Is(err, stopped) || s.port != "" && addr != "proxy.example:"+s.port || s.port == "" && addr != "" {
					t.Fatalf("scheme %q, dial %q", name, addr)
				}
			}
		}
	})
	t.Run("PINNEDDIAL-NIL-RESULT", func(t *testing.T) { // 1b8ac4924e5c, 205b0c6fad3e
		rng := rand.New(rand.NewPCG(0x80f28d7316b90eed, 1))
		for n := 0; n < 9; n++ {
			var ips []net.IPAddr
			valid := 0
			for range n {
				ips = append(ips, net.IPAddr{})
				if rng.IntN(3) != 0 {
					valid++
					ips = append(ips, net.IPAddr{IP: net.IP{192, 0, 2, byte(valid)}})
				}
			}
			var calls atomic.Int32
			c, err := Pinned(t.Context(), "tcp", "1", ips, func(context.Context, string, string) (net.Conn, error) {
				calls.Add(1)
				return nil, nil
			})
			if err == nil || c != nil || int(calls.Load()) != valid {
				t.Fatalf("%d answers: calls %d, conn %v, err %v", n, calls.Load(), c, err)
			}
		}
	})
	t.Run("PINNEDDIAL-PROXY-CANCEL", func(t *testing.T) { // 1b8ac4924e5c
		rng := rand.New(rand.NewPCG(0x1e58c713d02a5721, 1))
		for i := 0; i < 32; i++ {
			ctx, cancel := context.WithCancel(t.Context())
			wire := &transcriptConn{header: []byte(accepted + "ok")}
			before := rng.IntN(2) == 0
			if before {
				wire.onHeader = cancel
			}
			c, err := ThroughProxy(ctx, upstream, "tcp", "192.0.2.1:443", func(context.Context, string, string) (net.Conn, error) { return wire, nil })
			cancel()
			if before {
				if c != nil || !errors.Is(err, context.Canceled) {
					t.Fatalf("canceled handoff: %v, %v", c, err)
				}
			} else {
				if err != nil || wire.closes.Load() != 0 {
					t.Fatal("lost transferred socket", err)
				}
				b, err := io.ReadAll(c)
				if err != nil || string(b) != "ok" {
					t.Fatal("lost bytes", b, err)
				}
				c.Close()
			}
			if wire.closes.Load() != 1 {
				t.Fatal("wire closes", wire.closes.Load())
			}
		}
	})
	t.Run("PINNEDDIAL-RACE", func(t *testing.T) { // 42ccf18c95e3, 0242848706c4
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(0x997b5388db728021, 1))
			for count := 2; count <= 8; count++ {
				ips := make([]net.IPAddr, count)
				gates := make([]chan struct{}, count)
				wires := make([]transcriptConn, count)
				entered := make(chan int, count)
				for i := range ips {
					ips[i].IP = net.IP{192, 0, 2, byte(i + 1)}
					gates[i] = make(chan struct{})
				}
				type result struct {
					c   net.Conn
					err error
				}
				done := make(chan result, 1)
				go func() {
					c, err := Pinned(t.Context(), "tcp", "443", ips, func(_ context.Context, _, s string) (net.Conn, error) {
						h, _, _ := net.SplitHostPort(s)
						i := int(net.ParseIP(h).To4()[3]) - 1
						entered <- i
						<-gates[i]
						return &wires[i], nil
					})
					done <- result{c, err}
				}()
				active := min(4, count)
				for i := range active {
					if j := <-entered; j != i {
						t.Fatalf("launch %d, want %d", j, i)
					}
				}
				<-time.After(time.Second) // virtual ticks leave four silent workers at the cap
				if len(entered) != 0 {
					t.Fatal("exceeded race width")
				}
				winner := 1 + rng.IntN(active-1)
				close(gates[winner])
				r := <-done
				if r.err != nil || r.c != &wires[winner] {
					t.Fatal("lost available second address", r.err)
				}
				for i := range active {
					if i != winner {
						close(gates[i])
					}
				}
				synctest.Wait()
				for i := range wires {
					want := int32(0)
					if i < active && i != winner {
						want = 1
					}
					if wires[i].closes.Load() != want {
						t.Fatal("wrong ownership", i, wires[i].closes.Load())
					}
				}
				r.c.Close()
			}
		})
	})
	t.Run("PINNEDDIAL-HTTP2", func(t *testing.T) { // 974aeef8dfa9
		for _, h2 := range []bool{true, false} {
			s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Proto) }))
			s.EnableHTTP2 = h2
			s.StartTLS()
			func() {
				defer s.Close()
				tr := s.Client().Transport.(*http.Transport).Clone()
				tr.ForceAttemptHTTP2 = true
				defer tr.CloseIdleConnections()
				var targets []string
				tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					h, p, err := net.SplitHostPort(addr)
					if err != nil {
						return nil, err
					}
					return Pinned(ctx, network, p, []net.IPAddr{{IP: net.ParseIP(h)}}, func(ctx context.Context, n, target string) (net.Conn, error) {
						targets = append(targets, target)
						return (&net.Dialer{}).DialContext(ctx, n, target)
					})
				}
				r, err := (&http.Client{Transport: tr}).Get(s.URL)
				if err != nil {
					t.Fatal(err)
				}
				defer r.Body.Close()
				b, err := io.ReadAll(r.Body)
				if err != nil || (r.ProtoMajor == 2) != h2 || string(b) != r.Proto || !slices.Equal(targets, []string{strings.TrimPrefix(s.URL, "https://")}) {
					t.Fatalf("h2=%t: %s via %v, err %v", h2, r.Proto, targets, err)
				}
			}()
		}
	})
}

// B3: subsequent workers inherit the checked values even if the resolver reuses its slice.
func TestPinnedFreezesAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ips := []net.IPAddr{{IP: net.IP{192, 0, 2, 1}}, {IP: net.IP{192, 0, 2, 2}}}
		started, release := make(chan string), make(chan struct{})
		done := make(chan error, 1)
		failure := errors.New("fixture refusal")
		go func() {
			_, err := Pinned(t.Context(), "tcp", "443", ips, func(_ context.Context, _, target string) (net.Conn, error) {
				started <- target
				<-release
				return nil, failure
			})
			done <- err
		}()
		if got := <-started; got != "192.0.2.1:443" {
			t.Fatal("first target", got)
		}
		ips[1].IP[3] = 9
		close(release)
		if got := <-started; got != "192.0.2.2:443" {
			t.Fatal("mutable second target", got)
		}
		if !errors.Is(<-done, failure) {
			t.Fatal("lost dial error")
		}
	})
}
