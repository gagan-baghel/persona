package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The bodies a relay answers with (codes and messages as it sends them).
const (
	quotaBody = `{"error":{"type":"rate_limit_error","code":"account_quota_exhausted","message":"Account usage limit reached"}}`
	busyBody  = `{"error":{"type":"service_unavailable","code":"account_concurrency_full","message":"OpenAI account concurrency is full; please retry shortly"}}`
)

// clock replaces the package's time and log for one test.
type clock struct {
	mu   sync.Mutex
	t    time.Time
	logs []string
}

func fakeClock(t *testing.T) *clock {
	c := &clock{t: time.Date(2026, 11, 2, 19, 43, 0, 0, time.UTC)}
	oldNow, oldLog, oldRand := now, logf, busyJitterRand
	now = func() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
	logf = func(f string, a ...any) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.logs = append(c.logs, fmt.Sprintf(f, a...))
	}
	busyJitterRand = zeroInt64N
	t.Cleanup(func() { now, logf, busyJitterRand = oldNow, oldLog, oldRand })
	return c
}

func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func (c *clock) lines() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.logs...)
}

// upstream answers each request with what reply says, counting them and the most in flight at once.
type upstream struct {
	srv      *httptest.Server
	sent     atomic.Int32
	inflight atomic.Int32
	most     atomic.Int32
	mu       sync.Mutex
	reply    func(w http.ResponseWriter)
	hold     time.Duration
	arrived  chan struct{} // closed when the first request comes in
	once     sync.Once
}

func newUpstream(t *testing.T, reply func(w http.ResponseWriter)) *upstream {
	u := &upstream{reply: reply, arrived: make(chan struct{})}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		u.sent.Add(1)
		u.once.Do(func() { close(u.arrived) })
		n := u.inflight.Add(1)
		defer u.inflight.Add(-1)
		for m := u.most.Load(); n > m && !u.most.CompareAndSwap(m, n); m = u.most.Load() {
		}
		u.mu.Lock()
		reply, hold := u.reply, u.hold
		u.mu.Unlock()
		time.Sleep(hold)
		reply(w)
	}))
	t.Cleanup(u.srv.Close)
	// Gates are package-global and keyed by the server's address, and every test runs on the same fake clock: once this
	// server's port is reused by a later test's server, a pause left here would still be in force there and its request
	// would never go out. The gates of this server go with it.
	host := strings.TrimPrefix(u.srv.URL, "http://")
	t.Cleanup(func() {
		gates.Range(func(k, v any) bool {
			if h := v.(*gate).host; h == host || strings.HasPrefix(h, host+":") {
				gates.Delete(k)
			}
			return true
		})
	})
	return u
}

func (u *upstream) set(reply func(w http.ResponseWriter)) {
	u.mu.Lock()
	u.reply = reply
	u.mu.Unlock()
}

func (u *upstream) client(key string) *Client {
	return New(Config{BaseURL: u.srv.URL, APIKey: key, Model: "m"})
}

func answer(status int, body string, header ...string) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		for i := 0; i+1 < len(header); i += 2 {
			w.Header().Set(header[i], header[i+1])
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func ok(w http.ResponseWriter) {
	_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text", "text": `{"ok":true}`}}})
}

func call(c *Client) error {
	var out struct{ OK bool }
	err := c.JSON(context.Background(), "sys", "user", &out)
	if err == nil && !out.OK {
		return errors.New("no answer")
	}
	return err
}

func TestQuotaPausesTheConnection(t *testing.T) {
	clk := fakeClock(t)
	u := newUpstream(t, answer(429, quotaBody))
	c := u.client("k")

	// The first request finds out; the next 49 are put off without being sent.
	for i := range 50 {
		err := call(c)
		if !IsPaused(err) {
			t.Fatalf("call %d: %v, want paused", i, err)
		}
		if i == 0 && err.Error() != "额度用完，30 分钟后重试" {
			t.Errorf("text = %q", err.Error())
		}
	}
	if n := u.sent.Load(); n != 1 {
		t.Fatalf("sent %d requests, want 1", n)
	}
	if p := Held(c.Config()); p == nil || p.Reason != ReasonQuota || !p.Until.Equal(now().Add(30*time.Minute)) {
		t.Fatalf("held = %+v", p)
	}
	logs := clk.lines()
	if len(logs) != 1 || !strings.Contains(logs[0], "out of quota (HTTP 429 account_quota_exhausted: Account usage limit reached)") ||
		!strings.Contains(logs[0], "until 20:13:00") {
		t.Fatalf("logs = %q", logs)
	}

	// 29 minutes on: still put off. At 30 one request goes, and it is turned away again: another 30 minutes, no new
	// line in the log.
	clk.add(29 * time.Minute)
	if err := call(c); !IsPaused(err) || err.Error() != "额度用完，1 分钟后重试" {
		t.Fatalf("at 29 min: %v", err)
	}
	clk.add(time.Minute)
	if err := call(c); !IsPaused(err) {
		t.Fatalf("probe: %v", err)
	}
	if err := call(c); !IsPaused(err) {
		t.Fatalf("after the probe: %v", err)
	}
	if n := u.sent.Load(); n != 2 {
		t.Fatalf("sent %d requests, want 2", n)
	}
	if len(clk.lines()) != 1 {
		t.Fatalf("logs = %q", clk.lines())
	}

	// The quota is back: the probe goes through, the connection opens, everything after it is sent.
	u.set(ok)
	clk.add(30 * time.Minute)
	for i := range 5 {
		if err := call(c); err != nil {
			t.Fatalf("call %d after the quota is back: %v", i, err)
		}
	}
	if n := u.sent.Load(); n != 7 {
		t.Fatalf("sent %d requests, want 7", n)
	}
	if Held(c.Config()) != nil {
		t.Fatal("still held")
	}
	logs = clk.lines()
	if len(logs) != 2 || !strings.Contains(logs[1], "answers again after 1h0m0s; 51 request(s) were put off") {
		t.Fatalf("logs = %q", logs)
	}
}

func TestRetryAfterSetsThePause(t *testing.T) {
	fakeClock(t)
	u := newUpstream(t, answer(429, quotaBody, "Retry-After", "120"))
	c := u.client("k")
	if err := call(c); !IsPaused(err) || err.Error() != "额度用完，2 分钟后重试" {
		t.Fatalf("err = %v", err)
	}
	if p := Held(c.Config()); p == nil || !p.Until.Equal(now().Add(2*time.Minute)) {
		t.Fatalf("held = %+v", p)
	}
}

// fatals records what EndQuotaPauseForTest fails its test with.
type fatals struct{ got []string }

func (f *fatals) Helper() {}
func (f *fatals) Fatalf(format string, args ...any) {
	f.got = append(f.got, fmt.Sprintf(format, args...))
}

// EndQuotaPauseForTest runs a short quota pause out at once and nothing else: the next request still goes first to
// find out. A longer pause fails the test and stays; a busy pause stays.
func TestEndQuotaPauseForTestEndsOnlyAShortQuotaPause(t *testing.T) {
	fakeClock(t)
	u := newUpstream(t, answer(429, quotaBody, "Retry-After", "120"))
	c := u.client("k")
	if err := call(c); !IsPaused(err) {
		t.Fatalf("err = %v", err)
	}
	var f fatals
	EndQuotaPauseForTest(&f, c.Config(), time.Minute)
	if p := Held(c.Config()); len(f.got) != 1 || p == nil || !p.Until.After(now()) {
		t.Fatalf("a two-minute pause with a minute at most: failed %q, held %+v", f.got, p)
	}
	EndQuotaPauseForTest(t, c.Config(), 2*time.Minute)
	if p := Held(c.Config()); p == nil || p.Reason != ReasonQuota || !p.Until.Equal(now()) {
		t.Fatalf("held = %+v, want held until now", p)
	}
	u.set(ok)
	if err := call(c); err != nil {
		t.Fatalf("the request after the pause: %v", err)
	}
	if n := u.sent.Load(); n != 2 || Held(c.Config()) != nil {
		t.Fatalf("sent %d, held %+v", n, Held(c.Config()))
	}
	EndQuotaPauseForTest(t, c.Config(), time.Minute) // not held: nothing
	if Held(c.Config()) != nil {
		t.Fatal("held again")
	}

	busy := newUpstream(t, answer(503, busyBody)).client("k2")
	if err := call(busy); !IsPaused(err) {
		t.Fatalf("busy err = %v", err)
	}
	before := Held(busy.Config())
	EndQuotaPauseForTest(t, busy.Config(), time.Hour)
	if p := Held(busy.Config()); before == nil || p == nil || !p.Until.Equal(before.Until) {
		t.Fatalf("a busy pause: held %+v, then %+v", before, p)
	}
}

func TestBusyBacksOffExponentially(t *testing.T) {
	clk := fakeClock(t)
	u := newUpstream(t, answer(503, busyBody))
	c := u.client("k")
	for i, want := range []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second} {
		err := call(c)
		if !IsPaused(err) {
			t.Fatalf("round %d: %v", i, err)
		}
		p := Held(c.Config())
		if p == nil || p.Reason != ReasonBusy || !p.Until.Equal(now().Add(want)) {
			t.Fatalf("round %d: held = %+v, want %s", i, p, want)
		}
		if err := call(c); !IsPaused(err) { // put off, not sent
			t.Fatalf("round %d, during the pause: %v", i, err)
		}
		clk.add(want)
	}
	if n := u.sent.Load(); n != 4 {
		t.Fatalf("sent %d requests, want 4", n)
	}
	u.set(ok)
	if err := call(c); err != nil {
		t.Fatalf("after the pause: %v", err)
	}
	if logs := clk.lines(); len(logs) != 2 || !strings.Contains(logs[0], "is busy (HTTP 503 account_concurrency_full:") {
		t.Fatalf("logs = %q", logs)
	}
	// Busy answers in a row start over once it has answered.
	u.set(answer(503, busyBody))
	_ = call(c)
	if p := Held(c.Config()); p == nil || !p.Until.Equal(now().Add(5*time.Second)) {
		t.Fatalf("held = %+v", p)
	}
}

func TestBusyCapsTheRequestsInFlight(t *testing.T) {
	clk := fakeClock(t)
	oldGrow := growAfter
	growAfter = 100
	t.Cleanup(func() { growAfter = oldGrow })
	// Four out at once (each answers once all four have arrived), all busy: the cap becomes two, and the three that
	// were already out do not add to the pause.
	arrived := make(chan struct{})
	var n atomic.Int32
	u := newUpstream(t, func(w http.ResponseWriter) {
		if n.Add(1) == 4 {
			close(arrived)
		}
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
		}
		answer(503, busyBody)(w)
	})
	c := u.client("k")
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = call(c) }()
	}
	wg.Wait()
	g := gateForModel(u.srv.URL, "k", "m")
	g.mu.Lock()
	cap, strikes := g.cap, g.strikes
	g.mu.Unlock()
	if u.sent.Load() != 4 || cap != 2 || strikes != 1 {
		t.Fatalf("sent %d, cap %d, strikes %d; want 4, 2, 1", u.sent.Load(), cap, strikes)
	}

	// Back: one probe, then twelve at once, never more than two at the upstream, none lost.
	u.set(ok)
	u.mu.Lock()
	u.hold = 50 * time.Millisecond
	u.mu.Unlock()
	clk.add(5 * time.Second)
	if err := call(c); err != nil {
		t.Fatalf("probe: %v", err)
	}
	u.most.Store(0)
	var failed atomic.Int32
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if call(c) != nil {
				failed.Add(1)
			}
		}()
	}
	wg.Wait()
	if failed.Load() != 0 || u.most.Load() > 2 {
		t.Fatalf("%d failed, %d at once at most", failed.Load(), u.most.Load())
	}
}

// A background request (Background) queued under the cap waits at most its slot wait, then is put off without being
// sent, however long its own deadline: a knowledge base call (three minutes) used to wait it all out behind the requests
// in flight. Any other request on the connection waits until its own deadline, as before.
func TestSlotWaitIsBoundedForBackground(t *testing.T) {
	fakeClock(t)
	release := make(chan struct{})
	u := newUpstream(t, func(w http.ResponseWriter) {
		<-release
		ok(w)
	})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	t.Cleanup(free) // before the server's Close (cleanups run last first), so a failed test does not hang it
	c := u.client("k")
	g := gateForModel(u.srv.URL, "k", "m")
	g.mu.Lock()
	g.cap = 1
	g.mu.Unlock()
	first := make(chan error, 1)
	go func() { first <- call(c) }()
	select { // the first one holds the only slot
	case <-u.arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the first call never reached the upstream")
	}
	var out struct{ OK bool }

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	start := time.Now()
	err := c.JSON(withSlotWait(ctx, 100*time.Millisecond), "sys", "user", &out)
	if waited := time.Since(start); !IsPaused(err) || waited > 5*time.Second {
		t.Fatalf("background call: %v after %v; want put off after about 100ms", err, waited)
	}

	fg, cancelFG := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancelFG()
	start = time.Now()
	err = c.JSON(fg, "sys", "user", &out)
	if waited := time.Since(start); !IsPaused(err) || waited < 350*time.Millisecond {
		t.Fatalf("other call: %v after %v; want put off at its own deadline (400ms)", err, waited)
	}
	if n := u.sent.Load(); n != 1 {
		t.Fatalf("sent %d, want only the first", n)
	}
	free()
	if err := <-first; err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := call(c); err != nil { // the slot is free again
		t.Fatalf("after the slot came back: %v", err)
	}
}

func TestCapGrowsBackAndLifts(t *testing.T) {
	fakeClock(t)
	oldGrow, oldLift := growAfter, capLift
	growAfter, capLift = 2, 3
	t.Cleanup(func() { growAfter, capLift = oldGrow, oldLift })
	u := newUpstream(t, ok)
	c := u.client("k")
	g := gateForModel(u.srv.URL, "k", "m")
	g.mu.Lock()
	g.cap = 2
	g.mu.Unlock()
	caps := []int{}
	for range 4 {
		if err := call(c); err != nil {
			t.Fatal(err)
		}
		g.mu.Lock()
		caps = append(caps, g.cap)
		g.mu.Unlock()
	}
	if fmt.Sprint(caps) != "[2 3 3 0]" {
		t.Fatalf("caps = %v", caps)
	}
}

func TestTheGateIsPerConnection(t *testing.T) {
	fakeClock(t)
	u := newUpstream(t, answer(429, quotaBody))
	if err := call(u.client("k1")); !IsPaused(err) {
		t.Fatal(err)
	}
	u.set(ok)
	if err := call(u.client("k2")); err != nil { // another key on the same address
		t.Fatalf("another key: %v", err)
	}
	if err := call(u.client("k1")); !IsPaused(err) {
		t.Fatalf("the held key: %v", err)
	}
	if u.sent.Load() != 2 {
		t.Fatalf("sent %d", u.sent.Load())
	}
}

func TestTheGateIsolatesModelsOnSharedGateway(t *testing.T) {
	fakeClock(t)
	u := newUpstream(t, answer(429, quotaBody))
	modelA := New(Config{BaseURL: u.srv.URL, APIKey: "k-shared", Model: "model-a"})
	modelB := New(Config{BaseURL: u.srv.URL, APIKey: "k-shared", Model: "model-b"})
	if err := call(modelA); !IsPaused(err) {
		t.Fatalf("model-a first call = %v, want paused", err)
	}
	if Held(modelA.Config()) == nil {
		t.Fatal("model-a should be held after quota 429")
	}
	if Held(modelB.Config()) != nil {
		t.Fatal("model-b on same gateway must not inherit model-a's quota hold")
	}
	u.set(ok)
	if err := call(modelB); err != nil {
		t.Fatalf("model-b on same gateway failed while model-a held: %v", err)
	}
	if err := call(modelA); !IsPaused(err) {
		t.Fatalf("model-a second call = %v, want still paused", err)
	}
	if u.sent.Load() != 2 {
		t.Fatalf("sent %d, want 2 (1 for model-a, 1 for model-b)", u.sent.Load())
	}
}

func TestHTTPGateModelKeyNormalization(t *testing.T) {
	const base = "https://gateway.example.com/v1"
	if gateKeyFor("chat", base, "k", " Model-A ") != gateKeyFor("chat", base, "k", "model-a") {
		t.Fatal("case/whitespace variants of a model must share one gate key")
	}
	if gateKeyFor("chat", base, "k", "model-a") == gateKeyFor("chat", base, "k", "model-b") {
		t.Fatal("different models must have different gate keys")
	}
	if gateKeyFor("chat", base, "k", "") == gateKeyFor("chat", base, "k") {
		t.Fatal("an explicitly blank model must not collapse into the credential-wide key")
	}
}

func TestHTTPGateModelIsolationKeepsCooldown(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		headers    []string
		wantReason string
		wantPause  time.Duration
	}{
		{
			name:       "quota with retry-after",
			status:     http.StatusTooManyRequests,
			body:       quotaBody,
			headers:    []string{"Retry-After", "120"},
			wantReason: ReasonQuota,
			wantPause:  120 * time.Second,
		},
		{
			name:       "ordinary 429",
			status:     http.StatusTooManyRequests,
			body:       `{"error":{"message":"too many requests"}}`,
			wantReason: ReasonBusy,
			wantPause:  busyFirst,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clk := fakeClock(t)
			u := newUpstream(t, answer(tc.status, tc.body, tc.headers...))
			a := New(Config{BaseURL: u.srv.URL, APIKey: "k-iso", Model: "  Model-A  "})
			b := New(Config{BaseURL: u.srv.URL, APIKey: "k-iso", Model: "model-b"})
			if err := call(a); !IsPaused(err) {
				t.Fatalf("model-a first call = %v, want paused", err)
			}
			pause := Held(a.Config())
			if pause == nil {
				t.Fatal("model-a should be held")
			}
			if pause.Reason != tc.wantReason {
				t.Fatalf("model-a pause reason = %q, want %q", pause.Reason, tc.wantReason)
			}
			clk.mu.Lock()
			wantUntil := clk.t.Add(tc.wantPause)
			clk.mu.Unlock()
			if !pause.Until.Equal(wantUntil) {
				t.Fatalf("model-a pause until = %s, want %s", pause.Until, wantUntil)
			}
			if Held(New(Config{BaseURL: u.srv.URL, APIKey: "k-iso", Model: "MODEL-A"}).Config()) == nil {
				t.Fatal("case variant of model-a must see the same cooldown")
			}
			if Held(b.Config()) != nil {
				t.Fatal("model-b on the same gateway must not inherit model-a's pause")
			}
			u.set(ok)
			if err := call(b); err != nil {
				t.Fatalf("model-b while model-a is held = %v, want nil", err)
			}
			if err := call(a); !IsPaused(err) {
				t.Fatalf("model-a second call = %v, want its existing cooldown", err)
			}
			if got := u.sent.Load(); got != 2 {
				t.Fatalf("sent %d requests, want 2 (model-a once, model-b once)", got)
			}
		})
	}
}

func TestHTTPGateBlankModelIsNotCredentialWide(t *testing.T) {
	fakeClock(t)
	u := newUpstream(t, answer(429, quotaBody))
	blank := New(Config{BaseURL: u.srv.URL, APIKey: "k-blank", Model: "   "})
	b := New(Config{BaseURL: u.srv.URL, APIKey: "k-blank", Model: "model-b"})
	if err := call(blank); !IsPaused(err) {
		t.Fatalf("blank-model call = %v, want paused", err)
	}
	if Held(blank.Config()) == nil {
		t.Fatal("blank model should have its own hold")
	}
	if Held(b.Config()) != nil {
		t.Fatal("an ordinary model-scoped 429 from a blank model must not hold model-b")
	}
	u.set(ok)
	if err := call(b); err != nil {
		t.Fatalf("model-b after blank-model 429 = %v, want nil", err)
	}

	// A genuinely credential-wide answer from a blank model still holds every sibling.
	u.set(answer(429, `{"error":{"code":"organization_spend_limit_exceeded","message":"org spend limit reached"}}`))
	blankOrg := New(Config{BaseURL: u.srv.URL, APIKey: "k-blank-org", Model: "   "})
	bOrg := New(Config{BaseURL: u.srv.URL, APIKey: "k-blank-org", Model: "model-b"})
	if err := call(blankOrg); !IsPaused(err) {
		t.Fatalf("blank-model org-limit call = %v, want paused", err)
	}
	if Held(bOrg.Config()) == nil {
		t.Fatal("credential-wide limit reported by a blank model must still hold model-b")
	}
}

func TestHTTPGateEmptyModelHasNoGate(t *testing.T) {
	cfg := Config{BaseURL: "https://gateway.example.com/v1", APIKey: "k-empty"}
	if _, ok := gateRefsOf(cfg); ok {
		t.Fatal("a config without a model is not a configured HTTP connection and must not create a gate")
	}
	if Held(cfg) != nil || HeldActive(cfg) != nil {
		t.Fatal("empty-model config must be unpaused rather than falling into a credential-wide gate")
	}
}

func TestGateForAPIModelConcurrentNormalization(t *testing.T) {
	const (
		base = "https://gateway.example.com/v1"
		key  = "k-concurrent-model"
	)
	t.Cleanup(func() {
		gates.Delete(modelGateID("chat", base, key, "model-a"))
		gates.Delete(modelGateID("chat", base, key, "model-b"))
		gates.Delete(credentialGateID("chat", base, key))
	})
	first := gateForAPIModel("chat", base, key, "model-a")
	variants := []string{"model-a", " MODEL-A ", "Model-A\t"}
	var mismatch atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			model := variants[i%len(variants)]
			if gateForAPIModel("chat", base, key, model) != first {
				mismatch.Store(true)
			}
			_ = Held(Config{API: "chat", BaseURL: base, APIKey: key, Model: model})
		}(i)
	}
	wg.Wait()
	if mismatch.Load() {
		t.Fatal("concurrent case/whitespace variants did not resolve to one gate")
	}
	if other := gateForAPIModel("chat", base, key, "model-b"); other == first {
		t.Fatal("model-b shared model-a's gate")
	}
}

func TestCredentialWideLimitHoldsAllModelsOnSameKey(t *testing.T) {
	clk := fakeClock(t)
	orgBody := `{"error":{"code":"organization_spend_limit_exceeded","message":"org spend limit reached"}}`
	u := newUpstream(t, answer(429, orgBody))
	modelA := New(Config{BaseURL: u.srv.URL, APIKey: "k-org", Model: "model-a"})
	modelB := New(Config{BaseURL: u.srv.URL, APIKey: "k-org", Model: "model-b"})
	if err := call(modelA); !IsPaused(err) {
		t.Fatalf("model-a = %v, want paused", err)
	}
	if HeldActive(modelB.Config()) == nil {
		t.Fatal("model-b sharing credential must be held after org spend limit")
	}
	u.set(ok)
	if err := call(modelB); !IsPaused(err) {
		t.Fatalf("model-b during org spend hold = %v, want paused", err)
	}
	if u.sent.Load() != 1 {
		t.Fatalf("sent %d, want 1", u.sent.Load())
	}
	// Once the hold expires, a successful call clears the credential-wide hold.
	clk.add(quotaPause + time.Second)
	if HeldActive(modelB.Config()) != nil {
		t.Fatal("HeldActive must return nil once pause has elapsed")
	}
	if err := call(modelB); err != nil {
		t.Fatalf("model-b after hold expiry = %v, want nil", err)
	}
	if Held(modelB.Config()) != nil {
		t.Fatal("credential-wide hold should clear after successful call")
	}

	// An HTTP 402 with an explicit model-scoped code must stay isolated to that model.
	u2 := newUpstream(t, answer(402, `{"error":{"code":"api_key_model_limit_exhausted","message":"model limit reached"}}`))
	m1 := New(Config{BaseURL: u2.srv.URL, APIKey: "k-402", Model: "model-1"})
	m2 := New(Config{BaseURL: u2.srv.URL, APIKey: "k-402", Model: "model-2"})
	if err := call(m1); !IsPaused(err) {
		t.Fatalf("402 model-scoped = %v, want paused", err)
	}
	if HeldActive(m2.Config()) != nil {
		t.Fatal("explicit model-scoped 402 must not hold sibling model")
	}
	u2.set(ok)
	if err := call(m2); err != nil {
		t.Fatalf("sibling model after model-scoped 402 = %v, want nil", err)
	}
}

func TestInFlightSiblingDoesNotEraseNewCredentialWideHold(t *testing.T) {
	fakeClock(t)
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"model-b"`) {
			close(started)
			<-release
			ok(w)
			return
		}
		answer(429, `{"error":{"code":"organization_spend_limit_exceeded","message":"org spend limit reached"}}`)(w)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	t.Cleanup(func() {
		gates.Range(func(k, v any) bool {
			if h := v.(*gate).host; h == host || strings.HasPrefix(h, host+":") {
				gates.Delete(k)
			}
			return true
		})
	})

	modelA := New(Config{BaseURL: srv.URL, APIKey: "k-inflight", Model: "model-a"})
	modelB := New(Config{BaseURL: srv.URL, APIKey: "k-inflight", Model: "model-b"})
	bDone := make(chan error, 1)
	go func() { bDone <- call(modelB) }()
	<-started
	if err := call(modelA); !IsPaused(err) {
		t.Fatalf("model-a org limit = %v, want paused", err)
	}
	close(release)
	if err := <-bDone; err != nil {
		t.Fatalf("in-flight model-b = %v, want nil", err)
	}
	if HeldActive(modelB.Config()) == nil {
		t.Fatal("in-flight model-b response prematurely cleared newer credential-wide hold")
	}
}

func TestProbeAnswerIsSingleUseAcrossSSERetry(t *testing.T) {
	clk := fakeClock(t)
	const sseRejectNone = "event: response.failed\n" +
		`data: {"type":"response.failed","response":{"error":{"code":"invalid_request_error","param":"reasoning.effort","message":"Unsupported value: 'none' is not supported with this model. Supported values are: 'medium'."}}}` + "\n\n"
	retryHoldStarted := make(chan struct{})
	releaseRetry := make(chan struct{})
	var attempt atomic.Int32
	client := NewWith(Config{API: "responses", BaseURL: "https://probe-single-use.example/v1", APIKey: "k-probe", Model: "m-probe", ReasoningEffort: "off"}, roundTripFunc(func(req *http.Request) (*http.Response, error) {
		n := attempt.Add(1)
		switch n {
		case 1:
			// Initial busy 503 holds the gate.
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(busyBody)), Request: req}, nil
		case 2:
			// Probe request gets 200 (releases gate), then returns SSE off-effort rejection.
			h := make(http.Header)
			h.Set("Content-Type", "text/event-stream")
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(sseRejectNone)), Request: req}, nil
		default:
			close(retryHoldStarted)
			<-releaseRetry
			return okStreamResponse(req, "responses"), nil
		}
	}))
	if _, err := client.Chat(t.Context(), shortRequest(true)); !IsPaused(err) {
		t.Fatalf("initial busy call = %v, want paused", err)
	}
	clk.add(busyFirst + time.Second)
	g := gateForAPIModel("responses", "https://probe-single-use.example/v1", "k-probe", "m-probe")
	doneCh := make(chan error, 1)
	go func() {
		_, err := client.Chat(t.Context(), shortRequest(true))
		doneCh <- err
	}()
	<-retryHoldStarted
	// Simulate another request establishing a new hold and starting its own recovery probe while the retry is in flight.
	g.mu.Lock()
	g.held = true
	g.probing = true
	g.pause = Pause{Reason: ReasonBusy, Until: clk.t.Add(time.Minute)}
	g.mu.Unlock()
	close(releaseRetry)
	if err := <-doneCh; err != nil {
		t.Fatalf("retry call = %v, want nil", err)
	}
	g.mu.Lock()
	stillHeld, stillProbing := g.held, g.probing
	g.mu.Unlock()
	if !stillHeld || !stillProbing {
		t.Fatalf("second HTTP 200 on retry prematurely released newer probe: held=%v probing=%v", stillHeld, stillProbing)
	}
	// Clean up synthetic gate.
	gates.Delete(modelGateID("responses", "https://probe-single-use.example/v1", "k-probe", "m-probe"))
}

func TestResponsesAPIIsGatedToo(t *testing.T) {
	fakeClock(t)
	u := newUpstream(t, answer(503, busyBody))
	c := New(Config{API: "responses", BaseURL: u.srv.URL, APIKey: "k", Model: "m"})
	for range 3 {
		if _, err := c.Complete(context.Background(), "s", "u", 10); !IsPaused(err) {
			t.Fatalf("err = %v", err)
		}
	}
	if u.sent.Load() != 1 {
		t.Fatalf("sent %d", u.sent.Load())
	}
}

// A Responses stream can report a limit after its 200 (relays and Codex-style backends put it in the response.failed
// or error event's code): it holds the connection like the HTTP answer. Any other failure is sent again as before.
func TestResponsesStreamLimitsPause(t *testing.T) {
	for _, c := range []struct {
		name, event, reason, detail string
		pause                       time.Duration
	}{
		{"rate limit", `{"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","message":"Rate limit reached. Please try again in 20s."}}}`,
			ReasonBusy, "(stream rate_limit_exceeded: Rate limit reached. Please try again in 20s.)", 20 * time.Second},
		{"quota", `{"type":"response.failed","response":{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}}`,
			ReasonQuota, "(stream insufficient_quota: You exceeded your current quota)", quotaPause},
		{"error event", `{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached"}`,
			ReasonBusy, "(stream rate_limit_exceeded: Rate limit reached)", busyFirst},
		{"other failure", `{"type":"response.failed","response":{"error":{"code":"server_error","message":"boom"}}}`, "", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := fakeClock(t)
			u := newUpstream(t, answer(200, "data: "+c.event+"\n\n"))
			cl := New(Config{API: "responses", BaseURL: u.srv.URL, APIKey: "k", Model: "m"})
			var errs [2]error
			for i := range errs {
				_, errs[i] = cl.Complete(context.Background(), "s", "u", 10)
			}
			p := Held(cl.Config())
			if c.reason == "" {
				if u.sent.Load() != 2 || p != nil || IsPaused(errs[0]) || errs[1] == nil || errs[1].Error() != "ai: response.failed: boom" {
					t.Fatalf("sent %d, held %+v, errs %v", u.sent.Load(), p, errs)
				}
				return
			}
			if !IsPaused(errs[0]) || !IsPaused(errs[1]) || Transient(errs[0]) || u.sent.Load() != 1 {
				t.Fatalf("sent %d, errs %v", u.sent.Load(), errs)
			}
			if p == nil || p.Reason != c.reason || !p.Until.Equal(now().Add(c.pause)) {
				t.Fatalf("held = %+v, want %s for %s", p, c.reason, c.pause)
			}
			if logs := clk.lines(); len(logs) != 1 || !strings.Contains(logs[0], c.detail) {
				t.Fatalf("logs = %q", logs)
			}
		})
	}
}

func TestOtherErrorsDoNotPause(t *testing.T) {
	fakeClock(t)
	u := newUpstream(t, answer(500, `{"error":{"message":"boom"}}`))
	c := u.client("k")
	for range 3 {
		if err := call(c); err == nil || IsPaused(err) || !strings.Contains(err.Error(), "HTTP 500") {
			t.Fatalf("err = %v", err)
		}
	}
	if u.sent.Load() != 3 || Held(c.Config()) != nil {
		t.Fatalf("sent %d, held %v", u.sent.Load(), Held(c.Config()))
	}
}

func TestClassify(t *testing.T) {
	fakeClock(t)
	cases := []struct {
		status int
		body   string
		want   string
	}{
		{429, quotaBody, ReasonQuota},
		{503, busyBody, ReasonBusy},
		{429, `{"error":{"type":"rate_limit_error","message":"Number of requests has exceeded your per-minute rate limit"}}`, ReasonBusy},
		{429, `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`, ReasonQuota},
		{529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, ReasonBusy},
		{503, `upstream connect error`, ReasonBusy},
		{500, quotaBody, ReasonQuota},
		{400, `{"error":{"message":"bad request"}}`, ""},
	}
	for _, c := range cases {
		if got, _, _ := classify(&httpError{status: c.status, body: c.body}); got != c.want {
			t.Errorf("%d %s: %q, want %q", c.status, c.body, got, c.want)
		}
	}
	if d := retryAfter("30"); d != 30*time.Second {
		t.Errorf("retryAfter(30) = %s", d)
	}
	if d := retryAfter(now().Add(90 * time.Second).Format(http.TimeFormat)); d != 90*time.Second {
		t.Errorf("retryAfter(date) = %s", d)
	}
	if d := retryAfter("999999"); d != afterMost {
		t.Errorf("retryAfter(huge) = %s", d)
	}
	for msg, want := range map[string]time.Duration{
		"Please try again in 1.5s.": 1500 * time.Millisecond, "try again in 250ms": 250 * time.Millisecond,
		"Try again in 20 seconds": 20 * time.Second, "try again in 99999999s": afterMost, "Rate limit reached": 0,
		// Go-style durations of more than one unit, as OpenAI's rate-limit messages write them
		"Please try again in 6m0s.": 6 * time.Minute, "try again in 1m30s": 90 * time.Second,
		"try again in 1h2m3.5s": time.Hour + 2*time.Minute + 3500*time.Millisecond, "try again in 2 minutes": 2 * time.Minute,
		"try again in 1m 30s, thanks": 90 * time.Second, "try again in 5 more minutes": 0,
	} {
		if d := tryAgain(msg); d != want {
			t.Errorf("tryAgain(%q) = %s, want %s", msg, d, want)
		}
	}
	if got, _, _ := classify(fmt.Errorf("wrapped: %w", streamLimitFor("error", "Slow_Down", "m"))); got != ReasonBusy {
		t.Errorf("a wrapped stream limit: %q", got)
	}
}

// headersIn tells a fake upstream that the client has the response headers (the round trip returned), so the fake
// can cut the body after them rather than before.
type headersIn struct {
	next http.RoundTripper
	done func()
}

func (h headersIn) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := h.next.RoundTrip(r)
	h.done()
	return resp, err
}

// Transient tells a failure worth one more try (no answer in time, a gateway's 5xx, a connection that failed
// partway through the reply) from one that answers the same again: a request turned down, a model that isn't set up,
// a refusal, a pause (#1532).
func TestTransient(t *testing.T) {
	fakeClock(t) // the 429 below holds its connection: keep the gate's log line out of the output
	// ask sends one request through api to a fake whose handle gets the headers channel (closed once the client has
	// the response headers) and returns the error.
	ask := func(api string, handle func(w http.ResponseWriter, headers <-chan struct{})) error {
		headers := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost { // a port probe from elsewhere on the machine, not this test's client
				http.NotFound(w, r)
				return
			}
			handle(w, headers)
		}))
		defer srv.Close()
		c := New(Config{API: api, BaseURL: srv.URL, APIKey: "k", Model: "m"})
		c.http.Transport = headersIn{next: srv.Client().Transport, done: sync.OnceFunc(func() { close(headers) })}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := c.Complete(ctx, "", "hi", 10)
		return err
	}
	// shortBody answers a Messages reply that stops before its Content-Length.
	shortBody := func(w http.ResponseWriter, _ <-chan struct{}) {
		body := `{"content":[{"type":"text","text":"hel`
		w.Header().Set("Content-Length", strconv.Itoa(len(body)+64))
		_, _ = io.WriteString(w, body)
	}
	// reset answers 200 and one stream event, then resets the connection once the client has the headers.
	reset := func(event string) func(w http.ResponseWriter, headers <-chan struct{}) {
		return func(w http.ResponseWriter, headers <-chan struct{}) {
			conn, buf, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			defer conn.Close()
			chunk := "data: " + event + "\n\n"
			_, _ = fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n",
				len(chunk), chunk)
			_ = buf.Flush()
			select {
			case <-headers:
			case <-time.After(5 * time.Second):
			}
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetLinger(0) // Close sends RST instead of FIN
			}
		}
	}
	// unfinished answers one Chat Completions event and ends the stream cleanly, with no finish_reason or [DONE].
	unfinished := func(w http.ResponseWriter, _ <-chan struct{}) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"hel"}}]}`+"\n\n")
	}
	refusal := func(w http.ResponseWriter, _ <-chan struct{}) {
		_, _ = io.WriteString(w, `{"content":[],"stop_reason":"refusal"}`)
	}
	const chatEvent = `{"choices":[{"index":0,"delta":{"content":"hel"}}]}`
	const responsesEvent = `{"type":"response.output_text.delta","delta":"hel"}`
	status := func(code int) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":{"message":"no"}}`, code)
		}))
		defer srv.Close()
		_, err := New(Config{BaseURL: srv.URL, APIKey: "k", Model: "m"}).Complete(context.Background(), "", "hi", 10)
		return err
	}
	slow := func() error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body) // the server notices the client went only once the body is read
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}))
		defer srv.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := New(Config{BaseURL: srv.URL, APIKey: "k", Model: "m"}).Complete(ctx, "", "hi", 10)
		return err
	}
	_, unset := New(Config{}).Complete(context.Background(), "", "hi", 10)
	if paused := status(http.StatusTooManyRequests); !IsPaused(paused) || Transient(paused) {
		t.Errorf("429: Transient(%v) = %v, want a pause that is not transient", paused, Transient(paused))
	}
	for _, c := range []struct {
		name string
		err  error
		says string // what the error must say, so a fake that broke earlier than meant fails the case
		want bool
	}{
		{"502", status(http.StatusBadGateway), "HTTP 502", true},
		{"500", status(http.StatusInternalServerError), "HTTP 500", true},
		{"timed out", slow(), "deadline exceeded", true},
		{"messages body cut short", ask("", shortBody), "ai: read response: unexpected EOF", true},
		{"chat stream reset", ask("chat", reset(chatEvent)), "ai: read stream:", true},
		{"responses stream reset", ask("responses", reset(responsesEvent)), "ai: read stream:", true},
		{"chat stream ended unfinished", ask("chat", unfinished), "stream ended without a completed reply", true},
		{"400", status(http.StatusBadRequest), "HTTP 400", false},
		{"404", status(http.StatusNotFound), "HTTP 404", false},
		{"refusal", ask("", refusal), ErrRefused.Error(), false},
		{"not configured", unset, "", false},
		{"nil", nil, "", false},
	} {
		if c.says != "" && (c.err == nil || !strings.Contains(c.err.Error(), c.says)) {
			t.Errorf("%s: error %v, want one saying %q", c.name, c.err, c.says)
		}
		if got := Transient(c.err); got != c.want {
			t.Errorf("%s: Transient(%v) = %v, want %v", c.name, c.err, got, c.want)
		}
	}
}

func TestBusyBackoffBoundedJitter(t *testing.T) {
	// Deterministic bounds check with injectable RNG.
	oldRand := busyJitterRand
	t.Cleanup(func() { busyJitterRand = oldRand })

	busyJitterRand = zeroInt64N
	if got := applyBusyJitter(5*time.Second, busyMost); got != 5*time.Second {
		t.Fatalf("min jitter = %v, want 5s", got)
	}
	busyJitterRand = func(n int64) int64 { return n - 1 }
	if got := applyBusyJitter(5*time.Second, busyMost); got != 6*time.Second {
		t.Fatalf("max jitter = %v, want 6s", got)
	}
	if got := applyBusyJitter(busyMost, busyMost); got != busyMost {
		t.Fatalf("capped jitter = %v, want %v", got, busyMost)
	}

	// End-to-end gate test with real production jitter enabled: always in [5s, 6s] and varies.
	clk := fakeClock(t)
	busyJitterRand = nil // restore real rand.Int64N for this test
	seen := map[time.Duration]bool{}
	for i := range 20 {
		u := newUpstream(t, answer(503, busyBody))
		c := u.client(fmt.Sprintf("k-%d", i))
		if err := call(c); !IsPaused(err) {
			t.Fatalf("round %d: err = %v, want paused", i, err)
		}
		p := Held(c.Config())
		if p == nil {
			t.Fatalf("round %d: not held", i)
		}
		d := p.Until.Sub(clk.t)
		if d < busyFirst || d > busyFirst+busyFirst/5 {
			t.Fatalf("round %d: busy pause %v outside [%v, %v]", i, d, busyFirst, busyFirst+busyFirst/5)
		}
		seen[d] = true
	}
	if len(seen) < 2 {
		t.Fatal("busy backoff jitter did not vary across runs")
	}

	// Retry-After on a busy 429 is never shortened and stays capped at afterMost.
	u := newUpstream(t, answer(429, `{"error":{"type":"rate_limit_error","message":"slow down"}}`, "Retry-After", "120"))
	c := u.client("k-after")
	if err := call(c); !IsPaused(err) {
		t.Fatalf("err = %v, want paused", err)
	}
	p := Held(c.Config())
	if p == nil {
		t.Fatal("not held")
	}
	if d := p.Until.Sub(clk.t); d < 2*time.Minute || d > 2*time.Minute+2*time.Minute/5 {
		t.Fatalf("busy Retry-After pause %v outside [2m, 2m24s]", d)
	}
}
