package assistant

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/i18n"
)

const idleAutoRotateKey = "idle_auto_rotate"

type idleRotationPolicy struct {
	enabled              bool
	minutes, turns, days int
}

type idleRotationLimit struct {
	key, title, about string
	defaultValue, max int
	field             func(*Settings) **int
}

var idleRotationMinutes = idleRotationLimit{
	key: "idle_auto_rotate_minutes", title: "Idle minutes before rotation",
	about:        "How many minutes the main chat must be inactive before automatic rotation",
	defaultValue: 240, max: 10080, field: func(v *Settings) **int { return &v.IdleAutoRotateMinutes },
}

var idleRotationTurns = idleRotationLimit{
	key: "idle_auto_rotate_turns", title: "Turns before rotation",
	about:        "How many of the user's indexed inputs make the main chat eligible for rotation once idle",
	defaultValue: 100, max: 10000, field: func(v *Settings) **int { return &v.IdleAutoRotateTurns },
}

var idleRotationDays = idleRotationLimit{
	key: "idle_auto_rotate_days", title: "Chat age before rotation",
	about:        "How many days since the main chat started make it eligible for rotation once idle",
	defaultValue: 7, max: 365, field: func(v *Settings) **int { return &v.IdleAutoRotateDays },
}

var idleRotationLimits = [...]idleRotationLimit{idleRotationMinutes, idleRotationTurns, idleRotationDays}

func (limit idleRotationLimit) valid(value int) bool { return value >= 1 && value <= limit.max }

func (limit idleRotationLimit) read(v Settings) int {
	if p := *limit.field(&v); p != nil && limit.valid(*p) {
		return *p
	}
	return limit.defaultValue
}

func (limit idleRotationLimit) invalid() error {
	return i18n.Err("assistant-profile.bad_idle_auto_rotate_limit", i18n.Args{"key": limit.key, "max": limit.max})
}

func idleAutoRotateOf(v Settings) idleRotationPolicy {
	return idleRotationPolicy{
		enabled: v.IdleAutoRotate != nil && *v.IdleAutoRotate,
		minutes: idleRotationMinutes.read(v), turns: idleRotationTurns.read(v), days: idleRotationDays.read(v),
	}
}

func validateIdleAutoRotate(in Settings) error {
	for _, limit := range idleRotationLimits {
		if p := *limit.field(&in); p != nil && !limit.valid(*p) {
			return limit.invalid()
		}
	}
	return nil
}

func applyIdleAutoRotate(v *Settings, in Settings) {
	if in.IdleAutoRotate != nil {
		v.IdleAutoRotate = in.IdleAutoRotate
	}
	for _, limit := range idleRotationLimits {
		if p := *limit.field(&in); p != nil {
			*limit.field(v) = p
		}
	}
}

func idleRotationTitle(l i18n.Lang, key string) string {
	return i18n.T(l, "assistant-settings_tool.title_"+key)
}

func idleRotationChangeText(l i18n.Lang, key string, before, after any) string {
	return i18n.T(l, "assistant-settings_tool.change_idle_auto_rotate", i18n.Args{
		"title": idleRotationTitle(l, key), "before": before, "after": after,
	})
}

func (s *Service) idleAutoRotateSettings(actions []string) []ownSetting {
	enabled := func(ctx context.Context) bool { return idleAutoRotateOf(s.settings(ctx)).enabled }
	settings := []ownSetting{{
		Setting: Setting{Key: "assistant." + idleAutoRotateKey, Title: "Auto-rotate main chat", Actions: actions,
			About: "Off by default. When idle and past either the turn or age limit, archive the main chat and carry its summary and recent text to the next one. Turning it off stops future rotation and keeps existing archives.",
			Value: "true or false"},
		get:       func(ctx context.Context) (string, error) { return fmt.Sprint(enabled(ctx)), nil },
		cardTitle: func(l i18n.Lang) string { return idleRotationTitle(l, idleAutoRotateKey) },
		set: func(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
			var value *bool
			if err := json.Unmarshal(raw, &value); err != nil || value == nil {
				return nil, i18n.Err("assistant-settings_tool.bad_idle_auto_rotate")
			}
			return s.setBoolSetting(ctx, raw, enabled, i18n.T(s.lang(ctx), "assistant-settings_tool.idle_auto_rotate_unchanged"),
				func(l i18n.Lang, before, after string) string {
					return idleRotationChangeText(l, idleAutoRotateKey, before, after)
				},
				func(v *Settings) **bool { return &v.IdleAutoRotate }, i18n.T(s.lang(ctx), "assistant-settings_tool.idle_auto_rotate_switch_saved"))
		},
	}}
	for _, limit := range idleRotationLimits {
		settings = append(settings, ownSetting{
			Setting: Setting{Key: "assistant." + limit.key, Title: limit.title, Actions: actions,
				About: limit.about, Value: fmt.Sprintf("integer 1–%d, default %d", limit.max, limit.defaultValue)},
			get:       func(ctx context.Context) (string, error) { return fmt.Sprint(limit.read(s.settings(ctx))), nil },
			cardTitle: func(l i18n.Lang) string { return idleRotationTitle(l, limit.key) },
			set: func(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
				return s.setIdleRotationLimit(ctx, limit, raw)
			},
		})
	}
	return settings
}

func (s *Service) setIdleRotationLimit(ctx context.Context, limit idleRotationLimit, raw json.RawMessage) (*ownChange, error) {
	var value int
	if err := json.Unmarshal(raw, &value); err != nil || !limit.valid(value) {
		return nil, limit.invalid()
	}
	before := limit.read(s.settings(ctx))
	if value == before {
		return &ownChange{summary: i18n.T(s.lang(ctx), "assistant-settings_tool.idle_auto_rotate_unchanged")}, nil
	}
	savedMsg := i18n.T(s.lang(ctx), "assistant-settings_tool.idle_auto_rotate_saved")
	return &ownChange{
		cardText: func(l i18n.Lang) string { return idleRotationChangeText(l, limit.key, before, value) },
		apply: func(ctx context.Context) (string, error) {
			if _, err := s.updateSettings(ctx, func(v *Settings) error { *limit.field(v) = &value; return nil }); err != nil {
				return "", err
			}
			s.settingsChanged(ctx)
			return savedMsg, nil
		},
		reversible: s.settingsReversible(ctx, before, value, func(v Settings) any { return *limit.field(&v) },
			func(v *Settings) error { *limit.field(v) = &value; return nil }, savedMsg, nil),
	}, nil
}
