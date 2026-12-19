// Browser-local preferences for the refined chat status line (order & visibility of status groups).
// Persisted in localStorage; unreadable or corrupt storage safely falls back to defaults.
import { useSyncExternalStore } from "react";

export const STATUS_LINE_ITEMS = ["workspace", "context", "speed", "runtime", "quota"] as const;
export type StatusLineItemId = (typeof STATUS_LINE_ITEMS)[number];

export interface StatusLinePrefs {
  readonly order: readonly StatusLineItemId[];
  readonly visible: Readonly<Record<StatusLineItemId, boolean>>;
}

export const STATUS_LINE_PREFS_KEY = "persona.chat.status_line_prefs";

const DEFAULT_VISIBLE: Readonly<Record<StatusLineItemId, boolean>> = {
  workspace: true,
  context: true,
  speed: true,
  runtime: true,
  quota: false,
};

export const DEFAULT_STATUS_LINE_PREFS: StatusLinePrefs = {
  order: STATUS_LINE_ITEMS,
  visible: DEFAULT_VISIBLE,
};

const ITEM_SET = new Set<string>(STATUS_LINE_ITEMS);

function isItemId(value: unknown): value is StatusLineItemId {
  return typeof value === "string" && ITEM_SET.has(value);
}

/** Normalizes arbitrary persisted data into a complete, deduplicated StatusLinePrefs object. */
export function normalizeStatusLinePrefs(raw: unknown): StatusLinePrefs {
  if (!raw || typeof raw !== "object") return DEFAULT_STATUS_LINE_PREFS;
  const obj = raw as { order?: unknown; visible?: unknown };

  const saved = Array.isArray(obj.order) ? obj.order.filter(isItemId) : [];
  const order = [...new Set([...saved, ...STATUS_LINE_ITEMS])];
  const visible = { ...DEFAULT_VISIBLE };
  if (obj.visible && typeof obj.visible === "object") {
    const values = obj.visible as Record<string, unknown>;
    for (const id of STATUS_LINE_ITEMS) {
      if (typeof values[id] === "boolean") visible[id] = values[id];
    }
  }
  const prefs: StatusLinePrefs = { order, visible };
  return isDefaultStatusLinePrefs(prefs) ? DEFAULT_STATUS_LINE_PREFS : prefs;
}

export function isDefaultStatusLinePrefs(prefs: StatusLinePrefs): boolean {
  if (prefs.order.length !== STATUS_LINE_ITEMS.length) return false;
  for (let i = 0; i < STATUS_LINE_ITEMS.length; i++) {
    const id = STATUS_LINE_ITEMS[i];
    if (prefs.order[i] !== id) return false;
    if (prefs.visible[id] !== DEFAULT_VISIBLE[id]) return false;
  }
  return true;
}

export function toggleStatusLineItem(prefs: StatusLinePrefs, id: StatusLineItemId): StatusLinePrefs {
  return normalizeStatusLinePrefs({
    order: prefs.order,
    visible: { ...prefs.visible, [id]: !prefs.visible[id] },
  });
}

/**
 * Moves `id` up or down in `prefs.order`. When `scope` is provided (e.g. the items applicable to the
 * current session), swaps `id` with its nearest neighbor inside `scope` so hidden/inapplicable items
 * never cause a no-op click.
 */
export function moveStatusLineItem(
  prefs: StatusLinePrefs,
  id: StatusLineItemId,
  direction: "up" | "down",
  scope?: readonly StatusLineItemId[],
): StatusLinePrefs {
  const order = [...prefs.order];
  const from = order.indexOf(id);
  if (from < 0) return prefs;

  const allowed = scope ? new Set<StatusLineItemId>(scope) : null;
  const step = direction === "up" ? -1 : 1;
  let to = from + step;
  while (to >= 0 && to < order.length && allowed && !allowed.has(order[to])) {
    to += step;
  }
  if (to < 0 || to >= order.length) return prefs;

  const swapped = order[to];
  order[to] = order[from];
  order[from] = swapped;
  return normalizeStatusLinePrefs({ order, visible: prefs.visible });
}

const listeners = new Set<() => void>();
let cachedRaw: string | null | undefined;
let cachedPrefs: StatusLinePrefs = DEFAULT_STATUS_LINE_PREFS;

export function readStatusLinePrefs(): StatusLinePrefs {
  let raw: string | null;
  try {
    raw = localStorage.getItem(STATUS_LINE_PREFS_KEY);
  } catch {
    return DEFAULT_STATUS_LINE_PREFS;
  }
  if (raw === cachedRaw) return cachedPrefs;
  cachedRaw = raw;
  if (!raw) {
    cachedPrefs = DEFAULT_STATUS_LINE_PREFS;
    return cachedPrefs;
  }
  try {
    cachedPrefs = normalizeStatusLinePrefs(JSON.parse(raw));
  } catch {
    cachedPrefs = DEFAULT_STATUS_LINE_PREFS;
  }
  return cachedPrefs;
}

export function writeStatusLinePrefs(next: StatusLinePrefs): boolean {
  const normalized = normalizeStatusLinePrefs(next);
  const raw = isDefaultStatusLinePrefs(normalized)
    ? null
    : JSON.stringify({ v: 1, order: normalized.order, visible: normalized.visible });
  try {
    if (raw === null) localStorage.removeItem(STATUS_LINE_PREFS_KEY);
    else localStorage.setItem(STATUS_LINE_PREFS_KEY, raw);
    if (localStorage.getItem(STATUS_LINE_PREFS_KEY) !== raw) return false;
  } catch {
    return false;
  }
  cachedRaw = raw;
  cachedPrefs = normalized;
  listeners.forEach((listener) => listener());
  return true;
}

export function resetStatusLinePrefs(): boolean {
  return writeStatusLinePrefs(DEFAULT_STATUS_LINE_PREFS);
}

export function subscribeStatusLinePrefs(listener: () => void): () => void {
  listeners.add(listener);
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === STATUS_LINE_PREFS_KEY) {
      cachedRaw = undefined;
      listener();
    }
  };
  if (typeof window !== "undefined") window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    if (typeof window !== "undefined") window.removeEventListener("storage", onStorage);
  };
}

export function useStatusLinePrefs(): StatusLinePrefs {
  return useSyncExternalStore(subscribeStatusLinePrefs, readStatusLinePrefs, () => DEFAULT_STATUS_LINE_PREFS);
}
