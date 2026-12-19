package link

import (
	"cmp"
	"container/list"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/osproc"
)

// The paired hub dials the connector's pinned TLS listener in passive mode.

// Passive mode's endpoints and port.
const (
	ConnectorPairPath   = "/api/v1/connector/pair"
	ConnectorInfoPath   = "/api/v1/connector/info"
	ConnectorStreamPath = "/api/v1/connector/stream"
	DefaultListen       = ":18663"
)

// PingHeader carries the hub's interval and pong timeout in milliseconds. Older peers use local defaults.
const PingHeader = "X-Persona-Ping"

// MachineNameHeader carries the hub's URL query-escaped name for this computer.
const MachineNameHeader = "X-Persona-Machine-Name"

// PingHeaderValue is PingHeader's value for a heartbeat.
func PingHeaderValue(every, timeout time.Duration) string {
	return strconv.FormatInt(every.Milliseconds(), 10) + " " + strconv.FormatInt(timeout.Milliseconds(), 10)
}

// pingFromHeader reads PingHeader's value; ok is false when it is missing or not two numbers that PingTimes takes.
func pingFromHeader(v string) (every, timeout time.Duration, ok bool) {
	f := strings.Fields(v)
	if len(f) != 2 {
		return 0, 0, false
	}
	e, err1 := strconv.ParseInt(f[0], 10, 64)
	t, err2 := strconv.ParseInt(f[1], 10, 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return PingTimesMS(e, t)
}

// PairCodeLife is how long a pairing code from `persona-link pair --listen` is good for (a setting).
const PairCodeLife = 10 * time.Minute

// Passive is passive mode's part of link.json.
type Passive struct {
	Listen      string `json:"listen,omitempty"` // where persona-link listens ("" means DefaultListen)
	HubID       string `json:"hub_id,omitempty"` // The hub that paired, as it said: its id and name, and what it calls this computer
	HubName     string `json:"hub_name,omitempty"`
	Machine     string `json:"machine,omitempty"`
	MachineName string `json:"machine_name,omitempty"` // the most recent name supplied by the paired hub
	// TokenSHA256 is the hex SHA-256 of the credential that hub made up: the credential itself is not kept here.
	TokenSHA256 string     `json:"token_sha256,omitempty"`
	PairedAt    *time.Time `json:"paired_at,omitempty"`
	Code        *PairCode  `json:"code,omitempty"` // the pairing code waiting for a hub, by its hash; used once, then gone
}

// PairCode is a one-time pairing code, by its hash, and until when it is good.
type PairCode struct {
	SHA256  string    `json:"sha256"`
	Expires time.Time `json:"expires"`
}

func (c *Config) passiveConfig() Passive {
	if c.Passive != nil {
		return *c.Passive
	}
	return Passive{}
}

// Paired reports whether a hub credential is installed.

func (p *Passive) Paired() bool { return p != nil && p.TokenSHA256 != "" }

// ListenAddr is where to listen.
func (p *Passive) ListenAddr() string {
	if p == nil || p.Listen == "" {
		return DefaultListen
	}
	return p.Listen
}

// CodeUntil is when the waiting pairing code runs out; zero when there is none, or it ran out.
func (p *Passive) CodeUntil(now time.Time) time.Time {
	if p == nil || p.Code == nil || !now.Before(p.Code.Expires) {
		return time.Time{}
	}
	return p.Code.Expires
}

func hashHex(s string) string { return sha256Hex([]byte(s)) }

// sameHash compares a secret's hash with a kept one in constant time.
func sameHash(secret, kept string) bool {
	if len(kept) != hex.EncodedLen(sha256.Size) {
		return false
	}
	sum := sha256.Sum256([]byte(secret))
	var encoded [2 * sha256.Size]byte
	hex.Encode(encoded[:], sum[:])
	return subtle.ConstantTimeCompare(encoded[:], []byte(kept)) == 1
}

// newCode is a pairing code: 128 random bits.
func newCode() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "jc_" + base64.RawURLEncoding.EncodeToString(b)
}

// portNumber accepts one to five decimal digits in the range 0–65535.
func portNumber(s string) (int, bool) {
	if len(s) > 5 {
		return 0, false
	}
	port, err := strconv.ParseUint(s, 10, 16)
	return int(port), err == nil
}

// ValidPort says whether s is a port another computer can dial: digits only, 1–65535.
func ValidPort(s string) bool {
	n, ok := portNumber(s)
	return ok && n >= 1
}

// validDialAddr says whether a (host:port) is an address the hub can dial: a host, a ValidPort, and a URL that parses.
func validDialAddr(a string) bool {
	host, port, err := net.SplitHostPort(a)
	if err != nil || host == "" || !ValidPort(port) {
		return false
	}
	_, err = url.Parse("https://" + a)
	return err == nil
}

// NormalizeListen accepts a bare port or IP:port and defaults an empty input to DefaultListen.
func NormalizeListen(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return DefaultListen, nil
	}
	if _, ok := portNumber(raw); ok {
		raw = ":" + raw
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", NewTextError("link-errors.listen_invalid", nil, i18n.Args{"address": strconv.Quote(raw)})
	}
	if _, ok := portNumber(port); !ok {
		return "", NewTextError("link-errors.listen_port_invalid", nil, i18n.Args{"address": strconv.Quote(raw)})
	}
	if host != "" {
		ip, err := netip.ParseAddr(host)
		if err != nil || ip.Zone() != "" {
			return "", NewTextError("link-errors.listen_host_invalid", nil, i18n.Args{"address": strconv.Quote(raw)})
		}
		host = ip.String()
	}
	return net.JoinHostPort(host, port), nil
}

// normalizeAddr makes host:port of an address typed with --addr (a name, an IP, with or without the port).
func normalizeAddr(raw, listen string) (string, error) {
	raw = strings.TrimSpace(raw)
	host, port := raw, ""
	if h, p, err := net.SplitHostPort(raw); err == nil {
		host, port = h, p
	}
	host = strings.Trim(host, "[]")
	if port == "" {
		_, port, _ = net.SplitHostPort(listen)
	}
	if !ValidPort(port) {
		return "", NewTextError("link-errors.address_port_required", nil, i18n.Args{"address": strconv.Quote(raw)})
	}
	if host == "" || strings.ContainsAny(host, "/?#@ ") {
		return "", NewTextError("link-errors.address_invalid", nil, i18n.Args{"address": strconv.Quote(raw)})
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", NewTextError("link-errors.address_zone", nil, i18n.Args{"address": strconv.Quote(raw)})
		}
		host = ip.String()
	}
	return net.JoinHostPort(host, port), nil
}

// ErrNoAddress: no address of this computer to put in a pairing link.
var ErrNoAddress = NewTextError("link-errors.no_local_address", nil)

// PairInvite is what `persona-link pair --listen` hands the person: the link for the hub's admin page and what is in it.
type PairInvite struct {
	Link       string    `json:"link"`
	LegacyLink string    `json:"legacy_link,omitempty"` // same invitation for baseline hubs
	Addrs      []string  `json:"addrs"`
	FP         string    `json:"fp"`
	Listen     string    `json:"listen"`
	Expires    time.Time `json:"expires"`
}

// PairListen retains both existing credentials while issuing a single-use passive invitation.
func PairListen(path, listen string, addrs []string, now time.Time) (*PairInvite, error) {
	if listen != "" {
		l, err := NormalizeListen(listen)
		if err != nil {
			return nil, err
		}
		listen = l
	} else if c, err := Read(path); err == nil && c.Passive != nil {
		listen = c.Passive.ListenAddr()
	} else {
		listen = DefaultListen
	}
	var out []string
	for _, a := range addrs {
		n, err := normalizeAddr(a, listen)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if len(out) == 0 {
		found, err := ListenCandidates(listen)
		if err != nil {
			return nil, NewTextError("link-errors.local_addresses_failed", err)
		}
		if len(found) == 0 {
			return nil, ErrNoAddress
		}
		out = found
	}
	var fp string
	code := newCode()
	expires := now.Add(PairCodeLife)
	err := Update(path, func(c *Config) error {
		var err error
		if fp, err = Identity(TLSDir(path)); err != nil {
			return NewTextError("link-errors.tls_identity", err)
		}
		if c.Passive == nil {
			c.Passive = &Passive{}
		}
		c.Passive.Listen = listen
		c.Passive.Code = &PairCode{SHA256: hashHex(code), Expires: expires}
		c.Mode = ModePassive
		return nil
	})
	if err != nil {
		return nil, err
	}
	invite := ConnectorLink(out, fp, code)
	return &PairInvite{Link: invite, LegacyLink: LegacyPairLink(invite), Addrs: out, FP: fp, Listen: listen, Expires: expires}, nil
}

// ConnectorLink is the pairing link of passive mode: persona://connector?addr=…[&addr=…]&fp=…&code=…, addresses best first.
func ConnectorLink(addrs []string, fp, code string) string {
	var b strings.Builder
	b.WriteString("persona://connector?")
	for _, a := range addrs {
		b.WriteString("addr=" + url.QueryEscape(a) + "&")
	}
	b.WriteString("fp=" + url.QueryEscape(fp) + "&code=" + url.QueryEscape(code))
	return b.String()
}

// ParseConnectorLink reads a link ConnectorLink made: the addresses (host:port, best first), the pin and the code.
func ParseConnectorLink(raw string) (addrs []string, fp, code string, err error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !pairScheme(u.Scheme) || u.Host != "connector" {
		return nil, "", "", NewTextError("link-errors.connector_link_invalid", nil)
	}
	q := u.Query()
	fp, code = q.Get("fp"), q.Get("code")
	for _, a := range q["addr"] {
		if validDialAddr(a) {
			addrs = append(addrs, a)
		}
	}
	if fp == "" || code == "" || len(addrs) == 0 {
		return nil, "", "", NewTextError("link-errors.connector_link_incomplete", nil)
	}
	return addrs, fp, code, nil
}

// SetMode preserves both pairings and optionally sets the passive listen address.
func SetMode(path, mode, listen string) (*Config, error) {
	if mode != ModeActive && mode != ModePassive {
		return nil, NewTextError("link-errors.mode_invalid", nil, i18n.Args{"active": ModeActive, "passive": ModePassive})
	}
	if listen != "" {
		l, err := NormalizeListen(listen)
		if err != nil {
			return nil, err
		}
		listen = l
	}
	var out Config
	err := Update(path, func(c *Config) error {
		c.Mode = mode
		if mode == ModePassive || listen != "" {
			if c.Passive == nil {
				c.Passive = &Passive{}
			}
			c.Passive.Listen = cmp.Or(listen, c.Passive.Listen, DefaultListen)
		}
		out = *c
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// Pairing codes and credentials share a per-source failure budget, including LAN and loopback addresses.
const (
	authFailures   = 10               // failures within authWindow that block a source
	authWindow     = time.Minute      // from a source's first failure in this round
	authBlock      = 15 * time.Minute // how long a blocked source waits
	authMaxSources = 4096             // sources tracked at once
)

// Both queues are ordered by expiry using times sampled under the limiter lock.
type authBucket struct {
	key      netip.Addr
	failures int
	until    time.Time
}

type authLimiter struct {
	mu               sync.Mutex
	buckets          map[netip.Addr]*list.Element // elements hold *authBucket
	pending, blocked list.List
	failures, max    int
	window, block    time.Duration
	now              func() time.Time
}

func newAuthLimiter() *authLimiter {
	return &authLimiter{buckets: make(map[netip.Addr]*list.Element), failures: authFailures,
		max: authMaxSources, window: authWindow, block: authBlock, now: time.Now}
}

// IPv4 counts per address, IPv6 per /64. Invalid addresses share the zero key.
func sourceKey(ip netip.Addr) netip.Addr {
	ip = ip.Unmap().WithZone("")
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().Addr()
	}
	return ip
}

func (l *authLimiter) remove(e *list.Element) {
	b := e.Value.(*authBucket)
	delete(l.buckets, b.key)
	if b.failures >= l.failures {
		l.blocked.Remove(e)
	} else {
		l.pending.Remove(e)
	}
}

// check enforces the requesting source's failure budget.
func (l *authLimiter) check(key netip.Addr, valid func(time.Time) bool) (wait time.Duration, ok bool) {
	wait, ok, _ = l.admit(key, valid)
	return
}

// admit checks and charges atomically. A nil callback only checks for a block before I/O.
func (l *authLimiter) admit(key netip.Addr, valid func(time.Time) bool) (wait time.Duration, ok, blocked bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.buckets[key]
	var b *authBucket
	if e != nil {
		b = e.Value.(*authBucket)
		if !now.Before(b.until) {
			l.remove(e)
			e, b = nil, nil
		}
	}
	if b != nil && b.failures >= l.failures {
		return b.until.Sub(now), false, false
	}
	if valid == nil || valid(now) {
		return 0, true, false
	}
	if b == nil {
		// Reclaim an expired block first. A live block yields only if every entry is blocked.
		if oldest := l.blocked.Front(); len(l.buckets) == l.max && oldest != nil &&
			(l.pending.Len() == 0 || !now.Before(oldest.Value.(*authBucket).until)) {
			l.remove(oldest)
		}
		if len(l.buckets) < l.max {
			b = new(authBucket)
			e = l.pending.PushBack(b)
		} else {
			e = l.pending.Front()
			b = e.Value.(*authBucket)
			delete(l.buckets, b.key)
			l.pending.MoveToBack(e)
		}
		*b = authBucket{key: key}
		l.buckets[key] = e
	}
	if b.failures == 0 {
		b.until = now.Add(l.window)
	}
	b.failures++
	if b.failures == l.failures {
		b.until = now.Add(l.block)
		l.pending.Remove(e)
		l.buckets[key] = l.blocked.PushBack(b)
	}
	return 0, false, b.failures == l.failures
}

// The passive listener trades a single-use pairing code for a credential and authenticates subsequent hub requests.

// errBadCode: the pairing code is wrong, ran out or was used.
var errBadCode = errors.New("bad pairing code")

// pairBodyMax caps a pairing request (a settings value).
const pairBodyMax = 16 << 10

// Bound the whole HTTP request until WebSocket hijacking clears the deadline.
var passiveReadTimeout = 30 * time.Second

// A stream close distinguishes credential replacement from shutdown.
const (
	closeCredential = CloseRevoked              // 4002, as active mode's revoked credential
	closeStopping   = websocket.StatusGoingAway // 1001
)

// passive is one listener's state.
type passive struct {
	o       Options
	rep     *reporter
	id      *identity
	lim     *authLimiter
	listen  string // as shown: ":18663", or the address it is bound to
	stopped chan struct{}
	// handlers: the streams' handlers still running (serve waits for them when it stops).
	handlers sync.WaitGroup

	// syncMu serializes reading link.json and applying it to s.cfg (lock order: syncMu -> mu).
	syncMu  sync.Mutex
	mu      sync.Mutex
	cfg     Passive
	streams map[*pstream]struct{}
	addrs   []string
	// lastSeen and from identify the last hub request. seenSaid rate-limits status writes.
	lastSeen time.Time
	from     string
	seenSaid time.Time
	// node: whether the last stream got through to the resident node (online | offline), and why not.
	node, nodeErr string
	// Attention expires with its credential or after the hub stops refreshing it.
	attention *Attention
	// logged, suppressed: refusals are logged at most every refusalLog.
	logged     time.Time
	suppressed int

	// Hooks pause at the file-lock and memory-publication boundaries for concurrency tests.
	testAfterPairUpdate func()
	// testReadConfig, when non-nil in tests, replaces Read inside syncFromDisk.
	testReadConfig func(string) (*Config, error)
	// Runs after the name update releases the file lock.
	testAfterKeepNameUpdate func()
	// testDialNode, when non-nil in tests, overrides dialing the resident node socket in stream.
	testDialNode func() (net.Conn, error)
}

// pstream is a stream from the hub to the resident node.
type pstream struct {
	token string // the hash of the credential it came with
	since time.Time
	from  string
	end   func(code websocket.StatusCode, reason string)
}

const refusalLog = 30 * time.Second // at most one line per this about refused requests (a setting)

// runPassive retries a failed listener with backoff until the configuration changes or ctx ends.
func runPassive(ctx context.Context, o Options, rep *reporter) {
	rep.switchTo(ModePassive)
	lim := o.limiter
	if lim == nil {
		lim = newAuthLimiter()
	}
	var b backoff
	for ctx.Err() == nil {
		was := stampOf(o.Path) // a change from here on (another port, say) cuts the waits below short
		c, err := Read(o.Path)
		if err != nil {
			rep.replace(Status{State: "waiting", Error: err.Error()})
			o.waitWithProbe(ctx, b.next(), was, nil)
			continue
		}
		p := c.passiveConfig()
		listen := p.ListenAddr()
		id, err := loadIdentity(TLSDir(o.Path), time.Now())
		if err != nil {
			rep.replace(Status{State: "waiting", Listen: listen, Error: defaultText("link-errors.tls_identity", i18n.Args{"error": err})})
			o.waitWithProbe(ctx, b.next(), was, nil)
			continue
		}
		ln, err := osproc.Listen("tcp", listen)
		if err != nil {
			wait := b.next()
			retry := time.Now().Add(wait)
			o.Logf("passive: listen %s: %v; next attempt in %s", listen, err, wait.Round(time.Second))
			rep.replace(Status{State: "waiting", Listen: listen, Machine: p.Machine, HubName: p.HubName, MachineName: p.MachineName, Retry: &retry,
				Error: defaultText("link-errors.listen_failed", i18n.Args{"listen": listen, "error": describeListen(err)})})
			o.waitWithProbe(ctx, wait, was, nil)
			continue
		}
		b = backoff{}
		s := &passive{o: o, rep: rep, id: id, lim: lim, listen: shownListen(listen, ln.Addr()), cfg: p,
			streams: map[*pstream]struct{}{}, stopped: make(chan struct{})}
		s.serve(ctx, ln)
	}
}

func describeListen(err error) string {
	switch {
	case errors.Is(err, os.ErrPermission):
		return defaultText("link-errors.listen_permission")
	case errors.Is(err, syscall.EADDRINUSE), strings.Contains(err.Error(), "address already in use"), strings.Contains(err.Error(), "Only one usage"):
		return defaultText("link-errors.listen_in_use")
	case errors.Is(err, syscall.EADDRNOTAVAIL), strings.Contains(err.Error(), "assign requested address"):
		return defaultText("link-errors.listen_address_missing")
	}
	return err.Error()
}

// shownListen is where the listener is, as people write it: ":18663" for every address.
func shownListen(listen string, bound net.Addr) string {
	host, _, _ := net.SplitHostPort(listen)
	ap, err := netip.ParseAddrPort(bound.String())
	if err != nil {
		return listen
	}
	if host == "" || ap.Addr().IsUnspecified() {
		if host != netip.IPv4Unspecified().String() {
			host = ""
		}
		return net.JoinHostPort(host, strconv.Itoa(int(ap.Port())))
	}
	return ap.String()
}

func (s *passive) httpServer() *http.Server {
	return &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       passiveReadTimeout,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"},
			GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return s.id.certificate(time.Now()) }},
		// Handshakes that fail (scanners, a hub that pinned another key) are not news: counted in, not printed one by one.
		ErrorLog: log.New(writerFunc(func(p []byte) { s.refusal("tls: %s", strings.TrimSpace(string(p))) }), "", 0),
	}
}

// serve runs the listener on ln until ctx ends or link.json moves it elsewhere.
func (s *passive) serve(ctx context.Context, ln net.Listener) {
	o := s.o
	srv := s.httpServer()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.ServeTLS(ln, "", "")
	}()
	// The addresses the hub may use: the configured host (all of them when none) with the port actually bound.
	cfg := s.config()
	listenAddr := cfg.ListenAddr()
	host, _, _ := net.SplitHostPort(listenAddr)
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	reachable := net.JoinHostPort(host, port)
	refreshAddrs := func() {
		addrs, _ := ListenCandidates(reachable)
		s.mu.Lock()
		s.addrs = addrs
		s.reportLocked()
		s.mu.Unlock()
	}
	o.Logf("passive: listening on %s (connector %s)", s.listen, s.id.fp)
	refreshAddrs()
	was := stampOf(o.Path)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for running := true; running; {
		select {
		case <-ctx.Done():
			running = false
		case <-o.Check: // the network changed: the addresses to show
			refreshAddrs()
		case <-tick.C:
			s.dropStaleAttention(time.Now())
			now := stampOf(o.Path)
			if now.Equal(was) {
				continue
			}
			was = now
			modeOK, addr, err := s.syncFromDisk(nil, listenAddr)
			if err != nil || !modeOK {
				running = false // Run's watcher ends ctx as well
				continue
			}
			if addr != listenAddr {
				o.Logf("passive: moving from %s to %s", listenAddr, addr)
				running = false
				continue
			}
		}
	}
	s.mu.Lock()
	close(s.stopped)
	for st := range s.streams {
		st.end(closeStopping, "persona-link stopped listening")
	}
	s.mu.Unlock()
	_ = srv.Close() // the listener and connections still speaking HTTP; the streams are hijacked: ended above
	<-done
	// Their close handshakes take a moment (coder/websocket waits up to 5 s for the hub's answer).
	waited := make(chan struct{})
	go func() { s.handlers.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
	}
	o.Logf("passive: stopped listening on %s", s.listen)
}

// config is passive mode's part of link.json as the listener last took it in.
func (s *passive) config() Passive {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

func (s *passive) setConfigLocked(p Passive) bool {
	changed := !samePassive(s.cfg, p)
	if s.attention != nil && (!p.Paired() || p.TokenSHA256 != s.cfg.TokenSHA256) {
		s.attention, changed = nil, true
	}
	s.cfg = p
	for st := range s.streams {
		if !p.Paired() || st.token != p.TokenSHA256 {
			st.end(closeCredential, "credential replaced")
		}
	}
	return changed
}

type pairSync struct {
	paired    Passive
	prevToken string
	from      string
}

// Serialize disk reload and publication. A transient read may publish only against the previous credential.
func (s *passive) syncFromDisk(ps *pairSync, expectedListen string) (modeOK bool, listenAddr string, err error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	read := Read
	if s.testReadConfig != nil {
		read = s.testReadConfig
	}
	c, err := read(s.o.Path)
	if err != nil || c.CurrentMode() != ModePassive {
		// Let the stopping listener send closeStopping to its existing streams.
		if expectedListen != "" {
			return false, "", err
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) && ps != nil {
			s.o.Logf("passive: reload after pair: %v", err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		switch {
		case err == nil || errors.Is(err, os.ErrNotExist):
			if !samePassive(s.cfg, Passive{}) || s.attention != nil {
				s.cfg, s.attention = Passive{}, nil
				s.reportLocked()
			}
		case ps != nil && s.cfg.TokenSHA256 == ps.prevToken:
			s.applyPairLocked(ps.paired, ps)
		}
		return false, "", err
	}
	cur := c.passiveConfig()
	listenAddr = cur.ListenAddr()
	if expectedListen != "" && listenAddr != expectedListen {
		return true, listenAddr, nil
	}
	s.mu.Lock()
	s.applyPairLocked(cur, ps)
	s.mu.Unlock()
	return true, listenAddr, nil
}

func (s *passive) applyPairLocked(cur Passive, ps *pairSync) {
	changed := s.setConfigLocked(cur)
	if ps != nil && samePairing(cur, ps.paired) {
		s.seenLocked(ps.from, changed)
	} else if changed {
		s.reportLocked()
	}
}

func sameTimePtr(a, b *time.Time) bool { return a == b || (a != nil && b != nil && a.Equal(*b)) }

func samePairCode(a, b *PairCode) bool {
	return a == b || (a != nil && b != nil && a.SHA256 == b.SHA256 && a.Expires.Equal(b.Expires))
}

func samePassive(a, b Passive) bool {
	return sameCredentials(a, b) && a.Listen == b.Listen && a.MachineName == b.MachineName && samePairCode(a.Code, b.Code)
}

func samePairing(a, b Passive) bool { return a.Paired() && sameCredentials(a, b) }

func sameCredentials(a, b Passive) bool {
	return a.TokenSHA256 == b.TokenSHA256 && a.HubID == b.HubID && a.HubName == b.HubName &&
		a.Machine == b.Machine && sameTimePtr(a.PairedAt, b.PairedAt)
}

// Caller holds mu across this check and publication of the authenticated result.
func (s *passive) currentCredential(p Passive) bool {
	return s.cfg.Paired() && s.cfg.TokenSHA256 == p.TokenSHA256
}

// Recheck the generation after I/O. The caller holds mu through publication on success.
func (s *passive) lockCredential(w http.ResponseWriter, p Passive) bool {
	s.mu.Lock()
	if s.currentCredential(p) {
		return true
	}
	s.mu.Unlock()
	writeError(w, http.StatusUnauthorized, "unauthorized", wrongCredential)
	return false
}

// reportLocked publishes the listener and its newest open stream.
func (s *passive) reportLocked() {
	now := time.Now()
	st := Status{Listen: s.listen, Machine: s.cfg.Machine, HubName: s.cfg.HubName, MachineName: s.cfg.MachineName, Addrs: s.addrs,
		Node: s.node, NodeError: s.nodeErr, Attention: s.attention}
	if !s.lastSeen.IsZero() {
		seen := s.lastSeen
		st.LastSeen, st.From = &seen, s.from
	}
	if until := s.cfg.CodeUntil(now); !until.IsZero() {
		st.CodeExpires = &until
	}
	var newest *pstream
	for p := range s.streams {
		if newest == nil || p.since.After(newest.since) {
			newest = p
		}
	}
	switch {
	case newest != nil:
		since := newest.since
		st.State, st.Since, st.Address = "connected", &since, newest.from
	case s.cfg.Paired():
		st.State = "listening"
	default:
		st.State = "unpaired"
	}
	s.seenSaid = now
	s.rep.replace(st)
}

// Publish credential and contact metadata under the same lock, throttling unchanged status writes.
func (s *passive) seenLocked(from string, changed bool) {
	now := time.Now()
	report := changed || from != s.from || now.Sub(s.seenSaid) > 30*time.Second
	s.lastSeen, s.from = now, from
	if report {
		s.reportLocked()
	}
}

func (s *passive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodPost && r.URL.Path == ConnectorPairPath:
		s.pair(w, r)
	case r.Method == http.MethodGet && r.URL.Path == ConnectorInfoPath:
		s.info(w, r)
	case r.Method == http.MethodPost && r.URL.Path == ConnectorAttentionPath:
		s.takeAttention(w, r)
	case r.Method == http.MethodGet && r.URL.Path == ConnectorStreamPath:
		s.stream(w, r)
	default: // nothing else is here: no shell, no files, no forwarding
		writeError(w, http.StatusNotFound, "not_found", "")
	}
}

func remoteIP(r *http.Request) netip.Addr {
	ap, _ := netip.ParseAddrPort(r.RemoteAddr)
	return ap.Addr().Unmap().WithZone("")
}

func remoteHost(r *http.Request) string {
	if ip := remoteIP(r); ip.IsValid() {
		return ip.String()
	}
	return r.RemoteAddr
}

func rateLimited(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int((wait+time.Second-1)/time.Second))))
	writeError(w, http.StatusTooManyRequests, "rate_limited", defaultText("link-peer.rate_limited"))
}

func (s *passive) refuse(w http.ResponseWriter, r *http.Request, code, message string, blocked bool) {
	s.refusal("refused %s %s from %s: %s (blocked %v)", r.Method, r.URL.Path, maskSource(remoteIP(r)), code, blocked)
	writeError(w, http.StatusUnauthorized, code, message)
}

// refusal logs a refused request or handshake, at most one line every refusalLog with how many were left out.
func (s *passive) refusal(format string, args ...any) {
	s.mu.Lock()
	now := time.Now()
	if now.Sub(s.logged) < refusalLog {
		s.suppressed++
		s.mu.Unlock()
		return
	}
	n := s.suppressed
	s.logged, s.suppressed = now, 0
	s.mu.Unlock()
	if n > 0 {
		format += fmt.Sprintf(" (%d more left out)", n)
	}
	s.o.Logf("passive: "+format, args...)
}

// maskSource is a source for the log: its /24 or /64, not the address.
func maskSource(ip netip.Addr) string {
	if !ip.IsValid() {
		return "unknown"
	}
	bits := 64
	if ip.Is4() {
		bits = 24
	}
	return netip.PrefixFrom(ip, bits).Masked().String()
}

// wrongCredential answers a request without the paired hub's credential.
var wrongCredential = defaultText("link-peer.wrong_credential")

// authorized admits r when it carries the paired hub's credential, and answers it otherwise (429 blocked, 401 refused).
func (s *passive) authorized(w http.ResponseWriter, r *http.Request) (Passive, bool) {
	key := sourceKey(remoteIP(r))
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	hasToken := bearer && token != ""
	if wait, _ := s.lim.check(key, nil); wait > 0 {
		rateLimited(w, wait)
		return Passive{}, false
	}
	p := s.config()
	wait, ok, blocked := s.lim.admit(key, func(time.Time) bool {
		return hasToken && p.Paired() && sameHash(token, p.TokenSHA256)
	})
	if wait > 0 {
		rateLimited(w, wait)
	} else if !ok {
		s.refuse(w, r, "unauthorized", wrongCredential, blocked)
	}
	return p, ok
}

type pairRequest struct {
	Code        string `json:"code"`
	Token       string `json:"token"`
	Machine     string `json:"machine"`
	HubID       string `json:"hub_id"`
	HubName     string `json:"hub_name"`
	MachineName string `json:"machine_name"` // MachineName: what the hub calls this computer (hubs that rename computers)
}

func (s *passive) pair(w http.ResponseWriter, r *http.Request) {
	key := sourceKey(remoteIP(r))
	if wait, _ := s.lim.check(key, nil); wait > 0 {
		rateLimited(w, wait)
		return
	}
	var req pairRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, pairBodyMax)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", defaultText("link-peer.pair_json_required"))
		return
	}
	machine, hubID, hubName := clipText(req.Machine, 128), clipText(req.HubID, 128), clipName(req.HubName)
	switch {
	case strings.TrimSpace(req.Code) == "":
		writeError(w, http.StatusBadRequest, "bad_request", defaultText("link-peer.code_required"))
		return
	case !goodToken(req.Token):
		writeError(w, http.StatusBadRequest, "bad_request", defaultText("link-peer.token_invalid"))
		return
	case machine == "":
		writeError(w, http.StatusBadRequest, "bad_request", defaultText("link-peer.machine_required"))
		return
	}
	var wait time.Duration
	var blocked bool
	var change pairSync
	err := Update(s.o.Path, func(c *Config) error {
		p := c.Passive
		var at time.Time
		var ok bool
		wait, ok, blocked = s.lim.admit(key, func(now time.Time) bool {
			at = now.UTC()
			return c.CurrentMode() == ModePassive && p != nil && p.Code != nil && at.Before(p.Code.Expires) && sameHash(req.Code, p.Code.SHA256)
		})
		if !ok {
			return errBadCode
		}

		change.prevToken = p.TokenSHA256
		p.HubID, p.HubName, p.Machine, p.TokenSHA256, p.PairedAt, p.Code = hubID, hubName, machine, hashHex(req.Token), &at, nil
		p.MachineName = clipName(req.MachineName)
		change.paired = *p
		return nil
	})
	switch {
	case wait > 0:
		rateLimited(w, wait)
		return
	case errors.Is(err, errBadCode):
		s.refuse(w, r, "bad_code", defaultText("link-peer.bad_code"), blocked)
		return
	case err != nil:
		s.o.Logf("passive: pairing: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", defaultText("link-peer.pair_save_failed"))
		return
	}
	s.o.Logf("passive: paired with hub %q (%s) as %q, from %s", hubName, hubID, machine, maskSource(remoteIP(r)))
	if s.testAfterPairUpdate != nil {
		s.testAfterPairUpdate()
	}
	change.from = remoteHost(r)
	_, _, _ = s.syncFromDisk(&change, "")
	writeJSON(w, http.StatusOK, map[string]string{"version": s.o.Version})
}

// goodToken: what a hub's credential looks like (it makes it up: long, random, printable).
func goodToken(t string) bool {
	if len(t) < 32 || len(t) > 512 {
		return false
	}
	for i := 0; i < len(t); i++ {
		if t[i] <= ' ' || t[i] > '~' {
			return false
		}
	}
	return true
}

// clipText keeps one line of printable text of at most n characters.
func clipText(s string, n int) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n])
	}
	return s
}

func (s *passive) info(w http.ResponseWriter, r *http.Request) {
	p, ok := s.authorized(w, r)
	if !ok {
		return
	}
	keptName, err := s.keepMachineName(p, r.Header.Get(MachineNameHeader))
	if errors.Is(err, errPairedAgain) {
		writeError(w, http.StatusUnauthorized, "unauthorized", wrongCredential)
		return
	}
	info := ConnectorInfo{Machine: p.Machine, Version: s.o.Version, Features: []string{FeatureAttention}}
	from := remoteHost(r)
	if !s.lockCredential(w, p) {
		return
	}
	nameChanged := keptName != "" && s.cfg.MachineName != keptName
	if nameChanged {
		s.cfg.MachineName = keptName
	}
	if s.attention != nil {
		info.AttentionRev = s.attention.Rev
	}
	s.seenLocked(from, nameChanged)
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, info)
}

// ConnectorInfo identifies the paired machine, connector version, supported features and latest attention revision.
type ConnectorInfo struct {
	Machine      string   `json:"machine"`
	Version      string   `json:"version"`
	Features     []string `json:"features,omitempty"`
	AttentionRev string   `json:"attention_rev,omitempty"`
}

// Forget attention after four missed 30-second info reads. The hub resends it when it returns.
var attentionStale = 2 * time.Minute

// takeAttention is POST ConnectorAttentionPath: the paired hub's "Needs you" summary, kept for the status.
func (s *passive) takeAttention(w http.ResponseWriter, r *http.Request) {
	p, ok := s.authorized(w, r)
	if !ok {
		return
	}
	// Require exactly one JSON object, counting trailing whitespace toward the limit.
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, AttentionBodyMax))
	var a Attention
	if dec.Decode(&a) != nil || dec.Decode(&json.RawMessage{}) != io.EOF || a.Rev == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "want one attention object with its rev, at most 64 KiB")
		return
	}
	from := remoteHost(r)
	if !s.lockCredential(w, p) {
		return
	}
	attnChanged := s.attention == nil || s.attention.Rev != a.Rev
	if attnChanged {
		s.attention = &a
	}
	s.seenLocked(from, attnChanged)
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// dropStaleAttention forgets the summary once the paired hub has not come in for attentionStale.
func (s *passive) dropStaleAttention(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attention != nil && now.Sub(s.lastSeen) > attentionStale {
		s.attention = nil
		s.reportLocked()
	}
}

// keepMachineName updates the name only while the authenticated pairing is still current.
func (s *passive) keepMachineName(p Passive, escaped string) (string, error) {
	raw, err := url.QueryUnescape(escaped)
	name := clipName(raw)
	if err != nil || name == "" || name == p.MachineName {
		return "", nil
	}
	err = Update(s.o.Path, func(c *Config) error {
		if c.Passive == nil || c.Passive.TokenSHA256 != p.TokenSHA256 {
			return errPairedAgain
		}
		c.Passive.MachineName = name
		return nil
	})
	if err != nil {
		return "", err
	}
	if s.testAfterKeepNameUpdate != nil {
		s.testAfterKeepNameUpdate()
	}
	return name, nil
}

func isUpgrade(r *http.Request) bool {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return false
	}
	for _, value := range r.Header.Values("Connection") {
		for token := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "Upgrade") {
				return true
			}
		}
	}
	return false
}

// stream opens the resident node socket first so a missing node produces a useful HTTP response.
func (s *passive) stream(w http.ResponseWriter, r *http.Request) {
	p, ok := s.authorized(w, r)
	if !ok {
		return
	}
	if !isUpgrade(r) {
		writeError(w, http.StatusBadRequest, "bad_request", defaultText("link-peer.websocket_required"))
		return
	}
	from := remoteHost(r)
	var node net.Conn
	var err error
	if s.testDialNode != nil {
		node, err = s.testDialNode()
	} else {
		node, err = dialNode(r.Context(), s.o.Target)
	}
	if err != nil {
		if !s.lockCredential(w, p) {
			return
		}
		if r.Context().Err() != nil {
			s.mu.Unlock()
			return
		}
		msg := nodeMissing(runtime.GOOS, s.o.Target).Error() // how this OS runs it, as in active mode (#3723)
		s.node, s.nodeErr = "offline", msg
		s.lastSeen, s.from = time.Now(), from
		s.reportLocked()
		s.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "node_unavailable", msg)
		return
	}
	defer node.Close()
	// Match active-mode compression. The bearer credential authenticates this non-browser WebSocket.
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true, CompressionMode: StreamCompression})
	if err != nil {
		return
	}
	// Not bound to a context that ends first: a stream ended with a reason (4002, 1001) must get its close frame out.
	nc := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	defer nc.Close()
	var once sync.Once
	finished := make(chan struct{})
	st := &pstream{token: p.TokenSHA256, since: time.Now(), from: from}
	st.end = func(code websocket.StatusCode, reason string) {
		once.Do(func() {
			go func() {
				_ = ws.Close(code, reason)
				_ = node.Close()
			}()
		})
	}
	s.mu.Lock()
	if channelClosed(s.stopped) {
		s.mu.Unlock()
		_ = ws.Close(closeStopping, "persona-link stopped listening")
		return
	}
	if !s.currentCredential(p) { // paired again meanwhile
		s.mu.Unlock()
		_ = ws.Close(closeCredential, "credential replaced")
		return
	}
	s.streams[st] = struct{}{}
	s.handlers.Add(1)
	defer s.handlers.Done()
	s.node, s.nodeErr = "online", ""
	s.lastSeen, s.from = time.Now(), from
	s.reportLocked()
	s.mu.Unlock()
	s.o.Logf("passive: stream from %s", maskSource(remoteIP(r)))
	defer func() {
		close(finished)
		s.mu.Lock()
		delete(s.streams, st)
		s.reportLocked()
		s.mu.Unlock()
		s.o.Logf("passive: stream from %s ended", maskSource(remoteIP(r)))
	}()
	// The hub's heartbeat when it says one (hub.json link: a slow link needs a longer one), else this side's own.
	every, timeout := s.o.PingEvery, s.o.PingTimeout
	if e, t, ok := pingFromHeader(r.Header.Get(PingHeader)); ok {
		every, timeout = e, t
	}
	go func() { // a stream whose TCP connection died quietly: the hub pings too, this side does not count on it
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-finished:
				return
			case <-t.C:
				ctx, cancel := context.WithTimeout(context.Background(), timeout)
				err := ws.Ping(ctx) // a timeout closes the connection: both copies below end
				cancel()
				if err != nil {
					_ = node.Close()
					return
				}
			}
		}
	}()
	bridgeNode(node, nc)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	body := map[string]string{"error": code}
	if message != "" {
		body["message"] = message
	}
	writeJSON(w, status, body)
}

type writerFunc func([]byte)

func (f writerFunc) Write(p []byte) (int, error) {
	f(p)
	return len(p), nil
}
