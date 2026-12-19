// The hub's counts views, kept as docs/protocol/counts.md and spec/fixtures/counts/views.json specify.
// A view is per hub and manager; a surface draws it only while every manager in its scope has one.
import { BASE } from "./base";
import { feedCacheScope, scopedKey } from "./feed-cache";
import type { CountsView } from "./counts-wire";

export type KeptCountsViews = Record<string, Record<string, CountsView>>;

export interface CountsManager {
  id: string;
  online: boolean;
  installing?: string;
  counts_view?: boolean;
}

export type CountsViewEvent =
  | { event: "arrived"; hub: string; manager: string; view: CountsView }
  | { event: "arrivedEmpty" | "wentOffline" | "leftRoster" | "unavailable"; hub: string; manager: string }
  | { event: "restarted" | "signedOut" | "unsupported"; hub: string };

const object = (value: unknown): value is Record<string, unknown> => !!value && typeof value === "object" && !Array.isArray(value);
const without = (kept: KeptCountsViews, hub: string, manager?: string): KeptCountsViews => {
  if (!kept[hub] || (manager !== undefined && !kept[hub][manager])) return kept;
  const next = { ...kept };
  if (manager === undefined) delete next[hub];
  else {
    next[hub] = { ...next[hub] };
    delete next[hub][manager];
    if (!Object.keys(next[hub]).length) delete next[hub];
  }
  return next;
};

/** Apply one transport event. Null, offline and a hub restart retain the last view; a newer epoch always wins. */
export function reduceCountsViews(kept: KeptCountsViews, event: CountsViewEvent): KeptCountsViews {
  if (event.event === "signedOut" || event.event === "unsupported") return without(kept, event.hub);
  if (event.event === "leftRoster" || event.event === "unavailable") return without(kept, event.hub, event.manager);
  if (event.event !== "arrived") return kept;
  const previous = kept[event.hub]?.[event.manager];
  if (previous && previous.epoch === event.view.epoch && previous.rev >= event.view.rev) return kept;
  return { ...kept, [event.hub]: { ...kept[event.hub], [event.manager]: event.view } };
}

/** A badge for one assistant or every installed assistant. Pending means the roster or a capable manager's first
 *  view is still due. Undefined means this scope cannot supply the count. */
export function agentsNeedsYouCountState(
  kept: KeptCountsViews,
  hub: string,
  features: readonly string[],
  roster: { managers: readonly CountsManager[] } | null,
  manager?: string,
): number | "pending" | undefined {
  if (!features.includes("counts_view")) return undefined;
  if (!roster) return "pending";
  const installed = roster.managers.filter((m) => !m.installing);
  const managers = manager === undefined ? installed : installed.filter((m) => m.id === manager);
  if (!managers.length || (manager !== undefined && managers.length !== 1)) return undefined;
  let total = 0;
  let pending = false;
  for (const m of managers) {
    // An offline manager can only contribute a kept view. An online manager advertises whether it will send one.
    if (m.online && m.counts_view !== true) return undefined;
    const view = kept[hub]?.[m.id];
    if (!view && m.online) {
      pending = true;
      continue;
    }
    const n = view?.counts.agents_needs_you?.n;
    if (n === undefined || !Number.isSafeInteger(n) || n < 0) return undefined;
    total += n;
  }
  return pending ? "pending" : total;
}

/** The canonical number when ready, for callers that already have rows for their local fallback. */
export function agentsNeedsYouCount(...args: Parameters<typeof agentsNeedsYouCountState>): number | undefined {
  const count = agentsNeedsYouCountState(...args);
  return typeof count === "number" ? count : undefined;
}

export function currentCountsHub(): string {
  return `${typeof location === "undefined" ? "local" : location.origin}${BASE}`;
}

/** Validate everything this consumer reads before accepting a socket value or restoring browser storage. */
export function parseCountsView(value: unknown): CountsView | undefined {
  if (!object(value) || typeof value.epoch !== "string" || !value.epoch || !Number.isSafeInteger(value.rev) || (value.rev as number) < 0
    || typeof value.as_of !== "number" || typeof value.build !== "string" || !object(value.counts)) return undefined;
  const agents = value.counts.agents_needs_you;
  if (agents !== undefined && (!object(agents) || !Number.isSafeInteger(agents.n) || (agents.n as number) < 0)) return undefined;
  return value as unknown as CountsView;
}

const storageKey = () => scopedKey(feedCacheScope(), "counts-view-v1");

/** Restored views are scoped to the same hub and credential as the assistant snapshot; malformed entries are dropped. */
export function readCountsViews(): KeptCountsViews {
  try {
    const key = storageKey();
    const value: unknown = key ? JSON.parse(localStorage.getItem(key) ?? "null") : null;
    if (!object(value)) return {};
    const kept: KeptCountsViews = {};
    for (const [hub, managers] of Object.entries(value)) {
      if (!object(managers)) continue;
      for (const [manager, raw] of Object.entries(managers)) {
        const view = parseCountsView(raw);
        if (view) (kept[hub] ??= {})[manager] = view;
      }
    }
    return kept;
  } catch {
    return {};
  }
}

export function writeCountsViews(kept: KeptCountsViews): void {
  try {
    const key = storageKey();
    if (!key) return;
    if (Object.keys(kept).length) localStorage.setItem(key, JSON.stringify(kept));
    else localStorage.removeItem(key);
  } catch {
    // Disabled or full storage only means the next load waits for the hub's views.
  }
}
