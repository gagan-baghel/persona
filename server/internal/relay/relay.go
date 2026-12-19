// Package relay authenticates push grants and sends sealed notifications and Live Activity updates to APNs.
package relay

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apns"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/pushcrypto"
	"github.com/nwverse/persona/server/internal/relayproto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// Config is ~/.persona/relay.json.
type Config struct {
	Listen     string      `json:"listen"`
	APNs       apns.Config `json:"apns"`
	Topics     []string    `json:"topics"`      // bundle ids the relay pushes for
	SecretPath string      `json:"secret_path"` // seals grants; created on first run
	// ProxySecret authenticates the reverse proxy before trusting its forwarded client address.
	ProxySecret string `json:"proxy_secret,omitempty"`
	// APNsBase replaces Apple's host: only for the end-to-end script (scripts/test/relay_sim_e2e.sh).
	APNsBase string `json:"apns_base,omitempty"`
}

// Sender is what the relay needs from APNs (apns.Client; a fake in tests).
type Sender interface {
	Send(ctx context.Context, r apns.Request) (apns.Result, error)
}

const (
	maxBody    = 8 << 10
	grantAAD   = compat.GrantAAD
	pushPerMin = 120
	pushBurst  = 30
	// VoIP grants have a separate, smaller call budget.
	voipPerMin = 0.2
	voipBurst  = 6
	regPerMin  = 20
	regBurst   = 10
	// Fallback is what the phone shows when it cannot open the payload (no key yet, timeout, garbage, too old).
	FallbackTitle = "Persona"
	FallbackBody  = "有新消息"
)

// Server serves the relay API.
type Server struct {
	apns        Sender
	aead        cipher.AEAD
	topics      map[string]bool
	proxySecret string
	logf        func(string, ...any)
	now         func() time.Time

	pushLimit, regLimit, voipLimit *limiter
}

// New builds a server around a sender and the grant secret (32 bytes).
func New(cfg Config, sender Sender, secret []byte, logf func(string, ...any)) (*Server, error) {
	if len(secret) != 32 {
		return nil, errors.New("relay secret must be 32 bytes")
	}
	if len(cfg.Topics) == 0 {
		return nil, errors.New("relay.json: topics is empty")
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	block, _ := aes.NewCipher(secret)
	aead, _ := cipher.NewGCM(block)
	s := &Server{apns: sender, aead: aead, topics: map[string]bool{}, proxySecret: cfg.ProxySecret, logf: logf, now: time.Now,
		pushLimit: newLimiter(pushPerMin, pushBurst), regLimit: newLimiter(regPerMin, regBurst), voipLimit: newLimiter(voipPerMin, voipBurst)}
	for _, t := range cfg.Topics {
		if strings.TrimSpace(t) == "" {
			return nil, errors.New("relay.json: topics has an empty entry")
		}
		s.topics[t] = true
	}
	return s, nil
}

// served: the relay pushes for this grant topic, a bundle id in topics or its VoIP topic ("<bundle id>.voip").
func (s *Server) served(topic string) bool {
	return s.topics[strings.TrimSuffix(topic, relayproto.VoIPTopicSuffix)]
}

// grant is what a grant seals: where to push.
type grant struct {
	Token string `json:"t"`
	Env   string `json:"e"`
	Topic string `json:"p"`
	At    int64  `json:"i"`
}

func (s *Server) seal(g grant) string {
	plain, _ := json.Marshal(g)
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, []byte(grantAAD)))
}

var errBadGrant = errors.New("bad grant")

func (s *Server) open(tok string) (grant, error) {
	if tok == "" {
		return grant{}, errBadGrant
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	n := s.aead.NonceSize()
	if err != nil || len(raw) < n+s.aead.Overhead() {
		return grant{}, errBadGrant
	}
	plain, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(grantAAD))
	if err != nil {
		plain, err = s.aead.Open(nil, raw[:n], raw[n:], []byte("persona relay grant v1"))
	}
	var g grant
	if err != nil || json.Unmarshal(plain, &g) != nil {
		return grant{}, errBadGrant
	}
	return g, nil
}

var hexToken = lazyre.New(`^[0-9a-fA-F]{32,400}$`)
var hexCollapse = lazyre.New(`^[0-9a-f]{1,64}$`)

// Handler is the relay's HTTP API under /relay/v1.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /relay/v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "apns": s.apns != nil, "push_types": relayproto.PushTypes})
	})
	mux.HandleFunc("POST /relay/v1/register", s.register)
	mux.HandleFunc("POST /relay/v1/push", s.push)
	if s.proxySecret == "" {
		return mux
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Relay-Proxy-Secret")), []byte(s.proxySecret)) != 1 {
			writeErr(w, http.StatusForbidden, "not through the proxy")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

var requestBuffers = sync.Pool{New: func() any { return new([maxBody + 1]byte) }}

// A read can return both a prefix and the error that follows it.
type readError struct{ err error }

func (r readError) Read([]byte) (int, error) { return 0, r.err }

func readJSONBody(body io.Reader, length int64, dst any) error {
	if length > 0 && length <= maxBody {
		buf := requestBuffers.Get().(*[maxBody + 1]byte)
		n, err := body.Read(buf[:])
		defer func() { clear(buf[:n]); requestBuffers.Put(buf) }()
		if int64(n) == length && json.Unmarshal(buf[:n], dst) == nil {
			if err == nil {
				var extra int
				extra, err = body.Read(buf[n : n+1])
				n += extra
			}
			if int64(n) == length && errors.Is(err, io.EOF) {
				return nil
			}
		}
		// Let the decoder reject an invalid prefix without waiting for more bytes.
		if err != nil {
			body = readError{err}
		}
		body = io.MultiReader(bytes.NewReader(buf[:n]), body)
	}
	dec := json.NewDecoder(body)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("trailing json")
		}
		return err
	}
	return nil
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	err := readJSONBody(http.MaxBytesReader(w, r.Body, maxBody), r.ContentLength, dst)
	if err == nil {
		return true
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeErr(w, http.StatusRequestEntityTooLarge, "body over 8 KB")
	} else {
		writeErr(w, http.StatusBadRequest, "bad json")
	}
	return false
}

func bearerGrant(r *http.Request) string {
	headers := r.Header.Values("Authorization")
	if len(headers) != 1 {
		return ""
	}
	scheme, value, ok := strings.Cut(strings.TrimSpace(headers[0]), " ")
	value = strings.TrimSpace(value)
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(value, " \t\r\n,") {
		return ""
	}
	return value
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	addr := ip.As16()
	if !s.regLimit.allow(string(addr[:])+ip.Zone(), s.now) {
		writeErr(w, http.StatusTooManyRequests, "too many registrations")
		return
	}
	var body relayproto.RegisterRequest
	if !decodeJSONBody(w, r, &body) {
		return
	}
	switch {
	case !hexToken.MatchString(body.APNSToken):
		writeErr(w, http.StatusBadRequest, "apns_token must be hex")
	case body.Env != "production" && body.Env != "sandbox":
		writeErr(w, http.StatusBadRequest, "env must be production or sandbox")
	case !s.served(body.Topic):
		writeErr(w, http.StatusForbidden, "topic not served by this relay")
	default:
		g := grant{Token: strings.ToLower(body.APNSToken), Env: body.Env, Topic: body.Topic, At: s.now().Unix()}
		s.logf("register %s (%s, %s)", short(g.Token), g.Env, g.Topic)
		writeJSON(w, 200, map[string]any{"grant": s.seal(g)})
	}
}

// PushRequest is what a hub posts (hub/push_send.go builds it).
type PushRequest = relayproto.PushRequest

// liveActivityKeys are the aps keys a Live Activity push may carry (hub/liveactivity.go liveActivityPayload).
var liveActivityKeys = []string{"timestamp", "event", "content-state", "stale-date", "dismissal-date", "relevance-score", "attributes-type", "attributes", "alert"}

func (s *Server) push(w http.ResponseWriter, r *http.Request) {
	g, err := s.open(bearerGrant(r))
	var req PushRequest
	switch {
	case err != nil:
		writeErr(w, http.StatusUnauthorized, err.Error())
	case !s.served(g.Topic):
		writeErr(w, http.StatusForbidden, "topic not served by this relay")
	case s.apns == nil:
		writeErr(w, http.StatusServiceUnavailable, "apns not configured")
	case !s.pushLimit.allow(g.Token, s.now):
		writeErr(w, http.StatusTooManyRequests, "too many pushes for this device")
	case decodeJSONBody(w, r, &req):
		s.send(w, r.Context(), g, req)
	}
}

func (s *Server) send(w http.ResponseWriter, ctx context.Context, g grant, req PushRequest) {
	out, status, msg := s.envelope(g, req)
	if msg != "" {
		writeErr(w, status, msg)
		return
	}
	if req.Type == "voip" && !s.voipLimit.allow(g.Token, s.now) {
		writeErr(w, http.StatusTooManyRequests, "too many calls for this device")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	sent := s.now()
	res, err := s.apns.Send(ctx, out)
	if err != nil {
		s.logf("push %s %s: %v", req.Type, short(out.Token), err)
		writeErr(w, http.StatusBadGateway, "apns: "+err.Error())
		return
	}
	s.logf("push %s %s: %d %s in %d ms (%d bytes)", req.Type, short(out.Token), res.Status, res.Reason,
		s.now().Sub(sent).Milliseconds(), len(out.Body))
	switch {
	case res.Status == 200:
		writeJSON(w, 200, map[string]any{"ok": true})
	case res.Gone():
		writeJSON(w, http.StatusGone, map[string]any{"reason": res.Reason})
	default:
		status := http.StatusUnprocessableEntity
		if res.Status == http.StatusTooManyRequests || res.Status >= 500 {
			status = http.StatusBadGateway
		} // retryable upstream failure
		writeJSON(w, status, map[string]any{"error": fmt.Sprintf("apns %d", res.Status), "reason": res.Reason})
	}
}

var alertPrefix = func() string {
	aps, _ := json.Marshal(map[string]any{"alert": map[string]string{"title": FallbackTitle, "body": FallbackBody},
		"mutable-content": 1, "sound": "default"})
	return `{"aps":` + string(aps) + `,"e":`
}()

// A validated base64 payload needs JSON escaping only for optional CR/LF.
func sealedBody(prefix, sealed string) []byte {
	body := make([]byte, 0, len(prefix)+len(sealed)+3)
	body = append(body, prefix...)
	if strings.ContainsAny(sealed, "\r\n") {
		body = strconv.AppendQuote(body, sealed)
	} else {
		body = append(body, '"')
		body = append(body, sealed...)
		body = append(body, '"')
	}
	return append(body, '}')
}

func validSealed(s string) bool {
	if len(s) > relayproto.MaxSealed {
		return false
	}
	var decoded [relayproto.MaxSealed / 4 * 3]byte
	n, err := base64.StdEncoding.Decode(decoded[:], []byte(s))
	return err == nil && n >= pushcrypto.MinSealed
}

// envelope turns a hub's request into the APNs request: the relay writes the aps itself.
func (s *Server) envelope(g grant, req PushRequest) (apns.Request, int, string) {
	out := apns.Request{Token: g.Token, Env: g.Env, Topic: g.Topic, PushType: req.Type, Priority: req.Priority}
	if out.Priority != "5" {
		out.Priority = "10"
	}
	if req.CollapseID != "" && !hexCollapse.MatchString(req.CollapseID) {
		return out, 400, "collapse_id must be lowercase hex"
	}
	out.CollapseID = req.CollapseID
	// A PushKit token takes only voip pushes, and a voip push only goes to one: APNs would refuse the mix anyway.
	if strings.HasSuffix(g.Topic, relayproto.VoIPTopicSuffix) != (req.Type == "voip") {
		return out, 400, "a VoIP grant carries only voip pushes, and voip needs a VoIP grant"
	}
	switch req.Type {
	case "voip", "alert", "background":
		if !validSealed(req.Sealed) {
			return out, 400, fmt.Sprintf("sealed must be a base64 HPKE payload of at most %d characters", relayproto.MaxSealed)
		}
		prefix := alertPrefix
		switch req.Type {
		case "voip":
			ttl := req.TTL
			if ttl <= 0 {
				ttl = relayproto.DefaultVoIPTTL
			}
			out.Priority = "10"
			out.Expiration = s.now().Add(time.Duration(min(ttl, relayproto.MaxVoIPTTL)) * time.Second).Unix()
			prefix = `{"e":`
		case "background":
			out.Priority = "5"
			prefix = `{"aps":{"content-available":1},"e":`
		}
		out.Body = sealedBody(prefix, req.Sealed)
	case "liveactivity":
		if !hexToken.MatchString(req.Token) {
			return out, 400, "token must be hex"
		}
		if req.APS["event"] == nil || req.APS["content-state"] == nil {
			return out, 400, "aps needs event and content-state"
		}
		for k := range req.APS {
			if !slices.Contains(liveActivityKeys, k) {
				return out, 400, "aps key not allowed: " + k
			}
		}
		// Only a push-to-start carries an alert (hub/liveactivity.go startPayload); updates and ends show none.
		if _, ok := req.APS["alert"]; ok && req.APS["event"] != "start" {
			return out, 400, "aps alert is only for event start"
		}
		out.Token = strings.ToLower(req.Token)
		out.Body, _ = json.Marshal(map[string]any{"aps": req.APS})
	default:
		return out, 400, "type must be alert, background, liveactivity or voip"
	}
	if len(out.Body) > 4096 {
		return out, 413, "payload over 4 KB"
	}
	return out, 0, ""
}

func (s *Server) clientIP(r *http.Request) netip.Addr {
	// Only the authenticated proxy supplies a client IP; mapped IPv4 shares its native quota.
	if s.proxySecret != "" {
		first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ",")
		first = strings.TrimSpace(first)
		if len(first) <= 45 && !strings.Contains(first, "%") {
			if ip, err := netip.ParseAddr(first); err == nil {
				return ip.Unmap()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, _ := netip.ParseAddr(host)
	return ip.Unmap()
}

// short names a device token in logs without writing it out.
func short(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:4])
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

const (
	sweepAbove          = 50_000
	maxBuckets          = 2 * sweepAbove
	countIndexThreshold = 4096
)

// The oldest bucket is at the front for constant-time recycling.
type limiter struct {
	mu            sync.Mutex
	perMin, burst float64
	refill        time.Duration
	maxKeys       int
	buckets       map[string]*bucket
	keyCounts     []byte
	seed          maphash.Seed
	order         bucket // sentinel: next is the oldest and prev is the newest
	swept         time.Time
}

type bucket struct {
	key        string
	prev, next *bucket
	at         time.Time
	tokens     float64
}

// Reuse swept buckets after dropping every reference to the previous identity.
var spareBuckets = sync.Pool{New: func() any { return new(bucket) }}

func newLimiter(perMin, burst float64) *limiter {
	refill := time.Duration(burst / perMin * float64(time.Minute))
	l := &limiter{perMin: perMin, burst: burst, refill: refill, maxKeys: maxBuckets,
		buckets: make(map[string]*bucket)}
	l.order.prev, l.order.next = &l.order, &l.order
	return l
}

// A zero count rules out a key; saturated counts remain positive across evictions.
func (l *limiter) countFor(key string) *byte {
	if l.keyCounts == nil {
		return nil
	}
	return &l.keyCounts[maphash.String(l.seed, key)&uint64(len(l.keyCounts)-1)]
}

func incrementCount(count *byte) {
	if *count < 255 {
		*count++
	}
}

func (l *limiter) allow(key string, clock func() time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := clock() // order clock samples with spends, including concurrent HTTP requests
	hint := l.countFor(key)
	var b *bucket
	if hint == nil || *hint != 0 {
		b = l.buckets[key]
	}
	if b != nil {
		b.tokens = min(l.burst, b.tokens+max(0, now.Sub(b.at)).Minutes()*l.perMin)
		b.prev.next, b.next.prev = b.next, b.prev
	} else {
		if len(l.buckets) > sweepAbove || len(l.buckets) >= l.maxKeys {
			l.sweep(now)
			if len(l.buckets) >= l.maxKeys {
				return false
			}
		}
		b = spareBuckets.Get().(*bucket)
		b.key, b.tokens = strings.Clone(key), l.burst
		l.buckets[b.key] = b
		if l.keyCounts != nil {
			incrementCount(hint)
		} else if len(l.buckets) == countIndexThreshold {
			l.keyCounts = make([]byte, 1<<19)
			l.seed = maphash.MakeSeed()
			for k := range l.buckets {
				incrementCount(l.countFor(k))
			}
		}
	}
	// Normally append at the tail. A wall-clock rollback can put this sample before it.
	prev := l.order.prev
	for prev != &l.order && prev.at.After(now) {
		prev = prev.prev
	}
	b.at, b.prev, b.next = now, prev, prev.next
	b.prev.next, b.next.prev = b, b
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// The list is in timestamp order, so fresh buckets cost a single look.
func (l *limiter) sweep(now time.Time) {
	if now.Before(l.swept) {
		l.swept = now
	}
	if !l.swept.IsZero() && now.Sub(l.swept) < l.refill {
		return
	}
	l.swept = now
	before := len(l.buckets)
	staleBefore := now.Add(-l.refill)
	allIdle := l.order.prev.at.Before(staleBefore)
	if allIdle {
		clear(l.buckets)
		l.keyCounts = nil
	}
	for b := l.order.next; b != &l.order && (allIdle || b.at.Before(staleBefore)); b = l.order.next {
		b.prev.next, b.next.prev = b.next, b.prev
		if !allIdle {
			if count := l.countFor(b.key); count != nil && *count < 255 {
				*count--
			}
			delete(l.buckets, b.key)
		}
		*b = bucket{}
		spareBuckets.Put(b)
	}
	if before >= countIndexThreshold && len(l.buckets) < countIndexThreshold {
		l.keyCounts = nil
	}
	for b := l.order.prev; b != &l.order && b.at.After(now); b = b.prev {
		b.at = now
	}
}

// Run is `personad relay`: reads the config, loads the key and the secret, serves until ctx ends.
func Run(ctx context.Context, path string) error {
	var cfg Config
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &cfg)
	}
	if err != nil {
		return fmt.Errorf("relay config: %w", err)
	}
	if cfg.Listen == "" {
		cfg.Listen = "127.0.0.1:18670"
	}
	client, err := apns.New(cfg.APNs)
	if err != nil {
		return fmt.Errorf("relay apns key: %w", err)
	}
	client.Base = cfg.APNsBase
	secretPath, err := expand(cfg.SecretPath, filepath.Join(filepath.Dir(path), "relay.secret"))
	if err != nil {
		return err
	}
	secret, err := loadSecret(secretPath)
	if err != nil {
		return err
	}
	srv, err := New(cfg, client, secret, log.Printf)
	if err != nil {
		return err
	}
	ln, err := osproc.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("relay listen: %w", err)
	}
	hs := newHTTPServer(srv.Handler())
	log.Printf("relay on %s (key %s, topics %v)", cfg.Listen, cfg.APNs.KeyID, cfg.Topics)
	return serve(ctx, ln, hs)
}

// Read and idle deadlines protect the listener; APNs sends have their own timeout.
var (
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 30 * time.Second
	idleTimeout       = 2 * time.Minute
)

func newHTTPServer(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadHeaderTimeout: readHeaderTimeout, ReadTimeout: readTimeout, IdleTimeout: idleTimeout}
}

// shutdownGrace is how long serve lets in-flight requests (an APNs send can take up to 15 s) finish after ctx ends.
var shutdownGrace = 5 * time.Second

// Wait for shutdown to drain even after Serve returns ErrServerClosed.
func serve(ctx context.Context, ln net.Listener, hs *http.Server) error {
	done := make(chan error, 1)
	go func() { done <- hs.Serve(ln) }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}
	sh, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := hs.Shutdown(sh); err != nil {
		_ = hs.Close()
		<-done
		return fmt.Errorf("relay shutdown: %w", err)
	}
	<-done
	return nil
}

func expand(p, def string) (string, error) {
	if p == "" {
		return def, nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", fmt.Errorf("relay secret path %q: cannot determine home directory", p)
		}
		return home + p[1:], nil
	}
	return p, nil
}

// loadSecret reads the grant secret, creating it (0600) the first time.
func loadSecret(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if path != "" && errors.Is(err, os.ErrNotExist) {
		b, err = publishSecret(path)
		if err == nil {
			log.Printf("relay: created %s; losing it makes every phone register again", path)
		} else if errors.Is(err, os.ErrExist) {
			b, err = os.ReadFile(path)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("relay secret: %w", err)
	}
	if len(b) != 32 {
		return nil, fmt.Errorf("relay secret %s: want 32 bytes, got %d", path, len(b))
	}
	return b, nil
}

// Linking the complete private file chooses exactly one first-start publisher.
func publishSecret(path string) ([]byte, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	b, err := secretkey.Fresh()
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Link(f.Name(), path)
	}
	if err == nil {
		_ = secretkey.SyncDir(dir)
	}
	return b, err
}
