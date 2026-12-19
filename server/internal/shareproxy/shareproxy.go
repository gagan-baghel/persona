// Package shareproxy exposes the public sharing routes through an authenticated loopback upstream.
package shareproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/textproto"
	"net/url"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/netproxy"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/publicpage"
	"github.com/nwverse/persona/server/internal/shareproof"
	"golang.org/x/net/http/httpguts"
	"golang.org/x/net/netutil"
)

const (
	maxResponse    = 1 << 20
	maxRelays      = 16
	maxConnections = 64
)

var csp = publicpage.ShareViewerCSP()

// Config pins both the external authority and a literal-loopback upstream. Listen must be unprivileged.
type Config struct {
	Listen, Upstream, PublicOrigin string
	IngressKey                     []byte
}

func endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(u.Host, "\\ \t\r\n") {
		return nil, errors.New("invalid HTTP endpoint")
	}
	portStr := u.Port()
	if !netproxy.ValidPort(portStr) || portStr[0] == '0' {
		return nil, errors.New("endpoint needs an explicit valid port")
	}
	u.Host = strings.ToLower(u.Host)
	return u, nil
}

func validate(c Config) (*url.URL, *url.URL, error) {
	if len(c.IngressKey) != 32 {
		return nil, nil, errors.New("a private 256-bit sharing ingress key is required")
	}
	upstream, err := endpoint(c.Upstream)
	if err != nil {
		return nil, nil, err
	}
	ip, err := netip.ParseAddr(upstream.Hostname())
	if err != nil || !ip.IsLoopback() {
		return nil, nil, errors.New("upstream must be literal loopback")
	}
	origin, err := endpoint(c.PublicOrigin)
	if err != nil {
		return nil, nil, err
	}
	_, p, err := net.SplitHostPort(c.Listen)
	port, _ := strconv.Atoi(origin.Port()) // endpoint checked the canonical port.
	if err != nil || port < 1024 || p != origin.Port() || p == upstream.Port() {
		return nil, nil, errors.New("listen needs an independent unprivileged origin port")
	}
	return upstream, origin, nil
}

var safetyHeaders = http.Header{
	"Cache-Control":                {"no-store"},
	"Content-Security-Policy":      {csp},
	"X-Content-Type-Options":       {"nosniff"},
	"Referrer-Policy":              {"no-referrer"},
	"X-Robots-Tag":                 {"noindex, noarchive, nofollow"},
	"Cross-Origin-Resource-Policy": {"same-origin"},
	"X-Frame-Options":              {"DENY"},
}

func setSafetyHeaders(h http.Header) {
	// One backing array holds both the local value and the validated upstream copy.
	values := make([][2]string, len(safetyHeaders))
	for k, vs := range safetyHeaders {
		values[0][0] = vs[0]
		h[k] = values[0][:1]
		values = values[1:]
	}
}

func localError(w http.ResponseWriter, status int, code string) {
	setSafetyHeaders(w.Header())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, "{\"code\":%q}\n", code)
}

func localNotFound(w http.ResponseWriter, r *http.Request) {
	setSafetyHeaders(w.Header())
	apiPath := r != nil && strings.HasPrefix(r.URL.Path, "/api/")
	if publicpage.WantsJSON(r, apiPath) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		if r == nil || r.Method != http.MethodHead {
			_, _ = io.WriteString(w, "{\"code\":\"not_found\"}\n")
		}
		return
	}
	publicpage.WriteUnavailableHTML(w, r, http.StatusNotFound)
}

func publicPath(p string) bool {
	if publicpage.IsFaviconPath(p) {
		return true
	}
	for _, prefix := range []string{"/share/", shareproof.APIPrefix} {
		if token, ok := strings.CutPrefix(p, prefix); ok {
			return len(token) == 64 && validName(token, false)
		}
	}
	asset, ok := strings.CutPrefix(p, "/share-assets/")
	return ok && len(asset) <= 256 && !strings.Contains(asset, "..") &&
		(strings.HasSuffix(asset, ".js") || strings.HasSuffix(asset, ".css")) && validName(asset, true)
}

func validName(s string, dots bool) bool {
	for i := range len(s) {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || dots && c == '.') {
			return false
		}
	}
	return true
}

func hasUpgradeRequest(h http.Header) bool {
	if len(h["Upgrade"]) != 0 {
		return true
	}
	for _, line := range h["Connection"] {
		for token := range strings.SplitSeq(line, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

var publicMedia = map[string]bool{"application/json": true, "text/html": true, "text/css": true, "text/javascript": true, "application/javascript": true, "text/plain": true, "image/png": true, "image/x-icon": true}

func boundedResponse(r *http.Response) (*bytes.Buffer, error) {
	defer r.Body.Close()
	if !slices.Contains([]int{200, 400, 404, 409, 429}, r.StatusCode) {
		return nil, errors.New("unexpected upstream status")
	}
	for _, k := range []string{"Set-Cookie", "Location", "Www-Authenticate", "Content-Encoding"} {
		if len(r.Header[k]) != 0 {
			return nil, errors.New("unexpected upstream response")
		}
	}
	types := r.Header["Content-Type"]
	if len(types) != 1 || r.ContentLength > maxResponse {
		return nil, errors.New("unexpected upstream response")
	}
	if !publicMedia[types[0]] {
		kind, _, err := mime.ParseMediaType(types[0])
		if err != nil || !publicMedia[kind] {
			return nil, errors.New("unexpected upstream content type")
		}
	}
	body, err := stageResponse(r.Body, r.ContentLength)
	if err != nil {
		return nil, err
	}
	h := safetyHeaders.Clone()
	h.Set("Content-Type", types[0])
	if retry := r.Header.Get("Retry-After"); retry != "" {
		if n, err := strconv.Atoi(retry); err == nil && n >= 1 && n <= 3600 {
			h.Set("Retry-After", retry)
		}
	}
	r.Header = h
	return body, nil
}

// shutdownGrace bounds how long Serve waits for in-flight HTTP requests to drain on cancellation.
var shutdownGrace = 5 * time.Second

// Handler rejects nonpublic traffic before proxying, even if a client forges the application's Host.
func Handler(c Config) (http.Handler, error) {
	h, _, err := handlerWithTransport(c)
	return h, err
}

func handlerWithTransport(c Config) (http.Handler, *http.Transport, error) {
	upstream, origin, err := validate(c)
	if err != nil {
		return nil, nil, err
	}
	h, transport := sharingHandler(c, upstream, origin)
	return h, transport, nil
}

// A configured query parameter limit makes ReverseProxy re-encode even valid queries.
func cleanShareQuery(raw string) string {
	if raw == "" {
		return raw
	}
	configured := queryLimitSet(os.Getenv("GODEBUG"), buildQueryLimit())
	if configured || strings.ContainsAny(raw, ";%") || strings.Count(raw, "&") >= 10000 {
		if values, err := url.ParseQuery(raw); configured || err != nil {
			return values.Encode()
		}
	}
	return raw
}

func queryLimitSet(settings string, fallback bool) bool {
	for setting := range strings.SplitSeq(settings, ",") {
		if value, ok := strings.CutPrefix(setting, "urlmaxqueryparams="); ok {
			fallback = value != "" // later settings override earlier and build defaults
		}
	}
	return fallback
}

var buildQueryLimit = sync.OnceValue(func() bool {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "DefaultGODEBUG" {
				return queryLimitSet(setting.Value, false)
			}
		}
	}
	return false
})

// Only valid HTTP field names can match a header. Trim HTTP whitespace alone.
func removeConnectionFields(h http.Header) {
	for _, line := range h.Values("Connection") {
		for key := range strings.SplitSeq(line, ",") {
			if key = textproto.TrimString(key); httpguts.ValidHeaderFieldName(key) {
				h.Del(key)
			}
		}
	}
}

// A canceled RoundTrip can return while the transport is still delivering an interim response.
func shareRoundTrip(ctx context.Context, transport *http.Transport, out *http.Request, w http.ResponseWriter) (*http.Response, error) {
	var mu sync.Mutex
	done := false
	trace := &httptrace.ClientTrace{Got1xxResponse: func(code int, headers textproto.MIMEHeader) error {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			h := http.Header(headers).Clone()
			removeConnectionFields(h)
			for _, link := range h["Link"] {
				w.Header().Add("Link", link)
			}
			w.WriteHeader(code)
			clear(w.Header())
		}
		return nil
	}}
	res, err := transport.RoundTrip(out.WithContext(httptrace.WithClientTrace(ctx, trace)))
	mu.Lock()
	done = true
	mu.Unlock()
	return res, err
}

func sharingHandler(c Config, upstream, origin *url.URL) (http.Handler, *http.Transport) {
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		DisableCompression: true, MaxConnsPerHost: maxRelays, MaxIdleConnsPerHost: maxRelays,
		IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 5 * time.Second, MaxResponseHeaderBytes: 16 << 10}
	c.IngressKey = append([]byte(nil), c.IngressKey...)
	var lostAuthentication atomic.Bool
	slots := make(chan struct{}, maxRelays)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.EqualFold(r.Host, origin.Host) || r.URL.IsAbs() || r.URL.RawPath != "" || r.URL.Opaque != "" || !publicPath(r.URL.Path) || len(r.RequestURI) > 4096 || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || hasUpgradeRequest(r.Header) {
			localNotFound(w, r)
			return
		}
		scoped := strings.HasPrefix(r.URL.Path, shareproof.APIPrefix) // publicPath already validated the token
		var peer netip.Addr
		if scoped {
			var ok bool
			if peer, ok = shareproof.Peer(r.RemoteAddr); !ok {
				localNotFound(w, r)
				return
			}
			if lostAuthentication.Load() {
				localError(w, 502, "unavailable")
				return
			}
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.Header().Set("Retry-After", "15")
			localError(w, 429, "busy")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		target := *upstream
		target.Path, target.RawQuery, target.ForceQuery = r.URL.Path, cleanShareQuery(r.URL.RawQuery), r.URL.ForceQuery
		out := &http.Request{Method: http.MethodGet, URL: &target, Host: origin.Host, Header: make(http.Header)}
		for _, k := range []string{"Accept", "Accept-Language"} {
			if value := r.Header.Get(k); value != "" {
				out.Header.Set(k, value)
			}
		}
		out.Header.Set("Cache-Control", "no-store")
		out.Header.Set("User-Agent", "Persona-share-http")
		if scoped {
			out.Header.Set(shareproof.Header, shareproof.Sign(c.IngressKey, out, peer, time.Now()))
		}
		setSafetyHeaders(w.Header())
		res, err := shareRoundTrip(ctx, transport, out, w)
		if err != nil {
			localError(w, 502, "unavailable")
			return
		}
		// A 101 authenticates with its original headers, then fails the public status check.
		if res.StatusCode != http.StatusSwitchingProtocols {
			removeConnectionFields(res.Header)
		}
		if scoped && res.Header.Get(shareproof.Acknowledgement) != shareproof.Accepted {
			lostAuthentication.Store(true)
			res.Body.Close()
			localError(w, 502, "unavailable")
			return
		}
		body, err := boundedResponse(res)
		if err != nil {
			localError(w, 502, "unavailable")
			return
		}
		defer releaseBody(body)
		dst := w.Header()
		for k, vs := range res.Header {
			if prior := dst[k]; len(prior) != 0 {
				vs = append(prior, vs...)
			}
			dst[k] = vs
		}
		w.WriteHeader(res.StatusCode)
		if n, err := w.Write(body.Bytes()); (err != nil || n != body.Len()) && r.Context().Value(http.ServerContextKey) != nil {
			panic(http.ErrAbortHandler)
		}
	}), transport
}

// Serve opens the public listener after probing ingress and drains active requests on cancellation.
func Serve(ctx context.Context, c Config) error {
	upstream, origin, err := validate(c)
	if err != nil {
		return err
	}
	if err := probeIngress(ctx, upstream, origin, c.IngressKey); err != nil {
		return err
	}
	h, transport := sharingHandler(c, upstream, origin)
	defer transport.CloseIdleConnections()
	listener, err := osproc.Listen("tcp", c.Listen)
	if err != nil {
		return errors.New("sharing HTTP listener unavailable")
	}
	server := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0)}
	server.RegisterOnShutdown(transport.CloseIdleConnections)
	return serveListener(ctx, server, netutil.LimitListener(listener, maxConnections), shutdownGrace)
}

func serveListener(ctx context.Context, server *http.Server, listener net.Listener, grace time.Duration) error {
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err := <-served:
		_ = server.Close()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return errors.New("sharing HTTP server stopped")
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
	}
	<-served
	return nil
}

func Run(ctx context.Context, args []string, output io.Writer) error {
	f := flag.NewFlagSet("share-http", flag.ContinueOnError)
	f.SetOutput(output)
	var c Config
	var configPath string
	f.StringVar(&configPath, "hub-config", "", "owned mode0600 hub configuration containing sharing.ingress_key")
	f.StringVar(&c.Listen, "listen", "", "independent unprivileged HTTP listen address")
	f.StringVar(&c.Upstream, "upstream", "", "literal-loopback HTTP hub origin with explicit port")
	f.StringVar(&c.PublicOrigin, "public-origin", "", "configured independent HTTP sharing origin with explicit port")
	usage := "usage: " + clitext.CommandName() + " share-http --listen <address> --upstream <loopback HTTP origin> --public-origin <HTTP sharing origin> --hub-config <private configuration>"
	if len(args) == 1 && args[0] == "help" {
		f.Usage()
		return flag.ErrHelp
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return clitext.UsageError(usage)
	}
	if f.NArg() != 0 {
		return clitext.UsageError("share-http accepts only its named flags")
	}
	if configPath == "" || c.Listen == "" || c.Upstream == "" || c.PublicOrigin == "" {
		return clitext.UsageError(usage)
	}
	var err error
	if c.IngressKey, err = readIngressKey(configPath); err != nil {
		return err
	}
	return Serve(ctx, c)
}

// readIngressKey reads only a private owned regular configuration file, without logging its values.
func readIngressKey(path string) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm() != 0o600 || !osproc.OwnedByMe(before) {
		return nil, errors.New("share-http needs an owned mode0600 hub configuration")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("sharing ingress configuration unavailable")
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		return nil, errors.New("sharing ingress configuration changed")
	}
	body, err := io.ReadAll(io.LimitReader(f, maxResponse+1))
	var config struct {
		Sharing struct {
			IngressKey string `json:"ingress_key"`
		} `json:"sharing"`
	}
	if err != nil || len(body) > maxResponse || json.Unmarshal(body, &config) != nil {
		return nil, errors.New("invalid sharing ingress configuration")
	}
	key := shareproof.DecodeKey(config.Sharing.IngressKey)
	if len(key) != 32 {
		return nil, errors.New("configure the private sharing ingress key first")
	}
	return key, nil
}

// probeIngress verifies the hub's local proof support before opening the public listener.
func probeIngress(ctx context.Context, upstream, origin *url.URL, key []byte) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream.String()+shareproof.APIPrefix+strings.Repeat("A", 64), nil)
	if err != nil {
		return errors.New("sharing ingress probe unavailable")
	}
	r.Host = origin.Host
	r.Header.Set(shareproof.Header, shareproof.Sign(key, r, netip.AddrFrom4([4]byte{127, 0, 0, 1}), time.Now()))
	transport := &http.Transport{Proxy: nil, DisableCompression: true, MaxResponseHeaderBytes: 16 << 10}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(r)
	if err != nil {
		return errors.New("sharing ingress authentication probe failed")
	}
	defer res.Body.Close()
	if res.Header.Get(shareproof.Acknowledgement) != shareproof.Accepted || !slices.Contains([]int{200, 404, 429}, res.StatusCode) {
		return errors.New("upstream does not authenticate sharing ingress requests")
	}
	return nil
}

// Idle staging buffers are bounded independently of the active relay limit.
var (
	smallBodies  = make(chan *bytes.Buffer, 4)
	mediumBodies = make(chan *bytes.Buffer, 2)
	largeBodies  = make(chan *bytes.Buffer, 2)
)

func bodyPool(size int64) chan *bytes.Buffer {
	switch {
	case size <= 8<<10:
		return smallBodies
	case size <= 128<<10:
		return mediumBodies
	default:
		return largeBodies
	}
}

func stageResponse(src io.Reader, length int64) (*bytes.Buffer, error) {
	var b *bytes.Buffer
	select {
	case b = <-bodyPool(length):
	default:
		b = new(bytes.Buffer)
	}
	if length > 0 {
		b.Grow(int(length) + bytes.MinRead)
	}
	_, err := b.ReadFrom(io.LimitReader(src, maxResponse+1))
	if err != nil || b.Len() > maxResponse {
		releaseBody(b)
		return nil, errors.New("upstream response budget")
	}
	return b, nil
}

func releaseBody(b *bytes.Buffer) {
	clear(b.Bytes())
	b.Reset()
	select {
	case bodyPool(int64(b.Cap() - bytes.MinRead)) <- b:
	default:
	}
}
