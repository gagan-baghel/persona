import { t } from "../../../i18n";
import type { UIItem } from "../../../lib/extension-ui";
import type { PushDayTotals } from "../../../lib/push-stats";
import type { AttentionMetrics, AttentionWindow } from "./attention-types";

const dayLabel = (date: string) => /^\d{4}-\d{2}-\d{2}$/.test(date) ? date.slice(5).replace("-", "/") : date;
const DAY_MS = 86_400_000;

function emptyWindow(days: 7 | 30, now: Date): AttentionWindow {
  const today = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
  return {
    days,
    since: new Date(today - (days - 1) * DAY_MS).toISOString(),
    until: now.toISOString(),
    sources: {
      interruptions: "unavailable", confirmations: "unavailable", todos: "unavailable",
      decisions: "unavailable", acceptance: "unavailable", reopens: "unavailable", reconcile: "unavailable",
    },
    interruptions: { total: 0, held: 0, silenced: 0 },
    confirmations: { auto_authorized: 0, user_notified: 0 },
    todos: { total_closed: 0, owner_closed: 0, auto_closed: 0, review_closed: 0, other_closed: 0 },
    queue: {
      decision_pending: 0, acceptance_pending: 0, response_samples: 0,
      decision_response_samples: 0, acceptance_response_samples: 0,
    },
    guardrails: {
      auto_close: { available: false, closed: 0, reopened: 0 },
      reconcile: { available: false, proposed: 0, confirmed: 0, dismissed: 0, pending: 0 },
    },
  };
}

function mergePushWindow(window: AttentionWindow, pushes: PushDayTotals[] | null) {
  if (!pushes) {
    window.sources.interruptions = "unavailable";
    window.interruptions = { total: 0, held: 0, silenced: 0 };
    return;
  }
  const days = window.days === 7 ? pushes.slice(-7) : pushes;
  window.interruptions = {
    total: days.reduce((sum, day) => sum + day.intercepted, 0),
    held: days.reduce((sum, day) => sum + day.held, 0),
    silenced: days.reduce((sum, day) => sum + day.silenced, 0),
    daily: days.map((day) => ({ date: day.date, total: day.intercepted, held: day.held, silenced: day.silenced })),
    covered_since: window.days === 30 && days[0] ? `${days[0].date}T00:00:00.000Z` : window.since,
  };
  window.sources.interruptions = window.days === 30 ? "partial" : "available";
}

/** Combine independent manager and hub answers without ever inventing unavailable business data. */
export function combineAttentionMetrics(manager: AttentionMetrics | null, pushes: PushDayTotals[] | null, now = new Date()): AttentionMetrics | null {
  if (!manager && !pushes) return null;
  const answer = manager ? structuredClone(manager) : {
    generated_at: now.toISOString(),
    window_7d: emptyWindow(7, now),
    window_30d: emptyWindow(30, now),
  };
  mergePushWindow(answer.window_7d, pushes);
  mergePushWindow(answer.window_30d, pushes);
  return answer;
}

export function interruptionsChart(window: AttentionWindow): UIItem | null {
  const days = window.interruptions.daily ?? [];
  if (window.sources.interruptions === "unavailable" || !days.length || window.interruptions.total === 0) return null;
  const points = (pick: (day: (typeof days)[number]) => number) => days.map((day) => ({ label: dayLabel(day.date), value: pick(day) }));
  return {
    type: "chart",
    kind: "bar",
    stacked: true,
    title: t("overview-attention.chart_interruptions"),
    detail: t("overview-attention.chart_interruptions_detail"),
    series: [
      { name: t("overview-attention.held"), points: points((day) => day.held) },
      { name: t("overview-attention.silenced"), points: points((day) => day.silenced) },
    ],
  };
}

export function closuresChart(window: AttentionWindow): UIItem | null {
  if (window.sources.todos === "unavailable" || window.todos.total_closed === 0) return null;
  return {
    type: "chart",
    kind: "bar",
    title: t("overview-attention.chart_closures"),
    detail: t("overview-attention.chart_closures_detail", { other: window.todos.other_closed }),
    series: [{
      name: t("overview-attention.chart_closures"),
      points: [
        { label: t("overview-attention.owner"), value: window.todos.owner_closed },
        { label: t("overview-attention.auto"), value: window.todos.auto_closed },
        { label: t("overview-attention.review"), value: window.todos.review_closed },
      ],
    }],
  };
}

export function decisionAgeChart(window: AttentionWindow): UIItem | null {
  const buckets = window.queue.age_buckets ?? [];
  if (!buckets.length || buckets.every((bucket) => bucket.total === 0)) return null;
  const labels: Record<string, string> = {
    lt_1d: t("overview-attention.age_lt_1d"),
    d1_7: t("overview-attention.age_d1_7"),
    d7_30: t("overview-attention.age_d7_30"),
    gt_30d: t("overview-attention.age_gt_30d"),
  };
  const points = (pick: (bucket: (typeof buckets)[number]) => number) => buckets.map((bucket) => ({ label: labels[bucket.key] ?? bucket.key, value: pick(bucket) }));
  return {
    type: "chart",
    kind: "bar",
    stacked: true,
    title: t("overview-attention.chart_age"),
    detail: t("overview-attention.chart_age_detail"),
    series: [
      { name: t("overview-attention.decisions"), points: points((bucket) => bucket.decision) },
      { name: t("overview-attention.acceptance"), points: points((bucket) => bucket.acceptance) },
    ],
  };
}

export function percent(rate: number | undefined): string {
  return rate === undefined ? "—" : `${Math.round(rate * 100)}%`;
}

export function responseDuration(seconds: number | undefined, samples: number): string {
  if (!samples || seconds === undefined) return "—";
  if (seconds < 60) return t("overview-attention.duration_seconds", { value: Math.max(0, Math.round(seconds)) });
  if (seconds < 3600) return t("overview-attention.duration_minutes", { value: Math.round(seconds / 60) });
  if (seconds < 86_400) return t("overview-attention.duration_hours", { value: Math.round(seconds / 3600) });
  return t("overview-attention.duration_days", { value: Math.round(seconds / 86_400) });
}

export function primarySourcesUnavailable(window: AttentionWindow): boolean {
  const primary = [window.sources.interruptions, window.sources.confirmations, window.sources.todos, window.sources.decisions, window.sources.acceptance, window.sources.reopens];
  return primary.every((state) => state !== "available" && state !== "partial");
}

export function hasPartialPrimarySource(window: AttentionWindow): boolean {
  return window.sources.interruptions === "unavailable" || [window.sources.confirmations, window.sources.todos, window.sources.decisions, window.sources.acceptance, window.sources.reopens]
    .some((state) => state !== "available");
}
