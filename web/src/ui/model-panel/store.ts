// What the model panel keeps (#5032): favorites, recent setups and per-model overrides, and the user's own model groups,
// in this browser's storage. The hub has no store for personal picker preferences, so they stay on the device the way
// Cindy keeps them per install (docs/web/web.md "Model pill and model panel"). An Agent's and a Persona chat's records
// are kept apart (`scope`), the model groups are one list for both, and two hubs served under different sub-paths of
// one origin (BASE) keep their own. Every open panel and page and every tab follows a change at once (the storage event
// for other tabs).
import { useCallback, useMemo, useSyncExternalStore } from "react";
import { BASE } from "../../lib/base";
import { isAgyProvider } from "../../lib/agy-account-group";
import { removeStoredValue, storedValue, storeValue } from "../../lib/compatibility";
import { uuid } from "../../lib/format";
import { cleanModelGroupRules, type ModelGroupRule } from "../../lib/model-group-rules";
import {
  addFavorite,
  pushRecent,
  removeFavorite,
  resetOverride,
  sameSetup,
  setOverride,
  updateFavorite,
  type PanelConfig,
  type PanelFavorite,
  type PanelOverride,
  type PanelOverrides,
  type PanelScope,
  RECENT_MAX,
} from "../../lib/model-panel";

type Kind = "favorites" | "recent" | "overrides";

/** The storage key of one kind of record. */
export const panelStoreKey = (scope: PanelScope, kind: Kind, base = BASE) => `persona.modelPanel.${base}.${scope}.${kind}`;

const str = (v: unknown): v is string => typeof v === "string" && v.length > 0;

function storedSpeed(o: Record<string, unknown>): string | undefined {
  if (str(o.speed)) return o.speed;
  if (typeof o.fast === "boolean") return o.fast ? "fast" : "standard";
}

function setupOf(v: unknown): PanelConfig | null {
  if (!v || typeof v !== "object") return null;
  const o = v as Record<string, unknown>;
  if (!str(o.provider) || !str(o.model)) return null;
  const speed = storedSpeed(o);
  return { provider: o.provider, model: o.model, ...(isAgyProvider(o.provider) && str(o.machineId) ? { machineId: o.machineId } : {}), ...(str(o.effort) ? { effort: o.effort } : {}), ...(speed ? { speed } : {}) };
}

// What a stored value may be; anything else (an older shape, a hand edit) reads as nothing.
const PARSE: { [K in Kind]: (v: unknown) => unknown } = {
  favorites: (v) => (Array.isArray(v) ? v.flatMap((f) => { const s = setupOf(f); return s && str((f as { uid?: unknown }).uid) ? [{ uid: (f as { uid: string }).uid, ...s }] : []; }) : []),
  recent: (v) => (Array.isArray(v) ? v.flatMap((c) => { const s = setupOf(c); return s ? [s] : []; }).slice(0, RECENT_MAX) : []),
  overrides: (v) => {
    if (!v || typeof v !== "object" || Array.isArray(v)) return {};
    const out: PanelOverrides = {};
    for (const [k, o] of Object.entries(v as Record<string, unknown>)) {
      if (!o || typeof o !== "object") continue;
      const r = o as Record<string, unknown>;
      const e: PanelOverride = {};
      if (str(r.effort)) e.effort = r.effort;
      const speed = storedSpeed(r);
      if (speed) e.speed = speed;
      if (Object.keys(e).length) out[k] = e;
    }
    return out;
  },
};
const EMPTY: { [K in Kind]: unknown } = { favorites: [], recent: [], overrides: {} };

// one parsed value per key, read again only when its text changed (a snapshot must be the same object between changes)
const cache = new Map<string, { raw: string | null; value: unknown }>();
const listeners = new Set<() => void>();
// where changes live while storage can't be written (private mode, quota): until the page reloads; null is a removal
const memory = new Map<string, string | null>();

/** The value kept under `key`, read with `parse`; `empty` when there is none or it can't be read. */
function readKey(key: string, parse: (v: unknown) => unknown, empty: unknown): unknown {
  let raw: string | null = null;
  try {
    const kept = memory.get(key);
    raw = kept !== undefined ? kept : storedValue(key);
  } catch {
    // storage unavailable: nothing kept
  }
  const hit = cache.get(key);
  if (hit && hit.raw === raw) return hit.value;
  let value = empty;
  if (raw) {
    try {
      value = parse(JSON.parse(raw));
    } catch {
      // not JSON: read as nothing, overwritten on the next change
    }
  }
  cache.set(key, { raw, value });
  return value;
}

/** Keeps `raw` under `key` (null: nothing at all), and tells everyone who reads it. */
function writeKey(key: string, raw: string | null): void {
  try {
    if (raw === null) removeStoredValue(key);
    else storeValue(key, raw);
    memory.delete(key);
  } catch {
    memory.set(key, raw);
  }
  listeners.forEach((l) => l());
}

function read<T>(scope: PanelScope, kind: Kind): T {
  return readKey(panelStoreKey(scope, kind), PARSE[kind], EMPTY[kind]) as T;
}

function write(scope: PanelScope, kind: Kind, value: unknown): void {
  writeKey(panelStoreKey(scope, kind), JSON.stringify(value));
}

function subscribe(l: () => void): () => void {
  listeners.add(l);
  if (typeof window !== "undefined") window.addEventListener("storage", l);
  return () => {
    listeners.delete(l);
    if (typeof window !== "undefined") window.removeEventListener("storage", l);
  };
}

/** The records of one scope (read at once, kept in step) and the changes the panel makes to them. */
export function usePanelStore(scope: PanelScope, machineId?: string) {
  const favorites = useSyncExternalStore(subscribe, () => read<PanelFavorite[]>(scope, "favorites"));
  const recent = useSyncExternalStore(subscribe, () => read<PanelConfig[]>(scope, "recent"));
  const overrides = useSyncExternalStore(subscribe, () => read<PanelOverrides>(scope, "overrides"));
  const change = useCallback(<T,>(kind: Kind, f: (now: T) => T) => {
    const now = read<T>(scope, kind);
    const next = f(now);
    if (next !== now) write(scope, kind, next);
  }, [scope]);
  const here = useCallback((config: PanelConfig) => !config.machineId || config.machineId === machineId, [machineId]);
  const scoped = useCallback((config: PanelConfig) => machineId && isAgyProvider(config.provider) ? { ...config, machineId } : config, [machineId]);
  return useMemo(() => ({
    favorites: favorites.filter(here),
    recent: recent.filter(here),
    overrides,
    claimSaved: (config: PanelConfig) => {
      const claim = <Entry extends PanelConfig>(entry: Entry) => sameSetup(entry, config) ? { ...entry, machineId } : entry;
      change<PanelFavorite[]>("favorites", entries => entries.map(claim));
      change<PanelConfig[]>("recent", entries => entries.map(claim));
    },
    addFavorite: (c: PanelConfig) => change<PanelFavorite[]>("favorites", (l) => addFavorite(l, scoped(c), uuid())),
    removeFavorite: (id: string) => change<PanelFavorite[]>("favorites", (l) => removeFavorite(l, id)),
    updateFavorite: (id: string, patch: PanelOverride) => change<PanelFavorite[]>("favorites", (l) => updateFavorite(l, id, patch)),
    pushRecent: (c: PanelConfig) => change<PanelConfig[]>("recent", (l) => pushRecent(l, scoped(c))),
    setOverride: (provider: string, model: string, patch: PanelOverride) => change<PanelOverrides>("overrides", (o) => setOverride(o, provider, model, patch)),
    resetOverride: (provider: string, model: string) => change<PanelOverrides>("overrides", (o) => resetOverride(o, provider, model)),
  }), [favorites, recent, overrides, change, here, scoped]);
}

// ── the user's own model groups (lib/model-group-rules.ts; docs/web/web.md "The user's own groups") ──

/** Their storage key: one list for this hub, which every panel groups by (an Agent's and a Persona chat's alike). */
export const modelGroupRulesKey = (base = BASE) => `persona.modelPanel.${base}.groups`;

const NO_RULES = cleanModelGroupRules([]);

/** The user's own model groups as this browser keeps them for this hub, cleaned (what a list may hold). */
export function modelGroupRules(): readonly ModelGroupRule[] {
  return readKey(modelGroupRulesKey(), cleanModelGroupRules, NO_RULES) as readonly ModelGroupRule[];
}

/** Keeps the whole list, cleaned; an empty one leaves nothing stored. */
export function saveModelGroupRules(next: readonly ModelGroupRule[]): void {
  const clean = cleanModelGroupRules(next);
  writeKey(modelGroupRulesKey(), clean.length ? JSON.stringify(clean) : null);
}

/** The user's own model groups, kept in step with every change, in this tab or another. */
export function useModelGroupRules(): readonly ModelGroupRule[] {
  return useSyncExternalStore(subscribe, modelGroupRules, () => NO_RULES);
}

// ── hidden launchers in this browser for one machine (display-only, never deletes config) ──

/** Storage key for launcher IDs hidden in this browser on one machine. */
export const hiddenLaunchersKey = (scope: PanelScope, machineId: string, base = BASE) =>
  `persona.modelPanel.${base}.${scope}.hiddenLaunchers.${encodeURIComponent(machineId)}`;

const NO_HIDDEN: readonly string[] = [];

function parseHiddenLaunchers(v: unknown): readonly string[] {
  if (!Array.isArray(v)) return NO_HIDDEN;
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of v) {
    if (!str(item) || seen.has(item)) continue;
    seen.add(item);
    out.push(item);
  }
  return out.length ? out : NO_HIDDEN;
}

export function hiddenLaunchers(scope: PanelScope, machineId: string): readonly string[] {
  if (!machineId) return NO_HIDDEN;
  return readKey(hiddenLaunchersKey(scope, machineId), parseHiddenLaunchers, NO_HIDDEN) as readonly string[];
}

function saveHiddenLaunchers(scope: PanelScope, machineId: string, next: readonly string[]): void {
  if (!machineId) return;
  const clean = parseHiddenLaunchers(next);
  writeKey(hiddenLaunchersKey(scope, machineId), clean.length ? JSON.stringify(clean) : null);
}

/** Browser- and machine-scoped hidden launcher IDs for the chat model picker (display-only, restorable). */
export function useHiddenLaunchers(scope: PanelScope, machineId?: string) {
  const id = machineId?.trim() ?? "";
  const hidden = useSyncExternalStore(
    subscribe,
    () => (id ? hiddenLaunchers(scope, id) : NO_HIDDEN),
    () => NO_HIDDEN,
  );
  return useMemo(() => ({
    hidden,
    hide: (providerId: string) => {
      if (!id || !providerId) return;
      const now = hiddenLaunchers(scope, id);
      if (!now.includes(providerId)) saveHiddenLaunchers(scope, id, [...now, providerId]);
    },
    restore: (providerId: string) => {
      if (!id || !providerId) return;
      const now = hiddenLaunchers(scope, id);
      if (now.includes(providerId)) saveHiddenLaunchers(scope, id, now.filter((x) => x !== providerId));
    },
    restoreAll: () => {
      if (!id) return;
      if (hiddenLaunchers(scope, id).length) saveHiddenLaunchers(scope, id, NO_HIDDEN);
    },
  }), [hidden, scope, id]);
}
