package models

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A stored Codex launcher's report is asked about Responses, whatever its stored api.
func TestCapabilityProtocol(t *testing.T) {
	for want, target := range map[string]probeTarget{
		"messages":         {},
		"responses":        {Api: "responses"},
		"chat_completions": {Api: "chat", Kind: "api"},
	} {
		if got := target.CapabilityProtocol(); got != want {
			t.Errorf("%+v: %s, want %s", target, got, want)
		}
	}
	if got := (probeTarget{Agent: "codex"}).CapabilityProtocol(); got != "responses" {
		t.Errorf("codex: %s", got)
	}
}

// A cindy model's output limit, image input, tool calls and reasoning false come in as discovery reads a gateway's;
// its levels as before (the ones Claude Code takes, the default only among them).
func TestCindyModelMetadata(t *testing.T) {
	var m cindyModel
	if err := json.Unmarshal([]byte(`{"id":"example","maxOutputTokens":32000,"supportsImageInput":true,"supportsToolCalls":false,
		"reasoning":true,"reasoningEfforts":["minimal","low","high"],"reasoningDefaultEffort":"high"}`), &m); err != nil {
		t.Fatal(err)
	}
	pm := cindyProviderModel(m)
	if pm.MaxOutputTokens != 32000 || pm.ImageInput == nil || !*pm.ImageInput || pm.ToolCalls == nil || *pm.ToolCalls || pm.NoEffort ||
		!slices.Equal(pm.Efforts, []string{"low", "high"}) || pm.AllEfforts != nil || pm.DefaultEffort != "high" {
		t.Fatalf("%+v", pm)
	}
	if pm := cindyProviderModel(cindyModel{ID: "plain", Reasoning: ptr(false)}); !pm.NoEffort || pm.Efforts != nil {
		t.Fatalf("reasoning false: %+v", pm)
	}
	if pm := cindyProviderModel(cindyModel{ID: "unsaid", ReasoningEfforts: []string{"high"}}); pm.NoEffort || pm.MaxOutputTokens != 0 ||
		pm.ImageInput != nil || pm.ToolCalls != nil {
		t.Fatalf("nothing said: %+v", pm)
	}
}

// Saving keeps the levels in the words the provider's agent or API takes: Codex's minimal and ultra, a direct API's
// none, Claude Code's low…max alone (efforts says all of it then). Levels changed by hand, or a client that knows
// nothing of all_efforts, leave efforts the truth; levels chosen undo an explicit none.
func TestSavedEffortsFollowTheProvidersVocabulary(t *testing.T) {
	m := func(efforts, all []string, none bool, def string) proto.ProviderModel {
		return proto.ProviderModel{ID: "m", Efforts: efforts, AllEfforts: all, NoEffort: none, DefaultEffort: def}
	}
	claude, codex, direct := ProviderEffortVocab("launcher", "claude"), ProviderEffortVocab("", "codex"), ProviderEffortVocab("api", "")
	for _, tc := range []struct {
		name  string
		in    proto.ProviderModel
		vocab []string
		want  proto.ProviderModel
	}{
		{"claude drops minimal", m([]string{"low", "high"}, []string{"minimal", "low", "high"}, false, "high"), claude,
			m([]string{"low", "high"}, nil, false, "high")},
		{"codex keeps minimal and ultra", m([]string{"low", "high", "max"}, []string{"minimal", "high", "ultra"}, false, ""), codex,
			m([]string{"low", "high", "max"}, []string{"minimal", "high", "ultra"}, false, "")},
		{"codex drops none", m([]string{"low"}, []string{"none", "low"}, false, ""), codex, m([]string{"low"}, nil, false, "")},
		{"direct keeps none", m([]string{"low", "high"}, []string{"none", "low", "high"}, false, ""), direct,
			m([]string{"low", "high"}, []string{"none", "low", "high"}, false, "")},
		{"direct maps minimal and ultra", m([]string{"low", "max"}, []string{"minimal", "ultra"}, false, ""), direct,
			m([]string{"low", "max"}, nil, false, "")},
		{"levels changed by hand", m([]string{"high"}, []string{"minimal", "high", "ultra"}, false, ""), codex,
			m([]string{"high"}, nil, false, "")},
		{"words outside every list", m([]string{"low"}, []string{"light", "low", "extreme"}, false, ""), codex,
			m([]string{"low"}, nil, false, "")},
		{"chosen levels undo none", m([]string{"low"}, nil, true, ""), claude, m([]string{"low"}, nil, false, "")},
		{"a chosen default undoes none", m(nil, []string{"minimal"}, true, "low"), codex, m(nil, nil, false, "low")},
		{"none keeps no levels", m(nil, []string{"minimal"}, true, ""), codex, m(nil, nil, true, "")},
	} {
		got := SettleSavedEfforts(tc.in, tc.vocab)
		if !slices.Equal(got.Efforts, tc.want.Efforts) || !slices.Equal(got.AllEfforts, tc.want.AllEfforts) ||
			got.NoEffort != tc.want.NoEffort || got.DefaultEffort != tc.want.DefaultEffort {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
