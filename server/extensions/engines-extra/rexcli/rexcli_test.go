package rexcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseVersion(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"rex 0.1.0-preview.21\ncommit: 202b1b3\nbuilt: 2026-11-17T18:23:18Z\n", "0.1.0-preview.21"},
		{"rex 1.2.3\n", "1.2.3"},
		{"0.5.0\n", "0.5.0"},
		{"", ""},
	} {
		if got := parseVersion(tc.in); got != tc.want {
			t.Errorf("parseVersion(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestClassify(t *testing.T) {
	if err := classify(errors.New("exit status 1: Error: no Rex server is running at /tmp/x.sock, and autostart is disabled")); !errors.Is(err, ErrNotRunning) {
		t.Errorf("not running: %v", err)
	}
	if err := classify(errors.New(`exit status 1: Error: block target "block:0" not found`)); !errors.Is(err, ErrNotFound) {
		t.Errorf("not found: %v", err)
	}
	if err := classify(errors.New("exit status 1: session_not_found")); !errors.Is(err, ErrNotFound) {
		t.Errorf("session_not_found: %v", err)
	}
}

func TestAPICallAndAutostartDisabled(t *testing.T) {
	var gotArgs []string
	var gotStdin []byte
	c := &Client{
		bin: func() string { return "/bin/rex" },
		run: func(_ context.Context, _ string, stdin []byte, args ...string) ([]byte, error) {
			gotArgs = args
			gotStdin = stdin
			return []byte(`{"session_id":"session:1","initial_windows":[{"window_id":"window:1","block_ids":["block:1"]}]}`), nil
		},
	}
	cr, err := c.CreateSession(context.Background(), "work", "/tmp/proj")
	if err != nil {
		t.Fatal(err)
	}
	if cr.SessionID() != "session:1" || cr.WindowID() != "window:1" || cr.BlockID() != "block:1" {
		t.Fatalf("created = %+v", cr)
	}
	if len(gotArgs) == 0 || gotArgs[0] != "--autostart=false" {
		t.Fatalf("missing --autostart=false: %v", gotArgs)
	}
	var body map[string]any
	if err := json.Unmarshal(gotStdin, &body); err != nil {
		t.Fatalf("stdin json: %v", err)
	}
	if body["label"] != "work" {
		t.Errorf("label = %v", body["label"])
	}
}

func TestEventsStream(t *testing.T) {
	old := streamLiveAfter
	streamLiveAfter = 10 * time.Millisecond
	defer func() { streamLiveAfter = old }()

	// Lines as rex 0.1.0-preview.21 writes them (ids shortened).
	lines := strings.Join([]string{
		`{"type":"client_joined","payload":{"client":{"client_id":"client:c1","info":{"kind":"cli","name":"rex"}}}}`,
		`{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"block_event","payload":{"block_id":"block:1","creator_name":"com.superlogical.terminal","name":"bell","payload":{}}}}}`,
		`not json`,
		`{"type":"session_event","payload":{"session_id":"session:1","event":{"type":"client_connected","payload":{"client_id":"client:c2"}}}}`,
		`{"type":"session_created","payload":{"session_id":"session:2"}}`,
	}, "\n") + "\n"

	c := &Client{
		bin: func() string { return "/bin/rex" },
		stream: func(_ context.Context, _ string, args ...string) (stream, error) {
			if len(args) == 0 || args[0] != "--autostart=false" {
				t.Errorf("stream missing --autostart=false: %v", args)
			}
			return stream{
				out:  bufio.NewScanner(strings.NewReader(lines)),
				wait: func() error { return nil },
			}, nil
		},
	}
	var lived int
	var got []Event
	if err := c.Events(context.Background(), func() { lived++ }, func(ev Event) { got = append(got, ev) }); err != nil {
		t.Fatal(err)
	}
	if lived != 1 {
		t.Errorf("live called %d times, want 1", lived)
	}
	want := []Event{
		{typ: "client_joined"},
		{typ: "session_event", sessionID: "session:1", kind: "block_event", blockID: "block:1", name: "bell"},
		{typ: "session_event", sessionID: "session:1", kind: "client_connected"},
		{typ: "session_created"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
}

func TestRexStreamHelperProcess(t *testing.T) {
	if !slices.Contains(os.Args, "rexcli-stream-helper") {
		return
	}
	_, _ = os.Stdout.WriteString("{\"type\":\"session_created\",\"payload\":{\"session_id\":\"session:1\"}}\n")
	_, _ = os.Stdout.WriteString(strings.Repeat("x", (1<<20)+64) + "\n")
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-sigCtx.Done()
}

func TestEventsScannerErrorAndNilLive(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{
		bin: func() string { return exe },
		stream: func(ctx context.Context, bin string, _ ...string) (stream, error) {
			return startStream(ctx, bin, "-test.run=^TestRexStreamHelperProcess$", "--", "rexcli-stream-helper")
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	var got []Event
	err = c.Events(ctx, func() {}, func(ev Event) { got = append(got, ev) })
	if !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("Events error = %v, want %v", err, bufio.ErrTooLong)
	}
	if want := []Event{{typ: "session_created"}}; !slices.Equal(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	cleanExit := &Client{
		bin: func() string { return "/bin/rex" },
		stream: func(_ context.Context, _ string, _ ...string) (stream, error) {
			return stream{
				out:  bufio.NewScanner(strings.NewReader(strings.Repeat("x", (1<<16)+64) + "\n")),
				wait: func() error { return nil },
			}, nil
		},
	}
	if err := cleanExit.Events(context.Background(), func() {}, func(Event) {}); !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("clean exit scanner error = %v, want %v", err, bufio.ErrTooLong)
	}

	nilLive := &Client{
		bin: func() string { return "/bin/rex" },
		stream: func(_ context.Context, _ string, _ ...string) (stream, error) {
			return stream{
				out:  bufio.NewScanner(strings.NewReader("{\"type\":\"session_created\"}\n")),
				wait: func() error { return nil },
			}, nil
		},
	}
	if err := nilLive.Events(context.Background(), nil, func(Event) {}); err != nil {
		t.Errorf("nil live callback: %v", err)
	}
}

type eofNotifyReader struct {
	r    io.Reader
	once sync.Once
	eof  chan struct{}
}

func (e *eofNotifyReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if errors.Is(err, io.EOF) {
		e.once.Do(func() { close(e.eof) })
	}
	return n, err
}

func TestEventsWaitsForInFlightLiveBeforeReturning(t *testing.T) {
	old := streamLiveAfter
	streamLiveAfter = 0
	defer func() { streamLiveAfter = old }()

	pr, pw := io.Pipe()
	defer pr.Close()
	eofSeen := make(chan struct{})
	liveEntered := make(chan struct{})
	releaseLive := make(chan struct{})
	var closeRelease sync.Once
	release := func() { closeRelease.Do(func() { close(releaseLive) }) }
	defer release()
	waitCalled := make(chan struct{})

	var (
		liveFinished   atomic.Bool
		waitBeforeLive atomic.Bool
		postLive       int // plain non-atomic: -race verifies happens-before with Events() return
	)
	c := &Client{
		bin: func() string { return "/bin/rex" },
		stream: func(_ context.Context, _ string, _ ...string) (stream, error) {
			return stream{
				out: bufio.NewScanner(&eofNotifyReader{r: pr, eof: eofSeen}),
				wait: func() error {
					if !liveFinished.Load() {
						waitBeforeLive.Store(true)
					}
					close(waitCalled)
					return nil
				},
			}, nil
		},
	}

	done := make(chan error, 1)
	go func() {
		done <- c.Events(context.Background(), func() {
			close(liveEntered)
			<-releaseLive
			postLive++
			liveFinished.Store(true)
		}, func(Event) {})
	}()

	<-liveEntered
	_ = pw.Close()
	<-eofSeen

	hold := time.NewTimer(15 * time.Millisecond)
	defer hold.Stop()
	select {
	case <-waitCalled:
		t.Fatal("stream wait ran before in-flight live callback finished")
	case err := <-done:
		t.Fatalf("Events returned before in-flight live callback finished: %v", err)
	case <-hold.C:
	}

	release()
	if err := <-done; err != nil {
		t.Fatalf("Events returned error: %v", err)
	}
	if waitBeforeLive.Load() {
		t.Fatal("stream wait observed unfinished live callback")
	}
	if !liveFinished.Load() || postLive != 1 {
		t.Fatalf("liveFinished=%v postLive=%d, want true and 1", liveFinished.Load(), postLive)
	}
}

func TestEventsNeverCallsLiveAfterReturn(t *testing.T) {
	old := streamLiveAfter
	streamLiveAfter = 0
	defer func() { streamLiveAfter = old }()

	c := &Client{
		bin: func() string { return "/bin/rex" },
		stream: func(_ context.Context, _ string, _ ...string) (stream, error) {
			return stream{
				out:  bufio.NewScanner(strings.NewReader("")),
				wait: func() error { return nil },
			}, nil
		},
	}
	for i := range 200 {
		var (
			returned        atomic.Bool
			liveAfterReturn atomic.Bool
			touched         int // plain non-atomic: -race detects any callback running concurrently with or after return
		)
		err := c.Events(context.Background(), func() {
			touched++
			if returned.Load() {
				liveAfterReturn.Store(true)
			}
		}, func(Event) {})
		returned.Store(true)
		touched++
		if err != nil {
			t.Fatalf("iter %d: Events = %v", i, err)
		}
		if liveAfterReturn.Load() {
			t.Fatalf("iter %d: live callback ran after Events returned", i)
		}
		if touched != 1 && touched != 2 {
			t.Fatalf("iter %d: touched = %d, want 1 or 2", i, touched)
		}
	}
}
