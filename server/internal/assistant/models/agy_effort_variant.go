package models

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func isAgyRuntime(runtimeOrEngine string) bool {
	s := strings.TrimSpace(runtimeOrEngine)
	if s == "" {
		return false
	}
	return proto.AssistantEngineKind(s) == "agy" || AssistantKind(s) == "agy"
}

func (c *Component) launcherIsAgy(ctx context.Context, machine, launcher, runtime string) bool {
	if isAgyRuntime(runtime) {
		return true
	}
	if strings.TrimSpace(runtime) != "" {
		return false
	}
	launcher = strings.TrimSpace(launcher)
	if launcher == "" {
		return false
	}
	if isAgyRuntime(launcher) {
		return true
	}
	if l, ok := c.ConfiguredLauncher(ctx, machine, launcher); ok {
		if agent := cmp.Or(l.AgentType, l.Agent); agent != "" {
			return isAgyRuntime(agent)
		}
	}
	if m, ok := c.ManagedNamed(ctx, launcher); ok {
		return isAgyRuntime(m.AgentType())
	}
	st := &c.models
	st.ZshrcMu.Lock()
	seen := st.Zshrc
	st.ZshrcMu.Unlock()
	if seen == nil {
		if store := c.host.Store(); store != nil {
			_, _ = MemoSetting(ctx, store, LaunchersZshrcKey, &seen)
		}
	}
	if machine != "" {
		for _, l := range seen[machine] {
			if l.Name == launcher {
				return isAgyRuntime(l.Agent)
			}
		}
	} else {
		for _, list := range seen {
			for _, l := range list {
				if l.Name == launcher {
					return isAgyRuntime(l.Agent)
				}
			}
		}
	}
	return false
}

// ResolveLauncherModelEffort checks the node's current list. A missing ACP
// model warrants one fresh probe. An unsupported effort is already conclusive.
func (c *Component) ResolveLauncherModelEffort(ctx context.Context, machine, launcher, model, effort string, opts proto.CatalogResolveOptions) (proto.CatalogModelMatch, proto.LauncherModels, error) {
	for refresh := false; ; refresh = true {
		res, err := c.AskLauncherModels(ctx, machine, launcher, refresh)
		if err != nil || res.Locked != "" {
			return proto.CatalogModelMatch{}, res, err
		}
		if model == "" {
			// An effort-only task follows the launcher's default.
			for _, row := range res.Models {
				if row.Default && !row.Custom {
					model = row.ID
					break
				}
			}
		}
		opts.AllowAliasMatch = opts.AllowAliasMatch && res.Agent != "agy"
		match := proto.ResolveCatalogModelEffort(res.Models, model, effort, opts)
		if res.Agent != "agy" || refresh || model == "" || match.Matched || match.EffortUnsupported {
			return match, res, nil
		}
	}
}

// agyVariantOn projects from the assistant catalog, warming it on a cold
// lookup. Switches also need the offered rows to explain a rejected target.
func (c *Component) agyVariantOn(ctx context.Context, machine, launcher, runtime, model, effort string, clamp bool) (proto.CatalogModelMatch, []proto.AgentModel) {
	if model == "" || !c.launcherIsAgy(ctx, machine, launcher, runtime) {
		return proto.CatalogModelMatch{}, nil
	}
	return c.agyVariantCatalog(ctx, machine, launcher, model, effort, clamp)
}

func (c *Component) agyVariantCatalog(ctx context.Context, machine, launcher, model, effort string, clamp bool) (proto.CatalogModelMatch, []proto.AgentModel) {
	ctx = WithLauncherPurpose(ctx, "assistant")
	opts := proto.CatalogResolveOptions{AllowDefaultEffort: true, ClampUnsupported: clamp}
	rows := c.cachedLauncherModelRows(ctx, machine, launcher)
	if len(rows) > 0 {
		match := proto.ResolveCatalogModelEffort(rows, model, effort, opts)
		if match.Matched || match.EffortUnsupported || !clamp {
			return match, rows
		}
	}
	if machine != "" && launcher != "" {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		match, res, err := c.ResolveLauncherModelEffort(probe, machine, launcher, model, effort, opts)
		if err == nil && res.Locked == "" {
			return match, res.Models
		}
	}
	return proto.CatalogModelMatch{}, nil
}

func (c *Component) normalizeAgyVariantOn(ctx context.Context, machine, launcher, runtime, model, effort string) (string, string) {
	model = strings.TrimSpace(model)
	effort = strings.TrimSpace(effort)
	if model == "" || !c.launcherIsAgy(ctx, machine, launcher, runtime) {
		return model, effort
	}
	match, rows := c.agyVariantCatalog(ctx, machine, launcher, model, effort, false)
	if match.Matched {
		return match.ConcreteModel, match.WireEffort
	}
	// Cold-catalog fallback matching the node's agyRuntimeModelEffort: with no model rows available, an inherited
	// Antigravity variant ID that already carries a recognized effort suffix folds to the requested effort's
	// sibling variant (gemini-neon-xhigh + low -> gemini-neon-low) and drops the separate effort. When the effort
	// already matches the suffix the pair is aligned and stays as carried, so a configured xhigh/xhigh binding keeps
	// its explicit effort (the pre-#32231 caller only rewrote when the model id changed). A warm catalog that has no
	// matching row keeps the pair literal (including lone IDs ending in an effort word such as solo-max), as do
	// non-agy runtimes.
	if len(rows) == 0 {
		if folded, ok := proto.ResolveEffortVariantModel(model, effort); ok && folded != model {
			return folded, ""
		}
	}
	return model, effort
}

// EffectiveRequestedModel projects a conversation's persisted pick into the effective requested model ID used for
// reply-model attribution. It folds legacy misaligned Antigravity picks (for example model="...-medium",
// effort="xhigh" -> "...-xhigh") and canonical folded base picks ("gemini-4-neon" + "xhigh" when running a variant of
// that base) using only pick.Effort, never session.Effort, so genuine model downgrades still surface as mismatches.
func EffectiveRequestedModel(agent, actualModel string, pick *proto.ModelPick) string {
	if pick == nil {
		return ""
	}
	model := strings.TrimSpace(pick.Model)
	effort := strings.ToLower(strings.TrimSpace(pick.Effort))
	if model == "" || effort == "" || !slices.Contains(proto.EffortLevels, effort) {
		return model
	}
	if isAgyRuntime(agent) || isAgyRuntime(pick.Runtime) || isAgyRuntime(pick.Launcher) {
		if resolved, ok := proto.ResolveEffortVariantModel(model, effort); ok {
			return resolved
		}
	}
	actualCore := proto.TrimModelWindow(strings.TrimSpace(actualModel))
	modelCore := proto.TrimModelWindow(model)
	if actualCore != "" && !proto.IsOrchestratorModelID(actualCore) && !proto.IsOrchestratorModelID(modelCore) {
		if base, _, ok := SplitEffortSuffix(strings.ToLower(actualCore)); ok && strings.EqualFold(base, modelCore) {
			return modelCore + "-" + effort + model[len(modelCore):]
		}
	}
	return model
}

// ReconcileFoldedEffort aligns row.Effort with the active folded suffix effort when the session is already running a
// model ID carrying that suffix (for example gemini-4-neon-xhigh with model_pick {model: "gemini-4-neon", effort:
// "xhigh"} or legacy misaligned {model: "gemini-4-neon-medium", effort: "xhigh"}), preventing an older node or stale
// transcript mode from displaying the previous model's effort while leaving genuine downgrades untouched.
func ReconcileFoldedEffort(row *proto.Session) {
	if row == nil || row.ModelPick == nil || row.ModelPick.Effort == "" || row.Model == "" {
		return
	}
	base, suffixEffort, ok := SplitEffortSuffix(strings.ToLower(proto.TrimModelWindow(row.Model)))
	if !ok || !strings.EqualFold(suffixEffort, row.ModelPick.Effort) {
		return
	}
	pickModel := strings.ToLower(proto.TrimModelWindow(row.ModelPick.Model))
	if pickModel == base || pickModel == strings.ToLower(proto.TrimModelWindow(row.Model)) {
		row.Effort = suffixEffort
		return
	}
	if pickBase, _, pickHasSuffix := SplitEffortSuffix(pickModel); pickHasSuffix && pickBase == base {
		row.Effort = suffixEffort
	}
}

// ResolveSegmentModeUpdate normalizes session.modes updates written back to a logical conversation segment so an
// effort change on an Antigravity variant segment advances the stored variant model ID instead of leaving a misaligned
// (model="...-medium", effort="xhigh") row in Postgres.
func (c *Component) ResolveSegmentModeUpdate(ctx context.Context, machine, launcher, engine, currentModel string, reqModel, reqEffort *string) (*string, *string) {
	if reqEffort == nil {
		return reqModel, reqEffort
	}
	effort := strings.TrimSpace(*reqEffort)
	if effort == "" {
		return reqModel, reqEffort
	}
	baseModel := strings.TrimSpace(currentModel)
	if reqModel != nil {
		baseModel = strings.TrimSpace(*reqModel)
	}
	if baseModel == "" {
		return reqModel, reqEffort
	}
	nextModel, nextEffort := c.normalizeAgyVariantOn(ctx, machine, launcher, cmp.Or(engine, launcher), baseModel, effort)
	if nextModel == baseModel && nextEffort == effort {
		return reqModel, reqEffort
	}
	return &nextModel, &nextEffort
}
