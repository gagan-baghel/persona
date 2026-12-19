package tunnel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"
)

func publicFixture(n uint64) string { return fmt.Sprintf("nodekey:%064x", n) }

type historyConn struct {
	net.Conn
	closes atomic.Int32
}

func (c *historyConn) Close() error { c.closes.Add(1); return nil }

func TestTunnelHistory(t *testing.T) {
	t.Run("TUNNEL-AUTHORIZED-IDENTITY", func(t *testing.T) { // 2533596df5b8
		rng := rand.New(rand.NewPCG(0x8346b89c4c9022f9, 1))
		p := nodeKeyFile(t, 7)
		if _, err := LoadNodeKey(p); err == nil {
			t.Fatal("accepted empty allowlist")
		}
		var expected []key.NodePublic
		for i := 0; i < 12; i++ {
			h := publicFixture(rng.Uint64())
			var pk key.NodePublic
			if err := pk.UnmarshalText([]byte(h)); err != nil {
				t.Fatal(err)
			}
			expected = append(expected, pk)
			for range 2 {
				if _, err := InitNodeKey(t.Context(), p, h, ""); err != nil {
					t.Fatal(err)
				}
			}
			k, err := LoadNodeKey(p)
			if err != nil {
				t.Fatal(err)
			}
			s := k.Server(nil)
			if !slices.Equal(s.AllowedClients, expected) || len(s.ServedTCPPorts) != 1 || s.ServedTCPPorts[0].First != NodePort || s.ServedTCPPorts[0].Last != UploadPort {
				t.Fatalf("authorization changed at step %d", i)
			}
			k.Hubs[0] = key.NodePublic{}
			if !slices.Equal(s.AllowedClients, expected) {
				t.Fatal("live allowlist aliases configuration")
			}
		}
	})
	t.Run("TUNNEL-STABLE-ADDRESS", func(t *testing.T) { // 2533596df5b8
		rng := rand.New(rand.NewPCG(0xeebc45f1fc2adbfd, 1))
		for range 8 {
			region := 1 + rng.IntN(100)
			p := nodeKeyFile(t, region)
			var before NodeKey
			if err := readJSON(p, &before); err != nil {
				t.Fatal(err)
			}
			// A stored region must make relay discovery unnecessary, even while offline.
			before.DERPMapURL = "://unavailable"
			if err := publishKey(p, &before, os.Rename); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				if _, err := InitNodeKey(t.Context(), p, publicFixture(rng.Uint64()), ""); err != nil {
					t.Fatal(err)
				}
				fresh, err := LoadNodeKey(p)
				if err != nil {
					t.Fatal(err)
				}
				ci, err := tailcat.ParseAddr(fresh.Addr())
				if err != nil || int(ci.RegionID) != region || len(ci.Region) != 0 || fresh.Addr() != before.Addr() {
					t.Fatal("restart changed advertised identity")
				}
			}
		}
	})
	for _, tc := range []struct {
		id    string
		reset bool
		seed  uint64
	}{
		{"TUNNEL-DIALER-CLOSE", false, 0x58bacb9d517d9a8e}, // e73ce2c25dab
		{"TUNNEL-RESET", true, 0x08ccac86d6151444},         // e73ce2c25dab
	} {
		t.Run(tc.id, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rng := rand.New(rand.NewPCG(tc.seed, 1))
				for n := 1; n <= 5; n++ {
					old, fresh := new(fakeTunnelClient), new(fakeTunnelClient)
					created := 0
					d := Dialer{newClient: func(tailcat.Addr) tunnelClient {
						created++
						if created == 1 {
							return old
						}
						return fresh
					}}
					entered := make(chan struct{}, n)
					gates := make([]chan struct{}, n)
					wires := make([]historyConn, n)
					old.onDial = func(ctx context.Context, p uint16) (net.Conn, error) {
						entered <- struct{}{}
						<-ctx.Done()
						<-gates[p]
						return &wires[p], nil
					}
					results := make(chan error, n)
					for i := range n {
						gates[i] = make(chan struct{})
						go func() {
							c, err := d.Dial(t.Context(), "node", uint16(i))
							if c != nil {
								err = errors.New("transferred retired stream")
							}
							results <- err
						}()
					}
					for range n {
						<-entered
					}
					if tc.reset {
						d.Reset("node")
						if _, err := d.Path(t.Context(), "node"); err != nil {
							t.Fatal("replacement unavailable", err)
						}
					} else {
						d.Close()
						if _, err := d.Path(t.Context(), "node"); !errors.Is(err, net.ErrClosed) {
							t.Fatal("close reopened backend", err)
						}
					}
					for j, i := range rng.Perm(n) {
						close(gates[i])
						if err := <-results; !errors.Is(err, net.ErrClosed) {
							t.Fatal(err)
						}
						if wires[i].closes.Load() != 1 || old.closeWhileAct || (old.closeCalls == 1) != (j == n-1) {
							t.Fatal("invalid retirement order", n, j)
						}
					}
					d.Close()
					d.Close()
					if old.closeCalls != 1 || tc.reset && (created != 2 || fresh.closeCalls != 1) || !tc.reset && created != 1 {
						t.Fatal("backend lifetime", created)
					}
				}
			})
		})
	}
	t.Run("TUNNEL-SHUTDOWN-ORDER", func(t *testing.T) { // 2533596df5b8
		// The node owns the tailcat server's teardown. Check the actual registered
		// defers: listener close, TCP drain, endpoint close when unwound.
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "node", "netdiag", "tailcat.go"), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != "serveTailcatOnce" {
				continue
			}
			for _, stmt := range fn.Body.List {
				d, ok := stmt.(*ast.DeferStmt)
				if !ok {
					continue
				}
				ast.Inspect(d.Call, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok {
						return true
					}
					id, ok := sel.X.(*ast.Ident)
					if !ok {
						return true
					}
					if id.Name == "s" && (sel.Sel.Name == "DrainTCP" || sel.Sel.Name == "Close") || id.Name == "up" && sel.Sel.Name == "Close" {
						order = append(order, id.Name+"."+sel.Sel.Name)
					}
					return true
				})
			}
		}
		slices.Reverse(order)
		if !slices.Equal(order, []string{"up.Close", "s.DrainTCP", "s.Close"}) {
			t.Fatalf("node teardown order %v", order)
		}
		// A clean retirement releases a pending path probe immediately. With
		// silent loss its caller's deadline still bounds the probe.
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(0xa8c32dcabe139ad7, 1))
			for i := 0; i < 12; i++ {
				entered := make(chan struct{})
				d := Dialer{newClient: func(tailcat.Addr) tunnelClient {
					return &fakeTunnelClient{onPath: func(ctx context.Context) (string, error) {
						close(entered)
						<-ctx.Done()
						return "", ctx.Err()
					}}
				}}
				budget := time.Duration(1+rng.IntN(20)) * time.Second
				ctx, cancel := context.WithTimeout(t.Context(), budget)
				start := time.Now()
				done := make(chan error, 1)
				go func() { _, err := d.Path(ctx, "node"); done <- err }()
				<-entered
				if i%2 == 0 {
					d.Close()
				}
				err := <-done
				if i%2 == 0 && (!errors.Is(err, net.ErrClosed) || time.Since(start) >= budget) || i%2 != 0 && (!errors.Is(err, context.DeadlineExceeded) || time.Since(start) != budget) {
					t.Fatalf("probe lifetime %s: %v", time.Since(start), err)
				}
				cancel()
				d.Close()
			}
		})
	})
	t.Run("TUNNEL-SINGLE-GZIP", func(t *testing.T) { // 2533596df5b8
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(0x039893cf854eb505, 1))
			for i := 0; i < 12; i++ {
				data := make([]byte, 1+rng.IntN(2048))
				for j := range data {
					data[j] = byte(rng.Uint32())
				}
				digest := sha256.Sum256(data)
				var frame bytes.Buffer
				var received stagedBuffer
				z, err := gzip.NewWriterLevel(&frame, []int{gzip.NoCompression, gzip.BestSpeed, gzip.DefaultCompression}[i%3])
				if err != nil {
					t.Fatal(err)
				}
				z.Write(data)
				if err := z.Close(); err != nil {
					t.Fatal(err)
				}
				client, server := net.Pipe()
				_ = client.SetDeadline(time.Now().Add(2 * time.Second))
				done := make(chan struct{})
				go func() {
					defer close(done)
					receiveUpload(server, new(sync.Mutex), time.Second, func(r *bufio.Reader) error {
						zr, err := gzip.NewReader(r)
						if err != nil {
							return err
						}
						defer zr.Close()
						return receiveBinary(zr, &received, int64(len(data)), digest[:])
					}, nil)
				}()
				for frame.Len() > 0 {
					if _, err := client.Write(frame.Next(1 + rng.IntN(90))); err != nil {
						t.Fatal(err)
					}
				}
				// Wait for the receipt while the sending side is still open.
				var reply uploadReply
				if err := json.NewDecoder(client).Decode(&reply); err != nil || !reply.OK {
					t.Fatal("missing receipt", err, reply.Error)
				}
				client.Close()
				<-done
				if !bytes.Equal(data, received.Bytes()) {
					t.Fatal("member content changed")
				}
			}
		})
	})
	t.Run("TUNNEL-UPLOAD-COMPLETION", func(t *testing.T) { // 2533596df5b8
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(0x3ed447b7dedc5132, 1))
			for range 12 {
				client, server := net.Pipe()
				events := make(chan string, 5)
				install := func(*bufio.Reader) error {
					events <- "installed"
					return nil
				}
				go receiveUpload(&receiptConn{server, events}, new(sync.Mutex), time.Second, install, func() { events <- "stop" })
				if <-events != "installed" {
					t.Fatal("install did not finish first")
				}
				synctest.Wait()
				if len(events) != 0 {
					t.Fatal("stopped before receipt was consumed")
				}
				want := "{\"ok\":true}\n"
				var read strings.Builder
				for read.Len() < len(want) {
					buf := make([]byte, 1+rng.IntN(len(want)-read.Len()))
					if _, err := io.ReadFull(client, buf); err != nil {
						t.Fatal(err)
					}
					read.Write(buf)
				}
				for _, wantEvent := range []string{"written", "fin", "stop", "closed"} {
					if got := <-events; got != wantEvent {
						t.Fatalf("got %s, want %s", got, wantEvent)
					}
				}
				client.Close()
				if read.String() != want {
					t.Fatal("incomplete receipt", read.String())
				}
			}
		})
	})
	t.Run("TUNNEL-UPLOAD-LINE", func(t *testing.T) { // e73ce2c25dab
		rng := rand.New(rand.NewPCG(0xd68ee81514e3985e, 1))
		for _, limit := range []int{1, 16, 63, 4096, maxHeaderBytes} {
			for delta := -1; delta <= 1; delta++ {
				size := max(1, limit+delta)
				line := strings.Repeat("x", size-1) + "\n"
				for range 6 {
					r := bufio.NewReaderSize(strings.NewReader(line+"payload"), 16+rng.IntN(300))
					got, err := readLineLimited(r, limit)
					if size > limit {
						if !errors.Is(err, errLineTooLong) {
							t.Fatal("accepted long line", limit, size)
						}
						continue
					}
					if err != nil || string(got) != line {
						t.Fatal("line boundary", limit, size, err)
					}
					tail, err := io.ReadAll(r)
					if err != nil || string(tail) != "payload" {
						t.Fatal("lost tail", limit)
					}
				}
			}
		}
	})
	t.Run("TUNNEL-UPLOAD-REFUSAL", func(t *testing.T) { // 1218423885b7, e73ce2c25dab
		p := filepath.Join(t.TempDir(), "fixture")
		rng := rand.New(rand.NewPCG(0xa83efefe719da093, 1))
		data := make([]byte, 16<<10)
		for i := range data {
			data[i] = byte(rng.Uint32())
		}
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		synctest.Test(t, func(t *testing.T) {
			for i := 0; i < 12; i++ {
				a, b := net.Pipe()
				c := &writeFailTrackingConn{Conn: a, readEntered: make(chan struct{})}
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
				done := make(chan error, 1)
				go func() { done <- Upload(ctx, c, p) }()
				<-c.readEntered
				if i > 0 {
					if _, err := io.CopyN(io.Discard, b, int64(1+rng.IntN(128))); err != nil {
						t.Fatal(err)
					}
				}
				byCancel := i%4 == 3
				if byCancel {
					cancel()
				} else {
					writeReply(b, errors.New("fixture refusal"))
				}
				err := <-done
				if err == nil || byCancel && !errors.Is(err, context.Canceled) || !byCancel && err.Error() != "fixture refusal" || c.activeReads.Load() != 0 {
					t.Fatalf("joined refusal %d: %v", i, err)
				}
				cancel()
				a.Close()
				b.Close()
			}
		})
	})
}

type receiptConn struct {
	net.Conn
	events chan<- string
}

func (c *receiptConn) Write(p []byte) (int, error) {
	n, e := c.Conn.Write(p)
	c.events <- "written"
	return n, e
}
func (c *receiptConn) CloseWrite() error { c.events <- "fin"; return nil }
func (c *receiptConn) Close() error {
	err := c.Conn.Close()
	c.events <- "closed"
	return err
}

// T2/R05: independent processes must merge their registrations into one identity.
func TestConcurrentNodeKeyWriters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tailcat.json")
	// The saved relay region needs no network. The competing initializers
	// must also agree on the newly created key and PSK.
	if err := publishKey(p, &NodeKey{RegionID: 7}, os.Rename); err != nil {
		t.Fatal(err)
	}
	type child struct {
		cmd   *exec.Cmd
		start io.WriteCloser
		ready *bufio.Reader
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var children []child
	for i := range 4 {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNodeKeyWriterProcess$")
		cmd.Env = append(os.Environ(), "PERSONA_TEST_KEY_PATH="+p, "PERSONA_TEST_KEY_HUB="+publicFixture(uint64(i+1)), "GORACE=atexit_sleep_ms=0")
		start, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		children = append(children, child{cmd, start, bufio.NewReader(out)})
	}
	for _, c := range children {
		line, err := c.ready.ReadString('\n')
		if err != nil || line != "ready\n" {
			t.Fatal("writer startup", err)
		}
	}
	for _, c := range children {
		c.start.Close()
	}
	var identities []string
	for _, c := range children {
		digest, err := c.ready.ReadString('\n')
		if err != nil {
			t.Fatal("writer did not return its identity digest", err)
		}
		identities = append(identities, digest)
		if err := c.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	k, err := LoadNodeKey(p)
	if err != nil || len(k.Hubs) != len(children) {
		t.Fatal("lost a concurrent registration", err)
	}
	wantDigest := fmt.Sprintf("%x\n", sha256.Sum256([]byte(k.Addr())))
	for _, digest := range identities {
		if digest != wantDigest {
			t.Fatal("writer received a superseded identity")
		}
	}
	for i := range children {
		var pk key.NodePublic
		_ = pk.UnmarshalText([]byte(publicFixture(uint64(i + 1))))
		if !slices.Contains(k.Hubs, pk) {
			t.Fatal("missing registration", i)
		}
	}
}

func TestNodeKeyWriterProcess(t *testing.T) {
	p := os.Getenv("PERSONA_TEST_KEY_PATH")
	if p == "" {
		return
	}
	fmt.Fprintln(os.Stdout, "ready")
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
	k, err := InitNodeKey(t.Context(), p, os.Getenv("PERSONA_TEST_KEY_HUB"), "")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(os.Stdout, "%x\n", sha256.Sum256([]byte(k.Addr())))
}
