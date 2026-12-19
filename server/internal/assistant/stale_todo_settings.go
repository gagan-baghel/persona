package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/i18n"
)

// staleTodoSettingSpec keeps the four persona_settings keys on the same validation and atomic-ladder path as PUT.
type staleTodoSettingSpec struct {
	key    string
	number bool
	get    func(Settings) string
	set    func(*Settings, int, bool)
}

var staleTodoSettingSpecs = []staleTodoSettingSpec{
	{key: "assistant.stale_todo_enabled", get: func(v Settings) string { return fmt.Sprint(staleTodoEnabled(v)) },
		set: func(v *Settings, n int, on bool) { v.StaleTodoEnabled = &on }},
	{key: "assistant.stale_todo_after_minutes", number: true, get: func(v Settings) string { return fmt.Sprint(int(staleTodoThresholdsOf(v).Supervisor.Minutes())) },
		set: func(v *Settings, n int, on bool) { v.StaleTodoAfterMinutes = &n }},
	{key: "assistant.stale_todo_brief_after_minutes", number: true, get: func(v Settings) string { return fmt.Sprint(int(staleTodoThresholdsOf(v).Brief.Minutes())) },
		set: func(v *Settings, n int, on bool) { v.StaleTodoBriefAfterMinutes = &n }},
	{key: "assistant.stale_todo_owner_after_minutes", number: true, get: func(v Settings) string { return fmt.Sprint(int(staleTodoThresholdsOf(v).Owner.Minutes())) },
		set: func(v *Settings, n int, on bool) { v.StaleTodoOwnerAfterMinutes = &n }},
}

func (s *Service) staleTodoOwnSettings() []ownSetting {
	out := make([]ownSetting, 0, len(staleTodoSettingSpecs))
	for _, spec := range staleTodoSettingSpecs {
		spec := spec
		out = append(out, ownSetting{Setting: settings.ManagerEntry(spec.key, []string{"get", "set"}),
			get: func(ctx context.Context) (string, error) { return spec.get(s.settings(ctx)), nil },
			set: func(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
				return s.setStaleTodoSetting(ctx, spec, raw)
			}})
	}
	return out
}

func (s *Service) setStaleTodoSetting(ctx context.Context, spec staleTodoSettingSpec, raw json.RawMessage) (*ownChange, error) {
	var number int
	on := true
	if spec.number {
		var input *int
		if err := json.Unmarshal(raw, &input); err != nil || input == nil || !validStaleTodoAfterMinutes(*input) {
			return nil, errors.New("stale todo thresholds must be integers from 1 to 10080 minutes")
		}
		number = *input
	} else {
		var input *bool
		if err := json.Unmarshal(raw, &input); err != nil || input == nil {
			return nil, errors.New("stale_todo_enabled must be true or false")
		}
		on = *input
	}
	before := spec.get(s.settings(ctx))
	after := fmt.Sprint(number)
	if !spec.number {
		after = fmt.Sprint(on)
	}
	if before == after {
		return &ownChange{summary: i18n.T(s.lang(ctx), "assistant-settings_tool.stale_todo_unchanged", i18n.Args{"key": spec.key, "value": after})}, nil
	}
	if s.store() == nil {
		return nil, errors.New("no database on this hub")
	}
	return &ownChange{cardText: func(l i18n.Lang) string {
		return i18n.T(l, "assistant-settings_tool.change_stale_todo", i18n.Args{"key": spec.key, "before": before, "after": after})
	}, apply: func(ctx context.Context) (string, error) {
		if _, err := s.updateSettings(ctx, func(v *Settings) error {
			spec.set(v, number, on)
			if spec.number && !validStaleTodoLadder(rawStaleTodoThresholds(*v)) {
				return errors.New("stale todo thresholds must be ordered: supervisor <= briefing <= owner escalation")
			}
			return nil
		}); err != nil {
			return "", err
		}
		s.settingsChanged(ctx)
		return i18n.T(s.lang(ctx), "assistant-settings_tool.stale_todo_saved", i18n.Args{"key": spec.key, "value": after}), nil
	}}, nil
}
