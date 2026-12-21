package setuproutes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/onboarding"
	"github.com/nwverse/persona/server/internal/assistant/onboardpreset"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// settingStore adapts the assistant's settings store to both preset writes and durable onboarding state. The four
// preset values live in the assistant profile; the feature switches and onboarding records are standalone keys.
type settingStore struct {
	host    Host
	changed func(context.Context)
}

var _ onboardpreset.Store = (*settingStore)(nil)
var _ onboarding.Store = (*settingStore)(nil)

func (s *settingStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	store := s.host.Store()
	if store == nil {
		return false, nil
	}
	return store.Setting(ctx, key, out)
}

func (s *settingStore) UpdateSetting(ctx context.Context, key string, edit func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	store := s.host.Store()
	if store == nil {
		return nil, errStoreUnavailable
	}
	updater, ok := store.(interface {
		UpdateSetting(context.Context, string, func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error)
	})
	if !ok {
		return nil, fmt.Errorf("%w: atomic updates unsupported", errStoreUnavailable)
	}
	return updater.UpdateSetting(ctx, key, edit)
}

func (s *settingStore) Get(ctx context.Context, key string) (assistantwire.OnboardPresetValue, bool, error) {
	store := s.host.Store()
	if store == nil {
		return assistantwire.OnboardPresetValue{}, false, errStoreUnavailable
	}
	if key == assistantwire.OnboardPresetsFeatureKey {
		var enabled bool
		found, err := store.Setting(ctx, key, &enabled)
		return assistantwire.OnboardPresetBoolean(enabled), found, err
	}
	field, ok := presetProfileField(key)
	if !ok {
		return assistantwire.OnboardPresetValue{}, false, fmt.Errorf("unknown onboard preset key %q", key)
	}
	var profile map[string]json.RawMessage
	found, err := store.Setting(ctx, settings.ProfileKey, &profile)
	if err != nil || !found {
		return assistantwire.OnboardPresetValue{}, false, err
	}
	raw, found := profile[field]
	if !found || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return assistantwire.OnboardPresetValue{}, false, nil
	}
	switch assistantwire.OnboardPresetKey(key) {
	case assistantwire.OnboardPresetKeyAutopullIdle:
		var value bool
		if err := json.Unmarshal(raw, &value); err != nil {
			return assistantwire.OnboardPresetValue{}, true, fmt.Errorf("decode %s: %w", key, err)
		}
		return assistantwire.OnboardPresetBoolean(value), true, nil
	default:
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return assistantwire.OnboardPresetValue{}, true, fmt.Errorf("decode %s: %w", key, err)
		}
		return assistantwire.OnboardPresetText(value), true, nil
	}
}

func (s *settingStore) Put(ctx context.Context, changes []assistantwire.OnboardPresetSetting) error {
	if len(changes) == 0 {
		return nil
	}
	store := s.host.Store()
	if store == nil {
		return errStoreUnavailable
	}
	var profile map[string]json.RawMessage
	edit, _, err := settings.ReadForEdit(ctx, store, &profile)
	if err != nil {
		return err
	}
	if profile == nil {
		profile = map[string]json.RawMessage{}
	}
	for _, change := range changes {
		field, ok := presetProfileField(string(change.Key))
		if !ok {
			return fmt.Errorf("unknown onboard preset key %q", change.Key)
		}
		var value any = change.Value.Text
		if change.Value.Kind == assistantwire.OnboardPresetValueBoolean {
			value = change.Value.Boolean
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		profile[field] = raw
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	if err := edit.Put(ctx, map[string]any{settings.ProfileKey: json.RawMessage(raw)}); err != nil {
		return err
	}
	if s.changed != nil {
		s.changed(ctx)
	}
	return nil
}

func presetProfileField(key string) (string, bool) {
	switch assistantwire.OnboardPresetKey(key) {
	case assistantwire.OnboardPresetKeyReadOnlyMode,
		assistantwire.OnboardPresetKeyWorkspacePreference,
		assistantwire.OnboardPresetKeySupervisionMode,
		assistantwire.OnboardPresetKeyAutopullIdle:
		return strings.TrimPrefix(key, "assistant."), true
	default:
		return "", false
	}
}
