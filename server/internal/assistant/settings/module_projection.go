package settings

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

type ModuleSnapshot interface {
	Kernel() *kernel.Kernel
	SwitchView(ModuleSwitch) assistantwire.ModuleSwitchView
	HotMatchesSwitch(ModuleSwitch) bool
	RestartRequired(ModuleSwitch) bool
}

type moduleSwitchHost interface {
	Store() platform.Store
	Lang(context.Context) i18n.Lang
	ModuleSnapshot(context.Context) ModuleSnapshot
	CurrentModuleSnapshot() ModuleSnapshot
}

func ManagerKey(key string) string {
	if key == "assistant.modules" {
		return db.ModulesSettingKey
	}
	return key
}

func (changes *ModuleChanges) Features(ctx context.Context, features []string) []string {
	var view assistantwire.ModuleSwitchView
	if changes.ProjectAliases(ctx, &view) == nil {
		for _, id := range view.Loaded {
			features = append(features, "module."+id)
		}
	}
	return features
}

func (changes *ModuleChanges) PrepareSwitch(ctx context.Context, host moduleSwitchHost, raw json.RawMessage) (*ModuleReplacement, string, error) {
	store, snapshot := host.Store(), host.ModuleSnapshot(ctx)
	catalog := snapshot.Kernel()
	proposal, err := changes.Prepare(ctx, store, catalog, raw)
	if err != nil {
		return nil, "", err
	}
	if proposal.Unchanged() && snapshot.HotMatchesSwitch(proposal.SavedSwitch()) {
		return nil, i18n.T(host.Lang(ctx), "assistant-settings_tool.modules_unchanged"), nil
	}
	if store == nil {
		return nil, "", errors.New("no database on this hub")
	}
	if catalog != nil {
		proposal.names = make(map[string]string)
		for _, info := range catalog.Manifests() {
			proposal.names[info.ID] = info.Title
		}
	}
	return &proposal, "", nil
}

func (changes *ModuleChanges) ApplySwitch(ctx context.Context, host moduleSwitchHost, proposal ModuleReplacement) (string, error) {
	if err := changes.Replace(ctx, host.Store(), proposal); err != nil {
		return "", err
	}
	return proposal.SavedText(host.Lang(ctx), host.CurrentModuleSnapshot().RestartRequired(proposal.SavedSwitch())), nil
}
