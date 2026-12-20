package runtimesdk

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDriverDescriptorWireJSONRoundTrip(t *testing.T) {
	orig := DriverDescriptor{
		Version:     DescriptorVersion,
		Family:      DriverFamilyClaude,
		Protocol:    DriverProtocolCLI,
		ExtID:       "example-ext",
		RuntimeID:   "example-rt",
		DisplayName: "Example Driver",
		Aliases:     []string{"example", "ex-cli"},
		Icon:        &DriverIcon{Kind: DriverIconKindBuiltin, Key: "claude", Path: "icons/claude.svg"},
		Brand:       &DriverBrand{Accent: "#cc785c", Glyph: "C"},
		SearchTerms: []string{"anthropic", "coding"},
		PermissionModes: []DriverPermissionMode{
			DriverPermissionModeDefault,
			DriverPermissionModeAcceptEdits,
			DriverPermissionModePlan,
			DriverPermissionModeAuto,
			DriverPermissionModeBypass,
		},
		RefusesStartPermissionModes: false,
		ChatPermissionModes:         []DriverPermissionMode{DriverPermissionModeDefault, DriverPermissionModeBypass},
		InboxPermissionModes:        []DriverPermissionMode{DriverPermissionModeDefault, DriverPermissionModeAcceptEdits},
		EffortLevels: []DriverEffortLevel{
			DriverEffortLow,
			DriverEffortMedium,
			DriverEffortHigh,
			DriverEffortMax,
		},
		DefaultEffort:   DriverEffortMedium,
		AllowAutoEffort: true,
		ModeMapping: &DriverModeMapping{
			Permission: map[DriverPermissionMode]string{
				DriverPermissionModeDefault: "default",
				DriverPermissionModeBypass:  "dangerously-skip-permissions",
			},
			Effort: map[DriverEffortLevel]string{
				DriverEffortHigh: "high",
			},
		},
		Uses: &DriverUses{
			InteractiveSession: true,
			HostedAssistant:    true,
			ModelInvocation:    true,
			ModelDiscovery:     true,
			HealthProbe:        true,
			TerminalPane:       false,
			ResumeSession:      true,
		},
		Dispatch: &DriverDispatch{
			NativeInbox:           true,
			NativeReview:          true,
			Companion:             true,
			Headless:              true,
			NeedsAssistantBackend: false,
			ChatModes:             true,
		},
		Runtime: &DriverRuntime{
			WireProtocols:       []WireProtocol{WireProtocolAnthropicMessages, WireProtocolACPNative},
			EffortVia:           EffortViaCLIFlag,
			LiveSwitch:          []string{"model", "effort"},
			ResumeAcrossChannel: true,
			ModelFamilies:       []string{"claude"},
			Managed:             true,
		},
		Behaviors: &DriverBehaviors{
			FirstMessageDirectStart: true,
			Rewind:                  true,
			Fork:                    true,
			RunHere:                 true,
			TerminalClaim:           false,
			TranscriptKinds:         []DriverTranscriptKind{DriverTranscriptClaudeJSONL, DriverTranscriptRuntimeItems},
			History:                 true,
			Checkpoint:              true,
			Assistant:               true,
			ModelRun:                true,
			ModelCatalog:            true,
			UsageReader:             true,
			HookInstall:             true,
		},
		Takeover: &DriverTakeover{
			Supported: true,
			Kind:      DriverTakeoverDriver,
		},
		OriginAttestation: &DriverOrigin{
			InboxPolicy: true,
			Attestation: DriverAttestationVerifiedCompanion,
		},
		GuestIsolation: true,
		Package: &DriverPackage{
			Kind:    DriverPackageExtension,
			Name:    "example-driver",
			Version: "1.2.3",
			Path:    "/opt/example",
		},
	}

	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal DriverDescriptor: %v", err)
	}

	var decoded DriverDescriptor
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal DriverDescriptor: %v", err)
	}
	if !reflect.DeepEqual(orig, decoded) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", decoded, orig)
	}
}

func TestDriverDescriptorUnknownEnumsDowngrade(t *testing.T) {
	raw := []byte(`{
		"version": 1,
		"family": "future-family-v9",
		"protocol": "future-proto",
		"ext_id": "acme/future",
		"display_name": "Future Driver",
		"permission_modes": ["default", "futureMode"],
		"effort_levels": ["low", "hyper"],
		"default_effort": "hyper",
		"mode_mapping": {
			"permission": {"default": "d", "futureMode": "f"},
			"effort": {"low": "l", "hyper": "h"}
		},
		"unknown_future_field": {"nested": [1, 2, 3]}
	}`)

	var desc DriverDescriptor
	if err := json.Unmarshal(raw, &desc); err != nil {
		t.Fatalf("unmarshal with unknown fields/tokens failed: %v", err)
	}
	if desc.Family != DriverFamilyUnknown || desc.Family.Known() {
		t.Fatalf("family = %q, want unknown", desc.Family)
	}
	if desc.Protocol != DriverProtocolUnknown {
		t.Fatalf("protocol = %q, want unknown", desc.Protocol)
	}
	if desc.ExtID != "acme/future" || desc.DisplayName != "Future Driver" {
		t.Fatalf("known fields lost: ext_id=%q display_name=%q", desc.ExtID, desc.DisplayName)
	}
	wantModes := []DriverPermissionMode{DriverPermissionModeDefault, DriverPermissionModeUnknown}
	if !reflect.DeepEqual(desc.PermissionModes, wantModes) {
		t.Fatalf("permission_modes = %v, want %v", desc.PermissionModes, wantModes)
	}
	wantEfforts := []DriverEffortLevel{DriverEffortLow, DriverEffortLevelUnknown}
	if !reflect.DeepEqual(desc.EffortLevels, wantEfforts) {
		t.Fatalf("effort_levels = %v, want %v", desc.EffortLevels, wantEfforts)
	}
	if desc.DefaultEffort != DriverEffortLevelUnknown {
		t.Fatalf("default_effort = %q, want unknown", desc.DefaultEffort)
	}
	if desc.ModeMapping == nil || desc.ModeMapping.Permission[DriverPermissionModeUnknown] != "f" {
		t.Fatalf("mode_mapping.permission unknown key did not collapse: %+v", desc.ModeMapping)
	}
	if desc.ModeMapping.Effort[DriverEffortLevelUnknown] != "h" {
		t.Fatalf("mode_mapping.effort unknown key did not collapse: %+v", desc.ModeMapping)
	}
}

func TestDriverDescriptorCloneIsolation(t *testing.T) {
	orig := DriverDescriptor{
		Version:     DescriptorVersion,
		Family:      DriverFamilyAGY,
		Aliases:     []string{"agy"},
		SearchTerms: []string{"antigravity"},
		Icon:        &DriverIcon{Kind: DriverIconKindBuiltin, Key: "agy"},
		ModeMapping: &DriverModeMapping{
			Permission: map[DriverPermissionMode]string{DriverPermissionModeDefault: "ask"},
			Effort:     map[DriverEffortLevel]string{DriverEffortHigh: "high"},
		},
		Runtime: &DriverRuntime{
			WireProtocols: []WireProtocol{WireProtocolACPNative},
			LiveSwitch:    []string{"effort"},
			ModelFamilies: []string{"gemini"},
		},
		Behaviors: &DriverBehaviors{
			TranscriptKinds: []DriverTranscriptKind{DriverTranscriptAgyJSON},
		},
		Package: &DriverPackage{Kind: DriverPackageBuiltin, Name: "agy"},
	}

	cp := orig.Clone()
	cp.Aliases[0] = "mutated"
	cp.SearchTerms[0] = "mutated"
	cp.Icon.Key = "mutated"
	cp.ModeMapping.Permission[DriverPermissionModeDefault] = "mutated"
	cp.ModeMapping.Effort[DriverEffortHigh] = "mutated"
	cp.Runtime.WireProtocols[0] = WireProtocolOpenAIChat
	cp.Runtime.LiveSwitch[0] = "mutated"
	cp.Runtime.ModelFamilies[0] = "mutated"
	cp.Behaviors.TranscriptKinds[0] = DriverTranscriptNone
	cp.Package.Name = "mutated"

	if orig.Aliases[0] != "agy" || orig.SearchTerms[0] != "antigravity" ||
		orig.Icon.Key != "agy" || orig.ModeMapping.Permission[DriverPermissionModeDefault] != "ask" ||
		orig.ModeMapping.Effort[DriverEffortHigh] != "high" ||
		orig.Runtime.WireProtocols[0] != WireProtocolACPNative ||
		orig.Runtime.LiveSwitch[0] != "effort" || orig.Runtime.ModelFamilies[0] != "gemini" ||
		orig.Behaviors.TranscriptKinds[0] != DriverTranscriptAgyJSON ||
		orig.Package.Name != "agy" {
		t.Fatalf("Clone did not isolate nested mutations: %+v", orig)
	}
}
