package link

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/osproc"
)

type handoffUpgradeWriter struct {
	http.ResponseWriter
	beforeUpgrade func()
}

func (w handoffUpgradeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w handoffUpgradeWriter) WriteHeader(code int) {
	if code == http.StatusSwitchingProtocols {
		w.beforeUpgrade()
	}
	w.ResponseWriter.WriteHeader(code)
}

func serveDirectHandoffLink(t *testing.T, hub *sshTestHub, w http.ResponseWriter, r *http.Request, onAccept func(*websocket.Conn), onEnd func()) {
	t.Helper()
	if r.Header.Get("Authorization") != "Bearer jd_ssh" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	if onAccept != nil {
		onAccept(c)
	}
	if onEnd != nil {
		defer onEnd()
	}
	var hello Message
	if _, b, err := c.Read(r.Context()); err != nil || json.Unmarshal(b, &hello) != nil || hello.Type != "hello" {
		return
	}
	if err := c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"endpoints","hub_name":"home"}`)); err != nil {
		return
	}
	if err := c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"node","online":true}`)); err != nil {
		return
	}
	hc := sshHubConn{hello: hello, conn: c, ended: make(chan struct{})}
	hub.links <- hc
	for {
		if _, _, err := c.Read(context.Background()); err != nil {
			close(hc.ended)
			return
		}
	}
}

func writeDirectHandoffConfig(t *testing.T, hub *sshTestHub, direct *httptest.Server) string {
	t.Helper()
	path := newConfigPath(t)
	saveTestConfig(t, path, Config{
		Hub: "h1", Machine: "laptop", FP: hub.pin, Token: "jd_ssh",
		Endpoints: []Endpoint{{URL: direct.URL, Kind: "lan"}},
		SSH:       &SSH{Server: "user@example.com", Target: hub.target, Always: false},
	})
	return path
}

func startHandoffRun(path, bin string, logf func(string, ...any)) (chan Status, context.CancelFunc, <-chan struct{}) {
	return startReportingRun(Options{Path: path, SSHBin: bin, PairCheck: 30 * time.Millisecond,
		DirectRetryEvery: 40 * time.Millisecond, Logf: logf}, 128)
}

func stopDirectHandoffRun(t *testing.T, cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("link Run did not stop")
	}
}

func TestDirectRecoveryKeepsSSHWhenWebSocketFails(t *testing.T) {
	ssh := newSSHHarness(t)
	hub := newSSHTestHub(t, "")
	var health, refused atomic.Int32
	refusedRequest := make(chan struct{}, 16)
	direct := newHandoffServer(t, hub, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/health":
			health.Add(1)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case Path:
			refused.Add(1)
			refusedRequest <- struct{}{}
			http.Error(w, "websocket route unavailable", http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	})
	requireThat(t, pinOf(direct) == hub.pin, "direct endpoint does not have the pinned hub key")
	path := writeDirectHandoffConfig(t, hub, direct)
	status, cancel, done := startHandoffRun(path, ssh.bin, nil)
	t.Cleanup(func() { stopDirectHandoffRun(t, cancel, done) })
	waitFor(t, status, connectedVia(KindSSH))
	sshLink := <-hub.links

	// The initial direct failure happened before SSH started. Require two more refused WebSocket requests from the
	// periodic recovery probes; neither may displace the one working SSH process and link.
	wantRefused := refused.Load() + 2
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for refused.Load() < wantRefused {
		select {
		case <-refusedRequest:
		case <-sshLink.ended:
			t.Fatalf("healthy endpoint with a broken WebSocket route displaced SSH (health=%d, refused=%d)", health.Load(), refused.Load())
		case <-timer.C:
			t.Fatalf("direct recovery did not make repeated WebSocket attempts (health=%d, refused=%d)", health.Load(), refused.Load())
		}
	}
	requireOpen(t, sshLink.ended, "working SSH link ended after a direct WebSocket failure")
	got := len(ssh.runs())
	requireThat(t, got == 1, "SSH process count = %d, want 1", got)
}

func TestDirectRecoveryAdoptsAcceptedSocket(t *testing.T) {
	ssh := newSSHHarness(t)
	hub := newSSHTestHub(t, "")
	var allow atomic.Bool
	var dialed, accepted atomic.Int32
	var oldEndedBeforeAccept atomic.Bool
	dialStarted := make(chan struct{}, 1)
	releaseAccept := make(chan struct{})
	acceptedConn := make(chan *websocket.Conn, 1)
	release := sync.OnceFunc(func() { close(releaseAccept) })
	var sshLink sshHubConn
	direct := newHandoffServer(t, hub, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == Path {
			if !allow.Load() {
				http.Error(w, "websocket route unavailable", http.StatusServiceUnavailable)
				return
			}
			dialed.Add(1)
			trySend(dialStarted, struct{}{})
			<-releaseAccept
			// After the 101 is written the client can adopt the socket and close SSH
			// while this handler is still returning from websocket.Accept.
			upgrade := handoffUpgradeWriter{ResponseWriter: w, beforeUpgrade: func() {
				select {
				case <-sshLink.ended:
					oldEndedBeforeAccept.Store(true)
				default:
				}
			}}
			serveDirectHandoffLink(t, hub, upgrade, r, func(c *websocket.Conn) {
				accepted.Add(1)
				acceptedConn <- c
			}, nil)
			return
		}
		hub.srv.Config.Handler.ServeHTTP(w, r)
	})
	path := writeDirectHandoffConfig(t, hub, direct)
	status, cancel, done := startHandoffRun(path, ssh.bin, nil)
	t.Cleanup(func() {
		release()
		stopDirectHandoffRun(t, cancel, done)
	})
	waitFor(t, status, connectedVia(KindSSH))
	sshLink = <-hub.links
	allow.Store(true)
	receiveWithin(t, dialStarted, 5*time.Second, "direct recovery did not dial the WebSocket")
	requireOpen(t, sshLink.ended, "working SSH link ended before the direct WebSocket was accepted")
	release()
	waitFor(t, status, func(s Status) bool {
		return s.State == "connected" && s.Kind == "lan" && s.Address == direct.URL
	})
	// The connected status is published by the client. Join the server-side
	// observations before asserting which connection sent the hello.
	directLink := receiveWithin(t, hub.links, 5*time.Second, "adopted direct socket did not serve its hello")
	select {
	case c := <-acceptedConn:
		requireThat(t, directLink.conn == c, "hello arrived on a different socket than the accepted direct candidate")
	case <-time.After(5 * time.Second):
		t.Fatal("direct candidate was not accepted")
	}
	requireEqual(t, dialed.Load(), 1)
	requireEqual(t, accepted.Load(), 1)
	requireThat(t, !oldEndedBeforeAccept.Load(), "working SSH link ended before the direct WebSocket was accepted")
	requireEqual(t, directLink.hello.Address, direct.URL)
	receiveWithin(t, sshLink.ended, 5*time.Second, "SSH link stayed open after direct recovery")
	requireEqual(t, len(ssh.runs()), 1)
}

func TestDirectRecoveryCancellationClosesUnadoptedCandidate(t *testing.T) {
	ssh := newSSHHarness(t)
	hub := newSSHTestHub(t, "")
	var allow atomic.Bool
	var accepted atomic.Int32
	acceptedCh := make(chan struct{}, 1)
	candidateEnded := make(chan struct{}, 1)
	direct := newHandoffServer(t, hub, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == Path {
			if !allow.Load() {
				http.Error(w, "websocket route unavailable", http.StatusServiceUnavailable)
				return
			}
			serveDirectHandoffLink(t, hub, w, r, func(*websocket.Conn) {
				accepted.Add(1)
				acceptedCh <- struct{}{}
			}, func() { candidateEnded <- struct{}{} })
			return
		}
		hub.srv.Config.Handler.ServeHTTP(w, r)
	})
	path := writeDirectHandoffConfig(t, hub, direct)
	handoffStarted := make(chan struct{})
	releaseHandoff := make(chan struct{})
	var handoffOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseHandoff) }) }
	status, cancel, done := startHandoffRun(path, ssh.bin, func(format string, args ...any) {
		if strings.Contains(fmt.Sprintf(format, args...), "direct hub reachable again") {
			handoffOnce.Do(func() {
				close(handoffStarted)
				<-releaseHandoff
			})
		}
	})
	t.Cleanup(func() {
		release()
		stopDirectHandoffRun(t, cancel, done)
	})
	waitFor(t, status, connectedVia(KindSSH))
	sshLink := <-hub.links
	allow.Store(true)
	receiveWithin(t, handoffStarted, 5*time.Second, "direct candidate did not reach the handoff")
	select {
	case <-acceptedCh:
	case <-time.After(5 * time.Second):
		t.Fatalf("direct candidate was not accepted before the handoff (accepted=%d)", accepted.Load())
	}
	got := accepted.Load()
	requireThat(t, got == 1, "accepted direct candidates at handoff = %d, want 1", got)
	requireOpen(t, sshLink.ended, "SSH link ended before the winning direct candidate was handed off")
	cancel()
	release()
	receiveWithin(t, done, 5*time.Second, "Run did not stop after cancellation during direct handoff")
	receiveWithin(t, candidateEnded, 5*time.Second, "unadopted winning direct candidate leaked after cancellation")
	receiveWithin(t, sshLink.ended, 5*time.Second, "cancellation did not close the SSH link")
	runs := ssh.runs()
	requireEqual(t, len(runs), 1)
	for _, run := range ssh.allRuns() {
		waitCondition(t, 5*time.Second, "SSH process cleanup after cancelled handoff", func() bool {
			return !osproc.AliveMine(run.PID)
		})
	}
}

type reviewBlockingIdleTransport struct {
	started chan struct{}
	release chan struct{}
}

func (t *reviewBlockingIdleTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, context.Canceled
}

func (t *reviewBlockingIdleTransport) CloseIdleConnections() {
	close(t.started)
	<-t.release
}

func TestReviewDirectWinnerIsNotOrphanedWhenOldReadAlreadyReturned(t *testing.T) {
	hub := newSSHTestHub(t, "")
	directAccepted := make(chan *websocket.Conn, 1)
	directEnded := make(chan struct{}, 1)
	direct := newHandoffServer(t, hub, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != Path {
			http.NotFound(w, r)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		directAccepted <- c
		if _, _, err := c.Read(context.Background()); err != nil {
			directEnded <- struct{}{}
		}
	})
	t.Cleanup(func() {
		select {
		case c := <-directAccepted:
			c.CloseNow()
		default:
		}
	})

	path := writeDirectHandoffConfig(t, hub, direct)
	cfg, err := Load(path)
	requireNoError(t, err)
	oldServerConn := make(chan *websocket.Conn, 1)
	oldServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		oldServerConn <- c
		_, _, _ = c.Read(context.Background())
	}))
	t.Cleanup(oldServer.Close)
	oldClient, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(oldServer.URL, "http")+Path, nil)
	requireNoError(t, err)
	t.Cleanup(func() { _ = oldClient.CloseNow() })
	oldPeer := <-oldServerConn

	transport := &reviewBlockingIdleTransport{started: make(chan struct{}), release: make(chan struct{})}
	old := &link{
		conn:    oldClient,
		ep:      Endpoint{Kind: KindSSH},
		streams: &http.Client{Transport: transport},
		token:   cfg.Token,
	}
	logStarted := make(chan struct{})
	releaseLog := make(chan struct{})
	var logOnce, cleanupOnce sync.Once
	releaseLogFn := func() { logOnce.Do(func() { close(releaseLog) }) }
	releaseCleanupFn := func() { cleanupOnce.Do(func() { close(transport.release) }) }
	t.Cleanup(releaseLogFn)
	t.Cleanup(releaseCleanupFn)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	type serveResult struct {
		handoff *directHandoff
		err     error
	}
	serveDone := make(chan serveResult, 1)
	published := make(chan *directHandoff, 1)
	go func() {
		handoff, err := old.serve(ctx, cfg, Options{
			Path:             path,
			PingEvery:        time.Hour,
			PingTimeout:      time.Second,
			PairCheck:        time.Hour,
			DirectRetryEvery: 10 * time.Millisecond,
			directReady:      published,
			Logf: func(format string, args ...any) {
				if strings.Contains(format, "direct hub reachable again") {
					close(logStarted)
					<-releaseLog
				}
			},
		}, &reporter{}, nil)
		serveDone <- serveResult{handoff: handoff, err: err}
	}()

	receiveWithin(t, logStarted, 5*time.Second, "direct candidate did not reach the handoff")
	oldPeer.CloseNow()
	select {
	case <-transport.started:
		// The read loop has already selected a nil handoff and is in serve's defers.
	case <-time.After(5 * time.Second):
		t.Fatal("old link did not enter cleanup")
	}
	releaseLogFn()
	select {
	case handoff := <-published:
		// The candidate was published after the read loop returned. Put it back so serve's cleanup must reclaim it.
		published <- handoff
	case <-time.After(5 * time.Second):
		t.Fatal("direct candidate was not published after the read loop returned")
	}
	releaseCleanupFn()

	result := receiveWithin(t, serveDone, 5*time.Second, "old link serve did not return")
	if result.handoff != nil {
		result.handoff.candidate.closeNow()
		t.Fatal("interleaving unexpectedly returned a handoff")
	}
	select {
	case <-directEnded:
		// The candidate was reclaimed.
	case <-time.After(100 * time.Millisecond):
		t.Fatal("accepted direct candidate was orphaned after the old read loop returned a nil handoff")
	}
}

func newHandoffServer(t *testing.T, hub *sshTestHub, handle http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewUnstartedServer(handle)
	s.TLS = hub.srv.TLS.Clone()
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}
