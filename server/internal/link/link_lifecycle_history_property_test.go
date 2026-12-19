package link

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
)

func TestLinkLifecycleHistory(t *testing.T) {
	// LINK-CLOSE-CODE, #631. Let the peer observe revocation with echo traffic still in flight.
	history(t, "LINK-CLOSE-CODE", 0x90ace70ba8d25316, func(t *testing.T, r *rand.Rand) {
		node := newFakeNode(t)
		s := newTestPassive("")
		s.o.Target = node.path
		s.o.PingEvery, s.o.PingTimeout = time.Hour, time.Minute
		srv := httptest.NewServer(s)
		defer srv.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		for i := range 5 {
			token := "example-" + strconv.Itoa(i)
			s.setConfig(Passive{TokenSHA256: hashHex(token)})
			ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+ConnectorStreamPath, &websocket.DialOptions{HTTPHeader: bearer(token)})
			if err != nil {
				t.Fatal(err)
			}
			_, greeting, err := ws.Read(ctx)
			if err != nil || string(greeting) != nodeHello {
				t.Fatalf("greeting %q: %v", greeting, err)
			}
			for range 1 + r.IntN(4) {
				if err := ws.Write(ctx, websocket.MessageBinary, []byte("echo")); err != nil {
					t.Fatal(err)
				}
			}
			s.setConfig(Passive{})
			for err == nil {
				_, _, err = ws.Read(ctx)
			}
			ws.CloseNow()
			if websocket.CloseStatus(err) != 4002 {
				t.Fatalf("round %d: %v", i, err)
			}
		}
		s.handlers.Wait()
	})
	// LINK-DEFLATE, #3584/#2900. Check negotiated options as well as both decoded directions.
	history(t, "LINK-DEFLATE", 0xeace28351a178587, func(t *testing.T, r *rand.Rand) {
		for _, peer := range []websocket.CompressionMode{websocket.CompressionDisabled, websocket.CompressionContextTakeover, StreamCompression} {
			p := openStreams(t, peer, StreamCompression, 1)[0]
			if peer == websocket.CompressionDisabled && p.agreed != "" || peer != websocket.CompressionDisabled &&
				(!strings.Contains(p.agreed, "client_no_context_takeover") || !strings.Contains(p.agreed, "server_no_context_takeover")) {
				t.Fatalf("agreement %q", p.agreed)
			}
			for range 3 {
				data := bytes.Repeat([]byte{byte(r.Uint32()), 0, 0, 0}, 1+r.IntN(2100))
				a, b := carry(t, p, data)
				if !bytes.Equal(a, data) || !bytes.Equal(b, data) {
					t.Fatal("payload changed")
				}
			}
		}
	})
	// LINK-HEARTBEAT, #3927. The header and active endpoints message use the same negotiated budget.
	history(t, "LINK-HEARTBEAT", 0x5813a8de7c644498, func(t *testing.T, r *rand.Rand) {
		o := Options{PingEvery: time.Minute, PingTimeout: time.Second}
		edges := []int{-1, 0, 1, 49, 50, 4999, 5000, 60000, 600000, 600001}
		for i := range 120 {
			e, to := edges[i%len(edges)], edges[r.IntN(len(edges))]
			got := o.heartbeatOf(Message{PingMS: e, PingTimeoutMS: to})
			h1, h2, ok := pingFromHeader(fmt.Sprintf("%d %d", e, to))
			want := e > 0 && to > 0
			if ok != want || got.hub != want {
				t.Fatalf("negotiation %d %d", e, to)
			}
			if want {
				ce := time.Duration(max(50, min(600000, e))) * time.Millisecond
				ct := time.Duration(max(50, min(600000, to))) * time.Millisecond
				if got.every != ce || got.timeout != ct || h1 != ce || h2 != ct || got.check() < ct {
					t.Fatalf("budgets %v / %s,%s", got, h1, h2)
				}
			} else if got.every != o.PingEvery || got.timeout != o.PingTimeout {
				t.Fatalf("legacy budget %v", got)
			}
		}
	})
	// LINK-LATE-STREAM, #3312. Cancel a pending upgrade and observe EOF at the actual local attachment.
	history(t, "LINK-LATE-STREAM", 0x7315c4f9665c2d72, func(t *testing.T, r *rand.Rand) {
		dir, err := os.MkdirTemp("", "link-node-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		target := filepath.Join(dir, "n")
		ln, err := net.Listen("unix", target)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		canceled, stop := context.WithCancel(t.Context())
		stop()
		if err := new(link).forward(canceled, "canceled", target); !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-canceled open: %v", err)
		}
		for range 3 {
			ctx, cancel := context.WithCancel(t.Context())
			request := make(chan struct{})
			l := link{baseURL: "https://hub.example", streams: &http.Client{Transport: diagnosticTransport(func(req *http.Request) (*http.Response, error) {
				close(request)
				<-req.Context().Done()
				return nil, req.Context().Err()
			})}}
			done := make(chan error, 1)
			id := strconv.Itoa(r.IntN(100))
			go func() { done <- l.forward(ctx, id, target) }()
			node, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			<-request
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatalf("stream %s: %v", id, err)
			}
			node.SetReadDeadline(time.Now().Add(time.Second))
			n, err := node.Read(make([]byte, 1))
			node.Close()
			if n != 0 || err != io.EOF {
				t.Fatalf("abandoned node got %d, %v", n, err)
			}
			rep := reporter{st: Status{State: "connected", Conn: 2, Node: "online"}}
			rep.streamFailure(t.Context(), 1, "old connection")
			rep.streamFailure(ctx, 2, "canceled")
			if rep.st.Node != "online" || rep.st.NodeError != "" {
				t.Fatalf("stale stream changed current status: %+v", rep.st)
			}
		}
	})
	// LINK-MISSING-NODE, #1986/#4044. A missing node keeps the stable peer marker and platform advice.
	history(t, "LINK-MISSING-NODE", 0x2ac245d76b9a8741, func(t *testing.T, r *rand.Rand) {
		platforms := []string{"windows", "darwin", "linux", "other"}
		commands := []string{"persona-link install --personad", "Persona Link", "persona-link node install", "personad node --attach"}
		for i := range 48 {
			p := r.IntN(4)
			if i < 4 {
				p = i
			}
			target := fmt.Sprintf("/tmp/socket-%x", r.Uint32())
			text := nodeMissing(platforms[p], target).Error()
			if !strings.HasPrefix(text, NodeDownSelf+NodeDownMarker) || !strings.Contains(text, target) || !strings.Contains(text, commands[p]) {
				t.Fatalf("%s: %q", platforms[p], text)
			}
		}
	})
	// LINK-MODE-WATCH, #750. The first sample and subsequent file changes are relative to the selected mode.
	history(t, "LINK-MODE-WATCH", 0xf7cff19a7d2633d3, func(t *testing.T, r *rand.Rand) {
		path := filepath.Join(t.TempDir(), "link.json")
		synctest.Test(t, func(t *testing.T) {
			for i := range 12 {
				mode := []string{ModeActive, ModePassive}[r.IntN(2)]
				other := ModeActive
				if mode == ModeActive {
					other = ModePassive
				}
				initial := mode
				if i%2 == 0 {
					initial = other
				}
				if _, err := SetMode(path, initial, ""); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				go watchMode(ctx, path, mode, cancel)
				synctest.Wait()
				if (ctx.Err() != nil) != (initial != mode) {
					t.Fatalf("first observation %s/%s: %v", initial, mode, ctx.Err())
				}
				if initial == mode {
					if _, err := SetMode(path, other, ""); err != nil {
						t.Fatal(err)
					}
					<-time.After(modeCheck)
					synctest.Wait()
					if ctx.Err() == nil {
						t.Fatal("stale mode still running")
					}
				}
				cancel()
			}
		})
	})
	// LINK-PASSIVE-GENERATION, #17171. Gate the real attention body read across a credential change.
	history(t, "LINK-PASSIVE-GENERATION", 0xc84f26f68b608496, func(t *testing.T, r *rand.Rand) {
		s := newTestPassive("")
		for i := range 48 {
			token := strconv.Itoa(i)
			rev := strconv.FormatUint(r.Uint64(), 16)
			s.setConfig(Passive{TokenSHA256: hashHex(token)})
			rotate := i == 0 || r.IntN(2) == 0
			body := &hookReader{r: strings.NewReader(fmt.Sprintf(`{"rev":%q}`, rev)), before: func() {
				if rotate {
					s.setConfig(Passive{TokenSHA256: hashHex("next")})
					s.attention = &Attention{Rev: "newer"}
					s.from = "new-source"
				}
			}}
			req := httptest.NewRequest(http.MethodPost, ConnectorAttentionPath, body)
			req.Header = bearer(token)
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rotate {
				if rec.Code != 401 || s.attention.Rev != "newer" || s.from != "new-source" {
					t.Fatalf("stale generation published: %d %+v %s", rec.Code, s.attention, s.from)
				}
			} else if rec.Code != 204 || s.attention.Rev != rev {
				t.Fatalf("current generation lost: %d", rec.Code)
			}
		}
	})
	// LINK-PASSIVE-SYNC, #17235. Deliver disk commits and late pair publications in different orders.
	history(t, "LINK-PASSIVE-SYNC", 0x62b6683b4bda6bed, func(t *testing.T, r *rand.Rand) {
		s := newTestPassive("")
		var disk Config
		s.testReadConfig = func(string) (*Config, error) { return &disk, nil }
		for i := range 64 {
			old := Passive{HubID: "old", TokenSHA256: hashHex(strconv.Itoa(i)), Machine: "old-machine"}
			newer := Passive{HubID: "new", TokenSHA256: hashHex("next"), Machine: "new-machine", Code: &PairCode{SHA256: "next-invite"}}
			disk = Config{Mode: ModePassive, Passive: &newer}
			s.setConfig(old)
			s.from = "current"
			stale := i == 0 || r.IntN(2) == 0
			pub := newer
			if stale {
				pub = old
			}
			ok, _, err := s.syncFromDisk(&pairSync{paired: pub, from: "publisher"}, "")
			if err != nil || !ok || !samePassive(s.cfg, newer) || stale && s.from != "current" || !stale && s.from != "publisher" {
				t.Fatalf("round %d: %+v from %s err %v", i, s.cfg, s.from, err)
			}
		}
	})
	// LINK-PASSIVE-TIMEOUT, #1936. A complete header starts a bounded body read;
	// each connection has its own deadline. All waits here use virtual time.
	history(t, "LINK-PASSIVE-TIMEOUT", 0xc977cf508efafdd6, func(t *testing.T, r *rand.Rand) {
		synctest.Test(t, func(t *testing.T) {
			s := newTestPassive("")
			srv := s.httpServer()
			ln := &historyListener{accept: make(chan net.Conn), closed: make(chan struct{})}
			go srv.Serve(ln)
			defer srv.Close()
			for i := range 4 {
				left, right := net.Pipe()
				ln.accept <- left
				body := strings.Repeat(" ", r.IntN(32)) + "{}"
				io.WriteString(right, fmt.Sprintf("POST %s HTTP/1.1\r\nHost: example\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", ConnectorPairPath, len(body)))
				start := time.Now()
				if i%2 != 0 {
					io.WriteString(right, body)
				}
				// Send the independent healthy request while the first one is outstanding.
				a, b := net.Pipe()
				ln.accept <- a
				io.WriteString(b, "GET /absent HTTP/1.1\r\nHost: example\r\nConnection: close\r\n\r\n")
				resp, err := http.ReadResponse(bufio.NewReader(b), nil)
				if err != nil || resp.StatusCode != 404 {
					t.Fatalf("healthy request: %v %v", resp, err)
				}
				io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
				b.Close()
				_, err = io.ReadAll(right)
				right.Close()
				if err != nil {
					t.Fatal(err)
				}
				elapsed := time.Since(start)
				if (i%2 == 0 && elapsed != passiveReadTimeout) || (i%2 == 1 && elapsed >= passiveReadTimeout) {
					t.Fatalf("complete=%t elapsed=%s", i%2 != 0, elapsed)
				}
			}
		})
	})
	// LINK-READINESS, #11213/#15076/#15045. Terminal actions require both messages on the same connection.
	history(t, "LINK-READINESS", 0xe749614d7e0c130d, func(t *testing.T, r *rand.Rand) {
		for i := range 32 {
			gen := uint64(i + 1)
			s := Status{Conn: gen, Kind: KindSSH, State: "connected"}
			hub, node := false, false
			for _, e := range r.Perm(3) {
				switch e {
				case 0:
					hub = true
					s.HubName = "home"
				case 1:
					node = true
					s.Node = "online"
				case 2:
					s.Conn++
				}
				ready := sshReady(s, func(s Status) bool { return s.Conn == gen && s.State == "connected" && s.Kind == KindSSH })
				if ready != (hub && node && s.Conn == gen) {
					t.Fatalf("premature teardown %+v", s)
				}
			}
		}
	})
	// LINK-REPAIR-FOLLOW, #3312. An old run cannot write endpoints over a new pairing.
	history(t, "LINK-REPAIR-FOLLOW", 0x0c7a816d3588bdd5, func(t *testing.T, r *rand.Rand) {
		path := filepath.Join(t.TempDir(), "link.json")
		for i := range 24 {
			c := Config{Machine: "one", Token: fmt.Sprint(i), Hub: "hub", Trust: TrustSystem}
			next := c
			rotate := i == 0 || r.IntN(2) == 0
			if rotate {
				next.Token += "x"
			}
			if err := Update(path, func(f *Config) error { *f = next; return nil }); err != nil {
				t.Fatal(err)
			}
			l := link{again: make(chan struct{}, 1)}
			l.endpoints(Message{HubName: "from-old"}, &c, Options{Path: path}, &reporter{})
			got, err := Read(path)
			if err != nil || got.Token != next.Token || (len(l.again) > 0) != rotate || repaired(path, &c, true) != rotate || (got.HubName == "from-old") == rotate {
				t.Fatalf("step %d stale=%t config=%+v", i, rotate, got)
			}
		}
	})
	// LINK-STAMP, #13331/#3312. File identity includes content at equal timestamps.
	history(t, "LINK-STAMP", 0xdb8ef521d0183f39, func(t *testing.T, r *rand.Rand) {
		path := filepath.Join(t.TempDir(), "link.json")
		now := time.Unix(10, 0)
		var previous string
		var stamp fileStamp
		for i := range 32 {
			content := fmt.Sprintf(`{"hub":"%02x"}`, r.Uint32()%256)
			if i%3 == 1 {
				content = previous
			}
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, now, now); err != nil {
				t.Fatal(err)
			}
			next := stampOf(path)
			if next.Equal(stamp) != (content == previous) {
				t.Fatalf("step %d %q -> %q", i, previous, content)
			}
			previous, stamp = content, next
		}
	})
	// LINK-STATUS-ORDER, #3312. Readers observe mutations in their serialized order.
	history(t, "LINK-STATUS-ORDER", 0x7ce570aeb1eb5c8a, func(t *testing.T, r *rand.Rand) {
		for range 8 {
			n := 2 + r.IntN(10)
			var got []int
			var mu sync.Mutex
			entered, release := make(chan struct{}), make(chan struct{})
			rep := reporter{out: func(s Status) {
				if s.MeshHubs == 1 {
					close(entered)
					<-release
				}
				mu.Lock()
				got = append(got, s.MeshHubs)
				mu.Unlock()
			}}
			var wg sync.WaitGroup
			inc := func() { rep.set(func(s *Status) { s.MeshHubs++ }) }
			wg.Go(inc)
			<-entered
			for range n - 1 {
				wg.Go(inc)
			}
			close(release)
			wg.Wait()
			for i, v := range got {
				if v != i+1 {
					t.Fatalf("callback order %v", got)
				}
			}
			if len(got) != n || rep.st.MeshHubs != n {
				t.Fatal("lost final status")
			}
		}
	})
	// LINK-TLS-BUDGET, #10716/#11083. In-memory raw sockets must close on either deadline.
	history(t, "LINK-TLS-BUDGET", 0xb8d45c27a45d9788, func(t *testing.T, r *rand.Rand) {
		synctest.Test(t, func(t *testing.T) {
			for i := range 8 {
				raw, peer := net.Pipe()
				done := make(chan error, 1)
				go func() { _, err := io.Copy(io.Discard, peer); done <- err }()
				hc := tlsClient(systemTLSConfig(), func(context.Context, string, string) (net.Conn, error) { return raw, nil }, nil)
				d := dialTimeout + time.Minute
				if i%2 != 0 {
					d = time.Duration(1+r.IntN(200)) * time.Millisecond
				}
				ctx, cancel := context.WithTimeout(t.Context(), d)
				start := time.Now()
				c, err := hc.Transport.(*http.Transport).DialTLSContext(ctx, "tcp", "example.org:443")
				if c != nil || err == nil || time.Since(start) != min(d, dialTimeout) {
					t.Fatalf("d=%s elapsed=%s err=%v", d, time.Since(start), err)
				}
				if err := <-done; err != nil {
					t.Fatalf("raw socket: %v", err)
				}
				cancel()
				peer.Close()
				hc.CloseIdleConnections()
			}
		})
	})
	// LINK-TRACE, #10681/#10539. A duplicate completion cannot overwrite the first measurement or caller trace.
	history(t, "LINK-TRACE", 0x5cfab72430c26f3b, func(t *testing.T, r *rand.Rand) {
		synctest.Test(t, func(t *testing.T) {
			for range 12 {
				first := time.Duration(1+r.IntN(2000)) * time.Microsecond
				late := first + time.Millisecond
				logs := &diagnosticLines{}
				caller := 0
				ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{TLSHandshakeDone: func(tls.ConnectionState, error) { caller++ }})
				client := &http.Client{Transport: diagnosticTransport(func(req *http.Request) (*http.Response, error) {
					private := req.Context().Value(diagnosticTLSKey{}).(*httptrace.ClientTrace)
					private.TLSHandshakeStart()
					<-time.After(first)
					private.TLSHandshakeDone(tls.ConnectionState{}, nil)
					trace := httptrace.ContextClientTrace(req.Context())
					trace.GotConn(httptrace.GotConnInfo{})
					trace.TLSHandshakeStart()
					<-time.After(late)
					trace.TLSHandshakeDone(tls.ConnectionState{}, nil)
					return nil, io.EOF
				})}
				_, _, err := diagnosticDial(diagnosticContext(ctx, logs), "wss://example.org", &websocket.DialOptions{HTTPClient: client}, "control", "lan", 1)
				if err == nil || caller != 1 {
					t.Fatalf("caller count %d, err %v", caller, err)
				}
				requireDiagnostic(t, logs, "phase=upgrade", fmt.Sprintf("tls_us=%d ", first.Microseconds()))
			}
		})
	})
	// LINK-UPGRADE, #698. Both handshake indicators must match a whole token.
	history(t, "LINK-UPGRADE", 0x13e140540e6b6cd2, func(t *testing.T, r *rand.Rand) {
		options := []string{"keep-alive", " Upgrade ", "upgrader", "uPgRaDe", "x-upgrade"}
		for i := range 96 {
			req := httptest.NewRequest(http.MethodGet, ConnectorStreamPath, nil)
			ws := i%2 == 0
			if ws {
				req.Header.Set("Upgrade", "WebSocket")
			} else {
				req.Header.Set("Upgrade", "other")
			}
			upgrade := false
			for range r.IntN(6) {
				j := r.IntN(len(options))
				req.Header.Add("Connection", "keep-alive,"+options[j])
				upgrade = upgrade || j == 1 || j == 3
			}
			if isUpgrade(req) != (ws && upgrade) {
				t.Fatalf("headers %+v", req.Header)
			}
		}
	})
}

type historyListener struct {
	accept chan net.Conn
	closed chan struct{}
}

func (l *historyListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.accept:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *historyListener) Close() error   { close(l.closed); return nil }
func (l *historyListener) Addr() net.Addr { return &net.TCPAddr{} }

// Formal R08/R09. Concurrent checks share one comparison budget. Unblocked entries
// yield first under capacity pressure and all tracked state expires on schedule.
func TestPassiveAdmissionBudget(t *testing.T) {
	l := newAuthLimiter()
	l.max, l.failures = 3, 4
	now := time.Unix(1, 0)
	l.now = func() time.Time { return now }
	first := netip.MustParseAddr("192.0.2.1")
	var checks atomic.Int32
	check := func(time.Time) bool { checks.Add(1); return false }
	for i := range 3 {
		key := first
		for range i {
			key = key.Next()
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() { <-start; l.check(key, check) })
		}
		close(start)
		wg.Wait()
	}
	if checks.Load() != 12 {
		t.Fatalf("performed %d credential comparisons, want 12", checks.Load())
	}
	for i := range 32 {
		l.check(netip.AddrFrom4([4]byte{198, 51, 100, byte(i)}), check)
	}
	if len(l.buckets) != 3 || checks.Load() != 12+32 {
		t.Fatalf("tracked %d comparisons %d", len(l.buckets), checks.Load())
	}
	// The first miss displaced the oldest of three blocks. Later misses recycle the pending entry.
	for ip := first.Next(); ip != first.Next().Next().Next(); ip = ip.Next() {
		if wait, _ := l.check(ip, nil); wait != l.block {
			t.Fatalf("%v wait %s", ip, wait)
		}
	}
	now = now.Add(l.block)
	if wait, ok := l.check(first, func(time.Time) bool { return true }); wait != 0 || !ok {
		t.Fatal("expired source still blocked")
	}
}

// Formal P22. The initial admission and the locked redemption straddle expiration.
func TestPassivePairUsesCommitClock(t *testing.T) {
	for _, offset := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
		path := testPassivePath(t)
		s := newTestPassive(path)
		expiry := time.Unix(20, 0).UTC()
		if err := Update(path, func(c *Config) error {
			c.Passive.Code = &PairCode{SHA256: hashHex("code"), Expires: expiry}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		calls := 0
		s.lim.now = func() time.Time {
			calls++
			if calls == 1 {
				return expiry.Add(-time.Second)
			}
			return expiry.Add(offset)
		}
		rec := s.testRequest(http.MethodPost, ConnectorPairPath, "192.0.2.1:1234", "", nil, pairRequest{Code: "code", Token: tokenA, Machine: "example"})
		c, err := Read(path)
		if err != nil {
			t.Fatal(err)
		}
		if offset < 0 {
			if rec.Code != 200 || c.Passive.PairedAt == nil || !c.Passive.PairedAt.Equal(expiry.Add(offset)) {
				t.Fatalf("commit time %+v: %d", c.Passive, rec.Code)
			}
		} else if rec.Code != 401 || c.Passive.Code == nil || c.Passive.Paired() {
			t.Fatalf("expired invitation accepted at %s", offset)
		}
	}
}

// Formal R18. The pinned public client refuses a plaintext origin before any request reaches it.
func TestPinnedRequiresHTTPS(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	var accepted atomic.Int32
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			accepted.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	client := Pinned("example")
	defer client.CloseIdleConnections()
	resp, err := client.Get(srv.URL)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || requests.Load() != 0 || accepted.Load() != 0 {
		t.Fatalf("plaintext origin: requests=%d err=%v", requests.Load(), err)
	}
}

func TestConcurrentStreamOpens(t *testing.T) {
	for _, mode := range []string{ModeActive, ModePassive} {
		t.Run(mode, func(t *testing.T) {
			node := newFakeNode(t)
			var open func(int) *websocket.Conn
			if mode == ModePassive {
				c := startConnector(t, node.path, Options{})
				fp, code := c.invite(t)
				h := hubFor(t, c.addr, fp)
				requireEqual(t, h.pair(code, tokenA).status, http.StatusOK)
				open = func(int) *websocket.Conn {
					ws, _, err := h.stream(tokenA)
					requireNoError(t, err)
					return ws
				}
			} else {
				h := newSSHTestHub(t, "")
				path := newConfigPath(t)
				saveTestConfig(t, path, Config{Machine: "example", Token: "jd_ssh", FP: h.pin, Endpoints: []Endpoint{{URL: h.srv.URL}}})
				cancel, done := startTestRun(Options{Path: path, Target: node.path})
				t.Cleanup(func() { cancel(); <-done })
				ctrl := receiveWithin(t, h.links, 5*time.Second, "no control link")
				open = func(i int) *websocket.Conn {
					sendJSON(t, ctrl.conn, fmt.Sprintf(`{"type":"open","id":"s%d"}`, i))
					return receiveWithin(t, h.streams, 5*time.Second, "missing stream")
				}
			}
			var first *websocket.Conn
			for i := range 66 {
				if i == 65 {
					requireNoError(t, first.Close(websocket.StatusNormalClosure, "done"))
				}
				ws := open(i)
				t.Cleanup(func() { ws.CloseNow() })
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				_, greeting, err := ws.Read(ctx)
				cancel()
				requireNoError(t, err)
				requireEqual(t, string(greeting), nodeHello)
				if i == 0 {
					first = ws
				}
			}
		})
	}
}

// The half-close lets a resident process send a final response after reading EOF.
func TestBridgeDrainsFinalReply(t *testing.T) {
	dir, err := os.MkdirTemp("", "link-bridge-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "node")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	node, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	for _, c := range []net.Conn{client, node} {
		c.SetDeadline(time.Now().Add(2 * time.Second))
	}
	done := make(chan error, 1)
	go func() {
		data, err := io.ReadAll(node)
		if err == nil {
			_, err = node.Write(append([]byte("reply: "), data...))
		}
		node.Close()
		done <- err
	}()
	var reply bytes.Buffer
	bridgeNode(client, struct {
		io.Reader
		io.Writer
	}{strings.NewReader("message"), &reply})
	if err := <-done; err != nil || reply.String() != "reply: message" {
		t.Fatalf("reply %q: %v", reply.String(), err)
	}
}

func TestSourceWindowStartsOnFailure(t *testing.T) {
	l := newAuthLimiter()
	l.max, l.failures = 2, 2
	now := time.Unix(1, 0)
	l.now = func() time.Time { return now }
	ok := func(time.Time) bool { return true }
	bad := func(time.Time) bool { return false }
	key := netip.MustParseAddr("192.0.2.8")
	l.check(key, bad)
	l.check(key, bad)
	l.check(key.Next(), ok)
	now = now.Add(l.window - time.Second)
	l.check(key.Next(), bad)
	now = now.Add(time.Second)
	l.check(key.Next(), bad)
	if wait, _ := l.check(key.Next(), nil); wait != l.block {
		t.Fatalf("source block duration %s", wait)
	}
}

func TestPinRequiresCanonicalEncoding(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	cert := srv.Certificate()
	pin := Pin(cert)
	state := tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}}
	if err := pinnedTLSConfig(pin).VerifyConnection(state); err != nil {
		t.Fatal(err)
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	noncanonical := pin[:len(pin)-1] + string(alphabet[strings.IndexByte(alphabet, pin[len(pin)-1])+1])
	for _, bad := range []string{"", pin + "=", pin + "\n", noncanonical, pin[:4] + "\n" + pin[5:]} {
		if err := pinnedTLSConfig(bad).VerifyConnection(state); !errors.Is(err, errPin) {
			t.Fatalf("noncanonical pin returned %v", err)
		}
	}
}
