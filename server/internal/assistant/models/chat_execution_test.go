package models

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestChatModelCatalog(t *testing.T) {
	c, f := pickFixtureM8(t)
	f.agentModels = map[string][]proto.AgentModel{"gw": {{ID: "m1"}, {ID: "m2"}}}
	q := assistantwire.ChatModelQuery{Target: assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, MachineID: "server", SessionID: "main"}, Candidate: "m2", Lang: "en"}
	cat, err := c.SessionExecutionView(t.Context(), q, nil, func(_ context.Context, _, _ string, p map[string]any, _ i18n.Lang) error {
		p["launcher"], p["model"], p["effort"] = "gw", "m1", "high"
		return nil
	})
	if err != nil || !cat.CandidateListed || cat.Current.Runtime != "claude" || cat.Current.Channel == "" || cat.Current.Model != "m1" || cat.Current.Effort != "high" {
		t.Fatalf("view %+v, %v", cat.Current, err)
	}
	for _, e := range append([]string{"none", "auto", "ultra", "minimal"}, proto.EffortLevels...) {
		if !slices.Contains(cat.Efforts, e) {
			t.Fatal(e)
		}
	}
	f.setSessions("server", proto.Session{SessionID: "closed", Assistant: true, Archived: true})
	for _, id := range []string{"missing", "closed"} {
		q.Target.SessionID = id
		if _, err := c.SessionExecutionView(t.Context(), q, nil, nil); err == nil {
			t.Fatal(id)
		}
	}
}

func TestChatModelAliases(t *testing.T) {
	var rows []proto.CombinationVerdict
	for _, name := range []string{"claude-opus", "claude-sonnet", "claude-haiku", "claude-fable", "gpt-5", "gemini-3", "other"} {
		rows = append(rows, proto.CombinationVerdict{Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: name}, Level: proto.CombinationAllowed})
	}
	rows = append(rows, proto.CombinationVerdict{Spec: proto.ExecutionSpec{Runtime: "claude", Model: "claude-fable-blocked"}, Level: proto.CombinationBlocked})
	aliases := (ExecDecl{}).chatAliases("server", rows)
	for _, name := range []string{"opus", "sonnet", "haiku", "fable", "gemini", "gpt", "claude"} {
		if !slices.ContainsFunc(aliases, func(a assistantwire.ChatModelAlias) bool { return a.Name == name }) {
			t.Fatalf("missing %s: %+v", name, aliases)
		}
	}
	for _, a := range aliases {
		if a.Spec.Channel != "gw" {
			t.Fatalf("blocked alias %+v", a)
		}
	}
}

func TestChatStartPartial(t *testing.T) {
	c, _ := pickFixtureM8(t)
	for _, patch := range []proto.ExecutionSpec{{Model: "m1"}, {Effort: "high"}} {
		p, err := c.ChatStart(t.Context(), "server", assistantwire.StartParams{}, patch, nil)
		if err != nil || !p.RequireLauncher || p.Runtime != "claude" || p.Channel == "" || p.Model != "m1" || p.Effort != patch.Effort {
			t.Fatalf("patch %+v -> %+v, %v", patch, p, err)
		}
	}
}

func TestChatPatchInheritanceAndCooldown(t *testing.T) {
	ctx := t.Context()
	c, f := pickFixtureM8(t)
	f.agentModels = map[string][]proto.AgentModel{"gw": {{ID: "m1"}, {ID: "m2"}}}
	q := assistantwire.ChatModelSwitchReq{Target: assistantwire.ChatTarget{Kind: assistantwire.ChatPersona, MachineID: "server", SessionID: "main"}}
	before := ConversationExecution{Machine: "server", Launcher: "gw", Model: "m1", Effort: "low"}
	for _, tc := range []struct {
		patch         assistantwire.ChatModelPatch
		model, effort string
	}{
		{assistantwire.ChatModelPatch{Model: "m2"}, "m2", "low"},
		{assistantwire.ChatModelPatch{Effort: "high"}, "m1", "high"},
	} {
		q.Patch = tc.patch
		target, _, err := c.ChatTargetExecution(ctx, q, before)
		if err != nil || target.Runtime != "claude" || target.Channel != "gw" || target.Model != tc.model || target.Effort != tc.effort {
			t.Fatalf("%+v -> %+v, %v", tc.patch, target, err)
		}
	}
	c.RecordModelCapacityCooldown(ctx, "server", "gw", "", "m2", "main", "capacity", time.Now())
	q.Patch = assistantwire.ChatModelPatch{Model: "m2"}
	if _, alts, err := c.ChatTargetExecution(ctx, q, before); err == nil || len(alts) > 3 {
		t.Fatalf("cooldown alternatives %+v err=%v", alts, err)
	}
	for _, patch := range []proto.ExecutionSpec{{}, {Effort: "unknown"}, {Channel: "missing"}} {
		if _, err := c.ChatStart(ctx, "server", assistantwire.StartParams{}, patch, nil); err == nil {
			t.Fatalf("accepted %+v", patch)
		}
	}
}

func TestChatCatalogOfflineDiscovery(t *testing.T) {
	ctx := WithLauncherPurpose(t.Context(), "assistant")
	c, f := pickFixtureM8(t)
	f.setSessions("server", proto.Session{SessionID: "main", Assistant: true, Launcher: "gone", Model: "last", Effort: "low"})
	c.CacheLauncherModelRows(ctx, "server", "gw", []proto.AgentModel{{ID: "claude-fable"}})
	q := assistantwire.ChatModelQuery{Target: assistantwire.ChatTarget{Kind: assistantwire.ChatMain, MachineID: "server", SessionID: "main"}}
	send := func(context.Context, string, string, map[string]any, i18n.Lang) error {
		return i18n.Err("assistant-feishu_cards.model_connection")
	}
	f.mu.Lock()
	before := len(f.calls)
	f.mu.Unlock()
	cat, err := c.SessionExecutionView(ctx, q, nil, send)
	if err != nil || cat.Launcher != "gone" || cat.Current.Model != "last" || cat.Current.Effort != "low" || len(cat.Choices) == 0 || len(cat.Aliases) == 0 {
		t.Fatalf("offline discovery: %+v %v", cat, err)
	}
	f.mu.Lock()
	calls := slices.Clone(f.calls[before:])
	f.mu.Unlock()
	for _, call := range calls {
		if call.Device == "server" {
			t.Fatalf("discovery called %s", call.Method)
		}
	}
	q.IncludeListed = true
	if _, err := c.SessionExecutionView(ctx, q, nil, send); err == nil {
		t.Fatal("live lookup ignored unavailable connection")
	}
}

func TestChatChannelOnlyManaged(t *testing.T) {
	caps := MergeRuntimeCaps(BuiltinRuntimeCaps(), nil)
	d := ExecDecl{Runtimes: caps, Channels: RunnableRuntimes(map[string]proto.ChannelSupply{
		"responses": {Name: "responses", Kind: proto.ChannelManaged, Endpoints: []proto.WireProtocol{proto.ProtocolOpenAIResponses}},
		"messages":  {Name: "messages", Kind: proto.ChannelManaged, Endpoints: []proto.WireProtocol{proto.ProtocolAnthropicMessages}, ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed}, Models: []proto.ChannelModel{{Canonical: "m2"}}},
	}, caps), Aliases: []ExecAlias{{Name: "next", Spec: proto.ExecutionSpec{Channel: "responses", Runtime: "codex"}}, {Name: "other", Spec: proto.ExecutionSpec{Channel: "messages", Runtime: "claude"}}}}
	base := proto.ExecutionSpec{Runtime: "claude", Channel: "old", Model: "m1", Effort: "high"}
	for channel, runtime := range map[string]string{"responses": "codex", "messages": "claude"} {
		v := d.chatResolve("", base, proto.ExecutionSpec{Channel: channel})
		if v.Blocked() || v.Spec.Channel != channel || v.Spec.Runtime != runtime || v.Spec.Model != "" || v.Spec.Effort != "high" {
			t.Fatalf("channel %s: %+v", channel, v)
		}
	}
	if v := d.chatResolve("", base, proto.ExecutionSpec{Channel: "messages", Model: "m1"}); !v.Blocked() {
		t.Fatal("explicit unsupported model silently dropped")
	}
}

func TestChatListedCustomStaysOnLauncher(t *testing.T) {
	ctx := WithLauncherPurpose(t.Context(), "assistant")
	c, f := pickFixtureM8(t)
	f.agentModels = map[string][]proto.AgentModel{"gw": {{ID: "m1"}}}
	const custom = "gpt-custom"
	c.RememberCustomModel(ctx, "server", "gw", custom)
	q := assistantwire.ChatModelQuery{Target: assistantwire.ChatTarget{Kind: assistantwire.ChatMain, MachineID: "server", SessionID: "main"}, Candidate: custom, IncludeListed: true}
	cat, err := c.SessionExecutionView(ctx, q, nil, func(_ context.Context, _, _ string, p map[string]any, _ i18n.Lang) error {
		p["launcher"], p["model"], p["effort"] = "gw", "m1", "high"
		return nil
	})
	if err != nil || !cat.CandidateListed {
		t.Fatalf("custom missing: %+v %v", cat.Listed, err)
	}
	before := ConversationExecution{Machine: "server", Launcher: cat.Launcher, Runtime: cat.Current.Runtime, Channel: cat.Current.Channel, Model: "m1", Effort: "high"}
	req := assistantwire.ChatModelSwitchReq{Target: q.Target, ListedLauncher: cat.Launcher, Patch: assistantwire.ChatModelPatch{Model: custom}}
	got, _, err := c.ChatTargetExecution(ctx, req, before)
	want := before
	want.Model = custom
	if err != nil || got != want {
		t.Fatalf("listed replacement %+v want %+v err=%v", got, want, err)
	}
	req.Patch.Model = "unknown"
	if _, _, err := c.ChatTargetExecution(ctx, req, before); err == nil {
		t.Fatal("unlisted model accepted")
	}
}

func TestChatCapacityScope(t *testing.T) {
	ctx := t.Context()
	c, _ := pickFixtureM8(t)
	c.models.ZshrcMu.Lock()
	c.models.Zshrc = map[string][]proto.Launcher{"server": {{Name: "second", QuotaScope: "shared"}, {Name: "third", QuotaScope: "separate"}}}
	c.models.ZshrcMu.Unlock()
	c.RecordModelCapacityCooldown(ctx, "server", "first", "shared", "m1", "main", "capacity", time.Now())
	if c.chatBlockKey(ctx, "server", "second", "m1") != "assistant-feishu_cards.model_cooling" || c.chatBlockKey(ctx, "server", "third", "m1") != "" {
		t.Fatal("cooldown did not follow the account")
	}
}
