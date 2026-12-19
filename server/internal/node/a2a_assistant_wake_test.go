package node

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestNodeA2AWakeIdleReleasedAssistantConversation(t *testing.T) {
	t.Run("runtime assistant idle-released wakes on session.a2a.send and respects busy/stopped", func(t *testing.T) {
		n, hub := runtimeNode(t)
		assistantHub(hub)
		host := dialRuntime(t, n, assistantRuntimeHello())
		sid := startedAssistant(t, n, host)
		cwd := identity.AssistantDir(n.home)

		// Runtime reports the assistant session as idle-released (offline, no A2AWakeOnSend cap).
		if err := host.peer.Notify("runtime.sessions", map[string]any{
			"sessions": []map[string]any{{
				"session_id": sid,
				"cwd":        cwd,
				"status":     proto.StatusOffline,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "runtime assistant listed offline", func() bool {
			row, ok := listed(t, n)[sid]
			return ok && row.Status == proto.StatusOffline
		})

		before := len(host.got("session.send"))
		if _, err := nodeCall(t, n, "session.a2a.send", map[string]any{
			"session_id":       sid,
			"text":             "A2A wake request",
			"client_msg_id":    "a2a-task1-1",
			"a2a_wake_on_send": true,
		}); err != nil {
			t.Fatalf("session.a2a.send to idle-released runtime assistant failed: %v", err)
		}
		got := host.got("session.send")
		if len(got) != before+1 || !strings.Contains(string(got[len(got)-1]), "A2A wake request") {
			t.Fatalf("runtime assistant did not receive woken A2A request: %v", got)
		}

		// While the assistant is actively working (e.g. an owner turn), A2A must not interject.
		if err := host.peer.Notify("runtime.sessions", map[string]any{
			"sessions": []map[string]any{{
				"session_id": sid,
				"cwd":        cwd,
				"status":     proto.StatusWorking,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "runtime assistant listed working", func() bool {
			row, ok := listed(t, n)[sid]
			return ok && row.Status == proto.StatusWorking
		})
		if _, err := nodeCall(t, n, "session.a2a.send", map[string]any{
			"session_id":       sid,
			"text":             "must not interject",
			"client_msg_id":    "a2a-task2-1",
			"a2a_wake_on_send": true,
		}); rpcCode(err) != "a2a_session_busy" {
			t.Fatalf("busy assistant accepted A2A send: err=%v (want a2a_session_busy)", err)
		}

		// After an explicit user stop, A2A must refuse rather than auto-wake.
		n.state.stopped(sid, proto.StopUser)
		if err := host.peer.Notify("runtime.sessions", map[string]any{
			"sessions": []map[string]any{{
				"session_id": sid,
				"cwd":        cwd,
				"status":     proto.StatusOffline,
			}},
		}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "runtime assistant listed offline after user stop", func() bool {
			row, ok := listed(t, n)[sid]
			return ok && row.Status == proto.StatusOffline
		})
		if _, err := nodeCall(t, n, "session.a2a.send", map[string]any{
			"session_id":       sid,
			"text":             "must not wake user-stopped",
			"client_msg_id":    "a2a-task3-1",
			"a2a_wake_on_send": true,
		}); rpcCode(err) != proto.CodeAgentStopped {
			t.Fatalf("user-stopped assistant error = %v, want %s", err, proto.CodeAgentStopped)
		}
	})

	t.Run("headless assistant at rest is wake-eligible unless busy or user-stopped", func(t *testing.T) {
		n, _ := runtimeNode(t)
		cwd := identity.AssistantDir(n.home)
		if err := os.MkdirAll(cwd, 0o755); err != nil {
			t.Fatal(err)
		}
		id := "11111111-2222-4333-8444-555555555555"
		n.state.put(id, sessionState{Launcher: "claude", Cwd: cwd})
		projDir := filepath.Join(n.home, ".claude", "projects", n.assistantProject())
		if err := os.MkdirAll(projDir, 0o755); err != nil {
			t.Fatal(err)
		}
		transcriptLine := `{"type":"user","cwd":` + `"` + cwd + `"` + `,"message":{"role":"user","content":"initial turn"}}` + "\n" +
			`{"type":"assistant","cwd":` + `"` + cwd + `"` + `,"message":{"role":"assistant","content":[{"type":"text","text":"initial reply"}]}}` + "\n"
		writeFile(t, filepath.Join(projDir, id+".jsonl"), transcriptLine+strings.Repeat(" ", 2100)+"\n")

		// Idle-released headless assistant: offline, Capabilities == nil.
		if n.a2aIdleSession(context.Background(), id, false, false) {
			t.Fatal("offline headless assistant must not accept non-wake A2A send")
		}
		if !n.a2aIdleSession(context.Background(), id, true, false) {
			t.Fatal("idle-released headless assistant was rejected by a2aIdleSession(wake=true)")
		}

		// User-stopped headless assistant must be refused.
		n.state.stopped(id, proto.StopUser)
		if n.a2aIdleSession(context.Background(), id, true, false) {
			t.Fatal("user-stopped headless assistant was accepted by a2aIdleSession(wake=true)")
		}
		n.state.stopped(id, proto.StopIdle)
		if !n.a2aIdleSession(context.Background(), id, true, false) {
			t.Fatal("idle-stopped headless assistant was rejected by a2aIdleSession(wake=true)")
		}

		// Live busy headless assistant must not be interrupted.
		p := &assistantProc{id: id, cwd: cwd, agent: "claude", busy: true, exited: make(chan struct{})}
		n.mu.Lock()
		n.processes.Register(id, "", p)
		n.mu.Unlock()
		defer func() {
			n.mu.Lock()
			n.processes.Forget(id, "", n.processes.Session(id))
			n.mu.Unlock()
		}()
		if n.a2aIdleSession(context.Background(), id, true, false) {
			t.Fatal("busy headless assistant was accepted by a2aIdleSession(wake=true)")
		}
	})
}
