package models

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ValidateBackgroundGroupModel checks a model the persona_settings value explicitly names against the selected
// provider's advertised rows before an approval card is built. A nil/null/empty model raw message or a provider
// without an advertised list defers to the generic model validation and the launcher model check.
func ValidateBackgroundGroupModel(providers []ModelProvider, providerID string, modelRaw json.RawMessage) error {
	if !patchNamesNonEmpty(modelRaw) {
		return nil
	}
	model := decodeStringOrEmpty(modelRaw)
	provider, ok := findModelProvider(providers, providerID)
	if !ok || len(provider.Models) == 0 {
		return nil
	}
	_, listed := findProviderModelRow(provider.Models, model)
	if !listed {
		return fmt.Errorf("%q is not in %s's model list; valid models: %s", model, providerID, clipChoiceList(providerModelIDs(provider.Models)))
	}
	return nil
}

// ValidateBackgroundGroupEffort checks an explicitly named effort against the model the edit resolves to. It runs
// after resolution so a provider switch without a model is judged against the new provider's default, and an
// effort-only edit against the current effective model. The same check runs again while revalidating the approved
// card. A row that advertises no effort capability defers to ValidateModel.
func ValidateBackgroundGroupEffort(providers []ModelProvider, in ModelPatch, b, effective assistantwire.ModelBinding) error {
	if !patchNamesNonEmpty(in.Effort) {
		return nil
	}
	providerID := b.Provider
	if providerID == "" {
		providerID = effective.Provider
	}
	if providerID == "" {
		return nil
	}
	provider, ok := findModelProvider(providers, providerID)
	if !ok || len(provider.Models) == 0 {
		return nil
	}
	model := strings.TrimSpace(b.Model)
	if model == "" {
		model = strings.TrimSpace(effective.Model)
	}
	if model == "" {
		return nil
	}
	row, listed := findProviderModelRow(provider.Models, model)
	if !listed {
		return nil // the model is not advertised; the model-list check or generic validation owns that refusal
	}
	return validateRowEffort(row, provider, in)
}

func validateRowEffort(row proto.ProviderModel, provider ModelProvider, in ModelPatch) error {
	if !patchNamesNonEmpty(in.Effort) {
		return nil
	}
	effort := decodeStringOrEmpty(in.Effort)
	if row.NoEffort {
		return fmt.Errorf("model %q does not take a reasoning effort; omit effort or choose another model", row.ID)
	}
	allowed := slices.Clone(row.Efforts)
	if len(allowed) == 0 && len(row.AllEfforts) > 0 {
		allowed = proto.ProjectEfforts(row.AllEfforts, ProviderEffortVocab(provider.Kind, provider.Agent))
	}
	if len(allowed) == 0 {
		return nil // the row advertises no effort capability; backend validation stays authoritative
	}
	if !slices.Contains(allowed, effort) {
		return fmt.Errorf("%q is not a supported effort for model %q on %s; valid efforts: %s", effort, row.ID, provider.ID, strings.Join(allowed, ", "))
	}
	return nil
}

// patchNamesNonEmpty reports whether a sparse field is present and set to a non-null string (a null clears it).
func patchNamesNonEmpty(raw json.RawMessage) bool {
	if raw == nil || string(raw) == "null" {
		return false
	}
	var v string
	return json.Unmarshal(raw, &v) == nil && strings.TrimSpace(v) != ""
}

func decodeStringOrEmpty(raw json.RawMessage) string {
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

func findModelProvider(providers []ModelProvider, id string) (ModelProvider, bool) {
	for _, provider := range providers {
		if provider.ID == id {
			return provider, true
		}
	}
	return ModelProvider{}, false
}

// findProviderModelRow matches a model id the way the model picker does: exact, then the id without its 1M window
// suffix, case-insensitively. It does not strip routing prefixes such as codex/ because the advertised id is exact.
func findProviderModelRow(rows []proto.ProviderModel, model string) (proto.ProviderModel, bool) {
	trimmed := strings.TrimSpace(proto.TrimModelWindow(model))
	for _, row := range rows {
		if strings.EqualFold(row.ID, model) || strings.EqualFold(strings.TrimSpace(proto.TrimModelWindow(row.ID)), trimmed) {
			return row, true
		}
	}
	return proto.ProviderModel{}, false
}

func providerModelIDs(rows []proto.ProviderModel) []string {
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.ID != "" {
			ids = append(ids, row.ID)
		}
	}
	return ids
}

// clipChoiceList keeps a refusal readable when a gateway advertises hundreds of models.
func clipChoiceList(choices []string) string {
	const max = 24
	if len(choices) == 0 {
		return "(none advertised)"
	}
	if len(choices) <= max {
		return strings.Join(choices, ", ")
	}
	return strings.Join(choices[:max], ", ") + fmt.Sprintf(", … (%d total)", len(choices))
}
