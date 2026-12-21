package terncli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// fake is a client whose tern answers out from the command's first word and records every call.
func fake(out map[string]string, errs map[string]error) (*Client, *[][]string) {
	var calls [][]string
	c := &Client{
		bin: func() string { return "tern" },
		run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			calls = append(calls, args)
			return []byte(out[args[0]]), errs[args[0]]
		},
	}
	return c, &calls
}

func TestWindowGoesAfterTheFirstWord(t *testing.T) {
	c, calls := fake(nil, nil)
	ctx := context.Background()
	_ = c.Keys(ctx, "w2", "11", "enter", "esc")
	_ = c.RunCommand(ctx, "", "11", "claude --resume x")
	_ = c.Rename(ctx, "", "4", "api")
	_, _ = c.NewTab(ctx, "", "4", "/home/me")
	want := [][]string{
		{"send", "--window", "w2", "11", "keys", "enter", "esc"},
		{"run", "--window", "", "11", "claude --resume x"}, // one argument: nothing after it is typed
		{"rename", "--window", "", "4", "api"},
		{"new", "--window", "", "tab", "4", "--cwd", "/home/me", "--json"},
	}
	if len(*calls) != len(want) {
		t.Fatalf("calls %q", *calls)
	}
	for i, w := range want {
		if !slices.Equal((*calls)[i], w) {
			t.Errorf("call %d = %q, want %q", i, (*calls)[i], w)
		}
	}
}

func TestErrorsAreClassified(t *testing.T) {
	ctx := context.Background()
	c, _ := fake(nil, map[string]error{
		"inspect": fmt.Errorf("exit status 1: tern inspect: no Tern is running (no session daemon on /tmp/x.sock); start Tern"),
		"process": fmt.Errorf("exit status 1: tern process: no block is called `9`"),
	})
	if _, err := c.Inspect(ctx, ""); !errors.Is(err, ErrNotRunning) {
		t.Errorf("inspect: %v", err)
	}
	if _, err := c.Process(ctx, "", "9"); !errors.Is(err, ErrNotFound) {
		t.Errorf("process: %v", err)
	}
	none := &Client{bin: func() string { return "" }}
	if _, err := none.Inspect(ctx, ""); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("not installed: %v", err)
	}
	if v := none.Version(ctx); v != "" {
		t.Errorf("version without tern = %q", v)
	}
}

func TestInspectAndVersion(t *testing.T) {
	c, _ := fake(map[string]string{
		"--version": "tern 0.9.13 (8c6dfbd)\n",
		"inspect": `{"sessions":[{"id":1563368095749,"name":"Default","shown":true,"tabs":[{"id":2,"name":null,"number":1,
			"blocks":[{"id":3,"program":"/bin/zsh","live":true,"browser":null},
			{"id":4,"program":"","live":false,"browser":"https://example.com"}]}]}],
			"panes":[{"pane":3,"program":"/bin/zsh","working":true,"quiet_ms":12}],
			"clients":[{"kind":"window","window":""},{"kind":"cli","window":""},{"kind":"window","window":"w2"},{"kind":"window","window":"w2"}]}`,
	}, nil)
	ctx := context.Background()
	if v := c.Version(ctx); v != "0.9.13" {
		t.Errorf("version %q", v)
	}
	in, err := c.Inspect(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	s := in.Sessions()[0]
	if s.ID() != "1563368095749" || s.Tabs()[0].Name() != nil || !s.Tabs()[0].Blocks()[0].Terminal() || s.Tabs()[0].Blocks()[1].Terminal() {
		t.Errorf("session %+v", s)
	}
	if !in.Panes()[0].Working() || in.Panes()[0].Pane() != "3" {
		t.Errorf("panes %+v", in.Panes())
	}
	if w := in.Windows(); !slices.Equal(w, []string{"", "w2"}) {
		t.Errorf("windows %q", w)
	}
}

func TestEvents(t *testing.T) {
	lines := `{"event":"pane_spawned","pane":5,"by":2}
not json
{"event":"bell","pane":5}
`
	var args []string
	c := &Client{bin: func() string { return "tern" }, stream: func(_ context.Context, _ string, a ...string) (stream, error) {
		args = a
		return stream{out: bufio.NewScanner(strings.NewReader(lines)), wait: func() error {
			return fmt.Errorf("exit status 1: tern events: no Tern is running")
		}}, nil
	}}
	var got []string
	err := c.Events(context.Background(), []string{"pane_spawned", "bell"}, func() { got = append(got, "live") },
		func(ev Event) { got = append(got, ev.Name()+":"+ev.Pane()) })
	if !slices.Equal(args, []string{"events", "--window", "", "--filter", "pane_spawned,bell"}) {
		t.Errorf("args %q", args)
	}
	if !slices.Equal(got, []string{"live", "pane_spawned:5", "bell:5"}) {
		t.Errorf("got %q", got)
	}
	if !errors.Is(err, ErrNotRunning) {
		t.Errorf("end: %v", err)
	}
}

func TestTernStreamHelperProcess(t *testing.T) {
	if !slices.Contains(os.Args, "terncli-stream-helper") {
		return
	}
	_, _ = os.Stdout.WriteString("{\"event\":\"layout_changed\",\"pane\":\"\"}\n")
	_, _ = os.Stdout.WriteString(strings.Repeat("x", (1<<20)+64) + "\n")
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-sigCtx.Done()
}

func TestIDUnmarshalJSON(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`null`, ""},
		{`""`, ""},
		{`0`, "0"},
		{`42`, "42"},
		{`"42"`, "42"},
	} {
		var got jsonID
		if err := json.Unmarshal([]byte(tc.raw), &got); err != nil || got.v != tc.want {
			t.Errorf("Unmarshal(%s) = %q, %v; want %q, nil", tc.raw, got.v, err, tc.want)
		}
	}
	for _, bad := range []string{`"null"`, `"\"5\""`, `"abc"`, `{}`} {
		var got jsonID
		if err := json.Unmarshal([]byte(bad), &got); err == nil {
			t.Errorf("Unmarshal(%s) = %q, want error", bad, got.v)
		}
	}
}

func TestEventsScannerErrorAndEmptyPane(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{
		bin: func() string { return exe },
		stream: func(ctx context.Context, bin string, _ ...string) (stream, error) {
			return startStream(ctx, bin, "-test.run=^TestTernStreamHelperProcess$", "--", "terncli-stream-helper")
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	var got []Event
	err = c.Events(ctx, nil, func() {}, func(ev Event) { got = append(got, ev) })
	if !errors.Is(err, bufio.ErrTooLong) {
		t.Errorf("Events error = %v, want %v", err, bufio.ErrTooLong)
	}
	if want := []Event{{name: "layout_changed", pane: ""}}; !slices.Equal(got, want) {
		t.Errorf("events = %+v, want %+v", got, want)
	}

	nilLive := &Client{
		bin: func() string { return "tern" },
		stream: func(_ context.Context, _ string, _ ...string) (stream, error) {
			return stream{
				out:  bufio.NewScanner(strings.NewReader("{\"event\":\"layout_changed\",\"pane\":\"\"}\n")),
				wait: func() error { return nil },
			}, nil
		},
	}
	if err := nilLive.Events(context.Background(), nil, nil, func(Event) {}); err != nil {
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
		bin: func() string { return "tern" },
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
		done <- c.Events(context.Background(), nil, func() {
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
		bin: func() string { return "tern" },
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
		err := c.Events(context.Background(), nil, func() {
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
