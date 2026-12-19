package host

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestRestartWhileStoppedDoesNotSwallowNextFailure(t *testing.T) {
	oldThresh, oldFirst := CrashBreakerThreshold, RestartFirst
	CrashBreakerThreshold = 1
	RestartFirst = 20 * time.Millisecond
	t.Cleanup(func() {
		CrashBreakerThreshold, RestartFirst = oldThresh, oldFirst
	})

	synctest.Test(t, func(t *testing.T) {
		var attempts atomic.Int32
		secondEntered := make(chan struct{})
		o := &observed{}

		p := Start(context.Background(), Spec{
			ID:      "demo",
			Name:    "Demo",
			RPC:     true,
			OnCall:  true,
			Observe: o,
			Check: func(ctx context.Context) error {
				if attempts.Add(1) == 1 {
					return errors.New("startup boom")
				}
				close(secondEntered)
				<-ctx.Done()
				return ctx.Err()
			},
			Logf: t.Logf,
		})
		defer p.Stop()

		synctest.Wait()
		if st, _ := p.Status(); st != StateStopped {
			t.Fatalf("initial state = %s, want %s", st, StateStopped)
		}

		// Calling Restart while idle/stopped must not leave stale restarting or resetCh state
		// that would later swallow a real crash or bypass the circuit breaker.
		p.Restart()
		synctest.Wait()
		if got := attempts.Load(); got != 0 {
			t.Fatalf("attempts while stopped after Restart = %d, want 0", got)
		}

		release := p.Hold()
		defer release()
		synctest.Wait()

		if got := attempts.Load(); got != 1 {
			t.Fatalf("attempts after first failure = %d, want 1 (stale Restart swallowed crash or bypassed breaker)", got)
		}
		st, why := p.Status()
		if st != StateError || !strings.Contains(why, "auto-restart paused") {
			t.Fatalf("status after first failure = (%s, %q), want StateError with auto-restart paused", st, why)
		}
		rh := p.RestartHealth()
		if !rh.Paused() || rh.RecentCrashes() != 1 {
			t.Fatalf("RestartHealth after first failure = %+v, want paused with 1 recent crash", rh)
		}
		_, runs, _ := o.snapshot()
		if !slices.ContainsFunc(runs, func(r string) bool { return strings.HasPrefix(r, RunExit+" ") }) {
			t.Fatalf("expected RunExit to be recorded for first failure, got runs=%q", runs)
		}

		// Manual Restart while paused must still clear the breaker and launch attempt 2 immediately.
		p.Restart()
		synctest.Wait()
		select {
		case <-secondEntered:
		default:
			t.Fatal("manual Restart while paused did not start a fresh run")
		}
		if rh2 := p.RestartHealth(); rh2.Paused() || rh2.RecentCrashes() != 0 {
			t.Fatalf("RestartHealth after manual Restart = %+v, want cleared", rh2)
		}
	})
}

func TestRestartCancelsInFlightCheckAndStartsFreshRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var attempts atomic.Int32
		firstEntered := make(chan struct{})
		secondEntered := make(chan struct{})
		o := &observed{}

		p := Start(context.Background(), Spec{
			ID:      "demo",
			Name:    "Demo",
			Startup: true,
			RPC:     true,
			Observe: o,
			Check: func(ctx context.Context) error {
				switch attempts.Add(1) {
				case 1:
					close(firstEntered)
					<-ctx.Done()
					return ctx.Err()
				case 2:
					close(secondEntered)
					<-ctx.Done()
					return ctx.Err()
				default:
					<-ctx.Done()
					return ctx.Err()
				}
			},
			Logf: t.Logf,
		})
		defer p.Stop()

		synctest.Wait()
		select {
		case <-firstEntered:
		default:
			t.Fatal("first Check attempt did not start")
		}

		p.Restart()
		synctest.Wait()

		select {
		case <-secondEntered:
		default:
			t.Fatal("Restart did not cancel blocked Check and start a fresh run")
		}
		if rh := p.RestartHealth(); rh.RecentCrashes() != 0 || rh.Paused() {
			t.Fatalf("manual Restart during Check recorded failure health: %+v", rh)
		}
		_, runs, _ := o.snapshot()
		if slices.ContainsFunc(runs, func(r string) bool { return strings.HasPrefix(r, RunExit+" ") }) {
			t.Fatalf("manual Restart during Check should not emit RunExit: runs=%q", runs)
		}
	})
}

type exitNotifyObserver struct {
	observed
	exitCh chan string
}

func (o *exitNotifyObserver) Run(event, detail string) {
	o.observed.Run(event, detail)
	if event == RunExit {
		select {
		case o.exitCh <- detail:
		default:
		}
	}
}

func TestRestartCancelsHungInitializeAndStartsFreshRun(t *testing.T) {
	dir, err := os.MkdirTemp("", "hst")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	sock := filepath.Join(dir, "rpc.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	var connCount atomic.Int32
	initHung := make(chan struct{})
	var secondConnMu sync.Mutex
	var secondConn net.Conn
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n := connCount.Add(1)
			go func(conn net.Conn, attempt int32) {
				defer conn.Close()
				if attempt == 1 {
					peer := rpc.New("hung", conn)
					peer.OnRequest = func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
						if method == extension.MInitialize {
							close(initHung)
							<-ctx.Done()
							return nil, ctx.Err()
						}
						return nil, errors.New("unexpected")
					}
					_ = peer.Serve(context.Background(), conn)
					return
				}
				if attempt == 2 {
					secondConnMu.Lock()
					secondConn = conn
					secondConnMu.Unlock()
				}
				_ = serve.Serve(context.Background(), conn, conn, demo())
			}(c, n)
		}
	}()

	o := &exitNotifyObserver{exitCh: make(chan string, 1)}
	s := spec(t, "")
	s.Command, s.RPCSocket, s.Startup, s.Observe = "", sock, true, o
	p := Start(context.Background(), s)
	defer func() {
		p.Stop()
		_ = ln.Close()
		<-serverDone
	}()

	select {
	case <-initHung:
	case <-time.After(5 * time.Second):
		t.Fatal("first attempt never reached initialize")
	}

	// Restart while initialize is hung must abort it immediately rather than waiting ReadyWithin (30s).
	p.Restart()

	waitCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := p.Wait(waitCtx); err != nil {
		t.Fatalf("Wait after Restart during hung initialize failed: %v", err)
	}

	var got map[string]any
	if err := p.Call(context.Background(), "demo.echo", map[string]any{"ok": true}, &got); err != nil || got["ok"] != true {
		t.Fatalf("Call after fresh run failed: got=%v err=%v", got, err)
	}

	// Verify no stale restarting flag remained on the healthy second run: dropping the peer
	// must be observed as a real RunExit rather than swallowed as a manual restart.
	secondConnMu.Lock()
	c2 := secondConn
	secondConnMu.Unlock()
	if c2 == nil {
		t.Fatal("missing second connection")
	}
	_ = c2.Close()

	select {
	case <-o.exitCh:
	case <-time.After(3 * time.Second):
		_, runs, _ := o.snapshot()
		t.Fatalf("disconnect after Restart was swallowed (no RunExit): runs=%q", runs)
	}
}
