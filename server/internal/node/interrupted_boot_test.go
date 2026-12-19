package node

import (
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The pane every fixture here runs its claude in, as herdr names it and as the claude's environment does.
const restartPane = "w1:p1"

// restartedNode is a node that has just started beside a herdr the restart did not touch. Persona started session
// sidA in restartPane two hours before this node ran, and the node before this one saw it running a minute before
// (#25955). Nothing is said of herdr or of the claude's process yet: each test says what this node can read of them.
func restartedNode(t *testing.T) (*Node, *fakeHerdr, string) {
	t.Helper()
	n, f, home := herdrNode(t)
	n.bootAt = time.Now().UTC()
	n.state.Sessions[sidA] = sessionState{Launcher: "claude", Cwd: home, Pane: restartPane,
		StartedAt: n.bootAt.Add(-2 * time.Hour), RanAt: n.bootAt.Add(-time.Minute).Unix()}
	bgTranscript(t, home, home, sidA, "deploy")
	return n, f, home
}

// herdrSilent: herdr answers neither its snapshot nor its agents list, as when the first calls after a start time out.
func herdrSilent(f *fakeHerdr) {
	for _, method := range []string{"session.snapshot", "agent.list"} {
		f.reply(method, herdrFail{Code: "unavailable", Message: "not ready"})
	}
}

// herdrShows answers herdr's snapshot with restartPane open, running the claude of sidA when detected.
func herdrShows(f *fakeHerdr, home string, detected bool) {
	a := claudeAgent(sidA, proto.StatusWorking, restartPane, "w1:t1", "w1", home, "deploy")
	agents := []any{a}
	if !detected {
		agents = nil // herdr's foreground detection is on a tool the claude runs, not on the claude (#1641)
	}
	f.reply("session.snapshot", snapshot([]any{map[string]any{"workspace_id": "w1", "label": "repo", "number": 1}},
		[]any{map[string]any{"tab_id": "w1:t1", "workspace_id": "w1", "label": "deploy", "number": 1}}, agents,
		[]any{map[string]any{"pane_id": restartPane, "tab_id": "w1:t1", "workspace_id": "w1", "cwd": home}}))
}

// claudeInRestartPane: the claude of sidA is this test's process, in restartPane by its environment.
func claudeInRestartPane(t *testing.T, home string) {
	t.Helper()
	writeOutsideClaude(t, home, sidA, "cli", "busy", nil, nil)
	old := paneEnvOfPID
	paneEnvOfPID = func(pid int) map[string]string {
		if pid == os.Getpid() {
			return map[string]string{herdrPaneEnv: restartPane}
		}
		return nil
	}
	t.Cleanup(func() { paneEnvOfPID = old })
}

func restartRow(t *testing.T, n *Node, list []proto.Session) proto.Session {
	t.Helper()
	s, ok := byID(list)[sidA]
	if !ok {
		t.Fatalf("session %s is not listed", sidA)
	}
	return s
}

// notInterrupted: the row is not shown as cut off by the restart and no stop cause was recorded for it.
func notInterrupted(t *testing.T, n *Node, list []proto.Session, when string) {
	t.Helper()
	if s := restartRow(t, n, list); s.Status == proto.StatusInterrupted {
		t.Errorf("%s: listed as interrupted", when)
	}
	if cause := n.stopCause(sidA); cause != proto.StopUnknown {
		t.Errorf("%s: stop cause %q recorded for an Agent nothing saw stop", when, cause)
	}
}

// A node restart leaves herdr and the Agents in its panes running. Until herdr has answered this node once, a session
// that is in no live list has not been looked for where it runs: it is not interrupted and no stop cause is recorded,
// in a list built from what the node holds (a push) as in one that asked herdr and got no answer (sessions.list). Once
// herdr answers with the pane running it, the row is the running Agent's (#25955).
func TestRestartWaitsForThePanesHostBeforeMarkingInterrupted(t *testing.T) {
	n, f, home := restartedNode(t)
	herdrSilent(f)

	notInterrupted(t, n, cachedSessions(n), "a list before herdr was asked")
	notInterrupted(t, n, listSessions(t, n), "a list herdr did not answer")

	herdrShows(f, home, true)
	list := listSessions(t, n)
	notInterrupted(t, n, list, "once herdr answered")
	if s := restartRow(t, n, list); s.Status != proto.StatusWorking || s.PaneID != restartPane {
		t.Fatalf("once herdr answered: status %q in pane %q, want the working Agent in %s", s.Status, s.PaneID, restartPane)
	}
}

// herdr answers, with the pane but without its claude: its detection is on a tool the claude runs, and the node that
// knew the pane's claude is gone (claudeGraceAgents keeps one only from its own last list). The claude's process still
// has the session open, so the restart did not stop it (#25955).
func TestRestartLeavesASessionItsProcessStillRuns(t *testing.T) {
	n, f, home := restartedNode(t)
	claudeInRestartPane(t, home)
	herdrShows(f, home, false)

	notInterrupted(t, n, listSessions(t, n), "herdr lists the pane without its claude")
	notInterrupted(t, n, cachedSessions(n), "the next list from the same answer")
}

// The control: herdr answered, the pane is gone and no claude has the session open. That is what a restart of the
// computer leaves, and it is still listed as interrupted with the restart recorded as what stopped it (#1917, #11441).
// An answer that comes late changes nothing but when: the first list after it marks the session.
func TestRestartStillMarksAnAgentThatStopped(t *testing.T) {
	n, f, _ := restartedNode(t)
	herdrSilent(f)
	notInterrupted(t, n, listSessions(t, n), "before herdr answered")

	f.reply("session.snapshot", snapshot(nil, nil, nil, nil))
	if s := restartRow(t, n, listSessions(t, n)); s.Status != proto.StatusInterrupted {
		t.Fatalf("status %q, want %q", s.Status, proto.StatusInterrupted)
	}
	if cause := n.stopCause(sidA); cause != proto.StopRestart {
		t.Fatalf("stop cause %q, want %q", cause, proto.StopRestart)
	}
}

// A restart stop recorded by mistake (a node from before #25955) goes once the Agent is seen running in its pane.
func TestRestartCauseGoesOnceTheAgentIsSeenRunning(t *testing.T) {
	n, f, home := restartedNode(t)
	n.state.stopped(sidA, proto.StopRestart)
	herdrShows(f, home, true)

	if s := restartRow(t, n, listSessions(t, n)); s.Status != proto.StatusWorking {
		t.Fatalf("status %q, want %q", s.Status, proto.StatusWorking)
	}
	if cause := n.stopCause(sidA); cause != proto.StopUnknown {
		t.Fatalf("stop cause %q still recorded for a running Agent", cause)
	}
}
