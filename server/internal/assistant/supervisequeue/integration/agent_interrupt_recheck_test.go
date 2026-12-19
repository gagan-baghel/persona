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
	"github.com/nwverse/persona/server/internal/proto"
)

type interruptTestHub struct {
	mu           sync.Mutex
	devices      []assistant.Device
	sessions     map[string][]proto.Session
	cards        chan proto.Interaction
	seenCard     map[string]bool
	interrupts   int
	sends        int
	interruptRes map[string]any
}

func newInterruptTestHub() *interruptTestHub {
	return &interruptTestHub{
		devices: []assistant.Device{
			{ID: "server", Name: "Server", Online: true, Reachable: true},
			{ID: "box", Name: "Box", Online: true, Reachable: true},
		},
		sessions: map[string][]proto.Session{
			"server": {{
				MachineID: "server", SessionID: "health-conv", Assistant: true,
				Space: assistant.SpaceHealth, Status: proto.StatusIdle,
			}},
		},
		cards:        make(chan proto.Interaction, 16),
		seenCard:     map[string]bool{},
		interruptRes: map[string]any{"ok": true, "settled": true},
	}
}

func (*interruptTestHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Owner: "owner", Locale: "en", Assistant: assistant.Placement{MachineID: "server"}}, nil
}

func (h *interruptTestHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch call.Method {
	case assistant.DeviceDevicesList:
		return json.Marshal(map[string]any{"devices": h.devices, "complete": true})
	case assistant.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": h.sessions[call.Device]})
	case assistant.DeviceSessionGet:
		var args struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &args)
		for _, s := range h.sessions[call.Device] {
			if s.SessionID == args.SessionID {
				return json.Marshal(map[string]any{"session": s, "ok": true})
			}
		}
		return json.RawMessage(`{"ok":false}`), nil
	case "session.interrupt":
		h.interrupts++
		return json.Marshal(h.interruptRes)
	case assistant.DeviceSessionSend:
		h.sends++
		return json.Marshal(map[string]any{"ok": true})
	default:
		return json.RawMessage(`{}`), nil
	}
}

func (*interruptTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*interruptTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*interruptTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*interruptTestHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (*interruptTestHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}

func (h *interruptTestHub) recordCard(ix proto.Interaction) {
	if ix.ID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.seenCard[ix.ID] {
		return
	}
	h.seenCard[ix.ID] = true
	h.cards <- ix
}

func (h *interruptTestHub) Tell(event string, payload any) error {
	if event == assistantwire.EventFleetInteraction {
		if fi, ok := payload.(assistantwire.FleetInteraction); ok {
			h.recordCard(fi.Interaction)
		}
	}
	return nil
}

func (h *interruptTestHub) Snapshot(_ context.Context, snap assistant.Snapshot) (assistant.SnapshotResult, error) {
	for _, ix := range snap.Interactions {
		h.recordCard(ix)
	}
	return assistant.SnapshotResult{}, nil
}

func (h *interruptTestHub) setTarget(sessions ...proto.Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions["box"] = sessions
}

func (h *interruptTestHub) counts() (interrupts, sends int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.interrupts, h.sends
}

func toolResultText(res proto.ToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

// runInterruptWithPhoneWait starts agent_interrupt from a health-space conversation (so a phone confirmation card
// opens), invokes whileWaiting once the card is live, approves the card, and returns the tool result and text.
func runInterruptWithPhoneWait(t *testing.T, svc *assistant.Service, h *interruptTestHub, args map[string]any, whileWaiting func()) (proto.ToolResult, string) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan proto.ToolResult, 1)
	go func() {
		done <- svc.Tool(t.Context(), assistant.ToolCall{
			MachineID: "server", SessionID: "health-conv", Name: "agent_interrupt", Arguments: raw,
		})
	}()
	var card proto.Interaction
	select {
	case card = <-h.cards:
	case res := <-done:
		t.Fatalf("agent_interrupt returned before phone confirmation card: isError=%v text=%q", res.IsError, toolResultText(res))
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for phone confirmation card")
	}
	if whileWaiting != nil {
		whileWaiting()
	}
	if _, err := svc.Action(t.Context(), assistant.Action{
		Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(`{"allow":true}`),
	}); err != nil {
		t.Fatalf("answer card: %v", err)
	}
	select {
	case res := <-done:
		return res, toolResultText(res)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for agent_interrupt result")
		return proto.ToolResult{}, ""
	}
}

func TestAgentInterruptRechecksStatusAfterPhoneConfirmation(t *testing.T) {
	working := proto.Session{
		MachineID: "box", SessionID: "s1abcdef", Cwd: "/code/app", Agent: "claude",
		Space: assistant.SpaceHealth, Status: proto.StatusWorking, State: proto.StateWorking, UpdatedAt: time.Now(),
	}

	t.Run("turn finishes while confirming skips session.interrupt", func(t *testing.T) {
		h := newInterruptTestHub()
		h.setTarget(working)
		svc := assistant.New(assistant.Options{Hub: h, Logf: t.Logf})

		res, text := runInterruptWithPhoneWait(t, svc, h, map[string]any{"machine": "box", "session_id": "s1abcdef"}, func() {
			idle := working
			idle.Status, idle.State = proto.StatusIdle, proto.StateIdle
			h.setTarget(idle)
		})
		if res.IsError {
			t.Fatalf("unexpected error: %s", text)
		}
		if !strings.Contains(text, "was not working: nothing to stop") {
			t.Fatalf("result = %q, want was not working", text)
		}
		if ints, _ := h.counts(); ints != 0 {
			t.Fatalf("session.interrupt called %d times on idle agent, want 0", ints)
		}
	})

	t.Run("turn finishes with background work while confirming reports turn over without interrupt", func(t *testing.T) {
		h := newInterruptTestHub()
		h.setTarget(working)
		svc := assistant.New(assistant.Options{Hub: h, Logf: t.Logf})

		res, text := runInterruptWithPhoneWait(t, svc, h, map[string]any{"machine": "box", "session_id": "s1abcdef"}, func() {
			bg := working
			bg.Status, bg.State = proto.StatusIdle, proto.StateWorking
			bg.Background = []proto.BackgroundTask{{ID: "b1"}}
			h.setTarget(bg)
		})
		if res.IsError {
			t.Fatalf("unexpected error: %s", text)
		}
		if !strings.Contains(text, "had already ended its turn") || !strings.Contains(text, "background work is still running") {
			t.Fatalf("result = %q, want background work notice", text)
		}
		if ints, _ := h.counts(); ints != 0 {
			t.Fatalf("session.interrupt called %d times, want 0", ints)
		}
	})

	t.Run("agent stops while confirming errors without interrupt or send", func(t *testing.T) {
		h := newInterruptTestHub()
		h.setTarget(working)
		svc := assistant.New(assistant.Options{Hub: h, Logf: t.Logf})

		res, text := runInterruptWithPhoneWait(t, svc, h, map[string]any{"machine": "box", "session_id": "s1abcdef", "then": "keep going"}, func() {
			stopped := working
			stopped.Status, stopped.State = proto.StatusOffline, proto.StateIdle
			h.setTarget(stopped)
		})
		if !res.IsError || !strings.Contains(text, "stopped while the user was asked") {
			t.Fatalf("result = %+v (%q), want stopped-while-asked error", res, text)
		}
		if ints, sends := h.counts(); ints != 0 || sends != 0 {
			t.Fatalf("interrupts=%d sends=%d, want 0/0", ints, sends)
		}
	})

	t.Run("agent disappears while confirming errors without interrupt or send", func(t *testing.T) {
		h := newInterruptTestHub()
		h.setTarget(working)
		svc := assistant.New(assistant.Options{Hub: h, Logf: t.Logf})

		res, text := runInterruptWithPhoneWait(t, svc, h, map[string]any{"machine": "box", "session_id": "s1abcdef", "then": "keep going"}, func() {
			h.setTarget()
		})
		if !res.IsError || !strings.Contains(text, "no longer listed") {
			t.Fatalf("result = %+v (%q), want no-longer-listed error", res, text)
		}
		if ints, sends := h.counts(); ints != 0 || sends != 0 {
			t.Fatalf("interrupts=%d sends=%d, want 0/0", ints, sends)
		}
	})

	t.Run("unknown status after confirmation still calls session.interrupt", func(t *testing.T) {
		h := newInterruptTestHub()
		h.setTarget(working)
		svc := assistant.New(assistant.Options{Hub: h, Logf: t.Logf})

		res, text := runInterruptWithPhoneWait(t, svc, h, map[string]any{"machine": "box", "session_id": "s1abcdef"}, func() {
			unk := working
			unk.Status = proto.StatusUnknown
			h.setTarget(unk)
		})
		if res.IsError || !strings.Contains(text, "Stopped") {
			t.Fatalf("result = %+v (%q), want Stopped", res, text)
		}
		if ints, _ := h.counts(); ints != 1 {
			t.Fatalf("session.interrupt called %d times, want 1", ints)
		}
	})

	t.Run("node not_running response reports was not working instead of Stopped", func(t *testing.T) {
		for _, tc := range []struct {
			name, then, want string
			wantSends        int
		}{
			{"plain stop", "", "was not working: nothing to stop", 0},
			{"with then", "continue", "was not working: sent the new instruction", 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := newInterruptTestHub()
				h.setTarget(working)
				h.interruptRes = map[string]any{"ok": true, "settled": true, "not_running": true}
				svc := assistant.New(assistant.Options{Hub: h, Logf: t.Logf})

				args := map[string]any{"machine": "box", "session_id": "s1abcdef"}
				if tc.then != "" {
					args["then"] = tc.then
				}
				res, text := runInterruptWithPhoneWait(t, svc, h, args, nil)
				if res.IsError || strings.Contains(text, "Stopped") || !strings.Contains(text, tc.want) {
					t.Fatalf("result = %+v (%q), want %q", res, text, tc.want)
				}
				if ints, sends := h.counts(); ints != 1 || sends != tc.wantSends {
					t.Fatalf("interrupts=%d sends=%d, want 1/%d", ints, sends, tc.wantSends)
				}
			})
		}
	})
}
