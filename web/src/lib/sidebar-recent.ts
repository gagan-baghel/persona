// How many chats the sidebar's Persona chats › Recent lists (#5146): the count is a setting (Settings › General ›
// Appearance), and each Show more adds that many again until none are left. Both live in this browser only, as the
// text size does, so a reload keeps what was open. (⌘K's list of opened chats is lib/recent-chats.ts, not this.)
// The default is 5 (#6228): one screenful under the main chat and 常驻, the same number iOS and Android list; the rest
// are one tap away in All chats. A value stored before this change keeps working, so an explicit choice is never reset.
import { useSyncExternalStore } from "react";

export const RECENT_COUNTS = [5, 10, 15, 25] as const;
export const RECENT_DEFAULT = 5;
const COUNT_KEY = "persona.sidebar-recent";
const MORE_KEY = "persona.sidebar-recent.more";

const listeners = new Set<() => void>();
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};

function read(key: string): number {
  try {
    return Number(localStorage.getItem(key) ?? NaN);
  } catch {
    return NaN;
  }
}
function write(key: string, value: number | null) {
  try {
    if (value === null) localStorage.removeItem(key);
    else localStorage.setItem(key, String(value));
  } catch {
    // not kept: the next page starts with the default
  }
  listeners.forEach((l) => l());
}

/** The setting: how many Recent lists before any Show more. */
export function recentCount(): number {
  const n = read(COUNT_KEY);
  return (RECENT_COUNTS as readonly number[]).includes(n) ? n : RECENT_DEFAULT;
}
/** How many times Show more was pressed since the last Show less. */
export function recentMore(): number {
  const n = read(MORE_KEY);
  return Number.isInteger(n) && n > 0 ? n : 0;
}

/** Recent's rows (#28535): the first `n` of `list` that `always` leaves out, and every one it keeps wherever it sits
 *  (the sidebar's chats that are working or hold an unread reply), in the list's own order. Those take none of the
 *  `n` places, so with none of them the rows are the first `n`, as before; each row is in `list` once, so it counts once. */
export function recentRows<T>(list: readonly T[], n: number, always: (x: T) => boolean): T[] {
  let ordinary = 0;
  return list.filter((x) => always(x) || ordinary++ < n);
}

/** What Recent shows outside its count (#28535): a chat waiting on you (等你回复, a subgroup above Recent), one at work, one
 *  holding an unread reply. Together they show at most ALWAYS_SHOWN_CAP before a row folds the rest away. */
export type AlwaysKind = "waiting" | "running" | "unread";
export const ALWAYS_SHOWN_CAP = 12;

export type RecentPlan<T> = {
  /** 等你回复's rows, drawn above Recent. */
  waiting: T[];
  /** Recent's rows: its running and unread chats still shown, and the first `n` of the others. */
  recent: T[];
  /** How many of each kind the cap folds away (counted the same while they are shown: the row then offers Show less). */
  folded: Record<AlwaysKind, number>;
  /** Where the fold row goes: under 等你回复 when the cap reaches into it, else at the end of Recent; null: nothing to fold. */
  foldAt: "waiting" | "recent" | null;
};

/** Recent's rows and 等你回复's (#28535). The cap's places go to 等你回复 first, then to the running and unread chats in
 *  the list's order; what is past it folds away (`open`: shown all the same) and takes none of the `n` places either.
 *  When `separateWaiting` is false (the waiting subgroup is hidden by UI placements), waiting chats stay in `recent` as
 *  always-shown rows so needs-you items remain visible and counted. */
export function planRecent<T>(
  list: readonly T[],
  n: number,
  cap: number,
  kindOf: (x: T) => AlwaysKind | undefined,
  open: boolean,
  separateWaiting = true,
): RecentPlan<T> {
  const waiting = separateWaiting ? list.filter((x) => kindOf(x) === "waiting") : [];
  const rest = separateWaiting ? list.filter((x) => kindOf(x) !== "waiting") : list;
  const over = [...waiting, ...rest.filter((x) => kindOf(x) !== undefined)].slice(cap);
  const folded: Record<AlwaysKind, number> = { waiting: 0, running: 0, unread: 0 };
  for (const x of over) folded[kindOf(x)!]++;
  const hidden = new Set(open ? [] : over);
  return {
    waiting: waiting.filter((x) => !hidden.has(x)),
    recent: recentRows(rest.filter((x) => !hidden.has(x)), n, (x) => kindOf(x) !== undefined),
    folded,
    foldAt: over.length === 0 ? null : waiting.length > cap ? "waiting" : "recent",
  };
}

export const setRecentCount = (n: number) => write(COUNT_KEY, n === RECENT_DEFAULT ? null : n);
export const setRecentMore = (n: number) => write(MORE_KEY, n > 0 ? n : null);
export const useRecentCount = () => useSyncExternalStore(subscribe, recentCount);
export const useRecentMore = () => useSyncExternalStore(subscribe, recentMore);
