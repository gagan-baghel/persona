//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/proto"
)

// A larkx request opens a new, separately routed conversation through the same channels.receive path for /agent and
// self-mention. Its first start and later turns use lark.agent; the main chat and another plugin keep their own model.
func TestLarkxChannelNewConversationUsesLarkPurpose(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.settings = &Settings{MachineID: "server", Main: "m1"}
	f.setSessions("server", proto.Session{SessionID: "m1", MachineID: "server", Assistant: true, Launcher: "claude"})
	setSettings(t, s, func(v *Settings) { v.Main = "m1"; v.MachineID = "server" })
	f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{"channels": []channel.View{
			{ID: "larkx", Name: "Lark", Kind: channel.KindIM, Source: channel.SourcePlugin, Installed: true, State: channel.StateConnected},
			{ID: "wechat", Name: "WeChat", Kind: channel.KindIM, Source: channel.SourcePlugin, Installed: true, State: channel.StateConnected},
		}}, nil
	})
	f.answerApp(AppChannels, ChannelsSend, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
	putLaunchers(t, s,
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "lark-cheap", Agent: "claude", Model: "kuka"}},
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "main-opus", Agent: "claude", Model: "opus"}})
	v := channel.View{ID: "larkx", Kind: channel.KindIM, Source: channel.SourcePlugin}
	if err := s.updateChannel(ctx, v, nil, &channel.Target{Kind: channel.TargetNew}, nil); err != nil {
		t.Fatal(err)
	}
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.main-opus", Model: "opus-default", Effort: "high"})
	setModel(t, s, models.PurposeLarkAgent, ModelBinding{Provider: "launcher.lark-cheap", Model: "kuka-t", Effort: "low"})

	if err := s.channelForward(ctx, "larkx", channel.Message{ID: "prefix-1", Text: "hello from /agent"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	if len(f.sends) != 1 {
		f.mu.Unlock()
		t.Fatalf("%d first starts, want one", len(f.sends))
	}
	first := f.sends[0]
	sid := ""
	for id := range f.known {
		sid = id
	}
	f.mu.Unlock()
	if sid == "" || first["launcher"] != "lark-cheap" || first["model"] != "kuka-t" || first["effort"] != "low" {
		t.Fatalf("larkx first start: %+v", first)
	}
	if origin, ref, _, _, _, _ := s.conversationOriginOf(ctx, "server", sid); origin != OriginChannel || ref != "larkx" {
		t.Fatalf("origin/ref = %q/%q, want %q/larkx", origin, ref, OriginChannel)
	}
	if got := s.conversationModelPurpose(ctx, "server", sid); got != models.PurposeLarkAgent {
		t.Fatalf("later-turn purpose = %q, want %q", got, models.PurposeLarkAgent)
	}
	// The next message in the same topic/chain has no explicit pick and must resolve the same purpose.
	params := map[string]any{"session_id": sid, "text": "follow up"}
	if err := s.sendModel(ctx, "server", sid, params, s.lang(ctx)); err != nil {
		t.Fatal(err)
	}
	if params["launcher"] != "lark-cheap" || params["model"] != "kuka-t" || params["effort"] != "low" {
		t.Fatalf("larkx later turn: %+v", params)
	}
	// Changing only the Lark purpose must change a later turn even though the session row still names the old launcher.
	setModel(t, s, models.PurposeLarkAgent, ModelBinding{Provider: "launcher.lark-cheap", Model: "kuka-next", Effort: "high"})
	params = map[string]any{"session_id": sid, "text": "follow up after settings changed"}
	if err := s.sendModel(ctx, "server", sid, params, s.lang(ctx)); err != nil {
		t.Fatal(err)
	}
	if params["model"] != "kuka-next" || params["effort"] != "high" {
		t.Fatalf("larkx later turn did not follow the new purpose: %+v", params)
	}

	// A scheduled-task conversation keeps the ordinary schedule purpose even if Lark's override differs.
	setTasks(s, schedule.Task{ID: "task-1", Title: "Morning report", RunMachineID: "server", RunSessionID: "task-chat"})
	if got := s.conversationModelPurpose(ctx, "server", "task-chat"); got != "assistant" {
		t.Fatalf("scheduled conversation purpose = %q, want assistant (task start uses schedule/task binding)", got)
	}

	// After clearing the override, an existing unified-channel topic returns to its pre-change behavior instead of
	// having every send overwritten by the inherited assistant binding.
	setModel(t, s, models.PurposeLarkAgent, ModelBinding{})
	params = map[string]any{"session_id": sid, "text": "back to inherited behavior"}
	if err := s.sendModel(ctx, "server", sid, params, s.lang(ctx)); err != nil {
		t.Fatal(err)
	}
	if params["model"] == "kuka-next" || params["launcher"] == "lark-cheap" {
		t.Fatalf("empty override still forced the Lark purpose on a later send: %+v", params)
	}

	// The main conversation itself keeps Main chat's purpose; this source never rewrites it.
	if got := s.conversationModelPurpose(ctx, "server", "m1"); got != models.PurposeMain {
		t.Fatalf("main purpose = %q, want %q", got, models.PurposeMain)
	}
}

func TestOtherPluginNewChannelConversationDoesNotUseLarkPurpose(t *testing.T) {
	s, f, _ := channelServiceForKind(t, channel.KindIM)
	ctx := context.Background()
	v := channel.View{ID: "examplechat", Kind: channel.KindIM, Source: channel.SourcePlugin}
	if err := s.updateChannel(ctx, v, nil, &channel.Target{Kind: channel.TargetNew}, nil); err != nil {
		t.Fatal(err)
	}
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "ordinary-default", Effort: "medium"})
	setModel(t, s, models.PurposeLarkAgent, ModelBinding{Provider: "launcher.claude", Model: "must-not-leak"})
	if err := s.channelForward(ctx, "examplechat", channel.Message{ID: "other-1", Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.sends) != 1 {
		t.Fatalf("%d starts, want one: %+v", len(f.sends), f.sends)
	}
	if f.sends[0]["model"] == "must-not-leak" || f.sends[0]["launcher"] == "other" {
		t.Fatalf("another channel inherited lark.agent: %+v", f.sends[0])
	}
}
