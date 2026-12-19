// A channel's own model list and each runtime's launch settings, as the channel editor edits them
// (docs/assistant/execution-spec.md "Runtime settings" and "Model discovery"). The hub owns the rules: this file only
// keeps the draft and works out what a save sends, so a save names only the fields the owner changed and an older hub,
// or a field nobody touched, keeps what is stored. No words here.
import type { ChannelConfig, ChannelModel, ChannelRuntimeSettings } from "./execution";

/** The runtime settings fields a form edits, by kind. */
export const RUNTIME_TEXT_FIELDS = ["model", "effort", "small_model", "subagent_model", "opus_model", "sonnet_model", "haiku_model", "fable_model"] as const;
export const RUNTIME_NUMBER_FIELDS = ["compact_window", "max_context"] as const;
export const RUNTIME_FLAG_FIELDS = ["subagent_force", "disable_one_million_suffix"] as const;

export type RuntimeTextField = (typeof RUNTIME_TEXT_FIELDS)[number];
export type RuntimeNumberField = (typeof RUNTIME_NUMBER_FIELDS)[number];
export type RuntimeFlagField = (typeof RUNTIME_FLAG_FIELDS)[number];

/** One runtime's settings as a form holds them: text for every field, numbers as typed. */
export interface RuntimeForm {
  runtime?: string;
  api?: string;
  alias?: string;
  text: Record<RuntimeTextField, string>;
  numbers: Record<RuntimeNumberField, string>;
  flags: Record<RuntimeFlagField, boolean>;
  args: string;
}

/** The key of a runtime slot: its runtime, or "api:<word>" for a direct API. */
export const slotKey = (s: { runtime?: string; api?: string }) => (s.runtime ? s.runtime : `api:${s.api ?? ""}`);

/** The form of what the hub keeps for one slot. */
export function runtimeForm(s: ChannelRuntimeSettings): RuntimeForm {
  const text = Object.fromEntries(RUNTIME_TEXT_FIELDS.map((f) => [f, s[f] ?? ""])) as Record<RuntimeTextField, string>;
  const numbers = Object.fromEntries(RUNTIME_NUMBER_FIELDS.map((f) => [f, s[f] ? String(s[f]) : ""])) as Record<RuntimeNumberField, string>;
  const flags = Object.fromEntries(RUNTIME_FLAG_FIELDS.map((f) => [f, !!s[f]])) as Record<RuntimeFlagField, boolean>;
  return { runtime: s.runtime, api: s.api, alias: s.alias, text, numbers, flags, args: (s.args ?? []).join(" ") };
}

/** Extra arguments as typed, one list: split on spaces, empties dropped. */
export const parseArgs = (text: string): string[] => text.split(/\s+/).filter(Boolean);

/** A window as typed: "" is none (0); anything else must be a whole number of 0 or more, else NaN. */
export function parseWindow(text: string): number {
  const v = text.trim().replace(/[,_\s]/g, "");
  if (v === "") return 0;
  return /^\d+$/.test(v) ? Number(v) : Number.NaN;
}

/** What a save sends for one slot: only the fields that differ from what the hub had (null: nothing changed). */
export function runtimePatch(before: RuntimeForm, after: RuntimeForm): ChannelRuntimeSettings | null {
  const out: ChannelRuntimeSettings = after.runtime ? { runtime: after.runtime } : { api: after.api };
  let changed = false;
  for (const f of RUNTIME_TEXT_FIELDS) {
    if (after.text[f].trim() !== before.text[f].trim()) {
      out[f] = after.text[f].trim();
      changed = true;
    }
  }
  for (const f of RUNTIME_NUMBER_FIELDS) {
    const a = parseWindow(after.numbers[f]);
    if (a !== parseWindow(before.numbers[f])) {
      out[f] = a;
      changed = true;
    }
  }
  for (const f of RUNTIME_FLAG_FIELDS) {
    if (after.flags[f] !== before.flags[f]) {
      out[f] = after.flags[f];
      changed = true;
    }
  }
  const args = parseArgs(after.args);
  if (args.join(" ") !== parseArgs(before.args).join(" ")) {
    out.args = args;
    changed = true;
  }
  return changed ? out : null;
}

/** What a save sends for every slot: the changed ones only; undefined when none changed (the field is left out). */
export function runtimeSettingsPatch(before: RuntimeForm[], after: RuntimeForm[]): ChannelRuntimeSettings[] | undefined {
  const changed = after.flatMap((a) => {
    const b = before.find((x) => slotKey(x) === slotKey(a));
    return (b && runtimePatch(b, a)) || [];
  });
  return changed.length ? changed : undefined;
}

/** The first problem of a form a save should not send: a window that is not a whole number of 0 or more, or an
 *  argument that does not start with "-". The hub checks everything again; this only catches typing early. */
export function runtimeFormProblem(f: RuntimeForm): "window" | "args" | null {
  if (RUNTIME_NUMBER_FIELDS.some((n) => Number.isNaN(parseWindow(f.numbers[n])))) return "window";
  if (parseArgs(f.args).some((a) => !a.startsWith("-"))) return "args";
  return null;
}

/** The runtime settings a channel view lists, Claude Code first, then the others and direct APIs as the hub lists them. */
export function runtimeForms(c: ChannelConfig | null): RuntimeForm[] {
  const list = (c?.runtime_settings ?? []).map(runtimeForm);
  return [...list.filter((f) => f.runtime === "claude"), ...list.filter((f) => f.runtime !== "claude")];
}

/** Claude Code runs on the channel: the hub lists its settings slot (an older hub lists none). */
export const runsClaude = (forms: RuntimeForm[]) => forms.some((f) => f.runtime === "claude");

// ── the model list ─────

/** Model ids, deduplicated in order, ignoring case the way the hub keys them never does: ids are kept as typed. */
export function hasModel(models: ChannelModel[], id: string): boolean {
  return models.some((m) => m.canonical === id);
}

/** models with id added at the end (nothing when it is there already). */
export function addModel(models: ChannelModel[], id: string): ChannelModel[] {
  const v = id.trim();
  if (!v || hasModel(models, v)) return models;
  return [...models, { canonical: v }];
}

/** models without id. */
export const removeModel = (models: ChannelModel[], id: string): ChannelModel[] => models.filter((m) => m.canonical !== id);

/** models with id's row patched. */
export const patchModel = (models: ChannelModel[], id: string, patch: Partial<ChannelModel>): ChannelModel[] =>
  models.map((m) => (m.canonical === id ? { ...m, ...patch } : m));

/** A model's levels with level turned on or off, kept in `order` (weakest first); a default no longer listed goes. */
export function toggleLevel(m: ChannelModel, level: string, order: readonly string[]): Pick<ChannelModel, "efforts" | "default_effort"> {
  const now = m.efforts ?? [];
  const next = now.includes(level) ? now.filter((x) => x !== level) : order.filter((x) => x === level || now.includes(x));
  // levels the order does not know (a gateway's own words) stay, after the known ones
  const extra = now.filter((x) => !order.includes(x) && x !== level);
  const efforts = [...next, ...extra];
  return { efforts, default_effort: m.default_effort && efforts.includes(m.default_effort) ? m.default_effort : undefined };
}

/** The models whose id, name or owner has query in it, any case; every model for an empty query. */
export function filterModels(models: ChannelModel[], query: string): ChannelModel[] {
  const q = query.trim().toLowerCase();
  if (!q) return models;
  return models.filter((m) => m.canonical.toLowerCase().includes(q) || (m.name ?? "").toLowerCase().includes(q) || m.owned_by?.toLowerCase().includes(q));
}

/** The models a save sends: undefined when the list is exactly what the hub had, so a save that changed nothing in it
 *  sends what it read (unchanged), and [] stays [] (an explicit clear). */
export function modelsChanged(before: ChannelModel[] | undefined, after: ChannelModel[]): boolean {
  return JSON.stringify(before ?? []) !== JSON.stringify(after);
}
