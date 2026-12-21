package hubclient

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/i18n"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReadBoundedExtremeLimits(t *testing.T) {
	const body = "response"
	for _, length := range []int64{-1, 0, int64(len(body))} {
		r := strings.NewReader(body)
		b, err := readBounded(r, length, -1)
		if err != ErrResponse || b != nil || r.Len() != len(body) {
			t.Fatalf("negative limit, length %d: body %q, err %v, unread %d", length, b, err, r.Len())
		}
		b, err = readBounded(r, length, math.MaxInt64)
		if err != nil || string(b) != body {
			t.Fatalf("maximum limit, length %d: body %q, err %v", length, b, err)
		}
	}
}

func TestReadBoundedUsesLengthAsHint(t *testing.T) {
	const content = "abcdef"
	for _, tc := range []struct {
		length, limit int64
		end           error
		want          string
		fail          bool
	}{
		{2, 8, io.EOF, content, false},
		{2, 4, io.EOF, "abcde", true},
		{6, 6, io.ErrUnexpectedEOF, content, true},
		{7, 8, io.EOF, content, true},
	} {
		r := io.MultiReader(strings.NewReader(content), iotest.ErrReader(tc.end))
		got, err := readBounded(r, tc.length, tc.limit)
		if string(got) != tc.want || errors.Is(err, ErrResponse) != tc.fail {
			t.Errorf("length=%d limit=%d end=%v returned %q, %v", tc.length, tc.limit, tc.end, got, err)
		}
	}
}

func TestHelloWithZeroTimeoutUsesCallerContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := r.Header.Get("Accept"); h != "" {
			t.Errorf("WebSocket hello sent Accept %q", h)
		}
		if conn, err := websocket.Accept(w, r, nil); err == nil {
			defer conn.CloseNow()
			_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"capabilities":["export"]}`))
		}
	}))
	defer srv.Close()
	base, err := BaseURL(srv.URL)
	if err != nil {
		t.Fatalf("BaseURL: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var hello struct{ Capabilities []string }
	if err := New(base, "test-token", i18n.En, 0).Hello(ctx, &hello); err != nil {
		t.Fatalf("Hello with zero client timeout failed: %v", err)
	}
	if len(hello.Capabilities) != 1 || hello.Capabilities[0] != "export" {
		t.Fatalf("Hello capabilities = %#v, want [export]", hello.Capabilities)
	}
}

func TestTruncatedResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "12")
		_, _ = io.WriteString(w, "{}")
	}))
	defer srv.Close()
	base, _ := BaseURL(srv.URL)
	c := New(base, "test", i18n.En, 0)
	if n, err := c.JSON(t.Context(), http.MethodGet, "/", nil, 64, &struct{}{}); n != 2 || !errors.Is(err, ErrResponse) {
		t.Fatalf("truncated GET returned (%d, %v)", n, err)
	}
	if status, _, err := c.PostOperation(t.Context(), "/", "op", []byte("{}"), 64); status != 0 || !errors.Is(err, ErrResponse) {
		t.Fatalf("truncated POST returned (%d, %v)", status, err)
	}
}

func TestOperationRequestWithCustomTransport(t *testing.T) {
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	base, _ := BaseURL("http://localhost/one")
	if a, b := New(base, "", i18n.En, 0), New(base, "", i18n.En, 0); a.http.Transport != b.http.Transport {
		t.Fatal("clients created separate default connection pools")
	}
	calls := 0
	http.DefaultTransport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(r.Body)
		_ = r.Body.Close()
		if err != nil || string(body) != "{}" || r.ContentLength != 2 || r.GetBody != nil ||
			r.Header.Get("X-Persona-Op-Id") != "op" || r.Header.Get("Content-Type") != "application/json" ||
			r.Header.Get("Accept") != "application/json" || r.URL.EscapedPath() != "/two%2Fparts/send" {
			t.Errorf("unexpected operation body %q, length %d, replayable %t, headers %v, path %s", body, r.ContentLength, r.GetBody != nil, r.Header, r.URL.EscapedPath())
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	c := New(base, "test", i18n.En, 0)
	base.Path, base.RawPath = "/two/parts/", "/two%2Fparts/"
	if _, _, err := c.PostOperation(t.Context(), "/send", "op", []byte("{}"), 64); err != nil || calls != 1 {
		t.Fatalf("POST calls %d, error %v", calls, err)
	}
}

func TestTokenStopsAtFileLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("opening a pipe by its /dev/fd name requires Unix")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	done := make(chan error, 1)
	path := fmt.Sprintf("/dev/fd/%d", r.Fd())
	go func() { _, err := Token(path, ""); done <- err }()
	if _, err := io.WriteString(w, strings.Repeat("x", 4097)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || err.Error() != "invalid token" {
			t.Fatalf("oversized token returned %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("oversized token waited for the writer to close")
	}
}

func TestHelloPreservesStructuredHTTPErrorAndClosesBody(t *testing.T) {
	base, _ := BaseURL("http://127.0.0.1:18660")
	const secret = "super-secret-hub-token"
	client := New(base, secret, i18n.En, 5*time.Second)
	body := &countingReadCloser{r: strings.NewReader(`{"code":"node_outdated","error":"hub requires update (` + secret + `)"}`)}
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadRequest, Status: "400 Bad Request",
			Header: http.Header{"Content-Type": {"application/json"}}, Body: body, Request: r}, nil
	})
	var httpErr *HTTPError
	if err := client.Hello(context.Background(), &struct{}{}); !errors.As(err, &httpErr) {
		t.Fatalf("Hello error = %v, want *HTTPError", err)
	}
	if body.closes.Load() != 1 || httpErr.Status != http.StatusBadRequest || httpErr.Code != "node_outdated" || !httpErr.Named ||
		!strings.Contains(httpErr.Detail, "hub requires update") || strings.Contains(httpErr.Detail, secret) {
		t.Fatalf("unexpected HTTPError=%+v closes=%d", httpErr, body.closes.Load())
	}
}

func BenchmarkExchangeKnownLength(b *testing.B) {
	base, _ := BaseURL("http://127.0.0.1:18660/hub")
	const payload = `{"ok":true,"items":["alpha","beta","gamma","delta"]}`
	client := New(base, "bench-token", i18n.En, 5*time.Second, "contracts_v1")
	client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(payload)), ContentLength: int64(len(payload)), Request: r}, nil
	})
	var out struct{ OK bool }
	b.ReportAllocs()
	for b.Loop() {
		if _, err := client.JSON(context.Background(), http.MethodGet, "/api/v1/sessions", nil, 64<<10, &out); err != nil || !out.OK {
			b.Fatalf("JSON failed: %v", err)
		}
	}
}

func TestCLIAdmissionHTTPAndHello(t *testing.T) {
	for _, tc := range []struct {
		name, hello, code string
	}{
		{"compatible", `{"type":"hello","protocol":1,"min_client_protocol":2,"features":["ready"]}`, ""},
		{"future protocol", `{"type":"hello","protocol":1,"min_client_protocol":3}`, "app_too_old"},
		// The CLI has no native build number and is exempt from the single
		// cross-platform min_app_build floor, even when the hub advertises one.
		{"build floor ignored by CLI", `{"type":"hello","protocol":1,"min_app_build":999999999999}`, ""},
		{"older hub", `{"type":"hello","protocol":0}`, "hub_too_old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Persona-Client") != "cli/dev" || r.Header.Get("X-Persona-Client-Protocol") != "2" ||
					r.Header.Get("X-Persona-Min-Hub-Protocol") != "1" {
					t.Errorf("missing CLI declaration on %s", r.URL.Path)
				}
				if r.URL.Path != "/api/v1/ws" {
					io.WriteString(w, "{}")
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.CloseNow()
				_ = conn.Write(r.Context(), websocket.MessageText, []byte(tc.hello))
				if tc.code == "" {
					_, _, _ = conn.Read(r.Context()) // A live Hub sends no second frame.
					return
				}
				_ = conn.Write(r.Context(), websocket.MessageText, []byte(fmt.Sprintf(`{"type":"error","code":%q,"error":"incompatible"}`, tc.code)))
				_ = conn.Close(websocket.StatusPolicyViolation, tc.code)
			}))
			defer srv.Close()
			base, _ := BaseURL(srv.URL)
			c := New(base, "test", i18n.En, 3*time.Second).WithManager("fixture")
			if _, err := c.JSON(t.Context(), http.MethodGet, "/api/v1/machines", nil, 64, &struct{}{}); err != nil {
				t.Fatal(err)
			}
			var hello struct{ Type string }
			err := c.Hello(t.Context(), &hello)
			if tc.code == "" {
				if err != nil || hello.Type != "hello" {
					t.Fatalf("compatible hello: %+v %v", hello, err)
				}
				return
			}
			var refusal *HTTPError
			if !errors.As(err, &refusal) || refusal.Code != tc.code || hello.Type != "" {
				t.Fatalf("rejected hello was exposed: %+v, error %v", hello, err)
			}
		})
	}
}
