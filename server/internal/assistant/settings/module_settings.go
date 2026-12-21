package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
)

const (
	BriefingWaitsKey = "assistant.briefing_waits"
	WeeklyReviewKey  = "assistant.weekly_review"
)

// ModuleSettingKeys are the profile-backed module settings bound by the assistant root. Keeping the list here lets
// the root bind them in one loop instead of repeating five literals in its settings slice.
var ModuleSettingKeys = []string{BriefingWaitsKey, WeeklyReviewKey, modapi.OwnerWordsProgressAwayKey, modapi.OwnerWordsTriageEnabledKey, modapi.OwnerWordsTriageEveryKey}

var profileSettings = map[string]struct{ card, applied string }{
	BriefingWaitsKey:                  {"change_briefing_waits", BriefingWaitsKey + " updated; the next briefing's deterministic wait lists use it."},
	modapi.OwnerWordsProgressAwayKey:  {"change_progress_away", modapi.OwnerWordsProgressAwayKey + " updated."},
	modapi.OwnerWordsTriageEnabledKey: {"change_owner_words_triage", modapi.OwnerWordsTriageEnabledKey + " updated."},
	modapi.OwnerWordsTriageEveryKey:   {"change_owner_words_triage_every", modapi.OwnerWordsTriageEveryKey + " updated; the triage's next check uses it."},
}

type moduleValueHost interface {
	BriefingSetting(context.Context) (modapi.Setting, bool)
	Store() platform.Store
	Hello(context.Context) assistantwire.Hello
	ReversibleSettingsEnabled(context.Context) bool
	ReadModuleValue(context.Context, string) json.RawMessage
	UpdateModuleValue(context.Context, string, func(*ModuleValue) error) error
}

func (values ModuleValues) setting(ctx context.Context, key string) (modapi.Setting, bool) {
	if key == BriefingWaitsKey {
		return values.host.BriefingSetting(ctx)
	}
	return values.modules.Setting(key)
}

type weeklySettings interface {
	Enabled(context.Context) bool
	Setting(context.Context) (assistantwire.WeeklyReviewSettings, error)
	PrepareChange(context.Context, json.RawMessage) (*ModuleValueChange, string, error)
}

type ModuleValues struct {
	modules *kernel.Kernel
	weekly  weeklySettings
	host    moduleValueHost
}

func NewModuleValues(modules *kernel.Kernel, weekly weeklySettings, host moduleValueHost) ModuleValues {
	return ModuleValues{modules: modules, weekly: weekly, host: host}
}

func UnavailableModuleSetting(key string) error {
	return errors.New(key + " is not available: its module is off")
}

func MissingModuleSetting(key string) error {
	if _, known := profileSettings[key]; known || key == WeeklyReviewKey {
		return UnavailableModuleSetting(key)
	}
	return nil
}

func (values ModuleValues) Hidden(ctx context.Context, key string) bool {
	if key == WeeklyReviewKey {
		return !values.weekly.Enabled(ctx)
	}
	if _, known := profileSettings[key]; !known {
		return false
	}
	_, loaded := values.setting(ctx, key)
	return !loaded
}

func (values ModuleValues) Get(ctx context.Context, key string) (string, error) {
	if key == WeeklyReviewKey {
		value, err := values.weekly.Setting(ctx)
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(value)
		return string(raw), err
	}
	setting, ok := values.setting(ctx, key)
	if !ok {
		return "", UnavailableModuleSetting(key)
	}
	return string(setting.Value(values.host.ReadModuleValue(ctx, key))), nil
}

type ModuleValueChange struct {
	key, applied     string
	before, after    json.RawMessage
	oldView, newView json.RawMessage
	next             json.RawMessage
	cardText         func(i18n.Lang) string
	profile          moduleValueHost
	saveInstallation func(context.Context) (string, error)
}

func WeeklyChange(previous, next assistantwire.WeeklyReviewSettings, card func(i18n.Lang) string, apply func(context.Context) (string, error)) (*ModuleValueChange, string, error) {
	before, _ := json.Marshal(previous)
	if previous == next {
		return nil, string(before), nil
	}
	after, _ := json.Marshal(next)
	return &ModuleValueChange{key: WeeklyReviewKey, before: before, after: after, oldView: before, newView: after,
		cardText: card, saveInstallation: apply}, "", nil
}

func (values ModuleValues) Prepare(ctx context.Context, key string, raw json.RawMessage) (*ModuleValueChange, string, error) {
	if key == WeeklyReviewKey {
		return values.weekly.PrepareChange(ctx, raw)
	}
	setting, ok := values.setting(ctx, key)
	if !ok {
		return nil, "", UnavailableModuleSetting(key)
	}
	next, err := setting.Check(raw)
	if err != nil {
		return nil, "", err
	}
	stored := values.host.ReadModuleValue(ctx, key)
	before, _ := json.Marshal(stored)
	after, _ := json.Marshal(next)
	oldView, newView := setting.Value(stored), setting.Value(next)
	policy := values.host.Hello(ctx).Assistant
	automatic := ReversibleSettingAutoApproved(key) && values.host.ReversibleSettingsEnabled(ctx) ||
		policy.InternalFleetAutonomy && InternalFleetAutoApproved(key)
	if automatic && bytes.Equal(before, after) || !automatic && bytes.Equal(oldView, newView) {
		return nil, key + " is unchanged", nil
	}
	if values.host.Store() == nil {
		return nil, "", errors.New("no database on this hub")
	}
	entry := profileSettings[key]
	return &ModuleValueChange{profile: values.host, key: key, before: before, after: after, oldView: oldView, newView: newView, next: next,
		applied: entry.applied, cardText: func(lang i18n.Lang) string {
			return ModuleChangeText(lang, entry.card, setting, oldView, newView)
		}}, "", nil
}

func (change *ModuleValueChange) ChecksRevision() bool { return change.saveInstallation != nil }

func (change *ModuleValueChange) Apply(ctx context.Context) (string, error) {
	if change.ChecksRevision() {
		return change.saveInstallation(ctx)
	}
	if err := change.profile.UpdateModuleValue(ctx, change.key, change.Assign); err != nil {
		return "", err
	}
	return change.applied, nil
}

func (change *ModuleValueChange) Assign(field *ModuleValue) error {
	if field == nil {
		return errors.New(change.key + " has no place in the assistant's settings")
	}
	return field.UnmarshalJSON(change.next)
}

func (change *ModuleValueChange) Images() (json.RawMessage, json.RawMessage) {
	return change.before, change.after
}

func (change *ModuleValueChange) Preview() (string, string) {
	return RedactJSONForPreview(change.oldView), RedactJSONForPreview(change.newView)
}

func (change *ModuleValueChange) CardText(lang i18n.Lang) string { return change.cardText(lang) }
func (change *ModuleValueChange) AppliedText() string            { return change.applied }
