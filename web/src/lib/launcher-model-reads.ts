// What every first screen reads of a launcher's models (lib/launcher-models.ts): reading a computer's launchers and a
// launcher's list, forgetting a typed ID, the row an ID picks, the default entry, a model's display name and the effort
// a model ID stands for. Kept apart so the rest of lib/launcher-models.ts (the pickers' search, rows and effort choices,
// what a start sends, the presets' checks) loads with the model pickers and New agent, not on every first screen: a
// first-screen file that imports one name from a module ships all of it (#31625, docs/lessons/web.md).
// lib/launcher-models.ts re-exports what it exported before; the wire types stay there.
import { MANAGER_HEADER } from "./manager-choice";
import { api, ApiError, enc, pastHub } from "./api";
import { ingestLauncherDrivers } from "./driver-store";
import { modelDisplayName, withoutContextQualifier } from "./model-display";
import type { AgentModel, LauncherModels, MachineLaunchers } from "./launcher-models";

/** The effort `model` stands for on `row` when it is one of the row's effort-suffixed ids (`effort_options` or `effort_models`), any case. */
export function effortOfModel(row: Pick<AgentModel, "effort_models" | "effort_options"> | undefined, model: string | undefined): string | undefined {
  const target = model?.trim().toLowerCase();
  if (!row || !target) return undefined;
  const fromOpt = row.effort_options?.find((o) => o.model?.toLowerCase() === target)?.id;
  if (fromOpt) return fromOpt;
  if (!row.effort_models) return undefined;
  return Object.entries(row.effort_models).find(([, id]) => id.toLowerCase() === target)?.[0];
}

/** The launchers on `mid` with the default of `purpose` (the hub's own when absent: "New agent"). `host`: what a start in
 *  that engine host can run (New Agent's Open in, #19313); absent, the computer's default host. */
export function machineLaunchers(mid: string, opts: { purpose?: string; host?: string; manager?: string; signal?: AbortSignal } = {}): Promise<MachineLaunchers> {
  const query = new URLSearchParams();
  if (opts.purpose) query.set("purpose", opts.purpose);
  if (opts.host) query.set("host", opts.host);
  const q = query.size ? `?${query}` : "";
  return api<MachineLaunchers>(`/machines/${enc(mid)}/launchers${q}`, { signal: opts.signal, headers: opts.manager ? { [MANAGER_HEADER]: opts.manager } : undefined }).then((r) => {
    ingestLauncherDrivers(mid, r.launchers);
    return r;
  });
}

// The hub gives a model list 70 s (assistant/models/models_launchers.go): the node may have to start the CLI to ask its /model.
const MODELS_HUB_MS = 70_000;

// Exported for providerModels in lib/launcher-models.ts, which reads a provider's list the same way.
export async function readModelCatalog<T extends LauncherModels>(path: string, params: [string, string | undefined][], opts: { manager?: string; signal?: AbortSignal; dedupe?: boolean }): Promise<T | null> {
  const query = new URLSearchParams();
  for (const [k, v] of params) if (v) query.set(k, v);
  try {
    const r = await api<T>(`${path}${query.size ? `?${query}` : ""}`, { signal: opts.signal, timeout: pastHub(MODELS_HUB_MS), headers: opts.manager ? { [MANAGER_HEADER]: opts.manager } : undefined, dedupe: opts.dedupe });
    return { ...r, models: r.models ?? [] };
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) return null;
    throw e;
  }
}

/** The list for `launcher` on `mid` (seconds when the node has to start the CLI); null from an older hub (no picker). */
export function launcherModels(mid: string, launcher: string, opts: { refresh?: boolean; purpose?: "assistant"; host?: string; manager?: string; signal?: AbortSignal; dedupe?: boolean } = {}): Promise<LauncherModels | null> {
  return readModelCatalog(`/machines/${enc(mid)}/launchers/${enc(launcher)}/models`, [["refresh", opts.refresh ? "1" : ""], ["purpose", opts.purpose], ["host", opts.host]], opts);
}

/** The row of `models` that `id` picks: the one with that id, else the one the hub folded it into (`aliases`), so a model
 *  saved as `opus` still finds its row after the hub lists it under the concrete model's id (#10365). */
export function listedModel<M extends Pick<AgentModel, "id" | "aliases">>(models: readonly M[], id: string): M | undefined {
  return models.find((m) => m.id === id) ?? models.find((m) => m.aliases?.includes(id));
}

/** Forgets one model ID typed for `launcher` on `mid` (#1644, the list's "Forget"): the hub stops listing it. */
export function forgetCustomModel(mid: string, launcher: string, model: string, opts: { manager?: string } = {}): Promise<unknown> {
  return api(`/machines/${enc(mid)}/launchers/${enc(launcher)}/models/custom?model=${enc(model)}`, { method: "DELETE", headers: opts.manager ? { [MANAGER_HEADER]: opts.manager } : undefined });
}

/** `list` without the typed ID `id` (the optimistic Forget), and how to put it back where it was when the hub says no. */
export function withoutCustom(list: LauncherModels, id: string): { list: LauncherModels; restore: (now: LauncherModels) => LauncherModels } {
  const at = list.models.findIndex((m) => m.id === id && m.custom);
  if (at < 0) return { list, restore: (now) => now };
  const row = list.models[at];
  return {
    list: { ...list, models: list.models.filter((_, i) => i !== at) },
    restore: (now) => (now.models.some((m) => m.id === id) ? now : { ...now, models: [...now.models.slice(0, at), row, ...now.models.slice(at)] }),
  };
}

/** The catalog entry that stands for following the launcher default. */
export const LAUNCHER_DEFAULT_MODEL_ID = "default";

export function defaultModel(models: AgentModel[]): AgentModel | undefined {
  return models.find((m) => m.default);
}

/** Display only (#26534, lib/model-display.ts): a name the list gives that is not its id is the list's own and stays,
 *  less a context-window qualifier (the row's description says the size); an id named only by itself reads as people
 *  read it ("seed-ultrafast[1m]" → "Seed Ultrafast", "gpt-6.2-sol" → "GPT-6.2 Sol"), never with a gateway's route. */
export function modelName(m: { id: string; name?: string }): string {
  const name = m.name?.trim() ? m.name : m.id;
  if (name.toLowerCase() !== m.id.toLowerCase()) return withoutContextQualifier(name)[0];
  return modelDisplayName(m.id) || m.id;
}

/** A catalog variant encodes its default effort in its model ID. */
export function effortVariantBase(id: string, effort?: string): string | undefined {
  return effort && id.endsWith(`-${effort}`) ? id.slice(0, -effort.length - 1) || undefined : undefined;
}

/** Drop effort from the trailing qualifiers while keeping context size and other model qualifiers. */
export function withoutEffortQualifier(name: string): string {
  return name.replace(/\s*[(（](?:minimal|low|medium|high|xhigh|max|ultra)[)）](?=(?:\s*[(（[][^()（）[\]]*[)）\]])*\s*$)/giu, "").trimEnd() || name;
}
