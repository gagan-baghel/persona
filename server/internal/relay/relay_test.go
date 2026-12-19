package relay

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"github.com/nwverse/persona/server/internal/apns"
)

type fakeAPNs struct {
	mu   sync.Mutex
	got  []apns.Request
	resp apns.Result
}

func (f *fakeAPNs) Send(_ context.Context, r apns.Request) (apns.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, r)
	if f.resp.Status == 0 {
		return apns.Result{Status: 200}, nil
	}
	return f.resp, nil
}

const topic = "app.example"
const devTok = "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"

func newTest(t *testing.T) (*Server, *fakeAPNs, http.Handler) {
	f := &fakeAPNs{}
	s, err := New(Config{Topics: []string{topic}}, f, bytes.Repeat([]byte{7}, 32), t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	return s, f, s.Handler()
}

func call(h http.Handler, path, auth string, body any) (int, map[string]any) {
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", path, bytes.NewReader(b))
	r.RemoteAddr = "192.0.2.1:1234"
	if auth != "" {
		r.Header.Set("Authorization", "Bearer "+auth)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func expectStatus(t *testing.T, h http.Handler, path, grant string, request any, want int) map[string]any {
	t.Helper()
	code, body := call(h, path, grant, request)
	if code != want {
		t.Fatalf("%s: got %d %v, want %d", path, code, body, want)
	}
	return body
}

func registerTopic(t *testing.T, h http.Handler, topic string) string {
	t.Helper()
	body := expectStatus(t, h, "/relay/v1/register", "", map[string]string{"apns_token": devTok, "env": "sandbox", "topic": topic}, 200)
	return body["grant"].(string)
}

func register(t *testing.T, h http.Handler) string     { return registerTopic(t, h, topic) }
func registerVoIP(t *testing.T, h http.Handler) string { return registerTopic(t, h, topic+".voip") }

var sealed = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 120))

func TestAlertCarriesOnlyTheSealedPayload(t *testing.T) {
	_, f, h := newTest(t)
	g := register(t, h)
	requiref(t, !strings.Contains(g, devTok), "grant shows the device token")
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "alert", Sealed: sealed, CollapseID: "abc123"}, 200)
	r := f.got[0]
	if r.Token != devTok || r.Env != "sandbox" || r.Topic != topic || r.PushType != "alert" || r.Priority != "10" || r.CollapseID != "abc123" {
		t.Fatalf("request %+v", r)
	}
	var p map[string]any
	_ = json.Unmarshal(r.Body, &p)
	aps := p["aps"].(map[string]any)
	alert := aps["alert"].(map[string]any)
	if p["e"] != sealed || aps["mutable-content"] != 1.0 || alert["body"] != FallbackBody || alert["title"] != FallbackTitle || len(p) != 2 {
		t.Fatalf("payload %s", r.Body)
	}
}

func TestBackgroundIsLowPriority(t *testing.T) {
	_, f, h := newTest(t)
	g := register(t, h)
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "background", Priority: "10", Sealed: sealed}, 200)
	r := f.got[0]
	if r.PushType != "background" || r.Priority != "5" || !bytes.Contains(r.Body, []byte(`"content-available":1`)) || bytes.Contains(r.Body, []byte("alert")) {
		t.Fatalf("request %+v %s", r, r.Body)
	}
}

func TestLiveActivityPassesItsAPS(t *testing.T) {
	_, f, h := newTest(t)
	g := register(t, h)
	aps := map[string]any{"event": "update", "timestamp": 1, "content-state": map[string]any{"phase": "working"}}
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "liveactivity", Token: "ABCDEF0123456789ABCDEF0123456789", Priority: "5", APS: aps}, 200)
	r := f.got[0]
	requiref(t, r.Token == "abcdef0123456789abcdef0123456789" && r.PushType == "liveactivity" && r.Priority == "5" && r.Topic == topic, "request %+v", r)
	// An alert only starts an activity; an update cannot carry one.
	aps["alert"] = map[string]any{"title": "x", "body": "y"}
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "liveactivity", Token: "abcdef0123456789abcdef0123456789", APS: aps}, 400)
	aps["event"] = "start"
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "liveactivity", Token: "abcdef0123456789abcdef0123456789", APS: aps}, 200)
	delete(aps, "alert")
	aps["event"] = "update"
	// Anything else than the Live Activity keys is refused (no smuggled alerts with sounds, categories…).
	aps["mutable-content"] = 1
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "liveactivity", Token: "abcdef0123456789abcdef0123456789", APS: aps}, 400)
}

// PushKit receives only the sealed data, at high priority and with a short expiry.
func TestVoIPCarriesOnlyTheSealedPayload(t *testing.T) {
	s, f, h := newTest(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	g := registerVoIP(t, h)
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "voip", Priority: "5", Sealed: sealed, CollapseID: "c0ffee"}, 200)
	r := f.got[0]
	requiref(t, r.Token == devTok && r.Topic == topic+".voip" && r.PushType == "voip" && r.Priority == "10" && r.CollapseID == "c0ffee", "request %+v", r)
	if r.Expiration != now.Unix()+30 {
		t.Fatalf("expiration %d, want now+30", r.Expiration-now.Unix())
	}
	var p map[string]any
	_ = json.Unmarshal(r.Body, &p)
	if p["e"] != sealed || len(p) != 1 {
		t.Fatalf("payload %s", r.Body)
	}
	for ttl, want := range map[int]int64{5: 5, 60: 60, 600: 60} {
		expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "voip", Sealed: sealed, TTL: ttl}, 200)
		if got := f.got[len(f.got)-1].Expiration - now.Unix(); got != want {
			t.Errorf("ttl %d: expires in %d s, want %d", ttl, got, want)
		}
	}
}

// The registration topic and push type must agree on VoIP.
func TestVoIPGrantsDoNotMix(t *testing.T) {
	_, f, h := newTest(t)
	voip, plain := registerVoIP(t, h), register(t, h)
	for name, c := range map[string]struct {
		grant string
		req   PushRequest
	}{
		"alert on voip":      {voip, PushRequest{Type: "alert", Sealed: sealed}},
		"background on voip": {voip, PushRequest{Type: "background", Sealed: sealed}},
		"la on voip":         {voip, PushRequest{Type: "liveactivity", Token: "abcdef0123456789abcdef0123456789", APS: map[string]any{"event": "update", "content-state": map[string]any{}}}},
		"voip on alert":      {plain, PushRequest{Type: "voip", Sealed: sealed}},
		"voip plaintext":     {voip, PushRequest{Type: "voip", Sealed: "aGVsbG8="}},
	} {
		if code, _ := call(h, "/relay/v1/push", c.grant, c.req); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for _, tp := range []string{"other.app.voip", topic + ".voip.voip", topic + ".VOIP"} {
		if code, _ := call(h, "/relay/v1/register", "", map[string]string{"apns_token": devTok, "env": "sandbox", "topic": tp}); code != 403 {
			t.Errorf("register %s: %d", tp, code)
		}
	}
	if len(f.got) != 0 {
		t.Fatalf("sent %d", len(f.got))
	}
}

// TestVoIPRateLimit: a device's calls have their own small budget, apart from its notifications.
func TestVoIPRateLimit(t *testing.T) {
	s, _, h := newTest(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	g := registerVoIP(t, h)
	ok := 0
	for range voipBurst + 4 {
		if code, _ := call(h, "/relay/v1/push", g, PushRequest{Type: "voip", Sealed: sealed}); code == 200 {
			ok++
		}
	}
	requiref(t, ok == voipBurst, "burst let %d calls through, want %d", ok, voipBurst)
	now = now.Add(5 * time.Minute)
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "voip", Sealed: sealed}, 200)
}

func TestHealthListsPushTypes(t *testing.T) {
	_, _, h := newTest(t)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/relay/v1/health", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"voip"`) {
		t.Fatalf("health: %d %s", w.Code, w.Body)
	}
}

func TestRefusesWithoutAValidGrant(t *testing.T) {
	s, f, h := newTest(t)
	g := register(t, h)
	req := PushRequest{Type: "alert", Sealed: sealed}
	if code, _ := call(h, "/relay/v1/push", "", req); code != 401 {
		t.Errorf("no grant: %d", code)
	}
	b := []byte(g)
	b[len(b)/2] ^= 1
	if code, _ := call(h, "/relay/v1/push", string(b), req); code != 401 {
		t.Errorf("tampered grant: %d", code)
	}
	// Another relay's grant (other secret).
	other, _ := New(Config{Topics: []string{topic}}, f, bytes.Repeat([]byte{8}, 32), t.Logf)
	if code, _ := call(h, "/relay/v1/push", other.seal(grant{Token: devTok, Env: "sandbox", Topic: topic}), req); code != 401 {
		t.Errorf("foreign grant: %d", code)
	}
	// A topic this relay no longer serves.
	if code, _ := call(h, "/relay/v1/push", s.seal(grant{Token: devTok, Env: "sandbox", Topic: "other.app"}), req); code != 403 {
		t.Errorf("foreign topic: %d", code)
	}
	if len(f.got) != 0 {
		t.Fatalf("sent %d", len(f.got))
	}
}

func TestRegisterValidates(t *testing.T) {
	_, _, h := newTest(t)
	for name, body := range map[string]map[string]string{
		"topic": {"apns_token": devTok, "env": "sandbox", "topic": "other.app"},
		"env":   {"apns_token": devTok, "env": "dev", "topic": topic},
		"token": {"apns_token": "not hex", "env": "sandbox", "topic": topic},
	} {
		if code, _ := call(h, "/relay/v1/register", "", body); code == 200 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRefusesPlaintextAndBadEnvelopes(t *testing.T) {
	_, f, h := newTest(t)
	g := register(t, h)
	for name, req := range map[string]PushRequest{
		"plaintext":   {Type: "alert", Sealed: "aGVsbG8="},
		"not base64":  {Type: "alert", Sealed: "!!"},
		"type":        {Type: "voip", Sealed: sealed},
		"collapse":    {Type: "alert", Sealed: sealed, CollapseID: "ix_1"},
		"huge":        {Type: "alert", Sealed: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 2900))},
		"la no token": {Type: "liveactivity", APS: map[string]any{"event": "update", "content-state": map[string]any{}}},
		"la no state": {Type: "liveactivity", Token: "abcdef0123456789abcdef0123456789", APS: map[string]any{"event": "update"}},
	} {
		if code, _ := call(h, "/relay/v1/push", g, req); code < 400 || code >= 500 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if len(f.got) != 0 {
		t.Fatalf("sent %d", len(f.got))
	}
}

func TestDeadTokenIs410(t *testing.T) {
	_, f, h := newTest(t)
	f.resp = apns.Result{Status: 400, Reason: "BadDeviceToken"}
	g := register(t, h)
	code, out := call(h, "/relay/v1/push", g, PushRequest{Type: "alert", Sealed: sealed})
	requiref(t, code == 410 && out["reason"] == "BadDeviceToken", "%d %v", code, out)
}

// Transient APNs errors map to 502 and permanent rejections to 422.
func TestAPNsRejectStatus(t *testing.T) {
	_, f, h := newTest(t)
	g := register(t, h)
	for _, c := range []struct {
		apns   int
		reason string
		want   int
	}{
		{400, "BadCollapseId", 422},
		{400, "DeviceTokenNotForTopic", 422},
		{403, "InvalidProviderToken", 422},
		{413, "PayloadTooLarge", 422},
		{429, "TooManyRequests", 502},
		{500, "InternalServerError", 502},
		{503, "ServiceUnavailable", 502},
	} {
		f.resp = apns.Result{Status: c.apns, Reason: c.reason}
		code, out := call(h, "/relay/v1/push", g, PushRequest{Type: "alert", Sealed: sealed})
		if code != c.want || out["reason"] != c.reason || out["error"] != fmt.Sprintf("apns %d", c.apns) {
			t.Errorf("APNs %d %s: %d %v, want %d", c.apns, c.reason, code, out, c.want)
		}
	}
}

func TestRateLimits(t *testing.T) {
	s, _, h := newTest(t)
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	g := register(t, h)
	ok := 0
	for range pushBurst + 10 {
		if code, _ := call(h, "/relay/v1/push", g, PushRequest{Type: "alert", Sealed: sealed}); code == 200 {
			ok++
		}
	}
	requiref(t, ok == pushBurst, "burst let %d through, want %d", ok, pushBurst)
	// A fresh grant for the same device shares its budget.
	expectStatus(t, h, "/relay/v1/push", register(t, h), PushRequest{Type: "alert", Sealed: sealed}, 429)
	now = now.Add(time.Minute)
	expectStatus(t, h, "/relay/v1/push", g, PushRequest{Type: "alert", Sealed: sealed}, 200)
	regs := 0
	for range regBurst + 5 {
		if code, _ := call(h, "/relay/v1/register", "", map[string]string{"apns_token": devTok, "env": "sandbox", "topic": topic}); code == 200 {
			regs++
		}
	}
	requiref(t, !(regs >= regBurst+5), "registration not limited")
}

func (l *limiter) allowAt(key string, at time.Time) bool {
	return l.allow(key, func() time.Time { return at })
}

func TestLimiterReusesRefilledBucketsBeforeActiveOnes(t *testing.T) {
	l := newLimiter(regPerMin, regBurst)
	l.maxKeys = 3
	start := time.Unix(100, 0)
	for _, k := range []string{"busy", "idle", "also idle"} {
		l.allowAt(k, start)
	}
	at := start.Add(l.refill + time.Nanosecond)
	for range regBurst {
		requiref(t, l.allowAt("busy", at), "active key lost earned balance")
	}
	for _, k := range []string{"new", "another"} {
		if !l.allowAt(k, at) {
			t.Fatal("refilled idle seat did not admit", k)
		}
	}
	requiref(t, !l.allowAt("busy", at) && len(l.buckets) == l.maxKeys, "recycling an idle seat reset an active bucket")
}

// BenchmarkLimiterManyFreshKeys: distinct keys arriving while every tracked bucket is fresh.
func BenchmarkLimiterManyFreshKeys(b *testing.B) {
	l := newLimiter(regPerMin, regBurst)
	now := time.Unix(1_800_000_000, 0)
	for i := range maxBuckets/2 + 1 {
		l.allowAt("ip:seed"+strconv.Itoa(i), now)
	}
	var key [32]byte
	prefix := copy(key[:], "ip:new")
	b.ResetTimer()
	for i := range b.N {
		l.allowAt(string(strconv.AppendInt(key[:prefix], int64(i), 10)), now)
	}
	b.ReportMetric(float64(len(l.buckets)), "buckets")
}

func TestProxySecret(t *testing.T) {
	f := &fakeAPNs{}
	s, _ := New(Config{Topics: []string{topic}, ProxySecret: "s3cret"}, f, bytes.Repeat([]byte{7}, 32), t.Logf)
	h := s.Handler()
	r := httptest.NewRequest("GET", "/relay/v1/health", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("around the proxy: %d", w.Code)
	}
	r.Header.Set("X-Relay-Proxy-Secret", "s3cret")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("through the proxy: %d", w.Code)
	}
	r = httptest.NewRequest("POST", "/", nil)
	r.RemoteAddr = "192.0.2.1:1"
	r.Header.Set("X-Forwarded-For", "198.51.100.7, 203.0.113.9")
	if s.clientIP(r).String() != "198.51.100.7" {
		t.Fatalf("client %s", s.clientIP(r))
	}
	plain, _, _ := newTest(t)
	requiref(t, plain.clientIP(r).String() == "192.0.2.1", "trusted X-Forwarded-For without a proxy secret")
}

// TestNewRefusesBlankTopic: a blank entry in relay.json's topics matches no app and hides a config mistake.
func TestNewRefusesBlankTopic(t *testing.T) {
	for _, topics := range [][]string{{""}, {" "}, {topic, ""}} {
		if _, err := New(Config{Topics: topics}, &fakeAPNs{}, bytes.Repeat([]byte{7}, 32), t.Logf); err == nil {
			t.Fatalf("New(topics %q) succeeded, want an error", topics)
		}
	}
}

// startServe runs serve on a loopback port with a handler that reports entry and blocks until release is closed.
func startServe(t *testing.T) (url string, entered, release chan struct{}, cancel context.CancelFunc, served chan error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	entered, release = make(chan struct{}), make(chan struct{})
	hs := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	})}
	ctx, cancel := context.WithCancel(context.Background())
	served = make(chan error, 1)
	go func() { served <- serve(ctx, ln, hs) }()
	return "http://" + ln.Addr().String() + "/relay/v1/push", entered, release, cancel, served
}

func TestServeShutdownDrainsInFlightRequest(t *testing.T) {
	url, entered, release, cancel, served := startServe(t)
	defer cancel()
	status := make(chan int, 1)
	go func() {
		resp, err := http.Post(url, "application/json", strings.NewReader("{}"))
		if err != nil {
			status <- -1
			return
		}
		resp.Body.Close()
		status <- resp.StatusCode
	}()
	<-entered
	cancel()
	select {
	case err := <-served:
		close(release)
		t.Fatalf("serve returned %v while a request was still in flight", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if got := <-status; got != http.StatusOK {
		t.Fatalf("in-flight request status = %d, want 200", got)
	}
	select {
	case err := <-served:
		requiref(t, err == nil, "serve = %v, want nil", err)
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after the drain")
	}
}

func TestServeShutdownGraceExceeded(t *testing.T) {
	old := shutdownGrace
	shutdownGrace = 50 * time.Millisecond
	defer func() { shutdownGrace = old }()
	url, entered, release, cancel, served := startServe(t)
	defer close(release)
	go func() {
		if resp, err := http.Post(url, "application/json", strings.NewReader("{}")); err == nil {
			resp.Body.Close()
		}
	}()
	<-entered
	cancel()
	select {
	case err := <-served:
		requiref(t, errors.Is(err, context.DeadlineExceeded), "serve = %v, want a deadline error", err)
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not give up after the grace period")
	}
}

// Exercise both the body-read and idle-connection deadlines on a real listener.
func TestHTTPServerClosesStalledConnections(t *testing.T) {
	oldRead, oldIdle := readTimeout, idleTimeout
	defer func() { readTimeout, idleTimeout = oldRead, oldIdle }()
	_, _, h := newTest(t)
	for _, tc := range []struct {
		name, req, want string
		read, idle      time.Duration
	}{
		{"stalled body", "POST /relay/v1/register HTTP/1.1\r\nHost: x\r\nContent-Length: 4000\r\n\r\n{\"apns_token\":", "HTTP/1.1 400 ",
			300 * time.Millisecond, 10 * time.Second},
		{"idle keep-alive", "GET /relay/v1/health HTTP/1.1\r\nHost: x\r\n\r\n", "HTTP/1.1 200 ", 10 * time.Second, 300 * time.Millisecond},
	} {
		readTimeout, idleTimeout = tc.read, tc.idle
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		served := make(chan error, 1)
		go func() { served <- serve(ctx, ln, newHTTPServer(h)) }()
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := io.WriteString(c, tc.req); err != nil {
			t.Fatalf("%s: write: %v", tc.name, err)
		}
		got, err := io.ReadAll(c)
		c.Close()
		cancel()
		<-served
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("%s: the relay kept the connection open: %v", tc.name, err)
		}
		if !strings.HasPrefix(string(got), tc.want) {
			t.Fatalf("%s: answer %q, want %q...", tc.name, got, tc.want)
		}
	}
}

func TestPushRequiresSingleBearerSchemeCaseInsensitively(t *testing.T) {
	_, f, h := newTest(t)
	g := register(t, h)
	body, _ := json.Marshal(PushRequest{Type: "alert", Sealed: sealed})

	send := func(headers ...string) int {
		r := httptest.NewRequest("POST", "/relay/v1/push", bytes.NewReader(body))
		r.RemoteAddr = "192.0.2.1:1234"
		for _, v := range headers {
			r.Header.Add("Authorization", v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}

	if got := send(g); got != http.StatusUnauthorized {
		t.Fatalf("bare grant without Bearer scheme = %d, want 401", got)
	}
	if got := send("Token " + g); got != http.StatusUnauthorized {
		t.Fatalf("non-Bearer scheme = %d, want 401", got)
	}
	if got := send("Bearer "+g, "Bearer "+g); got != http.StatusUnauthorized {
		t.Fatalf("duplicate Authorization headers = %d, want 401", got)
	}
	if got := send("bearer " + g); got != http.StatusOK {
		t.Fatalf("lowercase bearer scheme = %d, want 200", got)
	}
	if len(f.got) != 1 {
		t.Fatalf("sent %d pushes, want 1", len(f.got))
	}
}

func TestRegisterAndPushBodyLimitsAndTrailingTokens(t *testing.T) {
	_, f, h := newTest(t)
	g := register(t, h)

	postRaw := func(path, auth, raw string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(raw))
		r.RemoteAddr = "192.0.2.1:1234"
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}

	validReg := fmt.Sprintf(`{"apns_token":%q,"env":"sandbox","topic":%q}`, devTok, topic)
	if got := postRaw("/relay/v1/register", "", validReg+`{"extra":1}`); got != http.StatusBadRequest {
		t.Fatalf("register trailing JSON = %d, want 400", got)
	}
	if got := postRaw("/relay/v1/register", "", validReg+strings.Repeat(" ", maxBody)); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("register oversized padded body = %d, want 413", got)
	}

	validPush := fmt.Sprintf(`{"type":"alert","sealed":%q}`, sealed)
	if got := postRaw("/relay/v1/push", g, validPush+`{"extra":1}`); got != http.StatusBadRequest {
		t.Fatalf("push trailing JSON = %d, want 400", got)
	}
	if got := postRaw("/relay/v1/push", g, validPush+strings.Repeat(" ", maxBody)); got != http.StatusRequestEntityTooLarge {
		t.Fatalf("push oversized padded body = %d, want 413", got)
	}
	if len(f.got) != 0 {
		t.Fatalf("sent %d pushes on rejected bodies, want 0", len(f.got))
	}
}

func TestRequestBodyStopsAtInvalidPrefixAndAcceptsWrappedEOF(t *testing.T) {
	var tail bytes.Buffer
	body := io.MultiReader(strings.NewReader("!"), io.TeeReader(strings.NewReader("unneeded"), &tail))
	var dst struct{}
	var syntax *json.SyntaxError
	if err := readJSONBody(body, 12, &dst); !errors.As(err, &syntax) || tail.Len() != 0 {
		t.Fatalf("malformed prefix: error %v, tail bytes read %d", err, tail.Len())
	}
	for _, length := range []int64{2, -1} {
		body := io.MultiReader(strings.NewReader("{}"), iotest.ErrReader(fmt.Errorf("end: %w", io.EOF)))
		if err := readJSONBody(body, length, &dst); err != nil {
			t.Fatalf("wrapped EOF, content length %d: %v", length, err)
		}
	}
}

func TestDirectRegistrationQuotasIncludeIPv6Zone(t *testing.T) {
	s, _, _ := newTest(t)
	registerFrom := func(addr string) int {
		r := httptest.NewRequest(http.MethodPost, "/relay/v1/register", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		s.register(w, r)
		return w.Code
	}
	for range regBurst {
		requiref(t, registerFrom("[fe80::1%lan0]:42") == 400, "early limit")
	}
	requiref(t, registerFrom("[fe80::1%lan0]:43") == 429, "same link regained quota")
	requiref(t, registerFrom("[fe80::1%lan1]:42") == 400, "another link lost its quota")
}

func TestLimiterSweepsIdleKeysAboveThreshold(t *testing.T) {
	l, now := newLimiter(60, 4), time.Unix(100, 0)
	for i := range sweepAbove + 1 {
		requiref(t, l.allowAt(strconv.Itoa(i), now), "key %d refused", i)
	}
	requiref(t, l.keyCounts != nil, "count index missing")
	requiref(t, l.allowAt("first", now), "fresh key refused")
	firstSweep := l.swept
	requiref(t, l.allowAt("second", now.Add(l.refill/2)) && l.swept == firstSweep, "swept early")
	burst := func(key string, at time.Time) (n int) {
		for n < 5 && l.allowAt(key, at) {
			n++
		}
		return n
	}
	requiref(t, burst("0", now.Add(l.refill/2)) == 4, "retained key lost its full balance")
	later := now.Add(l.refill + time.Nanosecond)
	requiref(t, l.allowAt("after", later) && len(l.buckets) == 3 && l.keyCounts == nil, "stale keys or index retained")
	requiref(t, burst("1", later) == 4 && burst("0", later) == 2, "reclamation changed a full or partial balance")
}

func TestClientIPBlankForwardedHopAndSecretCreationGuards(t *testing.T) {
	s, _ := New(Config{Topics: []string{topic}, ProxySecret: "s3cret"}, &fakeAPNs{}, bytes.Repeat([]byte{7}, 32), t.Logf)
	for _, xff := range []string{"   ", ", 203.0.113.9", " , "} {
		r := httptest.NewRequest("POST", "/relay/v1/register", nil)
		r.RemoteAddr = "192.0.2.9:4321"
		r.Header.Set("X-Forwarded-For", xff)
		if got := s.clientIP(r).String(); got != "192.0.2.9" {
			t.Fatalf("clientIP(XFF=%q) = %q, want 192.0.2.9", xff, got)
		}
	}

	// Nested secret_path parent directories are created on first run, and concurrent first-run loads agree on one secret.
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested", "sub", "relay.secret")
	var wg sync.WaitGroup
	results := make([][]byte, 8)
	errs := make([]error, 8)
	start := make(chan struct{})
	var creationLog bytes.Buffer
	oldLog := log.Writer()
	log.SetOutput(&creationLog)
	defer log.SetOutput(oldLog)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			results[idx], errs[idx] = loadSecret(nested)
		}(i)
	}
	close(start)
	wg.Wait()
	if strings.Count(creationLog.String(), "relay: created "+nested) != 1 {
		t.Fatalf("creation log: %q", creationLog.String())
	}
	for i, err := range errs {
		if err != nil || len(results[i]) != 32 || !bytes.Equal(results[i], results[0]) {
			t.Fatalf("concurrent loadSecret[%d] = (%x, %v), want 32-byte match with %x", i, results[i], err, results[0])
		}
	}

	// With HOME unset, a ~/... secret_path must fail closed rather than resolving relative to /.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "AuthKey.p8")
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}), 0o600); err != nil {
		t.Fatal(err)
	}
	rogueTarget := filepath.Join(dir, "unexpanded.secret")
	cfgBytes, _ := json.Marshal(Config{
		Listen:     "127.0.0.1:0",
		APNs:       apns.Config{KeyID: "K123456789", TeamID: "T123456789", KeyPath: keyPath},
		Topics:     []string{topic},
		SecretPath: "~" + rogueTarget,
	})
	cfgPath := filepath.Join(dir, "relay.json")
	if err := os.WriteFile(cfgPath, cfgBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Run(ctx, cfgPath); err == nil {
		t.Fatal("Run succeeded with ~/... secret_path and empty HOME, want error")
	}
	if _, statErr := os.Stat(rogueTarget); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("rogue root-relative secret created at %s (stat err=%v)", rogueTarget, statErr)
	}
}

func requiref(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
