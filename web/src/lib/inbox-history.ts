// How the Inbox History tab lays its records out as compact rows (#23235): each record's tone (the icon tile's color:
// success green, failure red, a notice blue, the rest neutral), consecutive routine successes of one scheduled task
// merged into one row that opens in place, and the days before today each under a date heading of its own. What the
// rows say comes from lib/notifications-timeline.ts; this only arranges it, so it never counts or judges a record.
import type { UnifiedNotificationItem } from "./notifications-timeline";

export type HistoryTone = "ok" | "failed" | "notice" | "neutral";

/** The icon tile's color: a scheduled run by how it went, a notice blue, an answered card or decision green when it
 *  went ahead and neutral when it was declined, dropped or ran out. */
export function historyTone(item: UnifiedNotificationItem): HistoryTone {
  switch (item.kind) {
    case "routine_push":
      return item.runStatus === "failed" ? "failed" : item.runStatus === "ok" ? "ok" : "neutral";
    case "notify_user":
      return "notice";
    default:
      switch (item.outcomeKind) {
        case "answered":
        case "answered_by_assistant":
        case "allowed":
        case "accepted":
        case "done":
        case "resolved":
          return "ok";
        default:
          return "neutral";
      }
  }
}

/** One line of the list: a record, or a run of a scheduled task's routine successes (two or more, newest first). */
export type HistoryEntry = { kind: "row"; item: UnifiedNotificationItem } | { kind: "run"; id: string; items: UnifiedNotificationItem[] };

/** The scheduled task a routine success belongs to, or "" when the record is not one: a held or failed run, a notice,
 *  a card all stand on their own. */
function routineSuccess(item: UnifiedNotificationItem): string {
  if (item.kind !== "routine_push" || item.runStatus !== "ok" || item.held) return "";
  return item.sourceLabel?.trim() || item.title.trim();
}

/** `items` (newest first) with each run of two or more consecutive routine successes of one task as one entry. */
export function mergeRoutineRuns(items: readonly UnifiedNotificationItem[]): HistoryEntry[] {
  const out: HistoryEntry[] = [];
  for (let i = 0; i < items.length; ) {
    const task = routineSuccess(items[i]);
    let j = i + 1;
    if (task) while (j < items.length && routineSuccess(items[j]) === task) j++;
    if (j - i >= 2) out.push({ kind: "run", id: `run:${items[i].id}`, items: items.slice(i, j) });
    else out.push({ kind: "row", item: items[i] });
    i = j;
  }
  return out;
}

/** When an entry happened: its newest record's time. */
export const entryAt = (e: HistoryEntry): string => (e.kind === "row" ? e.item.at : e.items[0].at);

/** The local calendar day of a time, "" when it has none. */
function dayOf(at: string): string {
  const ms = Date.parse(at);
  if (!Number.isFinite(ms)) return "";
  const d = new Date(ms);
  return `${d.getFullYear()}-${d.getMonth() + 1}-${d.getDate()}`;
}

/** The entries split by local calendar day, newest first: today's first, then each earlier day. Every day carries a
 *  heading — today's is named, an earlier day's is its date (the view writes the words) — and `today` also says which
 *  rows write how long ago: today's do, an earlier day's leave the time to its heading and the hover text (P1 of the
 *  2026-12-06 redesign). An entry without a time stays with the day before it. */
export function historyDays(entries: readonly HistoryEntry[], now: number): { day: string; at: string; today: boolean; entries: HistoryEntry[] }[] {
  const today = dayOf(new Date(now).toISOString());
  const out: { day: string; at: string; today: boolean; entries: HistoryEntry[] }[] = [];
  for (const e of entries) {
    const at = entryAt(e);
    const day = dayOf(at) || out.at(-1)?.day || today;
    const last = out.at(-1);
    if (last && last.day === day) last.entries.push(e);
    else out.push({ day, at, today: day === today, entries: [e] });
  }
  return out;
}

/** The entries that hold `id`: a run holding the record a link names opens by itself. */
export function runHolding(entries: readonly HistoryEntry[], id: string | undefined): string | undefined {
  if (!id) return undefined;
  return entries.find((e): e is Extract<HistoryEntry, { kind: "run" }> => e.kind === "run" && e.items.some((i) => i.id === id))?.id;
}
