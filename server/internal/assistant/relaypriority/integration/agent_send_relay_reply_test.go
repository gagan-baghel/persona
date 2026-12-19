package integration_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type relaySpyHub struct {
	*a2aSpyHub
	sendMu   sync.Mutex
	sent     []map[string]any
	sentDevs []string
}

func (h *relaySpyHub) DeviceCall(ctx context.Context, call assistantwire.DeviceCall) (json.RawMessage, error) {
	if call.Method == "session.send" || call.Method == "session.source_send" {
		var p map[string]any
		_ = json.Unmarshal(call.Params, &p)
		h.sendMu.Lock()
		h.sent = append(h.sent, p)
		h.sentDevs = append(h.sentDevs, call.Device)
		h.sendMu.Unlock()
		return json.RawMessage(`{"ok":true}`), nil
	}
	return h.a2aSpyHub.DeviceCall(ctx, call)
}

func (h *relaySpyHub) lastSend() (string, map[string]any) {
	h.sendMu.Lock()
	defer h.sendMu.Unlock()
	if len(h.sent) == 0 {
		return "", nil
	}
	return h.sentDevs[len(h.sentDevs)-1], h.sent[len(h.sent)-1]
}

type relaySpyDevices struct {
	*a2aSpyDevices
	rhub *relaySpyHub
}

func (d *relaySpyDevices) CallNode(ctx context.Context, machine, method string, params json.RawMessage) (json.RawMessage, error) {
	return d.rhub.DeviceCall(ctx, assistantwire.DeviceCall{Device: machine, Method: method, Params: params})
}

func (d *relaySpyDevices) Shown(id string) (devices.Shown, bool) {
	if _, ok := d.Summary(id); !ok {
		return devices.Shown{}, false
	}
	return devices.Shown{Listed: true}, true
}

func (d *relaySpyDevices) ConnectedAt(id string) time.Time {
	if _, ok := d.Summary(id); ok {
		return time.Now().Add(-time.Hour)
	}
	return time.Time{}
}

func newRelayIntegrationService(t *testing.T) (*assistant.Service, *relaySpyHub, *a2aStoreMem) {
	t.Helper()
	_, baseHub, st := newA2AConfirmService(t)
	baseHub.sessions["mac"] = append(baseHub.sessions["mac"],
		proto.Session{SessionID: "other-0001", MachineID: "mac", Cwd: "/home/me/.persona/assistant", Assistant: true, Status: proto.StatusIdle, Agent: "claude", Title: "Other"},
	)
	baseHub.sessions["box"] = []proto.Session{{
		SessionID:    "outside-0001",
		MachineID:    "box",
		Cwd:          "/code/app",
		Status:       proto.StatusIdle,
		Agent:        "claude",
		SourceKind:   proto.SourceClaudeTerminal,
		Title:        "Outside Claude",
		Rev:          1,
		UpdatedAt:    time.Now().Add(-time.Minute),
		Capabilities: &proto.SessionCapabilities{Send: true, Read: true},
	}}
	rhub := &relaySpyHub{a2aSpyHub: baseHub}
	svc := assistant.New(assistant.Options{
		Hub:     rhub,
		Devices: &relaySpyDevices{a2aSpyDevices: &a2aSpyDevices{hub: baseHub}, rhub: rhub},
		Store:   func() assistant.Store { return st },
		Logf:    func(string, ...any) {},
	})
	return svc, rhub, st
}

func callNodeTool(t *testing.T, ctx context.Context, svc *assistant.Service, machine, session string, isAssistant bool, name string, args json.RawMessage) proto.ToolResult {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"session_id": session,
		"assistant":  isAssistant,
		"name":       name,
		"args":       args,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, handled, err := svc.NodeRequest(ctx, machine, "mcp.call", raw)
	if err != nil || !handled {
		t.Fatalf("NodeRequest(%s %s) handled=%v err=%v", machine, name, handled, err)
	}
	return out.(proto.ToolResult)
}

func emitSessionsChanged(t *testing.T, svc *assistant.Service, hub *relaySpyHub, machine string, sess proto.Session) {
	t.Helper()
	hub.mu.Lock()
	hub.sessions[machine] = []proto.Session{sess}
	hub.mu.Unlock()
	raw, err := json.Marshal(map[string]any{"sessions": []proto.Session{sess}})
	if err != nil {
		t.Fatal(err)
	}
	svc.NodeEvent(machine, "sessions.changed", raw)
}

func TestAgentSendPassesRelayFromMachine(t *testing.T) {
	svc, hub, _ := newRelayIntegrationService(t)
	ctx := t.Context()

	res := callNodeTool(t, ctx, svc, "mac", "main-0001", true, "agent_send",
		json.RawMessage(`{"machine":"box","session_id":"outside-0001","text":"Please inspect the diff"}`))
	if res.IsError {
		t.Fatalf("agent_send failed: %+v", res)
	}
	dev, sent := hub.lastSend()
	if dev != "box" || sent == nil {
		t.Fatalf("expected send to box, got dev=%q sent=%+v", dev, sent)
	}
	if sent["relay_from_machine"] != "mac" {
		t.Fatalf("relay_from_machine = %#v, want %q", sent["relay_from_machine"], "mac")
	}
	if sent["relay_from_session"] != "main-0001" {
		t.Fatalf("relay_from_session = %#v, want %q", sent["relay_from_session"], "main-0001")
	}
	if sent["relay_from"] == "" {
		t.Fatalf("relay_from missing: %+v", sent)
	}
}

func hasPendingAgentSendReplyWake(t *testing.T, ctx context.Context, st *a2aStoreMem) bool {
	t.Helper()
	var state struct {
		Pending map[string]json.RawMessage `json:"supervise_pending"`
	}
	if _, err := st.Setting(ctx, "assistant.relay", &state); err != nil {
		t.Fatal(err)
	}
	for _, raw := range state.Pending {
		if strings.Contains(string(raw), "agent_send_replies") {
			return true
		}
	}
	return false
}

func TestA2ASendReplyDeduplicatesAgentSendTurnEndWake(t *testing.T) {
	svc, hub, st := newRelayIntegrationService(t)
	ctx := t.Context()

	// 1. Assistant main-0001 sends agent_send to outside-0001 (registers reply wait).
	res := callNodeTool(t, ctx, svc, "mac", "main-0001", true, "agent_send",
		json.RawMessage(`{"machine":"box","session_id":"outside-0001","text":"Check CI status"}`))
	if res.IsError {
		t.Fatalf("agent_send failed: %+v", res)
	}

	// 2. Outside session replies via a2a_send (default wake=true) to mac/main-0001.
	replyRes := callNodeTool(t, ctx, svc, "box", "outside-0001", false, "a2a_send",
		json.RawMessage(`{"machine_id":"mac","session_id":"main-0001","message_id":"reply-dedupe-1","text":"CI is green"}`))
	if replyRes.IsError {
		t.Fatalf("outside a2a_send reply failed: %+v", replyRes)
	}
	if st.taskCount() != 1 {
		t.Fatalf("expected 1 A2A reply task, got %d", st.taskCount())
	}

	// 3. Outside session's turn finishes immediately afterward; must NOT emit a duplicate agent_send_replies wake.
	finished := hub.sessions["box"][0]
	finished.Rev++
	finished.Status = proto.StatusIdle
	finished.UpdatedAt = time.Now().Add(time.Second)
	emitSessionsChanged(t, svc, hub, "box", finished)

	if hasPendingAgentSendReplyWake(t, ctx, st) {
		t.Fatal("duplicate agent_send_replies wake persisted after a2a_send reply")
	}
}

func TestA2ASendNoWakeOrOtherTargetKeepsAgentSendWait(t *testing.T) {
	for _, tc := range []struct {
		name string
		args string
	}{
		{
			name: "wake false keeps wait",
			args: `{"machine_id":"mac","session_id":"main-0001","message_id":"msg-nowake-1","text":"FYI","wake":false}`,
		},
		{
			name: "other target keeps wait",
			args: `{"machine_id":"mac","session_id":"other-0001","message_id":"msg-other-1","text":"Ping other"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, hub, st := newRelayIntegrationService(t)
			ctx := t.Context()

			res := callNodeTool(t, ctx, svc, "mac", "main-0001", true, "agent_send",
				json.RawMessage(`{"machine":"box","session_id":"outside-0001","text":"Check logs"}`))
			if res.IsError {
				t.Fatalf("agent_send failed: %+v", res)
			}
			a2aRes := callNodeTool(t, ctx, svc, "box", "outside-0001", false, "a2a_send", json.RawMessage(tc.args))
			if a2aRes.IsError {
				t.Fatalf("a2a_send failed: %+v", a2aRes)
			}

			finished := hub.sessions["box"][0]
			finished.Rev++
			finished.Status = proto.StatusIdle
			finished.UpdatedAt = time.Now().Add(time.Second)
			emitSessionsChanged(t, svc, hub, "box", finished)

			if !hasPendingAgentSendReplyWake(t, ctx, st) {
				t.Fatalf("expected agent_send_replies wake to remain active when %s", tc.name)
			}
		})
	}
}

func TestOutsideClaudeReportToSupervisorRequiresTaskBinding(t *testing.T) {
	svc, _, _ := newRelayIntegrationService(t)
	ctx := t.Context()

	// Unbound outside Claude is told nobody supervises it (non-error refusal, no wake).
	unbound := callNodeTool(t, ctx, svc, "box", "outside-0001", false, "report_to_supervisor",
		json.RawMessage(`{"kind":"done","text":"Finished check"}`))
	if unbound.IsError || len(unbound.Content) == 0 || !strings.Contains(unbound.Content[0].Text, "Nobody receives this") {
		t.Fatalf("expected unbound no-supervisor response, got: %+v", unbound)
	}

	// Bind outside-0001 to a supervised task via agent_send(task=...).
	sendRes := callNodeTool(t, ctx, svc, "mac", "main-0001", true, "agent_send", json.RawMessage(`{
		"machine":"box",
		"session_id":"outside-0001",
		"text":"Investigate build error",
		"task":{"title":"Fix outside build","done_when":"Build passes"}
	}`))
	if sendRes.IsError {
		t.Fatalf("agent_send with task failed: %+v", sendRes)
	}

	// Bound outside Claude can now report_to_supervisor.
	bound := callNodeTool(t, ctx, svc, "box", "outside-0001", false, "report_to_supervisor",
		json.RawMessage(`{"kind":"done","text":"Build fixed and verified","evidence":["go test passed"]}`))
	if bound.IsError || len(bound.Content) == 0 || strings.Contains(bound.Content[0].Text, "Nobody receives this") {
		t.Fatalf("expected bound report_to_supervisor to succeed, got: %+v", bound)
	}
}
