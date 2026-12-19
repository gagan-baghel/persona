import { t } from "../i18n";
import { valueAt, type ExtensionField, type JsonObject, type PickerLauncher } from "./extensions";
import {
  defaultModel, isFixedModelPolicy, listedModel, modelName, takesEffort,
  type AgentModel, type LauncherModels,
} from "./launcher-models";
import { CODEX_EFFORT_IDS, EFFORT_IDS, effortTitle } from "./session-actions";

export interface ModelChoiceOption {
  id: string;
  label: string;
  row: AgentModel;
}

export interface ModelCatalogEntry {
  catalog: LauncherModels | null;
  loading: boolean;
  error?: string;
}

export function modelCatalogKey(launcher: string, machine?: string): string {
  const l = launcher.trim();
  const m = machine?.trim() ?? "";
  return m ? `${m}\0${l}` : `\0${l}`;
}

export function siblingPath(path: string[], siblingName: string): string[] {
  return [...path.slice(0, -1), siblingName];
}

export function siblingStringValue(
  draft: JsonObject,
  path: string[],
  siblingName: string | undefined,
  scopeFields?: ExtensionField[],
): string {
  if (!siblingName) return "";
  const raw = valueAt(draft, siblingPath(path, siblingName));
  if (typeof raw === "string") return raw.trim();
  const def = scopeFields?.find((f) => f.name === siblingName)?.default;
  return typeof def === "string" ? def.trim() : "";
}

/** Display name alongside canonical ID (e.g. "Opus 5.5 (claude-opus-5-5)"), or ID alone when identical. */
export function formatModelChoiceLabel(m: Pick<AgentModel, "id" | "name">): string {
  const display = modelName(m).trim();
  if (!display || display.toLowerCase() === m.id.toLowerCase()) return m.id;
  return `${display} (${m.id})`;
}

/** Selectable non-custom models from a launcher catalog, excluding synthetic "default" rows. */
export function modelCatalogChoices(catalog: LauncherModels | null | undefined): ModelChoiceOption[] {
  if (!catalog?.models?.length) return [];
  const seen = new Set<string>();
  const out: ModelChoiceOption[] = [];
  for (const m of catalog.models) {
    if (m.custom) continue;
    const id = m.id?.trim();
    if (!id || id.toLowerCase() === "default" || seen.has(id)) continue;
    seen.add(id);
    out.push({ id, label: formatModelChoiceLabel(m), row: m });
  }
  return out;
}

/** Finds the catalog row matching `modelId` by id, aliases, or resolved model id (non-custom rows first). */
export function findCatalogModel(catalog: LauncherModels | null | undefined, modelId: string): AgentModel | undefined {
  const id = modelId.trim();
  if (!id || !catalog?.models?.length) return undefined;
  const official = catalog.models.filter((m) => !m.custom);
  return listedModel(official, id) ?? official.find((m) => m.resolved === id);
}

/** Resolves the catalog row for the launcher's default model (when model field is left empty). */
export function findDefaultCatalogModel(catalog: LauncherModels | null | undefined): AgentModel | undefined {
  if (!catalog?.models?.length) return undefined;
  const official = catalog.models.filter((m) => !m.custom);
  const def = defaultModel(official) ?? official.find((m) => m.id.toLowerCase() === "default");
  if (!def) return undefined;
  if (def.id.toLowerCase() === "default" && def.resolved) {
    return findCatalogModel(catalog, def.resolved) ?? def;
  }
  return def;
}

export function modelFieldState(args: {
  launcher: string;
  model: string;
  launchers: PickerLauncher[] | null;
  entry?: ModelCatalogEntry;
}): {
  policy: "fixed" | "passthrough";
  choices: ModelChoiceOption[];
  matched: AgentModel | undefined;
  warning: string | null;
} {
  const { launcher, model, launchers, entry } = args;
  const catalog = entry?.catalog ?? null;
  const policy: "fixed" | "passthrough" = isFixedModelPolicy(catalog) ? "fixed" : "passthrough";
  const choices = modelCatalogChoices(catalog);
  const matched = model ? findCatalogModel(catalog, model) : undefined;

  if (!launcher) {
    return {
      policy,
      choices,
      matched,
      warning: model ? t("settings-extensions.model_without_launcher_warning") : null,
    };
  }
  if (launchers && !launchers.some((l) => l.name === launcher)) {
    return {
      policy,
      choices,
      matched,
      warning: t("settings-extensions.model_launcher_missing_warning", { launcher }),
    };
  }
  if (catalog?.locked && model) {
    return {
      policy: "fixed",
      choices,
      matched,
      warning: t("settings-extensions.model_locked_warning", { launcher }),
    };
  }
  if (model && catalog && policy === "fixed" && !matched) {
    return {
      policy,
      choices,
      matched,
      warning: t("settings-extensions.model_not_offered_warning", { model, launcher }),
    };
  }
  if (entry?.error && !entry.loading && !catalog) {
    return {
      policy,
      choices,
      matched,
      warning: t("settings-extensions.model_load_failed", { launcher }),
    };
  }
  return { policy, choices, matched, warning: null };
}

const CANONICAL_EFFORT_ORDER = CODEX_EFFORT_IDS;

function unionCatalogEfforts(catalog: LauncherModels): string[] {
  const seen = new Set<string>();
  const extra: string[] = [];
  for (const m of catalog.models) {
    if (m.custom) continue;
    const levels = m.effort_options !== undefined ? m.effort_options.map((o) => o.id) : (m.efforts ?? []);
    if (!levels.length) continue;
    for (const e of levels) {
      if (seen.has(e)) continue;
      seen.add(e);
      if (!CANONICAL_EFFORT_ORDER.includes(e)) extra.push(e);
    }
  }
  return [...CANONICAL_EFFORT_ORDER.filter((e) => seen.has(e)), ...extra];
}

export function effortFieldState(args: {
  launcher: string;
  model: string;
  effort: string;
  entry?: ModelCatalogEntry;
}): {
  supported: string[];
  defaultEffort?: string;
  warning: string | null;
  knownModel: boolean;
} {
  const { launcher, model, effort, entry } = args;
  const catalog = entry?.catalog ?? null;
  if (!launcher || !catalog) {
    return { supported: [], warning: null, knownModel: false };
  }
  const matched = model ? findCatalogModel(catalog, model) : findDefaultCatalogModel(catalog);
  let supported: string[] = [];
  let knownModel = false;

  if (matched) {
    knownModel = true;
    supported = matched.effort_options !== undefined
      ? matched.effort_options.map((o) => o.id)
      : matched.efforts?.length ? [...matched.efforts] : [];
  } else if (!model) {
    const official = catalog.models.filter((m) => !m.custom);
    if (official.length > 0) {
      knownModel = true;
      supported = unionCatalogEfforts(catalog);
    } else if (!isFixedModelPolicy(catalog) && takesEffort(catalog.agent, undefined, catalog)) {
      supported = catalog.agent === "codex" ? CODEX_EFFORT_IDS : EFFORT_IDS;
    }
  } else if (!isFixedModelPolicy(catalog) && takesEffort(catalog.agent, undefined, catalog)) {
    supported = catalog.agent === "codex" ? CODEX_EFFORT_IDS : EFFORT_IDS;
  }

  let warning: string | null = null;
  if (effort) {
    if (knownModel && supported.length === 0) {
      warning = t("settings-extensions.effort_model_no_levels");
    } else if (supported.length > 0 && !supported.includes(effort)) {
      warning = t("settings-extensions.effort_not_supported_warning", { effort: effortTitle(effort) });
    }
  }
  return { supported, defaultEffort: matched?.default_effort, warning, knownModel };
}

function stringProp(obj: JsonObject, key: string): string {
  const v = obj[key];
  return typeof v === "string" ? v.trim() : "";
}

/** Computes sibling field updates (undefined = clear) when the user interactively changes a launcher field. */
export function cascadeAfterLauncherChange(
  scopeFields: ExtensionField[],
  rowValues: JsonObject,
  launcherFieldName: string,
  newLauncher: string,
  newCatalog: LauncherModels | null | undefined,
): Record<string, undefined> {
  const clears: Record<string, undefined> = {};
  const modelFields = scopeFields.filter((f) => f.format === "model" && f.launcher_field === launcherFieldName);
  for (const mf of modelFields) {
    const curModel = stringProp(rowValues, mf.name);
    const effortFields = scopeFields.filter((f) => f.format === "effort" && f.model_field === mf.name);

    if (!newLauncher) {
      if (curModel) clears[mf.name] = undefined;
      for (const ef of effortFields) {
        if (stringProp(rowValues, ef.name)) clears[ef.name] = undefined;
      }
      continue;
    }
    if (!newCatalog) continue;

    let effectiveModel = curModel;
    let modelCleared = false;
    if (curModel && isFixedModelPolicy(newCatalog) && !findCatalogModel(newCatalog, curModel)) {
      clears[mf.name] = undefined;
      effectiveModel = "";
      modelCleared = true;
    }
    for (const ef of effortFields) {
      const curEffort = stringProp(rowValues, ef.name);
      if (!curEffort) continue;
      const eff = effortFieldState({ launcher: newLauncher, model: effectiveModel, effort: curEffort, entry: { catalog: newCatalog, loading: false } });
      if ((eff.knownModel && eff.supported.length === 0) || (eff.supported.length > 0 && !eff.supported.includes(curEffort)) || (modelCleared && !eff.supported.includes(curEffort))) {
        clears[ef.name] = undefined;
      }
    }
  }
  return clears;
}

/** Computes sibling effort clears when the user interactively changes a model field. */
export function cascadeAfterModelChange(
  scopeFields: ExtensionField[],
  rowValues: JsonObject,
  modelFieldName: string,
  launcher: string,
  newModel: string,
  catalog: LauncherModels | null | undefined,
): Record<string, undefined> {
  const clears: Record<string, undefined> = {};
  if (!catalog) return clears;
  const effortFields = scopeFields.filter((f) => f.format === "effort" && f.model_field === modelFieldName);
  for (const ef of effortFields) {
    const curEffort = stringProp(rowValues, ef.name);
    if (!curEffort) continue;
    const eff = effortFieldState({ launcher, model: newModel, effort: curEffort, entry: { catalog, loading: false } });
    if ((eff.knownModel && eff.supported.length === 0) || (eff.supported.length > 0 && !eff.supported.includes(curEffort))) {
      clears[ef.name] = undefined;
    }
  }
  return clears;
}

/** Collects every unique (launcher, machine) pair referenced by format "model" or "effort" fields in the current draft. */
export function referencedModelCatalogs(
  fields: ExtensionField[] | undefined,
  draft: JsonObject,
): { key: string; launcher: string; machine: string }[] {
  if (!fields?.length) return [];
  const seen = new Map<string, { key: string; launcher: string; machine: string }>();
  const add = (launcher: string, machine: string) => {
    const l = launcher.trim();
    const m = machine.trim();
    if (!l) return;
    const key = modelCatalogKey(l, m);
    if (!seen.has(key)) seen.set(key, { key, launcher: l, machine: m });
  };
  const inspectScope = (scopeFields: ExtensionField[], scopeValues: JsonObject) => {
    for (const f of scopeFields) {
      if (f.format === "model" && f.launcher_field) {
        const rawLauncher = scopeValues[f.launcher_field];
        const defLauncher = scopeFields.find((s) => s.name === f.launcher_field)?.default;
        const launcher = typeof rawLauncher === "string" ? rawLauncher : typeof defLauncher === "string" ? defLauncher : "";
        const rawMachine = f.machine_field ? scopeValues[f.machine_field] : undefined;
        const defMachine = f.machine_field ? scopeFields.find((s) => s.name === f.machine_field)?.default : undefined;
        const machine = typeof rawMachine === "string" ? rawMachine : typeof defMachine === "string" ? defMachine : "";
        add(launcher, machine);
      }
    }
  };
  inspectScope(fields, draft);
  for (const f of fields) {
    if (f.type === "object" && f.fields?.length) {
      const sub = draft[f.name];
      inspectScope(f.fields, sub && typeof sub === "object" && !Array.isArray(sub) ? sub : {});
    } else if (f.type === "array" && f.items?.type === "object" && f.items.fields?.length) {
      const raw = draft[f.name];
      const rows = Array.isArray(raw) ? raw : Array.isArray(f.default) ? f.default : [];
      for (const row of rows) {
        if (row && typeof row === "object" && !Array.isArray(row)) {
          inspectScope(f.items.fields, row);
        }
      }
    }
  }
  return [...seen.values()];
}
