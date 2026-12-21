package node

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/nodeupdate"
	"github.com/nwverse/persona/server/internal/sessionhost"
)

// Each platform hands sessions over at an update's exit in exactly one way: Unix in place at the exec, Windows through
// its supervisor's restart of the new program. Both count as an exit handover.
func TestHandoverPlatformMatchesThisPlatform(t *testing.T) {
	if ResidentHandoverSupported == SpawnHandoverSupported {
		t.Fatalf("ResidentHandoverSupported %v and SpawnHandoverSupported %v: want exactly one", ResidentHandoverSupported, SpawnHandoverSupported)
	}
	if got, want := SpawnHandoverSupported, runtime.GOOS == "windows"; got != want {
		t.Fatalf("SpawnHandoverSupported = %v on %s, want %v", got, runtime.GOOS, want)
	}
	if !handoverPlatformSupported {
		t.Fatalf("%s does not count as a platform that hands over at the exit", runtime.GOOS)
	}
}

// The exit handover has one gate, and everything that tells the hub about it follows it: a platform that hands
// sessions over at the exit and a supervisor that lets runners break away (fail-closed). Open, the node announces
// session_host_v1 only and reports node.info.handover; closed by either condition, it announces no handover
// capability and reports nothing, so the hub keeps the legacy deployment. The legacy node_runner_v1 /
// node_hot_update_v1 names are wire identifiers for older nodes and are never announced by the current node.
func TestRunnerHandoverGateAnnouncesSessionHost(t *testing.T) {
	refused := errors.New("job object forbids breakaway")
	cases := []struct {
		name      string
		platform  bool
		breakaway error
		open      bool
	}{
		{name: "open", platform: true, open: true},
		{name: "no exit handover on this platform", platform: false},
		{name: "supervisor forbids breakaway", platform: true, breakaway: refused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			oldPlatform, oldBreakaway := handoverPlatformSupported, runnerBreakaway
			handoverPlatformSupported = c.platform
			runnerBreakaway = func() error { return c.breakaway }
			t.Cleanup(func() { handoverPlatformSupported, runnerBreakaway = oldPlatform, oldBreakaway })
			withHandoverReport(t, &sessionhost.Report{Update: "u-gate", Generation: 3, Outcome: sessionhost.OutcomeCommitted,
				Before: 1, Reattached: 1, DigestBefore: "sha256:example", DigestAfter: "sha256:example", Missing: []sessionhost.ConvID{}})

			n := &Node{keeperState: newAssistantKeeper(), updater: gateTestUpdater(t)}
			if ok, reason := n.updater.Capability(); !ok {
				t.Fatalf("test updater cannot update: %s", reason)
			}
			if got := runnerHandoverPossible(); got != c.open {
				t.Fatalf("runnerHandoverPossible = %v, want %v", got, c.open)
			}
			caps := n.capabilities()
			if got := slices.Contains(caps, nodeproto.SessionHost); got != c.open {
				t.Fatalf("session_host_v1 announced %v, want %v: %v", got, c.open, caps)
			}
			for _, legacy := range []string{nodeproto.NodeRunner, nodeproto.NodeHotUpdate} {
				if slices.Contains(caps, legacy) {
					t.Fatalf("the current node announced the legacy capability %q: %v", legacy, caps)
				}
			}
			r := n.handoverReport()
			if (r != nil) != c.open {
				t.Fatalf("node.info.handover %+v with the gate open=%v", r, c.open)
			}
			if r != nil && (r.Update != "u-gate" || r.Generation != 3 || !r.Committed()) {
				t.Fatalf("node.info.handover %+v, want the kept report", r)
			}
		})
	}
}

// A node that hands over but cannot take updates (no updater: a node serving one connection) announces no
// session_host_v1 and reports no handover: the hub must never wait for a handover it cannot deploy.
func TestSessionHostNeedsAnUpdater(t *testing.T) {
	oldPlatform, oldBreakaway := handoverPlatformSupported, runnerBreakaway
	handoverPlatformSupported, runnerBreakaway = true, func() error { return nil }
	t.Cleanup(func() { handoverPlatformSupported, runnerBreakaway = oldPlatform, oldBreakaway })
	withHandoverReport(t, &sessionhost.Report{Update: "u-none", Generation: 1, Outcome: sessionhost.OutcomeCommitted})

	for name, n := range map[string]*Node{"no updater": {keeperState: newAssistantKeeper()}, "not resident": {}} {
		caps := n.capabilities()
		if slices.Contains(caps, nodeproto.SessionHost) || slices.Contains(caps, nodeproto.NodeHotUpdate) ||
			slices.Contains(caps, nodeproto.NodeRunner) {
			t.Fatalf("%s: handover capability announced: %v", name, caps)
		}
		if r := n.handoverReport(); r != nil {
			t.Fatalf("%s: node.info.handover %+v", name, r)
		}
	}
}

// The report handed out is a copy: node.info is encoded later, while the next takeover may replace the kept one.
func TestHandoverReportIsACopy(t *testing.T) {
	oldPlatform, oldBreakaway := handoverPlatformSupported, runnerBreakaway
	handoverPlatformSupported, runnerBreakaway = true, func() error { return nil }
	t.Cleanup(func() { handoverPlatformSupported, runnerBreakaway = oldPlatform, oldBreakaway })
	kept := &sessionhost.Report{Update: "u-copy", Generation: 2, Outcome: sessionhost.OutcomeRollbackFailed,
		Missing: []sessionhost.ConvID{"11111111-2222-3333-4444-555555555555"}}
	withHandoverReport(t, kept)

	n := &Node{keeperState: newAssistantKeeper(), updater: gateTestUpdater(t)}
	r := n.handoverReport()
	if r == nil || r == kept || len(r.Missing) != 1 {
		t.Fatalf("report %+v, want a copy of %+v", r, kept)
	}
	r.Missing[0] = "changed"
	r.Generation = 9
	if kept.Missing[0] != "11111111-2222-3333-4444-555555555555" || kept.Generation != 2 {
		t.Fatalf("changing the copy changed the kept report: %+v", kept)
	}
}

// withHandoverReport keeps r as the report of the handover this process took over from, for the test only.
func withHandoverReport(t *testing.T, r *sessionhost.Report) {
	t.Helper()
	runnerHandover.Lock()
	old := runnerHandover.report
	runnerHandover.report = r
	runnerHandover.Unlock()
	t.Cleanup(func() {
		runnerHandover.Lock()
		runnerHandover.report = old
		runnerHandover.Unlock()
	})
}

// gateTestUpdater is a supervised updater over a stand-in executable, which can take updates on every platform.
func gateTestUpdater(t *testing.T) *nodeupdate.Manager {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "persona-node")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return nodeupdate.NewForTest("v1", exe, func(string) {}, nodeupdate.Options{Supervised: true})
}
