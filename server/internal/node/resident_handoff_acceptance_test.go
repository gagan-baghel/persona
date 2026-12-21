package node

import (
	"context"
	"errors"
	"os/exec"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type handoffTrackingWriteCloser struct{ closes atomic.Int32 }

func (w *handoffTrackingWriteCloser) Write(p []byte) (int, error) { return len(p), nil }
func (w *handoffTrackingWriteCloser) Close() error {
	w.closes.Add(1)
	return nil
}

// Prepare contract: drains admitted RPCs and pauses admission, but never waits for a busy assistant turn or a
// background task — runner-hosted sessions are handed over mid-turn by the exit state machine. A busy process
// without a runner is not handover-capable and is reaped by Prepare's final stopAndWait; the wait itself must not
// block on its busy state.
func TestResidentReloadPrepareDoesNotWaitForBusyAssistant(t *testing.T) {
	r := &ResidentReload{}
	n := assistantNode(t)
	n.SetResidentReload(r)
	const id = "11111111-2222-3333-4444-555555555555"
	stdin := &handoffTrackingWriteCloser{}
	p := &assistantProc{id: id, agent: "claude", busy: true, exited: make(chan struct{}), stdin: stdin, cmd: &exec.Cmd{}}
	n.processes.Register(id, "", p)
	liveAssistants.Store(p, struct{}{})
	t.Cleanup(func() { liveAssistants.Delete(p) })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	prepared := make(chan error, 1)
	go func() { prepared <- r.Prepare(ctx) }()
	select {
	case err := <-prepared:
		if err != nil {
			t.Fatalf("Prepare with a busy assistant: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Prepare waited for a busy assistant turn; busy sessions are handed over instead")
	}
	if stdin.closes.Load() == 0 {
		t.Error("the non-hosted busy process was not reaped by Prepare")
	}
	var coded *rpc.Error
	if _, err := r.enter(); !errors.As(err, &coded) || coded.Code != nodeproto.CodeRestarting {
		t.Fatalf("new RPC after Prepare = %v, want %s", err, nodeproto.CodeRestarting)
	}
}

// SetGrace(0) keeps the documented indefinite natural-drain contract: Prepare must not return while an admitted
// RPC is in flight (the legacy deployment path commits with handoff_grace_seconds=0), and must return promptly
// once that RPC finishes.
func TestResidentReloadZeroGraceWaitsForAdmittedRPC(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &ResidentReload{}
		r.SetGrace(0)
		finishRPC, err := r.enter()
		if err != nil {
			t.Fatal(err)
		}
		prepared := make(chan error, 1)
		go func() { prepared <- r.Prepare(context.Background()) }()
		synctest.Wait() // let Prepare reach its wait with the RPC admitted
		select {
		case err := <-prepared:
			t.Fatalf("Prepare returned under SetGrace(0) while an admitted RPC was in flight: %v", err)
		default:
		}
		finishRPC()
		synctest.Wait()
		select {
		case err := <-prepared:
			if err != nil {
				t.Fatalf("Prepare after the admitted RPC drained: %v", err)
			}
		default:
			t.Fatal("Prepare did not return after the admitted RPC finished under SetGrace(0)")
		}
		if _, err := r.enter(); err == nil {
			t.Fatal("new RPC admitted after Prepare paused admission")
		}
	})
}

func TestSessionsListUpdateHandoffControlsHeadlessAdmission(t *testing.T) {
	n := assistantNode(t)
	r := &ResidentReload{}
	n.SetResidentReload(r)
	if _, err := request(t, n, "sessions.list", map[string]any{"update_handoff": true}); err != nil {
		t.Fatal(err)
	}
	done, err := r.enter()
	if err != nil {
		t.Fatalf("headless handoff blocked an unrelated RPC: %v", err)
	}
	done()
	if err := r.enterHeadless(); err == nil {
		t.Fatal("headless handoff admitted a new turn")
	} else {
		var coded *rpc.Error
		if !errors.As(err, &coded) || coded.Code != nodeproto.CodeRestarting {
			t.Fatalf("wrong headless refusal: %v", err)
		}
	}
	if _, err := request(t, n, "sessions.list", map[string]any{"update_handoff": false}); err != nil {
		t.Fatal(err)
	}
	if err := r.enterHeadless(); err != nil {
		t.Fatalf("clearing handoff did not restore headless admission: %v", err)
	}
}

func TestResidentReloadNaturalIdleSkipsHandoffWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &ResidentReload{}
		started := time.Now()
		prepared := make(chan error, 1)
		go func() { prepared <- r.Prepare(context.Background()) }()
		select {
		case err := <-prepared:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(time.Second):
			t.Fatal("a naturally idle resident waited for the handoff grace")
		}
		if elapsed := time.Since(started); elapsed >= time.Hour {
			t.Fatalf("the natural-idle fast path waited for the grace: %s", elapsed)
		}
	})
}
