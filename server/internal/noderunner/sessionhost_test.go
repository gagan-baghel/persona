//go:build !windows

package noderunner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
	"github.com/nwverse/persona/server/internal/sessionhost"
)

// A numbered input reaches the child once: a replay at or below the last one written is dropped, an unnumbered one is
// always written, and a controller that attaches later learns the watermark from the ready answer.
func TestInputSequencesReachTheChildOnce(t *testing.T) {
	m, _, _ := startHost(t, 0)
	c := dial(t, m, 0)
	if c.InSeq() != 0 {
		t.Fatalf("watermark of a new runner: %d", c.InSeq())
	}
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Seq: 1, Data: []byte("one\n")})
	if e := next(t, c); e.Seq != 1 || string(e.Data) != "one" {
		t.Fatalf("first input: %+v", e)
	}
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Seq: 1, Data: []byte("replayed\n")})
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Seq: 2, Data: []byte("two\n")})
	if e := next(t, c); e.Seq != 2 || string(e.Data) != "two" {
		t.Fatalf("a replayed input reached the child: %+v", e)
	}
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("free\n")})
	if e := next(t, c); e.Seq != 3 || string(e.Data) != "free" {
		t.Fatalf("an unnumbered input: %+v", e)
	}
	c.Close()

	again := dial(t, m, 3)
	if again.InSeq() != 2 {
		t.Fatalf("watermark after a reattach: %d, want 2", again.InSeq())
	}
	send(t, again, runnerproto.Request{Type: runnerproto.RequestInput, Seq: 2, Data: []byte("replayed\n")})
	send(t, again, runnerproto.Request{Type: runnerproto.RequestInput, Seq: 3, Data: []byte("three\n")})
	if e := next(t, again); e.Seq != 4 || string(e.Data) != "three" {
		t.Fatalf("after the reattach: %+v", e)
	}
}

// List and Probe read the runners from disk without taking their controller: a running session, then, once its child
// exited and its runner ended, a finished one with the runner's exit evidence, until Reclaim removes it.
func TestListProbeAndExitEvidence(t *testing.T) {
	m, done, _ := startHost(t, 0)
	dir := filepath.Dir(filepath.Dir(filepath.Dir(m.Socket)))
	ctx := context.Background()
	c := dial(t, m, 0)

	list, err := List(ctx, dir)
	if err != nil || len(list) != 1 {
		t.Fatalf("list %+v (%v)", list, err)
	}
	h := list[0]
	if h.Conv != "test" || h.HostImpl != sessionhost.ImplNodeRunner || h.Phase != sessionhost.PhaseRunning || h.HostPID != m.PID || h.ChildPID != m.ChildPID || h.ChildStart != m.ChildStartTime {
		t.Fatalf("running session %+v, metadata %+v", h, m)
	}
	health, err := Probe(ctx, dir, "test")
	if err != nil || !health.Alive || health.Exited || health.ChildPID != m.ChildPID {
		t.Fatalf("probe of a running session %+v (%v)", health, err)
	}
	if health, err := Probe(ctx, dir, "absent"); err != nil || health.Alive || health.Exited {
		t.Fatalf("probe of a session nobody holds %+v (%v)", health, err)
	}
	// Probe and List never took the controller: the attached client still gets the output.
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Seq: 1, Data: []byte("last\nquit\n")})
	if e := next(t, c); e.Seq != 1 || string(e.Data) != "last" {
		t.Fatalf("output after the probes: %+v", e)
	}
	waitExit(t, done)

	ended := filepath.Join(dir, "run", "runners", "test.ended")
	if fi, err := os.Stat(ended); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("exit evidence %v (%v)", fi, err)
	}
	health, err = Probe(ctx, dir, "test")
	if err != nil || health.Alive || !health.Exited || health.ChildPID != m.ChildPID || health.OutSeq != 1 || health.InSeq != 1 {
		t.Fatalf("probe of a finished session %+v (%v)", health, err)
	}
	list, err = List(ctx, dir)
	if err != nil || len(list) != 1 || list[0].Phase != sessionhost.PhaseFinished || list[0].HostPID != m.PID {
		t.Fatalf("finished session listed %+v (%v)", list, err)
	}
	if r, err := Reclaim(ctx, dir, "test"); err != nil || r != ReclaimStale {
		t.Fatalf("reclaim %q (%v)", r, err)
	}
	if _, err := os.Stat(ended); !os.IsNotExist(err) {
		t.Fatalf("exit evidence kept by Reclaim: %v", err)
	}
	if list, err := List(ctx, dir); err != nil || len(list) != 0 {
		t.Fatalf("listed after Reclaim %+v (%v)", list, err)
	}
}
