package node

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// writePersonaTranscript writes a transcript of session id started in cwd under projects/<project>, with Claude Code's
// entrypoint (cli: a terminal; sdk-cli: claude -p, as the assistant runs), quiet for an hour.
func writePersonaTranscript(t *testing.T, projects, project, id, cwd, entrypoint string) {
	t.Helper()
	dir := filepath.Join(projects, project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"user","uuid":"u1","timestamp":"2026-12-04T10:00:00Z","entrypoint":"` + entrypoint + `","cwd":"` + cwd +
		`","message":{"role":"user","content":"sign in to the test site"}}` + "\n" +
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-04T10:00:05Z","entrypoint":"` + entrypoint +
		`","message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}` + "\n"
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(body+strings.Repeat(" ", 4096)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	_ = os.Chtimes(p, at, at)
}

// Another Persona on the computer (a development hub's node under another home) runs its assistant in a directory of
// the same shape, <home>/.persona/assistant. Its conversations are not this node's (#22961): neither listed nor taken
// for the assistant's, whether Claude Code ran them as claude -p or as a terminal, while this node's own still are.
func TestAnotherPersonasAssistantConversationsAreNotListed(t *testing.T) {
	t.Setenv("PERSONA_HOME", "")
	n, _ := claudeHome(t)
	n.metas, n.bgScans = map[string]quickMeta{}, map[string]*bgScan{}
	other := filepath.Join(t.TempDir(), "dev-home")
	projects := filepath.Join(n.home, ".claude", "projects")
	ownDir, otherDir := filepath.Join(n.home, ".persona", "assistant"), filepath.Join(other, ".persona", "assistant")
	const (
		mine       = "aaaaaaaa-1111-4111-8111-000000000001"
		theirs     = "bbbbbbbb-2222-4222-8222-000000000002"
		theirsTerm = "cccccccc-3333-4333-8333-000000000003"
		agent      = "dddddddd-4444-4444-8444-000000000004"
	)
	writePersonaTranscript(t, projects, projectName(ownDir), mine, ownDir, "sdk-cli")
	writePersonaTranscript(t, projects, projectName(otherDir), theirs, otherDir, "sdk-cli")
	writePersonaTranscript(t, projects, projectName(otherDir), theirsTerm, otherDir, "cli")
	writePersonaTranscript(t, projects, "-src-app", agent, "/src/app", "cli")

	listed := map[string]proto.Session{}
	for _, s := range n.scanOffline() {
		listed[s.SessionID] = s
	}
	if _, ok := listed[mine]; !ok {
		t.Errorf("this node's assistant conversation is not listed: %v", listed)
	}
	if _, ok := listed[agent]; !ok {
		t.Errorf("an Agent's session is not listed: %v", listed)
	}
	for _, id := range []string{theirs, theirsTerm} {
		if s, ok := listed[id]; ok {
			t.Errorf("another Persona's assistant conversation %s is listed (cwd %s)", id, s.Cwd)
		}
	}
	if !n.isAssistantSession(mine) {
		t.Error("this node's assistant conversation is not taken for the assistant's")
	}
	if n.isAssistantSession(theirs) || n.isAssistantSession(theirsTerm) {
		t.Error("another Persona's conversation is taken for this node's assistant's")
	}
}

// A row is another Persona's only when nothing of this node's says otherwise: a terminal the user opened there, or a
// conversation this node keeps a record of, stays; this node's own directories under any spelling never are.
func TestForeignAssistantRow(t *testing.T) {
	t.Setenv("PERSONA_HOME", "")
	n, _ := claudeHome(t)
	n.state = newState()
	own := n.lazyOwnPersona()
	other := filepath.Join(t.TempDir(), "dev-home", ".persona")
	for name, c := range map[string]struct {
		row  proto.Session
		want bool
	}{
		"another Persona's assistant": {proto.Session{SessionID: "s1", Cwd: filepath.Join(other, "assistant")}, true},
		"another Persona's health":    {proto.Session{SessionID: "s2", Cwd: filepath.Join(other, "health")}, true},
		"another Persona's room": {proto.Session{SessionID: "s3",
			Cwd: filepath.Join(other, "guest-meeting", "0f8fad5b-d9cb-469f-a165-70867728950e")}, true},
		"a terminal opened there": {proto.Session{SessionID: "s4", Cwd: filepath.Join(other, "assistant"), PaneID: "w1:p1"}, false},
		"this node's assistant":   {proto.Session{SessionID: "s5", Cwd: filepath.Join(n.home, ".persona", "assistant")}, false},
		"this node's other manager": {proto.Session{SessionID: "s6",
			Cwd: filepath.Join(n.home, ".persona", "assistant-m-0123456789ab")}, false},
		"an Agent's directory": {proto.Session{SessionID: "s7", Cwd: "/src/app"}, false},
	} {
		if got := n.foreignAssistantRow(c.row.SessionID, c.row.PaneID, c.row.Cwd, own); got != c.want {
			t.Errorf("%s: foreignAssistantRow = %v, want %v", name, got, c.want)
		}
	}
	n.state.updateOrCreate("s8", sessionState{Cwd: filepath.Join(other, "assistant")}, func(*sessionState) bool { return true })
	if n.foreignAssistantRow("s8", "", filepath.Join(other, "assistant"), own) {
		t.Error("a conversation this node keeps a record of is taken for another Persona's")
	}
}

// The process scan sees another Persona's claudes too: their private profile (<data dir>/profiles/<launcher>) is
// neither looked in nor reported, also when the hub remembers it from before (#22961); this node's own profiles and
// any other config directory still are.
func TestAnotherPersonasProfileIsNotScanned(t *testing.T) {
	t.Setenv("PERSONA_HOME", "")
	n, profile := claudeHome(t)
	other := filepath.Join(t.TempDir(), "dev-home", ".persona", "profiles", "claude")
	custom := filepath.Join(t.TempDir(), "state")
	otherCustom := filepath.Join(custom, "profiles", "claude")
	ownProfile := filepath.Join(n.home, ".persona", "profiles", "claude")
	for _, dir := range []string{other, otherCustom, ownProfile} {
		if err := os.MkdirAll(filepath.Join(dir, "projects"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(custom, "machine-uid"), []byte("uid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var reported []string
	n.cdirs.report = func(dirs []string) { reported = dirs }
	n.cdirs.scan = func() map[int]procEnv {
		return map[int]procEnv{4242: {ConfigDir: profile}, 4243: {ConfigDir: other}, 4244: {ConfigDir: otherCustom},
			4245: {ConfigDir: ownProfile}}
	}
	n.cdirs.mu.Lock()
	n.cdirs.known = []string{other} // remembered by the hub from an older node
	n.cdirs.mu.Unlock()
	dirs := n.claudeConfigDirs()
	for _, dir := range []string{other, otherCustom} {
		if slices.Contains(dirs, dir) || slices.Contains(reported, dir) {
			t.Errorf("another Persona's profile %s is scanned (%v) or reported (%v)", dir, dirs, reported)
		}
	}
	for _, dir := range []string{profile, ownProfile} {
		if !slices.Contains(dirs, dir) {
			t.Errorf("%s is not scanned: %v", dir, dirs)
		}
	}
	if !otherPersonaProfile(other, n.lazyOwnPersona()) || otherPersonaProfile(filepath.Join(t.TempDir(), "profiles", "claude"), n.lazyOwnPersona()) {
		t.Error("a profiles directory is told by its data directory: a state directory's name, or a node's machine-uid")
	}
}

// Offline assistant conversations of a non-default manager (<data dir>/assistant-m-<hex> and health-m-<hex>)
// belong to this node's Persona stack, so scanOffline keeps them in the assistant bucket, isAssistantSession
// recognizes them, and markStopped leaves them writable rather than marking them as stopped terminal agents.
// Another Persona's non-default manager directory under a different home stays excluded (#22961).
func TestOtherManagerOfflineAssistantNotMarkedStopped(t *testing.T) {
	t.Setenv("PERSONA_HOME", "")
	n, _, _ := herdrNode(t)
	n.metas, n.bgScans = map[string]quickMeta{}, map[string]*bgScan{}
	other := filepath.Join(t.TempDir(), "dev-home")
	projects := filepath.Join(n.home, ".claude", "projects")
	ownMgrDir := filepath.Join(n.home, ".persona", "assistant-m-0123456789ab")
	ownHealthDir := filepath.Join(n.home, ".persona", "health-m-0123456789ab")
	otherMgrDir := filepath.Join(other, ".persona", "assistant-m-0123456789ab")
	const (
		ownMgr    = "aaaaaaaa-2222-4222-8222-000000000001"
		ownHealth = "aaaaaaaa-2222-4222-8222-000000000002"
		foreign   = "bbbbbbbb-2222-4222-8222-000000000003"
		agent     = "cccccccc-2222-4222-8222-000000000004"
	)
	writePersonaTranscript(t, projects, projectName(ownMgrDir), ownMgr, ownMgrDir, "sdk-cli")
	writePersonaTranscript(t, projects, projectName(ownHealthDir), ownHealth, ownHealthDir, "sdk-cli")
	writePersonaTranscript(t, projects, projectName(otherMgrDir), foreign, otherMgrDir, "sdk-cli")
	writePersonaTranscript(t, projects, "-src-app", agent, "/src/app", "cli")

	offlineCache.Lock()
	offlineCache.at = time.Time{}
	offlineCache.Unlock()
	rows := byID(n.sessionList(t.Context(), false))
	for _, id := range []string{ownMgr, ownHealth} {
		row, ok := rows[id]
		if !ok {
			t.Fatalf("other manager assistant conversation %s missing from sessionList", id)
		}
		if !n.isAssistantSession(id) {
			t.Errorf("isAssistantSession(%s) = false, want true", id)
		}
		if row.ReadOnlyReason != "" || (row.Capabilities != nil && !row.Capabilities.Send) {
			t.Errorf("other manager assistant %s marked read-only: caps=%+v reason=%q", id, row.Capabilities, row.ReadOnlyReason)
		}
	}
	if s, ok := rows[foreign]; ok {
		t.Errorf("another Persona's non-default manager conversation %s must not be listed (cwd %s)", foreign, s.Cwd)
	}
	if n.isAssistantSession(foreign) {
		t.Errorf("isAssistantSession(%s) = true, want false for another Persona", foreign)
	}
	// Ordinary stopped terminal agent is still marked read-only by markStopped.
	agentRow, ok := rows[agent]
	if !ok {
		t.Fatalf("ordinary agent %s missing from sessionList", agent)
	}
	if agentRow.Capabilities == nil || agentRow.Capabilities.Send || !agentRow.Capabilities.Terminal || agentRow.ReadOnlyReason != stoppedReason {
		t.Errorf("ordinary stopped agent must stay read-only: caps=%+v reason=%q", agentRow.Capabilities, agentRow.ReadOnlyReason)
	}
}
