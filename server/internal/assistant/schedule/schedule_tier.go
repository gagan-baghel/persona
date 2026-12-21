package schedule

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// A scheduled task's tier (#20809). Like a plan task's (PlanTask.Tier) it names a tier of the model profile in use
// instead of a launcher and model, and every run resolves it again through the picker each start on a tier goes
// through (pickTierCandidate), as conversation_new does for the main chat's computer. Switching profiles therefore
// moves the task with it, and a tier's candidates stand in for one another when one cannot start.
//
// A tier and the task's own launcher / model / effort (its task.<id> model record) are exclusive: saving a tier
// clears the record, a body or tool call may not give both, and setting a launcher, model or effort replaces the tier.
// Should a record still be there (Model settings writes it directly), the tier decides. The task's own permission mode
// still wins over the tier's, as it does over Main chat's.

// TaskTierBinding is what tier runs on now when a task's own conversation starts on machine: the picked candidate's
// launcher, model, effort and permission mode. Unknown tiers fail with the profile's tier list (err_tier_not_found).
func (c *Component) TaskTierBinding(ctx context.Context, tier, machine string) (assistantwire.ModelBinding, error) {
	return c.ResolveTaskTier(ctx, tier, machine, false)
}

func (s *Component) ResolveTaskTier(ctx context.Context, tier, machine string, requireCatalog bool) (assistantwire.ModelBinding, error) {
	ctx = models.WithSettingsMemo(models.WithLauncherPurpose(ctx, "assistant"))
	pick, err := s.host.Models().PickTierCandidate(ctx, tier, models.TierFacts{Machine: machine, ScheduledChat: true, RequireTaskCatalog: requireCatalog})
	if err != nil {
		return assistantwire.ModelBinding{}, err
	}
	c := pick.Tier.First()
	binding := assistantwire.ModelBinding{Provider: models.LauncherProvider(c.Launcher), Model: c.Model, Effort: c.Effort, PermissionMode: c.PermissionMode}
	if requireCatalog && binding.Model != "" {
		if err := s.preflightTaskModel(ctx, machine, binding); err != nil {
			return assistantwire.ModelBinding{}, err
		}
	}
	return binding, nil
}

// Use the direct task launcher's machine check before ranking. Otherwise the picker can
// prefer a healthy terminal launcher to an assistant-compatible fallback in the same tier.
func (s *Component) TaskTierCandidates(ctx context.Context, tier, machine string, candidates []models.TierCandidate, requireCatalog bool) ([]models.TierCandidate, error) {
	names := make([]string, 0, len(candidates))
	for _, c := range candidates {
		names = append(names, c.Launcher)
	}
	_, fits, known := s.taskLauncherCatalog(ctx, machine, names...)
	if !known && requireCatalog {
		return nil, i18n.Err("assistant-schedule.execution_launcher_unverified", i18n.Args{"tier": tier, "machine": machine})
	}
	var eligible []models.TierCandidate
	for _, c := range candidates {
		// External adapters only serve explicit main-chat picks. An unreadable catalog at
		// dispatch cannot establish that a previously saved launcher disappeared (#19241).
		if models.ExternalProvider(models.LauncherProvider(c.Launcher)) {
			continue
		}
		if !known || slices.ContainsFunc(fits, func(l assistantwire.ConfiguredLauncher) bool { return l.Name == c.Launcher }) {
			eligible = append(eligible, c)
		}
	}
	if len(eligible) == 0 {
		return nil, i18n.Err("assistant-schedule.tier_no_assistant", i18n.Args{"tier": tier, "machine": machine, "launchers": strings.Join(names, ", ")})
	}
	return eligible, nil
}

// TaskBinding is what t's own conversation runs on: its tier's pick when it names one, else its model record over
// Main chat's.
func (c *Component) TaskBinding(ctx context.Context, t Task, machine string) (assistantwire.ModelBinding, error) {
	if t.Tier != "" {
		return c.TaskTierBinding(ctx, t.Tier, machine)
	}
	return c.host.Models().ResolveModel(ctx, "task."+t.ID)
}

// scheduleToolTier returns the requested replacement. Omitting all fields preserves the existing tier.
func scheduleToolTier(tier, launcher, model, effort *string) (*string, error) {
	pins := nonEmpty(launcher) || nonEmpty(model) || nonEmpty(effort)
	if tier == nil && !pins {
		return nil, nil
	}
	name := ""
	if tier != nil {
		name = strings.TrimSpace(*tier)
	}
	if name != "" && pins {
		return nil, i18n.Err("assistant-schedule.tier_with_model")
	}
	return &name, nil
}

// saveToolTier validates and commits a tier and the cleared model record together. The caller
// has released the schedule lock; the commit rechecks the task and binding against this snapshot.
func (c *Component) saveToolTier(ctx context.Context, before *Task, task Task) error {
	raw := map[string]json.RawMessage{"tier": jsonStringOrNull(&task.Tier)}
	var old Task
	if before != nil {
		old = *before
	}
	task.Tier = old.Tier
	edit, err := c.prepareTaskExecutionEdit(ctx, old, &task, raw)
	if err != nil {
		return err
	}
	return c.commitTaskExecutionEdit(ctx, before, task, edit)
}

// patchTaskTier applies a task body's tier to t and says whether it changed: "tier" sets it ("" clears it) and may
// come only with an empty launcher, model and effort; a body that sets any of those without a tier replaces it.
func patchTaskTier(t *Task, raw map[string]json.RawMessage) (bool, error) {
	pins := false
	for _, key := range []string{"launcher", "model", "effort"} {
		var text string
		if v, ok := raw[key]; ok && json.Unmarshal(v, &text) == nil && strings.TrimSpace(text) != "" {
			pins = true
		}
	}
	before := t.Tier
	if v, ok := raw["tier"]; ok {
		var tier string
		if err := json.Unmarshal(v, &tier); err != nil {
			return false, err
		}
		t.Tier = strings.TrimSpace(tier)
		if t.Tier != "" && pins {
			return false, i18n.Err("assistant-schedule.tier_with_model")
		}
	} else if pins {
		t.Tier = ""
	}
	return t.Tier != before, nil
}
