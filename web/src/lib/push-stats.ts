// Push grading's daily delivery counts for the Overview chart (PR-D1): GET /api/v1/push/stats/daily?days=7. The hub
// counts delivered pushes as `sent` and every graded-back push as `intercepted`, with the reason split in `by_reason`
// (server/internal/hub/push_grading.go pushDayStats). The answer carries one row per UTC day and manager; the overview
// chart sums the managers into one row per day and splits the intercepts into `held` (everything not the explicit P2
// silent reason: P1 holds, decision gates, dedup, mute, cooldown) and `silenced` (ln_p2_silent, the P2 quiet lane).
// The mapping is arithmetic over the server's own totals; this module adds no grouping or scoring.
import { api } from "./api";

/** One UTC calendar day's counts for one manager, exactly the hub's `pushDayStats` JSON. */
export interface PushDayStatsRow {
  /** 2006-01-02, the day in UTC. */
  date: string;
  /** The manager these counts belong to (absent only if an older hub omits it). */
  manager?: string;
  sent: number;
  intercepted: number;
  /** Reason -> count for the intercepted pushes of that day/manager. */
  by_reason?: Record<string, number>;
}

/** GET /push/stats/daily's envelope. */
export interface PushDailyStatsAnswer {
  /** RFC3339 start of the counted window (UTC midnight `days - 1` days ago). */
  since?: string;
  days: PushDayStatsRow[];
}

/** One UTC day's grading totals, summed across managers and split into the chart's three stacks. */
export interface PushDayTotals {
  date: string;
  /** Delivered pushes. */
  sent: number;
  /** Intercepted pushes that are not the P2 silent lane (held for review, dedup, muted, cooldown …). */
  held: number;
  /** P2 pushes kept silent (`ln_p2_silent`). */
  silenced: number;
  /** All intercepted pushes, `held + silenced`. */
  intercepted: number;
}

/** The reason the grading pipeline marks a P2 notification quiet (kept out of the list and the briefing). */
export const PUSH_REASON_P2_SILENT = "ln_p2_silent";

const count = (v: unknown): number => (typeof v === "number" && Number.isFinite(v) && v > 0 ? Math.floor(v) : 0);

/** Sum one day's per-manager rows into chart totals; `held` is the residual of the authoritative intercepted total. */
export function aggregatePushDays(rows: readonly PushDayStatsRow[]): PushDayTotals[] {
  const byDate = new Map<string, PushDayTotals>();
  for (const row of rows) {
    if (!row || typeof row.date !== "string" || !/^\d{4}-\d{2}-\d{2}$/.test(row.date)) continue;
    const day = byDate.get(row.date) ?? { date: row.date, sent: 0, held: 0, silenced: 0, intercepted: 0 };
    day.sent += count(row.sent);
    day.intercepted += count(row.intercepted);
    day.silenced += count(row.by_reason?.[PUSH_REASON_P2_SILENT]);
    byDate.set(row.date, day);
  }
  return [...byDate.values()]
    .map((day) => ({ ...day, held: Math.max(0, day.intercepted - day.silenced) }))
    .sort((a, b) => a.date.localeCompare(b.date));
}

const UTC_DAY_MS = 86_400_000;

/** The last `days` UTC calendar days, oldest first, zero-filled for days the hub omitted (days with no pushes). */
export function pushDayAxis(totals: readonly PushDayTotals[], days: number, now: Date = new Date()): PushDayTotals[] {
  const n = Math.max(1, Math.min(31, Math.floor(days) || 7));
  const todayUtc = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
  const byDate = new Map(totals.map((day) => [day.date, day]));
  const axis: PushDayTotals[] = [];
  for (let i = n - 1; i >= 0; i--) {
    const date = new Date(todayUtc - i * UTC_DAY_MS).toISOString().slice(0, 10);
    axis.push(byDate.get(date) ?? { date, sent: 0, held: 0, silenced: 0, intercepted: 0 });
  }
  return axis;
}

/**
 * Read the last `days` days of push grading counts and return the filled UTC day axis the chart draws. A bad answer
 * (no `days` array) fails like a failed request so the caller's failure path leaves the chart out.
 */
export async function fetchPushDailyStats(days = 7, signal?: AbortSignal): Promise<PushDayTotals[]> {
  const answer = await api<PushDailyStatsAnswer>(`/push/stats/daily?days=${days}`, signal ? { signal } : {});
  if (!Array.isArray(answer?.days)) throw new Error("push/stats/daily: the answer has no days");
  return pushDayAxis(aggregatePushDays(answer.days), days);
}
