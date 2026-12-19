package cachewarm

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const warmBody = `{ "model":"example-model", "system": [{"type":"text", "text":"private prompt", "cache_control":{"type":"ephemeral","ttl":"1h"}}], "tools" : [{ "name":"example", "input_schema": { "type":"object" }}], "messages" : [{"role":"user", "content":"private history"}], "thinking":{"type":"disabled"}, "max_tokens" : 1024, "stream" : true }`

type warmUpstream struct {
	mu      sync.Mutex
	bodies  [][]byte
	headers []http.Header
	path    []string
	status  int
	read    int
}

func (u *warmUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.bodies = append(u.bodies, body)
	u.headers = append(u.headers, r.Header.Clone())
	u.path = append(u.path, r.URL.RequestURI())
	id := len(u.bodies)
	status := u.status
	read := u.read
	u.mu.Unlock()
	if status != 0 {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "private error api-key-example")
		return
	}
	var req struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(body, &req)
	if req.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_%d\",\"usage\":{\"cache_read_input_tokens\":%d}}}\n\n", id, read)
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		return
	}
	fmt.Fprintf(w, `{"id":"msg_%d","usage":{"cache_read_input_tokens":%d,"cache_creation_input_tokens":0,"output_tokens":1}}`, id, read)
}
func (u *warmUpstream) count() int { u.mu.Lock(); defer u.mu.Unlock(); return len(u.bodies) }
func proxyFixture(t *testing.T) (*Proxy, *warmUpstream, *bytes.Buffer) {
	t.Helper()
	up := &warmUpstream{read: 12345}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	logs := &bytes.Buffer{}
	p, err := New("session-example", srv.URL+"/provider", func(f string, a ...any) { fmt.Fprintf(logs, f+"\n", a...) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p, up, logs
}
func normal(t *testing.T, p *Proxy, body string, confirm bool) []byte {
	t.Helper()
	r, err := http.NewRequest(http.MethodPost, p.BaseURL()+"/v1/messages?beta=true", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Api-Key", "api-key-example")
	r.Header.Set("Anthropic-Beta", "example-beta")
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if confirm {
		var e struct {
			Message struct {
				ID string `json:"id"`
			} `json:"message"`
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "data: ") {
				_ = json.Unmarshal([]byte(line[6:]), &e)
				if e.Message.ID != "" {
					p.Confirm(e.Message.ID)
					break
				}
			}
		}
	}
	return out
}
func policy() *assistantwire.CacheKeepalive {
	return &assistantwire.CacheKeepalive{Enabled: true, IntervalMinutes: 55, MaxRequests: 24}
}
func lastAt(p *Proxy) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil {
		return time.Time{}
	}
	return p.last.at
}

func TestForwardAndReplayPreservePrefixBytesAndHeaders(t *testing.T) {
	p, u, logs := proxyFixture(t)
	out := normal(t, p, warmBody, true)
	if !bytes.Contains(out, []byte("event: message_start\n")) || !bytes.HasSuffix(out, []byte("event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")) {
		t.Fatal("stream changed")
	}
	if !bytes.Equal(u.bodies[0], []byte(warmBody)) || u.path[0] != "/provider/v1/messages?beta=true" {
		t.Fatalf("normal request changed: %s", u.path[0])
	}
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	if u.count() != 2 {
		t.Fatalf("requests %d", u.count())
	}
	expected := strings.Replace(strings.Replace(warmBody, `"max_tokens" : 1024`, `"max_tokens" : 1`, 1), `"stream" : true`, `"stream" : false`, 1)
	if string(u.bodies[1]) != expected {
		t.Fatalf("refresh changed cached bytes: %s", u.bodies[1])
	}
	for _, h := range u.headers {
		if h.Get("X-Api-Key") != "api-key-example" || h.Get("Anthropic-Beta") != "example-beta" {
			t.Fatal("auth/beta headers changed")
		}
	}
	if u.headers[0].Get(RequestKindHeader) != "" || u.headers[1].Get(RequestKindHeader) != "cache-keepalive" {
		t.Fatal("missing attribution")
	}
	for _, secret := range []string{"private prompt", "private history", "api-key-example", "example-beta"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatal("sensitive log")
		}
	}
	if !strings.Contains(logs.String(), "cache_read=12345 cache_creation=0 output=1") {
		t.Fatal(logs.String())
	}
}
func TestOnlyConfirmedRootRequestCanWarm(t *testing.T) {
	for _, kind := range []string{"subagent", "worker", "unconfirmed"} {
		t.Run(kind, func(t *testing.T) {
			p, u, _ := proxyFixture(t)
			normal(t, p, warmBody, false)
			p.Tick(context.Background(), time.Now().Add(55*time.Minute), policy(), true)
			if u.count() != 1 {
				t.Fatal("unconfirmed request warmed")
			}
		})
	}
	p, u, _ := proxyFixture(t)
	normal(t, p, warmBody, true)
	normal(t, p, warmBody, false)
	p.Tick(context.Background(), time.Now().Add(55*time.Minute), policy(), true)
	if u.count() != 2 {
		t.Fatal("child request inherited the root confirmation")
	}
}
func TestCapResetAndSwitchOff(t *testing.T) {
	p, u, _ := proxyFixture(t)
	normal(t, p, warmBody, true)
	for i := 0; i < 25; i++ {
		p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	}
	if u.count() != 25 {
		t.Fatalf("want real + 24 refreshes, got %d", u.count())
	}
	p.Input()
	normal(t, p, warmBody, true)
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	if u.count() != 27 {
		t.Fatal("real request did not reset cap")
	}
	off := policy()
	off.Enabled = false
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), off, true)
	if u.count() != 27 || p.last != nil || len(p.pending) != 0 {
		t.Fatal("disabled proxy retained or sent a request")
	}
	normal(t, p, warmBody, false)
	if u.count() != 28 {
		t.Fatal("switch off broke ordinary forwarding")
	}
}
func TestForgetIdleAndExpiredSnapshots(t *testing.T) {
	for _, why := range []string{"archive", "close", "compact", "model", "launcher", "disabled", "unknown-role"} {
		t.Run(why, func(t *testing.T) {
			p, u, _ := proxyFixture(t)
			normal(t, p, warmBody, true)
			p.Forget()
			p.Tick(context.Background(), time.Now().Add(55*time.Minute), policy(), true)
			if u.count() != 1 || p.last != nil || len(p.pending) != 0 {
				t.Fatal("invalidation failed")
			}
		})
	}
	p, u, _ := proxyFixture(t)
	normal(t, p, warmBody, true)
	at := lastAt(p)
	p.Tick(context.Background(), at.Add(54*time.Minute), policy(), true)
	p.Tick(context.Background(), at.Add(55*time.Minute), policy(), false)
	if u.count() != 1 {
		t.Fatal("early or busy refresh")
	}
	p.Tick(context.Background(), at.Add(time.Hour), policy(), true)
	if u.count() != 1 || p.last != nil {
		t.Fatal("expired cache rewritten")
	}
}
func TestReleasedProcessCanStillRefresh(t *testing.T) {
	p, u, _ := proxyFixture(t)
	normal(t, p, warmBody, true)
	p.CloseListener()
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	if u.count() != 2 {
		t.Fatal("idle release lost cache")
	}
}
func TestErrorsAreVisibleAndMissStopsWarming(t *testing.T) {
	p, u, logs := proxyFixture(t)
	normal(t, p, warmBody, true)
	u.mu.Lock()
	u.read = 0
	u.mu.Unlock()
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	p.Tick(context.Background(), time.Now().Add(110*time.Minute), policy(), true)
	if u.count() != 2 || p.last != nil {
		t.Fatal("kept spending after cache miss")
	}
	p.Input()
	u.mu.Lock()
	u.status = 429
	u.mu.Unlock()
	out := normal(t, p, warmBody, false)
	if string(out) != "private error api-key-example" {
		t.Fatal("upstream error swallowed")
	}
	if strings.Contains(logs.String(), "private error") || strings.Contains(logs.String(), "api-key-example") {
		t.Fatal("error leaked to logs")
	}
}
func TestStreamingFlushesBeforeUpstreamFinishes(t *testing.T) {
	finish := make(chan struct{})
	first := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		close(first)
		<-finish
		_, _ = io.WriteString(w, "data: last\n\n")
	}))
	defer srv.Close()
	p, err := New("stream-example", srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "POST", p.BaseURL()+"/v1/messages", strings.NewReader(warmBody))
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		close(finish)
		t.Fatal(err)
	}
	<-first
	buf := make([]byte, len("data: first\n\n"))
	_, err = io.ReadFull(resp.Body, buf)
	close(finish)
	if err != nil || string(buf) != "data: first\n\n" {
		t.Fatal("stream buffered")
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

func TestUncachedNormalRequestDoesNotSpendOnRefresh(t *testing.T) {
	p, u, _ := proxyFixture(t)
	u.mu.Lock()
	u.read = 0
	u.mu.Unlock()
	normal(t, p, warmBody, true)
	p.Tick(context.Background(), time.Now().Add(55*time.Minute), policy(), true)
	if u.count() != 1 {
		t.Fatal("warmed a prefix the provider never cached")
	}
}

// Claude Code asks for gzip, br and zstd. A provider that compresses its event stream would hand the response tap
// bytes it cannot read, and no request would ever be retained. The proxy asks the provider for identity instead.
func TestCompressionIsNotRequestedFromTheProvider(t *testing.T) {
	up := &warmUpstream{read: 12345}
	var asked atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Store(r.Header.Get("Accept-Encoding"))
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			up.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		z := gzip.NewWriter(w)
		rec := httptest.NewRecorder()
		up.ServeHTTP(rec, r)
		w.Header().Set("Content-Type", rec.Header().Get("Content-Type"))
		_, _ = z.Write(rec.Body.Bytes())
		_ = z.Close()
	}))
	t.Cleanup(srv.Close)
	p, err := New("session-example", srv.URL+"/provider", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	r, err := http.NewRequest(http.MethodPost, p.BaseURL()+"/v1/messages", strings.NewReader(warmBody))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	// A raw transport, as the CLI's: it neither adds its own encoding nor decodes for us.
	resp, err := (&http.Transport{DisableCompression: true}).RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if got, _ := asked.Load().(string); got != "" {
		t.Fatalf("provider was asked for %q", got)
	}
	if !bytes.Contains(out, []byte(`"id":"msg_1"`)) {
		t.Fatalf("stream not readable: %q", out)
	}
	p.Confirm("msg_1")
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	if up.count() != 2 {
		t.Fatalf("requests %d: the compressed stream never armed a refresh", up.count())
	}
}

// A subsequent Tick while the final allowed keepalive refresh (p.attempts == policy.MaxRequests) is
// still in flight must not call forgetLocked() and cancel that valid in-flight refresh; disabling
// the policy while a refresh is in flight must still cancel it immediately.
func TestTickDoesNotCancelInFlightFinalRefresh(t *testing.T) {
	t.Run("enabled_tick_preserves_inflight_final_refresh", func(t *testing.T) {
		started := make(chan struct{})
		var startedOnce sync.Once
		release := make(chan struct{})
		var releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		var cancelled atomic.Bool
		var refreshes atomic.Int32
		up := &warmUpstream{read: 12345}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(RequestKindHeader) == "cache-keepalive" {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				refreshes.Add(1)
				startedOnce.Do(func() { close(started) })
				select {
				case <-r.Context().Done():
					cancelled.Store(true)
					return
				case <-release:
				}
			}
			up.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(unblock)

		p, err := New("session-final-tick", srv.URL+"/provider", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)

		normal(t, p, warmBody, true)
		pol := &assistantwire.CacheKeepalive{Enabled: true, IntervalMinutes: 55, MaxRequests: 1}
		tickDone := make(chan struct{})
		tickAt := lastAt(p).Add(55 * time.Minute)
		go func() {
			defer close(tickDone)
			p.Tick(context.Background(), tickAt, pol, true)
		}()

		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("final refresh did not start")
		}

		// A second Tick arrives while the final refresh is in flight (p.attempts == 1 == MaxRequests).
		p.Tick(context.Background(), tickAt.Add(time.Minute), pol, true)
		unblock()

		select {
		case <-tickDone:
		case <-time.After(5 * time.Second):
			t.Fatal("in-flight Tick did not finish")
		}
		if cancelled.Load() {
			t.Fatal("concurrent Tick cancelled the in-flight final refresh")
		}
		if got := refreshes.Load(); got != 1 {
			t.Fatalf("refreshes = %d, want 1", got)
		}
		if got := up.count(); got != 2 {
			t.Fatalf("completed upstream requests = %d, want 2 (1 normal + 1 final refresh)", got)
		}
		if lastAt(p).IsZero() {
			t.Fatal("concurrent Tick wiped p.last before the final refresh completed")
		}
		// Once the final refresh has completed (p.attempts == MaxRequests), a subsequent Tick forgets p.last.
		p.Tick(context.Background(), tickAt.Add(2*time.Minute), pol, true)
		if !lastAt(p).IsZero() {
			t.Fatal("subsequent Tick after final refresh completed did not forget p.last")
		}
	})

	t.Run("disabled_policy_still_cancels_inflight_refresh", func(t *testing.T) {
		started := make(chan struct{})
		var startedOnce sync.Once
		cancelled := make(chan struct{})
		var cancelledOnce sync.Once
		cleanup := make(chan struct{})
		up := &warmUpstream{read: 12345}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get(RequestKindHeader) == "cache-keepalive" {
				_, _ = io.Copy(io.Discard, r.Body)
				startedOnce.Do(func() { close(started) })
				select {
				case <-r.Context().Done():
					cancelledOnce.Do(func() { close(cancelled) })
				case <-cleanup:
				}
				return
			}
			up.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		t.Cleanup(func() { close(cleanup) })

		p, err := New("session-disable-cancel", srv.URL+"/provider", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)

		normal(t, p, warmBody, true)
		pol := &assistantwire.CacheKeepalive{Enabled: true, IntervalMinutes: 55, MaxRequests: 1}
		tickDone := make(chan struct{})
		tickAt := lastAt(p).Add(55 * time.Minute)
		go func() {
			defer close(tickDone)
			p.Tick(context.Background(), tickAt, pol, true)
		}()

		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("refresh did not start")
		}

		off := &assistantwire.CacheKeepalive{Enabled: false, IntervalMinutes: 55, MaxRequests: 1}
		p.Tick(context.Background(), tickAt.Add(time.Second), off, true)

		select {
		case <-cancelled:
		case <-time.After(5 * time.Second):
			t.Fatal("disabled policy did not cancel in-flight refresh")
		}
		select {
		case <-tickDone:
		case <-time.After(5 * time.Second):
			t.Fatal("cancelled Tick did not finish")
		}
	})
}

// Calling Close more than once on the response body returned by roundTripper must not underflow
// p.active, which would permanently break Tick() and Discarded().
func TestResponseBodyDoubleCloseDoesNotUnderflowActive(t *testing.T) {
	p, up, _ := proxyFixture(t)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	t.Cleanup(transport.CloseIdleConnections)
	rt := roundTripper{p: p, transport: transport}

	req, err := http.NewRequest(http.MethodPost, p.upstream.String()+"/v1/messages", strings.NewReader(warmBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", "api-key-example")
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- resp.Body.Close()
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Close: %v", err)
		}
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("repeat Close: %v", err)
	}
	if !bytes.Contains(out, []byte(`"id":"msg_1"`)) {
		t.Fatalf("unexpected response: %s", out)
	}

	p.mu.Lock()
	active := p.active
	p.mu.Unlock()
	if active != 0 {
		t.Fatalf("p.active = %d after double Close, want 0", active)
	}

	p.Confirm("msg_1")
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	if got := up.count(); got != 2 {
		t.Fatalf("upstream count = %d after double Close + Tick, want 2", got)
	}

	p.CloseListener()
	p.Forget()
	if !p.Discarded() {
		t.Fatal("Discarded() = false after double Close + CloseListener + Forget")
	}
}

func TestNewWithProxyRoutesForwardAndKeepaliveThroughProxy(t *testing.T) {
	up := &warmUpstream{read: 4321}
	var proxyHits atomic.Int32
	var keepaliveHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "upstream.example" || !strings.HasPrefix(r.URL.Path, "/provider/") {
			http.Error(w, "unexpected target", http.StatusBadRequest)
			return
		}
		proxyHits.Add(1)
		if r.Header.Get(RequestKindHeader) == "cache-keepalive" {
			keepaliveHits.Add(1)
		}
		up.ServeHTTP(w, r)
	}))
	t.Cleanup(proxySrv.Close)
	proxyURL, err := url.Parse(proxySrv.URL)
	if err != nil {
		t.Fatal(err)
	}

	logs := &bytes.Buffer{}
	p, err := NewWithProxy("session-proxy", "http://upstream.example/provider", http.ProxyURL(proxyURL), func(f string, a ...any) {
		fmt.Fprintf(logs, f+"\n", a...)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)

	out := normal(t, p, warmBody, true)
	if !bytes.Contains(out, []byte(`"id":"msg_1"`)) {
		t.Fatalf("proxied stream failed: %s", out)
	}
	p.Tick(context.Background(), lastAt(p).Add(55*time.Minute), policy(), true)
	if got := proxyHits.Load(); got != 2 {
		t.Fatalf("proxy hits = %d, want 2 (normal + keepalive)", got)
	}
	if got := keepaliveHits.Load(); got != 1 {
		t.Fatalf("keepalive hits via proxy = %d, want 1", got)
	}
	if !strings.Contains(logs.String(), "cache_read=4321") {
		t.Fatalf("keepalive log missing cache_read: %s", logs.String())
	}

	// Passing a direct ProxyFunc replaces http.DefaultTransport's proxy function.
	directProxy := func(*http.Request) (*url.URL, error) { return nil, nil }
	direct, err := NewWithProxy("session-direct", "https://upstream.example/provider", directProxy, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(direct.Close)
	req, _ := http.NewRequest(http.MethodPost, "https://upstream.example/provider/v1/messages", nil)
	gotProxy, err := direct.client.Transport.(*http.Transport).Proxy(req)
	if err != nil || gotProxy != nil {
		t.Fatalf("direct proxy returned (%v, %v), want (nil, nil)", gotProxy, err)
	}
}

func TestClassifyUpstreamError(t *testing.T) {
	httpReq, _ := http.NewRequest(http.MethodPost, "http://upstream.example/v1/messages", nil)
	httpsReq, _ := http.NewRequest(http.MethodPost, "https://upstream.example/v1/messages", nil)

	for _, tc := range []struct {
		name                 string
		err                  error
		req                  *http.Request
		viaProxy, proxyError bool
		want                 string
	}{
		{"canceled", context.Canceled, httpsReq, false, false, "canceled"},
		{"deadline", context.DeadlineExceeded, httpsReq, false, false, "timeout"},
		{"dns", &net.DNSError{Err: "no such host", Name: "secret-host.example"}, httpsReq, false, false, "dns"},
		{"dns_timeout", &net.DNSError{Err: "i/o timeout", IsTimeout: true}, httpsReq, false, false, "timeout"},
		{"tls_record", tls.RecordHeaderError{Msg: "bad record"}, httpsReq, false, false, "tls"},
		{"tls_x509", x509.UnknownAuthorityError{}, httpsReq, false, false, "tls"},
		{"proxy_func_err", errors.New("proxy failed"), httpsReq, false, true, "proxy_connect"},
		{"proxyconnect", errors.New("proxyconnect tcp: dial tcp 127.0.0.1:8080: connect: connection refused"), httpsReq, true, false, "proxy_connect"},
		{"socks_connect", errors.New("socks connect tcp 127.0.0.1:1080->upstream.example:443: EOF"), httpsReq, true, false, "proxy_connect"},
		{"http_proxy_dial", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, httpReq, true, false, "proxy_connect"},
		{"https_connect_503", &url.Error{Op: "Post", URL: "https://upstream.example/v1/messages", Err: errors.New("Service Unavailable")}, httpsReq, true, false, "proxy_connect"},
		{"direct_dial", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}, httpsReq, false, false, "connect"},
		{"eof", fmt.Errorf("read secret path: %w", io.EOF), httpsReq, true, false, "eof"},
		{"unexpected_eof", fmt.Errorf("read secret path: %w", io.ErrUnexpectedEOF), httpsReq, false, false, "unexpected_eof"},
		{"reset", &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}, httpsReq, false, false, "conn_reset"},
		{"reset_message", errors.New("READ: Connection Reset By Peer"), httpsReq, true, false, "conn_reset"},
		{"pipe", &net.OpError{Op: "write", Net: "tcp", Err: syscall.EPIPE}, httpsReq, false, false, "broken_pipe"},
		{"pipe_message", errors.New("WRITE: Broken Pipe"), httpsReq, true, false, "broken_pipe"},
		{"generic", errors.New("unexpected EOF"), httpsReq, false, false, "upstream_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifyUpstreamError(tc.err, tc.req, tc.viaProxy, tc.proxyError); got != tc.want {
				t.Fatalf("classifyUpstreamError = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSanitizedErrorHandler(t *testing.T) {
	// End-to-end proxy connection failure: logs sanitized category and leaks no secrets, headers, body, or credentials.
	deadLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadAddr := deadLn.Addr().String()
	_ = deadLn.Close()
	deadProxyURL, _ := url.Parse("http://proxyuser:secretproxypass@" + deadAddr)

	var logMu sync.Mutex
	logs := &bytes.Buffer{}
	p, err := NewWithProxy("session-err", "http://upstream.example/provider", http.ProxyURL(deadProxyURL), func(f string, a ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(logs, f+"\n", a...)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)

	req, _ := http.NewRequest(http.MethodPost, p.BaseURL()+"/v1/messages", strings.NewReader(warmBody))
	req.Header.Set("X-Api-Key", "secret-api-key-example")
	req.Header.Set("Authorization", "Bearer secret-bearer-example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	logMu.Lock()
	gotLog := logs.String()
	logMu.Unlock()
	if !regexp.MustCompile(`^cache_proxy session=session-err error=proxy_connect via_proxy=true elapsed_ms=[0-9]+\n$`).MatchString(gotLog) {
		t.Fatalf("unexpected log: %q", gotLog)
	}
	for _, secret := range []string{"secret-api-key-example", "secret-bearer-example", "private prompt", "proxyuser", "secretproxypass", "upstream.example", deadAddr} {
		if strings.Contains(gotLog, secret) {
			t.Fatalf("sensitive text %q leaked into log: %q", secret, gotLog)
		}
	}

	// End-to-end TLS handshake error (untrusted self-signed cert) classifies as tls.
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(tlsSrv.Close)
	tlsLogs := &bytes.Buffer{}
	tp, err := NewWithProxy("session-tls", tlsSrv.URL, func(*http.Request) (*url.URL, error) { return nil, nil }, func(f string, a ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(tlsLogs, f+"\n", a...)
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tp.Close)
	treq, _ := http.NewRequest(http.MethodPost, tp.BaseURL()+"/v1/messages", strings.NewReader(warmBody))
	tresp, err := http.DefaultClient.Do(treq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, tresp.Body)
	_ = tresp.Body.Close()
	if tresp.StatusCode != http.StatusBadGateway {
		t.Fatalf("tls failure status = %d, want 502", tresp.StatusCode)
	}
	logMu.Lock()
	gotTLSLog := tlsLogs.String()
	logMu.Unlock()
	if !regexp.MustCompile(`^cache_proxy session=session-tls error=tls via_proxy=false elapsed_ms=[0-9]+\n$`).MatchString(gotTLSLog) {
		t.Fatalf("unexpected tls log: %q", gotTLSLog)
	}
}

func TestForwardErrorLogsActualRouteAndNoRequestData(t *testing.T) {
	upstream, _ := url.Parse("http://upstream.example/private-provider-path")
	proxy, _ := url.Parse("http://proxyuser:secretproxypass@proxy.example:8080")
	for _, viaProxy := range []bool{false, true} {
		t.Run(fmt.Sprint(viaProxy), func(t *testing.T) {
			var logs bytes.Buffer
			p := &Proxy{upstream: upstream, prefix: "/private-prefix", session: "session-route", logf: func(f string, a ...any) {
				fmt.Fprintf(&logs, f+"\n", a...)
			}}
			var selections int
			transport := &http.Transport{
				Proxy: func(r *http.Request) (*url.URL, error) {
					selections++
					if r.URL.Host == upstream.Host && viaProxy {
						return proxy, nil
					}
					return nil, nil
				},
				DialContext: func(context.Context, string, string) (net.Conn, error) {
					return nil, fmt.Errorf("private dial details: %w", io.ErrUnexpectedEOF)
				},
			}
			r := httptest.NewRequest(http.MethodPost, p.prefix+"/v1/messages?private-query=value", strings.NewReader(warmBody))
			r.Header.Set("Authorization", "Bearer private-bearer")
			w := httptest.NewRecorder()
			p.forwardProxy(transport).ServeHTTP(w, r)
			if w.Code != http.StatusBadGateway || w.Body.String() != "upstream request failed\n" {
				t.Fatalf("failure response = %d %q", w.Code, w.Body.String())
			}
			pattern := fmt.Sprintf(`^cache_proxy session=session-route error=unexpected_eof via_proxy=%t elapsed_ms=[0-9]+\n$`, viaProxy)
			if !regexp.MustCompile(pattern).MatchString(logs.String()) || selections != 1 {
				t.Fatalf("log = %q, proxy selections = %d", logs.String(), selections)
			}
		})
	}
}

type forwardTransportFunc func(*http.Request) (*http.Response, error)

func (f forwardTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMessagesForwardCircuitBreaker(t *testing.T) {
	u, _ := url.Parse("https://upstream.example/provider")
	p := &Proxy{upstream: u, prefix: "/cache"}
	var trips atomic.Int32
	p.SetTripHandler(func() {
		if !p.Tripped() {
			t.Error("callback ran before the proxy marked itself tripped")
		}
		trips.Add(1)
	})
	upstream := forwardTransportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		switch r.URL.Query().Get("outcome") {
		case "canceled":
			return nil, context.Canceled
		case "status":
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: http.NoBody}, nil
		default:
			return nil, io.EOF
		}
	})
	rp := p.forwardProxy(&http.Transport{})
	rp.Transport = roundTripper{p, upstream}
	p.client = &http.Client{Transport: upstream}
	request := func(method, path string, body io.Reader, want int) {
		w := httptest.NewRecorder()
		rp.ServeHTTP(w, httptest.NewRequest(method, p.prefix+path, body))
		if w.Code != want {
			t.Errorf("%s %s returned %d, want %d", method, path, w.Code, want)
		}
	}
	request(http.MethodPost, "/v1/messages?outcome=error", strings.NewReader(warmBody), http.StatusBadGateway)
	request(http.MethodGet, "/v1/models", nil, http.StatusBadGateway)
	request(http.MethodPost, "/v1/messages?outcome=canceled", strings.NewReader(warmBody), http.StatusBadGateway)
	at := time.Now()
	p.last = &captured{body: []byte(warmBody), header: make(http.Header), target: u.String() + "/v1/messages", at: at}
	p.Tick(t.Context(), at.Add(55*time.Minute), policy(), true)
	if p.Tripped() {
		t.Fatal("one message failure, a cancellation, another endpoint and a refresh tripped the proxy")
	}
	request(http.MethodPost, "/v1/messages?outcome=status", nil, http.StatusServiceUnavailable)
	request(http.MethodPost, "/v1/messages", strings.NewReader(warmBody), http.StatusBadGateway)
	if p.Tripped() || trips.Load() != 0 {
		t.Fatal("a message response with a non-2xx status did not reset the streak")
	}
	request(http.MethodGet, "/v1/models?outcome=status", nil, http.StatusServiceUnavailable)
	request(http.MethodPost, "/v1/messages?outcome=canceled", strings.NewReader(warmBody), http.StatusBadGateway)
	request(http.MethodPost, "/v1/messages", strings.NewReader(warmBody), http.StatusBadGateway)
	if !p.Tripped() || trips.Load() != 1 {
		t.Fatal("an unrelated response or cancellation reset the message failure streak")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { request(http.MethodPost, "/v1/messages", strings.NewReader(warmBody), http.StatusBadGateway) })
	}
	wg.Wait()
	if !p.Tripped() || trips.Load() != 1 {
		t.Fatalf("tripped = %t, callbacks = %d after repeated message failures", p.Tripped(), trips.Load())
	}
	p.Input()
	request(http.MethodPost, "/v1/messages?outcome=status", strings.NewReader(warmBody), http.StatusServiceUnavailable)
	if !p.Tripped() || !p.blocked || trips.Load() != 1 {
		t.Fatal("a tripped proxy was rearmed or stopped forwarding for its existing CLI")
	}
}

type singleReadCloser struct {
	data []byte
	read bool
}

func (s *singleReadCloser) Read(dst []byte) (int, error) {
	if s.read {
		return 0, io.EOF
	}
	s.read = true
	n := copy(dst, s.data)
	if n < len(s.data) {
		s.data = s.data[n:]
		s.read = false
		return n, nil
	}
	return n, io.EOF
}

func (s *singleReadCloser) Close() error { return nil }

func TestResponseTapSSEIsolationAndLargeChunk(t *testing.T) {
	t.Run("no_field_bleed_between_sse_events", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w,
				"event: ping\ndata: {\"type\":\"ping\",\"message\":{\"id\":\"stale\",\"usage\":{\"cache_read_input_tokens\":500}}}\n\n"+
					"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_uncached\",\"usage\":{\"output_tokens\":1}}}\n\n"+
					"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}))
		t.Cleanup(srv.Close)

		p, err := New("session-bleed", srv.URL+"/provider", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)

		normal(t, p, warmBody, false)
		p.Confirm("msg_uncached")
		if !lastAt(p).IsZero() {
			t.Fatal("uncached message_start armed keepalive from stale SSE usage fields")
		}
	})

	t.Run("large_single_chunk_preserves_leading_message_start", func(t *testing.T) {
		u, _ := url.Parse("https://upstream.example/provider")
		p := &Proxy{upstream: u, prefix: "/cache"}
		streamPayload := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_big\",\"usage\":{\"cache_read_input_tokens\":900}}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"text\":\"" + strings.Repeat("x", 80<<10) + "\"}\n\n"

		rt := roundTripper{p, forwardTransportFunc(func(r *http.Request) (*http.Response, error) {
			_, _ = io.ReadAll(r.Body)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       &singleReadCloser{data: []byte(streamPayload)},
				Request:    r,
			}, nil
		})}

		req := httptest.NewRequest(http.MethodPost, "https://upstream.example/provider/v1/messages", strings.NewReader(warmBody))
		req.Header.Set("Content-Type", "application/json")
		resp, err := rt.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 128<<10)
		for {
			_, err := resp.Body.Read(buf)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		_ = resp.Body.Close()

		p.Confirm("msg_big")
		if lastAt(p).IsZero() {
			t.Fatal("leading message_start in >64 KiB SSE chunk did not arm keepalive")
		}
	})
}

func TestBoundedBufferOverflowAndMixedCaseEventStream(t *testing.T) {
	t.Run("bounded_buffer_releases_on_overflow_and_ignores_trailing_writes", func(t *testing.T) {
		var b boundedBuffer
		chunk := make([]byte, 1<<20)
		for range 31 {
			if _, err := b.Write(chunk); err != nil {
				t.Fatal(err)
			}
		}
		// Exceed bodyMost (32 MiB), then write a small trailing slice that would otherwise fit under bodyMost.
		_, _ = b.Write(make([]byte, (2<<20)+1))
		_, _ = b.Write([]byte("trailing"))
		if b.Len() != 0 {
			t.Fatalf("boundedBuffer retained %d bytes after overflow, want 0", b.Len())
		}
		snap, over := b.snapshot()
		if !over || len(snap) != 0 {
			t.Fatalf("snapshot after overflow = (%d bytes, over=%v), want (0, true)", len(snap), over)
		}
	})

	t.Run("mixed_case_event_stream_content_type_arms_keepalive", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "Text/Event-Stream; charset=UTF-8")
			_, _ = io.WriteString(w,
				"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_mixed\",\"usage\":{\"cache_read_input_tokens\":777}}}\n\n"+
					"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		}))
		t.Cleanup(srv.Close)

		p, err := New("session-mixed-ct", srv.URL+"/provider", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)

		normal(t, p, warmBody, false)
		p.Confirm("msg_mixed")
		if lastAt(p).IsZero() {
			t.Fatal("mixed-case Text/Event-Stream Content-Type failed to arm keepalive")
		}
	})
}
