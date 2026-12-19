//go:build unix

package hubedge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proxyproto"
)

func historyRNG(seed uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, 0x4e45542d41554431)) }

// Two independent pipes give net.Pipe the directional FINs of a TCP socket.
type historyDuplex struct {
	net.Conn
	write net.Conn
}

func (c historyDuplex) Write(p []byte) (int, error)        { return c.write.Write(p) }
func (c historyDuplex) CloseWrite() error                  { return c.write.Close() }
func (c historyDuplex) SetWriteDeadline(t time.Time) error { return c.write.SetWriteDeadline(t) }
func (c historyDuplex) Close() error                       { return errors.Join(c.Conn.Close(), c.write.Close()) }
func historyPair() (historyDuplex, historyDuplex) {
	a, b := net.Pipe()
	c, d := net.Pipe()
	return historyDuplex{a, c}, historyDuplex{d, b}
}

// HUBEDGE-GATE (#17502). Exercise the real Unix dial after waking a waiter,
// including reuse of the same slot name by a different process.
func TestEdgeGateHistory(t *testing.T) {
	rng := historyRNG(0xfb6210b671833fd6)
	dir, err := os.MkdirTemp("/tmp", "route-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	var slots [2]*proc
	for i, name := range []string{"a", "b"} {
		path := filepath.Join(dir, name)
		ln, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		slots[i] = &proc{name: name, sockets: map[string]string{"443": path}}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				var b [1]byte
				_, _ = io.ReadFull(c, b[:])
				_, _ = c.Write([]byte(name))
				c.Close()
			}
		}()
	}
	waiting := make(chan struct{}, 1)
	e := &edge{ctx: t.Context(), o: Options{HoldMax: time.Second}, onGateWait: func() { waiting <- struct{}{} }}
	for i := range 128 {
		old, next := slots[rng.IntN(2)], slots[rng.IntN(2)]
		if i == 0 {
			old, next = slots[0], slots[1]
		}
		e.setActive(old)
		e.hold()
		done := make(chan bool, 1)
		go func() {
			p, c := e.dialActive("443", []byte{1})
			if c == nil {
				done <- false
				return
			}
			defer c.Close()
			var name [1]byte
			_, err := io.ReadFull(c, name[:])
			done <- p == next && err == nil && string(name[:]) == next.name
		}()
		select {
		case <-waiting:
		case <-time.After(time.Second):
			t.Fatalf("trace %d missed gate", i)
		}
		if rng.IntN(2) == 0 {
			e.setActive(nil)
			if !e.held {
				t.Fatal("nil route has an open gate")
			}
		}
		e.setActive(next)
		if !<-done {
			t.Fatalf("trace %d dialed wrong slot %s -> %s", i, old.name, next.name)
		}
	}
}

// HUBEDGE-HALF-CLOSE (#1936). Reverse traffic may arrive after the upstream's
// FIN; idle reverse traffic expires at the specified linger in virtual time.
func TestEdgeHalfCloseHistory(t *testing.T) {
	rng := historyRNG(0xfc240392c4ec2aad)
	synctest.Test(t, func(t *testing.T) {
		for i := range 128 {
			c, client := historyPair()
			up, slot := historyPair()
			r := &relay{client: c, up: up, linger: time.Duration(1+rng.IntN(20)) * time.Millisecond}
			done := make(chan struct{})
			go func() { r.run(t.Context(), func() net.Conn { return nil }); close(done) }()
			reply := bytes.Repeat([]byte{'r'}, 1+rng.IntN(80))
			go func() { _, _ = slot.Write(reply); slot.CloseWrite() }()
			got, err := io.ReadAll(client)
			if err != nil || !bytes.Equal(got, reply) {
				t.Fatal(i, got, err)
			}
			if i%3 != 1 {
				final := bytes.Repeat([]byte{'f'}, 1+rng.IntN(80))
				go func() { _, _ = client.Write(final); client.CloseWrite() }()
				got, err := io.ReadAll(slot)
				if err != nil || !bytes.Equal(got, final) {
					t.Fatal(i, got, err)
				}
			}
			<-done
			client.Close()
			slot.Close()
		}
	})
}

// HUBEDGE-KEEP-START (#17059). The first response can precede the first
// upload. An upstream write error after that response must end both pumps.
func TestEdgeKeepStartHistory(t *testing.T) {
	rng := historyRNG(0xf4514e70fe31d245)
	synctest.Test(t, func(t *testing.T) {
		for i := range 128 {
			edgeClient, client := historyPair()
			u, slot := historyPair()
			r := &relay{client: edgeClient, up: &writeErrConn{Conn: u, writeErr: io.ErrClosedPipe}}
			var pumps sync.WaitGroup
			pumps.Go(func() { r.toClient(func() net.Conn { return nil }) })
			go func() { _, _ = slot.Write([]byte{'!'}) }()
			var one [1]byte
			if _, err := io.ReadFull(client, one[:]); err != nil {
				t.Fatal(err)
			}
			pumps.Go(r.fromClient)
			_, _ = client.Write(bytes.Repeat([]byte{'x'}, 1+rng.IntN(512)))
			pumps.Wait()
			if len(r.kept) != 0 || !r.closed {
				t.Fatal(i, "retained a post-response prefix or swallowed the write error")
			}
			client.Close()
			slot.Close()
		}
	})
}

// HUBEDGE-PROXY-REPLAY (#22262). Classify every split of a preface before
// looking at application bytes, including the ambiguous leading CRLFs.
func TestEdgeProxyReplayHistory(t *testing.T) {
	rng := historyRNG(0xa027f422d52143c4)
	src, dst := netip.MustParseAddrPort("203.0.113.1:9000"), netip.MustParseAddrPort("192.0.2.1:443")
	for i := range 128 {
		frame := proxyproto.AppendV1(nil, src, dst)
		minPrefix := 6
		if i%2 == 0 {
			frame = proxyproto.AppendV2(nil, src, dst)
			minPrefix = 5
		}
		for n := range len(frame) + 1 {
			want := n == 0 || n >= minPrefix
			if replayable(frame[:n]) != want {
				t.Fatalf("case %d header prefix %d", i, n)
			}
		}
		for _, application := range []struct {
			prefix string
			safe   bool
		}{{"GET ", true}, {"HEAD ", true}, {"OPTIONS ", true}, {"\x16", true}, {"POST ", false}, {"PATCH ", false}, {"G", false}} {
			payload := append([]byte(application.prefix), bytes.Repeat([]byte{'a'}, rng.IntN(28))...)
			if replayable(append(slices.Clone(frame), payload...)) != application.safe {
				t.Fatal(i, application)
			}
		}
	}
}

// HUBEDGE-REPLAY-AUTHORITY (#17059). Client bytes change after the replacement
// was selected. Publication must use the current prefix and overflow state.
func TestEdgeReplayAuthorityHistory(t *testing.T) {
	rng := historyRNG(0xbef27ebf84d69413)
	synctest.Test(t, func(t *testing.T) {
		for i := range 128 {
			old, _ := historyPair()
			c, client := historyPair()
			next, slot := historyPair()
			r := &relay{client: c, up: old}
			choice := i % 4
			body := []byte("GET /resource")
			switch choice {
			case 1:
				body = []byte("POST /resource")
			case 2:
				body = bytes.Repeat([]byte{'x'}, replayLimit+1)
			case 3:
				body = []byte{0x16, 3, 1}
			}
			for at := 0; at < len(body); {
				n := min(len(body)-at, 1+rng.IntN(32768))
				r.forward(body[at : at+n])
				at += n
			}
			var got []byte
			done := make(chan struct{})
			go func() { got, _ = io.ReadAll(slot); close(done) }()
			ok := r.prime(next)
			r.closeAll()
			<-done
			if ok != (choice == 0 || choice == 3) || ok && !bytes.Equal(got, body) || !ok && len(got) != 0 {
				t.Fatalf("case %d: published %t, wrote %d bytes", i, ok, len(got))
			}
			client.Close()
			slot.Close()
		}
	})
}

// HUBEDGE-REPLAY-WRITE (#22262). Pause the first replay write. Appends are
// included before publication; shutdown, timeout, and write failure release it.
func TestEdgeReplayWriteHistory(t *testing.T) {
	rng := historyRNG(0xce19b76a7ec36bf3)
	synctest.Test(t, func(t *testing.T) {
		for i := range 128 {
			up, old := historyPair()
			c, client := historyPair()
			nc, slot := historyPair()
			notify := &notifyWriteConn{Conn: nc, entered: make(chan struct{})}
			r := &relay{client: c, up: up, kept: []byte("GET /"), writeTimeout: edgeWriteTimeout}
			done := make(chan bool, 1)
			go func() { done <- r.prime(notify) }()
			<-notify.entered
			extra := bytes.Repeat([]byte{'a'}, 1+rng.IntN(48))
			r.forward(extra)
			if r.up != up {
				t.Fatal(i, "published before first write")
			}
			switch i % 4 {
			case 0:
				r.closeAll()
			case 1:
				slot.Close()
			case 2: // Wait for the virtual write deadline.
			case 3:
				for _, chunk := range [][]byte{[]byte("GET /"), extra} {
					<-time.After(3 * r.writeTimeout / 4)
					expectBytes(t, slot, chunk)
				}
			}
			if ok := <-done; ok != (i%4 == 3) {
				t.Fatal(i, ok)
			}
			r.closeAll()
			client.Close()
			old.Close()
			slot.Close()
		}
	})
}

// HUBEDGE-HEADER-DEADLINE (#22262). A silent private peer has a bound even
// when address inspection starts first. Concurrent readers share read-ahead.
func TestEdgeHeaderDeadlineHistory(t *testing.T) {
	rng := historyRNG(0x28573f8e2eed9400)
	synctest.Test(t, func(t *testing.T) {
		src, dst := netip.MustParseAddrPort("203.0.113.8:5"), netip.MustParseAddrPort("192.0.2.1:443")
		for i := range 128 {
			a, b := net.Pipe()
			ln := SlotListener{ln: &singleConnListener{ch: make(chan net.Conn, 1), closed: make(chan struct{})}}
			ln.ln.(*singleConnListener).ch <- a
			c, err := ln.Accept()
			if err != nil || c.(interface{ NetConn() net.Conn }).NetConn() != a {
				t.Fatal(i, err)
			}
			address := make(chan net.Addr, 1)
			go func() { address <- c.RemoteAddr() }()
			synctest.Wait()
			switch i % 3 {
			case 0:
				start := time.Now()
				if (<-address).String() != ":0" || time.Since(start) != 2*time.Second {
					t.Fatal(i, "missing header limit")
				}
			case 1:
				limit := time.Now().Add(time.Millisecond)
				_ = c.SetReadDeadline(limit)
				if (<-address).String() != ":0" || time.Now() != limit {
					t.Fatal(i, "ignored caller deadline")
				}
			case 2:
				size := 2 + rng.IntN(48)
				payload := make([]byte, size)
				for j := range payload {
					payload[j] = byte(j)
				}
				go func() { _, _ = b.Write(append(proxyproto.AppendV2(nil, src, dst), payload...)) }()
				if (<-address).String() != src.String() || c.LocalAddr().String() != dst.String() {
					t.Fatal(i, "wrong endpoints")
				}
				got := make(chan byte, size)
				for range size {
					go func() {
						var p [1]byte
						_, err := io.ReadFull(c, p[:])
						if err != nil {
							t.Error(err)
						}
						got <- p[0]
					}()
				}
				data := make([]byte, size)
				for j := range data {
					data[j] = <-got
				}
				slices.Sort(data)
				if !bytes.Equal(data, payload) {
					t.Fatal(i, data)
				}
			}
			c.Close()
			b.Close()
		}
	})
}

// E4: the relay drain deadline owns established sockets in both directions, including
// a replacement socket whose first write is blocked.
func TestEdgeRelayCancellationHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for mode := range 3 {
			ctx, cancel := context.WithCancel(t.Context())
			c, client := historyPair()
			up, slot := historyPair()
			nc, replacement := historyPair()
			r := &relay{client: c, up: up}
			done := make(chan struct{})
			go func() { r.run(ctx, func() net.Conn { return nc }); close(done) }()
			switch mode {
			case 0:
				go func() { _, _ = slot.Write([]byte("reply")) }()
			case 1:
				go func() { _, _ = client.Write([]byte("GET /")) }()
			case 2:
				go func() { _, _ = client.Write([]byte("GET /")) }()
				var p [5]byte
				if _, err := io.ReadFull(slot, p[:]); err != nil {
					t.Fatal(err)
				}
				slot.Close()
			}
			synctest.Wait()
			cancel()
			<-done
			if !r.closed || r.pendingUp != nil {
				t.Fatal(mode, "returned with an owned socket")
			}
			client.Close()
			slot.Close()
			nc.Close()
			replacement.Close()
		}
	})
}

// E6. Hold the original socket's header write across two generations using
// the same pathname. A successful write must revalidate the captured process.
func TestEdgeDialGenerationHistory(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "slot-generation-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "slot.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	const port = "443"
	old, next := &proc{name: "a", sockets: map[string]string{port: path}}, &proc{name: "a", sockets: map[string]string{port: path}}
	e := historyEdge(t.Context(), old)
	e.o.HoldMax = 4 * time.Second
	header := make([]byte, 2<<20)
	done := make(chan *proc, 1)
	go func() {
		p, c := e.dialActive(port, header)
		if c != nil {
			c.Close()
		}
		done <- p
	}()
	readHeader := func() net.Conn {
		c, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(e.o.HoldMax))
		return c
	}
	c := readHeader()
	defer c.Close()
	var b [1]byte
	if _, err := io.ReadFull(c, b[:]); err != nil {
		t.Fatal(err)
	}
	e.setActive(nil)
	e.setActive(next)
	if _, err := io.CopyN(io.Discard, c, int64(len(header)-1)); err != nil {
		t.Fatal(err)
	}
	_ = ln.(*net.UnixListener).SetDeadline(time.Now().Add(e.o.HoldMax))
	c2 := readHeader()
	defer c2.Close()
	if _, err := io.CopyN(io.Discard, c2, int64(len(header))); err != nil {
		t.Fatal(err)
	}
	if got := <-done; got != next {
		t.Fatal("returned the retired process for a reused path")
	}
}
