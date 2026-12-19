package shareproxy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/shareproof"
)

type statusRecorder struct {
	*httptest.ResponseRecorder
	statuses []int
	interim  []http.Header
}

func (w *statusRecorder) WriteHeader(status int) {
	w.statuses = append(w.statuses, status)
	if status >= 200 {
		w.ResponseRecorder.WriteHeader(status)
	} else {
		w.interim = append(w.interim, w.Header().Clone())
	}
}

func TestShareHistory(t *testing.T) {
	t.Run("SHAREPROXY-HEADERS", func(t *testing.T) { // e2a31986fed2, 6c6ea17410ca; R19
		rng := rand.New(rand.NewPCG(0x9e8dc29a92bae03a, 1))
		h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Informational-Only", strings.Repeat("x", 9<<10))
			w.Header().Set("Link", "</share-assets/viewer.css>; rel=preload")
			for range len(r.URL.Query().Get("hints")) {
				w.WriteHeader(http.StatusEarlyHints)
			}
			w.Header().Del("X-Informational-Only")
			w.Header().Del("Link")
			w.Header().Set("X-Final-Only", strings.Repeat("y", 9<<10))
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Retry-After", "3")
			if k := r.URL.Query().Get("field"); k != "" {
				values := []string{"", "fixture"}
				if k == "Content-Type" {
					values = []string{"text/plain", "application/octet-stream"}
				}
				if r.URL.Query().Has("reverse") {
					slices.Reverse(values)
				}
				w.Header()[k] = values
			}
			io.WriteString(w, "final-body")
		}))
		fields := []string{"", "Set-Cookie", "Location", "Www-Authenticate", "Content-Encoding", "Content-Type"}
		for i := 0; i < 48; i++ {
			k := fields[i%len(fields)]
			hints := rng.IntN(4)
			q := "hints=" + strings.Repeat("x", hints) + "&field=" + k
			if (i/len(fields))%2 == 0 {
				q += "&reverse"
			}
			req := httptest.NewRequest("GET", "/share/"+testToken+"?"+q, nil)
			req.Host = "share.example.test:18081"
			w := &statusRecorder{ResponseRecorder: httptest.NewRecorder()}
			h.ServeHTTP(w, req)
			want := http.StatusOK
			if k != "" {
				want = http.StatusBadGateway
			}
			for _, h := range w.interim {
				if h.Get("Link") != "</share-assets/viewer.css>; rel=preload" || h.Get("X-Informational-Only") != "" {
					t.Fatal("unexpected interim headers", h)
				}
			}
			wantStatuses := append(slices.Repeat([]int{http.StatusEarlyHints}, hints), want)
			if !slices.Equal(w.statuses, wantStatuses) || w.Header().Get("Link") != "" || w.Header().Get("X-Final-Only") != "" || strings.Contains(w.Body.String(), "final-body") != (k == "") {
				t.Fatalf("field %q: statuses %v body %q", k, w.statuses, w.Body.String())
			}
			values := 1
			if want == http.StatusOK && hints == 0 {
				values = 2
			}
			for key := range safetyHeaders {
				if len(w.Header().Values(key)) != values {
					t.Fatalf("%s count = %d, want %d", key, len(w.Header().Values(key)), values)
				}
			}
			assertHeaders(t, w.Header())
		}
	})
	t.Run("SHAREPROXY-INGRESS", func(t *testing.T) { // 500ffe52cea1
		rng := rand.New(rand.NewPCG(0x4423b228b5f587e9, 1))
		for round := 0; round < 4; round++ {
			beforeLoss := 1 + rng.IntN(4)
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if shareproof.Scope(r) {
					ip, ok := shareproof.Verify(testIngressKey, r, time.Now())
					if !ok || ip.String() != "192.0.2.14" {
						t.Error("incorrect socket peer in proof")
					}
					if int(calls.Add(1)) <= beforeLoss {
						w.Header().Set(shareproof.Acknowledgement, shareproof.Accepted)
					}
				}
				w.Header().Set("Content-Type", "text/plain")
				io.WriteString(w, "ok")
			}))
			h, tr, err := handlerWithTransport(Config{Listen: ":18081", Upstream: s.URL, PublicOrigin: testOrigin, IngressKey: testIngressKey})
			if err != nil {
				s.Close()
				t.Fatal(err)
			}
			for i := 0; i < beforeLoss+4; i++ {
				for _, kind := range rng.Perm(3) {
					path := shareproof.APIPrefix + testToken
					if kind == 2 {
						path = "/share/" + testToken
					}
					req := httptest.NewRequest("GET", path, nil)
					req.Host = "share.example.test:18081"
					req.RemoteAddr = "192.0.2.14:7"
					want := 200
					switch {
					case kind == 1:
						req.RemoteAddr = "invalid"
						want = 404
					case kind == 0 && i >= beforeLoss:
						want = 502
					}
					w := httptest.NewRecorder()
					h.ServeHTTP(w, req)
					if w.Code != want {
						t.Errorf("step %d kind %d: %d, want %d", i, kind, w.Code, want)
					}
				}
			}
			tr.CloseIdleConnections()
			s.Close()
			if int(calls.Load()) != beforeLoss+1 {
				t.Fatal("latched route reached upstream", calls.Load())
			}
		}
	})
	t.Run("SHAREPROXY-PORTS", func(t *testing.T) { // e2a31986fed2
		rng := rand.New(rand.NewPCG(0x3383615a6c5cca63, 1))
		for i := 0; i < 100; i++ {
			port := 1024 + rng.IntN(63000)
			front, back := strconv.Itoa(port), strconv.Itoa(port+1)
			switch i % 5 {
			case 0:
				back = front
			case 1:
				front = "0" + front
			case 2:
				back = "65536"
			case 3:
				front = "80"
			}
			a, b := "127.0.0.1", "[::1]"
			if rng.IntN(2) == 0 {
				a, b = b, a
			}
			_, _, err := validate(Config{Listen: a + ":" + front, Upstream: "http://" + b + ":" + back, PublicOrigin: "http://share.example.test:" + front, IngressKey: testIngressKey})
			if (err == nil) != (i%5 == 4) {
				t.Fatalf("ports %s and %s: %v", front, back, err)
			}
		}
	})
	t.Run("SHAREPROXY-SHUTDOWN", func(t *testing.T) { // b060dfde19fb
		synctest.Test(t, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(0x645cc5dbeb6ef7c2, 1))
			for i := 0; i < 12; i++ {
				payload := strings.Repeat("complete", 1+rng.IntN(80))
				entered, release := make(chan struct{}), make(chan struct{})
				server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					close(entered)
					select {
					case <-release:
						io.WriteString(w, payload)
					case <-r.Context().Done():
					}
				})}
				l := &pipeListener{conns: make(chan net.Conn, 1), closed: make(chan struct{})}
				a, b := net.Pipe()
				l.conns <- b
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- serveListener(ctx, server, l, time.Second) }()
				replied := make(chan string, 1)
				go func() {
					defer a.Close()
					req, _ := http.NewRequest("GET", "http://example.test/share", nil)
					req.Close = true
					if err := req.Write(a); err != nil {
						replied <- ""
						return
					}
					res, err := http.ReadResponse(bufio.NewReader(a), req)
					if err != nil {
						replied <- ""
						return
					}
					body, err := io.ReadAll(res.Body)
					res.Body.Close()
					if err != nil {
						replied <- ""
						return
					}
					replied <- string(body)
				}()
				<-entered
				cancel()
				<-l.closed
				synctest.Wait()
				select {
				case <-done:
					t.Fatal("returned with an active response")
				default:
				}
				force := i%3 == 0
				if !force {
					close(release)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if got := <-replied; (!force && got != payload) || (force && got != "") {
					t.Fatalf("force=%t: response length %d", force, len(got))
				}
				if force {
					close(release)
				}
			}
		})
	})
}

type pipeListener struct {
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func TestShareConnectionOptions(t *testing.T) {
	var calls atomic.Int32
	h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		switch r.URL.RawQuery {
		case "upgrade":
			w.Header().Set("Connection", "Upgrade, "+shareproof.Acknowledgement)
			w.Header().Set("Upgrade", "fixture")
			w.WriteHeader(http.StatusSwitchingProtocols)
		case "type":
			w.Header().Set("Connection", "\u00a0Content-Type")
		case "encoding":
			w.Header().Set("Connection", "\u00a0Content-Encoding")
			w.Header().Set("Content-Encoding", "fixture")
		}
	}))
	for i, tc := range []struct {
		query  string
		status int
	}{
		{"upgrade", 502}, {"healthy", 200}, {"encoding", 502}, {"type", 200},
	} {
		w := request(h, "GET", shareproof.APIPrefix+testToken+"?"+tc.query, "share.example.test:18081")
		if w.Code != tc.status || calls.Load() != int32(i+1) {
			t.Fatalf("%s: status %d, upstream calls %d", tc.query, w.Code, calls.Load())
		}
	}
}

func TestShareSignedQueryAndMiddlewareHeaders(t *testing.T) {
	h := testProxy(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, r.RequestURI)
	}))
	path := shareproof.APIPrefix + testToken
	for _, tc := range []struct{ debug, query, want string }{
		{"", "b=2&a=1", "?b=2&a=1"},
		{"", "b=%61&a=1", "?b=%61&a=1"},
		{"", "b=%zz&a=1", "?a=1"},
		{"urlmaxqueryparams=3", "b=2&a=1", "?a=1&b=2"},
		{"urlmaxqueryparams=3", "c=3&b=2&a=1", ""},
		{"urlmaxqueryparams=1,urlmaxqueryparams=", "b=2&a=1", "?b=2&a=1"},
		{"urlmaxqueryparams=0", "b=2&a=1", "?a=1&b=2"},
	} {
		t.Setenv("GODEBUG", tc.debug)
		req := httptest.NewRequest("GET", path+"?"+tc.query, nil)
		req.Host = "share.example.test:18081"
		w := httptest.NewRecorder()
		w.Header().Set("Retry-After", "9")
		h.ServeHTTP(w, req)
		if w.Code != 429 || w.Body.String() != path+tc.want || !slices.Equal(w.Header().Values("Retry-After"), []string{"9", "3"}) {
			t.Fatalf("%s: %d, URI %q, headers %v", tc.debug, w.Code, w.Body, w.Header())
		}
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestStagingValidatesEOFAndSize(t *testing.T) {
	bad := errors.New("short response")
	for _, n := range []int{0, 1, 1024, 32 << 10, maxResponse, maxResponse + 1} {
		p := bytes.Repeat([]byte("z"), n)
		for _, hint := range []int64{-1, 0, 1, int64(min(n, maxResponse))} {
			for _, cut := range []bool{false, true} {
				var src io.Reader = bytes.NewReader(p)
				if cut {
					src = io.MultiReader(src, iotest.ErrReader(bad))
				}
				r := http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}}, Body: io.NopCloser(src), ContentLength: hint}
				b, err := boundedResponse(&r)
				if err != nil {
					if !cut && n <= maxResponse {
						t.Fatal("rejected complete body", n, hint)
					}
					continue
				}
				if cut || n > maxResponse || !bytes.Equal(b.Bytes(), p) {
					t.Fatal("published unchecked bytes", n, hint, cut)
				}
				releaseBody(b)
			}
		}
	}
}
