//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAssistantFollowupKeepsModelFromAssistantCatalog(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "shared", Source: "zshrc"}}
	f.setSessions("server", proto.Session{SessionID: "side", Launcher: "shared", Model: "shell-model", Assistant: true})
	s := newTestService(t, f)
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var p struct{ Purpose string }
		_ = json.Unmarshal(raw, &p)
		model := "engine-model"
		if p.Purpose == "assistant" {
			model = "shell-model"
		}
		return proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{{ID: model}}}, nil
	})
	// Visiting New Agent first must not poison a conversation's carried model on its next ordinary message.
	if !s.models().LauncherModelSet(ctx, "server", "shared")["engine-model"] {
		t.Fatal("Agent catalog was not primed")
	}
	p, err := s.SendParams(ctx, SendParams{MachineID: "server", SessionID: "side", Params: map[string]any{"text": "Continue"}})
	if err != nil || p["launcher"] != "shared" || p["model"] != "shell-model" {
		t.Fatalf("follow-up lost its assistant model: %v (%v)", p, err)
	}
}

func TestAssistantBotModelMenuUsesAssistantCatalog(t *testing.T) {
	needsLarkLayer(t) // the chat is the lark module's
	s, f := pickFixture(t)
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var p struct{ Purpose string }
		_ = json.Unmarshal(raw, &p)
		model := "engine-model"
		if p.Purpose == "assistant" {
			model = "shell-model"
		}
		return proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{{ID: model}}}, nil
	})
	var note string
	f.answerApp(AppFeishu, FeishuText, func(raw json.RawMessage) (any, error) {
		var p struct{ Text string }
		_ = json.Unmarshal(raw, &p)
		note = p.Text
		return map[string]any{}, nil
	})
	s.larkModule().SetTarget(botTarget{Kind: targetMain})
	botSay(t, s, f, FeishuFeatures{Main: true}, "message", "/modellist", "", "")
	if !strings.Contains(note, "shell-model") || strings.Contains(note, "engine-model") {
		t.Fatalf("assistant bot listed the Agent catalog: %q", note)
	}
}

func TestAssistantReadinessChecksAssistantExecution(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, raw json.RawMessage) (any, error) {
		var p struct{ Purpose string }
		_ = json.Unmarshal(raw, &p)
		model := "engine-model"
		if p.Purpose == "assistant" {
			model = "shell-model"
		}
		return proto.LauncherCheck{OK: true, Model: model}, nil
	})
	got := s.readiness().ProbeNow(context.Background(), "server", s.settings(context.Background()).Main)
	if got == nil || got.Model != "shell-model" {
		t.Fatalf("assistant readiness tested a different process: %+v", got)
	}
}

func TestAssistantReadinessReplyUsesAssistantAliases(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, raw json.RawMessage) (any, error) {
		var p struct{ Purpose string }
		_ = json.Unmarshal(raw, &p)
		model := "engine-model"
		if p.Purpose == "assistant" {
			model = "shell-model"
		}
		return proto.LauncherModels{Agent: "claude", Models: []proto.AgentModel{{ID: "default", Resolved: model, Default: true}}}, nil
	})
	ctx := context.Background()
	s.models().LauncherModelSet(ctx, "server", "shared")
	sess := proto.Session{Launcher: "shared", Model: "shell-model", Status: proto.StatusDone, State: proto.StateIdle, LastText: "Completed", UpdatedAt: time.Now()}
	binding := ModelBinding{Provider: "launcher.shared", Model: "default"}
	if !s.readiness().ReplySucceeded(ctx, "server", "shared", sess, binding, "binding") {
		t.Fatal("the assistant's default alias did not recognize its own completed reply")
	}
	sess.Model = "engine-model"
	if s.readiness().ReplySucceeded(ctx, "server", "shared", sess, binding, "binding") {
		t.Fatal("another execution catalog's reply validated the assistant")
	}
}
