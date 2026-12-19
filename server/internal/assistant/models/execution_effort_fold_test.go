package models

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	kitoutcome "github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/proto"
)

// A gateway that serves a model only as its effort-suffixed ids ("m-low", "m-high", no "m") declares one model with
// those efforts, sent as the suffix: the picker shows it once, and its effort is not lost.
func TestChannelModelsFoldVariantsWithoutTheirBase(t *testing.T) {
	modelList := channelModels([]proto.ProviderModel{{ID: "g-low", Name: "G (low)", ContextWindow: 1 << 20}, {ID: "g-high"},
		{ID: "g-xhigh"}, {ID: "solo-high"}}, "")
	if len(modelList) != 2 {
		t.Fatalf("models = %+v", modelList)
	}
	g := modelList[0]
	if g.Canonical != "g" || g.Name != "G" || g.ContextWindow != 1<<20 || !slices.Equal(g.Efforts, []string{"low", "high", "xhigh"}) ||
		g.DefaultEffort != "high" || g.EffortWire == nil || g.EffortWire.Via != proto.EffortModelSuffix {
		t.Fatalf("folded = %+v", g)
	}
	if modelList[1].Canonical != "solo-high" {
		t.Fatalf("one level-like id alone is a model of its own: %+v", modelList[1])
	}
	d := ExecDecl{Runtimes: MergeRuntimeCaps(BuiltinRuntimeCaps(), nil), Channels: map[string]proto.ChannelSupply{},
		Machines: map[string]proto.MachineReadiness{}}
	d.Channels["gw"] = proto.ChannelSupply{Name: "gw", Kind: proto.ChannelManaged, Runtime: "claude",
		Endpoints: []proto.WireProtocol{proto.ProtocolAnthropicMessages}, Models: modelList}
	d.Aliases = []ExecAlias{{Name: "gw", Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "gw"}}}
	v := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "g", Effort: "xhigh"}, "")
	if v.Blocked() || v.WireModel != "g-xhigh" || v.WireEffort != "" || !v.Folded {
		t.Fatalf("judge = %+v", v)
	}
	// a session that ran the suffixed id reads back as the model at that effort
	if got := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "g-high"}, "").Spec; got.Model != "g" || got.Effort != "high" {
		t.Fatalf("canonical = %+v", got)
	}
}

// channelModels must classify synthesized edges for suffixed models by model family vs protocol: cross-family models
// (e.g. Gemini served over Anthropic Messages for Claude Code) are bridged_experimental, while same-family models stay
// native; neither is blocked from running.
func TestChannelModelsCrossFamilyFoldedEdgeTier(t *testing.T) {
	modelList := channelModels([]proto.ProviderModel{
		{ID: "gemini-4-neon-high", ContextWindow: 1 << 20},
		{ID: "gemini-4-neon-xhigh", ContextWindow: 1 << 20},
		{ID: "claude-sonnet-5-5-low"},
		{ID: "claude-sonnet-5-5-high"},
	}, proto.ProtocolAnthropicMessages)
	if len(modelList) != 2 {
		t.Fatalf("models = %+v", modelList)
	}
	if modelList[0].Canonical != "gemini-4-neon" || len(modelList[0].Edges) != 1 || modelList[0].Edges[0].Tier != proto.EdgeBridgedExperimental {
		t.Fatalf("cross-family folded model = %+v, want bridged_experimental edge", modelList[0])
	}
	if modelList[1].Canonical != "claude-sonnet-5-5" || len(modelList[1].Edges) != 1 || modelList[1].Edges[0].Tier != proto.EdgeNative {
		t.Fatalf("same-family folded model = %+v, want native edge", modelList[1])
	}
	d := ExecDecl{Runtimes: MergeRuntimeCaps(BuiltinRuntimeCaps(), nil), Channels: map[string]proto.ChannelSupply{},
		Machines: map[string]proto.MachineReadiness{}}
	d.Channels["gw"] = proto.ChannelSupply{Name: "gw", Kind: proto.ChannelManaged, Runtime: "claude",
		Endpoints: []proto.WireProtocol{proto.ProtocolAnthropicMessages}, Models: modelList}
	d.Aliases = []ExecAlias{{Name: "gw", Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "gw"}}}

	vGem := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "gemini-4-neon", Effort: "high"}, "")
	if vGem.Blocked() || vGem.Level() != proto.CombinationNotice || vGem.Tier != proto.EdgeBridgedExperimental ||
		vGem.Recommended() || vGem.WireModel != "gemini-4-neon-high" || vGem.WireEffort != "" ||
		!slices.Contains(reasonCodes(vGem), proto.ReasonBridgedExperimental) {
		t.Fatalf("claude + gemini verdict = %+v", vGem)
	}
	vClaude := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "gw", Model: "claude-sonnet-5-5", Effort: "high"}, "")
	if vClaude.Blocked() || vClaude.Level() != proto.CombinationAllowed || vClaude.Tier != proto.EdgeNative || !vClaude.Recommended() {
		t.Fatalf("claude + claude verdict = %+v", vClaude)
	}
	// Same family on Gemini native stays native; cross-family Claude on OpenAI Responses is bridged_experimental.
	gemNative := channelModels([]proto.ProviderModel{{ID: "gemini-4-neon-high"}, {ID: "gemini-4-neon-xhigh"}}, proto.ProtocolGeminiNative)
	if gemNative[0].Edges[0].Tier != proto.EdgeNative {
		t.Fatalf("gemini on gemini_native = %+v", gemNative[0].Edges)
	}
	claudeOnResp := channelModels([]proto.ProviderModel{{ID: "claude-sonnet-5-5-low"}, {ID: "claude-sonnet-5-5-high"}}, proto.ProtocolOpenAIResponses)
	if claudeOnResp[0].Edges[0].Tier != proto.EdgeBridgedExperimental {
		t.Fatalf("claude on openai_responses = %+v", claudeOnResp[0].Edges)
	}
}

// The model list folds a declared model's effort ids into its one row (one row per model): the efforts beside it,
// each id still picking it (Aliases) and named by its effort (EffortModels).
func TestFoldEffortVariantsOneRowPerModel(t *testing.T) {
	declared := []proto.ProviderModel{{ID: "gemini-4-neon", Efforts: []string{"low", "high"}}, {ID: "gemini-4-neon-low", NoEffort: true},
		{ID: "gemini-4-neon-high", NoEffort: true}, {ID: "gemini-4-neon-xhigh", NoEffort: true}, {ID: "claude-opus-5-5"}}
	list := []proto.AgentModel{{ID: "default", Default: true}, {ID: "gemini-4-neon-low", Name: "gemini-4-neon-low"},
		{ID: "claude-opus-5-5", Name: "Opus 5.5"}, {ID: "gemini-4-neon", Name: "Gemini 4 Neon", Efforts: []string{"low", "high"}},
		{ID: "gemini-4-neon-high"}, {ID: "gemini-4-neon-xhigh"}}
	got := foldEffortVariants(list, declared)
	var ids []string
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"default", "gemini-4-neon", "claude-opus-5-5"}) {
		t.Fatalf("rows = %v", ids)
	}
	g := got[1]
	if g.Name != "Gemini 4 Neon" || !slices.Equal(g.Efforts, []string{"low", "high", "xhigh"}) || g.DefaultEffort != "" ||
		g.EffortModels["xhigh"] != "gemini-4-neon-xhigh" || !slices.Contains(g.Aliases, "gemini-4-neon-low") || len(g.EffortModels) != 3 {
		t.Fatalf("folded row = %+v", g)
	}
	// only its variants listed: a row of its own, at high when none is picked
	only := foldEffortVariants([]proto.AgentModel{{ID: "x"}, {ID: "g-low"}, {ID: "g-xhigh", Name: "G XHigh"}},
		[]proto.ProviderModel{{ID: "g-low"}, {ID: "g-xhigh"}})
	if len(only) != 2 || only[1].ID != "g" || only[1].Name != "G" || only[1].DefaultEffort != "xhigh" ||
		!slices.Equal(only[1].Efforts, []string{"low", "xhigh"}) {
		t.Fatalf("variants only = %+v", only)
	}
	// nothing declared, or a lone level-like id: the list as it is
	if l := []proto.AgentModel{{ID: "a-high"}, {ID: "b"}}; !slices.EqualFunc(foldEffortVariants(l, []proto.ProviderModel{{ID: "a-high"}}), l,
		func(a, b proto.AgentModel) bool { return a.ID == b.ID }) {
		t.Fatal("a lone suffixed id was folded")
	}
}

// Cursor models discovered via `cursor-agent --list-models` fold effort variants onto each AgentModel's
// EffortOptions / EffortModels (including irregular mappings like gpt-5.5 -> gpt-5.5-extra-high and
// gpt-5.3-codex -> gpt-5.3-codex). Launch resolution must preserve that mapping, fold model+effort into
// the concrete Cursor model ID, and never drop the requested effort with a "default effort dropped" notice.
func TestCursorAgentModelsPreserveEffortOptionsAndFoldToConcreteModel(t *testing.T) {
	cursorModels := []proto.AgentModel{
		{ID: "auto", Name: "Auto", Default: true},
		{
			ID: "gemini-4-neon", Name: "Gemini 4 Neon",
			Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "high",
			EffortModels: map[string]string{
				"low":    "gemini-4-neon-low",
				"medium": "gemini-4-neon-medium",
				"high":   "gemini-4-neon-high",
				"xhigh":  "gemini-4-neon-xhigh",
			},
			EffortOptions: []proto.ModelEffortOption{
				{ID: "low", Model: "gemini-4-neon-low"},
				{ID: "medium", Model: "gemini-4-neon-medium"},
				{ID: "high", Model: "gemini-4-neon-high"},
				{ID: "xhigh", Model: "gemini-4-neon-xhigh"},
			},
		},
		{
			ID: "gpt-5.5", Name: "GPT-5.5",
			Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "medium",
			EffortModels: map[string]string{
				"low":    "gpt-5.5-low",
				"medium": "gpt-5.5",
				"high":   "gpt-5.5-high",
				"xhigh":  "gpt-5.5-extra-high",
			},
			EffortOptions: []proto.ModelEffortOption{
				{ID: "low", Model: "gpt-5.5-low"},
				{ID: "medium", Model: "gpt-5.5"},
				{ID: "high", Model: "gpt-5.5-high"},
				{ID: "xhigh", Model: "gpt-5.5-extra-high"},
			},
		},
		{
			ID: "gpt-5.3-codex", Name: "Codex 5.3",
			Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "medium",
			EffortModels: map[string]string{
				"low":    "gpt-5.3-codex-low",
				"medium": "gpt-5.3-codex",
				"high":   "gpt-5.3-codex-high",
				"xhigh":  "gpt-5.3-codex-xhigh",
			},
			EffortOptions: []proto.ModelEffortOption{
				{ID: "low", Model: "gpt-5.3-codex-low"},
				{ID: "medium", Model: "gpt-5.3-codex"},
				{ID: "high", Model: "gpt-5.3-codex-high"},
				{ID: "xhigh", Model: "gpt-5.3-codex-xhigh"},
			},
		},
	}

	runtimes := MergeRuntimeCaps(BuiltinRuntimeCaps(), nil)
	runtimes["cursor"] = proto.RuntimeCapability{Runtime: "cursor"}
	d := ExecDecl{
		Runtimes: runtimes,
		Channels: map[string]proto.ChannelSupply{
			proto.NativeChannel("cursor"): {
				Name:    proto.NativeChannel("cursor"),
				Kind:    proto.ChannelNative,
				Runtime: "cursor",
				Models:  agentModelsToChannelModels(cursorModels),
			},
		},
		Aliases: []ExecAlias{{Name: "cursor", Spec: proto.ExecutionSpec{Runtime: "cursor", Channel: proto.NativeChannel("cursor")}}},
		Machines: map[string]proto.MachineReadiness{
			"m1": {
				Machine:  "m1",
				Name:     "devbox",
				Online:   true,
				Known:    true,
				Runtimes: []string{"cursor"},
				Channels: []string{proto.NativeChannel("cursor")},
			},
		},
	}

	cases := []struct {
		model     string
		effort    string
		wantWire  string
		wantFold  bool
		wantNoDrp bool
	}{
		{"gemini-4-neon", "high", "gemini-4-neon-high", true, true},
		{"gemini-4-neon", "xhigh", "gemini-4-neon-xhigh", true, true},
		{"gpt-5.5", "xhigh", "gpt-5.5-extra-high", true, true},
		{"gpt-5.3-codex", "medium", "gpt-5.3-codex", true, true},
		{"auto", "high", "auto", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.model+"+"+tc.effort, func(t *testing.T) {
			v := d.Judge(proto.ExecutionSpec{
				Runtime: "cursor",
				Channel: proto.NativeChannel("cursor"),
				Model:   tc.model,
				Effort:  tc.effort,
			}, "")
			if v.Blocked() {
				t.Fatalf("unexpectedly blocked: %+v", v)
			}
			if v.WireModel != tc.wantWire {
				t.Fatalf("WireModel = %q, want %q (verdict=%+v)", v.WireModel, tc.wantWire, v)
			}
			if v.Folded != tc.wantFold {
				t.Fatalf("Folded = %v, want %v (verdict=%+v)", v.Folded, tc.wantFold, v)
			}
			if tc.wantNoDrp {
				if v.Spec.Effort != tc.effort {
					t.Fatalf("Spec.Effort = %q, want %q (effort was dropped!)", v.Spec.Effort, tc.effort)
				}
				for _, r := range v.Reasons {
					if r.Code == proto.ReasonEffortIgnored || r.Code == proto.ReasonEffortClamped {
						t.Fatalf("unexpected effort-drop reason: %+v", v.Reasons)
					}
				}
			}

			// Also verify the exact agent_start launch.Resolve path (which previously emitted
			// "default_effort_dropped" and stripped effort="high" from cursor launches).
			facts := d.factsSnapshot("")
			facts.Caller = assistantwire.LaunchCallerInput{Ceiling: "full"}
			in := assistantwire.LaunchResolveInput{
				Draft: assistantwire.LaunchDraftInput{
					Machine: "m1",
					Runtime: "cursor",
					Model:   tc.model,
					Effort:  tc.effort,
				},
				Facts: facts,
			}
			wire, fail := kitoutcome.Unpack(launchadapt.ResolveDraft(launchadapt.DraftFromAgentStart, in))
			if fail != nil {
				t.Fatalf("ResolveDraft failed: %v", fail)
			}
			if wire.WireModel != tc.wantWire {
				t.Fatalf("ResolveDraft WireModel = %q, want %q (wire=%+v)", wire.WireModel, tc.wantWire, wire)
			}
			if wire.Folded != tc.wantFold {
				t.Fatalf("ResolveDraft Folded = %v, want %v (wire=%+v)", wire.Folded, tc.wantFold, wire)
			}
			if tc.wantNoDrp {
				if wire.Effort != tc.effort {
					t.Fatalf("ResolveDraft Effort = %q, want %q (notices=%+v)", wire.Effort, tc.effort, wire.Notices)
				}
				for _, n := range wire.Notices {
					if n.Kind == "default_effort_dropped" {
						t.Fatalf("ResolveDraft unexpectedly dropped effort: notices=%+v", wire.Notices)
					}
				}
			}
		})
	}
}

func TestCursorPermissionModesSupported(t *testing.T) {
	for _, mode := range []string{proto.ModeDefault, "acceptEdits", proto.ModePlan, proto.ModeBypass} {
		if !PermissionModeSupported("cursor", 0, mode) {
			t.Errorf("PermissionModeSupported(\"cursor\", 0, %q) = false, want true", mode)
		}
	}
	if PermissionModeSupported("cursor", 0, "auto") {
		t.Errorf("PermissionModeSupported(\"cursor\", 0, \"auto\") = true, want false")
	}
}
