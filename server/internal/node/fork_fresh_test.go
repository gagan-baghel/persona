package node

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// freshBranch is a branch of Claude session sidA (Persona started it on plain claude in ~/proj, its transcript in
// ~/.claude, not running) that nothing has started yet.
func freshBranch(t *testing.T) (n *Node, f *fakeHerdr, branch string) {
	t.Helper()
	n, f, home := herdrNode(t)
	cwd := mkdir(t, filepath.Join(home, "proj"))
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(strings.Replace(forkLines, `"uuid":"u1"`,
		`"uuid":"u1","cwd":`+strconv.Quote(cwd), 1), `"S"`, strconv.Quote(sidA))), "\n")
	writeTranscript(t, home, cwd, sidA, time.Now(), lines...)
	n.state.put(sidA, sessionState{Launcher: "claude", Cwd: cwd})
	branch, err := n.fork(context.Background(), sidA, "")
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := n.state.get(branch); !st.FreshFork || !n.freshFork(branch) {
		t.Fatalf("a new branch is not marked fresh in its state: %+v", st)
	}
	return n, f, branch
}

// A branch is still one after a node restart (every node deploy restarts it, #23004): the mark goes with its state,
// which the hub hands back, so its row is not a stopped Agent's (read-only, Resume on its terminal page) and its first
// message starts it; once it has run, it is an Agent like any other. Before, the mark lived in memory alone.
func TestBranchStaysFreshAcrossANodeRestart(t *testing.T) {
	n, f, branch := freshBranch(t)
	n.mu.Lock()
	n.freshForks = nil // the restart: what the node kept in memory is gone, its state is what the hub had
	n.mu.Unlock()
	row := proto.Session{SessionID: branch, Agent: "claude", Status: proto.StatusOffline}
	n.markStopped(&row)
	if row.ReadOnlyReason != "" || row.Capabilities != nil {
		t.Fatalf("after a restart the branch is listed as a stopped Agent: %+v", row)
	}
	f.reply("workspace.list", map[string]any{"workspaces": []any{}})
	f.reply("workspace.create", map[string]any{"workspace": map[string]any{"workspace_id": "w7"},
		"tab": map[string]any{"tab_id": "w7:t1"}, "root_pane": map[string]any{"pane_id": "w7:p1"}})
	startHerdr(f, "w7:p1", proto.StatusIdle)
	f.setScreens("w7:p1", screenFixture(t, "claude-2.1.312-empty-162.txt"), screenFixture(t, "claude-2.1.312-empty-162.ansi"))
	if _, err := request(t, n, "session.send", map[string]any{"session_id": branch, "text": "go on"}); err != nil {
		t.Fatalf("the branch's first message after a restart: %v", err)
	}
	assertAgentCommand(t, startTypedInto(t, f, "w7:p1"), "claude", shellQuote, "--resume", branch)
	if st, _ := n.state.get(branch); st.FreshFork || n.freshFork(branch) {
		t.Error("the branch is still fresh after it ran: a later stop would leave it writable")
	}
}

// A branch started some other way than by its first message (Resume on its terminal page) is no longer fresh once the
// node sees it running, in memory and in its state alike.
func TestBranchSeenRunningIsNoLongerFresh(t *testing.T) {
	n, _, branch := freshBranch(t)
	n.recordRunning(branch)
	if st, _ := n.state.get(branch); st.FreshFork || n.freshFork(branch) {
		t.Errorf("a branch seen running is still fresh: %+v", st)
	}
}
