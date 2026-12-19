//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// itemReadTurns are the turns each session.items read asked for, in order.
func itemReadTurns(h *a2aTestHub) []float64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []float64
	for _, c := range h.calls {
		if c.Method != DeviceSessionItems {
			continue
		}
		var p struct {
			Turns float64 `json:"turns"`
		}
		_ = json.Unmarshal(c.Params, &p)
		out = append(out, p.Turns)
	}
	return out
}

// a2a_read (#13831): a session in scope reads another Agent's recent conversation as text, two turns unless it asks
// for more, never more than ten.
func TestA2AReadReturnsAnAgentsRecentConversation(t *testing.T) {
	s, h, _, _, parent, child := a2aFixture(t)
	ctx := t.Context()
	h.mu.Lock()
	h.sessions[child.Machine][0].Title, h.sessions[child.Machine][0].Cwd = "Login fix", "/code/app"
	h.mu.Unlock()
	h.setItems(
		proto.Item{Role: "user", Kind: proto.KindText, Text: "Fix the flaky login test."},
		proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"go test ./login"}`)},
		proto.Item{Role: "assistant", Kind: proto.KindText, Text: "The test waited on a fixed sleep; it now waits for the server."},
	)
	read := func(args string) proto.ToolResult {
		return s.mcpCall(ctx, parent.Ref.Machine, parent.Ref.Session, "a2a_read", json.RawMessage(args), false)
	}
	r := read(`{"machine_id":"box","session_id":"runtime.worker-0001"}`)
	want := "Login fix · pi on box (idle, /code/app)\n\nUser: Fix the flaky login test.\n\n[1 tool call]\n" +
		"Agent: The test waited on a fixed sleep; it now waits for the server.\n\n"
	if r.IsError || resultText(r) != want {
		t.Fatalf("read:\n%q\nwant\n%q", resultText(r), want)
	}
	if d := read(`{"machine_id":"box","session_id":"runtime.worker-0001","include_tools":true}`); d.IsError || !strings.Contains(resultText(d), "→ Bash go test ./login\n") {
		t.Fatalf("include_tools read: %q", resultText(d))
	}
	if f := read(`{"machine_id":"box","session_id":"runtime.worker-0001","mode":"final_only"}`); f.IsError || strings.Contains(resultText(f), "User:") || !strings.Contains(resultText(f), "waits for the server.") {
		t.Fatalf("final_only read: %q", resultText(f))
	}
	if r := read(`{"machine_id":"box","session_id":"runtime.worker-0001","turns":50}`); r.IsError {
		t.Fatal(resultText(r))
	}
	if got := itemReadTurns(h); len(got) != 4 || got[0] != a2aReadTurns || got[3] != a2aReadMaxTurns {
		t.Fatalf("turns asked of the node: %v", got)
	}
}

// What a2a_send may not address a2a_read may not read, nor the assistant's own conversations; a read-only session in
// scope can be read, though it takes no messages.
func TestA2AReadKeepsToTheA2AScope(t *testing.T) {
	s, h, _, _, parent, child := a2aFixture(t)
	ctx := t.Context()
	h.mu.Lock()
	h.sessions[child.Machine] = append(h.sessions[child.Machine],
		proto.Session{SessionID: "assistant-0001", Status: proto.StatusIdle, Assistant: true},
		proto.Session{SessionID: "health-0001", Status: proto.StatusIdle, Agent: "claude", Space: "health"},
		proto.Session{SessionID: "archived-0001", Status: proto.StatusIdle, Agent: "claude", Archived: true},
		proto.Session{SessionID: "subagent-0001", Status: proto.StatusIdle, Agent: "claude", IsSubagent: true},
		proto.Session{SessionID: "history-0001", Status: proto.StatusIdle, Agent: "codex", SourceKind: "codex_history",
			Capabilities: &proto.SessionCapabilities{Read: true}})
	h.sessions["far"] = []proto.Session{{SessionID: "far-0001", Status: proto.StatusIdle, Agent: "claude"}}
	h.mu.Unlock()
	h.setItems(proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Done."})
	call := func(machine, session, args string) proto.ToolResult {
		return s.mcpCall(ctx, machine, session, "a2a_read", json.RawMessage(args), false)
	}
	for args, want := range map[string]error{
		`{"machine_id":"mac","session_id":"caller-0001"}`:    errA2AInvalid,       // itself
		`{"machine_id":"box"}`:                               errA2AInvalid,       // no session
		`{"machine_id":"far","session_id":"far-0001"}`:       errA2AUnavailable,   // a computer outside the scope
		`{"machine_id":"box","session_id":"assistant-0001"}`: errA2AReadAssistant, // listed by a2a_sessions, private to owner
		`{"machine_id":"box","session_id":"health-0001"}`:    errA2ANoSession,
		`{"machine_id":"box","session_id":"archived-0001"}`:  errA2ANoSession,
		`{"machine_id":"box","session_id":"subagent-0001"}`:  errA2ANoSession,
		`{"machine_id":"box","session_id":"nobody-0001"}`:    errA2ANoSession,
	} {
		if r := call(parent.Ref.Machine, parent.Ref.Session, args); !r.IsError || resultText(r) != want.Error() {
			t.Errorf("%s: %q, want %q", args, resultText(r), want)
		}
	}
	if r := call("far", "far-0001", `{"machine_id":"box","session_id":"runtime.worker-0001"}`); !r.IsError ||
		resultText(r) != errA2AUnavailable.Error() {
		t.Errorf("a caller outside the scope read: %q", resultText(r))
	}
	if n := len(itemReadTurns(h)); n != 0 {
		t.Fatalf("%d refused reads reached the node", n)
	}
	// Untitled and with no folder: the head names the session by its id.
	if r := call(parent.Ref.Machine, parent.Ref.Session, `{"machine_id":"box","session_id":"history-0001"}`); r.IsError ||
		resultText(r) != "history-0001 · codex on box (idle)\n\nAgent: Done.\n\n" {
		t.Fatalf("read-only session: %q", resultText(r))
	}
	if _, err := s.a2aSession(ctx, s.a2aConfig(ctx), a2aRef{"box", "history-0001"}); err == nil {
		t.Fatal("a read-only session became a send target")
	}
}

func TestA2ASessionsMarksAssistantAndCompletedTaskErrorGuidesFollowUp(t *testing.T) {
	s, h, _, _, parent, child := a2aFixture(t)
	ctx := t.Context()
	h.mu.Lock()
	h.sessions[child.Machine] = append(h.sessions[child.Machine],
		proto.Session{SessionID: "assistant-0001", Title: "Main chat", Status: proto.StatusIdle, Assistant: true},
		proto.Session{SessionID: "assistant-archived", Title: "Old chat", Status: proto.StatusOffline, Assistant: true, Archived: true},
	)
	h.mu.Unlock()

	res := s.mcpCall(ctx, parent.Ref.Machine, parent.Ref.Session, "a2a_sessions", json.RawMessage(`{}`), false)
	if res.IsError {
		t.Fatalf("a2a_sessions: %s", resultText(res))
	}
	var peers []struct {
		MachineID string `json:"machine_id"`
		SessionID string `json:"session_id"`
		Assistant bool   `json:"assistant"`
	}
	if err := json.Unmarshal([]byte(resultText(res)), &peers); err != nil {
		t.Fatalf("decode a2a_sessions: %v (%s)", err, resultText(res))
	}
	seenAssistant, seenWorker := false, false
	for _, p := range peers {
		switch p.SessionID {
		case "assistant-0001":
			if !p.Assistant {
				t.Fatalf("assistant-0001 missing assistant=true: %+v", p)
			}
			seenAssistant = true
		case child.Session:
			if p.Assistant {
				t.Fatalf("worker unexpectedly marked assistant=true: %+v", p)
			}
			seenWorker = true
		case "assistant-archived":
			t.Fatalf("archived assistant conversation leaked into a2a_sessions: %+v", p)
		}
	}
	if !seenAssistant || !seenWorker {
		t.Fatalf("missing expected peers: assistant=%v worker=%v peers=%+v", seenAssistant, seenWorker, peers)
	}

	// An archived assistant conversation must not reveal its existence via errA2AReadAssistant.
	archivedRead := s.mcpCall(ctx, parent.Ref.Machine, parent.Ref.Session, "a2a_read",
		json.RawMessage(`{"machine_id":"box","session_id":"assistant-archived"}`), false)
	if !archivedRead.IsError || resultText(archivedRead) != errA2ANoSession.Error() {
		t.Fatalf("archived assistant read = %q, want %q", resultText(archivedRead), errA2ANoSession)
	}
}

func TestA2ADiscoverAndReadableAssistantWithoutDB(t *testing.T) {
	ft := newFleetTest(t)
	machine, _ := ft.s.fleetMachine("mac")
	ft.d.setSessions("mac", []proto.Session{
		{MachineID: "mac", SessionID: "caller-1", Agent: "claude", Status: proto.StatusIdle, State: proto.StateIdle},
		{MachineID: "mac", SessionID: "worker-1", Title: "Worker", Agent: "codex", Status: proto.StatusIdle, State: proto.StateIdle},
		{MachineID: "mac", SessionID: "assist-1", Title: "Main chat", Cwd: machine.assistantCwd(), Status: proto.StatusIdle, State: proto.StateIdle, Assistant: true},
		{MachineID: "mac", SessionID: "assist-arch", Title: "Archived chat", Cwd: machine.assistantCwd(), Status: proto.StatusOffline, State: proto.StateOffline, Assistant: true},
	})
	if _, err := ft.s.setArchived(context.Background(), "mac", "assist-arch", true, "user"); err != nil {
		t.Fatal(err)
	}
	cfg := assistantwire.A2AConfig{Machines: []string{"mac"}}
	gotRaw, err := json.Marshal(ft.s.a2aDiscover(context.Background(), cfg, a2aRef{Machine: "mac", Session: "caller-1"}, ""))
	if err != nil {
		t.Fatal(err)
	}
	var peers []struct {
		SessionID string `json:"session_id"`
		Assistant bool   `json:"assistant"`
	}
	if err := json.Unmarshal(gotRaw, &peers); err != nil {
		t.Fatal(err)
	}
	seenA, seenW := false, false
	for _, p := range peers {
		if p.SessionID == "assist-1" {
			if !p.Assistant {
				t.Fatalf("assist-1 missing assistant=true: %s", gotRaw)
			}
			seenA = true
		}
		if p.SessionID == "worker-1" {
			if p.Assistant {
				t.Fatalf("worker-1 marked assistant=true: %s", gotRaw)
			}
			seenW = true
		}
		if p.SessionID == "assist-arch" {
			t.Fatalf("archived assistant leaked into a2aDiscover: %s", gotRaw)
		}
	}
	if !seenA || !seenW {
		t.Fatalf("missing peers: seenA=%v seenW=%v raw=%s", seenA, seenW, gotRaw)
	}
	if _, err := ft.s.a2aReadable(context.Background(), a2aRef{Machine: "mac", Session: "assist-1"}, false); err != errA2AReadAssistant {
		t.Fatalf("a2aReadable(assist-1) err = %v, want %v", err, errA2AReadAssistant)
	}
	if _, err := ft.s.a2aReadable(context.Background(), a2aRef{Machine: "mac", Session: "assist-arch"}, false); err != errA2ANoSession {
		t.Fatalf("a2aReadable(assist-arch) err = %v, want %v", err, errA2ANoSession)
	}
	if _, err := ft.s.a2aReadable(context.Background(), a2aRef{Machine: "mac", Session: "worker-1"}, false); err != nil {
		t.Fatalf("a2aReadable(worker-1) err = %v", err)
	}

	// Continuing a completed task with the same task_id is rejected by design with follow-up guidance.
	task := &a2aTask{
		ID:     "task-done",
		State:  a2aComplete,
		Events: []a2aEvent{{ID: "m1", Kind: "message", Text: "hi", State: a2aSubmitted}},
	}
	_, err = a2aContinue(task, "m2", "thanks, confirmed")
	if err == nil {
		t.Fatal("expected error continuing a completed task")
	}
	msg := err.Error()
	for _, want := range []string{"completed", "not waiting for an answer", "without task_id", "context_id"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("completed continue error = %q, want substring %q", msg, want)
		}
	}
}
