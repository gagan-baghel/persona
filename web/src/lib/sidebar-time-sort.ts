// Opt-in Directions activity sorting and stabilized time-bucketed sidebar sorting (#31791, #31929).
// Stored in localStorage in this browser only, synchronized across tabs via the `storage` event, and removed when at
// defaults (Directions order = "manual", stabilized time sorting = "off").
import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { timeMs } from "./times";

// ── Directions ordering preference ──────────────────────────────────────────

export const DIRECTIONS_ORDER_KEY = "persona.sidebar-directions-order";
export const DIRECTIONS_ORDER_OPTIONS = ["manual", "recent"] as const;
export type DirectionsOrder = (typeof DIRECTIONS_ORDER_OPTIONS)[number];
export const DIRECTIONS_ORDER_DEFAULT: DirectionsOrder = "manual";

export function parseDirectionsOrder(raw: string | null): DirectionsOrder {
  return raw === "recent" ? "recent" : DIRECTIONS_ORDER_DEFAULT;
}

const directionsOrderListeners = new Set<() => void>();
let directionsOrderCached: { raw: string | null; value: DirectionsOrder } = {
  raw: null,
  value: DIRECTIONS_ORDER_DEFAULT,
};
let directionsOrderVolatile: DirectionsOrder | null = null;

const notifyDirectionsOrder = () => directionsOrderListeners.forEach((l) => l());
const subscribeDirectionsOrder = (l: () => void) => {
  directionsOrderListeners.add(l);
  return () => void directionsOrderListeners.delete(l);
};

export function getDirectionsOrder(): DirectionsOrder {
  if (directionsOrderVolatile !== null) return directionsOrderVolatile;
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(DIRECTIONS_ORDER_KEY);
  } catch {
    // storage blocked: default
  }
  if (raw !== directionsOrderCached.raw) {
    directionsOrderCached = { raw, value: parseDirectionsOrder(raw) };
  }
  return directionsOrderCached.value;
}

export function setDirectionsOrder(order: DirectionsOrder): void {
  const normalized: DirectionsOrder = order === "recent" ? "recent" : DIRECTIONS_ORDER_DEFAULT;
  const raw = normalized === DIRECTIONS_ORDER_DEFAULT ? null : normalized;
  try {
    if (raw !== null) localStorage.setItem(DIRECTIONS_ORDER_KEY, raw);
    else localStorage.removeItem(DIRECTIONS_ORDER_KEY);
    directionsOrderVolatile = null;
  } catch {
    directionsOrderVolatile = normalized;
  }
  directionsOrderCached = { raw, value: normalized };
  notifyDirectionsOrder();
}

export function resetDirectionsOrder(): DirectionsOrder {
  const before = getDirectionsOrder();
  setDirectionsOrder(DIRECTIONS_ORDER_DEFAULT);
  return before;
}

export function useDirectionsOrder(): DirectionsOrder {
  return useSyncExternalStore(subscribeDirectionsOrder, getDirectionsOrder, () => DIRECTIONS_ORDER_DEFAULT);
}

// ── Stabilized time-bucketed sorting preference ─────────────────────────────

export const TIME_SORT_KEY = "persona.sidebar-time-sort";

export const TIME_SORT_MODES = ["off", "minute", "hour", "day"] as const;
export type SidebarTimeSortMode = (typeof TIME_SORT_MODES)[number];
export type TimeSortBucket = Exclude<SidebarTimeSortMode, "off">;
export const TIME_SORT_DEFAULT: SidebarTimeSortMode = "off";

/**
 * Bucket-matched internal coalescing windows for cross-bucket reorders:
 * - `minute`: coalesce on a 60s cadence (at most one reorder per minute).
 * - `hour`: settle cross-hour / woken-chat updates after a short 15s burst-coalescing window.
 * - `day`: settle cross-day / woken-chat updates after a short 5s burst-coalescing window.
 */
export const TIME_SORT_DEBOUNCE_MS: Readonly<Record<TimeSortBucket, number>> = Object.freeze({
  minute: 60_000,
  hour: 15_000,
  day: 5_000,
});

export function isDefaultTimeSort(mode: SidebarTimeSortMode): boolean {
  return mode === TIME_SORT_DEFAULT;
}

function isTimeSortBucket(value: unknown): value is TimeSortBucket {
  return value === "minute" || value === "hour" || value === "day";
}

function normalizeTimeSortMode(value: unknown): SidebarTimeSortMode {
  return isTimeSortBucket(value) ? value : TIME_SORT_DEFAULT;
}

/**
 * Parses current (`"minute" | "hour" | "day"`) and legacy JSON (`{ enabled, bucket, refresh }`) localStorage values:
 * - Legacy `{ enabled: false, ... }` -> `"off"`
 * - Legacy `{ enabled: true, bucket: "day" | "hour" | "minute", ... }` -> matching mode
 * - Legacy `{ enabled: true, bucket: "exact", ... }` -> `"minute"`
 * - Legacy `{ enabled: true }` (omitted default bucket) -> `"hour"`
 */
export function parseTimeSortMode(raw: string | null): SidebarTimeSortMode {
  if (!raw) return TIME_SORT_DEFAULT;
  const trimmed = raw.trim();
  if (isTimeSortBucket(trimmed)) return trimmed;
  if (trimmed === TIME_SORT_DEFAULT) return TIME_SORT_DEFAULT;
  try {
    const parsed = JSON.parse(trimmed) as unknown;
    if (typeof parsed === "string") return normalizeTimeSortMode(parsed);
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return TIME_SORT_DEFAULT;
    const record = parsed as Record<string, unknown>;
    if (record.enabled !== true) return TIME_SORT_DEFAULT;
    if (isTimeSortBucket(record.bucket)) return record.bucket;
    if (record.bucket === "exact") return "minute";
    return "hour";
  } catch {
    return TIME_SORT_DEFAULT;
  }
}

export function serializeTimeSortMode(mode: SidebarTimeSortMode): string | null {
  return isTimeSortBucket(mode) ? mode : null;
}

const timeSortListeners = new Set<() => void>();
let timeSortCached: { raw: string | null; value: SidebarTimeSortMode } = {
  raw: null,
  value: TIME_SORT_DEFAULT,
};
let timeSortVolatile: SidebarTimeSortMode | null = null;

const notifyTimeSort = () => timeSortListeners.forEach((l) => l());
const subscribeTimeSort = (l: () => void) => {
  timeSortListeners.add(l);
  return () => void timeSortListeners.delete(l);
};

export function getSidebarTimeSort(): SidebarTimeSortMode {
  if (timeSortVolatile !== null) return timeSortVolatile;
  let raw: string | null = null;
  try {
    raw = localStorage.getItem(TIME_SORT_KEY);
  } catch {
    // storage blocked: default
  }
  if (raw !== timeSortCached.raw) {
    timeSortCached = { raw, value: parseTimeSortMode(raw) };
  }
  return timeSortCached.value;
}

export function setSidebarTimeSort(mode: SidebarTimeSortMode): void {
  const normalized = normalizeTimeSortMode(mode);
  const raw = serializeTimeSortMode(normalized);
  try {
    if (raw !== null) localStorage.setItem(TIME_SORT_KEY, raw);
    else localStorage.removeItem(TIME_SORT_KEY);
    timeSortVolatile = null;
  } catch {
    timeSortVolatile = normalized;
  }
  const changed = timeSortCached.value !== normalized || timeSortCached.raw !== raw;
  timeSortCached = { raw, value: normalized };
  if (changed) notifyTimeSort();
}

export function resetSidebarTimeSort(): SidebarTimeSortMode {
  const before = getSidebarTimeSort();
  setSidebarTimeSort(TIME_SORT_DEFAULT);
  return before;
}

export function useSidebarTimeSort(): SidebarTimeSortMode {
  return useSyncExternalStore(subscribeTimeSort, getSidebarTimeSort, () => TIME_SORT_DEFAULT);
}

// Sync preferences across browser tabs (including storage.clear(), where e.key === null).
if (typeof window !== "undefined") {
  window.addEventListener("storage", (e) => {
    if (e.key === null || e.key === DIRECTIONS_ORDER_KEY) {
      directionsOrderVolatile = null;
      directionsOrderCached = { raw: null, value: DIRECTIONS_ORDER_DEFAULT };
      notifyDirectionsOrder();
    }
    if (e.key === null || e.key === TIME_SORT_KEY) {
      timeSortVolatile = null;
      timeSortCached = { raw: null, value: TIME_SORT_DEFAULT };
      notifyTimeSort();
    }
  });
}

// ── Pure time-bucketing & stable intra-bucket ordering ──────────────────────

export function toTimeMs(at: string | number | null | undefined): number {
  if (typeof at === "number") return Number.isFinite(at) && at > 0 ? at : 0;
  return timeMs(at);
}

/** Quantizes a timestamp to the start of its time bucket (in epoch ms); 0 for missing/invalid timestamps. */
export function timeBucketMs(at: string | number | null | undefined, bucket: TimeSortBucket): number {
  const ms = toTimeMs(at);
  if (ms <= 0) return 0;
  if (bucket === "minute") return Math.floor(ms / 60_000) * 60_000;
  if (bucket === "hour") return Math.floor(ms / 3_600_000) * 3_600_000;
  const local = new Date(ms);
  local.setHours(0, 0, 0, 0);
  return local.getTime();
}

export type StabilizedTimeKey = {
  id: string;
  timeMs: number;
};

/**
 * Strict weak-ordering comparator for time-bucketed lists:
 * 1. Newer time buckets come first (`bucketMs` descending).
 * 2. Within the same bucket:
 *    - Existing items keep their previous relative order (`prevOrder` ascending), preventing concurrent updates from swapping rows.
 *    - Newly entering items slot cleanly at the top of their bucket (newest exact `timeMs` first) without jittering existing siblings.
 * 3. Deterministic tie-break by `id`.
 */
export function compareStabilizedItems(
  a: StabilizedTimeKey,
  b: StabilizedTimeKey,
  bucket: TimeSortBucket,
  prevOrder: ReadonlyMap<string, number>,
): number {
  const bucketA = timeBucketMs(a.timeMs, bucket);
  const bucketB = timeBucketMs(b.timeMs, bucket);
  if (bucketB !== bucketA) return bucketB - bucketA;

  const prevA = prevOrder.get(a.id);
  const prevB = prevOrder.get(b.id);
  if (prevA !== undefined && prevB !== undefined) {
    if (prevA !== prevB) return prevA - prevB;
  } else if (prevA === undefined && prevB !== undefined) {
    return -1;
  } else if (prevA !== undefined && prevB === undefined) {
    return 1;
  } else if (b.timeMs !== a.timeMs) {
    return b.timeMs - a.timeMs;
  }

  return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
}

/** Sorts `items` into a new array using bucketed timestamps and intra-bucket stability from `prevOrder`. */
export function sortStabilizedByTime<T>(
  items: readonly T[],
  idOf: (item: T) => string,
  timeOf: (item: T) => string | number | null | undefined,
  bucket: TimeSortBucket,
  prevOrder: ReadonlyMap<string, number>,
): T[] {
  return items
    .map((item) => ({ item, id: idOf(item), timeMs: toTimeMs(timeOf(item)) }))
    .sort((a, b) => compareStabilizedItems(a, b, bucket, prevOrder))
    .map(({ item }) => item);
}

// ── Shared bucket-matched debounce & snapshot hooks ─────────────────────────

const EMPTY_ORDER: ReadonlyMap<string, number> = new Map();

export type StabilizedTimeOrderOptions = {
  mode: SidebarTimeSortMode;
  frozen: boolean;
};

export type StabilizedTimeSnapshot<T> = {
  active: boolean;
  bucket: TimeSortBucket | null;
  snapshotKey: string;
  prevOrder: ReadonlyMap<string, number>;
  timeMsOf: (item: T) => number;
  compare: (a: T, b: T) => number;
  noteOrder: (ids: readonly string[]) => void;
};

/**
 * Shared snapshot controller for stabilized time-ordered sidebar lists.
 * - Items within the same bucket never swap relative order and never arm timers.
 * - Cross-bucket updates coalesce over `TIME_SORT_DEBOUNCE_MS[bucket]` (60s minute, 15s hour, 5s day).
 * - Hover/focus hold (`frozen`) pauses committing any reorder until released.
 * - Newly arriving items appear immediately without moving existing siblings.
 */
export function useStabilizedTimeSnapshot<T>(
  items: readonly T[],
  idOf: (item: T) => string,
  timeOf: (item: T) => string | number | null | undefined,
  opts: StabilizedTimeOrderOptions,
): StabilizedTimeSnapshot<T> {
  const { mode, frozen } = opts;
  const active = mode !== "off";
  const bucket: TimeSortBucket | null = active ? mode : null;
  const [commitTick, setCommitTick] = useState(0);
  const snapshotKey = active ? `${mode}:${commitTick}` : "off";

  const lastOrderRef = useRef<readonly string[]>([]);
  const stateRef = useRef<{
    key: string;
    times: Map<string, number>;
    prevOrder: ReadonlyMap<string, number>;
  }>({
    key: "off",
    times: new Map(),
    prevOrder: EMPTY_ORDER,
  });

  const timerRef = useRef<number | null>(null);
  const pendingFlushRef = useRef(false);
  const frozenRef = useRef(frozen);
  frozenRef.current = frozen;

  const clearTimer = () => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  let hasCrossBucketChange = false;
  if (!active || !bucket) {
    if (stateRef.current.key !== "off") {
      stateRef.current = { key: "off", times: new Map(), prevOrder: EMPTY_ORDER };
      lastOrderRef.current = [];
    }
  } else {
    const needsCapture = stateRef.current.key !== snapshotKey
      || (stateRef.current.times.size === 0 && items.length > 0);
    if (needsCapture) {
      const prevOrder = stateRef.current.key !== "off" && lastOrderRef.current.length > 0
        ? new Map(lastOrderRef.current.map((id, i) => [id, i]))
        : EMPTY_ORDER;
      const times = new Map<string, number>();
      for (const item of items) times.set(idOf(item), toTimeMs(timeOf(item)));
      stateRef.current = { key: snapshotKey, times, prevOrder };
    } else {
      for (const item of items) {
        const id = idOf(item);
        const liveMs = toTimeMs(timeOf(item));
        const cachedMs = stateRef.current.times.get(id);
        if (cachedMs === undefined) {
          // Newly arriving items appear immediately in their bucket without disturbing existing siblings.
          if (!frozen) stateRef.current.times.set(id, liveMs);
        } else if (timeBucketMs(liveMs, bucket) !== timeBucketMs(cachedMs, bucket)) {
          hasCrossBucketChange = true;
        }
      }
    }
  }

  useEffect(() => {
    clearTimer();
    pendingFlushRef.current = false;
    return () => {
      clearTimer();
      pendingFlushRef.current = false;
    };
  }, [mode]);

  useEffect(() => {
    if (!active || !bucket || !hasCrossBucketChange) {
      clearTimer();
      pendingFlushRef.current = false;
      return;
    }
    if (timerRef.current !== null || pendingFlushRef.current) return;
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      if (frozenRef.current) {
        pendingFlushRef.current = true;
        return;
      }
      setCommitTick((n) => n + 1);
    }, TIME_SORT_DEBOUNCE_MS[bucket]);
  }, [active, bucket, hasCrossBucketChange, snapshotKey]);

  useEffect(() => {
    if (!active || frozen || !pendingFlushRef.current) return;
    pendingFlushRef.current = false;
    setCommitTick((n) => n + 1);
  }, [active, frozen]);

  const noteOrder = useMemo(
    () => (ids: readonly string[]) => {
      lastOrderRef.current = ids;
    },
    [],
  );

  const { times, prevOrder } = stateRef.current;
  const idRef = useRef(idOf);
  const timeRef = useRef(timeOf);
  idRef.current = idOf;
  timeRef.current = timeOf;

  return useMemo(() => {
    const timeMsOf = (item: T): number => {
      if (!active) return toTimeMs(timeRef.current(item));
      const id = idRef.current(item);
      const cached = times.get(id);
      return cached !== undefined ? cached : toTimeMs(timeRef.current(item));
    };
    const compare = (a: T, b: T): number => {
      if (!bucket) return toTimeMs(timeRef.current(b)) - toTimeMs(timeRef.current(a));
      return compareStabilizedItems(
        { id: idRef.current(a), timeMs: timeMsOf(a) },
        { id: idRef.current(b), timeMs: timeMsOf(b) },
        bucket,
        prevOrder,
      );
    };
    return {
      active,
      bucket,
      snapshotKey,
      prevOrder,
      timeMsOf,
      compare,
      noteOrder,
    };
  }, [active, bucket, snapshotKey, times, prevOrder, noteOrder]);
}

/**
 * Convenience hook that returns `items` sorted by stabilized time buckets when `opts.mode !== "off"`,
 * and records the committed relative order for stable intra-bucket tie-breaking on subsequent commits.
 */
export function useStabilizedTimeOrder<T>(
  items: readonly T[],
  idOf: (item: T) => string,
  timeOf: (item: T) => string | number | null | undefined,
  opts: StabilizedTimeOrderOptions,
): readonly T[] {
  const snapshot = useStabilizedTimeSnapshot(items, idOf, timeOf, opts);
  const idRef = useRef(idOf);
  idRef.current = idOf;

  const sorted = useMemo(() => {
    if (!snapshot.active || !snapshot.bucket) return items;
    const activeBucket = snapshot.bucket;
    return items
      .map((item) => ({ item, id: idRef.current(item), timeMs: snapshot.timeMsOf(item) }))
      .sort((a, b) => compareStabilizedItems(a, b, activeBucket, snapshot.prevOrder))
      .map(({ item }) => item);
  }, [items, snapshot]);

  useLayoutEffect(() => {
    if (!snapshot.active) return;
    snapshot.noteOrder(sorted.map((item) => idRef.current(item)));
  }, [sorted, snapshot]);

  return sorted;
}
