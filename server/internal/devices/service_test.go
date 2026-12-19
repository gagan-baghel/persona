package devices

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/link"
)

type slowConnector struct {
	srv            *httptest.Server
	fp             string
	asked, release chan struct{}
}

func newSlowConnector(t *testing.T, status int) *slowConnector {
	t.Helper()
	sc := &slowConnector{asked: make(chan struct{}), release: make(chan struct{})}
	sc.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(sc.asked)
		<-sc.release
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = io.WriteString(w, `{"machine":"example-service","version":"test-connector"}`)
		} else {
			_, _ = io.WriteString(w, `{"error":"unauthorized"}`)
		}
	}))
	t.Cleanup(sc.srv.Close)
	sum := sha256.Sum256(sc.srv.Certificate().RawSubjectPublicKeyInfo)
	sc.fp = base64.RawURLEncoding.EncodeToString(sum[:])
	return sc
}

func serviceMachine(t *testing.T, sc *slowConnector, token string) *Machine {
	t.Helper()
	return serviceMachineAt(t, sc.srv, sc.fp, token)
}

func serviceMachineAt(t *testing.T, srv *httptest.Server, fp, token string) *Machine {
	t.Helper()
	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "example-service", Name: "Example service", Kind: kindService, Address: strings.TrimPrefix(srv.URL, "https://")})
	d.addEntry(m)
	m.svc = serviceState{pairGen: 1, cred: &connectorCred{fp: fp, token: token}}
	return m
}

func probeWhile(t *testing.T, m *Machine, sc *slowConnector, meanwhile func()) serviceState {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		m.probeService(ctx)
	}()
	<-sc.asked
	meanwhile()
	close(sc.release)
	<-done
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.svc
}

func TestServiceProbeAfterRevokeKeepsPairAgain(t *testing.T) {
	sc := newSlowConnector(t, http.StatusOK)
	m := serviceMachine(t, sc, "jc_old")
	st := probeWhile(t, m, sc, func() { m.serviceInvalidated(1) })
	if !st.invalid || st.ok || st.err != errConnectorInvalid {
		t.Fatalf("late answer overwrote revocation: %+v", st)
	}
	if ok, _ := m.serviceReachable(); ok {
		t.Fatal("reachable with revoked credential")
	}
}

func TestServiceProbeRefusalsAndRepair(t *testing.T) {
	t.Run("refused_after_repair_keeps_new_credential", func(t *testing.T) {
		sc := newSlowConnector(t, http.StatusUnauthorized)
		m := serviceMachine(t, sc, "jc_old")
		fresh := &connectorCred{fp: sc.fp, token: "jc_new"}
		st := probeWhile(t, m, sc, func() {
			m.mu.Lock()
			m.svc = serviceState{pairGen: m.svc.pairGen + 1, cred: fresh}
			m.mu.Unlock()
		})
		if st.cred != fresh || !st.wait.IsZero() || st.err != "" || !st.probed.IsZero() {
			t.Fatalf("old refusal hit new pairing: %+v", st)
		}
		if ok, _ := m.serviceReachable(); !ok {
			t.Fatal("new pairing held off")
		}
	})
	t.Run("refused_without_repair_drops_credential", func(t *testing.T) {
		sc := newSlowConnector(t, http.StatusUnauthorized)
		m := serviceMachine(t, sc, "jc_old")
		st := probeWhile(t, m, sc, func() {})
		if st.cred != nil || time.Until(st.wait) < connectorRefusedWait/2 || st.ok || !strings.Contains(st.err, "不认") {
			t.Fatalf("refused: %+v", st)
		}
	})
	t.Run("repair_during_fetch_probe_refused_or_ok", func(t *testing.T) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusOK} {
			sc := newSlowConnector(t, status)
			m := serviceMachine(t, sc, "jc_old")
			fresh := repairDuringFetch(t, m, sc)
			st := probeWhile(t, m, sc, func() {})
			if status == http.StatusUnauthorized {
				if st.pairGen != 2 || st.cred != nil || time.Until(st.wait) < connectorRefusedWait/2 || st.ok || !strings.Contains(st.err, "不认") {
					t.Fatalf("new pairing refusal ignored: %+v", st)
				}
			} else if st.pairGen != 2 || st.cred != fresh || !st.ok || st.err != "" || st.version != "test-connector" {
				t.Fatalf("new pairing answer dropped: %+v", st)
			}
		}
	})
	t.Run("repair_during_fetch_dial_refused", func(t *testing.T) {
		sc := newSlowConnector(t, http.StatusUnauthorized)
		m := serviceMachine(t, sc, "jc_old")
		repairDuringFetch(t, m, sc)
		close(sc.release)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if p, err := m.dialService(ctx); err == nil {
			p.close()
			t.Fatal("dial with refused credential succeeded")
		}
		m.mu.Lock()
		st := m.svc
		m.mu.Unlock()
		if st.pairGen != 2 || st.cred != nil || time.Until(st.wait) < connectorRefusedWait/2 || !strings.Contains(st.err, "不认") {
			t.Fatalf("new pairing refusal ignored: %+v", st)
		}
	})
}

func repairDuringFetch(t *testing.T, m *Machine, sc *slowConnector) *connectorCred {
	t.Helper()
	m.svc.cred = nil
	fh := m.d.opts.Hub.(*fakeHost)
	fh.creds = map[string]devicewire.ConnectorCred{"example-service": {MachineID: "example-service", FP: sc.fp, Token: "jc_old"}}
	fresh := &connectorCred{fp: sc.fp, token: "jc_new"}
	fh.credCall = func() {
		m.mu.Lock()
		m.svc = serviceState{pairGen: m.svc.pairGen + 1, cred: fresh}
		m.mu.Unlock()
	}
	return fresh
}

func TestServiceStreamRevokeScenarios(t *testing.T) {
	runRevoke := func(t *testing.T, setup func(*Machine, string) *connectorCred, meanwhile func(*Machine, *connectorCred)) (serviceState, string, *Machine) {
		t.Helper()
		revoke, done := make(chan struct{}), make(chan struct{})
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != link.ConnectorStreamPath {
				http.NotFound(w, r)
				return
			}
			defer close(done)
			if conn, err := websocket.Accept(w, r, nil); err == nil {
				<-revoke
				_ = conn.Close(link.CloseRevoked, "credential replaced")
			}
		}))
		t.Cleanup(srv.Close)
		fp := link.Pin(srv.Certificate())
		m := serviceMachineAt(t, srv, fp, "jc_old")
		fresh := setup(m, fp)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		p, err := m.dialService(ctx)
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer p.close()
		meanwhile(m, fresh)
		close(revoke)
		if _, err := io.Copy(io.Discard, p.r); websocket.CloseStatus(err) != link.CloseRevoked {
			t.Fatalf("stream ended with %v, want close %d", err, link.CloseRevoked)
		}
		<-done
		m.mu.Lock()
		st := m.svc
		m.mu.Unlock()
		return st, p.lastErr(), m
	}

	t.Run("stale_stream_keeps_new_pairing", func(t *testing.T) {
		fresh := &connectorCred{fp: "replacement-key", token: "jc_new"}
		st, msg, m := runRevoke(t,
			func(*Machine, string) *connectorCred { return fresh },
			func(m *Machine, fresh *connectorCred) {
				m.mu.Lock()
				m.svc = serviceState{pairGen: m.svc.pairGen + 1, cred: fresh}
				m.mu.Unlock()
			})
		if st.invalid || st.cred != fresh || st.err != "" || msg == errConnectorInvalid {
			t.Fatalf("old stream 4002 hit new pairing: st=%+v msg=%q", st, msg)
		}
		if ok, _ := m.serviceReachable(); !ok {
			t.Fatal("new pairing not reachable")
		}
	})
	t.Run("current_stream_marks_pair_again", func(t *testing.T) {
		st, msg, m := runRevoke(t, func(*Machine, string) *connectorCred { return nil }, func(*Machine, *connectorCred) {})
		if !st.invalid || st.ok || st.cred != nil || st.err != errConnectorInvalid || msg != errConnectorInvalid {
			t.Fatalf("4002 not taken: st=%+v msg=%q", st, msg)
		}
		if ok, _ := m.serviceReachable(); ok {
			t.Fatal("reachable with revoked credential")
		}
	})
	t.Run("repair_during_fetch_marks_pair_again", func(t *testing.T) {
		st, msg, _ := runRevoke(t, func(m *Machine, fp string) *connectorCred {
			m.svc.cred = nil
			fh := m.d.opts.Hub.(*fakeHost)
			fh.creds = map[string]devicewire.ConnectorCred{"example-service": {MachineID: "example-service", FP: fp, Token: "jc_old"}}
			fresh := &connectorCred{fp: fp, token: "jc_new"}
			fh.credCall = func() {
				m.mu.Lock()
				m.svc = serviceState{pairGen: m.svc.pairGen + 1, cred: fresh}
				m.mu.Unlock()
			}
			return fresh
		}, func(*Machine, *connectorCred) {})
		if !st.invalid || st.cred != nil || st.err != errConnectorInvalid || msg != errConnectorInvalid {
			t.Fatalf("new pairing 4002 ignored: st=%+v msg=%q", st, msg)
		}
	})
}

func TestServiceProbeCommitsOnlyCurrentResult(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusTooManyRequests} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			first, release := make(chan struct{}), make(chan struct{})
			finish := sync.OnceFunc(func() { close(release) })
			var calls atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					close(first)
					<-release
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `{"version":"old"}`)
				} else {
					_, _ = io.WriteString(w, `{"version":"current"}`)
				}
			}))
			defer srv.Close()
			defer finish()
			m := serviceMachineAt(t, srv, link.Pin(srv.Certificate()), "token")
			done := make(chan struct{})
			go func() { m.probeService(t.Context()); close(done) }()
			<-first
			m.probeService(t.Context())
			current := m.svc
			finish()
			<-done
			if m.svc != current || !current.ok || current.version != "current" || current.cred == nil || !current.wait.IsZero() {
				t.Fatalf("late %d changed the newer probe: before %+v, after %+v", status, current, m.svc)
			}
		})
	}
}

func TestServiceVersionRequiresDecodedInfo(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"version":"partial","features":42}`, "cached"},
		{`{"version":"decoded","machine":"other"}`, "decoded"},
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.body) }))
		m := serviceMachineAt(t, srv, link.Pin(srv.Certificate()), "token")
		m.svc.version = "cached"
		m.probeService(t.Context())
		srv.Close()
		if m.svc.ok || m.svc.version != tc.want {
			t.Errorf("%s: version %q, ok %t", tc.body, m.svc.version, m.svc.ok)
		}
	}
}

func TestServiceKeepaliveStopsOnFirstMiss(t *testing.T) {
	for _, cause := range []error{context.DeadlineExceeded, io.ErrClosedPipe} {
		synctest.Test(t, func(t *testing.T) {
			start, calls := time.Now(), 0
			want := time.Second
			err := connectorKeepalive(t.Context(), time.Second, 5*time.Second, func(ctx context.Context) error {
				calls++
				if cause == context.DeadlineExceeded {
					<-ctx.Done()
					want += 5 * time.Second
				}
				return cause
			})
			if calls != 1 || time.Since(start) != want || !errors.Is(err, cause) || !strings.Contains(err.Error(), "connector: no pong within 5s:") {
				t.Fatalf("pings %d, elapsed %s, error %v", calls, time.Since(start), err)
			}
		})
	}
}

func TestServiceConnectorPortAndRetryAfter(t *testing.T) {
	if validHostPort("node:000443") || !validHostPort("node:00443") {
		t.Error("typed connector port disagrees with pairing link")
	}
	if _, err := connectorTransport("", "socks5://proxy"); err == nil {
		t.Error("accepted a SOCKS proxy without a port")
	}
	if got := retryAfterOf(&http.Response{Header: http.Header{"Retry-After": {"7200"}}}); got != 2*time.Hour {
		t.Errorf("Retry-After 7200 returned %s", got)
	}
}

func TestConnectorCredFetchRaces(t *testing.T) {
	newCredMachine := func(t *testing.T) (*Machine, *fakeHost) {
		d := newTestDevices(t)
		fh := d.opts.Hub.(*fakeHost)
		fh.creds = map[string]devicewire.ConnectorCred{"example-service": {MachineID: "example-service", FP: "fp-old", Token: "jc_old"}}
		m := newMachine(d, MachineConfig{ID: "example-service", Name: "Example service", Kind: kindService, Address: "127.0.0.1:1"})
		d.addEntry(m)
		m.svc = serviceState{pairGen: 1}
		return m, fh
	}
	t.Run("repair_keeps_new", func(t *testing.T) {
		m, fh := newCredMachine(t)
		fresh := &connectorCred{fp: "fp-new", token: "jc_new"}
		fh.credCall = func() {
			m.mu.Lock()
			m.svc = serviceState{pairGen: m.svc.pairGen + 1, cred: fresh}
			m.mu.Unlock()
		}
		got, gen, err := m.connectorCred(context.Background())
		if err != nil || m.svc.cred != fresh || got.token != "jc_new" || gen != 2 {
			t.Fatalf("got=%v gen=%d err=%v kept=%v", got, gen, err, m.svc.cred)
		}
	})
	t.Run("revoke_stays_dropped", func(t *testing.T) {
		m, fh := newCredMachine(t)
		fh.credCall = func() { m.serviceInvalidated(1) }
		if got, _, err := m.connectorCred(context.Background()); err == nil || m.svc.cred != nil || !m.svc.invalid {
			t.Fatalf("revocation undone: got=%v err=%v st=%+v", got, err, m.svc)
		}
	})
	t.Run("cached_after_first_fetch", func(t *testing.T) {
		m, fh := newCredMachine(t)
		calls := 0
		fh.credCall = func() { calls++ }
		for i := range 2 {
			if got, gen, err := m.connectorCred(context.Background()); err != nil || got.token != "jc_old" || gen != 1 {
				t.Fatalf("fetch %d: %v gen=%d %v", i, got, gen, err)
			}
		}
		if m.svc.cred == nil || m.svc.cred.token != "jc_old" || calls != 1 {
			t.Fatalf("not kept: cred=%v calls=%d", m.svc.cred, calls)
		}
	})
}

func TestServiceDialTellsTheConnectorTheHeartbeat(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Get(link.PingHeader)
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			_ = conn.Close(websocket.StatusNormalClosure, "")
		}
	}))
	t.Cleanup(srv.Close)
	m := serviceMachineAt(t, srv, link.Pin(srv.Certificate()), "jc_x")
	for _, tc := range []struct {
		pingMS, timeoutMS int
		want              string
	}{{0, 0, ""}, {30000, 90000, "30000 90000"}, {-1, 5000, ""}} {
		m.d.mu.Lock()
		m.d.cfg.LinkPingMS, m.d.cfg.LinkPingTimeoutMS = tc.pingMS, tc.timeoutMS
		m.d.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		p, err := m.dialService(ctx)
		cancel()
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		p.close()
		if h := <-got; h != tc.want {
			t.Errorf("%d/%d ms: header %q, want %q", tc.pingMS, tc.timeoutMS, h, tc.want)
		}
	}
}

func TestConnectorNodeUnavailableSaidOnce(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{link.NodeDownSelf + link.NodeDownMarker + "（/tmp/node-attach.sock 连不上）：persona-link node install（systemd 用户服务）", "这台电脑的" + link.NodeDownMarker + "（/tmp/node-attach.sock 连不上）：persona-link node install（systemd 用户服务）"},
		{"node down", "这台电脑的" + link.NodeDownMarker + "：node down"},
		{"node 那边：" + link.NodeDownMarker, "node 那边：" + link.NodeDownMarker},
		{"", "这台电脑的" + link.NodeDownMarker},
	} {
		rec := httptest.NewRecorder()
		rec.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(rec, `{"error":"node_unavailable","message":`+strconv.Quote(tc.in)+`}`)
		if got := connectorError(rec.Result()).Error(); got != tc.want {
			t.Fatalf("in=%q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}
