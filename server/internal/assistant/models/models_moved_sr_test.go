package models

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Tests of the models that moved here from the root package (#7891) once they needed no root production code:
// TestLastSeenAgentUnknownLauncher (launcher_fit_lastseen_test.go), TestTierModelResolutionErrorsLocalized and
// TestStartDefaultsCandidateAgentMetadataDoesNotGuessUnknownWrappers (start_defaults_converge_test.go), and
// TestModelConfigurationExtensionFailureIsVisible and TestTriageModelInUseByPlugins (models_test.go). Their fixtures
// are host_sr_test.go's and the component's test kit's copies of the root's.

// Nothing is guessed when the snapshot does not name the launcher either.
func TestLastSeenAgentUnknownLauncher(t *testing.T) {
	s, _ := readonlyTaskServiceSR(t)
	s.models.ZshrcMu.Lock()
	s.models.Zshrc = map[string][]proto.Launcher{"box": {{Name: "relay"}}}
	s.models.ZshrcMu.Unlock()
	if got := s.LastSeenAgent(context.Background(), "box", "other"); got != (StartAgent{}) {
		t.Fatalf("lastSeenAgent(other) = %+v, want nothing", got)
	}
	if got := s.LastSeenAgent(context.Background(), "elsewhere", "relay"); got != (StartAgent{}) {
		t.Fatalf("lastSeenAgent on another machine = %+v, want nothing", got)
	}
	if got := s.LastSeenAgent(context.Background(), "box", "relay"); got != (StartAgent{Agent: "claude"}) {
		t.Fatalf("lastSeenAgent(relay) = %+v, want claude", got)
	}
}

// Tier-resolution errors used by both resolveStart and preview expose a typed message in every client language.
func TestTierModelResolutionErrorsLocalized(t *testing.T) {
	for _, tc := range []struct {
		name, tier, key, wantEN string
		args                    i18n.Args
		setup                   func(*testing.T, *Component)
	}{
		{name: "unknown standalone role", tier: "typo", key: "assistant-model_profiles.err_live_role_not_found", wantEN: "No collaboration role uses typo. Available roles: daily, dev, fast, review, supervise, writing.", args: i18n.Args{"tier": i18n.Verbatim("typo"), "tiers": i18n.Verbatim("daily, dev, fast, review, supervise, writing")}, setup: func(t *testing.T, s *Component) {
			setCollaborationRoles(t, s, true)
			if err := s.PutSetting(context.Background(), ModelProfileStateKey, ModelProfileState{}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "deleted active profile", tier: "quick", key: "assistant-model_profiles.err_active_profile_missing", wantEN: "the model profile in use (gone) no longer exists: switch to another with model_profile_switch, or leave tier out", args: i18n.Args{"profile": i18n.Verbatim("gone")}, setup: func(t *testing.T, s *Component) {
			putTierProfilesL3(t, s, "gone", map[string]ModelTier{"quick": {Launcher: "claude"}}, nil)
		}},
		{name: "unknown tier", tier: "typo", key: "assistant-model_profiles.err_tier_not_found", wantEN: "the model profile in use (P) has no tier typo; its tiers: deep, plain, quick", args: i18n.Args{"profile": i18n.Verbatim("P"), "tier": i18n.Verbatim("typo"), "tiers": i18n.Verbatim("deep, plain, quick")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := defaultsHubSR(t)
			if tc.setup != nil {
				tc.setup(t, s)
			}
			_, err := s.PickTierCandidate(context.Background(), tc.tier, TierFacts{})
			if err == nil || err.Error() != tc.wantEN {
				t.Fatalf("legacy error = %v, want %q", err, tc.wantEN)
			}
			for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				if got, want := i18n.Localize(err, lang), i18n.T(lang, tc.key, tc.args); got != want {
					t.Fatalf("%s error = %q, want %q", lang, got, want)
				}
			}
		})
	}
}

// Candidate agent metadata follows real configured, last-seen and managed-launcher sources. A wrapper absent from all
// readable metadata stays unknown rather than being guessed as Claude.
func TestStartDefaultsCandidateAgentMetadataDoesNotGuessUnknownWrappers(t *testing.T) {
	s, _ := defaultsHubSR(t)
	ctx := context.Background()
	if err := s.PutSetting(ctx, LaunchersZshrcKey, map[string][]proto.Launcher{
		"box": {{Name: "seen", Source: "zshrc", Agent: "codex"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{{
		ManagedLauncher: proto.ManagedLauncher{Name: "direct", Kind: "api", Agent: "codex", BaseURL: "http://example.test"},
	}}); err != nil {
		t.Fatal(err)
	}
	lastSeen := s.CandidateAgentLookup(ctx, "box", nil, false)
	for name, want := range map[string]string{"claude": "claude", "seen": "codex", "direct": "codex", "absent": ""} {
		if got := lastSeen(name); got != want {
			t.Fatalf("last-seen metadata for %q = %q, want %q", name, got, want)
		}
	}
	known := s.CandidateAgentLookup(ctx, "box", []proto.Launcher{{Name: "gateway", Source: "zshrc"}}, true)
	if got := known("gateway"); got != "claude" {
		t.Fatalf("ordinary gateway agent = %q, want claude", got)
	}
	if got := known("absent"); got != "" {
		t.Fatalf("a known inventory's absent wrapper was guessed as %q", got)
	}
}

func TestModelConfigurationExtensionFailureIsVisible(t *testing.T) {
	s, f, _ := modelService(t)
	h := useHostM7(s, f) // the hub's voice plugins (the root's fakeHub.voice)
	h.voice = []assistantwire.VoicePlugin{{ID: "voice", Name: "Voice", Error: "读不到扩展模型列表"}}
	if p := purposeOf(t, s, "plugin.voice"); p.Status != "读不到扩展模型列表" || p.Kind != "plugin" {
		t.Fatalf("plugin failure was hidden: %+v", p)
	}
	h.voice = []assistantwire.VoicePlugin{{ID: "voice", Name: "Voice", Models: []ModelChoice{{ID: "v1"}}, Default: "v1"}}
	if r := modelRequest(s, "PATCH", "plugin.voice", `{"revision":0,"model":"v2"}`); r.Code != 400 {
		t.Fatalf("a model the plugin does not offer: %d %s", r.Code, r.Body.String())
	}
	if r := modelRequest(s, "PATCH", "plugin.voice", `{"revision":0,"model":"v1"}`); r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	params := map[string]any{}
	if err := s.ApplyModel(context.Background(), "plugin.voice", params); err != nil || params["model"] != "v1" {
		t.Fatalf("%v %v", params, err)
	}
}

// "Sorting" is not changed to one that cannot be called while plugins that need it are on (the hub names them).
func TestTriageModelInUseByPlugins(t *testing.T) {
	s, _, _ := modelService(t)
	needTriageL3(s, []string{"Example Notes"})
	r := modelRequest(s, "PATCH", "inbox.triage", `{"revision":0,"provider":"legacy.ai"}`)
	var out map[string]any
	_ = json.Unmarshal(r.Body.Bytes(), &out)
	if r.Code != 422 || out["code"] != "triage_model_in_use" || fmt.Sprint(out["plugins"]) != "[Example Notes]" {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	s.host.(*needTriageHostL3).names = nil
	if r := modelRequest(s, "PATCH", "inbox.triage", `{"revision":0,"provider":"legacy.ai"}`); r.Code == 422 {
		t.Fatalf("nothing needs it: %d %s", r.Code, r.Body.String())
	}
}
