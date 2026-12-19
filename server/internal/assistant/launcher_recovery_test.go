//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestStartOnMissingLauncherUsesRecoveryInsteadOfDefault(t *testing.T) {
	fastLauncherRecovery(t)
	s, f := kindFixture(t)
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "claude-opus-5-5"})
	setLauncherRecovery(f, 1, map[string][]string{"wrap": {"custom-b"}})
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}, {Name: "custom-b"}}
	f.agentModels["custom-b"] = []proto.AgentModel{{ID: "claude-opus-5-5"}}
	_, err := s.startOn(context.Background(), "server", StartParams{Text: "hi", Launcher: "wrap", Model: "claude-opus-5-5"}, false)
	if err != nil {
		t.Fatalf("start with configured recovery: %v", err)
	}
	if f.sent() != 1 || f.sends[0]["launcher"] != "custom-b" || f.sends[0]["model"] != "claude-opus-5-5" {
		t.Fatalf("start bypassed the original launcher's recovery: %v", f.sends)
	}
}

func TestSideConversationMissingLauncherUsesRecoveryInsteadOfDefault(t *testing.T) {
	fastLauncherRecovery(t)
	s, f := kindFixture(t)
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "claude-opus-5-5"})
	setLauncherRecovery(f, 1, map[string][]string{"wrap": {"custom-b"}})
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}, {Name: "custom-b"}}
	f.agentModels["custom-b"] = []proto.AgentModel{{ID: "claude-opus-5-5"}}
	f.setSessions("server", proto.Session{SessionID: "side", Launcher: "wrap", Model: "claude-opus-5-5", Assistant: true})
	p, err := s.SendParams(context.Background(), SendParams{MachineID: "server", SessionID: "side", Params: map[string]any{"text": "hi"}})
	if err != nil || p["launcher"] != "custom-b" || p["model"] != "claude-opus-5-5" {
		t.Fatalf("side conversation bypassed recovery: %v, %v", p, err)
	}
}

func TestSideConversationMissingLauncherWithoutFallbackDoesNotSend(t *testing.T) {
	fastLauncherRecovery(t)
	s, f := kindFixture(t)
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "claude-opus-5-5"})
	setLauncherRecovery(f, 1, nil)
	f.launcherList = []proto.Launcher{{Name: "cx", Agent: "codex"}, {Name: "custom-b"}}
	f.setSessions("server", proto.Session{SessionID: "side", Launcher: "wrap", Model: "claude-opus-5-5", Assistant: true})
	_, err := s.SendParams(context.Background(), SendParams{MachineID: "server", SessionID: "side", Params: map[string]any{"text": "hi"}})
	if err == nil || !strings.Contains(err.Error(), "wrap") || f.sent() != 0 {
		t.Fatalf("unapproved default was used: err %v, sends %v", err, f.sends)
	}
}
