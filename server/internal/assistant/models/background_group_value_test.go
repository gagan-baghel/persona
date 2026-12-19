package models

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func bgTestProviders() []ModelProvider {
	return []ModelProvider{
		{
			ID:   "launcher.magpie",
			Kind: "api",
			Models: []proto.ProviderModel{
				{ID: "codex/gpt-6.1-terra", Efforts: []string{"low", "medium", "high", "xhigh", "max"}},
				{ID: "codex/gpt-6-luna", Efforts: []string{"low", "medium", "high"}},
				{ID: "relay/no-effort-model", NoEffort: true},
			},
		},
		{ID: "launcher.no-list", Kind: "launcher", Agent: "codex"},
	}
}

func bgPatch(raw string) ModelPatch {
	var p ModelPatch
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		panic(err)
	}
	return p
}

func TestValidateBackgroundGroupModel(t *testing.T) {
	providers := bgTestProviders()
	modelRaw := func(s string) json.RawMessage { b, _ := json.Marshal(s); return b }
	if err := ValidateBackgroundGroupModel(providers, "launcher.magpie", modelRaw("codex/gpt-6.1-terra")); err != nil {
		t.Fatalf("listed model rejected: %v", err)
	}
	// A 1M-window suffix and case differences match the picker's row matching.
	if err := ValidateBackgroundGroupModel(providers, "launcher.magpie", modelRaw("CODEX/gpt-6.1-terra[1m]")); err != nil {
		t.Fatalf("window/case model rejected: %v", err)
	}
	err := ValidateBackgroundGroupModel(providers, "launcher.magpie", modelRaw("codex/gpt-9-unknown"))
	if err == nil || !strings.Contains(err.Error(), "codex/gpt-6.1-terra") {
		t.Fatalf("unknown model refusal should list choices, got %v", err)
	}
	// No advertised list or unknown provider defers to the generic validation.
	if err := ValidateBackgroundGroupModel(providers, "launcher.no-list", modelRaw("any-model")); err != nil {
		t.Fatalf("empty list must defer, got %v", err)
	}
	if err := ValidateBackgroundGroupModel(providers, "launcher.missing", modelRaw("m")); err != nil {
		t.Fatalf("unknown provider must defer, got %v", err)
	}
	// A null or absent model is not a named choice and passes.
	if err := ValidateBackgroundGroupModel(providers, "launcher.magpie", json.RawMessage("null")); err != nil {
		t.Fatalf("null model rejected: %v", err)
	}
	if err := ValidateBackgroundGroupModel(providers, "launcher.magpie", nil); err != nil {
		t.Fatalf("nil model rejected: %v", err)
	}
}

func TestValidateBackgroundGroupEffort(t *testing.T) {
	providers := bgTestProviders()

	// Explicit model + effort: the binding already carries the new model.
	in := bgPatch(`{"model":"codex/gpt-6.1-terra","effort":"low"}`)
	b := assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "codex/gpt-6.1-terra", Effort: "low"}
	if err := ValidateBackgroundGroupEffort(providers, in, b, b); err != nil {
		t.Fatalf("listed effort rejected: %v", err)
	}

	// Effort-only edit judges against the effective model when the override stores no model id.
	effortOnly := bgPatch(`{"effort":"high"}`)
	bEffort := assistantwire.ModelBinding{Provider: "launcher.magpie", Effort: "high"}
	effective := assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "codex/gpt-6-luna"}
	if err := ValidateBackgroundGroupEffort(providers, effortOnly, bEffort, effective); err != nil {
		t.Fatalf("effort-only edit on effective model rejected: %v", err)
	}

	// A provider switch without a model judges effort against the resolved default supplied as effective.
	switchEffort := bgPatch(`{"provider":"launcher.magpie","effort":"low"}`)
	bSwitch := assistantwire.ModelBinding{Provider: "launcher.magpie", Effort: "low"}
	effectiveDefault := assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "codex/gpt-6.1-terra"}
	if err := ValidateBackgroundGroupEffort(providers, switchEffort, bSwitch, effectiveDefault); err != nil {
		t.Fatalf("effort on provider default rejected: %v", err)
	}

	for _, tc := range []struct {
		name      string
		patch     string
		binding   assistantwire.ModelBinding
		effective assistantwire.ModelBinding
		contains  string
	}{
		{
			name:      "effort outside the model list",
			patch:     `{"model":"codex/gpt-6-luna","effort":"xhigh"}`,
			binding:   assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "codex/gpt-6-luna", Effort: "xhigh"},
			effective: assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "codex/gpt-6-luna"},
			contains:  "valid efforts: low, medium, high",
		},
		{
			name:      "effort on a no-effort model",
			patch:     `{"model":"relay/no-effort-model","effort":"low"}`,
			binding:   assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "relay/no-effort-model", Effort: "low"},
			effective: assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "relay/no-effort-model"},
			contains:  "does not take a reasoning effort",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateBackgroundGroupEffort(providers, bgPatch(tc.patch), tc.binding, tc.effective)
			if err == nil {
				t.Fatalf("invalid effort accepted: %s", tc.patch)
			}
			if !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.contains)
			}
		})
	}

	// Clearing effort (null) is not a named choice and passes.
	cleared := bgPatch(`{"effort":null}`)
	bClear := assistantwire.ModelBinding{Provider: "launcher.magpie", Model: "codex/gpt-6.1-terra"}
	if err := ValidateBackgroundGroupEffort(providers, cleared, bClear, bClear); err != nil {
		t.Fatalf("null effort rejected: %v", err)
	}
}
