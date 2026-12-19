package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"hash/maphash"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/apns"
	"github.com/nwverse/persona/server/internal/compat"
)

func historyRand(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, 0x4e45542d41554431))
}

func historyServer(t *testing.T, sender Sender) *Server {
	t.Helper()
	s, err := New(Config{Topics: []string{topic}}, sender, make([]byte, 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRelayHistory(t *testing.T) {
	base := time.Unix(10000, 0)
	t.Run("RELAY-APNS-STATUS", func(t *testing.T) { // #5447
		rng := historyRand(0x16a27ab775d9fda2)
		f := &fakeAPNs{}
		s := historyServer(t, f)
		h := s.Handler()
		tok := s.seal(grant{Token: devTok, Env: "sandbox", Topic: topic})
		cases := []struct {
			upstream int
			reason   string
			want     int
		}{
			{403, "ProviderError", 422}, {500, "ProviderError", 502}, {429, "Busy", 502}, {410, "Gone", 410},
			{400, "BadDeviceToken", 410}, {400, "Unregistered", 410}, {413, "Large", 422}, {200, "", 200},
		}
		now := base
		s.now = func() time.Time { return now }
		for trial := range 128 {
			n := rng.IntN(len(cases))
			if trial < len(cases) {
				n = trial
			}
			c := cases[n]
			f.resp = apns.Result{Status: c.upstream, Reason: c.reason}
			code, _ := call(h, "/relay/v1/push", tok, PushRequest{Type: "alert", Sealed: sealed})
			if code != c.want || len(f.got) != trial+1 {
				t.Fatalf("trial %d upstream %+v: relay %d calls %d", trial, c, code, len(f.got))
			}
			now = now.Add(time.Minute)
		}
	})
	t.Run("RELAY-AUTH", func(t *testing.T) { // #20126
		rng := historyRand(0xca83f505cac2a4ce)
		f := &fakeAPNs{}
		s := historyServer(t, f)
		h := s.Handler()
		tok := s.seal(grant{Token: devTok, Env: "sandbox", Topic: topic})
		p, _ := json.Marshal(PushRequest{Type: "background", Sealed: sealed})
		now := base
		s.now = func() time.Time { return now }
		for trial := range 128 {
			kind := rng.IntN(7)
			if trial < 7 {
				kind = trial
			}
			headers := [][]string{{"Basic " + tok}, {"Bearer " + tok}, {"bEaReR  " + tok + " "}, {}, {"Bearer " + tok, "Bearer " + tok}, {"Bearer "}, {"Bearer " + tok + ", other"}}[kind]
			req := httptest.NewRequest("POST", "/relay/v1/push", bytes.NewReader(p))
			for _, v := range headers {
				req.Header.Add("Authorization", v)
			}
			before := len(f.got)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			want, calls := 401, 0
			if kind == 1 || kind == 2 {
				want, calls = 200, 1
			}
			if w.Code != want || len(f.got)-before != calls {
				t.Fatalf("trial %d class %d: code %d sender delta %d", trial, kind, w.Code, len(f.got)-before)
			}
			now = now.Add(time.Minute)
		}
	})
	t.Run("RELAY-BODY", func(t *testing.T) { // #20126
		rng := historyRand(0x3babbb5aa778ac02)
		f := &fakeAPNs{}
		s := historyServer(t, f)
		h := s.Handler()
		tok := s.seal(grant{Token: devTok, Env: "sandbox", Topic: topic})
		registerBody := `{"apns_token":"` + devTok + `","env":"sandbox","topic":"` + topic + `"}`
		p, _ := json.Marshal(PushRequest{Type: "alert", Sealed: sealed})
		now := base
		s.now = func() time.Time { return now }
		for trial := range 128 {
			path, body := "/relay/v1/register", registerBody
			push := trial%2 == 1
			if push {
				path, body = "/relay/v1/push", string(p)
			}
			variant := rng.IntN(6)
			if trial < 12 {
				variant = trial / 2
			}
			want := 200
			switch variant {
			case 0:
				body += " {}"
				want = 400
			case 1:
				body += strings.Repeat(" ", maxBody-len(body))
			case 2:
				body += strings.Repeat(" ", maxBody+1-len(body))
				want = 413
			case 3:
				body += "\n" + strings.Repeat(" ", rng.IntN(17))
			case 4:
				body = body[:len(body)-1]
				want = 400
			case 5:
				body += strings.Repeat(" ", maxBody-1-len(body))
			}
			r := httptest.NewRequest("POST", path, strings.NewReader(body))
			if push {
				r.Header.Set("Authorization", "Bearer "+tok)
			}
			if trial%3 == 0 {
				r.ContentLength = -1
			}
			before := len(f.got)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var out map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			if w.Code != want || (len(f.got) != before) != (push && want == 200) || (out["grant"] != nil) != (!push && want == 200) {
				t.Fatalf("trial %d path %s size %d variant %d: code %d want %d", trial, path, len(body), variant, w.Code, want)
			}
			now = now.Add(time.Minute)
		}
	})
	t.Run("RELAY-CONFIG-TOPIC", func(t *testing.T) { // #5300
		rng := historyRand(0xe98f2c01fb949f82)
		for trial := range 128 {
			topics := make([]string, rng.IntN(6))
			valid := len(topics) > 0
			for i := range topics {
				topics[i] = "example.app" + strconv.Itoa(rng.IntN(3))
				if rng.IntN(4) == 0 {
					topics[i] = strings.Repeat(" \t", rng.IntN(4))
					valid = false
				}
			}
			if trial == 0 {
				topics = []string{topic, " \t "}
				valid = false
			}
			s, err := New(Config{Topics: topics}, nil, make([]byte, 32), nil)
			if (s != nil) != valid || (err == nil) != valid {
				t.Fatalf("trial %d topics %q valid %t: %v", trial, topics, valid, err)
			}
			if valid {
				for _, v := range topics {
					if !s.served(v) || !s.served(v+".voip") {
						t.Fatalf("missing topic %q", v)
					}
				}
			}
		}
	})
	t.Run("RELAY-LIMITER-CAP", func(t *testing.T) { // #17571, #2851; R11
		rng := historyRand(0x369e6434f7dae742)
		for trial := range 128 {
			l := newLimiter(60, 2)
			l.maxKeys = 1 + rng.IntN(6)
			now := base
			for i := range l.maxKeys {
				if !l.allowAt(strconv.Itoa(i), now) {
					t.Fatal("new key below cap")
				}
			}
			if l.allowAt("next", now) || l.allowAt("next", now) {
				t.Fatal("new key at full capacity")
			}
			// Every incumbent touches its bucket just before the admission boundary.
			now = now.Add(l.refill - time.Nanosecond)
			for i := range l.maxKeys {
				l.allowAt(strconv.Itoa(i), now)
			}
			if l.allowAt("next", now) || l.allowAt("next", now.Add(time.Nanosecond)) {
				t.Fatalf("trial %d: active incumbent evicted", trial)
			}
			for i := range l.maxKeys {
				if !l.allowAt(strconv.Itoa(i), now.Add(time.Nanosecond)) {
					t.Fatalf("incumbent %d lost its remaining quota", i)
				}
			}
			// An unbounded reference bucket for each identity gives a strict upper
			// bound on its spending, even if the bounded table evicts that identity.
			l = newLimiter(60, 2)
			l.maxKeys = 1 + rng.IntN(6)
			type balance struct {
				at    time.Time
				units int64
			}
			model := map[string]balance{}
			for step := range 32 {
				now = now.Add(time.Duration(rng.IntN(6)) * 250 * time.Millisecond)
				key := strconv.Itoa(rng.IntN(l.maxKeys + 3))
				v, ok := model[key]
				if !ok {
					v = balance{now, int64(2 * time.Second)}
				}
				v.units = min(int64(2*time.Second), v.units+int64(now.Sub(v.at)))
				v.at = now
				if l.allowAt(key, now) {
					v.units -= int64(time.Second)
				}
				model[key] = v
				if v.units < 0 || len(l.buckets) > l.maxKeys {
					t.Fatalf("trial %d step %d key %s: balance %d tracked %d", trial, step, key, v.units, len(l.buckets))
				}
			}
		}
	})
	t.Run("RELAY-LIMITER-CLOCK", func(t *testing.T) { // #17571
		rng := historyRand(0x564262e57cf10f29)
		for trial := range 128 {
			burst := 1 + rng.IntN(4)
			l := newLimiter(60, float64(burst))
			now := base
			credit := int64(burst) * int64(time.Second)
			for step := range 24 {
				delta := time.Duration(rng.IntN(9)-4) * 250 * time.Millisecond
				if step < 3 {
					delta = []time.Duration{0, -time.Hour, time.Second}[step]
				}
				now = now.Add(delta)
				credit = min(int64(burst)*int64(time.Second), credit+int64(max(0, delta)))
				want := credit >= int64(time.Second)
				if want {
					credit -= int64(time.Second)
				}
				if got := l.allowAt("device", now); got != want {
					t.Fatalf("trial %d step %d delta %v: got %t want %t", trial, step, delta, got, want)
				}
			}
		}
	})
	t.Run("RELAY-ORIGIN-KEY", func(t *testing.T) { // #20126; R12
		rng := historyRand(0x00c4e16629a299ad)
		s := historyServer(t, nil)
		for trial := range 128 {
			octet := byte(1 + rng.IntN(250))
			peer := netip.AddrFrom4([4]byte{192, 0, 2, octet})
			forward := netip.AddrFrom4([4]byte{198, 51, 100, octet})
			ip := forward.String()
			first := []string{" ", " " + ip + " ", "::ffff:" + ip, "invalid", "fe80::1%scope", strings.Repeat("a", 5000)}[trial%6]
			req := httptest.NewRequest("POST", "/relay/v1/register", nil)
			req.RemoteAddr = netip.AddrPortFrom(peer, 12345).String()
			req.Header.Set("X-Forwarded-For", first+", "+ip)
			for _, trust := range []bool{false, true} {
				s.proxySecret = ""
				want := peer
				if trust {
					s.proxySecret = "unit-test"
					if trial%6 == 1 || trial%6 == 2 {
						want = forward
					}
				}
				if got := s.clientIP(req); got != want {
					t.Fatalf("trial %d trusted %t: got %s want %s", trial, trust, got, want)
				}
				s.register(httptest.NewRecorder(), req)
			}
		}
		for k := range s.regLimit.buckets {
			if len(k) != 16 {
				t.Fatalf("retained registration key width %d", len(k))
			}
		}
	})
	t.Run("RELAY-PROVIDER", func(t *testing.T) { // #17571
		rng := historyRand(0x6b67c432df04c314)
		for trial := range 128 {
			f := &fakeAPNs{}
			var sender Sender
			has := rng.IntN(2) == 1
			if trial == 0 {
				has = false
			}
			if has {
				sender = f
			}
			s := historyServer(t, sender)
			h := s.Handler()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/relay/v1/health", nil))
			var health struct {
				APNs bool `json:"apns"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || w.Code != 200 || health.APNs != has {
				t.Fatalf("provider health %d %+v %v", w.Code, health, err)
			}
			typ, topicName := "alert", topic
			if rng.IntN(2) == 1 {
				typ, topicName = "voip", topic+".voip"
			}
			token := s.seal(grant{Token: devTok, Env: "sandbox", Topic: topicName})
			code, _ := call(h, "/relay/v1/push", token, PushRequest{Type: typ, Sealed: sealed})
			if has && (code != 200 || len(f.got) != 1) || !has && (code != 503 || len(f.got)+len(s.pushLimit.buckets)+len(s.voipLimit.buckets) != 0) {
				t.Fatalf("trial %d provider %t got %d", trial, has, code)
			}
		}
	})
	t.Run("RELAY-SECRET-PUBLISH", func(t *testing.T) { // a75825d6e (#20126), 5fad43335
		rng := historyRand(0x5086a4d5b75259b4)
		dir := t.TempDir()
		for trial := range 16 {
			p := filepath.Join(dir, "key"+strconv.Itoa(trial))
			staged := p + ".candidate"
			candidate := make([]byte, 32)
			for i := range candidate {
				candidate[i] = byte(rng.Uint32())
			}
			if err := os.WriteFile(staged, candidate, 0600); err != nil {
				t.Fatal(err)
			}
			// Publish a fully staged candidate before, after, or concurrently
			// with the real first-start path. The kernel identifies the winner.
			publish := make(chan struct{})
			published := make(chan error, 1)
			go func() { <-publish; published <- os.Link(staged, p) }()
			order := trial % 3
			var linkErr error
			if order != 1 {
				close(publish)
			}
			if order == 0 {
				linkErr = <-published
			}
			loaded, err := loadSecret(p)
			if order == 1 {
				close(publish)
			}
			if order != 0 {
				linkErr = <-published
			}
			if err != nil || (linkErr != nil && !errors.Is(linkErr, os.ErrExist)) ||
				(linkErr == nil) != bytes.Equal(loaded, candidate) {
				t.Fatalf("trial %d publication order %d: load %v, link %v", trial, order, err, linkErr)
			}
			disk, err := os.ReadFile(p)
			if err != nil || len(disk) != 32 || !bytes.Equal(disk, loaded) {
				t.Fatalf("trial %d disk differs from first read: %v", trial, err)
			}
			for range 8 {
				again, err := loadSecret(p)
				if err != nil || !bytes.Equal(again, disk) {
					t.Fatalf("trial %d changed after publication: %v", trial, err)
				}
			}
			if err := os.WriteFile(p, candidate[:rng.IntN(32)], 0600); err != nil {
				t.Fatal(err)
			}
			if b, err := loadSecret(p); err == nil || b != nil {
				t.Fatal("incomplete preexisting key accepted")
			}
		}
	})
	t.Run("RELAY-SHUTDOWN", func(t *testing.T) { // #5300, 121842388
		synctest.Test(t, func(t *testing.T) {
			rng := historyRand(0x3514669c1c4602dd)
			for trial := range 128 {
				ln := &historyListener{make(chan net.Conn, 1), make(chan struct{}), sync.Once{}}
				ctx, cancel := context.WithCancel(context.Background())
				entered, release, stopping := make(chan struct{}), make(chan struct{}), make(chan struct{})
				hs := newHTTPServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(entered)
					select {
					case <-release:
						w.WriteHeader(http.StatusNoContent)
					case <-r.Context().Done():
					}
				}))
				hs.RegisterOnShutdown(func() { close(stopping) })
				done := make(chan error, 1)
				go func() { done <- serve(ctx, ln, hs) }()
				server, client := net.Pipe()
				ln.incoming <- server
				reply := make(chan int, 1)
				go func() {
					defer client.Close()
					if _, err := io.WriteString(client, "GET / HTTP/1.1\r\nHost: example.test\r\nConnection: close\r\n\r\n"); err != nil {
						reply <- 0
						return
					}
					res, err := http.ReadResponse(bufio.NewReader(client), nil)
					if err != nil {
						reply <- 0
						return
					}
					res.Body.Close()
					reply <- res.StatusCode
				}()
				<-entered
				cancel()
				<-stopping
				synctest.Wait()
				select {
				case err := <-done:
					t.Fatalf("trial %d returned before drain: %v", trial, err)
				default:
				}
				if trial%3 == 0 {
					if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("trial %d grace: %v", trial, err)
					}
					if code := <-reply; code != 0 {
						t.Fatalf("silent reply %d", code)
					}
				} else {
					<-time.After(time.Duration(1+rng.IntN(100)) * time.Millisecond)
					close(release)
					if code := <-reply; code != http.StatusNoContent {
						t.Fatalf("trial %d reply %d", trial, code)
					}
					if err := <-done; err != nil {
						t.Fatalf("trial %d drain: %v", trial, err)
					}
				}
			}
		})
	})
}

// A net.Pipe listener keeps the HTTP shutdown and its grace timer in one synctest clock.
type historyListener struct {
	incoming chan net.Conn
	closed   chan struct{}
	once     sync.Once
}

func (l *historyListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.incoming:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *historyListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *historyListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestSealedEnvelopePreservesBase64Whitespace(t *testing.T) {
	s := historyServer(t, &fakeAPNs{})
	for _, kind := range []string{"alert", "background", "voip"} {
		v := sealed[:4] + "\r\n" + sealed[4:]
		dest := topic
		if kind == "voip" {
			dest += ".voip"
		}
		out, _, msg := s.envelope(grant{Topic: dest}, PushRequest{Type: kind, Sealed: v})
		var data struct {
			Sealed string `json:"e"`
		}
		if err := json.Unmarshal(out.Body, &data); msg != "" || err != nil || data.Sealed != v {
			t.Fatalf("%s: %s, JSON %v, payload preserved %t", kind, msg, err, data.Sealed == v)
		}
	}
}

func TestGrantAssociatedDataCompatibility(t *testing.T) {
	s := historyServer(t, nil)
	want := grant{Token: devTok, Env: "sandbox", Topic: topic, At: 170}
	body, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	for i, aad := range []string{compat.GrantAAD, "persona relay grant v1"} {
		nonce := make([]byte, s.aead.NonceSize())
		nonce[0] = byte(i + 1)
		wire := s.aead.Seal(nonce, nonce, body, []byte(aad))
		got, err := s.open(base64.RawURLEncoding.EncodeToString(wire))
		if err != nil || got != want {
			t.Fatalf("grant format %d: %v", i, err)
		}
	}
	wire, err := base64.RawURLEncoding.DecodeString(s.seal(want))
	if err != nil {
		t.Fatal(err)
	}
	n := s.aead.NonceSize()
	plain, err := s.aead.Open(nil, wire[:n], wire[n:], []byte(compat.GrantAAD))
	if err != nil || !bytes.Equal(plain, body) {
		t.Fatalf("old relay could not open the issued grant: %v", err)
	}
}

// RELAY-LIMITER-CAP (#17571, #2851). Counts only rule out misses. Colliding
// keys and a saturated counter have exactly the same quotas as unindexed keys.
func TestLimiterCountIndexPreservesExactQuotas(t *testing.T) {
	rng := historyRand(0x369e6434f7dae742)
	for _, slots := range []int{1, 32} {
		plain, indexed := newLimiter(60, 2), newLimiter(60, 2)
		plain.maxKeys, indexed.maxKeys = 300, 300
		indexed.keyCounts = make([]byte, slots)
		indexed.seed = maphash.MakeSeed()
		at := time.Unix(1000, 0)
		for step := range 2500 {
			k := strconv.Itoa(step)
			if step >= 300 {
				at = at.Add(time.Duration(rng.IntN(6)) * 250 * time.Millisecond)
				k = strconv.Itoa(rng.IntN(400))
			}
			if got, want := indexed.allowAt(k, at), plain.allowAt(k, at); got != want || len(indexed.buckets) != len(plain.buckets) {
				t.Fatalf("slots %d step %d key %s: got %t want %t", slots, step, k, got, want)
			}
		}
		for key := range indexed.buckets {
			if *indexed.countFor(key) == 0 {
				t.Fatalf("tracked key %s absent in count index", key)
			}
		}
	}
	// The production index includes the keys inserted before it was built.
	l := newLimiter(60, 1)
	now := time.Unix(2000, 0)
	for i := range countIndexThreshold {
		l.allowAt(strconv.Itoa(i), now)
	}
	for i := range countIndexThreshold {
		if l.allowAt(strconv.Itoa(i), now) {
			t.Fatalf("index construction reset quota %d", i)
		}
	}
}
