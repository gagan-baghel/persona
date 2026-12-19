//go:build !windows

package noderunner

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
)

// A child that closes its stdin and then ends, as a CLI that fails at start does: the input sent meanwhile cannot be
// written, and the runner says nothing about it, so what the child printed and its exit reach the controller in
// order. An error sent for the input used to overtake them, and the node stops reading at the first error (#25596).
func TestInputToAnEndingChildLeavesItsOutputAndExit(t *testing.T) {
	m, done, _ := startHostOptions(t, Options{command: []string{"/bin/sh", "-c",
		`exec 0<&-; echo "why it stopped" >&2; sleep 0.3; exit 1`}})
	c := dial(t, m, 0)
	if e := next(t, c); e.Type != runnerproto.EventOutput || e.Stream != "stderr" || string(e.Data) != "why it stopped" {
		t.Fatalf("first event %+v, want the child's stderr line", e)
	}
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("hello\n")})
	if e := next(t, c); e.Type != runnerproto.EventExit || e.ExitCode != 1 {
		t.Fatalf("after the input the child could not take: %+v, want its exit", e)
	}
	waitExit(t, done)
}

// A child that closed its stdin and lives on cannot take input: that is still an error for the controller.
func TestInputToALiveChildWithoutStdinIsAnError(t *testing.T) {
	m, done, _ := startHostOptions(t, Options{inputGrace: 100 * time.Millisecond, command: []string{"/bin/sh", "-c",
		`exec 0<&-; echo ready; exec sleep 600`}})
	c := dial(t, m, 0)
	if e := next(t, c); e.Type != runnerproto.EventOutput || string(e.Data) != "ready" {
		t.Fatalf("first event %+v", e)
	}
	send(t, c, runnerproto.Request{Type: runnerproto.RequestInput, Data: []byte("hello\n")})
	if e := next(t, c); e.Type != runnerproto.EventError || e.Message == "" {
		t.Fatalf("after the input the child could not take: %+v, want an error", e)
	}
	send(t, c, runnerproto.Request{Type: runnerproto.RequestSignal, Signal: "kill"})
	for e := next(t, c); e.Type != runnerproto.EventExit; e = next(t, c) {
	}
	waitExit(t, done)
}
