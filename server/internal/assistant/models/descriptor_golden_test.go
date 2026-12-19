package models

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/agentexec/builtin"
	"github.com/nwverse/persona/server/internal/assistant/dispatchcap"
	"github.com/nwverse/persona/server/internal/proto"
)

// stringsOf flattens a slice of any defined string enum to []string so the
// golden test can compare against the legacy []string fact tables.
func stringsOf[E ~string](in []E) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = string(v)
	}
	return out
}

// TestBuiltinDescriptorsMatchLegacyFactTables is the golden consistency gate for
// W7-1a: the four built-in DriverDescriptors must carry the same per-value
// facts the legacy tables already define — AgentDisplayName, the
// ValidModelRunEffort vocabulary, dispatchcap's launcher profile and
// BuiltinRuntimeCaps. This test lives in the control plane (assistant/models)
// on purpose: agentexec/builtin must never import an assistant package, while
// the control plane may compare its tables against the contract.
func TestBuiltinDescriptorsMatchLegacyFactTables(t *testing.T) {
	caps := map[string]proto.RuntimeCapability{}
	for _, c := range BuiltinRuntimeCaps() {
		caps[c.Runtime] = c
	}

	for _, d := range builtin.Descriptors() {
		family := string(d.Identity.Family)
		t.Run(family, func(t *testing.T) {
			// Display name matches the server display-name table, traex included.
			if got, want := d.Presentation.DisplayName, AgentDisplayName(family); got != want {
				t.Errorf("DisplayName = %q, AgentDisplayName(%q) = %q", got, family, want)
			}

			// Effort vocabulary matches the exact proto word list the effort
			// switch uses for this family.
			wantEfforts := proto.EffortLevels
			if family == "codex" || family == "traex" {
				wantEfforts = proto.CodexEffortLevels
			}
			if !slices.Equal(stringsOf(d.Vocabulary.EffortLevels), wantEfforts) {
				t.Errorf("EffortLevels = %v, want %v", d.Vocabulary.EffortLevels, wantEfforts)
			}
			for _, e := range d.Vocabulary.EffortLevels {
				if !proto.ValidModelRunEffort(family, string(e)) {
					t.Errorf("effort %q in descriptor is rejected by ValidModelRunEffort(%q)", e, family)
				}
			}
			if got, want := d.Vocabulary.AllowAutoEffort, proto.ValidModelRunEffort(family, "auto"); got != want {
				t.Errorf("AllowAutoEffort = %v, ValidModelRunEffort(%q,auto) = %v", got, family, want)
			}

			// The descriptor's model.run invocation/behavior flags must agree
			// with the hub's modelRunAgentSupported gate (and the node registry,
			// which registers claude/codex/agy only). In particular traex must
			// not advertise an execution path that has no adapter.
			if got, want := d.Uses.ModelInvocation, modelRunAgentSupported(family); got != want {
				t.Errorf("Uses.ModelInvocation = %v, modelRunAgentSupported(%q) = %v", got, family, want)
			}
			if got, want := d.Behaviors.ModelRun, modelRunAgentSupported(family); got != want {
				t.Errorf("Behaviors.ModelRun = %v, modelRunAgentSupported(%q) = %v", got, family, want)
			}

			// Permission modes match dispatchcap's default (no launcher-listed set)
			// view, and the refusal flag matches StartModesRefused.
			wantModes := dispatchcap.PermissionModes(family, 0)
			if !slices.Equal(stringsOf(d.Vocabulary.PermissionModes), wantModes) {
				t.Errorf("PermissionModes = %v, dispatchcap.PermissionModes(%q,0) = %v",
					d.Vocabulary.PermissionModes, family, wantModes)
			}

			// InboxPermissionModes is the explicit effective inbox.agent set,
			// aligned value-for-value (and in proto order) with the dispatchcap
			// purpose rule. This pins the universal plan rejection and agy's
			// narrower mask instead of letting clients derive the restriction.
			var wantInboxModes []string
			for _, mode := range proto.PermissionModes {
				if dispatchcap.PermissionModeSupportedForPurpose(
					dispatchcap.PurposeAgent, family, 0, mode) {
					wantInboxModes = append(wantInboxModes, mode)
				}
			}
			if got := stringsOf(d.Vocabulary.InboxPermissionModes); !slices.Equal(got, wantInboxModes) {
				t.Errorf("InboxPermissionModes = %v, dispatchcap effective inbox.agent set = %v",
					d.Vocabulary.InboxPermissionModes, wantInboxModes)
			}
			if got, want := d.Vocabulary.RefusesStartPermissionModes,
				dispatchcap.StartModesRefused("launcher", family, proto.ModePlan, "") != nil; got != want {
				t.Errorf("RefusesStartPermissionModes = %v, dispatchcap refusal = %v", got, want)
			}
			if got, want := len(d.Vocabulary.PermissionModes) > 0, dispatchcap.StartTakesModes(family); got != want {
				t.Errorf("takes-start-modes = %v, dispatchcap.StartTakesModes = %v", got, want)
			}

			// Dispatch matrix matches the exported dispatchcap accessors value by value.
			if d.Dispatch.NativeInbox != dispatchcap.NativeInbox(family) {
				t.Errorf("NativeInbox = %v, dispatchcap = %v", d.Dispatch.NativeInbox, dispatchcap.NativeInbox(family))
			}
			if d.Dispatch.NativeReview != dispatchcap.NativeReview(family) {
				t.Errorf("NativeReview = %v, dispatchcap = %v", d.Dispatch.NativeReview, dispatchcap.NativeReview(family))
			}
			if d.Dispatch.Companion != dispatchcap.CompanionAgent(family) {
				t.Errorf("Companion = %v, dispatchcap = %v", d.Dispatch.Companion, dispatchcap.CompanionAgent(family))
			}
			if d.Dispatch.NeedsAssistantBackend != dispatchcap.NeedsAssistantBackend(family) {
				t.Errorf("NeedsAssistantBackend = %v, dispatchcap = %v",
					d.Dispatch.NeedsAssistantBackend, dispatchcap.NeedsAssistantBackend(family))
			}
			if d.Dispatch.Headless != dispatchcap.HeadlessAgent(family) {
				t.Errorf("Headless = %v, dispatchcap = %v", d.Dispatch.Headless, dispatchcap.HeadlessAgent(family))
			}
			if d.Dispatch.ChatModes != dispatchcap.UsesChatModes(family) {
				t.Errorf("ChatModes = %v, dispatchcap = %v", d.Dispatch.ChatModes, dispatchcap.UsesChatModes(family))
			}

			// Runtime declaration matches BuiltinRuntimeCaps for the three rows
			// that exist. traex has no row today and borrows Codex's effort list;
			// that gap is pinned here for the W7-1f convergence.
			cap, hasCap := caps[family]
			if family == "traex" {
				if hasCap {
					t.Fatalf("traex unexpectedly has a BuiltinRuntimeCaps row; update this golden check")
				}
				codexCap := caps["codex"]
				if !slices.Equal(stringsOf(d.Vocabulary.EffortLevels), codexCap.Efforts) {
					t.Errorf("traex efforts %v do not borrow codex efforts %v", d.Vocabulary.EffortLevels, codexCap.Efforts)
				}
			} else {
				if !hasCap {
					t.Fatalf("missing BuiltinRuntimeCaps row for %q", family)
				}
				if !slices.Equal([]proto.WireProtocol(d.Runtime.WireProtocols), cap.Protocols) {
					t.Errorf("WireProtocols = %v, cap = %v", d.Runtime.WireProtocols, cap.Protocols)
				}
				if d.Runtime.EffortVia != cap.EffortVia {
					t.Errorf("EffortVia = %q, cap = %q", d.Runtime.EffortVia, cap.EffortVia)
				}
				if !slices.Equal(d.Runtime.LiveSwitch, cap.LiveSwitch) {
					t.Errorf("LiveSwitch = %v, cap = %v", d.Runtime.LiveSwitch, cap.LiveSwitch)
				}
				if d.Runtime.ResumeAcrossChannel != cap.ResumeAcrossChannel {
					t.Errorf("ResumeAcrossChannel = %v, cap = %v", d.Runtime.ResumeAcrossChannel, cap.ResumeAcrossChannel)
				}
				if !slices.Equal(d.Runtime.ModelFamilies, cap.Families) {
					t.Errorf("ModelFamilies = %v, cap = %v", d.Runtime.ModelFamilies, cap.Families)
				}
				if d.Runtime.Managed != cap.Managed {
					t.Errorf("Managed = %v, cap = %v", d.Runtime.Managed, cap.Managed)
				}
				// agy's ACP row leaves Efforts empty (the catalog drives efforts);
				// only the CLI-flag rows declare the word list statically.
				if len(cap.Efforts) > 0 && !slices.Equal(stringsOf(d.Vocabulary.EffortLevels), cap.Efforts) {
					t.Errorf("EffortLevels = %v, cap efforts = %v", d.Vocabulary.EffortLevels, cap.Efforts)
				}
			}
		})
	}
}

// TestBuiltinDescriptorAliasesResolve pins the alias contract: every declared
// alias resolves to the canonical descriptor through the registry table, and
// the mandated TRAE spellings are present.
func TestBuiltinDescriptorAliasesResolve(t *testing.T) {
	r := &agentexec.Registry{}
	if err := builtin.Register(r); err != nil {
		t.Fatalf("register builtins: %v", err)
	}

	traex, ok := r.DescriptorByFamily("traex")
	if !ok {
		t.Fatal("traex descriptor missing")
	}
	wantAliases := map[string]bool{"traecli": false, "trae-cli": false, "trae_cli": false}
	for _, a := range traex.Presentation.Aliases {
		if _, ok := wantAliases[a]; ok {
			wantAliases[a] = true
		}
	}
	for alias, seen := range wantAliases {
		if !seen {
			t.Errorf("traex aliases %v missing %q", traex.Presentation.Aliases, alias)
		}
	}
	for _, alias := range traex.Presentation.Aliases {
		got, ok := r.DescriptorByFamily(alias)
		if !ok {
			t.Errorf("alias %q did not resolve", alias)
			continue
		}
		if got.Identity.Family != agentexec.FamilyTraex {
			t.Errorf("alias %q resolved to %q, want traex", alias, got.Identity.Family)
		}
	}

	// Unknown families miss gracefully.
	if _, ok := r.DescriptorByFamily("not-a-driver"); ok {
		t.Fatal("unknown family resolved")
	}
}

// TestInferAgentFromLauncherNameUsesDescriptors pins the W7-1f central switch
// convergence: launcher names canonicalize through the descriptor table
// (including traex and its aliases), the external omp launcher stays exact,
// and an unknown wrapper infers no agent.
func TestInferAgentFromLauncherNameUsesDescriptors(t *testing.T) {
	want := map[string]string{
		"claude":      "claude",
		"codex":       "codex",
		"agy":         "agy",
		"traex":       "traex",
		"trae-cli":    "traex",
		"trae_cli":    "traex",
		"antigravity": "agy",
		"omp":         "omp",
		"pi":          "",
		"cursor":      "",
		"my-wrapper":  "",
		"":            "",
	}
	for name, wantAgent := range want {
		if got := InferAgentFromLauncherName(name); got != wantAgent {
			t.Errorf("InferAgentFromLauncherName(%q) = %q, want %q", name, got, wantAgent)
		}
	}
}

// TestAgentDisplayNameUsesDescriptors pins branded names from the descriptor
// table while external/unknown agents keep their raw label.
func TestAgentDisplayNameUsesDescriptors(t *testing.T) {
	want := map[string]string{
		"claude": "Claude Code",
		"codex":  "Codex",
		"agy":    "Antigravity",
		"traex":  "TRAE CLI",
		"omp":    "omp",
		"cursor": "cursor",
		"weird":  "weird",
	}
	for agent, wantName := range want {
		if got := AgentDisplayName(agent); got != wantName {
			t.Errorf("AgentDisplayName(%q) = %q, want %q", agent, got, wantName)
		}
	}
}

// TestModelRunAgentSupportedUsesDescriptorBehavior pins the model.run gate to
// the descriptor Behaviors.ModelRun fact: empty agent is decided by source
// checks, claude/codex/agy are supported, and traex/external families are not.
func TestModelRunAgentSupportedUsesDescriptorBehavior(t *testing.T) {
	supported := map[string]bool{
		"": true, "claude": true, "codex": true, "agy": true,
		"traex": false, "omp": false, "pi": false, "cursor": false, "weird": false,
	}
	for agent, want := range supported {
		if got := modelRunAgentSupported(agent); got != want {
			t.Errorf("modelRunAgentSupported(%q) = %v, want %v", agent, got, want)
		}
	}
}

// TestBuiltinTakeoverCapabilityIsUnified pins w7-f5: the descriptor carries a
// single strongly typed takeover kind per driver, matching the routes that
// exist today (Claude and Codex); Antigravity and TRAE have no takeover route.
func TestBuiltinTakeoverCapabilityIsUnified(t *testing.T) {
	want := map[string]agentexec.TakeoverCapability{
		"claude": {Supported: true, Kind: agentexec.TakeoverClaude},
		"codex":  {Supported: true, Kind: agentexec.TakeoverCodex},
		"agy":    {},
		"traex":  {},
	}
	for _, d := range builtin.Descriptors() {
		family := string(d.Identity.Family)
		if got, want := d.Takeover, want[family]; got != want {
			t.Errorf("%s Takeover = %+v, want %+v", family, got, want)
		}
	}
}
