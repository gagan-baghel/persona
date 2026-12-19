package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func communicationFixture(t *testing.T) (*inboxHub, *outboundMemoryStore, *stubSenderConnector, StandingAuthorization) {
	t.Helper()
	h, st, _, _ := outboundTestHub(t)
	now := time.Now().UTC().Add(-time.Minute)
	g := StandingAuthorization{ID: "sa_agent", Actions: []string{"send"}, Conditions: []string{}, Quote: "Allow this Agent to discuss the example task with this recipient for one hour.", Source: "owner conversation", GrantedAt: now, Reversible: true,
		Messages: &MessageAuthorization{Channel: "larkcli", Identity: "user", Scenario: "assistant_message", Delegation: &agentCommunicationScope{MachineID: "server", SessionID: "s1", Recipients: []string{"oc_example_dm"}, Topic: "Example task status", ExpiresAt: now.Add(time.Hour)}}}
	if err := st.PutSetting(t.Context(), agentCommunicationKey, true); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 1, Authorizations: []StandingAuthorization{g}}); err != nil {
		t.Fatal(err)
	}
	c := &stubSenderConnector{id: "larkcli", name: "Example messaging", prepareFn: func(_ context.Context, r connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
		return connector.OutboundPrepareResult{Supported: true, Options: []connector.OutboundOption{{OptionKey: "user", Label: "Owner", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeOwnerDM, ResolvedTarget: r.Target}}}, nil
	}}
	h.in.conns = []connector.Connector{c}
	return h, st, c, g
}

func communicationSend(t *testing.T, h *inboxHub, target, key string) (string, error) {
	t.Helper()
	result := h.Service.mcpCall(t.Context(), "server", "s1", "agent_communication", standingJSON(t, map[string]any{"action": "send", "authorization_id": "sa_agent", "target": target, "text": "Example task update.", "idempotency_key": key}), false)
	var text string
	for _, c := range result.Content {
		text += c.Text
	}
	if result.IsError {
		return "", errors.New(text)
	}
	return text, nil
}

func TestAgentCommunicationOwnerDMWithoutPerMessageApprovalAndAudit(t *testing.T) {
	h, st, c, _ := communicationFixture(t)
	for _, key := range []string{"first", "second"} {
		out, err := communicationSend(t, h, "oc_example_dm", key)
		if err != nil || !strings.Contains(out, `"sent":true`) {
			t.Fatalf("out=%s err=%v", out, err)
		}
	}
	if len(c.sentList()) != 2 || len(st.audit) != 2 || len(h.Service.pendingInteractions()) != 0 {
		t.Fatalf("sent=%d audit=%d cards=%d", len(c.sentList()), len(st.audit), len(h.Service.pendingInteractions()))
	}
	for _, row := range st.audit {
		var through, origin, target map[string]string
		_ = json.Unmarshal(row.LetThrough, &through)
		_ = json.Unmarshal(row.Origin, &origin)
		_ = json.Unmarshal(row.Target, &target)
		if through["authorization_id"] != "sa_agent" || through["kind"] != "agent_communication" || origin["session_id"] != "s1" || target["chat"] != "oc_example_dm" || target["identity"] != "user" || !strings.Contains(row.Text, "Example task update.") {
			t.Fatalf("incomplete audit: %+v", row)
		}
	}
}

func TestAgentCommunicationRejectsOutsideRecipient(t *testing.T) {
	h, _, c, _ := communicationFixture(t)
	_, err := communicationSend(t, h, "oc_other_dm", "outside")
	if err == nil || !strings.Contains(err.Error(), "recipient") || len(c.sentList()) != 0 {
		t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
	}
}

func TestAgentCommunicationRejectsExpired(t *testing.T) {
	h, st, c, g := communicationFixture(t)
	g.Messages.Delegation.ExpiresAt = time.Now().Add(-time.Second)
	_ = st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{g}})
	_, err := communicationSend(t, h, "oc_example_dm", "expired")
	if err == nil || !strings.Contains(err.Error(), "expired") || len(c.sentList()) != 0 {
		t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
	}
}

func TestAgentCommunicationRejectsRevoked(t *testing.T) {
	h, st, c, _ := communicationFixture(t)
	if _, err := communicationSend(t, h, "oc_example_dm", "before-revoke"); err != nil {
		t.Fatal(err)
	}
	h.Service.standingMu.Lock()
	err := h.Service.saveStandingAuthorizations(t.Context(), 1, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{}})
	h.Service.standingMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	_, err = communicationSend(t, h, "oc_example_dm", "after-revoke")
	if err == nil || !strings.Contains(err.Error(), "revoked") || len(c.sentList()) != 1 {
		t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
	}
	if len(st.audit) != 1 {
		t.Fatalf("audit=%d", len(st.audit))
	}
}

func TestAgentCommunicationDefaultOffAndCallerIsolation(t *testing.T) {
	h, st, c, _ := communicationFixture(t)
	if _, err := st.TakeSetting(t.Context(), agentCommunicationKey, new(bool)); err != nil {
		t.Fatal(err)
	}
	if enabled, err := h.Service.agentCommunicationEnabled(t.Context()); err != nil || enabled {
		t.Fatalf("default=%v err=%v", enabled, err)
	}
	if _, err := communicationSend(t, h, "oc_example_dm", "disabled"); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatalf("err=%v", err)
	}
	_ = st.PutSetting(t.Context(), agentCommunicationKey, true)
	_, err := h.Service.toolAgentCommunication(t.Context(), "server", "other", standingJSON(t, map[string]any{"action": "send", "authorization_id": "sa_agent", "target": "oc_example_dm", "text": "Example update.", "idempotency_key": "other"}))
	if err == nil || !strings.Contains(err.Error(), "another Agent") || len(c.sentList()) != 0 {
		t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
	}
}

func TestAgentCommunicationAuditFailureAndGroupDefaultDeny(t *testing.T) {
	t.Run("audit", func(t *testing.T) {
		h, st, c, _ := communicationFixture(t)
		st.failAudit = true
		if _, err := communicationSend(t, h, "oc_example_dm", "audit"); err == nil || len(c.sentList()) != 0 {
			t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
		}
	})
	t.Run("group", func(t *testing.T) {
		h, _, c, _ := communicationFixture(t)
		c.prepareFn = func(_ context.Context, r connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			return connector.OutboundPrepareResult{Supported: true, Options: []connector.OutboundOption{{OptionKey: "user", Label: "Owner", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: r.Target}}}, nil
		}
		if _, err := communicationSend(t, h, "oc_example_dm", "group"); err == nil || len(c.sentList()) != 0 {
			t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
		}
	})
}

func TestAgentCommunicationSwitchRequiresOwnerAndPersistsBoolean(t *testing.T) {
	database := taskRecoveryDatabase(t)
	s, _ := newTaskServiceOn(t, database)
	if enabled, err := s.agentCommunicationEnabled(t.Context()); err != nil || enabled {
		t.Fatalf("default=%v err=%v", enabled, err)
	}
	card := postOutboundSettingsCard(t, s, `{"agent_communication":true}`)
	if w := answerOutboundSettingsCard(s, card.ID, false, `{"allow":true}`); w.Code != 403 {
		t.Fatalf("non-owner=%d %s", w.Code, w.Body)
	}
	if enabled, _ := s.agentCommunicationEnabled(t.Context()); enabled {
		t.Fatal("enabled before owner confirmation")
	}
	if w := answerOutboundSettingsCard(s, card.ID, true, `{"allow":true}`); w.Code != 200 {
		t.Fatalf("owner=%d %s", w.Code, w.Body)
	}
	if enabled, err := s.agentCommunicationEnabled(t.Context()); err != nil || !enabled {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
	card = postOutboundSettingsCard(t, s, `{"agent_communication":false}`)
	if w := answerOutboundSettingsCard(s, card.ID, true, `{"allow":true}`); w.Code != 200 {
		t.Fatalf("disable=%d %s", w.Code, w.Body)
	}
	if enabled, err := s.agentCommunicationEnabled(t.Context()); err != nil || enabled {
		t.Fatalf("disabled=%v err=%v", enabled, err)
	}
}

func TestAgentCommunicationUnchangedSwitchNeedsNoApproval(t *testing.T) {
	h, st, _, _ := communicationFixture(t)
	for _, value := range []bool{true, false} {
		if err := st.PutSetting(t.Context(), agentCommunicationKey, value); err != nil {
			t.Fatal(err)
		}
		change, err := h.Service.setAgentCommunication(t.Context(), standingJSON(t, value))
		if err != nil || change == nil || change.apply != nil {
			t.Fatalf("unchanged=%v change=%+v err=%v", value, change, err)
		}
	}
	change, err := h.Service.setAgentCommunication(t.Context(), standingJSON(t, true))
	if err != nil || change == nil || change.apply == nil {
		t.Fatalf("changed switch must still require approval: %+v %v", change, err)
	}
}

func TestAgentCommunicationTaskCompletionAndEveryoneDeny(t *testing.T) {
	t.Run("task", func(t *testing.T) {
		h, st, c, g := communicationFixture(t)
		h.Service.todos.loaded = true
		done := time.Now()
		h.Service.todos.mu.Lock()
		if h.Service.todos.todos == nil {
			h.Service.todos.todos = map[string]*Todo{}
		}
		if h.Service.todos.activeBySession == nil {
			h.Service.todos.activeBySession = map[[2]string]string{}
		}
		h.Service.todos.todos["todo_example"] = &Todo{ID: "todo_example"}
		h.Service.todos.activeBySession[[2]string{"server", "s1"}] = "todo_example"
		h.Service.todos.mu.Unlock()
		g.Messages.Delegation.TodoID = "todo_example"
		_ = st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{g}})
		if _, err := communicationSend(t, h, "oc_example_dm", "task-active"); err != nil || len(c.sentList()) != 1 {
			t.Fatalf("active task: err=%v sent=%d", err, len(c.sentList()))
		}
		h.Service.todos.mu.Lock()
		h.Service.todos.todos["todo_example"].DoneAt = &done
		h.Service.todos.mu.Unlock()
		if _, err := communicationSend(t, h, "oc_example_dm", "task-ended"); err == nil || !strings.Contains(err.Error(), "ended") || len(c.sentList()) != 1 {
			t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
		}
	})
	t.Run("detached", func(t *testing.T) {
		h, st, c, g := communicationFixture(t)
		h.Service.todos.loaded = true
		h.Service.todos.mu.Lock()
		if h.Service.todos.todos == nil {
			h.Service.todos.todos = map[string]*Todo{}
		}
		if h.Service.todos.activeBySession == nil {
			h.Service.todos.activeBySession = map[[2]string]string{}
		}
		h.Service.todos.todos["todo_example"] = &Todo{ID: "todo_example"}
		h.Service.todos.todos["todo_other"] = &Todo{ID: "todo_other"}
		h.Service.todos.activeBySession[[2]string{"server", "s1"}] = "todo_other"
		h.Service.todos.mu.Unlock()
		g.Messages.Delegation.TodoID = "todo_example"
		_ = st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{g}})
		if _, err := communicationSend(t, h, "oc_example_dm", "task-detached"); err == nil || !strings.Contains(err.Error(), "no longer attached") || len(c.sentList()) != 0 {
			t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
		}
	})
	t.Run("everyone", func(t *testing.T) {
		h, _, c, _ := communicationFixture(t)
		_, err := h.Service.toolAgentCommunication(t.Context(), "server", "s1", standingJSON(t, map[string]any{"action": "send", "authorization_id": "sa_agent", "target": "oc_example_dm", "text": "@Everyone Example update.", "mentions": []map[string]string{{"user_id": "all", "name": "Everyone"}}, "idempotency_key": "everyone"}))
		if err == nil || len(c.sentList()) != 0 {
			t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
		}
	})
}

func TestAgentCommunicationReadOnlyNewMessagesAndRechecksRevocation(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(map[bool]string{false: "new-only", true: "revoked-during-read"}[revoke], func(t *testing.T) {
			h, st, _, g := communicationFixture(t)
			h.f.mu.Lock()
			h.f.inbox = nil
			h.f.mu.Unlock()
			h.f.answerApp(AppInbox, assistantwire.InboxConfigMethod, func(json.RawMessage) (any, error) { return assistantwire.InboxConfig{}, nil })
			h.f.answerApp(AppInbox, assistantwire.InboxThreadPage, func(json.RawMessage) (any, error) {
				if revoke {
					_ = st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{}})
				}
				return connectorwire.ThreadPage{Chat: connectorwire.ThreadChat{ID: "oc_example_dm", Kind: "dm", Name: "Private chat", Body: "side-panel secret", URL: "https://chat.example/private"}, Before: "older-cursor", Messages: []connectorwire.ThreadMessage{
					{ID: "old", Text: "Old text", At: g.GrantedAt.Add(-time.Second)},
					{ID: "new", Text: "New reply", At: g.GrantedAt.Add(time.Second), ReplyTo: &connectorwire.ThreadQuote{ID: "old", From: "owner", Text: "Old text"}},
				}}, nil
			})
			out, err := h.Service.toolAgentCommunication(t.Context(), "server", "s1", standingJSON(t, map[string]any{"action": "read", "authorization_id": "sa_agent", "target": "oc_example_dm"}))
			if revoke {
				if err == nil || !strings.Contains(err.Error(), "revoked") {
					t.Fatalf("out=%s err=%v", out, err)
				}
				return
			}
			if err != nil || strings.Contains(out, "Old text") || strings.Contains(out, "older-cursor") || strings.Contains(out, "side-panel secret") || strings.Contains(out, "Private chat") || !strings.Contains(out, "New reply") {
				t.Fatalf("out=%s err=%v", out, err)
			}
		})
	}
}

func TestAgentCommunicationFinalCheckAfterPrepare(t *testing.T) {
	h, st, c, _ := communicationFixture(t)
	original := c.prepareFn
	c.prepareFn = func(ctx context.Context, r connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
		out, err := original(ctx, r)
		_ = st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{}})
		return out, err
	}
	if _, err := communicationSend(t, h, "oc_example_dm", "revoked-in-prepare"); err == nil || !strings.Contains(err.Error(), "revoked") || len(c.sentList()) != 0 {
		t.Fatalf("err=%v sent=%d", err, len(c.sentList()))
	}
}

func TestAgentCommunicationCannotIssueItsOwnGrant(t *testing.T) {
	h, _, _, _ := communicationFixture(t)
	for _, key := range []string{standingAuthorizationsKey, agentCommunicationKey} {
		if err := h.Service.checkPersonaSettingLocation(t.Context(), ToolCall{MachineID: "server", SessionID: "s1"}, personaSettingsInput{Key: key, Action: "set"}); err == nil {
			t.Fatalf("Agent may set %s", key)
		}
	}
	if slices.ContainsFunc(h.Service.sessionMCPTools(t.Context(), "server", "s1", true, false), func(tool proto.Tool) bool { return tool.Name == "agent_communication" }) {
		t.Fatal("Assistant discovery exposed a coding-Agent-only tool")
	}
	res := h.Service.mcpCall(t.Context(), "server", "s1", "agent_communication", standingJSON(t, map[string]any{"action": "list"}), true)
	if !res.IsError || !strings.Contains(resultText(res), "coding Agent sessions") {
		t.Fatalf("Assistant direct call result=%+v", res)
	}
}

func TestAgentCommunicationRechecksAfterAudit(t *testing.T) {
	for _, change := range []string{"expired", "revoked", "disabled"} {
		t.Run(change, func(t *testing.T) {
			h, st, c, g := communicationFixture(t)
			// The store advances authorization state after persistence, exercising the exact boundary between
			// recording an attempt and contacting transport.
			st.afterRecord = func() error {
				switch change {
				case "expired":
					g.Messages.Delegation.ExpiresAt = time.Now().Add(-time.Second)
					return st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{g}})
				case "revoked":
					return st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{}})
				default:
					return st.PutSetting(t.Context(), agentCommunicationKey, false)
				}
			}
			h.Service.setStore(func() Store { return st })
			_, err := communicationSend(t, h, "oc_example_dm", "audit-boundary-"+change)
			if err == nil || !strings.Contains(err.Error(), change) || len(c.sentList()) != 0 {
				t.Fatalf("authorization %s after audit: err=%v sent=%d", change, err, len(c.sentList()))
			}
			if len(st.audit) != 1 {
				t.Fatalf("attempt audit=%d, want 1", len(st.audit))
			}
		})
	}
}

func TestAgentCommunicationReadRechecksPrivacyAfterFetch(t *testing.T) {
	h, _, _, g := communicationFixture(t)
	h.f.mu.Lock()
	h.f.inbox = nil
	h.f.mu.Unlock()
	h.f.answerApp(AppInbox, assistantwire.InboxConfigMethod, func(json.RawMessage) (any, error) { return assistantwire.InboxConfig{}, nil })
	h.f.answerApp(AppInbox, assistantwire.InboxThreadPage, func(json.RawMessage) (any, error) {
		// AppCall holds f.mu around the handler; update the row directly, as setSessions would deadlock here.
		h.f.sessions["server"] = []proto.Session{{MachineID: "server", SessionID: "s1", Assistant: true, Space: SpaceHealth}}
		return connectorwire.ThreadPage{Chat: connectorwire.ThreadChat{ID: "oc_example_dm", Kind: "dm"}, Messages: []connectorwire.ThreadMessage{{ID: "new", Text: "New reply", At: g.GrantedAt.Add(time.Second)}}}, nil
	})
	out, err := h.Service.toolAgentCommunication(t.Context(), "server", "s1", standingJSON(t, map[string]any{"action": "read", "authorization_id": "sa_agent", "target": "oc_example_dm"}))
	if err == nil || !strings.Contains(err.Error(), "cannot read communication grant messages") || out != "" {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestAgentCommunicationReadRechecksAfterVisibility(t *testing.T) {
	h, st, _, g := communicationFixture(t)
	h.f.mu.Lock()
	h.f.inbox = nil
	h.f.mu.Unlock()
	h.f.answerApp(AppInbox, assistantwire.InboxThreadPage, func(json.RawMessage) (any, error) {
		return connectorwire.ThreadPage{Chat: connectorwire.ThreadChat{ID: "oc_example_dm", Kind: "dm"}, Messages: []connectorwire.ThreadMessage{{ID: "new", Text: "New reply", At: g.GrantedAt.Add(time.Second)}}}, nil
	})
	h.f.answerApp(AppInbox, assistantwire.InboxConfigMethod, func(json.RawMessage) (any, error) {
		g.Messages.Delegation.ExpiresAt = time.Now().Add(-time.Second)
		err := st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{g}})
		return assistantwire.InboxConfig{}, err
	})
	out, err := h.Service.toolAgentCommunication(t.Context(), "server", "s1", standingJSON(t, map[string]any{"action": "read", "authorization_id": "sa_agent", "target": "oc_example_dm"}))
	if err == nil || !strings.Contains(err.Error(), "expired") || out != "" {
		t.Fatalf("out=%s err=%v", out, err)
	}
}

func TestAgentCommunicationUserRecipientCanonicalDM(t *testing.T) {
	for _, tc := range []struct {
		name, id, canonical string
		scope               connectorwire.OutboundChatScope
	}{
		{"verified owner DM", "user-dm", "200002", connectorwire.OutboundChatScopeOwnerDM},
		{"not canonical", "bad-not canonical", "other_chat", connectorwire.OutboundChatScopeOwnerDM},
		{"group alias", "bad-group alias", "200002", connectorwire.OutboundChatScopeGroup},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, st, c, g := communicationFixture(t)
			g.Messages.Delegation.Recipients = []string{"100001"}
			if err := st.PutSetting(t.Context(), standingAuthorizationsKey, StandingAuthorizations{Revision: 2, Authorizations: []StandingAuthorization{g}}); err != nil {
				t.Fatal(err)
			}
			c.prepareFn = func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				if req.Target != "100001" {
					t.Errorf("prepare target=%q", req.Target)
				}
				return connector.OutboundPrepareResult{Supported: true, CanonicalTarget: tc.canonical, Options: []connector.OutboundOption{{
					OptionKey: "user", Identity: connectorwire.OutboundIdentityUser, ChatScope: tc.scope, ResolvedTarget: "200002",
				}}}, nil
			}
			out, err := communicationSend(t, h, "100001", tc.id)
			if tc.id != "user-dm" {
				if err == nil || !strings.Contains(err.Error(), "no verified sender") || len(c.sentList()) != 0 {
					t.Fatalf("err=%v sent=%+v", err, c.sentList())
				}
				return
			}
			if sent := c.sentList(); err != nil || !strings.Contains(out, `"sent":true`) || len(sent) != 1 || sent[0].Target != "100001" || sent[0].ResolvedTarget != "200002" {
				t.Fatalf("out=%s err=%v sent=%+v", out, err, sent)
			}
			var auditTarget map[string]string
			if len(st.audit) != 1 || json.Unmarshal(st.audit[0].Target, &auditTarget) != nil || auditTarget["chat"] != "200002" || auditTarget["recipient"] != "100001" {
				t.Fatalf("audit=%+v", st.audit)
			}
		})
	}
}

func TestAgentCommunicationDelegationScopeAndLegacyTarget(t *testing.T) {
	now := time.Now().UTC()
	for _, target := range []string{"", agentCommunicationLegacyTarget} {
		g := StandingAuthorization{ID: "sa_agent", Actions: []string{"send"}, Conditions: []string{}, Quote: "owner scope", Source: "owner", GrantedAt: now, Reversible: true,
			Messages: &MessageAuthorization{Channel: "larkcli", Target: target, Scenario: "assistant_message", Identity: "bot", Delegation: &agentCommunicationScope{
				MachineID: "server", SessionID: "s1", Recipients: []string{"oc_exact"}, Topic: "example", ExpiresAt: now.Add(time.Hour),
			}}}
		stored := StandingAuthorizations{Revision: 1, Authorizations: []StandingAuthorization{g}}
		if err := checkStandingGrant(g); err != nil {
			t.Fatalf("target=%q: %v", target, err)
		}
		if ruleMessageCovered(stored, MessageAuthorization{Channel: "larkcli", Target: "oc_other", Scenario: "assistant_message", Identity: "bot"}) {
			t.Fatalf("target=%q: narrow delegation covered a general rule", target)
		}
	}
	g := StandingAuthorization{ID: "sa_agent", Actions: []string{"send"}, Conditions: []string{}, Quote: "owner scope", Source: "owner", GrantedAt: now, Reversible: true,
		Messages: &MessageAuthorization{Channel: "larkcli", Scenario: "assistant_message", Identity: "user", Delegation: &agentCommunicationScope{
			MachineID: "server", SessionID: "s1", Recipients: []string{"oc_exact"}, Topic: "example", ExpiresAt: now.Add(time.Hour),
		}}}
	before := StandingAuthorizations{Revision: 1, Authorizations: []StandingAuthorization{g}}
	after, err := prepareStandingChange(before, before, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Authorizations) != 1 || after.Authorizations[0].ID != g.ID || after.Authorizations[0].Messages.Target != agentCommunicationLegacyTarget {
		t.Fatalf("unexpected normalized grant: %+v", after.Authorizations)
	}
	// The old reader's validation is exactly validMessageChat: neither the reserved value nor an empty target may be
	// interpreted as a valid exact chat. Empty was its explicit all-chats wildcard, hence the reserved non-oc_ value.
	if validMessageChat(agentCommunicationLegacyTarget) {
		t.Fatal("legacy reader would accept the delegation target as an exact chat")
	}
	bad := before
	bad.Authorizations = []StandingAuthorization{g}
	bad.Authorizations[0].ID = ""
	bad.Authorizations[0].GrantedAt = time.Time{}
	bad.Authorizations[0].Messages.Target = "oc_other_recipient"
	if _, err := prepareStandingChange(before, bad, now); err == nil {
		t.Fatal("an arbitrary delegation target was silently normalized")
	}
}
