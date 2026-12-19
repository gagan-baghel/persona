package node

import (
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

// An Antigravity assistant conversation's call made under its runtime worker states the class the runtime confirmed
// for the conversation (#25843), and nothing in every case the evidence is not reliable: no confirmation yet, a
// confirmation from another runtime connection, plan or an unknown mode, a claimed other session, a tool that carries
// no source permission, a row that now reports another class, an Inbox conversation in bypass, a line with no worker.
func TestRuntimeAssistantSourcePermission(t *testing.T) {
	n, _ := runtimeNode(t)
	const id, other = "agy-owner-attested", "agy-other-conversation"
	cwd := identity.AssistantDir(n.home)
	n.state.put(id, sessionState{Launcher: agyAgent, Cwd: cwd, Origin: "user", OriginKnown: true, RuntimeAssistant: true})
	n.state.put(other, sessionState{Launcher: agyAgent, Cwd: cwd, Origin: "user", OriginKnown: true, RuntimeAssistant: true})
	h := n.runtimes.add(nil)
	h.ready, h.builtinAgy, h.hello.Runtime, h.hello.Caps.Assistant, h.pid = true, true, agyRuntimeID, true, 100
	h.mu.Lock()
	h.attestedPIDs = map[string]attestedWorker{id: {pid: 200}}
	h.assistantPIDs = map[string]int{id: 200}
	h.mu.Unlock()
	n.runtimes.claim(h, id)
	n.runtimes.claim(h, other)
	parents := map[int]int{300: 200, 200: 100, 100: 1, 400: 1}
	parent := func(pid int) (int, error) {
		if p, ok := parents[pid]; ok {
			return p, nil
		}
		return 0, os.ErrNotExist
	}
	line := lineage(300, parent) // personad mcp under the conversation's worker under the runtime
	args := json.RawMessage(`{"session_id":"s1","text":"go on"}`)
	class := func(session, tool string, pids []int) string {
		t.Helper()
		ev := n.sourcePermissionWith(pids, parent, session, tool, args)
		if ev.Class != "" && (!ev.Valid() || ev.Session != session || ev.Generation == "") {
			t.Fatalf("evidence %+v is not whole", ev)
		}
		return ev.Class
	}
	if got := class(id, "agent_send", line); got != "" {
		t.Fatalf("no confirmation yet: %q", got)
	}
	n.noteModes(id, proto.ModeBypass, "") // asked for, not confirmed: not evidence
	if got := class(id, "agent_send", line); got != "" {
		t.Fatalf("a requested mode counted as evidence: %q", got)
	}
	for mode, want := range map[string]string{proto.ModeBypass: peerModeBypass, proto.ModeDefault: peerModePrompting,
		"acceptEdits": peerModePrompting, "auto": peerModePrompting, proto.ModePlan: "", "bestOfN": ""} {
		n.setRuntimeModeAck(id, h, mode)
		if got := class(id, "agent_send", line); got != want {
			t.Errorf("%s: %q, want %q", mode, got, want)
		}
	}
	n.setRuntimeModeAck(id, h, proto.ModeBypass)
	if got := class(other, "agent_send", line); got != "" {
		t.Errorf("another conversation claimed this worker's call: %q", got)
	}
	if got := class(id, "todo_create", line); got != "" {
		t.Errorf("a tool without source permission: %q", got)
	}
	if got := class(id, "agent_send", lineage(400, parent)); got != "" {
		t.Errorf("a line with no worker: %q", got)
	}
	n.setRuntimeModeAck(id, n.runtimes.add(nil), proto.ModeBypass)
	if got := class(id, "agent_send", line); got != "" {
		t.Errorf("confirmed by another runtime connection: %q", got)
	}
	n.setRuntimeModeAck(id, h, proto.ModeBypass)
	h.mu.Lock()
	h.sessions = []proto.Session{{SessionID: id, PermissionMode: proto.ModeDefault}}
	h.mu.Unlock()
	if got := class(id, "agent_send", line); got != "" {
		t.Errorf("the row reports another class: %q", got)
	}
	h.mu.Lock()
	h.sessions = []proto.Session{{SessionID: id, PermissionMode: proto.ModeBypass}}
	h.mu.Unlock()
	if got := class(id, "agent_send", line); got != peerModeBypass {
		t.Errorf("the row agrees: %q", got)
	}
	n.state.put(id, sessionState{Launcher: agyAgent, Cwd: cwd, Origin: originInbox, OriginKnown: true, RuntimeAssistant: true})
	if got := class(id, "agent_send", line); got != "" {
		t.Errorf("an Inbox conversation stated bypass: %q", got)
	}
	n.setRuntimeModeAck(id, h, proto.ModeDefault)
	h.mu.Lock()
	h.sessions = nil
	h.mu.Unlock()
	if got := class(id, "agent_send", line); got != peerModePrompting {
		t.Errorf("an Inbox conversation prompting: %q", got)
	}
}

// What a runtime confirms for an assistant conversation follows its answers to session.modes (#25843): a switch it
// answered records the mode it says it applies, and one it refused leaves nothing, not the mode asked for.
func TestRuntimeModeAckFollowsSessionModes(t *testing.T) {
	n, _ := runtimeNode(t)
	hello := assistantRuntimeHello()
	hello["caps"].(map[string]any)["modes"] = true
	runtime := dialRuntime(t, n, hello)
	const id = "session-modes-ack"
	cwd := identity.AssistantDir(n.home)
	n.state.put(id, sessionState{Cwd: cwd, RuntimeAssistant: true, AppMode: proto.ModeDefault})
	if err := runtime.peer.Notify("runtime.sessions", map[string]any{"sessions": []proto.Session{{
		SessionID: id, Cwd: cwd, Status: proto.StatusIdle,
	}}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "runtime row", func() bool { _, _, ok := n.runtimes.rowOf(id); return ok })
	h, _, _ := n.runtimes.belongs(id)
	if h == nil {
		t.Fatal("no runtime owns the conversation")
	}
	runtime.mu.Lock()
	runtime.answer = func(method string, _ json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "permission_mode": proto.ModeBypass}, nil
	}
	runtime.mu.Unlock()
	if _, err := nodeCall(t, n, "session.modes", map[string]any{"session_id": id, "permission_mode": proto.ModeBypass}); err != nil {
		t.Fatal(err)
	}
	if ack := n.runtimeModeAckOf(id); ack.mode != proto.ModeBypass || ack.host != h {
		t.Fatalf("answered switch: %+v", ack)
	}
	runtime.mu.Lock()
	runtime.answer = func(method string, _ json.RawMessage) (any, error) { return nil, errors.New("synthetic refusal") }
	runtime.mu.Unlock()
	_, _ = nodeCall(t, n, "session.modes", map[string]any{"session_id": id, "permission_mode": proto.ModeDefault})
	if ack := n.runtimeModeAckOf(id); ack.mode != "" || ack.host != nil {
		t.Fatalf("a refused switch left a confirmation: %+v", ack)
	}
	if n.assistantModeOf(id) != proto.ModeDefault {
		t.Fatalf("the requested mode is still recorded as asked for (%q): the confirmation is what changed", n.assistantModeOf(id))
	}
}
