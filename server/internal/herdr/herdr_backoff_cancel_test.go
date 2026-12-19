package herdr

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPaneReadCLIFallbackBacksOffAndDecodesStructuredErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in herdr is a shell script")
	}
	dir := t.TempDir()
	execs := filepath.Join(dir, "execs")
	up := filepath.Join(dir, "up")
	notFound := filepath.Join(dir, "notfound")
	const noServerMsg = "no herdr server is running at /tmp/h/herdr.sock"
	script := "#!/bin/sh\n" +
		"echo x >> " + execs + "\n" +
		"if [ -e " + up + " ]; then printf 'screen output\\n'; exit 0; fi\n" +
		"if [ -e " + notFound + " ]; then\n" +
		`  echo '{"id":"cli:pane:read","error":{"code":"pane_not_found","message":"pane w1:p9 not found"}}' >&2` + "\n" +
		"  exit 1\n" +
		"fi\n" +
		`echo '{"id":"cli:pane:read","error":{"code":"server_not_running","message":"` + noServerMsg + `"}}' >&2` + "\n" +
		"exit 1\n"
	bin := filepath.Join(dir, "herdr")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	missing := filepath.Join(dir, "missing.sock")
	now := time.Unix(1_000_000, 0)
	c := &Client{Bin: bin, Socket: missing, now: func() time.Time { return now }}
	ran := func() int {
		b, _ := os.ReadFile(execs)
		return strings.Count(string(b), "x")
	}

	// First PaneRead without a socket decodes server_not_running and starts CLI backoff.
	_, err := c.PaneRead(context.Background(), "w1:p1", "visible", 40)
	if !IsErrorCode(err, "server_not_running") {
		t.Fatalf("first PaneRead err = %v, want server_not_running *Error", err)
	}
	if got := ran(); got != 1 {
		t.Fatalf("execs after first PaneRead = %d, want 1", got)
	}

	// Subsequent PaneRead, PaneReadANSI, and call() calls inside the backoff window must not spawn herdr.
	now = now.Add(500 * time.Millisecond)
	if _, err := c.PaneRead(context.Background(), "w1:p1", "visible", 40); !IsErrorCode(err, "server_not_running") {
		t.Fatalf("backed-off PaneRead err = %v, want server_not_running", err)
	}
	if _, err := c.PaneReadANSI(context.Background(), "w1:p1", "visible", 40); !IsErrorCode(err, "server_not_running") {
		t.Fatalf("backed-off PaneReadANSI err = %v, want server_not_running", err)
	}
	if _, err := c.Agents(context.Background()); !IsErrorCode(err, "server_not_running") {
		t.Fatalf("backed-off Agents err = %v, want server_not_running", err)
	}
	if got := ran(); got != 1 {
		t.Fatalf("execs during backoff window = %d, want 1", got)
	}

	// Once the initial 1s backoff expires, PaneReadANSI probes once and doubles the backoff to 2s.
	now = now.Add(cliBackoffFirst)
	if _, err := c.PaneReadANSI(context.Background(), "w1:p1", "visible", 40); !IsErrorCode(err, "server_not_running") {
		t.Fatalf("probed PaneReadANSI err = %v, want server_not_running", err)
	}
	if got := ran(); got != 2 {
		t.Fatalf("execs after PaneReadANSI probe = %d, want 2", got)
	}
	now = now.Add(cliBackoffFirst) // only 1s elapsed out of 2s window
	if _, err := c.PaneRead(context.Background(), "w1:p1", "visible", 40); !IsErrorCode(err, "server_not_running") {
		t.Fatalf("doubled-backoff PaneRead err = %v, want server_not_running", err)
	}
	if got := ran(); got != 2 {
		t.Fatalf("execs inside doubled backoff window = %d, want 2", got)
	}

	// A successful socket PaneRead resets the backoff immediately.
	sock := fakeServer(t, func(string, map[string]any) string {
		return `"result":{"read":{"text":"rpc text"}}`
	})
	c.Socket = sock
	if text, err := c.PaneRead(context.Background(), "w1:p1", "visible", 40); err != nil || text != "rpc text" {
		t.Fatalf("socket PaneRead = (%q, %v), want (%q, nil)", text, err, "rpc text")
	}
	c.Socket = missing
	if _, err := c.PaneRead(context.Background(), "w1:p1", "visible", 40); !IsErrorCode(err, "server_not_running") {
		t.Fatalf("PaneRead after socket reset err = %v, want server_not_running", err)
	}
	if got := ran(); got != 3 {
		t.Fatalf("execs after socket reset = %d, want 3 (backoff was not reset)", got)
	}

	// A successful CLI PaneRead also resets the backoff.
	if err := os.WriteFile(up, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	now = now.Add(cliBackoffMax)
	if text, err := c.PaneRead(context.Background(), "w1:p1", "visible", 40); err != nil || text != "screen output\n" {
		t.Fatalf("CLI PaneRead when up = (%q, %v), want (%q, nil)", text, err, "screen output\n")
	}
	if got := ran(); got != 4 {
		t.Fatalf("execs after CLI recovery = %d, want 4", got)
	}
	if err := os.Remove(up); err != nil {
		t.Fatal(err)
	}

	// Non-server_not_running CLI errors (e.g. pane_not_found) decode into *Error and do not trigger backoff.
	if err := os.WriteFile(notFound, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PaneRead(context.Background(), "w1:p9", "visible", 40); !IsPaneNotFound(err) || !IsNotFound(err) {
		t.Fatalf("PaneRead CLI pane_not_found err = %v, want IsPaneNotFound", err)
	}
	if _, err := c.PaneReadANSI(context.Background(), "w1:p9", "visible", 40); !IsPaneNotFound(err) || !IsNotFound(err) {
		t.Fatalf("PaneReadANSI CLI pane_not_found err = %v, want IsPaneNotFound", err)
	}
	if got := ran(); got != 6 {
		t.Fatalf("execs after two pane_not_found reads = %d, want 6", got)
	}
}

func TestEndedCallerSkipsCLIFallbackWithEmptySocket(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Unix(1_000_000, 0))
	defer cancelExpired()

	bin := ""
	execs := ""
	if runtime.GOOS != "windows" {
		dir := t.TempDir()
		execs = filepath.Join(dir, "execs")
		bin = filepath.Join(dir, "herdr")
		if err := os.WriteFile(bin, []byte("#!/bin/sh\necho x >> "+execs+"\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name string
		do   func(*Client, context.Context) error
	}{
		{"call", func(c *Client, ctx context.Context) error { _, err := c.Agents(ctx); return err }},
		{"pane read", func(c *Client, ctx context.Context) error {
			_, err := c.PaneRead(ctx, "w1:p1", "recent", 60)
			return err
		}},
		{"colored pane read", func(c *Client, ctx context.Context) error {
			_, err := c.PaneReadANSI(ctx, "w1:p1", "recent", 60)
			return err
		}},
	} {
		for _, client := range []*Client{{}, {Bin: bin}} {
			for _, ctx := range []context.Context{canceled, expired} {
				if err := tc.do(client, ctx); !errors.Is(err, ctx.Err()) {
					t.Errorf("%s (Bin=%q) with ended context: got %v, want %v", tc.name, client.Bin, err, ctx.Err())
				}
			}
		}
	}
	if execs != "" {
		if b, err := os.ReadFile(execs); err == nil && len(b) > 0 {
			t.Fatalf("CLI was executed %d times under already-ended contexts", strings.Count(string(b), "x"))
		}
	}
}

func TestRPCCanceledInFlightReturnsContextCanceled(t *testing.T) {
	dir, err := os.MkdirTemp("", "herdr-rpc-cancel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "h.sock")
	ln, err := listenSocket(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	reqReceived := make(chan struct{}, 2)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				if _, err := bufio.NewReader(c).ReadBytes('\n'); err != nil {
					return
				}
				reqReceived <- struct{}{}
				<-release
			}(conn)
		}
	}()

	var logged []string
	c := &Client{Socket: sock, Log: func(f string, _ ...any) { logged = append(logged, f) }}

	for _, tc := range []struct {
		name string
		do   func(context.Context) error
	}{
		{"Agents", func(ctx context.Context) error { _, err := c.Agents(ctx); return err }},
		{"PaneRead", func(ctx context.Context) error { _, err := c.PaneRead(ctx, "w1:p1", "visible", 40); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- tc.do(ctx) }()

			select {
			case <-reqReceived:
			case <-time.After(5 * time.Second):
				cancel()
				t.Fatal("server never received request")
			}
			cancel()

			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("in-flight cancel returned %v, want context.Canceled", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("RPC did not unblock after context cancellation")
			}
		})
	}
	if len(logged) != 0 {
		t.Fatalf("caller cancellations logged transport failures: %v", logged)
	}
}

func TestSubscribeReturnsContextErrorDuringDialAndHandshake(t *testing.T) {
	dir, err := os.MkdirTemp("", "herdr-sub-cancel-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "h.sock")
	ln, err := listenSocket(sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	for _, tc := range []struct {
		name   string
		socket string
	}{
		{"empty_socket", ""},
		{"missing_socket", filepath.Join(dir, "missing.sock")},
		{"live_socket", sock},
	} {
		t.Run("canceled_before_call_"+tc.name, func(t *testing.T) {
			err := (&Client{Socket: tc.socket}).Subscribe(canceled, nil, func(Event) {
				t.Error("unexpected event callback on canceled Subscribe")
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Subscribe with canceled ctx returned %v, want context.Canceled", err)
			}
			if errors.Is(err, errNoSocket) {
				t.Fatalf("Subscribe misclassified canceled ctx as errNoSocket: %v", err)
			}
		})
	}

	t.Run("canceled_during_handshake", func(t *testing.T) {
		reqReceived := make(chan struct{}, 1)
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			if _, err := bufio.NewReader(conn).ReadBytes('\n'); err != nil {
				return
			}
			reqReceived <- struct{}{}
			<-release
		}()

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- (&Client{Socket: sock}).Subscribe(ctx, []Subscription{{"type": "pane.created"}}, func(Event) {
				t.Error("unexpected event before subscribe handshake completed")
			})
		}()

		select {
		case <-reqReceived:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("server never received subscribe request")
		}
		cancel()

		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Subscribe canceled during handshake returned %v, want context.Canceled", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Subscribe did not unblock on handshake cancel")
		}
	})
}
