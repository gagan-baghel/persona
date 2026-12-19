package launchadapt_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launch"
	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
	"github.com/nwverse/persona/server/internal/proto"
)

func buildAdapterFacts(t *testing.T, unhealthyPairs [][2]string) launch.LaunchFacts {
	t.Helper()
	var f launchadapt.Facts
	f.AddRuntime(proto.RuntimeCapability{
		Runtime:   "claude",
		Protocols: []proto.WireProtocol{proto.ProtocolAnthropicMessages},
		Managed:   true,
		Efforts:   []string{"low", "medium", "high", "max"},
		EffortVia: proto.EffortCLIFlag,
		Families:  []string{"claude"},
	})
	f.AddRuntime(proto.RuntimeCapability{
		Runtime:   "codex",
		Protocols: []proto.WireProtocol{proto.ProtocolOpenAIResponses},
		Managed:   true,
		Efforts:   []string{"low", "medium", "high", "xhigh"},
		EffortVia: proto.EffortCLIFlag,
		Families:  []string{"gpt"},
	})
	f.AddRuntime(proto.RuntimeCapability{
		Runtime:   "agy",
		Protocols: []proto.WireProtocol{proto.ProtocolAnthropicMessages},
		Managed:   true,
		Efforts:   []string{"low", "medium", "high"},
		EffortVia: proto.EffortACPConfig,
		Families:  []string{"gemini"},
	})
	f.AddChannel(proto.ChannelSupply{
		Name:        "gw-alpha",
		DisplayName: "Gateway Alpha",
		Kind:        proto.ChannelManaged,
		Endpoints:   []proto.WireProtocol{proto.ProtocolAnthropicMessages, proto.ProtocolOpenAIResponses},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
		Models: []proto.ChannelModel{
			{Canonical: "claude-opus-5-5", Efforts: []string{"low", "medium", "high"}},
			{Canonical: "gpt-6.2-sol", Efforts: []string{"low", "medium", "high"}},
			{Canonical: "gemini-4-neon", Efforts: []string{"low", "medium", "high"}, Edges: []proto.ChannelEdge{{Tier: proto.EdgeBridgedStable}}},
		},
	})
	f.AddChannel(proto.ChannelSupply{
		Name:        "native:agy",
		Kind:        proto.ChannelNative,
		Runtime:     "agy",
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
		Models:      []proto.ChannelModel{{Canonical: "gemini-4-neon"}},
	})
	f.AddAlias(proto.LauncherAlias{
		Launcher: "gw-claude",
		Spec:     proto.ExecutionSpec{Runtime: "claude", Channel: "gw-alpha", Model: "claude-opus-5-5"},
	})
	f.AddMachine(proto.MachineReadiness{
		Machine:  "alpha",
		Name:     "Alpha",
		Online:   true,
		Known:    true,
		Runtimes: []string{"claude", "codex", "agy"},
		Channels: []string{"gw-alpha", "native:agy"},
	})
	f.AddMachinePool("alpha", "research")
	for _, up := range unhealthyPairs {
		f.MarkUnhealthyPair("alpha", up[0], up[1])
	}
	f.AddPreset(assistantwire.LaunchPresetInput{
		Name:     "core",
		Launcher: "gw-claude",
		Effort:   "high",
	})
	f.SetCaller(assistantwire.LaunchCallerInput{
		Ceiling:        "workspace",
		ParentMachine:  "alpha",
		ParentSession:  "sess-parent",
		Outbound:       "allowed",
		PromptReadonly: false,
	})
	return domaintest.Ok(t, f.Build())
}

func TestDraftTranslatorsAndWireResolvedRoundTrip(t *testing.T) {
	facts := buildAdapterFacts(t, nil)

	translators := []struct {
		name string
		fn   func(assistantwire.LaunchDraftInput) outcome.Of[launch.LaunchDraft, launch.Fail]
		in   assistantwire.LaunchDraftInput
		cap  string
	}{
		{"agent_start", launchadapt.DraftFromAgentStart, assistantwire.LaunchDraftInput{Machine: "alpha", Preset: "core"}, "workspace"},
		{"task_plan", launchadapt.DraftFromTaskPlan, assistantwire.LaunchDraftInput{Pool: "research", Runtime: "claude", Channel: "gw-alpha"}, "workspace"},
		{"a2a_send", launchadapt.DraftFromA2ASend, assistantwire.LaunchDraftInput{Machine: "alpha", Model: "gemini-4-neon"}, "readonly"},
		{"dispatch_start", launchadapt.DraftFromDispatchStart, assistantwire.LaunchDraftInput{Machine: "alpha", Runtime: "codex", Channel: "gw-alpha", Speed: "ultrafast"}, "workspace"},
		{"task_spawn", launchadapt.DraftFromTaskSpawn, assistantwire.LaunchDraftInput{Machine: "alpha", Runtime: "claude", Channel: "gw-alpha"}, "workspace"},
		{"http_sessions", launchadapt.DraftFromHTTPSession, assistantwire.LaunchDraftInput{Machine: "alpha", Preset: "core"}, "workspace"},
		{"todo_handoff", launchadapt.DraftFromHandoff, assistantwire.LaunchDraftInput{Machine: "alpha", Launcher: "gw-claude"}, "workspace"},
		{"backend_workspace", launchadapt.DraftFromBackendWorkspace, assistantwire.LaunchDraftInput{Machine: "alpha", Launcher: "gw-claude"}, "workspace"},
		{"lark_start", launchadapt.DraftFromLarkStart, assistantwire.LaunchDraftInput{Machine: "alpha", Launcher: "gw-claude"}, "workspace"},
		{"session_review", launchadapt.DraftFromSessionReview, assistantwire.LaunchDraftInput{Machine: "alpha", Model: "gemini-4-neon"}, "readonly"},
		{"auto_review", launchadapt.DraftFromAutoReview, assistantwire.LaunchDraftInput{Machine: "alpha", Model: "gemini-4-neon"}, "readonly"},
		{"timeout_continue", launchadapt.DraftFromTimeoutContinue, assistantwire.LaunchDraftInput{Machine: "alpha", Launcher: "gw-claude"}, "workspace"},
		{"launcher_repair", launchadapt.DraftFromLauncherRepair, assistantwire.LaunchDraftInput{Machine: "alpha", Launcher: "gw-claude"}, "workspace"},
		{"task_successor", launchadapt.DraftFromTaskSuccessor, assistantwire.LaunchDraftInput{Machine: "alpha", Launcher: "gw-claude"}, "workspace"},
	}

	for _, tc := range translators {
		t.Run(tc.name, func(t *testing.T) {
			draft := domaintest.Ok(t, tc.fn(tc.in))
			resolved := domaintest.Ok(t, launch.Resolve(draft, facts))
			wire := launchadapt.WireResolved(resolved)
			if string(wire.Machine) != "alpha" {
				t.Fatalf("machine = %q, want alpha", wire.Machine)
			}
			if wire.Capability != tc.cap {
				t.Fatalf("capability = %q, want %q", wire.Capability, tc.cap)
			}
			if !wire.SameExplicitChoices(wire) {
				t.Fatalf("SameExplicitChoices(self) = false")
			}
			if tc.name == "a2a_send" || tc.name == "session_review" || tc.name == "auto_review" {
				if wire.Runtime != "claude" || wire.Channel != "gw-alpha" || wire.Model != "gemini-4-neon" {
					t.Fatalf("readonly reroute got %+v", wire)
				}
				if len(wire.Notices) == 0 || wire.Notices[0].Kind != "pair_switched_readonly" || wire.Notices[0].SkippedRuntime != "agy" {
					t.Fatalf("notices = %+v, want pair_switched_readonly(agy)", wire.Notices)
				}
			}
			if tc.name == "dispatch_start" && wire.Speed != "ultrafast" {
				t.Fatalf("codex ultrafast got speed=%q", wire.Speed)
			}
		})
	}
}

// Every engine a computer can enable is a host New Agent may name (Open in, or a workspace of that engine): a start
// that names one resolves and keeps it, instead of being refused as launch.host.invalid.
func TestEveryEngineHostStartsAndRoundTrips(t *testing.T) {
	facts := buildAdapterFacts(t, nil)
	for _, host := range proto.EngineHostIDs {
		t.Run(host, func(t *testing.T) {
			draft := domaintest.Ok(t, launchadapt.DraftFromHTTPSession(assistantwire.LaunchDraftInput{Machine: "alpha", Preset: "core", Host: host}))
			wire := launchadapt.WireResolved(domaintest.Ok(t, launch.Resolve(draft, facts)))
			if wire.Host != host {
				t.Fatalf("host = %q, want %q", wire.Host, host)
			}
			// Hub-side starts build a fresh params map, so the host must come from the resolved launch.
			params := map[string]any{}
			wire.ApplyToParams(params, true)
			if params["host"] != host {
				t.Fatalf("session.start host = %v, want %q", params["host"], host)
			}
		})
	}
	if code := domaintest.Fails(t, launchadapt.DraftFromHTTPSession(assistantwire.LaunchDraftInput{Machine: "alpha", Host: "no-such-engine"})); code != "invalid launch.host.invalid host" {
		t.Fatalf("unknown host = %q, want invalid launch.host.invalid host", code)
	}
}

func TestUnhealthyPairNoticeInWireResolved(t *testing.T) {
	facts := buildAdapterFacts(t, [][2]string{{"claude", "gw-alpha"}})
	draft := domaintest.Ok(t, launchadapt.DraftFromA2ASend(assistantwire.LaunchDraftInput{
		Machine:    "alpha",
		Model:      "gemini-4-neon",
		Capability: "readonly",
	}))
	resolved := domaintest.Ok(t, launch.Resolve(draft, facts))
	wire := launchadapt.WireResolved(resolved)
	if wire.Runtime != "codex" || wire.Channel != "gw-alpha" {
		t.Fatalf("got %+v, want codex+gw-alpha", wire)
	}
}

func TestPlaceholderMachineIncludesManagedChannels(t *testing.T) {
	wire := domaintest.Ok(t, launchadapt.ResolveDraft(launchadapt.DraftFromHTTPSession, assistantwire.LaunchResolveInput{
		Draft: assistantwire.LaunchDraftInput{
			Machine:  "_",
			Runtime:  "codex",
			Channel:  "gw",
			Launcher: "gw-codex",
			Model:    "custom-model",
		},
		Facts: assistantwire.LaunchFactsSnapshot{
			Runtimes: []proto.RuntimeCapability{{
				Runtime:   "codex",
				Protocols: []proto.WireProtocol{proto.ProtocolOpenAIResponses},
				Managed:   true,
			}},
			Channels: []proto.ChannelSupply{{
				Name:        "gw",
				Kind:        proto.ChannelManaged,
				Endpoints:   []proto.WireProtocol{proto.ProtocolOpenAIResponses},
				ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough},
				Models:      []proto.ChannelModel{{Canonical: "m1"}},
			}},
			Aliases: []proto.LauncherAlias{{
				Launcher: "gw-codex",
				Spec:     proto.ExecutionSpec{Runtime: "codex", Channel: "gw", Model: "m1"},
			}},
			Machines: []proto.MachineReadiness{{
				Machine: "_",
				Name:    "_",
				Online:  true,
			}},
			Caller: assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed"},
		},
	}))
	if wire.Runtime != "codex" || wire.Channel != "gw" || wire.WireModel != "custom-model" || wire.LegacyLauncher != "gw-codex" {
		t.Fatalf("unexpected resolved placeholder launch: %+v", wire)
	}
}

// A pair catalog's aliases reach the resolver (#26169): an alias with a listed model resolves to it, and one the
// runtime resolves itself goes as it is, although both names are prefixes of several listed models.
func TestPairCatalogAliasesReachTheResolver(t *testing.T) {
	resolve := func(model string) assistantwire.ResolvedLaunchWire {
		return domaintest.Ok(t, launchadapt.ResolveDraft(launchadapt.DraftFromHTTPSession, assistantwire.LaunchResolveInput{
			Draft: assistantwire.LaunchDraftInput{Machine: "alpha", Launcher: "claude", Model: model},
			Facts: assistantwire.LaunchFactsSnapshot{
				Runtimes: []proto.RuntimeCapability{{Runtime: "claude", Protocols: []proto.WireProtocol{proto.ProtocolAnthropicMessages}}},
				Channels: []proto.ChannelSupply{{Name: "native:claude", Kind: proto.ChannelNative, Runtime: "claude"}},
				Aliases:  []proto.LauncherAlias{{Launcher: "claude", Spec: proto.ExecutionSpec{Runtime: "claude", Channel: "native:claude"}}},
				Machines: []proto.MachineReadiness{{Machine: "alpha", Online: true, Known: true, Runtimes: []string{"claude"}, Channels: []string{"native:claude"}}},
				PairCatalogs: []assistantwire.LaunchPairCatalogInput{{
					Machine: "alpha", Runtime: "claude", Channel: "native:claude", Known: true,
					Supply: proto.ChannelSupply{Name: "native:claude", Kind: proto.ChannelNative, Runtime: "claude", Models: []proto.ChannelModel{
						{Canonical: "claude-opus-5-5"}, {Canonical: "claude-opus-4-8"}, {Canonical: "claude-fable-5-2"}, {Canonical: "claude-fable-5-1"},
					}},
					ModelAliases:   map[string]string{"opus": "claude-opus-5-5"},
					RuntimeAliases: []string{"fable"},
				}},
				Caller: assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed"},
			},
		}))
	}
	for model, want := range map[string]string{"opus": "claude-opus-5-5", "fable": "fable", "claude-opus-4-8": "claude-opus-4-8"} {
		if wire := resolve(model); wire.Runtime != "claude" || wire.Channel != "native:claude" || wire.WireModel != want {
			t.Fatalf("%s resolved as %+v, want claude on native:claude with %s", model, wire, want)
		}
	}
}

func TestSameExplicitChoicesAllowsSameRuntimeStandIn(t *testing.T) {
	preflight := assistantwire.ResolvedLaunchWire{
		Runtime:        "codex",
		Channel:        "native:codex",
		Model:          "model-three",
		LegacyLauncher: "codex",
		Sources: assistantwire.LaunchSourcesWire{
			Runtime: "explicit",
			Channel: "explicit",
			Model:   "explicit",
		},
	}
	standIn := preflight
	standIn.Channel = "shell:codex-cpa"
	standIn.LegacyLauncher = "codex-cpa"
	standIn.Notices = []assistantwire.LaunchNoticeWire{{
		Kind:        "launcher_swapped",
		Original:    "codex",
		Replacement: "codex-cpa",
		Text:        "started on codex-cpa instead of codex",
	}}
	if !preflight.SameExplicitChoices(standIn) {
		t.Fatalf("expected same-runtime stand-in to satisfy SameExplicitChoices")
	}
	driftedModel := standIn
	driftedModel.Model = "other-model"
	if preflight.SameExplicitChoices(driftedModel) {
		t.Fatalf("expected explicit model drift to be rejected")
	}
	driftedChannel := preflight
	driftedChannel.Channel = "other-gw"
	if preflight.SameExplicitChoices(driftedChannel) {
		t.Fatalf("expected non-stand-in explicit channel drift to be rejected")
	}
}

func TestNoModeAndWorkRuntimeEffortPoliciesInBuildLaunchFacts(t *testing.T) {
	baseFacts := func(host string, deferExplicit bool) assistantwire.LaunchFactsSnapshot {
		return assistantwire.LaunchFactsSnapshot{
			Runtimes: []proto.RuntimeCapability{
				{Runtime: "omp", EffortVia: proto.EffortNone, Managed: true},
				{Runtime: "pi"},
			},
			Channels: []proto.ChannelSupply{
				{Name: proto.NativeChannel("omp"), Kind: proto.ChannelNative, Runtime: "omp"},
				{Name: proto.NativeChannel("pi"), Kind: proto.ChannelNative, Runtime: "pi"},
			},
			Aliases: []proto.LauncherAlias{
				{Launcher: "omp", Spec: proto.ExecutionSpec{Runtime: "omp", Channel: proto.NativeChannel("omp")}},
				{Launcher: "pi", Spec: proto.ExecutionSpec{Runtime: "pi", Channel: proto.NativeChannel("pi")}},
			},
			Machines: []proto.MachineReadiness{{
				Machine:  "box",
				Name:     "box",
				Online:   true,
				Known:    true,
				Runtimes: []string{"omp", "pi"},
				Channels: []string{proto.NativeChannel("omp"), proto.NativeChannel("pi")},
			}},
			ModelDefaults:             assistantwire.LaunchDefaultsInput{Launcher: "omp", Model: "provider/settings-model", Effort: "high"},
			Caller:                    assistantwire.LaunchCallerInput{Ceiling: "full", Outbound: "allowed"},
			EffectiveHost:             host,
			DeferNoModeExplicitEffort: deferExplicit,
		}
	}

	t.Run("omp on herdr defers explicit effort for direct app start and drops default", func(t *testing.T) {
		gotExplicit := domaintest.Ok(t, launchadapt.ResolveDraft(launchadapt.DraftFromHTTPSession, assistantwire.LaunchResolveInput{
			Draft: assistantwire.LaunchDraftInput{Machine: "box", Launcher: "omp", Effort: "low"},
			Facts: baseFacts(proto.EngineHerdr, true),
		}))
		if gotExplicit.WireEffort != "low" {
			t.Fatalf("explicit omp effort = %+v, want low", gotExplicit)
		}
		gotDefault := domaintest.Ok(t, launchadapt.ResolveDraft(launchadapt.DraftFromHTTPSession, assistantwire.LaunchResolveInput{
			Draft: assistantwire.LaunchDraftInput{Machine: "box"},
			Facts: baseFacts(proto.EngineHerdr, true),
		}))
		if gotDefault.WireEffort != "" || gotDefault.WireModel != "provider/settings-model" {
			t.Fatalf("default omp on herdr = %+v, want dropped effort and settings model", gotDefault)
		}
	})

	t.Run("omp on herdr refuses explicit effort for assistant tool calls", func(t *testing.T) {
		if code := domaintest.Fails(t, launchadapt.ResolveDraft(launchadapt.DraftFromAgentStart, assistantwire.LaunchResolveInput{
			Draft: assistantwire.LaunchDraftInput{Machine: "box", Launcher: "omp", Effort: "high"},
			Facts: baseFacts(proto.EngineHerdr, false),
		})); code != "refused launch.effort.unsupported" {
			t.Fatalf("omp explicit effort on agent_start = %q", code)
		}
	})

	t.Run("omp on tern keeps model settings effort", func(t *testing.T) {
		got := domaintest.Ok(t, launchadapt.ResolveDraft(launchadapt.DraftFromHTTPSession, assistantwire.LaunchResolveInput{
			Draft: assistantwire.LaunchDraftInput{Machine: "box", Launcher: "omp"},
			Facts: baseFacts(proto.EngineTern, true),
		}))
		if got.WireEffort != "high" || got.WireModel != "provider/settings-model" {
			t.Fatalf("omp on tern = %+v, want model+effort kept", got)
		}
	})

	t.Run("work agent pi drops explicit effort without refusing", func(t *testing.T) {
		got := domaintest.Ok(t, launchadapt.ResolveDraft(launchadapt.DraftFromAgentStart, assistantwire.LaunchResolveInput{
			Draft: assistantwire.LaunchDraftInput{Machine: "box", Launcher: "pi", Effort: "high"},
			Facts: baseFacts(proto.EngineHerdr, false),
		}))
		if got.WireEffort != "" {
			t.Fatalf("pi explicit effort = %+v, want dropped", got)
		}
	})
}
