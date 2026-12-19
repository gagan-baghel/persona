package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/rpc"
)

// signal wakes the waiters of a test's counts: more is closed at the next change.
type signal struct {
	mu   sync.Mutex
	more chan struct{}
}

func (s *signal) changed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.more != nil {
		close(s.more)
		s.more = nil
	}
}

// until returns once done says so, looking again at each change; it fails the test after within.
func (s *signal) until(t *testing.T, what string, within time.Duration, done func() bool) {
	t.Helper()
	deadline := time.NewTimer(within)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		if s.more == nil {
			s.more = make(chan struct{})
		}
		more := s.more
		s.mu.Unlock()
		if done() {
			return
		}
		select {
		case <-more:
		case <-deadline.C:
			t.Fatalf("%s: not within %s", what, within)
		}
	}
}

// events counts something a test waits for: dials, tries, probes.
type events struct {
	signal
	n atomic.Int32
}

func (e *events) add() {
	e.n.Add(1)
	e.changed()
}

func (e *events) count() int { return int(e.n.Load()) }

// waitFor returns once there were n of them.
func (e *events) waitFor(t *testing.T, what string, n int, within time.Duration) {
	t.Helper()
	e.until(t, fmt.Sprintf("%d %s (%d so far)", n, what, e.count()), within, func() bool { return e.count() >= n })
}

// logLines keeps a client's log for a test to look at.
type logLines struct {
	signal
	lmu   sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, args ...any) {
	l.lmu.Lock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
	l.lmu.Unlock()
	l.changed()
}

func (l *logLines) count(part string) int {
	l.lmu.Lock()
	defer l.lmu.Unlock()
	n := 0
	for _, line := range l.lines {
		if strings.Contains(line, part) {
			n++
		}
	}
	return n
}

func (l *logLines) all() []string {
	l.lmu.Lock()
	defer l.lmu.Unlock()
	return append([]string(nil), l.lines...)
}

// waitFor returns once n lines with part were logged.
func (l *logLines) waitFor(t *testing.T, part string, n int, within time.Duration) {
	t.Helper()
	l.until(t, fmt.Sprintf("%d of %q in the log", n, part), within, func() bool { return l.count(part) >= n })
}

// tryEnded is what Run logs after each try that failed.
const tryEnded = "the connection to the hub ended"

// freeAddr is a loopback address nothing listens on (yet).
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	requireNoError(t, err)
	addr := l.Addr().String()
	_ = l.Close()
	return addr
}

// listenAt listens at addr (a port freeAddr gave or a server let go).
func listenAt(t *testing.T, addr string) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen again at %s: %v", addr, err)
	}
	return l
}

// serveOn serves h on l.
func serveOn(l net.Listener, h http.Handler) *httptest.Server {
	srv := httptest.NewUnstartedServer(h)
	_ = srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	return srv
}

// countingClient counts upgrade and probe dials with connection reuse disabled.
func countingClient(dials *events) *http.Client {
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dials.add()
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}}}
}

// runClient runs c until the test ends, then cancels it and waits for Run to return.
func runClient(t *testing.T, c *Client) (ctx context.Context, cancel context.CancelFunc, ran <-chan error) {
	t.Helper()
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
	done, returned := make(chan error, 1), make(chan struct{})
	go func() {
		done <- c.Run(ctx)
		close(returned)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Error("Run did not return after its context ended")
		}
	})
	return ctx, cancel, done
}

// stop cancels Run and waits for it to return.
func stop(t *testing.T, cancel context.CancelFunc, ran <-chan error) {
	t.Helper()
	cancel()
	receiveWithin(t, ran, 5*time.Second, "Run did not return after its context ended")
}

// probeUA is how a test tells the client's probes from another program's port scan landing on its server.
func probeUA(r *http.Request) bool { return strings.HasPrefix(r.UserAgent(), "Go-http-client/") }

// hangUp models a reset during the upgrade.
func hangUp(w http.ResponseWriter) {
	if hj, ok := w.(http.Hijacker); ok {
		if conn, _, err := hj.Hijack(); err == nil {
			_ = conn.Close()
		}
	}
}

// noBus answers health probes and resets authenticated upgrades.
type noBus struct{ tries, probes events }

func (n *noBus) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == healthPath:
		if probeUA(r) {
			n.probes.add()
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	case r.URL.Path == Path && r.Header.Get("Authorization") == "Bearer t" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket"):
		n.tries.add()
		hangUp(w)
	default:
		http.NotFound(w, r)
	}
}

// forward accepts TCP even while its upstream tunnel is stalled.
type forward struct {
	stalled atomic.Bool
	stuck   events
	hub     http.Handler
}

func (f *forward) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !f.stalled.Load() {
		f.hub.ServeHTTP(w, r)
		return
	}
	if r.URL.Path == healthPath {
		if probeUA(r) {
			f.stuck.add()
		}
		<-r.Context().Done() // until the probe gives up
		return
	}
	hangUp(w)
}

// A recovered hub should reconnect a client already at maximum backoff.
func TestClientReconnectsSoonAfterTheHubComesBack(t *testing.T) {
	addr := freeAddr(t)
	var dials events
	var log logLines
	c := &Client{Hub: "http://" + addr, Token: "t", HelloMethod: "manager.hello", Logf: log.logf,
		HTTPClient: countingClient(&dials), Backoff: time.Minute, MaxBackoff: time.Minute, probeEvery: 20 * time.Millisecond}
	ctx, _, _ := runClient(t, c)
	log.waitFor(t, "again in 1m0s", 1, 5*time.Second)
	dials.waitFor(t, "dials (the try, then probes that find nothing)", 3, 5*time.Second)

	f := &fakeHub{}
	srv := serveOn(listenAt(t, addr), f)
	defer srv.Close()
	checkRecovered(t, ctx, c, f, &log)
	if f.healths.Load() < 1 {
		t.Error("connected without asking the hub's health")
	}
}

func checkRecovered(t *testing.T, ctx context.Context, c *Client, f *fakeHub, log *logLines) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	requireNoError(t, c.Wait(ctx))
	if n := f.dials.Load(); n != 1 {
		t.Errorf("%d full tries after recovery, want 1", n)
	}
	if log.count("the hub answers again") != 1 {
		t.Errorf("missing reason for early retry: %q", log.all())
	}
}

func TestClientProbesWhileTheHubStaysDown(t *testing.T) {
	checkBackoff(t, backoffTrace{first: 100 * time.Millisecond, most: 200 * time.Millisecond, threshold: time.Nanosecond, interval: 10 * time.Millisecond,
		elapsed: 500 * time.Millisecond, minProbes: 9, maxProbes: -1})
}

// A live TCP forward must wait for the tunneled HTTP health check to recover.
func TestClientReconnectsThroughAForwardWhoseTunnelComesBack(t *testing.T) {
	f := &fakeHub{}
	fw := &forward{hub: f}
	fw.stalled.Store(true)
	srv := httptest.NewServer(fw)
	defer srv.Close()
	var log logLines
	// No HTTPClient: the default one, as a manager whose hub is a plain-http forward on the loopback.
	c := &Client{Hub: srv.URL, Token: "t", HelloMethod: "manager.hello", Logf: log.logf,
		Backoff: time.Minute, MaxBackoff: time.Minute, probeEvery: 20 * time.Millisecond}
	ctx, _, _ := runClient(t, c)
	log.waitFor(t, "again in 1m0s", 1, 5*time.Second)
	fw.stuck.waitFor(t, "health probes the stalled tunnel left unanswered", 2, 5*time.Second)

	fw.stalled.Store(false)
	checkRecovered(t, ctx, c, f, &log)
}

func TestClientKeepsBackoffWhenTheHubIsHealthyButNotTheBus(t *testing.T) {
	checkBackoff(t, backoffTrace{healthy: true, first: 100 * time.Millisecond, most: 200 * time.Millisecond, threshold: time.Nanosecond, interval: 10 * time.Millisecond,
		elapsed: 500 * time.Millisecond, minProbes: 3, maxProbes: 3})

	var hub noBus
	srv := httptest.NewServer(&hub)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var dials events
	c := &Client{Hub: srv.URL, Token: "t", HelloMethod: "hello", HTTPClient: countingClient(&dials),
		Backoff: time.Millisecond, MaxBackoff: 2 * time.Millisecond, probeOver: time.Nanosecond}
	c.Logf = func(_ string, _ ...any) {
		if hub.tries.count() == 4 {
			cancel()
		}
	}
	if err := c.Run(ctx); err != context.Canceled || hub.tries.count() != 4 || hub.probes.count() != 3 || dials.count() != 7 {
		t.Fatalf("reset server saw %d upgrades and %d probes in %d dials: %v", hub.tries.count(), hub.probes.count(), dials.count(), err)
	}
}

func TestClientBackoffAfterWallClockStep(t *testing.T) {
	const first, most = 15 * time.Second, time.Minute
	const longWaitStart = first + 2*first
	for _, tc := range []struct {
		name        string
		wallStep    time.Duration
		rejected    bool
		hubRecovers bool
		wantWait    time.Duration
		wantNext    time.Duration
		wantWakeLog int
	}{
		{name: "no sleep", wantWait: most, wantNext: most},
		{name: "sleep", wallStep: time.Minute, wantWait: probeEvery, wantNext: first, wantWakeLog: 1},
		{name: "small clock correction", wallStep: 500 * time.Millisecond, wantWait: most, wantNext: most},
		{name: "threshold", wallStep: sleepThreshold, wantWait: most, wantNext: most},
		{name: "backwards clock step", wallStep: -time.Minute, wantWait: most, wantNext: most},
		{name: "rejected token", wallStep: time.Minute, rejected: true, wantWait: most, wantNext: most},
		{name: "hub recovers", hubRecovers: true, wantWait: probeEvery, wantNext: most},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				start := time.Now()
				var attempts []time.Time
				var log logLines
				transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					status, body := http.StatusServiceUnavailable, ""
					if req.URL.Path == healthPath {
						if !tc.hubRecovers || time.Since(start) != longWaitStart {
							status, body = http.StatusOK, `{"ok":true}`
						}
					} else {
						attempts = append(attempts, time.Now())
						if len(attempts) == 5 {
							cancel()
							return nil, context.Canceled
						}
						if tc.rejected && len(attempts) == 3 {
							status = http.StatusUnauthorized
						}
					}
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
				})
				c := &Client{
					Hub: "http://hub.example", HelloMethod: "hello", HTTPClient: &http.Client{Transport: transport},
					Backoff: first, MaxBackoff: most, Logf: log.logf,
					wallNow: func() time.Time {
						now := time.Now()
						if now.Sub(start) >= longWaitStart+time.Second {
							return now.Add(tc.wallStep)
						}
						return now
					},
				}
				if err := c.Run(ctx); err != context.Canceled || len(attempts) != 5 {
					t.Fatalf("Run returned %v after %d attempts, want cancellation after 5", err, len(attempts))
				}
				var waits [4]time.Duration
				for i := range waits {
					waits[i] = attempts[i+1].Sub(attempts[i])
				}
				if want := [4]time.Duration{first, 2 * first, tc.wantWait, tc.wantNext}; waits != want {
					t.Errorf("waits = %v, want %v", waits, want)
				}
				if got := log.count("the computer slept; reconnecting now"); got != tc.wantWakeLog {
					t.Errorf("wake log count = %d, want %d: %q", got, tc.wantWakeLog, log.all())
				}
				wantRecoveryLog := 0
				if tc.hubRecovers {
					wantRecoveryLog = 1
				}
				if got := log.count("the hub answers again"); got != wantRecoveryLog {
					t.Errorf("health recovery log count = %d, want %d: %q", got, wantRecoveryLog, log.all())
				}
			})
		})
	}
}

func TestClientPauseDetectsSleepAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const wait = time.Second // ends before the first periodic check
		start := time.Now()
		c := &Client{wallNow: func() time.Time {
			now := time.Now()
			if now.Sub(start) >= wait/2 {
				return now.Add(time.Minute)
			}
			return now
		}}
		slept, err := c.pause(t.Context(), wait, nil, false)
		if err != nil || !slept || time.Since(start) != wait {
			t.Fatalf("pause returned (%v, %v) after %s, want sleep at %s", slept, err, time.Since(start), wait)
		}
	})
}

// Count real Client.Run upgrade and health requests against the bubble's clock.
type backoffTrace struct {
	healthy                                   bool
	first, most, threshold, interval, elapsed time.Duration
	minProbes, maxProbes                      int
}

func checkBackoff(t *testing.T, trace backoffTrace) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tries, probes := 0, 0
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			if r.URL.Path == healthPath {
				probes++
				if trace.healthy {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Header: make(http.Header)}, nil
				}
			} else if r.URL.Path == Path && r.Header.Get("Authorization") == "Bearer t" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				tries++
			} else {
				t.Fatalf("unexpected upgrade request to %s", r.URL)
			}
			return nil, io.ErrUnexpectedEOF
		})
		var log logLines
		c := &Client{Hub: "http://hub.example", Token: "t", HelloMethod: "manager.hello", HTTPClient: &http.Client{Transport: transport},
			Backoff: trace.first, MaxBackoff: trace.most, probeOver: trace.threshold, probeEvery: trace.interval}
		c.Logf = func(format string, args ...any) {
			log.logf(format, args...)
			if log.count(tryEnded) == 4 {
				cancel()
			}
		}
		start := time.Now()
		if err := c.Run(ctx); err != context.Canceled {
			t.Fatal(err)
		}
		if tries != 4 || time.Since(start) != trace.elapsed || probes < trace.minProbes || (trace.maxProbes >= 0 && probes > trace.maxProbes) || log.count("the hub answers again") != 0 {
			t.Fatalf("%d tries and %d probes in %s: %q", tries, probes, time.Since(start), log.all())
		}
	})
}

type revokedHello struct{}

func (revokedHello) Error() string        { return "handshake revoked" }
func (revokedHello) Is(target error) bool { return target == ErrRevoked }

func TestClientStopsOnHelloHookRevocation(t *testing.T) {
	hub, dials := testPeerServer(t, 0, nil)
	c := limitClient(hub, &logLines{})
	c.StopWhenRevoked = true
	c.OnHello = func(json.RawMessage) error { return revokedHello{} }
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := c.Run(ctx); err != (revokedHello{}) || dials.Load() != 1 {
		t.Fatalf("hook returned %v after %d dials", err, dials.Load())
	}
}

// A failed early retry still doubles the next backoff.
func TestClientEarlyTryThatFailsKeepsDoubling(t *testing.T) {
	addr := freeAddr(t)
	var dials events
	var log logLines
	c := &Client{Hub: "http://" + addr, Token: "t", HelloMethod: "manager.hello", Logf: log.logf,
		HTTPClient: countingClient(&dials), Backoff: 30 * time.Second, MaxBackoff: time.Minute, probeEvery: 10 * time.Millisecond}
	runClient(t, c)
	log.waitFor(t, "again in 30s", 1, 5*time.Second)
	dials.waitFor(t, "dials (the try, then probes that find nothing)", 3, 5*time.Second)

	srv := serveOn(listenAt(t, addr), &noBus{}) // healthy, and hangs up on the bus's request
	defer srv.Close()
	log.waitFor(t, "the hub answers again", 1, 5*time.Second)
	log.waitFor(t, "again in 1m0s", 1, 5*time.Second)
	if n := log.count(tryEnded); n != 2 {
		t.Fatalf("%d tries, want the first and the early one: %q", n, log.all())
	}
}

func TestClientShortWaitsDoNotProbe(t *testing.T) {
	checkBackoff(t, backoffTrace{first: 50 * time.Millisecond, most: 50 * time.Millisecond, threshold: 100 * time.Millisecond, interval: time.Millisecond,
		elapsed: 150 * time.Millisecond})
}

// A refused token waits the full backoff even if the hub disappears and returns.
func TestClientRejectedTokenKeepsItsWait(t *testing.T) {
	addr := freeAddr(t)
	f := &fakeHub{}
	f.refuse.Store(true)
	f.plain.Store(true)
	var gone sync.Once
	l := listenAt(t, addr)
	srv := serveOn(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gone.Do(func() { _ = l.Close() }) // out of reach before the client hears the refusal
		f.ServeHTTP(w, r)
	}))
	defer srv.Close()
	var dials events
	var log logLines
	c := &Client{Hub: "http://" + addr, Token: "t", HelloMethod: "manager.hello", Logf: log.logf,
		HTTPClient: countingClient(&dials), Backoff: 10 * time.Millisecond, MaxBackoff: 300 * time.Millisecond,
		probeOver: time.Nanosecond, probeEvery: 10 * time.Millisecond}
	runClient(t, c)
	log.waitFor(t, "again in 300ms", 1, 5*time.Second)
	refused := time.Now()

	var again events
	f2 := &fakeHub{}
	f2.refuse.Store(true)
	f2.plain.Store(true)
	srv2 := serveOn(listenAt(t, addr), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f2.ServeHTTP(w, r)
		if r.URL.Path == Path && r.Header.Get("Authorization") != "" {
			again.add() // not a local port-discovery request
		}
	}))
	defer srv2.Close()
	again.waitFor(t, "tries after the refusal", 1, 5*time.Second)
	if took := time.Since(refused); took < 250*time.Millisecond {
		t.Fatalf("tried again %s after the refusal, before its wait of %s", took, c.MaxBackoff)
	}
	if n := dials.count(); n != 2 {
		t.Fatalf("%d dials for two tries with a refused token, want no probes between them", n)
	}
}

// Run returns as soon as its context ends: between probes, and in the middle of one that hangs.
func TestClientPauseEndsWithItsContext(t *testing.T) {
	t.Run("between probes", func(t *testing.T) {
		var dials events
		c := &Client{Hub: "http://" + freeAddr(t), Token: "t", HelloMethod: "manager.hello",
			HTTPClient: countingClient(&dials), Backoff: time.Minute, MaxBackoff: time.Minute, probeEvery: 20 * time.Millisecond}
		_, cancel, ran := runClient(t, c)
		dials.waitFor(t, "dials (the try, then probes)", 3, 5*time.Second)
		cancel()
		if err := receiveWithin(t, ran, time.Second, "Run went on waiting after its context ended"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Run returned %v", err)
		}
	})
	t.Run("in a probe", func(t *testing.T) {
		var dials atomic.Int32
		probing, release := make(chan struct{}), make(chan struct{})
		t.Cleanup(func() { close(release) }) // a dial the transport goes on with after its request gave up
		var once sync.Once
		dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
			if dials.Add(1) == 1 {
				return nil, errors.New("down") // the try
			}
			once.Do(func() { close(probing) }) // a probe: nothing answers, for as long as it may wait (a minute)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return nil, errors.New("released")
			}
		}
		c := &Client{Hub: "http://hub.example", Token: "t", HelloMethod: "manager.hello",
			HTTPClient: &http.Client{Transport: &http.Transport{DialContext: dial}},
			Backoff:    time.Minute, MaxBackoff: time.Minute, probeEvery: time.Minute}
		_, cancel, ran := runClient(t, c)
		receiveWithin(t, probing, 5*time.Second, "no probe")
		cancel()
		if err := receiveWithin(t, ran, time.Second, "Run waited out the probe after its context ended"); !errors.Is(err, context.Canceled) {
			t.Fatalf("Run returned %v", err)
		}
	})
}

func TestHealthURL(t *testing.T) {
	for _, c := range []struct{ hub, want string }{
		{"http://hub.example:18660", "http://hub.example:18660/api/v1/health"},
		{"https://hub.example/base/", "https://hub.example/base/api/v1/health"},
		{"ws://hub.example", "http://hub.example/api/v1/health"},
		{"wss://[::1]:8443", "https://[::1]:8443/api/v1/health"},
	} {
		if got, err := HTTPURL(c.hub, healthPath); err != nil || got != c.want {
			t.Errorf("healthURL(%q) = %q, %v; want %q", c.hub, got, err, c.want)
		}
	}
	for _, hub := range []string{"hub.example", "ftp://hub.example", ""} {
		if got, err := HTTPURL(hub, healthPath); err == nil {
			t.Errorf("healthURL(%q) = %q, want an error", hub, got)
		}
	}
	if (&Client{Hub: "hub.example"}).prober() != nil {
		t.Error("a probe for a hub URL that does not parse")
	}
}

// Only the hub's own answer counts: a 2xx whose body says "ok": true, in time.
func TestProbeReadsTheHubsHealth(t *testing.T) {
	var mode atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != healthPath {
			http.NotFound(w, r)
			return
		}
		switch mode.Load().(string) {
		case "ok":
			_, _ = w.Write([]byte(`{"ok":true,"hub_id":"h"}`))
		case "not ok":
			_, _ = w.Write([]byte(`{"ok":false}`))
		case "503":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "not json":
			_, _ = w.Write([]byte(`<html>a proxy's page</html>`))
		case "hang":
			<-r.Context().Done()
		}
	}))
	defer srv.Close()
	reach := (&Client{Hub: srv.URL}).prober()
	for _, c := range []struct {
		mode string
		want bool
	}{{"ok", true}, {"not ok", false}, {"503", false}, {"not json", false}, {"hang", false}, {"ok", true}} {
		mode.Store(c.mode)
		if got := reach(context.Background(), 300*time.Millisecond); got != c.want {
			t.Errorf("health %s: reachable %v, want %v", c.mode, got, c.want)
		}
	}
	if (&Client{Hub: srv.URL + "/elsewhere"}).prober()(context.Background(), time.Second) {
		t.Error("a 404 for the health is a hub that answers")
	}
}

// recorder answers every request with {"ok": true} and keeps what was asked.
type recorder struct {
	mu   sync.Mutex
	seen []string
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.seen = append(r.seen, req.Method+" "+req.URL.String()+" auth="+req.Header.Get("Authorization"))
	r.mu.Unlock()
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(`{"ok":true}`)), Request: req}, nil
}

// Health checks use the caller’s HTTP transport and omit its bus token.
func TestProbeGoesTheClientsWay(t *testing.T) {
	rec := &recorder{}
	c := &Client{Hub: "https://hub.example/base/", Token: "secret", HTTPClient: &http.Client{Transport: rec}}
	if !c.prober()(context.Background(), time.Second) {
		t.Fatal("the client's own transport said ok")
	}
	rec.mu.Lock()
	if len(rec.seen) != 1 || rec.seen[0] != "GET https://hub.example/base/api/v1/health auth=" {
		t.Errorf("asked %q", rec.seen)
	}
	rec.mu.Unlock()

	// Through a proxy: what the proxy says of the hub is the answer (502 when it cannot reach it).
	var upstreamDown atomic.Bool
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "hub.invalid:18660" || r.URL.Path != healthPath {
			http.Error(w, "unexpected "+r.URL.String(), http.StatusBadRequest)
			return
		}
		if upstreamDown.Load() {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	via := &Client{Hub: "http://hub.invalid:18660", HTTPClient: &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}}
	reach := via.prober()
	if !reach(context.Background(), time.Second) {
		t.Fatal("the hub answered through the proxy")
	}
	upstreamDown.Store(true)
	if reach(context.Background(), time.Second) {
		t.Fatal("a proxy that cannot reach the hub passed for it")
	}
}

// Closing a live RPC peer must retire its WebSocket and allow reconnect.
func TestClientDialsAgainOnceItsPeerIsClosed(t *testing.T) {
	f := &fakeHub{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	var log logLines
	c := &Client{Hub: srv.URL, Token: "t", HelloMethod: "manager.hello", Logf: log.logf, Backoff: 10 * time.Millisecond}
	ctx, _, _ := runClient(t, c)
	wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
	defer wcancel()
	requireNoError(t, c.Wait(wctx))
	first := c.Peer()
	if first == nil {
		t.Fatal("no peer once connected")
	}
	why := errors.New("read everything again")
	first.Close(why)
	log.waitFor(t, tryEnded, 1, 10*time.Second)
	if n := log.count(why.Error()); n != 1 {
		t.Errorf("the log does not say why the connection ended: %q", log.all())
	}
	if err := c.Wait(wctx); err != nil { // the peer was let go before the log said so: this waits for the next
		t.Fatalf("no new connection: %v", err)
	}
	if p := c.Peer(); p == nil || p == first {
		t.Fatalf("the peer after the new connection: %p, the closed one %p", p, first)
	}
	if n := f.dials.Load(); n != 2 {
		t.Errorf("%d dials, want the first and the one after the peer was closed", n)
	}
}

// An orderly peer close surfaces rpc.ErrClosed to the client and its log.
func TestClientSaysWhyWhenItsPeerClosesWithoutAnError(t *testing.T) {
	f := &fakeHub{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	var log logLines
	c := &Client{Hub: srv.URL, Token: "t", HelloMethod: "manager.hello", Logf: log.logf}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	type result struct {
		helloed bool
		err     error
	}
	ended := make(chan result, 1)
	go func() {
		helloed, err := c.session(ctx)
		ended <- result{helloed, err}
	}()
	requireNoError(t, c.Wait(ctx))
	c.Peer().Close(nil)
	select {
	case r := <-ended:
		if !r.helloed || !errors.Is(r.err, rpc.ErrClosed) {
			t.Fatalf("session after a nil close: helloed %v, err %v; want helloed and rpc.ErrClosed", r.helloed, r.err)
		}
	case <-ctx.Done():
		t.Fatal("session did not end once its peer was closed")
	}

	c.Backoff = 10 * time.Millisecond
	rctx, _, _ := runClient(t, c)
	requireNoError(t, c.Wait(rctx))
	c.Peer().Close(nil)
	log.waitFor(t, tryEnded, 1, 10*time.Second)
	if log.count("<nil>") != 0 || log.count(rpc.ErrClosed.Error()) != 1 {
		t.Fatalf("Run's log after a nil close: %q; want the reason %q", log.all(), rpc.ErrClosed)
	}
}

// The hub may close immediately after upgrade or after consuming the hello frame.
func helloCloseServer(t *testing.T, code websocket.StatusCode, reason string, readFirst bool) (string, *atomic.Int32, *events) {
	t.Helper()
	var dials atomic.Int32
	var probes events
	mux := http.NewServeMux()
	if code == CloseRefused {
		mux.HandleFunc(healthPath, func(w http.ResponseWriter, r *http.Request) {
			if probeUA(r) {
				probes.add()
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		})
	}
	mux.HandleFunc(Path, func(w http.ResponseWriter, r *http.Request) {
		dials.Add(1)
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		if readFirst {
			_, _, _ = ws.Read(r.Context())
		}
		_ = ws.Close(code, reason)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL, &dials, &probes
}

func handshakeClient(hub string) *Client {
	return &Client{Hub: hub, Token: "t", HelloMethod: "manager.hello"}
}

func TestClientHelloCloseRevokedStopsWhenRevoked(t *testing.T) {
	for _, tc := range []struct {
		name      string
		readFirst bool
	}{{"after_reading_hello", true}, {"immediate_close", false}} {
		t.Run(tc.name, func(t *testing.T) {
			hub, dials, _ := helloCloseServer(t, CloseRevoked, "token revoked during hello", tc.readFirst)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			c := handshakeClient(hub)
			c.StopWhenRevoked = true
			c.Backoff, c.MaxBackoff = 10*time.Millisecond, 50*time.Millisecond
			err := c.Run(ctx)
			if !errors.Is(err, ErrRevoked) || !errors.Is(err, ErrRejected) || dials.Load() != 1 {
				t.Fatalf("Run returned %v after %d dials", err, dials.Load())
			}
		})
	}
}

func TestClientHelloCloseRefusedMapsToRejectedAndMaxBackoff(t *testing.T) {
	hub, _, probes := helloCloseServer(t, CloseRefused, "wrong identity", true)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	helloed, err := handshakeClient(hub).session(ctx)
	if helloed || !errors.Is(err, ErrRejected) || errors.Is(err, ErrRevoked) {
		t.Fatalf("refused handshake: helloed %v, err %v", helloed, err)
	}
	stopper := handshakeClient(hub)
	stopper.StopWhenRevoked, stopper.StopWhenRejected = true, true
	stopper.Backoff, stopper.MaxBackoff = 10*time.Millisecond, 50*time.Millisecond
	if err := stopper.Run(ctx); !errors.Is(err, ErrRevoked) {
		t.Fatalf("StopWhenRejected returned %v", err)
	}
	var log logLines
	retry := handshakeClient(hub)
	retry.Logf = log.logf
	retry.Backoff, retry.MaxBackoff = 10*time.Millisecond, 300*time.Millisecond
	retry.probeOver, retry.probeEvery = time.Nanosecond, 10*time.Millisecond
	_, cancelRetry, ran := runClient(t, retry)
	log.waitFor(t, "again in 300ms", 1, 2*time.Second)
	stop(t, cancelRetry, ran)
	if n := probes.count(); n != 0 {
		t.Fatalf("refusal triggered %d probes", n)
	}

	// An ordinary non-identity RPC error during hello must return promptly and not map to ErrRejected.
	rpcHub, _ := testPeerServer(t, 0, func(p *rpc.Peer) {
		p.OnRequest = func(context.Context, string, json.RawMessage) (any, error) {
			return nil, &rpc.Error{Code: CodeStoreUnavailable, Message: "store busy"}
		}
	})
	cRPC := handshakeClient(rpcHub)
	helloed, err = cRPC.session(ctx)
	var coded *rpc.Error
	if helloed || !errors.As(err, &coded) || coded.Code != CodeStoreUnavailable || errors.Is(err, ErrRejected) {
		t.Fatalf("ordinary hello RPC error = (%v, %v), want CodeStoreUnavailable and !ErrRejected", helloed, err)
	}
}

// The close frame racing with a failed hello write carries the authoritative refusal.
func TestHelloErrorSurfacesDelayedCloseFromServed(t *testing.T) {
	sctx := context.Background()
	hctx, hcancel := context.WithTimeout(sctx, time.Second)
	defer hcancel()
	for _, closedByWrite := range []bool{false, true} {
		p := rpc.New("s", io.Discard)
		writeErr := errors.New("write: broken pipe")
		if closedByWrite {
			p.Close(writeErr)
		}
		served := make(chan error, 1)
		go func() { served <- websocket.CloseError{Code: CloseRevoked, Reason: "revoked during write"} }()
		got := helloError(writeErr, p, served, sctx, hctx)
		if !errors.Is(got, ErrRevoked) || !errors.Is(got, ErrRejected) {
			t.Fatalf("closed by write %v: helloError returned %v", closedByWrite, got)
		}
	}

	// An already-expired hello context returns its own error immediately without reading served.
	expiredCtx, cancelExpired := context.WithCancel(sctx)
	cancelExpired()
	blockedServed := make(chan error)
	gotExpired := helloError(context.Canceled, rpc.New("s", io.Discard), blockedServed, sctx, expiredCtx)
	if !errors.Is(gotExpired, context.Canceled) {
		t.Fatalf("helloError with canceled hctx = %v, want context.Canceled", gotExpired)
	}
}
