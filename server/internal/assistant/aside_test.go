//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/aside"
	"github.com/nwverse/persona/server/internal/proto"
)

func asideService(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.setSessions("server",
		proto.Session{SessionID: "main1", Assistant: true, Title: "Main chat", Status: proto.StatusIdle},
		proto.Session{SessionID: "ord1", Assistant: true, Title: "Trip", Status: proto.StatusIdle},
		proto.Session{SessionID: "side1", Assistant: true, Title: "Who is blocked?", Status: proto.StatusIdle},
		proto.Session{SessionID: "inbox1", Assistant: true, Title: "Inbox", Status: proto.StatusIdle},
		proto.Session{SessionID: "health1", Assistant: true, Space: SpaceHealth, Title: "Sleep", Status: proto.StatusIdle})
	s := newServiceOn(t, f, &memStore{})
	setSettings(t, s, func(v *Settings) { v.MachineID, v.Main = "server", "main1" })
	s.originSet(t.Context(), "server", "side1", OriginAside, "main1", "")
	s.originSet(t.Context(), "server", "inbox1", OriginInbox, "lark:f1:1", "")
	return s, f
}

// Side chats discover the source's tools, all but the main-only resource_lane_control, and use the source's authority.
func TestAsideInheritsToolsAndCaller(t *testing.T) {
	s, _ := asideService(t)
	ctx := t.Context()
	names := func(id string) []string {
		var out []string
		for _, tool := range s.sessionMCPTools(ctx, "server", id, true, false) {
			out = append(out, tool.Name)
		}
		return out
	}
	side, main := names("side1"), names("main1")
	if lanes := slices.DeleteFunc(slices.Clone(main), func(n string) bool { return n == "resource_lane_control" }); !slices.Equal(side, lanes) || len(lanes) != len(main)-1 || !slices.Contains(side, "agent_start") || !slices.Contains(side, "interaction_answer") {
		t.Fatalf("side tools differ from source: side=%v source=%v", side, main)
	}
	if parent, isSide, err := s.asideAuthority(ctx, "server", "side1", OriginAside); err != nil || !isSide || parent != "main1" {
		t.Fatalf("source authority = %q %v %v", parent, isSide, err)
	}
	// Both entry points may use ordinary mutable tools. Agent dispatch attribution is tested separately.
	for _, entry := range []string{"Tool", "MCP"} {
		args := json.RawMessage(`{"title":"side authority check ` + entry + `"}`)
		var res proto.ToolResult
		if entry == "Tool" {
			res = s.Tool(ctx, ToolCall{MachineID: "server", SessionID: "side1", Name: "todo_create", Arguments: args})
		} else {
			res = s.mcpCallWithOrigin(ctx, "server", "side1", "todo_create", args, true, OriginAside)
		}
		if res.IsError {
			t.Fatalf("%s write: %+v", entry, res)
		}
	}
	if todoCount(s) != 2 {
		t.Fatalf("created %d tasks", todoCount(s))
	}
}

func TestAsideUnknownSourceRefused(t *testing.T) {
	s, _ := asideService(t)
	for _, id := range []string{"unbooked", "side1"} {
		if id == "side1" {
			s.originSet(t.Context(), "server", id, OriginAside, id, "")
		}
		if _, _, err := s.asideAuthority(t.Context(), "server", id, OriginAside); err == nil {
			t.Fatalf("%s accepted", id)
		}
	}
	s = newServiceOn(t, newFakeHub().withMachine(), originErrorStore{&memStore{}})
	if _, _, err := s.asideAuthority(t.Context(), "server", "side1", OriginAside); err == nil {
		t.Fatal("unreadable origins accepted")
	}
}

// Each send to a side chat attests its origin again (a node reload keeps it read-only); it never supervises.
func TestAsideOriginAndSupervision(t *testing.T) {
	s, _ := asideService(t)
	ctx := t.Context()
	if origin, known := s.managerOriginDecision(ctx, "server", "side1", "", false); origin != OriginAside || !known {
		t.Fatalf("side chat origin decision = %q, %v", origin, known)
	}
	if origin, known := s.managerOriginDecision(ctx, "other", "side1", "", false); origin != "" || known {
		t.Fatalf("side chat on another machine = %q, %v: want unknown", origin, known)
	}
	if s.liveSideSupervisor(ctx, "side1") {
		t.Fatal("a side chat can supervise")
	}
	if parent, side, known, _ := s.asideParent(ctx, "server", "side1"); parent != "main1" || !side || !known {
		t.Fatalf("side chat parent = %q, %v, %v", parent, side, known)
	}
}

// A side chat takes no message from another conversation and is not listed to one.
func TestAsideNotReachableFromConversations(t *testing.T) {
	s, f := asideService(t)
	if _, err := s.toolConversationSend(t.Context(), "ord1", json.RawMessage(`{"id":"side1","text":"take over"}`)); err == nil ||
		!strings.Contains(err.Error(), "read-only side chat") {
		t.Fatalf("conversation_send to a side chat = %v", err)
	}
	list, err := s.toolConversationsList(t.Context(), "ord1", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(list, "side1") || !strings.Contains(list, "main1") {
		t.Fatalf("conversations_list:\n%s", list)
	}
	f.mu.Lock()
	sends := len(f.sends)
	f.mu.Unlock()
	if sends != 0 {
		t.Fatalf("%d sends", sends)
	}
}

// Opening a side chat: refused before anything when the question is empty, the conversation cannot have one or the
// node is too old (never a plain branch); else the origin is noted before the node copies the conversation, and the
// question goes in as the copy's first message behind the side chat's note.
func TestOpenAside(t *testing.T) {
	s, f := asideService(t)
	ctx := t.Context()
	if status, code := aside.SideChatRefusal(func() error {
		_, err := s.asides().OpenSideChat(ctx, "server", "main1", aside.SideQuestion{Text: "  "}, "en")
		return err
	}()); status != http.StatusBadRequest || code != "aside_text_required" {
		t.Fatalf("empty question: %d %s", status, code)
	}
	for _, id := range []string{"side1", "inbox1", "nope"} {
		_, err := s.asides().OpenSideChat(ctx, "server", id, aside.SideQuestion{Text: "hi"}, "en")
		if status, code := aside.SideChatRefusal(err); status != http.StatusConflict || code != "aside_unsupported" {
			t.Fatalf("%s: %d %s (%v)", id, status, code, err)
		}
	}
	// No node announcement (an old node): refused, never a plain branch.
	if _, err := s.asides().OpenSideChat(ctx, "server", "main1", aside.SideQuestion{Text: "hi"}, "en"); func() string { _, c := aside.SideChatRefusal(err); return c }() != "aside_unsupported" {
		t.Fatalf("an old node: %v", err)
	}
	s.asides().AnnounceSideChats(func(string) bool { return true })

	var asked map[string]any
	notedFirst := false
	f.answerNode(DeviceAssistantAside, func(_ string, raw json.RawMessage) (any, error) {
		_ = json.Unmarshal(raw, &asked)
		id, _ := asked["new_session_id"].(string)
		notedFirst = s.isAside(context.Background(), id)
		return map[string]any{"session_id": id, "mid_turn": true, "agent": "claude", "parent": "main1"}, nil
	})
	res, err := s.asides().OpenSideChat(ctx, "server", "main1", aside.SideQuestion{Text: "What did the release Agent say?", ClientMsgID: "c1"}, "en")
	if err != nil {
		t.Fatal(err)
	}
	if asked["session_id"] != "main1" || res.SessionID == "" || res.SessionID != asked["new_session_id"] || !notedFirst {
		t.Fatalf("asked %v, result %+v, origin noted first %v", asked, res, notedFirst)
	}
	if parent, side, _, _ := s.asideParent(ctx, "server", res.SessionID); !side || parent != "main1" {
		t.Fatalf("side %s: parent %q aside %v", res.SessionID, parent, side)
	}
	f.mu.Lock()
	var first map[string]any
	for _, p := range f.sends {
		if p["session_id"] == res.SessionID {
			first = p
		}
	}
	f.mu.Unlock()
	text, _ := first["text"].(string)
	if first == nil || first["origin"] != OriginAside || first["client_msg_id"] != "c1" ||
		!strings.Contains(text, "By default, only read, search and answer") || !strings.Contains(text, "except the turn it was still answering") ||
		!strings.HasSuffix(text, "What did the release Agent say?") {
		t.Fatalf("first message: %v", first)
	}
	if instr, _ := first["supervision_instructions"].(string); instr != "" {
		t.Fatalf("a side chat was given supervision instructions: %q", instr)
	}
	// Space conversations (including Health) may open read-only side chats.
	if res, err := s.asides().OpenSideChat(ctx, "server", "health1", aside.SideQuestion{Text: "Summarize sleep trend"}, "en"); err != nil || res.SessionID == "" {
		t.Fatalf("space openAside: %+v %v", res, err)
	}
}

// A relay keeps side identity while source authority and task supervision remain inherited.
func TestAsideCanWakeSource(t *testing.T) {
	for _, entry := range []string{"Tool", "MCP"} {
		t.Run(entry, func(t *testing.T) {
			s, f := asideService(t)
			f.setSessions("server", proto.Session{SessionID: "main1", Assistant: true, Status: proto.StatusWorking}, proto.Session{SessionID: "side1", Assistant: true, Status: proto.StatusIdle})
			args := json.RawMessage(`{"id":"main1","text":"please take over","wake":true}`)
			var res proto.ToolResult
			if entry == "Tool" {
				res = s.Tool(t.Context(), ToolCall{MachineID: "server", SessionID: "side1", Name: "conversation_send", Arguments: args})
			} else {
				res = s.mcpCallWithOrigin(t.Context(), "server", "side1", "conversation_send", args, true, OriginAside)
			}
			if res.IsError {
				t.Fatalf("side send: %+v", res)
			}
			s.relays.mu.Lock()
			q := append([]relayMsg(nil), s.relays.st.Queue["main1"]...)
			s.relays.mu.Unlock()
			if len(q) != 1 || q[0].From != "side1" || q[0].Text != "please take over" {
				t.Fatalf("source queue = %+v", q)
			}
			if _, err := s.toolConversationSend(t.Context(), "main1", args); err == nil {
				t.Fatal("ordinary self send accepted")
			}
		})
	}
}
