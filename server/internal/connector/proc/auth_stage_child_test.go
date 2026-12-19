package proc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestSetAuthRejectionDoesNotPoisonReplay(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	curAuth := serve.AuthSource{}
	curOpts := json.RawMessage(`{"ci":"mine"}`)
	var replayedAuth []string
	var replayedOpts []string

	peer := pipedProgram(t, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case serve.MAuthSet:
			var a serve.AuthSource
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if a.Machine == "bad-machine" {
				return nil, &rpc.Error{Code: serve.CodeNoMachine, Message: "no such machine"}
			}
			mu.Lock()
			curAuth = a
			mu.Unlock()
			return serve.AuthView{Source: a.Source, Machine: a.Machine}, nil
		case serve.MOptionsSet:
			var p serve.OptionsParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			mu.Lock()
			curOpts = append(json.RawMessage(nil), p.Options...)
			mu.Unlock()
			return struct{}{}, nil
		case serve.MOptionsGet:
			mu.Lock()
			out := append(json.RawMessage(nil), curOpts...)
			mu.Unlock()
			return serve.OptionsResult{Options: out}, nil
		}
		return struct{}{}, nil
	})

	c := New(Config{
		ID:       "github",
		Name:     "GitHub",
		Manifest: (&settingsProgram{}).Manifest(),
	})
	c.mu.Lock()
	c.peer = peer
	c.mu.Unlock()

	if _, err := c.SetAuth(ctx, serve.AuthSource{Source: "machine", Machine: "m1"}); err != nil {
		t.Fatalf("initial SetAuth: %v", err)
	}
	if err := c.SetOptions(json.RawMessage(`{"ci":"all"}`)); err != nil {
		t.Fatalf("initial SetOptions: %v", err)
	}

	// Rejected SetAuth must not overwrite c.auth or wedge future startup replays.
	if _, err := c.SetAuth(ctx, serve.AuthSource{Source: "machine", Machine: "bad-machine"}); err == nil {
		t.Fatal("expected bad-machine SetAuth to fail")
	}

	c.mu.Lock()
	c.sent = false
	c.mu.Unlock()

	c.syncOptions(ctx, func(method string, params, out any) error {
		switch method {
		case serve.MAuthSet:
			a := params.(*serve.AuthSource)
			replayedAuth = append(replayedAuth, a.Machine)
			if a.Machine == "bad-machine" {
				return &rpc.Error{Code: serve.CodeNoMachine, Message: "no such machine"}
			}
			return nil
		case serve.MOptionsSet:
			replayedOpts = append(replayedOpts, string(params.(serve.OptionsParams).Options))
			return nil
		case serve.MOptionsGet:
			out.(*serve.OptionsResult).Options = json.RawMessage(`{"ci":"all"}`)
			return nil
		}
		return nil
	})

	if !slices.Equal(replayedAuth, []string{"m1"}) {
		t.Fatalf("replayed auth = %v, want [m1] (rejected auth poisoned replay)", replayedAuth)
	}
	if !slices.Equal(replayedOpts, []string{`{"ci":"all"}`}) {
		t.Fatalf("replayed options = %v, want [{\"ci\":\"all\"}]", replayedOpts)
	}
	c.mu.Lock()
	sent := c.sent
	c.mu.Unlock()
	if !sent {
		t.Fatal("syncOptions did not complete and mark sent=true after rejected SetAuth")
	}
	mu.Lock()
	gotMachine := curAuth.Machine
	mu.Unlock()
	if gotMachine != "m1" {
		t.Fatalf("running program auth machine = %q, want m1", gotMachine)
	}
}

func TestSetAuthSerializesWithSyncOptions(t *testing.T) {
	ctx := context.Background()
	m1Entered := make(chan struct{})
	releaseM1 := make(chan struct{})
	var releaseOnce sync.Once
	unblockM1 := func() { releaseOnce.Do(func() { close(releaseM1) }) }
	defer unblockM1()

	var m1InFlight atomic.Bool
	var concurrent atomic.Bool
	var mu sync.Mutex
	var applied []string

	peer := pipedProgram(t, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case serve.MAuthSet:
			var a serve.AuthSource
			if err := json.Unmarshal(raw, &a); err != nil {
				return nil, err
			}
			if a.Machine == "m1" {
				m1InFlight.Store(true)
				close(m1Entered)
				<-releaseM1
				mu.Lock()
				applied = append(applied, a.Machine)
				mu.Unlock()
				m1InFlight.Store(false)
			} else {
				if m1InFlight.Load() {
					concurrent.Store(true)
				}
				mu.Lock()
				applied = append(applied, a.Machine)
				mu.Unlock()
			}
			return serve.AuthView{Source: a.Source, Machine: a.Machine}, nil
		case serve.MOptionsGet:
			return serve.OptionsResult{Options: json.RawMessage(`{"ci":"mine"}`)}, nil
		}
		return struct{}{}, nil
	})

	c := New(Config{
		ID:       "github",
		Name:     "GitHub",
		Manifest: (&settingsProgram{}).Manifest(),
	})
	m1 := serve.AuthSource{Source: "machine", Machine: "m1"}
	c.mu.Lock()
	c.peer = peer
	c.auth = &m1
	c.sent = false
	c.mu.Unlock()

	syncDone := make(chan struct{})
	go func() {
		defer close(syncDone)
		c.syncOptions(ctx, func(method string, params, out any) error {
			return peer.Call(ctx, method, params, out)
		})
	}()

	select {
	case <-m1Entered:
	case <-time.After(5 * time.Second):
		t.Fatal("syncOptions did not start auth.set(m1)")
	}

	setDone := make(chan error, 1)
	go func() {
		_, err := c.SetAuth(ctx, serve.AuthSource{Source: "machine", Machine: "m2"})
		setDone <- err
	}()

	// Wait briefly to detect whether SetAuth bypasses optionsEdit while syncOptions is mid-RPC.
	probe := time.NewTimer(50 * time.Millisecond)
	defer probe.Stop()
	select {
	case err := <-setDone:
		unblockM1()
		<-syncDone
		t.Fatalf("SetAuth returned (%v) while syncOptions still held optionsEdit; applied=%v concurrent=%v", err, applied, concurrent.Load())
	case <-probe.C:
	}

	unblockM1()
	select {
	case <-syncDone:
	case <-time.After(5 * time.Second):
		t.Fatal("syncOptions did not finish")
	}
	select {
	case err := <-setDone:
		if err != nil {
			t.Fatalf("SetAuth(m2): %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SetAuth(m2) did not finish")
	}

	if concurrent.Load() {
		t.Fatal("SetAuth ran concurrently with syncOptions auth.set")
	}
	mu.Lock()
	got := slices.Clone(applied)
	mu.Unlock()
	if !slices.Equal(got, []string{"m1", "m2"}) {
		t.Fatalf("applied auth order = %v, want [m1 m2]", got)
	}
}

func TestSetAuthAcrossGenerationChangeClearsSentForReplay(t *testing.T) {
	ctx := context.Background()
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()

	peer := pipedProgram(t, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		if method == serve.MAuthSet {
			close(entered)
			<-release
			var a serve.AuthSource
			_ = json.Unmarshal(raw, &a)
			return serve.AuthView{Source: a.Source, Machine: a.Machine}, nil
		}
		return struct{}{}, nil
	})

	c := New(Config{ID: "github", Name: "GitHub", Manifest: (&settingsProgram{}).Manifest()})
	c.mu.Lock()
	c.peer = peer
	c.sent = true
	c.gen = 1
	c.mu.Unlock()

	done := make(chan error, 1)
	go func() {
		_, err := c.SetAuth(ctx, serve.AuthSource{Source: "machine", Machine: "m2"})
		done <- err
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("SetAuth did not reach peer")
	}

	// Simulate the connector cycling to a new generation while SetAuth is still in flight.
	c.mu.Lock()
	c.gen = 2
	c.mu.Unlock()
	unblock()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("SetAuth: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("SetAuth did not return")
	}

	c.mu.Lock()
	sent, auth := c.sent, c.auth
	c.mu.Unlock()
	if auth == nil || auth.Machine != "m2" {
		t.Fatalf("c.auth = %+v, want machine m2", auth)
	}
	if sent {
		t.Fatal("c.sent remained true after generation changed during SetAuth")
	}
}

func TestStageOptionsDiscardAfterRestartRestoresCurrentRunAndAvoidsNull(t *testing.T) {
	t.Run("discard after restart uses current run and generation", func(t *testing.T) {
		p1 := &settingsProgram{}
		_ = p1.SetOptions(json.RawMessage(`{"ci":"all"}`))
		p2 := &settingsProgram{}
		_ = p2.SetOptions(json.RawMessage(`{"ci":"next"}`))

		serveOpts := func(p *settingsProgram) rpc.Handler {
			return func(_ context.Context, method string, raw json.RawMessage) (any, error) {
				switch method {
				case serve.MOptionsSet:
					var in serve.OptionsParams
					if err := json.Unmarshal(raw, &in); err != nil {
						return nil, err
					}
					return struct{}{}, p.SetOptions(in.Options)
				case serve.MOptionsGet:
					return serve.OptionsResult{Options: p.Options()}, nil
				}
				return nil, fmt.Errorf("unexpected %s", method)
			}
		}

		c := New(Config{ID: "example", Name: "Example", Manifest: p1.Manifest()})
		_, stop1 := c.hold(context.Background())
		c.mu.Lock()
		c.peer = pipedProgram(t, serveOpts(p1))
		c.options = json.RawMessage(`{"ci":"all"}`)
		c.sent = true
		c.gen = 1
		c.mu.Unlock()

		_, _, discard, err := c.StageOptions(json.RawMessage(`{"ci":"next"}`))
		if err != nil {
			stop1()
			t.Fatalf("StageOptions: %v", err)
		}

		// Run 1 stops and Run 2 starts before DB commit fails and discard() runs.
		stop1()
		_, stop2 := c.hold(context.Background())
		defer stop2()
		c.mu.Lock()
		c.peer = pipedProgram(t, serveOpts(p2))
		c.gen = 2
		c.sent = false
		c.mu.Unlock()

		if err := discard(); err != nil {
			t.Fatalf("discard after restart: %v", err)
		}
		if got := string(p2.Options()); got != `{"ci":"all"}` {
			t.Fatalf("restarted program options = %s, want {\"ci\":\"all\"}", got)
		}
		c.mu.Lock()
		sent, opts := c.sent, string(c.options)
		c.mu.Unlock()
		if !sent || opts != `{"ci":"all"}` {
			t.Fatalf("after discard: sent=%v options=%s, want sent=true options={\"ci\":\"all\"}", sent, opts)
		}
	})

	t.Run("discard with empty prior options does not send null", func(t *testing.T) {
		var sawNull atomic.Bool
		var setCount atomic.Int32
		peer := pipedProgram(t, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			switch method {
			case serve.MOptionsGet:
				return serve.OptionsResult{}, nil
			case serve.MOptionsSet:
				setCount.Add(1)
				var in serve.OptionsParams
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
				if len(in.Options) == 0 || string(in.Options) == "null" {
					sawNull.Store(true)
					return nil, errors.New("null options rejected")
				}
				return struct{}{}, nil
			}
			return struct{}{}, nil
		})

		c := New(Config{ID: "example", Name: "Example", Manifest: (&settingsProgram{}).Manifest()})
		c.mu.Lock()
		c.peer = peer
		c.mu.Unlock()

		_, _, discard, err := c.StageOptions(json.RawMessage(`{"ci":"next"}`))
		if err != nil {
			t.Fatalf("StageOptions: %v", err)
		}
		if err := discard(); err != nil {
			t.Fatalf("discard with empty prior options returned error: %v", err)
		}
		if sawNull.Load() {
			t.Fatal("discard sent null options to options.set")
		}
		if got := setCount.Load(); got != 1 {
			t.Fatalf("options.set calls = %d, want 1", got)
		}
	})
}

func TestChildStopDrainsPipesAndRunCancelDuringBackoffSetsStopped(t *testing.T) {
	t.Run("child stop drains stderr and joins readers", func(t *testing.T) {
		inLogf := make(chan struct{})
		releaseLogf := make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		unblockLogf := func() { releaseOnce.Do(func() { close(releaseLogf) }) }
		defer unblockLogf()
		var loggedAfterStop atomic.Bool
		var stopped atomic.Bool

		cfg := program(t, &memSecrets{data: []byte("example session")}, "PERSONA_PROC_KIND=loud")
		cfg.Logf = func(format string, args ...any) {
			line := fmt.Sprintf(format, args...)
			if strings.HasSuffix(line, ": after the long line") {
				enterOnce.Do(func() { close(inLogf) })
				<-releaseLogf
				if stopped.Load() {
					loggedAfterStop.Store(true)
				}
			}
		}
		c := New(cfg)
		ch, err := c.spawn(context.Background())
		if err != nil {
			t.Fatalf("spawn: %v", err)
		}
		select {
		case <-inLogf:
		case <-time.After(5 * time.Second):
			t.Fatal("logLines did not reach final line")
		}

		// Close stdin and wait for stdout EOF so the child has already exited before ch.stop runs.
		_ = ch.stdin.Close()
		select {
		case <-ch.peer.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("child did not exit after stdin close")
		}

		stopDone := make(chan struct{})
		go func() {
			defer close(stopDone)
			ch.stop()
			stopped.Store(true)
		}()

		probe := time.NewTimer(50 * time.Millisecond)
		defer probe.Stop()
		select {
		case <-stopDone:
			unblockLogf()
			t.Fatal("child.stop returned while logLines goroutine was still active")
		case <-probe.C:
		}

		unblockLogf()
		select {
		case <-stopDone:
		case <-time.After(5 * time.Second):
			t.Fatal("child.stop did not finish after logLines completed")
		}
		if loggedAfterStop.Load() {
			t.Fatal("logLines continued executing after child.stop returned")
		}
	})

	t.Run("Run canceled during restart backoff sets stopped status", func(t *testing.T) {
		backingOff := make(chan struct{})
		var once sync.Once
		c := New(Config{
			ID:   "missing",
			Name: "Example",
			Path: filepath.Join(t.TempDir(), "does-not-exist"),
			Logf: func(format string, args ...any) {
				if strings.Contains(fmt.Sprintf(format, args...), "again in") {
					once.Do(func() { close(backingOff) })
				}
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			c.Run(ctx)
		}()

		select {
		case <-backingOff:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("Run did not enter restart backoff")
		}
		cancel()

		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not exit on cancel during backoff")
		}
		if st := c.Status(context.Background()); st.State != connector.StateError || st.Error != "Example 已停止" {
			t.Fatalf("Status after cancel during backoff = %+v, want Error=%q", st, "Example 已停止")
		}
	})
}
