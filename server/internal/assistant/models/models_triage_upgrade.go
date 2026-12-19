package models

import (
	"context"
	"reflect"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const triageInheritanceUpgradeKey = "migration.model_config.triage_inheritance"

// MigrateTriageInheritance runs after the manager has merged its config with the hub hello. The manager's writer
// lease and model lock serialize the marker and all affected settings with the other model writes.
func (c *Component) MigrateTriageInheritance(ctx context.Context) error {
	st := c.host.Store()
	if st == nil {
		return nil
	}
	c.models.Mu.Lock()
	defer c.models.Mu.Unlock()
	var migrated bool
	if _, err := st.Setting(ctx, triageInheritanceUpgradeKey, &migrated); err != nil || migrated {
		return err
	}
	var profiles ModelProfiles
	if _, err := st.Setting(ctx, ModelProfilesKey, &profiles); err != nil {
		return err
	}
	state, err := c.ReadModelProfileState(ctx)
	if err != nil {
		return err
	}
	triage, err := c.ModelRecord(ctx, "inbox.triage")
	if err != nil {
		return err
	}
	kb, err := c.ModelRecord(ctx, "kb")
	if err != nil {
		return err
	}
	stored, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return err
	}
	live := c.modelEvaluator(WithManagedSnapshot(ctx, stored))
	live.persisted = &persistedModelInputs{records: map[string]ModelRecord{"kb": kb}}
	// A nil TriageAI means the config and hello supplied only the global default. The merged legacy provider
	// can have an address and model even in that case.
	explicit := c.host.Hello(ctx).Models.TriageAI != nil
	writes := map[string]any{triageInheritanceUpgradeKey: true}
	binding, err := live.preserveTriageBinding(triage.Binding, explicit)
	if err != nil {
		return err
	}
	if binding != triage.Binding {
		triage.Binding = binding
		triage.Revision++
		writes[ModelRecordKey("inbox.triage")] = triage
	}

	preserveImage := func(image, target ModelProfileImage) (bool, error) {
		before, ok := image.Purposes["inbox.triage"]
		if !ok {
			return false, nil
		}
		e := live.prospective(target.Purposes, profileLauncherSnapshot(stored, target.Launchers))
		after, err := e.preserveTriageBinding(before, explicit)
		if err != nil || before == after {
			return false, err
		}
		image.Purposes["inbox.triage"] = after
		return true, nil
	}
	profilesChanged := false
	for _, profile := range profiles.Profiles {
		image := ModelProfileImage{Purposes: profile.Purposes, Launchers: profile.Launchers}
		changed, err := preserveImage(image, image)
		if err != nil {
			return err
		}
		profilesChanged = profilesChanged || changed
	}
	if profilesChanged {
		profiles.Revision++
		writes[ModelProfilesKey] = profiles
	}
	stateChanged := false
	for i, image := range state.Rollbacks {
		changed, err := preserveImage(image, composeRollbackImage(state.Rollbacks, i))
		if err != nil {
			return err
		}
		stateChanged = stateChanged || changed
	}
	if stateChanged {
		top := state.Rollbacks[len(state.Rollbacks)-1]
		state.Previous = &top
	} else if len(state.Rollbacks) == 0 && state.Previous != nil {
		stateChanged, err = preserveImage(*state.Previous, *state.Previous)
		if err != nil {
			return err
		}
	}
	if stateChanged {
		writes[ModelProfileStateKey] = state
	}
	if len(writes) == 1 {
		return st.PutSetting(ctx, triageInheritanceUpgradeKey, true)
	}
	return c.putModelProfileSettings(ctx, writes)
}

func (e modelEvaluator) preserveTriageBinding(b assistantwire.ModelBinding, explicit bool) (assistantwire.ModelBinding, error) {
	if !explicit && b.Provider == "" && b.Model == "" && b.Effort == "" && b.Orchestrator.Empty() {
		return b, nil
	}
	p, _ := builtinModelPurpose("inbox.triage")
	oldPurpose := p
	oldPurpose.modelParent = ""
	oldBase, _, err := e.baseline(oldPurpose, []string{p.ID})
	if err != nil {
		return b, err
	}
	base, _, err := e.baseline(p, []string{p.ID})
	if err != nil {
		return b, err
	}
	before := EffectiveModel(oldPurpose, oldBase, b)
	after := EffectiveModel(p, base, b)
	if b.Provider == "" && (explicit || !e.sameTriageConnection(before.Provider, after.Provider)) {
		b.Provider = before.Provider
		after = EffectiveModel(p, base, b)
	}
	model, effort := e.triageSelection(before)
	nextModel, nextEffort := e.triageSelection(after)
	if b.Model == "" && model != nextModel {
		if before.Model == "" {
			// Keep the connection's own default (including an empty native CLI model).
			b.Provider = before.Provider
		} else {
			b.Model = before.Model
		}
		_, nextEffort = e.triageSelection(EffectiveModel(p, base, b))
	}
	if b.Effort == "" && effort != nextEffort {
		b.Effort = before.Effort
	}
	return b, nil
}

func (e modelEvaluator) triageSelection(b assistantwire.ModelBinding) (model, effort string) {
	cfg, err := e.c.apiConfig(e.ctx, b, false)
	if err != nil {
		return b.Model, b.Effort
	}
	return cfg.Model, cfg.ReasoningEffort
}

func (e modelEvaluator) sameTriageConnection(before, after string) bool {
	if before == after {
		return true
	}
	if !strings.HasPrefix(before, "legacy.") || !strings.HasPrefix(after, "legacy.") {
		return false
	}
	a, b := e.c.legacyModelConfig(e.ctx, before), e.c.legacyModelConfig(e.ctx, after)
	a.Model, a.ReasoningEffort, b.Model, b.ReasoningEffort = "", "", "", ""
	return reflect.DeepEqual(a, b)
}
