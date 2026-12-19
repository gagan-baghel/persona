//go:build unix

package osproc

import (
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/nwverse/persona/server/internal/procinfo"
)

// startSleeper starts a child that waits for SIGKILL and returns its command.
func startSleeper(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exec sleep 30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func TestIdentifyGivesExactStableIdentity(t *testing.T) {
	self := Identify(os.Getpid())
	if self.Start == "" {
		t.Fatal("no exact start time for this process")
	}
	if Identify(os.Getpid()) != self {
		t.Fatalf("identity unstable: %q then %q", self.Start, Identify(os.Getpid()).Start)
	}
	if want := procinfo.StartMark(os.Getpid()); self.Start != want {
		t.Fatalf("Identify().Start = %q, want procinfo.StartMark = %q", self.Start, want)
	}
	// Two processes forked within one tick of the platform's resolution can
	// share a start time (Linux counts 100 per second); identity only has to
	// separate a pid from whatever reuses it much later, never two live ones.
	child := startSleeper(t)
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	if id := Identify(child.Process.Pid); id.Start == "" {
		t.Fatal("no exact start time for a child process")
	}
	if Identify(-1).Start != "" || Identify(0).Start != "" {
		t.Fatal("impossible pid gave an identity")
	}
}

func TestIdentityStillIsAndKillIfStill(t *testing.T) {
	child := startSleeper(t)
	id := Identify(child.Process.Pid)
	if id.Start == "" {
		t.Skip("platform gives no exact start time")
	}
	if !id.StillIs(child.Process.Pid) {
		t.Fatal("running child not recognized as itself")
	}
	// A near miss — the identity of another instance — must not kill.
	changed := Identify(child.Process.Pid)
	changed.Start += "0"
	if err := changed.KillIfStill(child.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(child.Process.Pid, 0); err != nil {
		t.Fatal("mismatched identity killed the child")
	}
	// The recorded identity kills exactly its own process.
	if err := id.KillIfStill(child.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil {
		t.Fatal("child exited successfully instead of being killed")
	}
	if id.StillIs(child.Process.Pid) {
		t.Fatal("exited child still matched its identity")
	}
	if err := id.KillIfStill(child.Process.Pid); err != nil {
		t.Fatalf("killing a gone process: %v", err)
	}
}

func TestProcIdentityCanonicalAndMatches(t *testing.T) {
	for _, tc := range []struct {
		name  string
		a, b  string
		match bool
	}{
		{name: "linux canonical and legacy", a: "linux:253125168", b: "ticks:253125168", match: true},
		{name: "darwin canonical and legacy", a: "darwin:1764780000.42", b: "usec:1764780000000042", match: true},
		{name: "windows canonical and legacy", a: "windows:133444736001234567", b: "ft:1700000000123456700", match: true},
		{name: "different linux ticks", a: "linux:100", b: "ticks:101", match: false},
		{name: "different darwin usec", a: "darwin:10.5", b: "usec:10000006", match: false},
		{name: "cross platform", a: "linux:100", b: "windows:100", match: false},
		{name: "malformed equal strings never match", a: "bogus", b: "bogus", match: false},
		{name: "empty never matches", a: "", b: "", match: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pa, pb := ProcIdentity{Start: tc.a}, ProcIdentity{Start: tc.b}
			if got := pa.Matches(pb); got != tc.match {
				t.Fatalf("Matches(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.match)
			}
			if got := pb.Matches(pa); got != tc.match {
				t.Fatalf("Matches(%q, %q) = %v, want %v", tc.b, tc.a, got, tc.match)
			}
		})
	}
}
