//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A group guest lists the reply tool and the connector tools the owner named, and nothing of the owner's own.
func TestGroupGuestListsOnlyItsTools(t *testing.T) {
	needsLarkLayer(t)
	ft := newFleetTest(t)
	ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
	ft.f.sessions["mac"] = nil
	ft.s.ext = &guestExt{}
	s := ft.s
	ctx := context.Background()

	machine, session, err := s.StartGroupGuest(ctx, "oc_a/om_1", "answer this", "", []string{"lark_chats", "kb_folder_search"})
	if err != nil {
		t.Fatal(err)
	}
	got := sessionToolNames(t, s, machine, session)
	if !slices.Equal(got, []string{botGroupReplyTool, "lark_chats"}) {
		t.Fatalf("tools: %v", got)
	}
	key, ok, err := s.groupGuestOf(ctx, machine, session)
	if err != nil || !ok || key != "oc_a/om_1" {
		t.Fatalf("group guest: %q %v %v", key, ok, err)
	}
	// The owner's conversation never sees the reply tool.
	owner := sessionToolNames(t, s, machine, "owner")
	if slices.Contains(owner, botGroupReplyTool) {
		t.Fatalf("the owner's conversation lists the reply tool: %v", owner)
	}
}

// A tool that is not a connector's, or that the owner did not name, is dropped before the guest starts.
func TestGroupGuestDropsToolsThatFailTheGuestCheck(t *testing.T) {
	needsLarkLayer(t)
	ft := newFleetTest(t)
	ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
	ft.f.sessions["mac"] = nil
	ft.s.ext = &guestExt{}
	s := ft.s

	machine, session, err := s.StartGroupGuest(context.Background(), "oc_a/om_1", "answer this", "",
		[]string{"agent_start", "not_a_connector", "lark_chats"})
	if err != nil {
		t.Fatal(err)
	}
	tools, ok, err := s.guestOf(context.Background(), machine, session)
	if err != nil || !ok || !slices.Equal(tools, []string{botGroupReplyTool, "lark_chats"}) {
		t.Fatalf("the guest kept a tool it should have dropped: tools=%v ok=%v err=%v", tools, ok, err)
	}
}

// A tool the guest was not given is refused, and the reply tool is the module's, not the assistant's.
func TestGroupGuestRefusesEverythingElse(t *testing.T) {
	needsLarkLayer(t)
	ft := newFleetTest(t)
	ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
	ft.f.sessions["mac"] = nil
	s := ft.s
	ctx := context.Background()

	machine, session, err := s.StartGroupGuest(ctx, "oc_a/om_1", "answer this", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent_start", "kb_read", "phone_call", "lark_chats"} {
		res, handled, err := s.NodeRequest(ctx, machine, "mcp.call", botHandoffCall(session, name))
		if err != nil || !handled {
			t.Fatal(err, handled)
		}
		out, _ := res.(proto.ToolResult)
		if !out.IsError {
			t.Fatalf("%s was allowed: %+v", name, out)
		}
	}
	// The reply tool is the module's: with a turn the module is answering, the call reaches it and it posts through
	// feishu.text carrying the group key's turn, instead of running as one of the assistant's tools.
	if err := ft.st.PutSetting(ctx, "bots.feishu.guest_convs", map[string]any{
		"oc_a/om_1": map[string]any{
			"key": "oc_a/om_1", "chat_id": "oc_a", "started_at": time.Now(), "last_at": time.Now(),
			"turn": map[string]any{"id": "bg_1", "state": "accepted", "at": time.Now()},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var posted []json.RawMessage
	ft.f.answerApp(AppFeishu, assistantwire.FeishuText, func(params json.RawMessage) (any, error) {
		posted = append(posted, append(json.RawMessage(nil), params...))
		return map[string]any{}, nil
	})
	raw, _ := json.Marshal(map[string]any{"session_id": session, "name": botGroupReplyTool, "args": map[string]any{"text": "here is the answer"}})
	res, handled, err := s.NodeRequest(ctx, machine, "mcp.call", raw)
	if err != nil || !handled {
		t.Fatal(err, handled)
	}
	if out, _ := res.(proto.ToolResult); out.IsError || len(posted) != 1 || !bytes.Contains(posted[0], []byte(`"guest":"bg_1"`)) {
		t.Fatalf("the reply tool did not reach the module: %+v, posted %s", out, posted)
	}
}

// A computer with legacy trust="work" hosts a group guest just like any personal computer.
func TestGroupGuestAllowsLegacyWorkMachine(t *testing.T) {
	needsLarkLayer(t)
	ft := newFleetTest(t)
	ft.d.add("work", "Work").trust = "work"
	s := ft.s
	ctx := context.Background()
	if err := s.guestSetGroup(ctx, "work", "sess-work", "oc_a/om_1", []string{botGroupReplyTool}); err != nil {
		t.Fatal(err)
	}
	if got := sessionToolNames(t, s, "work", "sess-work"); !slices.Equal(got, []string{botGroupReplyTool}) {
		t.Fatalf("a legacy work machine's guest tools: %v", got)
	}
	if err := ft.st.PutSetting(ctx, "bots.feishu.guest_convs", map[string]any{
		"oc_a/om_1": map[string]any{
			"key": "oc_a/om_1", "chat_id": "oc_a", "started_at": time.Now(), "last_at": time.Now(),
			"turn": map[string]any{"id": "bg_1", "state": "accepted", "at": time.Now()},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var posted []json.RawMessage
	ft.f.answerApp(AppFeishu, assistantwire.FeishuText, func(params json.RawMessage) (any, error) {
		posted = append(posted, append(json.RawMessage(nil), params...))
		return map[string]any{}, nil
	})
	res := privacyRequest(t, s, "work", "mcp.call", map[string]any{"session_id": "sess-work", "name": botGroupReplyTool, "args": map[string]any{"text": "here is the answer"}})
	if out, _ := res.(proto.ToolResult); out.IsError || len(posted) != 1 || !bytes.Contains(posted[0], []byte(`"guest":"bg_1"`)) {
		t.Fatalf("a legacy work machine did not run the guest tool: %+v, posted %s", out, posted)
	}
}

// A follow-up is one session.send_once carrying the turn's id. A session the node no longer has is larkhost.ErrGuestGone.
func TestGroupGuestFollowUpIsSentOnce(t *testing.T) {
	needsLarkLayer(t)
	ft := newFleetTest(t)
	ft.f.sessions["mac"] = nil // the node the fake hub delivers session.send_once to
	s := ft.s
	ctx := context.Background()
	if err := s.SendGroupGuest(ctx, "mac", "sess-1", "bg_2", "the next question"); err != nil {
		t.Fatal(err)
	}
	sent := ft.f.sentOnce
	if len(sent) != 1 || sent[0]["client_msg_id"] != "bg:bg_2" || sent[0]["session_id"] != "sess-1" {
		t.Fatalf("sent: %v", sent)
	}
	ft.f.failSendOnce = map[string]error{"mac/sess-1": &rpc.Error{Code: codeSessionNotFound}}
	if err := s.SendGroupGuest(ctx, "mac", "sess-1", "bg_3", "again"); !errors.Is(err, larkhost.ErrGuestGone) {
		t.Fatalf("err: %v", err)
	}
}

// storedGuestKinds reads the persisted assistant.guests row straight from the store as session id -> kind. The
// resident book caches the row in memory, so a cleanup after a failed start is observable only through the save.
func storedGuestKinds(t *testing.T, s *Service, ctx context.Context) map[string]string {
	t.Helper()
	var stored map[string]struct {
		Kind string `json:"kind"`
	}
	if _, err := s.store().Setting(ctx, guestsKey, &stored); err != nil {
		t.Fatal(err)
	}
	kinds := make(map[string]string, len(stored))
	for id, g := range stored {
		kinds[id] = g.Kind
	}
	return kinds
}

// A start that fails leaves no guest behind.
func TestGroupGuestDroppedWhenTheStartFails(t *testing.T) {
	needsLarkLayer(t)
	ft := newFleetTest(t)
	ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
	ft.f.sessions["mac"] = nil
	ft.f.failAssistant = context.DeadlineExceeded
	s := ft.s
	if _, _, err := s.StartGroupGuest(context.Background(), "oc_a/om_1", "answer this", "", nil); err == nil {
		t.Fatal("the start was accepted")
	}
	for id, kind := range storedGuestKinds(t, s, context.Background()) {
		if kind == guestKindBotGroup {
			t.Errorf("guest %s left behind", id)
		}
	}
}

// A group guest starts in the guest directory with no profile of the owner's (no snapshot, no memory, no skills),
// including on a computer carrying legacy trust="work".
func TestGroupGuestGetsNoSnapshotAndAllowsLegacyWorkMachine(t *testing.T) {
	needsLarkLayer(t)
	ft := newFleetTest(t)
	ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
	ft.f.sessions["mac"] = nil
	s := ft.s
	ctx := context.Background()

	if _, _, err := s.StartGroupGuest(ctx, "oc_a/om_1", "answer this", "", nil); err != nil {
		t.Fatal(err)
	}
	if len(ft.f.sends) != 1 {
		t.Fatalf("starts: %d", len(ft.f.sends))
	}
	sent := ft.f.sends[0]
	if sent["cwd"] != "/home/me/.persona/guest" {
		t.Fatalf("cwd: %v", sent["cwd"])
	}
	if _, has := sent["config_dir"]; has {
		t.Fatalf("the guest started with the owner's profile: %v", sent["config_dir"])
	}
	if len(ft.f.prepared) != 0 {
		t.Fatalf("the owner's assistant directory was prepared: %v", ft.f.prepared)
	}
	// A computer carrying legacy trust="work" hosts the guest the same way.
	ft.d.add("work", "Work").trust = "work"
	ft.f.hello.Assistant = assistantwire.Placement{MachineID: "work", Machines: []string{"work"}}
	ft.f.sessions["work"] = nil
	if _, _, err := s.StartGroupGuest(ctx, "oc_a/om_2", "answer this", "", nil); err != nil {
		t.Fatalf("a legacy work machine did not host the guest: %v", err)
	}
	if len(ft.f.sends) != 2 {
		t.Fatalf("the guest did not start on the legacy work machine: %d starts", len(ft.f.sends))
	}
}

// GuestIsolation runtime (#20011): a group guest adopts the runtime session_id when guest_runtime=true, keeps the
// placeholder mapping so follow-up MCP callbacks carrying the placeholder ID resolve to the active runtime session
// bound in bots.feishu.guest_convs, and rejects a mismatched session_id when guest_runtime=false.
func TestGroupGuestAdoptsGuestRuntimeSessionIDAndMapsFollowUpMCP(t *testing.T) {
	needsLarkLayer(t)

	t.Run("group guest adopts runtime session_id and maps placeholder MCP calls on follow-up turns", func(t *testing.T) {
		ft := newFleetTest(t)
		ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
		ft.f.sessions["mac"] = nil
		ft.s.ext = &guestExt{}
		s := ft.s
		ctx := context.Background()

		const runtimeSID = "agy-group-7"
		placeholderID := ""
		ft.f.assistantAnswer = func(a map[string]any) map[string]any {
			placeholderID, _ = a["new_session_id"].(string)
			return map[string]any{"session_id": runtimeSID, "guest_runtime": true}
		}

		machine, session, err := s.StartGroupGuest(ctx, "oc_a/om_1", "first question", "agy", []string{"lark_chats"})
		if err != nil {
			t.Fatalf("StartGroupGuest failed: %v", err)
		}
		if machine != "mac" || session != runtimeSID {
			t.Fatalf("StartGroupGuest = (%q, %q), want (mac, %q)", machine, session, runtimeSID)
		}
		if placeholderID == "" || placeholderID == runtimeSID {
			t.Fatalf("placeholderID = %q, want distinct UUID", placeholderID)
		}

		// Both placeholder and adopted runtime session resolve groupGuestOf and expose only the guest's tools.
		for _, sid := range []string{placeholderID, runtimeSID} {
			key, ok, err := s.groupGuestOf(ctx, machine, sid)
			if err != nil || !ok || key != "oc_a/om_1" {
				t.Fatalf("groupGuestOf(%q) = (%q, %v, %v), want oc_a/om_1", sid, key, ok, err)
			}
			if got := sessionToolNames(t, s, machine, sid); !slices.Equal(got, []string{botGroupReplyTool, "lark_chats"}) {
				t.Fatalf("tools(%q) = %v, want [%s lark_chats]", sid, got, botGroupReplyTool)
			}
		}

		// Follow-up turn bound in bots.feishu.guest_convs to the adopted runtime session_id:
		// node's guestMCPSessionID sends placeholderID on mcp.call, and fleet_events maps it via guestEffectiveSession.
		if err := ft.st.PutSetting(ctx, "bots.feishu.guest_convs", map[string]any{
			"oc_a/om_1": map[string]any{
				"key": "oc_a/om_1", "chat_id": "oc_a", "machine": machine, "session": runtimeSID,
				"started_at": time.Now(), "last_at": time.Now(),
				"turn": map[string]any{"id": "bg_2", "state": "accepted", "at": time.Now()},
			},
		}); err != nil {
			t.Fatal(err)
		}
		var posted []json.RawMessage
		ft.f.answerApp(AppFeishu, assistantwire.FeishuText, func(params json.RawMessage) (any, error) {
			posted = append(posted, append(json.RawMessage(nil), params...))
			return map[string]any{}, nil
		})
		raw, _ := json.Marshal(map[string]any{
			"session_id": placeholderID,
			"guest":      true,
			"name":       botGroupReplyTool,
			"args":       map[string]any{"text": "follow-up answer via placeholder"},
		})
		res, handled, err := s.NodeRequest(ctx, machine, "mcp.call", raw)
		if err != nil || !handled {
			t.Fatalf("NodeRequest mcp.call: handled=%v err=%v", handled, err)
		}
		if out, _ := res.(proto.ToolResult); out.IsError || len(posted) != 1 || !bytes.Contains(posted[0], []byte(`"guest":"bg_2"`)) {
			t.Fatalf("follow-up bot_group_reply via placeholder failed: %+v, posted=%s", out, posted)
		}

		// A second reply on the same already-posted turn is rejected.
		rawAgain, _ := json.Marshal(map[string]any{
			"session_id": placeholderID,
			"guest":      true,
			"name":       botGroupReplyTool,
			"args":       map[string]any{"text": "duplicate answer"},
		})
		resAgain, _, err := s.NodeRequest(ctx, machine, "mcp.call", rawAgain)
		if err != nil {
			t.Fatal(err)
		}
		if out, _ := resAgain.(proto.ToolResult); !out.IsError {
			t.Fatalf("already-posted turn unexpectedly accepted a second reply: %+v", out)
		}
	})

	t.Run("superseded runtime session calling via placeholder is rejected by lark guest ownership check", func(t *testing.T) {
		ft := newFleetTest(t)
		ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
		ft.f.sessions["mac"] = nil
		s := ft.s
		ctx := context.Background()

		const oldRuntimeSID = "agy-group-old"
		placeholderID := ""
		ft.f.assistantAnswer = func(a map[string]any) map[string]any {
			placeholderID, _ = a["new_session_id"].(string)
			return map[string]any{"session_id": oldRuntimeSID, "guest_runtime": true}
		}
		machine, session, err := s.StartGroupGuest(ctx, "oc_a/om_superseded", "old question", "agy", nil)
		if err != nil || session != oldRuntimeSID {
			t.Fatalf("StartGroupGuest = (%q, %q, %v), want %q", machine, session, err, oldRuntimeSID)
		}
		// bots.feishu.guest_convs has moved on to a newer replacement session for the active turn.
		if err := ft.st.PutSetting(ctx, "bots.feishu.guest_convs", map[string]any{
			"oc_a/om_superseded": map[string]any{
				"key": "oc_a/om_superseded", "chat_id": "oc_a", "machine": machine, "session": "agy-group-replacement",
				"started_at": time.Now(), "last_at": time.Now(),
				"turn": map[string]any{"id": "bg_new", "state": "accepted", "at": time.Now()},
			},
		}); err != nil {
			t.Fatal(err)
		}
		var posted int
		ft.f.answerApp(AppFeishu, assistantwire.FeishuText, func(json.RawMessage) (any, error) {
			posted++
			return map[string]any{}, nil
		})
		raw, _ := json.Marshal(map[string]any{
			"session_id": placeholderID,
			"guest":      true,
			"name":       botGroupReplyTool,
			"args":       map[string]any{"text": "late reply from superseded session"},
		})
		res, handled, err := s.NodeRequest(ctx, machine, "mcp.call", raw)
		if err != nil || !handled {
			t.Fatalf("NodeRequest mcp.call: handled=%v err=%v", handled, err)
		}
		if out, _ := res.(proto.ToolResult); !out.IsError || posted != 0 {
			t.Fatalf("superseded placeholder call must be rejected: res=%+v posted=%d", out, posted)
		}
	})

	t.Run("group guest refuses mismatched session_id when guest_runtime is false", func(t *testing.T) {
		ft := newFleetTest(t)
		ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
		ft.f.sessions["mac"] = nil
		s := ft.s
		ft.f.assistantAnswer = func(map[string]any) map[string]any {
			return map[string]any{"session_id": "agy-group-unverified"}
		}
		if _, _, err := s.StartGroupGuest(context.Background(), "oc_a/om_2", "answer this", "agy", nil); err == nil {
			t.Fatal("expected StartGroupGuest to refuse mismatched session_id without guest_runtime=true")
		}
		if kinds := storedGuestKinds(t, s, context.Background()); len(kinds) != 0 {
			t.Fatalf("failed group guest left registrations behind: %v", kinds)
		}
	})

	t.Run("handoff guest adopts runtime session_id when guest_runtime is true", func(t *testing.T) {
		ft := newFleetTest(t)
		ft.f.hello.Assistant = assistantwire.Placement{MachineID: "mac", Machines: []string{"mac"}}
		ft.f.sessions["mac"] = nil
		s := ft.s
		ctx := context.Background()

		const runtimeSID = "agy-handoff-3"
		placeholderID := ""
		ft.f.assistantAnswer = func(a map[string]any) map[string]any {
			placeholderID, _ = a["new_session_id"].(string)
			return map[string]any{"session_id": runtimeSID, "guest_runtime": true}
		}

		machine, session, err := s.StartHandoffGuest(ctx, "bh_agy_1", "answer this", "agy")
		if err != nil {
			t.Fatalf("StartHandoffGuest failed: %v", err)
		}
		if machine != "mac" || session != runtimeSID {
			t.Fatalf("StartHandoffGuest = (%q, %q), want (mac, %q)", machine, session, runtimeSID)
		}
		for _, sid := range []string{placeholderID, runtimeSID} {
			id, ok, err := s.handoffOf(ctx, machine, sid)
			if err != nil || !ok || id != "bh_agy_1" {
				t.Fatalf("handoffOf(%q) = (%q, %v, %v), want bh_agy_1", sid, id, ok, err)
			}
			if got := sessionToolNames(t, s, machine, sid); !slices.Equal(got, []string{botGroupReplyTool}) {
				t.Fatalf("handoff tools(%q) = %v, want [%s]", sid, got, botGroupReplyTool)
			}
		}
	})
}
