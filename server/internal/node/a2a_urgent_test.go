package node

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestNodeAssistantWriteUrgentInputJumpsQueueWithoutLoss(t *testing.T) {
	n, p, f := queueTestProc(t, "normal-1", "normal-2")
	f.mu.Lock()
	f.queueAtOnce = true
	f.mu.Unlock()

	urgentContent := func(txt string) assistantInput {
		return assistantInput{
			text:    txt,
			content: []map[string]any{{"type": "text", "text": txt}},
		}
	}

	if err := n.writeUrgentInput(context.Background(), p, urgentContent("urgent-1")); err != nil {
		t.Fatalf("writeUrgentInput(urgent-1): %v", err)
	}
	p.mu.Lock()
	got := queuedTexts(p.queuedLocked())
	p.mu.Unlock()
	if !slices.Equal(got, []string{"urgent-1", "normal-1", "normal-2"}) {
		t.Fatalf("queue after urgent-1 = %v, want [urgent-1 normal-1 normal-2]", got)
	}

	// Second urgent input stays FIFO behind urgent-1 and jumps ahead of both normal inputs.
	if err := n.writeUrgentInput(context.Background(), p, urgentContent("urgent-2")); err != nil {
		t.Fatalf("writeUrgentInput(urgent-2): %v", err)
	}
	p.mu.Lock()
	got = queuedTexts(p.queuedLocked())
	p.mu.Unlock()
	if !slices.Equal(got, []string{"urgent-1", "urgent-2", "normal-1", "normal-2"}) {
		t.Fatalf("queue after urgent-2 = %v, want [urgent-1 urgent-2 normal-1 normal-2]", got)
	}

	// When Claude refuses cancel_async_message, writeUrgentInput returns error without dropping anything.
	f.mu.Lock()
	f.refuse = "unsupported"
	f.mu.Unlock()
	if err := n.writeUrgentInput(context.Background(), p, urgentContent("urgent-fail")); err == nil {
		t.Fatal("expected error when cancel_async_message is refused")
	}
	p.mu.Lock()
	got = queuedTexts(p.queuedLocked())
	p.mu.Unlock()
	if !slices.Equal(got, []string{"urgent-1", "urgent-2", "normal-1", "normal-2"}) {
		t.Fatalf("queue mutated on cancel failure = %v", got)
	}
}

func TestNodeA2AUrgentInterruptReusesNativeAgyInterject(t *testing.T) {
	n, hub := runtimeNode(t)
	assistantHub(hub)
	host, conn := dialBuiltinAgyForInbox(t, n, "agy-a2a-urgent", map[string]any{"guest_isolation": true})
	const sid = "agy-a2a-urgent-1"
	cwd := identity.AssistantDir(n.home)
	n.state.put(sid, sessionState{Cwd: cwd, Launcher: agyAgent, RuntimeAssistant: true, OriginKnown: true, AppMode: proto.ModeDefault})
	n.runtimes.setSessions(conn, []proto.Session{{SessionID: sid, Cwd: cwd, Launcher: agyAgent, Status: proto.StatusWorking}})
	host.mu.Lock()
	host.answer = func(method string, _ json.RawMessage) (any, error) {
		return map[string]bool{"ok": true}, nil
	}
	host.mu.Unlock()

	// Default normal A2A send to busy agy assistant still refuses with a2a_session_busy.
	if _, err := nodeCall(t, n, "session.a2a.send", map[string]any{
		"session_id":    sid,
		"text":          "normal request",
		"client_msg_id": "a2a-agy-normal-1",
	}); rpcCode(err) != "a2a_session_busy" {
		t.Fatalf("normal A2A send on busy agy err = %v, want a2a_session_busy", err)
	}

	// Opt-in urgent interrupt reuses native #22534 runtime Interject preemption (steer: true + wrapped note).
	if _, err := nodeCall(t, n, "session.a2a.send", map[string]any{
		"session_id":           sid,
		"text":                 "urgent interrupt request",
		"client_msg_id":        "a2a-agy-urgent-1",
		"a2a_priority":         "urgent",
		"a2a_interrupt":        true,
		"interject_background": true,
	}); err != nil {
		t.Fatalf("urgent interrupt A2A send on busy agy failed: %v", err)
	}
	all := host.got("session.send")
	if len(all) != 1 {
		t.Fatalf("session.send calls = %d, want 1", len(all))
	}
	var raw map[string]any
	if err := json.Unmarshal(all[0], &raw); err != nil {
		t.Fatal(err)
	}
	if _, hasUndoc := raw["interject_background"]; hasUndoc {
		t.Fatalf("session.send emitted undocumented interject_background: %s", all[0])
	}
	steer, _ := raw["steer"].(bool)
	ctxStr, _ := raw["context"].(string)
	if !steer || !strings.Contains(ctxStr, `title="插话"`) {
		t.Fatalf("expected native agy steer interject, got steer=%v ctx=%q", steer, ctxStr)
	}
}

func TestNodeA2AUrgentInterruptNonAgyReturnsRetryableTurnInterrupted(t *testing.T) {
	n, hub := runtimeNode(t)
	assistantHub(hub)
	host := dialRuntime(t, n, assistantRuntimeHello())
	sid := startedAssistant(t, n, host)
	cwd := identity.AssistantDir(n.home)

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

	_, err := nodeCall(t, n, "session.a2a.send", map[string]any{
		"session_id":    sid,
		"text":          "p0 urgent request",
		"client_msg_id": "a2a-rt-p0-1",
		"a2a_priority":  "p0",
		"a2a_interrupt": true,
	})
	if rpcCode(err) != "a2a_turn_interrupted" {
		t.Fatalf("urgent interrupt on busy non-agy runtime err = %v, want a2a_turn_interrupted", err)
	}
	if got := host.got("session.interrupt"); len(got) != 1 {
		t.Fatalf("session.interrupt calls = %d, want 1", len(got))
	}
	if cause := n.stopCause(sid); cause != "" {
		t.Fatalf("non-StopUser interrupt recorded stopCause = %q, want empty", cause)
	}
}
