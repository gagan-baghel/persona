package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/models/fallback"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// IsAPILauncher reports whether launcher name is a Persona-managed metered API provider (Kind == "api")
// or a composite fallback provider reaching any metered API target.
func (c *Component) IsAPILauncher(ctx context.Context, name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	stored := c.StoredLaunchers(ctx)
	for _, l := range stored {
		if l.Name != name {
			continue
		}
		if l.Kind == "api" {
			return true
		}
		if l.Kind == proto.KindFallback {
			for _, t := range fallback.Expand(managedLaunchersOf(stored), name, "", "") {
				if strings.HasPrefix(t.Provider, "legacy.") {
					return true
				}
				if ln, ok := strings.CutPrefix(t.Provider, "launcher."); ok && slices.ContainsFunc(stored, func(s StoredLauncher) bool {
					return s.Name == ln && (s.Kind == "api" || (MessagesAPI(s.API) && s.LaunchBaseURL() != ""))
				}) {
					return true
				}
			}
		}
		return false
	}
	return false
}

// IsAPIProvider reports whether providerID refers to a metered API provider (legacy.* or Kind == "api").
func (c *Component) IsAPIProvider(ctx context.Context, providerID string) bool {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		return false
	}
	if strings.HasPrefix(providerID, "legacy.") {
		return true
	}
	if name, ok := strings.CutPrefix(providerID, "launcher."); ok {
		return c.IsAPILauncher(ctx, name)
	}
	for _, p := range c.ModelProviders(ctx) {
		if p.ID == providerID && p.Kind == "api" {
			return true
		}
	}
	return false
}

// LauncherAPIWarning evaluates BindingAPIWarning for a launcher name and optional model ID.
func (c *Component) LauncherAPIWarning(ctx context.Context, launcher, model string) string {
	launcher = strings.TrimSpace(launcher)
	if launcher == "" {
		return ""
	}
	return c.BindingAPIWarning(ctx, "api", assistantwire.ModelBinding{Provider: "launcher." + launcher, Model: model})
}

type managedProfilePurposeInput struct {
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	Effort         string `json:"effort"`
	PermissionMode string `json:"permission_mode"`
}

// DecodeManagedProfileJSON decodes a strict managed profile JSON object while rejecting forbidden credential fields.
func DecodeManagedProfileJSON(raw json.RawMessage, dst any) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return err
	}
	if top == nil {
		return errors.New("value must be a JSON object")
	}
	if err := CheckForbiddenProfilePayload(top); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// ParseManagedPurpose parses one purpose binding patch value for model_profiles.bindings.
func ParseManagedPurpose(raw json.RawMessage) (assistantwire.ModelBinding, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return assistantwire.ModelBinding{}, nil
	}
	var in managedProfilePurposeInput
	if err := DecodeManagedProfileJSON(raw, &in); err != nil {
		return assistantwire.ModelBinding{}, err
	}
	if strings.Contains(in.Provider, " ") || in.Model != "" && !proto.ValidModelID(in.Model) {
		return assistantwire.ModelBinding{}, errors.New("purpose provider or model is not a valid identifier")
	}
	return assistantwire.ModelBinding{Provider: in.Provider, Model: in.Model, Effort: in.Effort, PermissionMode: in.PermissionMode}, nil
}

// ParseManagedLauncher parses one launcher model patch object for model_profiles.bindings.
func ParseManagedLauncher(raw json.RawMessage) (LauncherModels, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return LauncherModels{}, err
	}
	if fields == nil {
		return LauncherModels{}, errors.New("a launcher patch must be an object of model fields")
	}
	if err := CheckForbiddenObjectKeys(fields); err != nil {
		return LauncherModels{}, err
	}
	var out LauncherModels
	known := LauncherModelFields(&out, nil)
	for name, rawValue := range fields {
		i := slices.IndexFunc(known, func(f LauncherField) bool { return f.Name == name })
		if i < 0 {
			return LauncherModels{}, fmt.Errorf("unknown launcher model field %q", name)
		}
		if bytes.Equal(bytes.TrimSpace(rawValue), []byte("null")) {
			*known[i].Set = ProfileValue("")
			continue
		}
		var value string
		if err := json.Unmarshal(rawValue, &value); err != nil {
			return LauncherModels{}, fmt.Errorf("launcher field %s must be a string or null: %w", name, err)
		}
		if name != "effort" && value != "" && !proto.ValidModelID(value) {
			return LauncherModels{}, fmt.Errorf("launcher field %s has an invalid model identifier", name)
		}
		*known[i].Set = ProfileValue(value)
	}
	return out, nil
}

// ModelProfileCardChange formats one changed field of a model profile for approval cards and audit summaries.
func ModelProfileCardChange(l i18n.Lang, id, field string, before, after ModelProfile) string {
	beforeText, afterText := ModelProfileCardValues(l, field, before, after)
	return i18n.T(l, "assistant-settings_tool.change_model_binding", i18n.Args{"profile": id, "field": field, "before": beforeText, "after": afterText})
}

// ModelProfileCardValues represents absent and launcher-default values consistently in both approval layouts.
func ModelProfileCardValues(l i18n.Lang, field string, before, after ModelProfile) (string, string) {
	beforeText, afterText := "(unknown)", "(unknown)"
	switch {
	case strings.HasPrefix(field, "purposes."):
		purpose := strings.TrimPrefix(field, "purposes.")
		beforeText, afterText = bindingCardText(l, before.Purposes, purpose), bindingCardText(l, after.Purposes, purpose)
	case strings.HasPrefix(field, "launchers."):
		remainder := strings.TrimPrefix(field, "launchers.")
		dot := strings.LastIndex(remainder, ".")
		if dot > 0 {
			name, nameField := remainder[:dot], remainder[dot+1:]
			beforeText = launcherCardText(l, before.Launchers, name, nameField)
			afterText = launcherCardText(l, after.Launchers, name, nameField)
		}
	case strings.HasPrefix(field, "tiers."):
		name := strings.TrimPrefix(field, "tiers.")
		a, aok := before.Tiers[name]
		b, bok := after.Tiers[name]
		beforeText, afterText = settings.TierCardText(l, mapTierPtr(a, aok)), settings.TierCardText(l, mapTierPtr(b, bok))
	case field == "name":
		beforeText, afterText = before.Name, after.Name
	case field == "description":
		beforeText, afterText = before.Description, after.Description
	}
	return beforeText, afterText
}

func mapTierPtr(t ModelTier, ok bool) *ModelTier {
	if !ok {
		return nil
	}
	return &t
}

func bindingCardText(l i18n.Lang, bindings map[string]assistantwire.ModelBinding, id string) string {
	b, ok := bindings[id]
	if !ok {
		return i18n.T(l, "assistant-settings_tool.none")
	}
	if b == (assistantwire.ModelBinding{}) {
		return i18n.T(l, "assistant-settings_tool.model_binding_default")
	}
	raw, _ := json.Marshal(b)
	return string(raw)
}

func launcherCardText(l i18n.Lang, launchers map[string]LauncherModels, name, field string) string {
	m, ok := launchers[name]
	if !ok {
		return i18n.T(l, "assistant-settings_tool.none")
	}
	for _, f := range LauncherModelFields(&m, nil) {
		if f.Name != field {
			continue
		}
		if *f.Set == nil {
			return i18n.T(l, "assistant-settings_tool.none")
		}
		if **f.Set == "" {
			return i18n.T(l, "assistant-settings_tool.model_launcher_default")
		}
		return **f.Set
	}
	return i18n.T(l, "assistant-settings_tool.none")
}

// ModelGroupProviderValue validates a persona_settings model_config.<group> provider ID string.
func ModelGroupProviderValue(v json.RawMessage) (string, error) {
	var provider string
	if len(v) == 0 || json.Unmarshal(v, &provider) != nil || strings.TrimSpace(provider) != provider || provider == "" || len(provider) > 512 || strings.ContainsAny(provider, "\r\n\x00") {
		return "", errors.New("value must be one provider ID string from get's purpose.provider_ids")
	}
	return provider, nil
}

// ModelGroupSetting is the purpose and its compatible providers as shown by persona_settings.
func (c *Component) ModelGroupSetting(ctx context.Context, id string) (string, error) {
	providers := c.ModelProviders(ctx)
	p, err := c.ModelPurpose(ctx, id, providers)
	if err != nil {
		return "", err
	}
	compatible := make([]ModelProvider, 0, len(p.ProviderIDs))
	for _, provider := range providers {
		if slices.Contains(p.ProviderIDs, provider.ID) {
			compatible = append(compatible, provider)
		}
	}
	p = p.Localized(c.RequestCtxLang(ctx))
	raw, err := json.Marshal(map[string]any{"key": ModelKey(id), "purpose": p, "providers": compatible})
	return string(raw), err
}

// ModelGroupProviderChoice validates that provider id is configured and compatible with purpose p.
func ModelGroupProviderChoice(p ModelPurpose, providers []ModelProvider, id string) (ModelProvider, error) {
	for _, provider := range providers {
		if provider.ID == id && slices.Contains(p.ProviderIDs, id) {
			return provider, nil
		}
	}
	choices := strings.Join(p.ProviderIDs, ", ")
	if choices == "" {
		choices = "(none configured)"
	}
	return ModelProvider{}, fmt.Errorf("%q is not a valid provider for %s; valid configured providers: %s", id, ModelKey(p.ID), choices)
}

// ModelGroupCardBinding renders a model group binding line for approval cards.
func ModelGroupCardBinding(l i18n.Lang, b assistantwire.ModelBinding) string {
	provider, model := b.Provider, b.Model
	if provider == "" {
		provider = i18n.T(l, "assistant-settings_tool.none")
	}
	if model == "" {
		model = i18n.T(l, "assistant-settings_tool.none")
	}
	text := provider + " · " + model
	if b.Effort != "" {
		text += " · effort=" + b.Effort
	}
	return text
}

// ModelGroupCardText formats the approval summary for changing or clearing a model group override.
func ModelGroupCardText(l i18n.Lang, purposeID string, beforeB, afterB assistantwire.ModelBinding, inheritedBefore, inheritedAfter bool, apiWarning string) string {
	describe := func(b assistantwire.ModelBinding, inherited bool) string {
		binding := ModelGroupCardBinding(l, b)
		if inherited {
			return binding + " (" + i18n.T(l, "assistant-settings_tool.model_group_inherited") + ")"
		}
		return binding + " (" + i18n.T(l, "assistant-settings_tool.model_group_explicit") + ")"
	}
	args := i18n.Args{
		"purpose": PurposeName(l, purposeID) + " (" + ModelKey(purposeID) + ")",
		"before":  describe(beforeB, inheritedBefore),
		"after":   describe(afterB, inheritedAfter),
	}
	var text string
	if inheritedAfter {
		text = i18n.T(l, "assistant-settings_tool.restore_model_group_default", args)
	} else {
		text = i18n.T(l, "assistant-settings_tool.change_model_group_provider", args)
	}
	if apiWarning != "" {
		text += "\n\n" + i18n.T(l, "assistant-models.claude_api_warning")
	}
	return text
}
