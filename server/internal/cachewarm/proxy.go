package cachewarm

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/osproc"
)

const bodyMost = 32 << 20
const RequestKindHeader = "X-Persona-Request-Kind"
const forwardFailureLimit = 2

type captured struct {
	body         []byte
	header       http.Header
	target       string
	at           time.Time
	generation   uint64
	sessionID    string
	promptTokens int
}

// Proxy belongs to one native Claude conversation, not to its process: an idle
// process may be released after twenty minutes while its cache is still useful.
// No body, header, response text or upstream error is logged or written to disk.
type Proxy struct {
	mu            sync.Mutex
	session       string
	server        *http.Server
	listener      net.Listener
	upstream      *url.URL
	prefix        string
	client        *http.Client
	logf          func(string, ...any)
	last          *captured
	pending       map[string]*captured
	confirmed     map[string]bool
	generation    uint64
	attempts      int
	next          time.Time
	active        int
	blocked       bool
	cancel        context.CancelFunc
	checking      bool
	released      bool
	failures      int
	tripped       bool
	onTrip        func()
	adapter       ProviderAdapter
	authorization string
	lowHits       int
	activity      uint64
}

func New(session, upstream string, logf func(string, ...any)) (*Proxy, error) {
	return NewWithProxy(session, upstream, nil, logf)
}

// NewWithProxy creates a Proxy whose upstream transport uses proxy (both for
// forwarded requests and background keepalive refreshes). When proxy is nil,
// the cloned http.DefaultTransport proxy behavior is retained.
func NewWithProxy(session, upstream string, proxy func(*http.Request) (*url.URL, error), logf func(string, ...any), adapters ...ProviderAdapter) (*Proxy, error) {
	u, err := url.Parse(upstream)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, &url.Error{Op: "cache proxy", URL: "", Err: errInvalidUpstream{}}
	}
	ln, err := osproc.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	key := make([]byte, 24)
	if _, err = rand.Read(key); err != nil {
		_ = ln.Close()
		return nil, err
	}
	p := &Proxy{session: session, upstream: u, listener: ln, prefix: "/" + hex.EncodeToString(key), logf: logf, pending: map[string]*captured{}, confirmed: map[string]bool{}}
	p.adapter = AnthropicAdapter{}
	if len(adapters) > 0 && adapters[0] != nil {
		p.adapter = adapters[0]
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	if proxy != nil {
		transport.Proxy = proxy
	}
	p.client = &http.Client{Transport: transport, Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	rp := p.forwardProxy(transport)
	p.server = &http.Server{ReadHeaderTimeout: 30 * time.Second, ErrorLog: log.New(io.Discard, "", 0), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, p.prefix+"/") {
			http.NotFound(w, r)
			return
		}
		rp.ServeHTTP(w, r)
	})}
	go func() { _ = p.server.Serve(ln) }()
	return p, nil
}

type forwardAttemptKey struct{}

type forwardAttempt struct {
	started        time.Time
	viaProxy       bool
	proxyError     bool
	transportError bool
}

func (p *Proxy) forwardProxy(transport *http.Transport) *httputil.ReverseProxy {
	if route := transport.Proxy; route != nil {
		transport.Proxy = func(r *http.Request) (*url.URL, error) {
			u, err := route(r)
			// The transport selects the route synchronously for each RoundTrip.
			if attempt, ok := r.Context().Value(forwardAttemptKey{}).(*forwardAttempt); ok {
				attempt.viaProxy, attempt.proxyError = u != nil, err != nil
			}
			return u, err
		}
	}
	return &httputil.ReverseProxy{FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0),
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Path = strings.TrimPrefix(r.Out.URL.Path, p.prefix)
			r.Out.URL.RawPath = strings.TrimPrefix(r.Out.URL.RawPath, p.prefix)
			r.SetURL(p.upstream)
			r.Out.Host = p.upstream.Host
			// The response tap reads message_start from the stream. Claude Code asks for gzip, br and zstd, which
			// the transport would hand back undecoded; a compressed stream never armed a refresh. Loopback to the
			// CLI needs no compression, so ask the provider for identity (the transport adds no encoding of its own).
			if p.provider().Match(r.Out.Method, r.Out.URL.Path) {
				r.Out.Header.Del("Accept-Encoding")
			}
			r.Out = r.Out.WithContext(context.WithValue(r.Out.Context(), forwardAttemptKey{}, &forwardAttempt{}))
		},
		Transport:    roundTripper{p, transport},
		ErrorHandler: p.forwardError,
	}
}

func (p *Proxy) forwardError(w http.ResponseWriter, r *http.Request, err error) {
	attempt, _ := r.Context().Value(forwardAttemptKey{}).(*forwardAttempt)
	var viaProxy, proxyError bool
	var elapsed int64
	if attempt != nil {
		viaProxy, proxyError = attempt.viaProxy, attempt.proxyError
		if !attempt.started.IsZero() {
			elapsed = time.Since(attempt.started).Milliseconds()
		}
	}
	kind := classifyUpstreamError(err, r, viaProxy, proxyError)
	if p.logf != nil {
		p.logf("cache_proxy session=%s error=%s via_proxy=%t elapsed_ms=%d", p.session, kind, viaProxy, elapsed)
	}
	if attempt != nil && attempt.transportError && kind != "canceled" && p.provider().Match(r.Method, r.URL.Path) {
		p.recordForwardFailure()
	}
	http.Error(w, "upstream request failed", http.StatusBadGateway)
}

// classifyUpstreamError maps a transport failure to a fixed, sanitized category
// so logs never include upstream error text, URLs, headers, bodies or secrets.
func classifyUpstreamError(err error, r *http.Request, viaProxy, proxyError bool) string {
	if err == nil {
		return "upstream_error"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsTimeout {
			return "timeout"
		}
		return "dns"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	var tlsCertErr *tls.CertificateVerificationError
	var tlsRecordErr tls.RecordHeaderError
	var tlsAlertErr tls.AlertError
	var x509Unknown x509.UnknownAuthorityError
	var x509Host x509.HostnameError
	var x509Invalid x509.CertificateInvalidError
	var x509Roots x509.SystemRootsError
	if errors.As(err, &tlsCertErr) || errors.As(err, &tlsRecordErr) || errors.As(err, &tlsAlertErr) ||
		errors.As(err, &x509Unknown) || errors.As(err, &x509Host) || errors.As(err, &x509Invalid) || errors.As(err, &x509Roots) {
		return "tls"
	}
	if proxyError {
		return "proxy_connect"
	}
	low := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.Is(err, syscall.ECONNRESET) || strings.Contains(low, "connection reset by peer"):
		return "conn_reset"
	case errors.Is(err, syscall.EPIPE) || strings.Contains(low, "broken pipe"):
		return "broken_pipe"
	}
	if strings.Contains(low, "proxyconnect") || strings.Contains(low, "socks connect") || strings.Contains(low, "proxy authentication required") {
		return "proxy_connect"
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		if viaProxy {
			return "proxy_connect"
		}
		return "connect"
	}
	if viaProxy && r != nil && r.URL != nil && r.URL.Scheme == "https" && isProxyConnectStatusError(err) {
		return "proxy_connect"
	}
	return "upstream_error"
}

// isProxyConnectStatusError reports whether err is a bare HTTP status text
// returned by net/http when an HTTPS proxy rejects CONNECT with a non-200 code.
func isProxyConnectStatusError(err error) bool {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		err = urlErr.Err
	}
	msg := strings.TrimSpace(err.Error())
	for _, code := range []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusProxyAuthRequired,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	} {
		if msg == http.StatusText(code) {
			return true
		}
	}
	return false
}

type errInvalidUpstream struct{}

func (errInvalidUpstream) Error() string { return "unsupported upstream" }
func (p *Proxy) BaseURL() string         { return "http://" + p.listener.Addr().String() + p.prefix }

// SetTripHandler registers a callback before the caller exposes BaseURL to the CLI.
func (p *Proxy) SetTripHandler(f func()) {
	p.mu.Lock()
	p.onTrip = f
	p.mu.Unlock()
}

// Tripped reports whether forwarding on this proxy has failed repeatedly.
func (p *Proxy) Tripped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tripped
}

func (p *Proxy) recordForwardFailure() {
	p.mu.Lock()
	if p.tripped {
		p.mu.Unlock()
		return
	}
	p.failures++
	if p.failures < forwardFailureLimit {
		p.mu.Unlock()
		return
	}
	p.tripped, p.blocked = true, true
	p.forgetLocked()
	onTrip := p.onTrip
	p.mu.Unlock()
	if onTrip != nil {
		onTrip()
	}
}

// Forget cancels refreshes and discards all retained secrets; forwarding remains
// available until the CLI exits, so toggling off or archiving cannot break it.
func (p *Proxy) Forget() { p.mu.Lock(); defer p.mu.Unlock(); p.forgetLocked(); p.blocked = true }
func (p *Proxy) forgetLocked() {
	p.generation++
	p.last = nil
	p.authorization = ""
	p.lowHits = 0
	p.pending = map[string]*captured{}
	p.confirmed = map[string]bool{}
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}
func (p *Proxy) Close() { p.Forget(); _ = p.server.Close(); p.client.CloseIdleConnections() }
func (p *Proxy) CloseListener() {
	p.mu.Lock()
	p.released = true
	p.pending = map[string]*captured{}
	p.confirmed = map[string]bool{}
	p.mu.Unlock()
	_ = p.server.Close()
}

// Discarded lets the node retire a released process's empty proxy and transport.
func (p *Proxy) Discarded() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.released && p.last == nil && p.active == 0 && !p.checking
}

// Input invalidates a pre-input snapshot before Claude can compact or prepare the
// next provider request. Only a subsequent confirmed root request rearms it.
func (p *Proxy) Input() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.forgetLocked()
	p.attempts = 0
	p.blocked = p.tripped
}

// Confirm accepts only a root message_start observed on the CLI's stream-json.
// Provider traffic alone cannot distinguish an inherited subagent's endpoint.
func (p *Proxy) Confirm(id string) {
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.blocked {
		return
	}
	if c := p.pending[id]; c != nil {
		p.commitLocked(c)
		return
	}
	if len(p.confirmed) >= 8 {
		p.confirmed = map[string]bool{}
	}
	p.confirmed[id] = true
}
func (p *Proxy) commitLocked(c *captured) {
	if c.generation != p.generation || p.blocked {
		return
	}
	p.last = c
	p.lowHits = 0
	p.attempts = 0
	p.next = c.at
	p.pending = map[string]*captured{}
	p.confirmed = map[string]bool{}
}
func (p *Proxy) candidate(id string, c *captured) {
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.blocked || c.generation != p.generation {
		return
	}
	if p.confirmed[id] {
		p.commitLocked(c)
		return
	}
	if len(p.pending) >= 1 {
		p.pending = map[string]*captured{}
	}
	p.pending[id] = c
}

// Tick is called with freshly manager-authorized policy and execution identity.
// No manager answer, role removal, archive, compaction or a switch fails closed.
// This never writes to the CLI or to the conversation/event/notification stores.
func (p *Proxy) Tick(ctx context.Context, now time.Time, policy *assistantwire.CacheKeepalive, idle bool) {
	p.mu.Lock()
	cloud := p.provider().settings(nil, &assistantwire.CacheKeepalive{}).passiveAuth
	if policy == nil || !policy.Enabled || !policy.Valid() || cloud && !policy.CloudCode.Enabled {
		p.forgetLocked()
		p.blocked = true
		p.mu.Unlock()
		return
	}
	if p.checking {
		p.mu.Unlock()
		return
	}
	c := p.last
	if p.attempts >= policy.MaxRequests {
		p.forgetLocked()
		p.mu.Unlock()
		return
	}
	if !idle || p.blocked || p.active != 0 || c == nil {
		p.mu.Unlock()
		return
	}
	settings := p.provider().settings(c.body, policy)
	if c.promptTokens < settings.minContext || now.Before(p.next.Add(settings.interval)) {
		p.mu.Unlock()
		return
	}
	if now.Sub(c.at) >= time.Hour {
		p.forgetLocked()
		p.mu.Unlock()
		return
	}
	body, target, err := p.provider().replay(c.body, c.target)
	if err != nil || cloud && p.authorization == "" {
		p.forgetLocked()
		p.mu.Unlock()
		return
	}
	header := c.header.Clone()
	if cloud {
		header.Set("Authorization", p.authorization)
	}
	run, cancel := context.WithTimeout(ctx, 2*time.Minute)
	p.cancel = cancel
	p.checking = true
	p.attempts++
	p.next = now
	generation := p.generation
	activity := p.activity
	p.mu.Unlock()
	defer cancel()
	req, err := http.NewRequestWithContext(run, http.MethodPost, target, bytes.NewReader(body))
	var usage tokenUsage
	valid := false
	if err == nil {
		req.Header = header
		req.Header.Del("Content-Length")
		req.Header.Del("Accept-Encoding")
		req.Header.Set("Accept", "application/json")
		req.Header.Set(RequestKindHeader, "cache-keepalive")
		if resp, e := p.client.Do(req); e == nil {
			if !cloud || resp.StatusCode >= 200 && resp.StatusCode < 300 {
				data, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
				if e == nil {
					_, usage, valid = p.provider().usage(data, false)
					valid = valid && resp.StatusCode >= 200 && resp.StatusCode < 300
				}
			}
			_ = resp.Body.Close()
		}
	}
	p.mu.Lock()
	p.checking = false
	if p.generation == generation && p.activity == activity {
		p.cancel = nil
		if cloud && valid {
			if usage.CacheRead == 0 || float64(usage.CacheRead)/float64(usage.Prompt) < 0.30 {
				p.lowHits++
			} else {
				p.lowHits = 0
			}
			if p.lowHits >= 2 {
				p.forgetLocked()
				p.blocked = true
			} else {
				copy := *c
				copy.at = now
				p.last = &copy
			}
		} else if valid && usage.CacheRead > 0 {
			copy := *c
			copy.at = now
			p.last = &copy
		} else {
			p.forgetLocked()
			if cloud {
				p.blocked = true
			}
		}
	}
	p.mu.Unlock()
	if p.logf != nil {
		p.logf("cache_keepalive session=%s at=%s cache_read=%d cache_creation=%d output=%d", p.session, now.UTC().Format(time.RFC3339), usage.CacheRead, usage.CacheCreation, usage.Output)
	}
}

type roundTripper struct {
	p         *Proxy
	transport http.RoundTripper
}

func (rt roundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	p := rt.p
	messages := p.provider().Match(r.Method, r.URL.Path)
	cloud := p.provider().settings(nil, &assistantwire.CacheKeepalive{}).passiveAuth
	if cloud && r.Header.Get("Authorization") != "" {
		p.mu.Lock()
		if !p.blocked {
			p.authorization = r.Header.Get("Authorization")
		}
		p.mu.Unlock()
	}
	if r.Method != http.MethodPost || !messages || r.Body == nil {
		return rt.forward(r, messages)
	}
	// A normal request immediately cancels an in-flight refresh, never waiting for it.
	p.mu.Lock()
	if cloud {
		if p.cancel != nil {
			p.cancel()
			p.cancel = nil
		}
		p.activity++
	} else {
		p.forgetLocked()
	}
	p.attempts = 0
	p.active++
	gen := p.generation
	blocked := p.blocked
	p.mu.Unlock()
	var capture *boundedBuffer
	if !blocked {
		capture = &boundedBuffer{}
		r.Body = &teeBody{Reader: io.TeeReader(r.Body, capture), Closer: r.Body}
	}
	at := time.Now()
	resp, err := rt.forward(r, true)
	if err != nil {
		p.mu.Lock()
		p.active--
		p.mu.Unlock()
		return resp, err
	}
	var c *captured
	valid := !blocked && capture != nil && resp.StatusCode >= 200 && resp.StatusCode < 300
	if valid {
		capturedBody, over := capture.snapshot()
		if over {
			valid = false
		} else if _, _, e := p.provider().replay(capturedBody, r.URL.String()); e != nil {
			valid = false
		} else {
			c = &captured{body: capturedBody, header: r.Header.Clone(), target: r.URL.String(), at: at, generation: gen, sessionID: p.provider().session(capturedBody)}
			if cloud {
				c.header.Del("Authorization")
			}
		}
	}
	stream := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	var tap io.Writer = &responseTap{p: p, c: c, valid: valid, stream: stream}
	if cloud {
		tap = &cloudResponseTap{p: p, c: c, valid: valid, stream: stream}
	}
	originalBody := resp.Body
	if originalBody == nil {
		originalBody = http.NoBody
	}
	var closeOnce sync.Once
	var closeErr error
	resp.Body = &teeBody{
		Reader: io.TeeReader(originalBody, tap),
		Closer: closeFunc(func() error {
			closeOnce.Do(func() {
				p.mu.Lock()
				p.active--
				p.mu.Unlock()
				closeErr = originalBody.Close()
			})
			return closeErr
		}),
	}
	return resp, nil
}

func (rt roundTripper) forward(r *http.Request, messages bool) (*http.Response, error) {
	attempt, _ := r.Context().Value(forwardAttemptKey{}).(*forwardAttempt)
	if attempt != nil {
		attempt.started = time.Now()
	}
	resp, err := rt.transport.RoundTrip(r)
	if attempt != nil {
		attempt.transportError = err != nil
	}
	if messages && err == nil {
		rt.p.mu.Lock()
		rt.p.failures = 0
		rt.p.mu.Unlock()
	}
	return resp, err
}

type boundedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
	over bool
}

func (b *boundedBuffer) Write(v []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(v)
	if b.over {
		return n, nil
	}
	if b.Len()+n > bodyMost {
		b.over = true
		b.Buffer = bytes.Buffer{}
		return n, nil
	}
	_, _ = b.Buffer.Write(v)
	return n, nil
}

func (b *boundedBuffer) snapshot() ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.over {
		return nil, true
	}
	return bytes.Clone(b.Bytes()), false
}

type teeBody struct {
	io.Reader
	io.Closer
}
type closeFunc func() error

func (f closeFunc) Close() error { return f() }

type responseTap struct {
	p                   *Proxy
	c                   *captured
	valid, stream, done bool
	scanned             int
	buf                 []byte
}

func (t *responseTap) Write(v []byte) (int, error) {
	n := len(v)
	if !t.valid || t.done {
		return n, nil
	}
	const maxTapBuf = 64 << 10
	if !t.stream {
		if len(t.buf)+n > maxTapBuf {
			t.done = true
			t.buf = nil
			return n, nil
		}
		t.buf = append(t.buf, v...)
		if id, u, ok := t.p.provider().usage(t.buf, false); json.Valid(t.buf) && ok && id != "" && (u.CacheRead > 0 || u.CacheCreation > 0) {
			t.p.candidate(id, t.c)
			t.done = true
			t.buf = nil
		}
		return n, nil
	}
	rem := maxTapBuf - t.scanned
	capped := n >= rem
	chunk := v
	if n > rem {
		chunk = v[:rem]
	}
	t.scanned += len(chunk)
	t.buf = append(t.buf, chunk...)
	for {
		i := bytes.IndexByte(t.buf, '\n')
		if i < 0 {
			break
		}
		line := bytes.TrimSpace(t.buf[:i])
		t.buf = t.buf[i+1:]
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		if id, u, ok := t.p.provider().usage(bytes.TrimSpace(line[5:]), true); json.Valid(bytes.TrimSpace(line[5:])) && ok && id != "" && (u.CacheRead > 0 || u.CacheCreation > 0) {
			t.p.candidate(id, t.c)
			t.done = true
			t.buf = nil
			break
		}
	}
	if !t.done && capped {
		t.done = true
		t.buf = nil
	}
	return n, nil
}
