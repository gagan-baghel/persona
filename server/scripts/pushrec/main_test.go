package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestParseDuration(t *testing.T) {
	if d, err := parseDuration("20m"); err != nil || d.Minutes() != 20 {
		t.Fatalf("20m: %v %v", d, err)
	}
	for _, bad := range []string{"0", "-5m", "20", "soon"} {
		if _, err := parseDuration(bad); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}

func TestHubConfig(t *testing.T) {
	cases := []struct {
		name, file, env, addr, wantErr string
	}{
		{"missing", "", "", "", "run pushrec on the hub's machine"},
		{"bad json", "{", "", "", "not valid JSON"},
		{"no token", `{"listen": ":18660"}`, "", "", "has no token"},
		{"no listen: the hub's default", `{"token": "secret-token"}`, "", "127.0.0.1:18660", ""},
		{"bad listen", `{"listen": "18660", "token": "secret-token"}`, "", "", "no usable listen address"},
		{"port only", `{"listen": ":18660", "token": "secret-token"}`, "", "127.0.0.1:18660", ""},
		{"ipv4 wildcard", `{"listen": "0.0.0.0:18661", "token": "secret-token"}`, "", "127.0.0.1:18661", ""},
		{"ipv6 wildcard", `{"listen": "[::]:18661", "token": "secret-token"}`, "", "127.0.0.1:18661", ""},
		{"one address", `{"listen": "192.0.2.7:18661", "token": "secret-token"}`, "", "192.0.2.7:18661", ""},
		{"ipv6 address", `{"listen": "[::1]:18661", "token": "secret-token"}`, "", "[::1]:18661", ""},
		{"the environment over hub.json", `{"listen": ":18660", "token": "secret-token"}`, ":18662", "127.0.0.1:18662", ""},
		{"bad listen in the environment", `{"token": "secret-token"}`, "18662", "", "PERSONA_LISTEN"},
		{"zero port", `{"listen": ":0", "token": "secret-token"}`, "", "", "no usable listen address"},
		{"non-numeric port", `{"listen": ":abc", "token": "secret-token"}`, "", "", "no usable listen address"},
		{"negative port", `{"listen": ":-1", "token": "secret-token"}`, "", "", "no usable listen address"},
		{"oversized port", `{"listen": "127.0.0.1:99999", "token": "secret-token"}`, "", "", "no usable listen address"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("PERSONA_LISTEN", "")
			t.Setenv("PERSONA_LISTEN", c.env)
			dir := t.TempDir()
			if c.file != "" {
				if err := os.WriteFile(filepath.Join(dir, "hub.json"), []byte(c.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			addr, token, err := hubConfig(dir)
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				if strings.Contains(err.Error(), "secret-token") {
					t.Fatalf("the error quotes the token: %v", err)
				}
				return
			}
			if err != nil || addr != c.addr || token != "secret-token" {
				t.Fatalf("got %q %q %v", addr, token, err)
			}
		})
	}
}

func TestRecordRefusesAnExistingRecordingBeforeConnecting(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "no", http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	t.Setenv("PERSONA_HOME", dir)
	t.Setenv("PERSONA_LISTEN", strings.TrimPrefix(srv.URL, "http://"))
	if err := os.WriteFile(filepath.Join(dir, "hub.json"), []byte(`{"token":"secret-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "capture.jsonl")
	original := []byte("{\"t\":0,\"msg\":{}}\n")
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	err := record(time.Second, path)
	got, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(got, original) {
		t.Fatalf("existing recording changed: %q (%v)", got, readErr)
	}
	if !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected the existing-recording error, got %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("recorder contacted the hub for an existing destination")
	}
}

func TestRecordRemovesEmptyFileOnFailedCaptureAndAllowsRetry(t *testing.T) {
	wsURL := hub(t, []string{`{"a":1}`}, false)
	dir := t.TempDir()
	t.Setenv("PERSONA_HOME", dir)
	t.Setenv("PERSONA_LISTEN", strings.TrimPrefix(wsURL, "ws://"))
	cfgPath := filepath.Join(dir, "hub.json")
	if err := os.WriteFile(cfgPath, []byte(`{"token":"stale-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "capture.jsonl")
	err := record(200*time.Millisecond, path)
	if err == nil || !strings.Contains(err.Error(), "refused the token (HTTP 401)") {
		t.Fatalf("expected HTTP 401 error, got %v", err)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed capture left empty file at %s (stat err = %v)", path, statErr)
	}

	if err := os.WriteFile(cfgPath, []byte(`{"token":"secret-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := record(200*time.Millisecond, path); err != nil {
		t.Fatalf("retry on same path after fixing token failed: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(got), `"msg":{"a":1}`) {
		t.Fatalf("recorded output = %q (%v)", got, err)
	}

	partialURL := hub(t, []string{`{"b":2}`}, true)
	t.Setenv("PERSONA_LISTEN", strings.TrimPrefix(partialURL, "ws://"))
	partialPath := filepath.Join(dir, "partial.jsonl")
	err = record(5*time.Second, partialPath)
	if err == nil || !strings.Contains(err.Error(), "has only that part") {
		t.Fatalf("expected partial capture error, got %v", err)
	}
	partial, err := os.ReadFile(partialPath)
	if err != nil || !strings.Contains(string(partial), `"msg":{"b":2}`) {
		t.Fatalf("partial capture removed non-empty recording: %q (%v)", partial, err)
	}
}

// hub serves a WebSocket that checks the token, sends msgs, then closes if hangUp or else waits for the client.
func hub(t *testing.T, msgs []string, hangUp bool) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for _, m := range msgs {
			c.Write(r.Context(), websocket.MessageText, []byte(m))
		}
		if hangUp {
			c.Close(websocket.StatusGoingAway, "restarting")
			return
		}
		c.Read(r.Context()) // until the client goes
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func TestCaptureUntilTimeUp(t *testing.T) {
	url := hub(t, []string{`{"a":1}`, `{"b":2}`}, false)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	n, _, err := capture(ctx, url, "secret-token", &out)
	if err != nil || n != 2 || strings.Count(out.String(), "\n") != 2 || !strings.Contains(out.String(), `"msg":{"a":1}`) {
		t.Fatalf("n=%d err=%v out=%q", n, err, out.String())
	}
}

func TestCaptureHubGoesAway(t *testing.T) {
	url := hub(t, []string{`{"a":1}`, `{"b":2}`}, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	n, _, err := capture(ctx, url, "secret-token", &out)
	var cut *cutShort
	if !errors.As(err, &cut) || !strings.Contains(err.Error(), "restarting") {
		t.Fatalf("err = %v, want the hub's close", err)
	}
	if n != 2 || strings.Count(out.String(), "\n") != 2 {
		t.Fatalf("kept %d messages: %q", n, out.String())
	}
}

func TestCaptureKeepsOnlyCompleteRowsBeforeInvalidJSON(t *testing.T) {
	const good = `{"a":1}`
	url := hub(t, []string{good, "invalid fixture message", `{"b":2}`}, true)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	n, size, err := capture(ctx, url, "secret-token", &out)
	if n != 1 || size != len(good) || strings.Count(out.String(), "\n") != 1 ||
		!strings.Contains(out.String(), `"msg":{"a":1}`) {
		t.Fatalf("n=%d size=%d out=%q; want only first complete record", n, size, out.String())
	}
	if err == nil || err.Error() != "push message 2 is not valid JSON; recording stopped" {
		t.Fatalf("invalid message error = %v", err)
	}
}

func TestCaptureWrongToken(t *testing.T) {
	url := hub(t, nil, false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _, err := capture(ctx, url, "stale-token", &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "refused the token (HTTP 401)") || strings.Contains(err.Error(), "stale-token") {
		t.Fatalf("err = %v", err)
	}
}

type failingWriter struct{ err error }

func (f failingWriter) Write([]byte) (int, error) { return 0, f.err }

func TestCaptureStopsImmediatelyOnWriteError(t *testing.T) {
	large := `{"payload":"` + strings.Repeat("x", 5000) + `"}`
	url := hub(t, []string{large, `{"b":2}`}, false)
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	n, size, err := capture(ctx, url, "secret-token", failingWriter{err: errors.New("disk full")})
	if ctx.Err() != nil {
		t.Fatal("capture waited for context timeout instead of stopping on write error")
	}
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("err = %v, want write error mentioning disk full", err)
	}
	if n != 0 || size != 0 {
		t.Fatalf("n=%d size=%d, want 0 0 when first message failed to write", n, size)
	}
}

func TestRecordFlushesBufferedMessagesOnInterrupt(t *testing.T) {
	if outPath := os.Getenv("PUSHREC_TEST_RECORD_OUT"); outPath != "" {
		if err := record(30*time.Second, outPath); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if runtime.GOOS == "windows" {
		t.Skip("os.Process.Signal(os.Interrupt) is unsupported on Windows")
	}

	ready := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-token" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for _, m := range []string{`{"a":1}`, `{"b":2}`} {
			if err := c.Write(r.Context(), websocket.MessageText, []byte(m)); err != nil {
				return
			}
		}
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			_, _, _ = c.Read(r.Context())
		}()
		// Ping completes only after the client's Read loop has consumed both messages into bufio.Writer.
		if err := c.Ping(r.Context()); err != nil {
			return
		}
		once.Do(func() { close(ready) })
		<-readDone
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hub.json"), []byte(`{"token":"secret-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	outPath := filepath.Join(dir, "interrupt.jsonl")

	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, testBin, "-test.run=^TestRecordFlushesBufferedMessagesOnInterrupt$")
	cmd.Env = append(os.Environ(),
		"PERSONA_HOME="+dir,
		"PERSONA_LISTEN="+strings.TrimPrefix(srv.URL, "http://"),
		"PUSHREC_TEST_RECORD_OUT="+outPath,
	)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("timed out waiting for pushrec subprocess to buffer messages; output: %s", outBuf.String())
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal SIGINT: %v", err)
	}
	waitErr := cmd.Wait()
	got, readErr := os.ReadFile(outPath)
	if waitErr != nil {
		t.Fatalf("pushrec exited with error on SIGINT: %v (file=%q, output=%q)", waitErr, string(got), outBuf.String())
	}
	if readErr != nil || !strings.Contains(string(got), `"msg":{"a":1}`) || !strings.Contains(string(got), `"msg":{"b":2}`) {
		t.Fatalf("buffered messages were lost on SIGINT: readErr=%v file=%q", readErr, string(got))
	}
}
