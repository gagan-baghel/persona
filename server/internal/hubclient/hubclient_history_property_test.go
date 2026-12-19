package hubclient

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/i18n"
)

const historyPCGStream uint64 = 0x4e45542d41554431

type countingReadCloser struct {
	r      io.Reader
	closes atomic.Int32
	reads  atomic.Int64
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.reads.Add(int64(n))
	return n, err
}

func (c *countingReadCloser) Close() error {
	c.closes.Add(1)
	return nil
}

type failingReader struct {
	prefix []byte
	sent   bool
}

func (f *failingReader) Read(p []byte) (int, error) {
	if !f.sent && len(f.prefix) > 0 {
		f.sent = true
		n := copy(p, f.prefix)
		return n, nil
	}
	return 0, errors.New("synthetic body read failure")
}

type httpErrorStep struct {
	status       int
	bodyKind     string // "structured", "message_only", "empty", "plain", "oversized", "read_err"
	code         string
	reason       string
	injectSecret bool
	injectCtrl   bool
	viaJSONCall  bool
}

func evalHTTPErrorStep(c *Client, secret string, st httpErrorStep, mutateNoClose, mutateIgnoreBody bool) error {
	var rawBody []byte
	msg := st.reason
	if st.injectSecret {
		msg += " token=" + secret
	}
	if st.injectCtrl {
		msg += "\x1b[31m"
	}
	switch st.bodyKind {
	case "structured":
		b, _ := json.Marshal(map[string]string{"code": st.code, "error": msg})
		rawBody = b
	case "message_only":
		b, _ := json.Marshal(map[string]string{"error": "请求被拒绝", "detail": msg})
		rawBody = b
	case "empty":
		rawBody = nil
	case "plain":
		rawBody = []byte("plain gateway failure")
	case "oversized":
		rawBody = bytes.Repeat([]byte("x"), (64<<10)+4096)
	}

	var reader io.Reader = bytes.NewReader(rawBody)
	contentLen := int64(len(rawBody))
	if st.bodyKind == "read_err" {
		reader = &failingReader{prefix: []byte(`{"code":"`)}
		contentLen = -1
	}
	body := &countingReadCloser{r: reader}
	statusText := fmt.Sprintf("%d %s", st.status, http.StatusText(st.status))

	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode:    st.status,
			Status:        statusText,
			Header:        http.Header{"Content-Type": {"application/json"}},
			Body:          body,
			ContentLength: contentLen,
			Request:       r,
		}, nil
	})

	var callErr error
	var bytesRead int64
	if mutateNoClose || mutateIgnoreBody {
		// Mutation control simulating historical bug: skipping body close or ignoring structured body.
		resp, err := c.http.Do(&http.Request{Method: http.MethodGet, URL: c.base})
		if err != nil {
			return err
		}
		if !mutateNoClose {
			_ = resp.Body.Close()
		}
		if mutateIgnoreBody {
			callErr = &HTTPError{Status: resp.StatusCode, Detail: resp.Status}
		} else {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			callErr = c.httpError(resp, b)
		}
	} else if st.viaJSONCall {
		bytesRead, callErr = c.JSON(context.Background(), http.MethodGet, "/api/v1/sessions", nil, 64<<10, &struct{}{})
	} else {
		callErr = c.Hello(context.Background(), &struct{}{})
	}

	// Oracle verification.
	if got := body.closes.Load(); got != 1 {
		return fmt.Errorf("body close count = %d, want 1", got)
	}
	if st.viaJSONCall && (st.bodyKind == "oversized" || st.bodyKind == "read_err") {
		want := int64((64 << 10) + 1)
		if st.bodyKind == "read_err" {
			want = int64(len(`{"code":"`))
		}
		if !errors.Is(callErr, ErrResponse) || bytesRead != want || body.reads.Load() != want {
			return fmt.Errorf("JSON %s returned (%d, %v), read %d, want (%d, ErrResponse)", st.bodyKind, bytesRead, callErr, body.reads.Load(), want)
		}
		return nil
	}
	if st.bodyKind == "oversized" && body.reads.Load() > (64<<10)+1 {
		return fmt.Errorf("oversized error read %d bytes, exceeds 64 KiB cap", body.reads.Load())
	}
	var httpErr *HTTPError
	if !errors.As(callErr, &httpErr) {
		return fmt.Errorf("error = %v, want *HTTPError", callErr)
	}
	if httpErr.Status != st.status {
		return fmt.Errorf("HTTPError.Status = %d, want %d", httpErr.Status, st.status)
	}
	wantNamed := st.bodyKind == "structured" || st.bodyKind == "message_only"
	if httpErr.Named != wantNamed {
		return fmt.Errorf("HTTPError.Named = %v, want %v (detail=%q)", httpErr.Named, wantNamed, httpErr.Detail)
	}
	if st.bodyKind == "structured" && httpErr.Code != st.code {
		return fmt.Errorf("HTTPError.Code = %q, want %q", httpErr.Code, st.code)
	}
	if wantNamed && !strings.Contains(httpErr.Detail, st.reason) {
		return fmt.Errorf("HTTPError.Detail = %q, missing reason %q", httpErr.Detail, st.reason)
	}
	if !wantNamed && httpErr.Detail != statusText {
		return fmt.Errorf("unnamed HTTPError.Detail = %q, want %q", httpErr.Detail, statusText)
	}
	if secret != "" && strings.Contains(httpErr.Detail, secret) {
		return fmt.Errorf("HTTPError.Detail leaked bearer secret: %q", httpErr.Detail)
	}
	if strings.ContainsRune(httpErr.Detail, '\x1b') {
		return fmt.Errorf("HTTPError.Detail retained terminal escape sequence: %q", httpErr.Detail)
	}
	return nil
}

func shrinkSteps[T any](steps []T, fails func([]T) bool) []T {
	cur := append([]T(nil), steps...)
	for block := len(cur) / 2; block >= 1; block /= 2 {
		for i := 0; i+block <= len(cur); {
			cand := append([]T(nil), cur[:i]...)
			cand = append(cand, cur[i+block:]...)
			if len(cand) > 0 && fails(cand) {
				cur = cand
				continue
			}
			i++
		}
	}
	return cur
}

// TestHubclientHistoryHTTPError covers HUBCLIENT-HTTP-ERROR (seed 0xb95c393225c4100f).
func TestHubclientHistoryHTTPError(t *testing.T) {
	base, err := BaseURL("http://127.0.0.1:18660/mount")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "hc-secret-token-991"
	client := New(base, secret, i18n.En, 5*time.Second, "export_v1")

	// 1. Mandatory witness first.
	witness := httpErrorStep{
		status:       http.StatusForbidden,
		bodyKind:     "structured",
		code:         "scope_denied",
		reason:       "token lacks export scope",
		injectSecret: true,
		injectCtrl:   true,
	}
	if err := evalHTTPErrorStep(client, secret, witness, false, false); err != nil {
		t.Fatalf("mandatory witness failed: %v", err)
	}

	// 2. Normal 200 control (known Content-Length + unknown Content-Length + query preservation).
	for _, knownLen := range []bool{true, false} {
		payload := `{"ok":true,"items":[1,2,3]}`
		client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/mount/api/v1/items" || r.URL.Query().Get("limit") != "3" {
				t.Errorf("unexpected endpoint %s", r.URL.String())
			}
			cl := int64(-1)
			if knownLen {
				cl = int64(len(payload))
			}
			rc := &countingReadCloser{r: strings.NewReader(payload)}
			return &http.Response{
				StatusCode:    http.StatusOK,
				Status:        "200 OK",
				Header:        http.Header{"Content-Type": {"application/json"}},
				Body:          rc,
				ContentLength: cl,
				Request:       r,
			}, nil
		})
		var out map[string]any
		n, err := client.JSON(context.Background(), http.MethodGet, "/api/v1/items", url.Values{"limit": {"3"}}, 1024, &out)
		if err != nil || n != int64(len(payload)) || out["ok"] != true {
			t.Fatalf("control JSON(knownLen=%v) = (%d, %v, %v)", knownLen, n, err, out)
		}
	}

	// 3. Mutation control + shrinking check.
	mutTrace := []httpErrorStep{
		{status: http.StatusServiceUnavailable, bodyKind: "empty"},
		witness,
		{status: http.StatusBadGateway, bodyKind: "plain"},
	}
	if evalHTTPErrorStep(client, secret, witness, true, false) == nil {
		t.Fatal("mutation control (unclosed body) was not caught by oracle")
	}
	if evalHTTPErrorStep(client, secret, witness, false, true) == nil {
		t.Fatal("mutation control (ignored structured reason) was not caught by oracle")
	}
	shrunk := shrinkSteps(mutTrace, func(seq []httpErrorStep) bool {
		for _, s := range seq {
			if evalHTTPErrorStep(client, secret, s, false, true) != nil {
				return true
			}
		}
		return false
	})
	if len(shrunk) != 1 || shrunk[0].code != "scope_denied" {
		t.Fatalf("shrinker produced %+v, want single structured witness", shrunk)
	}

	// 4. 128 deterministic PCG property traces (55/30/15 edge-case weighting).
	rng := rand.New(rand.NewPCG(0xb95c393225c4100f, historyPCGStream))
	statuses := []int{400, 401, 403, 404, 409, 422, 429, 500, 502, 503}
	codes := []string{"node_outdated", "unauthorized", "rate_limited", "invalid_params", "conflict"}
	kinds := []string{"structured", "message_only", "empty", "plain", "oversized", "read_err"}

	for traceIdx := range 128 {
		nSteps := 1 + rng.IntN(8)
		for stepIdx := range nSteps {
			roll := rng.IntN(100)
			var st httpErrorStep
			st.status = statuses[rng.IntN(len(statuses))]
			st.code = codes[rng.IntN(len(codes))]
			st.reason = fmt.Sprintf("structured-cause-%d-%d", traceIdx, stepIdx)
			switch {
			case roll < 55:
				// 55%: Non-2xx with structured reason distinct from status text.
				st.bodyKind = "structured"
				st.injectSecret = rng.IntN(2) == 0
				st.injectCtrl = rng.IntN(2) == 0
				st.viaJSONCall = rng.IntN(3) == 0
			case roll < 85:
				// 30%: Boundary / alternate error shapes.
				st.bodyKind = kinds[1+rng.IntN(len(kinds)-1)]
				st.viaJSONCall = rng.IntN(2) == 0
			default:
				// 15%: General valid combinations.
				st.bodyKind = kinds[rng.IntN(len(kinds))]
			}
			if err := evalHTTPErrorStep(client, secret, st, false, false); err != nil {
				t.Fatalf("trace %d step %d (%+v) failed: %v", traceIdx, stepIdx, st, err)
			}
		}
	}
}

type zeroTimeoutCase struct {
	clientTimeout time.Duration // 0 => unbounded client
	parentTimeout time.Duration // 0 => context.Background()
	replyDelay    time.Duration
}

func runZeroTimeoutCase(t *testing.T, tc zeroTimeoutCase, mutateZeroDeadline bool) error {
	var errOut error
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var observedDeadline time.Time
		var observedHasDeadline bool

		srvConn, cliConn := net.Pipe()
		defer srvConn.Close()
		defer cliConn.Close()

		doneSrv := make(chan struct{})
		go func() {
			defer close(doneSrv)
			// Minimal HTTP/1.1 WebSocket server over in-memory net.Pipe for deterministic virtual time.
			var reqBuf [1024]byte
			n, err := srvConn.Read(reqBuf[:])
			if err != nil || n == 0 {
				return
			}
			req, err := http.ReadRequest(bufioReader(bytes.NewReader(reqBuf[:n])))
			if err != nil {
				return
			}
			if tc.replyDelay > 0 {
				timer := time.NewTimer(tc.replyDelay)
				select {
				case <-timer.C:
				case <-doneSrv:
					timer.Stop()
					return
				}
			}
			acceptKey := computeWSAcceptKey(req.Header.Get("Sec-WebSocket-Key"))
			resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + acceptKey + "\r\n\r\n"
			// Unmasked server text frame carrying `{"capabilities":["ok"]}` (23 bytes: 0x81, 23, payload).
			payload := `{"capabilities":["ok"]}`
			frame := append([]byte{0x81, byte(len(payload))}, payload...)
			_, _ = srvConn.Write(append([]byte(resp), frame...))
		}()

		base, _ := BaseURL("http://127.0.0.1:18660")
		client := New(base, "tok", i18n.En, tc.clientTimeout)
		tr := &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return cliConn, nil
			},
		}
		defer tr.CloseIdleConnections()
		client.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			observedDeadline, observedHasDeadline = r.Context().Deadline()
			stop := context.AfterFunc(r.Context(), func() {
				_ = cliConn.Close()
				_ = srvConn.Close()
			})
			resp, err := tr.RoundTrip(r)
			if err != nil {
				stop()
			}
			return resp, err
		})

		ctx := context.Background()
		var cancel context.CancelFunc = func() {}
		if tc.parentTimeout > 0 {
			ctx, cancel = context.WithTimeout(ctx, tc.parentTimeout)
		}
		defer cancel()

		var callErr error
		if mutateZeroDeadline && tc.clientTimeout == 0 {
			mctx, mcancel := context.WithTimeout(ctx, 0)
			callErr = client.Hello(mctx, &struct{}{})
			mcancel()
		} else {
			var out struct {
				Capabilities []string `json:"capabilities"`
			}
			callErr = client.Hello(ctx, &out)
			if callErr == nil && (len(out.Capabilities) != 1 || out.Capabilities[0] != "ok") {
				errOut = fmt.Errorf("unexpected hello payload: %+v", out)
				return
			}
		}

		// Compute oracle effective deadline.
		var wantHasDeadline bool
		var wantBound time.Duration
		switch {
		case tc.clientTimeout > 0 && tc.parentTimeout > 0:
			wantHasDeadline = true
			wantBound = min(tc.clientTimeout, tc.parentTimeout)
		case tc.clientTimeout > 0:
			wantHasDeadline = true
			wantBound = tc.clientTimeout
		case tc.parentTimeout > 0:
			wantHasDeadline = true
			wantBound = tc.parentTimeout
		}

		if !mutateZeroDeadline && callErr == nil {
			if observedHasDeadline != wantHasDeadline {
				errOut = fmt.Errorf("observedHasDeadline = %v, want %v", observedHasDeadline, wantHasDeadline)
				return
			}
			if wantHasDeadline {
				gotBound := observedDeadline.Sub(start)
				if gotBound != wantBound {
					errOut = fmt.Errorf("observed deadline bound = %s, want %s", gotBound, wantBound)
					return
				}
			}
		}

		if !wantHasDeadline || tc.replyDelay < wantBound {
			if callErr != nil {
				errOut = fmt.Errorf("expected success (delay=%s, bound=%s, has=%v), got %v", tc.replyDelay, wantBound, wantHasDeadline, callErr)
				return
			}
		} else if tc.replyDelay > wantBound {
			if !errors.Is(callErr, ErrTransport) {
				errOut = fmt.Errorf("expected ErrTransport after deadline (delay=%s > bound=%s), got %v", tc.replyDelay, wantBound, callErr)
				return
			}
		}
		_ = cliConn.Close()
		_ = srvConn.Close()
		<-doneSrv
	})
	return errOut
}

// TestHubclientHistoryZeroTimeout covers HUBCLIENT-ZERO-TIMEOUT (seed 0xb127f0876ead6a33).
func TestHubclientHistoryZeroTimeout(t *testing.T) {
	// Ensure websocket import stays exercised directly too.
	_ = websocket.MessageText

	// 1. Mandatory witness: unbounded client (timeout=0) + live caller + delayed successful response.
	witness := zeroTimeoutCase{
		clientTimeout: 0,
		parentTimeout: 2 * time.Second,
		replyDelay:    250 * time.Millisecond,
	}
	if err := runZeroTimeoutCase(t, witness, false); err != nil {
		t.Fatalf("mandatory witness failed: %v", err)
	}
	// Unbounded client + background context (no deadline at all) + delayed response.
	if err := runZeroTimeoutCase(t, zeroTimeoutCase{clientTimeout: 0, parentTimeout: 0, replyDelay: 250 * time.Millisecond}, false); err != nil {
		t.Fatalf("background witness failed: %v", err)
	}

	// 2. Mutation control: deriving deadline at now for zero timeout must fail the oracle.
	if err := runZeroTimeoutCase(t, witness, true); err == nil {
		t.Fatal("mutation control (WithTimeout(ctx, 0)) unexpectedly passed")
	}

	// 3. 128 deterministic PCG property cases (55/30/15 weighting) under virtualized synctest time.
	rng := rand.New(rand.NewPCG(0xb127f0876ead6a33, historyPCGStream))
	for i := range 128 {
		roll := rng.IntN(100)
		var tc zeroTimeoutCase
		switch {
		case roll < 55:
			// 55%: Zero client timeout + live caller (with or without parent deadline) + delayed response.
			tc.clientTimeout = 0
			if rng.IntN(2) == 0 {
				tc.parentTimeout = time.Duration(200+rng.IntN(800)) * time.Millisecond
				tc.replyDelay = tc.parentTimeout / 2
			} else {
				tc.parentTimeout = 0
				tc.replyDelay = time.Duration(50+rng.IntN(400)) * time.Millisecond
			}
		case roll < 85:
			// 30%: Boundary minus/plus delta around min(clientTimeout, parentTimeout).
			bound := time.Duration(100+rng.IntN(400)) * time.Millisecond
			if rng.IntN(2) == 0 {
				tc.clientTimeout = bound
				tc.parentTimeout = bound + 200*time.Millisecond
			} else {
				tc.clientTimeout = bound + 200*time.Millisecond
				tc.parentTimeout = bound
			}
			if rng.IntN(2) == 0 {
				tc.replyDelay = bound - 20*time.Millisecond
			} else {
				tc.replyDelay = bound + 20*time.Millisecond
			}
		default:
			// 15%: Interior ordinary progress.
			tc.clientTimeout = time.Duration(300+rng.IntN(500)) * time.Millisecond
			tc.parentTimeout = time.Duration(300+rng.IntN(500)) * time.Millisecond
			tc.replyDelay = 10 * time.Millisecond
		}
		if err := runZeroTimeoutCase(t, tc, false); err != nil {
			t.Fatalf("case %d (%+v) failed: %v", i, tc, err)
		}
	}
}

func bufioReader(r io.Reader) *bufio.Reader { return bufio.NewReader(r) }

func computeWSAcceptKey(clientKey string) string {
	sum := sha1.Sum([]byte(clientKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}
