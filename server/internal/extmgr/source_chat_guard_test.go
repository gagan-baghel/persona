package extmgr

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func putChannelAnchor(t *testing.T, ms *memStore, machine, session, chatID string, previous ...map[string]any) {
	t.Helper()
	key := machine + "/" + session
	entry := map[string]any{
		"contribution": "larkx",
		"chat_id":      chatID,
		"reply_to":     "msg-1",
		"sequence":     57,
	}
	if len(previous) > 0 {
		entry["previous"] = previous
	}
	state := map[string]any{"channel_anchor": map[string]any{key: entry}}
	if err := ms.PutSetting(context.Background(), channelsStateKey, state); err != nil {
		t.Fatal(err)
	}
}

func resultText(res proto.ToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func TestSourceChatSendRefusalBlocksSameChat(t *testing.T) {
	ms := newMemStore()
	putChannelAnchor(t, ms, "box", "sess-lark", "chat-779")
	h := &Manager{store: ms}

	// Bare larkx_send to the source chat is refused with the model instruction.
	res, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-lark"},
		"larkx_send", json.RawMessage(`{"chat":"chat-779","text":"hi"}`))
	if !blocked || !res.IsError {
		t.Fatalf("same-chat send = blocked=%v res=%+v, want error refusal", blocked, res)
	}
	if got := resultText(res); !strings.Contains(got, "自动发回该会话") {
		t.Fatalf("refusal missing the exact instruction: %q", got)
	}

	// The folded wire form the AGY runtime actually sends is recognized too.
	res, blocked = h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-lark"},
		"persona_tool_call", json.RawMessage(`{"name":"larkx_send","arguments":{"chat":"chat-779"}}`))
	if !blocked || !res.IsError {
		t.Fatalf("folded same-chat send = blocked=%v res=%+v", blocked, res)
	}

	// A different chat is left to the normal gate.
	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-lark"},
		"larkx_send", json.RawMessage(`{"chat":"chat-other"}`)); blocked {
		t.Fatal("send to another chat must not be blocked")
	}

	// Another session without an anchor is untouched.
	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-other"},
		"larkx_send", json.RawMessage(`{"chat":"chat-779"}`)); blocked {
		t.Fatal("unrelated session must not be blocked")
	}
}

func TestSourceChatSendRefusalBlocksDMByPeer(t *testing.T) {
	ms := newMemStore()
	putChannelAnchor(t, ms, "box", "sess-dm", "dm-chat")
	h := &Manager{
		store: ms,
		larkxPeerUser: func(_ context.Context, chatID string) (string, bool, error) {
			if chatID == "dm-chat" {
				return "peer-9", true, nil
			}
			return "", false, nil
		},
	}

	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-dm"},
		"larkx_send_dm", json.RawMessage(`{"user":"peer-9"}`)); !blocked {
		t.Fatal("larkx_send_dm to the source peer must be blocked")
	}
	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-dm"},
		"larkx_send_dm", json.RawMessage(`{"user":"peer-other"}`)); blocked {
		t.Fatal("larkx_send_dm to another person must not be blocked")
	}
}

func TestSourceChatSendRefusalIgnoresPreviousDestinations(t *testing.T) {
	ms := newMemStore()
	// The conversation was re-targeted from chat-old to chat-new; chat-old lives
	// only in Previous. A manual send to the old chat is a genuine cross-chat
	// send and must keep the normal approval gate, while the current source is
	// still protected.
	putChannelAnchor(t, ms, "box", "sess-retarget", "chat-new",
		map[string]any{"contribution": "larkx", "chat_id": "chat-old", "reply_to": "msg-old", "sequence": 1})
	h := &Manager{store: ms}

	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-retarget"},
		"larkx_send", json.RawMessage(`{"chat":"chat-old"}`)); blocked {
		t.Fatal("send to a Previous destination must not be hard-refused")
	}
	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-retarget"},
		"larkx_send", json.RawMessage(`{"chat":"chat-new"}`)); !blocked {
		t.Fatal("send to the current anchor chat must still be refused")
	}
}

func TestSourceChatSendRefusalGroupSourceDoesNotResolveDMPeer(t *testing.T) {
	ms := newMemStore()
	putChannelAnchor(t, ms, "box", "sess-group", "group-chat")
	h := &Manager{
		store: ms,
		// A group chat's inbox "sender" is the latest author, not a DM peer. The
		// concrete resolver only returns peers for kind='dm' items; simulate
		// that by returning not-found for the group chat.
		larkxPeerUser: func(_ context.Context, chatID string) (string, bool, error) {
			if chatID == "group-chat" {
				return "", false, nil
			}
			return "peer-9", true, nil
		},
	}
	// Without a proven DM peer, larkx_send_dm fails open to the approval gate
	// rather than guessing that a group member is the source peer.
	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-group"},
		"larkx_send_dm", json.RawMessage(`{"user":"group-author"}`)); blocked {
		t.Fatal("group source must not match larkx_send_dm against a chat author")
	}
	// The same group chat still blocks larkx_send by chat id.
	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-group"},
		"larkx_send", json.RawMessage(`{"chat":"group-chat"}`)); !blocked {
		t.Fatal("same-group larkx_send must still be refused")
	}
}

func TestSourceChatSendRefusalFailsOpenWithoutPeerMapping(t *testing.T) {
	ms := newMemStore()
	putChannelAnchor(t, ms, "box", "sess-dm2", "dm-chat")
	h := &Manager{store: ms} // no peer resolver and a non-*db.DB store
	// An unresolved DM peer cannot be proven equal: leave it to the approval gate.
	if _, blocked := h.sourceChatSendRefusal(context.Background(), asker{machine: "box", session: "sess-dm2"},
		"larkx_send_dm", json.RawMessage(`{"user":"peer-9"}`)); blocked {
		t.Fatal("unresolved DM peer must fail open")
	}
}

func TestCallConnectorGuardNeverOpensCard(t *testing.T) {
	ms := newMemStore()
	putChannelAnchor(t, ms, "box", "sess-card", "chat-card")
	cards := 0
	h := &Manager{
		store: ms,
		opts: Options{Ask: func(context.Context, proto.Interaction) (proto.Resolution, error) {
			cards++
			allow := false
			return proto.Resolution{Allow: &allow}, nil
		}},
	}
	res := h.callConnector(context.Background(), asker{machine: "box", session: "sess-card"},
		"larkx_send", json.RawMessage(`{"chat":"chat-card","text":"dup"}`))
	if !res.IsError {
		t.Fatalf("guard result must be an error tool result, got %+v", res)
	}
	if cards != 0 {
		t.Fatalf("a phone approval was requested %d times despite the hard refusal", cards)
	}
}
