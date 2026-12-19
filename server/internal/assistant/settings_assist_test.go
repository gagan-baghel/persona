//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestSettingsAssistOriginHiddenFromConversationsList(t *testing.T) {
	s, _ := asideService(t)
	ctx := t.Context()
	s.originSet(ctx, "server", "side1", OriginSettingsAssist, "main1", "")
	if !s.isAside(ctx, "side1") {
		t.Fatal("settings aside is not recognized as a side conversation")
	}
	list, err := s.toolConversationsList(ctx, "ord1", json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(list, "side1") || !strings.Contains(list, "main1") {
		t.Fatalf("conversations_list leaked the settings aside or lost main:\n%s", list)
	}
}

func TestSettingsAssistToolAllowlistAndCallRefusal(t *testing.T) {
	s, _ := asideService(t)
	ctx := t.Context()
	s.originSet(ctx, "server", "side1", OriginSettingsAssist, "main1", "")

	for _, name := range []string{"persona_settings", "model_profiles_list", "model_profile_get", "ask_user_withdraw", "supervision_finish"} {
		if !settingsAssistToolAllowed(name) {
			t.Fatalf("allowed tool %q rejected", name)
		}
	}
	for _, name := range []string{"agent_start", "conversation_send", "todo_create", "model_profile_switch", "model_probe"} {
		if settingsAssistToolAllowed(name) {
			t.Fatalf("ordinary tool %q leaked into settings mode", name)
		}
	}

	seen := map[string]bool{}
	for _, tool := range s.sessionMCPTools(ctx, "server", "side1", true, false) {
		seen[tool.Name] = true
		if !settingsAssistToolAllowed(tool.Name) {
			t.Fatalf("listed non-settings tool %q", tool.Name)
		}
	}
	for _, name := range []string{"persona_settings", "model_profiles_list", "model_profile_get", "ask_user_withdraw"} {
		if !seen[name] {
			t.Fatalf("settings tool %q missing from discovery; got %v", name, seen)
		}
	}

	res := s.mcpCallWithOrigin(ctx, "server", "side1", "todo_create", json.RawMessage("{}"), true, OriginSettingsAssist)
	if !res.IsError {
		t.Fatal("settings aside called an ordinary tool")
	}
}

func TestSettingsAssistCleanupWaitsForTerminalCardsAndIdle(t *testing.T) {
	idle := proto.Session{Status: proto.StatusIdle, State: proto.StateIdle}
	if !settingsAssistSessionIdle(idle, 0, false, false, true, false) {
		t.Fatal("idle session should start the retention clock")
	}
	cases := []struct {
		name     string
		session  proto.Session
		pending  int
		inflight bool
		waiting  bool
		readable bool
		kept     bool
	}{
		{name: "pending session card", session: func() proto.Session { c := idle; c.PendingInteractions = 1; return c }(), readable: true},
		{name: "pending durable card", session: idle, pending: 1, readable: true},
		{name: "working turn", session: proto.Session{Status: proto.StatusWorking, State: proto.StateWorking}, readable: true},
		{name: "queued input", session: func() proto.Session { c := idle; c.Queued = []string{"next"}; return c }(), readable: true},
		{name: "inflight write", session: idle, inflight: true, readable: true},
		{name: "relay waiting", session: idle, waiting: true, readable: true},
		{name: "relay unreadable", session: idle, readable: false},
		{name: "offline answer kept", session: idle, readable: true, kept: true},
		{name: "undelivered owner message", session: func() proto.Session {
			c := idle
			messages := []proto.UndeliveredMessage{{}}
			c.Undelivered = &messages
			return c
		}(), readable: true},
		{name: "node offline", session: proto.Session{Status: proto.StatusOffline, State: proto.StateOffline}, readable: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if settingsAssistSessionIdle(tc.session, tc.pending, tc.inflight, tc.waiting, tc.readable, tc.kept) {
				t.Fatal("busy session started the deletion clock")
			}
		})
	}
}

func TestSettingsAssistCleanupRequiresContinuousIdleRetention(t *testing.T) {
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	updated := now
	var book settingsAssistCleanupBook
	if book.observe("server/side", now, updated, true) {
		t.Fatal("new idle session deleted immediately")
	}
	if !book.observe("server/side", now.Add(settingsAssistIdleRetention+time.Minute), updated, true) {
		t.Fatal("continuously idle session was not due")
	}
	book.observe("server/side", now.Add(2*settingsAssistIdleRetention), updated, false)
	if book.observe("server/side", now.Add(2*settingsAssistIdleRetention+time.Minute), updated, true) {
		t.Fatal("a busy observation did not restart the retention clock")
	}

	book.forget("server/side")
	book.observe("server/side", now, updated, true)
	if book.observe("server/side", now.Add(settingsAssistIdleRetention+time.Minute), now.Add(time.Hour), true) {
		t.Fatal("new activity did not restart the retention clock")
	}
}
