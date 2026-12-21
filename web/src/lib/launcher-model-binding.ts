// Model and effort are edited together in settings and scheduled task forms. Keep this out of the chat's startup path.
import { useEffect } from "react";
import { ALL_EFFORTS, defaultModel, effortVariantBase, LAUNCHER_DEFAULT_MODEL_ID, listedModel, modelName, type AgentModel, type LauncherModels } from "./launcher-models";
import type { ModelBinding } from "./model-config";
import { defaultVariant, groupVariants, variantName } from "./model-variant-groups";
import { CODEX_EFFORT_IDS } from "./session-actions";

const levelOf = (model: AgentModel) => model.default_effort;
const baseOf = (model: AgentModel) => model.custom ? undefined : effortVariantBase(model.id, levelOf(model));
const recommended = (models: AgentModel[]) => defaultVariant(models, levelOf);
const levelModel = (models: AgentModel[], effort?: string) => effort ? models.find((model) => levelOf(model) === effort) : undefined;

export type LauncherModelOption = AgentModel & { variants?: true };

/** A folded row keeps a concrete ID for selection, with its siblings' IDs and aliases available to search. */
export function foldLauncherModels(models: AgentModel[]): LauncherModelOption[] {
  return groupVariants(models, baseOf).map((group) => {
    if (group.length === 1) return group[0];
    const { id, owned_by } = recommended(group);
    const base = baseOf(group[0])!;
    const name = variantName(group.map((model) => model.name), base);
    const aliases = group.flatMap((model) => [model.id, ...(model.aliases ?? [])]);
    return {
      id,
      name: modelName({ id: base, name }),
      resolved: base,
      aliases,
      variants: true,
      ...(owned_by && group.every((m) => m.owned_by === owned_by) ? { owned_by } : {}),
      ...(group.some((model) => model.default) ? { default: true } : {}),
    };
  });
}

/** The concrete search row named by an ID, a folded alias or an effort group's base ID. */
export function exactModelMatch(rows: readonly LauncherModelOption[], id: string): LauncherModelOption | undefined {
  return listedModel(rows, id) ?? rows.find((m) => m.variants && m.resolved === id);
}

function variantsOf(models: AgentModel[], selected: AgentModel | undefined): AgentModel[] | undefined {
  const base = selected && baseOf(selected);
  if (!base) return;
  const siblings = models.filter((model) => baseOf(model) === base);
  return siblings.length > 1 ? siblings : undefined;
}

type BindingPatch = { model: string; effort: string };
const asVariant = (model: AgentModel): BindingPatch => ({ model: model.id, effort: "" });
const effortOrder = CODEX_EFFORT_IDS;

// Empty and explicit off/none are real effort states for allow-off purposes; they must never be
// replaced by a variant sibling's recommended level.
const EMPTY_EFFORTS = new Set(["", "off", "none"]);
const isEmptyEffortToken = (effort: string) => EMPTY_EFFORTS.has(effort);

/** The visible level and the edits it performs. A supported legacy effort wins over the saved variant's suffix. */
export function launcherBindingState(
  list: LauncherModels | null | undefined,
  binding: ModelBinding,
  followed: ModelBinding = {},
  {
    allowed = ALL_EFFORTS,
    allowUnknown = true,
    keepEffortField = false,
    preserveEmptyEffort = false,
  }: {
    allowed?: readonly string[];
    allowUnknown?: boolean;
    // Purpose profiles persist the chosen level as a standalone effort field; launcher overrides and
    // tiers fold the level into the model suffix and keep the synthetic effort empty.
    keepEffortField?: boolean;
    // Allow-off purposes treat "", "off" and "none" as deliberate states instead of a variant default.
    preserveEmptyEffort?: boolean;
  } = {},
) {
  const models = list?.models ?? [];
  const model = binding.model ?? "";
  const effort = binding.effort ?? "";
  const id = model.trim() || followed.model;
  const selected = id ? listedModel(models, id) ?? models.find((row) => row.resolved === id) : defaultModel(models);
  const variant = !id && selected?.resolved ? listedModel(models, selected.resolved) ?? selected : selected;
  const variants = variantsOf(models, variant);
  const legacyChoice = variants && levelModel(variants, effort);
  const explicitVariant = model && variants ? legacyChoice ?? variant : undefined;
  const preferred = legacyChoice ?? explicitVariant;
  const emptyEffort = isEmptyEffortToken(effort);
  // Internal sibling selection keeps the historical resolved level; only the UI value below is overridden.
  const resolvedValue = explicitVariant?.default_effort ?? effort;
  const canonicalPatch: BindingPatch | undefined = variants && effort && !(preserveEmptyEffort && emptyEffort)
    ? preferred
      ? keepEffortField
        ? { model: preferred.id, effort: preferred.default_effort ?? "" }
        : asVariant(preferred)
      : { model: "", effort: "" }
    : undefined;
  // A canonical patch identical to the saved binding is not a rewrite; emitting it would loop the canonical effect.
  const legacy = canonicalPatch
    && !(canonicalPatch.model === model && canonicalPatch.effort === effort)
    ? canonicalPatch
    : undefined;
  const value = preserveEmptyEffort && emptyEffort ? effort : resolvedValue;
  // An empty/off/none state must not label the follow-default option with the variant's recommended level;
  // the caller supplies the truthful resolved default instead.
  const defaultEffort = preserveEmptyEffort && emptyEffort
    ? undefined
    : variants
      ? levelOf(model ? recommended(variants) : levelModel(variants, followed.effort) ?? variant!)
      : followed.effort || selected?.default_effort;
  const choices = variants
    ? effortOrder.filter((level) => levelModel(variants, level))
    : selected && !selected.custom
      ? selected.effort_options !== undefined
        ? selected.effort_options.map((o) => o.id)
        : (selected.efforts ?? []).filter((level) => allowed.includes(level))
      : allowUnknown ? allowed : [];
  return {
    model: model && legacy ? legacy.model : model,
    effectiveModel: legacy?.model || id || selected?.resolved || (selected?.id === LAUNCHER_DEFAULT_MODEL_ID ? "" : selected?.id),
    value,
    defaultEffort,
    choices,
    folded: !!variants,
    legacy,
    pickModel: (next: string): Partial<BindingPatch> => {
      const group = variantsOf(models, listedModel(models, next));
      if (group) {
        const choice = levelModel(group, resolvedValue) ?? recommended(group);
        // Allow-off purposes keep the saved empty/off token instead of materializing the picked sibling's level.
        if (preserveEmptyEffort && emptyEffort) return { model: choice.id, effort };
        return keepEffortField ? { model: choice.id, effort: choice.default_effort ?? "" } : asVariant(choice);
      }
      // Leaving a variant family drops the level folded into the old model id for purpose bindings.
      if (keepEffortField && variants && effort && !emptyEffort) return { model: next, effort: "" };
      return { model: next };
    },
    pickEffort: (next: string): Partial<BindingPatch> => {
      if (!variants) return { effort: next };
      // Clearing or choosing off/none only updates the effort state; do not move the model or fill a variant level.
      if (preserveEmptyEffort && isEmptyEffortToken(next)) return { effort: next };
      const choice = next ? levelModel(variants, next) ?? explicitVariant : model ? recommended(variants) : undefined;
      return choice
        ? keepEffortField
          ? { model: choice.id, effort: choice.default_effort ?? "" }
          : asVariant(choice)
        : { effort: "" };
    },
  };
}

/** Rewrite a conflicting draft once its catalog is known. The form's Save still owns all persistence. */
export function useCanonicalLauncherBinding(patch: BindingPatch | undefined, onChange: (patch: BindingPatch) => void) {
  useEffect(() => {
    if (patch) onChange(patch);
  }, [patch, onChange]);
}
