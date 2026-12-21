package onboardpreset

import (
	"context"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Store reads typed settings and commits one explicit preset batch. A missing
// feature flag is false. Put must leave every key outside its batch unchanged.
type Store interface {
	Get(context.Context, string) (assistantwire.OnboardPresetValue, bool, error)
	Put(context.Context, []assistantwire.OnboardPresetSetting) error
}

// Preview returns exactly the keys and values Apply would write. It never calls
// Put and never enables a module.
func Preview(ctx context.Context, store Store, request assistantwire.OnboardPresetRequest) (assistantwire.OnboardPresetPreview, error) {
	if err := available(ctx, store); err != nil {
		return assistantwire.OnboardPresetPreview{}, err
	}
	preset, err := resolve(request)
	if err != nil {
		return assistantwire.OnboardPresetPreview{}, err
	}
	changes := make([]assistantwire.OnboardPresetDiff, 0, len(preset.Settings))
	for _, setting := range preset.Settings {
		before, found, err := store.Get(ctx, string(setting.Key))
		if err != nil {
			return assistantwire.OnboardPresetPreview{}, fmt.Errorf("read onboard preset key %q: %w", setting.Key, err)
		}
		if found && !before.Valid() {
			return assistantwire.OnboardPresetPreview{}, fmt.Errorf("%w: stored key %q has an unknown value", ErrUnavailable, setting.Key)
		}
		if found && before == setting.Value {
			continue
		}
		change := assistantwire.OnboardPresetDiff{Key: setting.Key, After: setting.Value}
		if found {
			copy := before
			change.Before = &copy
		}
		changes = append(changes, change)
	}
	return assistantwire.OnboardPresetPreview{Preset: preset, Changes: changes}, nil
}

// Apply recomputes the preview and commits only its changed whitelisted keys.
// No change means no Put call. Existing unrelated profile values are untouched.
func Apply(ctx context.Context, store Store, request assistantwire.OnboardPresetRequest) (assistantwire.OnboardPresetApplyResponse, error) {
	preview, err := Preview(ctx, store, request)
	if err != nil {
		return assistantwire.OnboardPresetApplyResponse{}, err
	}
	response := assistantwire.OnboardPresetApplyResponse{Preview: preview}
	if len(preview.Changes) == 0 {
		return response, nil
	}
	settings := make([]assistantwire.OnboardPresetSetting, 0, len(preview.Changes))
	for _, change := range preview.Changes {
		settings = append(settings, assistantwire.OnboardPresetSetting{Key: change.Key, Value: change.After})
	}
	if err := store.Put(ctx, settings); err != nil {
		return assistantwire.OnboardPresetApplyResponse{}, fmt.Errorf("write onboard preset: %w", err)
	}
	response.Applied = true
	return response, nil
}

func available(ctx context.Context, store Store) error {
	if store == nil {
		return ErrUnavailable
	}
	value, found, err := store.Get(ctx, assistantwire.OnboardPresetsFeatureKey)
	if err != nil {
		return fmt.Errorf("%w: read feature flag: %v", ErrUnavailable, err)
	}
	if !found || !value.Valid() || value.Kind != assistantwire.OnboardPresetValueBoolean || !value.Boolean {
		return ErrUnavailable
	}
	return nil
}
