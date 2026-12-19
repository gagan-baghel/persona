import { describe, expect, it } from "vitest";
import { t } from "../../../i18n";
import { closuresChart, combineAttentionMetrics, decisionAgeChart, interruptionsChart, percent, primarySourcesUnavailable, responseDuration } from "./attention-model";
import type { AttentionMetrics, AttentionWindow } from "./attention-types";
import type { PushDayTotals } from "../../../lib/push-stats";

const window: AttentionWindow = {
  days: 7,
  since: "2026-11-29T00:00:00Z",
  until: "2026-12-05T12:00:00Z",
  sources: { interruptions: "available", confirmations: "available", todos: "available", decisions: "available", acceptance: "available", reopens: "available", reconcile: "available" },
  interruptions: {
    total: 3, held: 2, silenced: 1,
    daily: [
      { date: "2026-12-04", total: 1, held: 1, silenced: 0 },
      { date: "2026-12-05", total: 2, held: 1, silenced: 1 },
    ],
  },
  confirmations: { auto_authorized: 4, user_notified: 2 },
  todos: { total_closed: 9, owner_closed: 4, auto_closed: 3, review_closed: 1, other_closed: 1 },
  queue: {
    decision_pending: 2, acceptance_pending: 1,
    age_buckets: [
      { key: "lt_1d", decision: 1, acceptance: 0, total: 1 },
      { key: "d1_7", decision: 0, acceptance: 1, total: 1 },
      { key: "d7_30", decision: 1, acceptance: 0, total: 1 },
      { key: "gt_30d", decision: 0, acceptance: 0, total: 0 },
    ],
    response_samples: 2, median_response_seconds: 3600,
    decision_response_samples: 1, median_decision_response_seconds: 1800,
    acceptance_response_samples: 1, median_acceptance_response_seconds: 5400,
  },
  guardrails: {
    auto_close: { available: true, closed: 4, reopened: 1, reopen_rate: 0.25 },
    reconcile: { available: true, proposed: 4, confirmed: 2, dismissed: 1, pending: 1, dismissal_rate: 1 / 3 },
  },
};

describe("attention chart specs", () => {
  it("maps held/silenced trends, closure comparisons and queue ages", () => {
    const interruptions = interruptionsChart(window);
    expect(interruptions?.kind).toBe("bar");
    expect(interruptions?.stacked).toBe(true);
    expect(interruptions?.series?.map((s) => s.points)).toEqual([
      [{ label: "12/04", value: 1 }, { label: "12/05", value: 1 }],
      [{ label: "12/04", value: 0 }, { label: "12/05", value: 1 }],
    ]);
    expect(closuresChart(window)?.series?.[0]?.points).toEqual([
      { label: t("overview-attention.owner"), value: 4 },
      { label: t("overview-attention.auto"), value: 3 },
      { label: t("overview-attention.review"), value: 1 },
    ]);
    const ages = decisionAgeChart(window);
    expect(ages?.series?.map((s) => s.points.map((p) => p.value))).toEqual([[1, 0, 1, 0], [0, 1, 0, 0]]);
  });

  it("does not turn unavailable or empty sources into zero charts", () => {
    const missing = structuredClone(window);
    missing.sources.interruptions = "unavailable";
    missing.interruptions = { total: 0, held: 0, silenced: 0 };
    missing.sources.todos = "unavailable";
    missing.todos.total_closed = 0;
    missing.queue.age_buckets = [];
    expect(interruptionsChart(missing)).toBeNull();
    expect(closuresChart(missing)).toBeNull();
    expect(decisionAgeChart(missing)).toBeNull();
    expect(primarySourcesUnavailable({ ...missing, sources: { interruptions: "unavailable" } })).toBe(true);
  });

  it("merges independent hub push days without masking manager availability", () => {
    const manager: AttentionMetrics = {
      generated_at: "2026-12-05T12:00:00Z",
      window_7d: structuredClone(window),
      window_30d: { ...structuredClone(window), days: 30 },
    };
    const pushes: PushDayTotals[] = Array.from({ length: 14 }, (_, i) => ({
      date: `2026-11-${String(22 + i).padStart(2, "0")}`,
      sent: 0, held: 1, silenced: i === 13 ? 2 : 0, intercepted: i === 13 ? 3 : 1,
    }));
    // Use real ISO dates rather than carrying the compact fixture's artificial month overflow.
    pushes.forEach((day, i) => { day.date = new Date(Date.UTC(2026, 10, 22) + i * 86_400_000).toISOString().slice(0, 10); });
    const merged = combineAttentionMetrics(manager, pushes)!;
    expect(merged.window_7d.interruptions.daily).toHaveLength(7);
    expect(merged.window_7d.interruptions.total).toBe(9);
    expect(merged.window_7d.sources.interruptions).toBe("available");
    expect(merged.window_30d.interruptions.daily).toHaveLength(14);
    expect(merged.window_30d.interruptions.total).toBe(16);
    expect(merged.window_30d.sources.interruptions).toBe("partial");
    expect(merged.window_30d.interruptions.covered_since).toBe("2026-11-22T00:00:00.000Z");

    const hubOnly = combineAttentionMetrics(null, pushes)!;
    expect(hubOnly.window_7d.sources.confirmations).toBe("unavailable");
    expect(hubOnly.window_7d.sources.interruptions).toBe("available");
    expect(hubOnly.window_7d.guardrails.auto_close.available).toBe(false);
    const managerOnly = combineAttentionMetrics(manager, null)!;
    expect(managerOnly.window_7d.sources.interruptions).toBe("unavailable");
    expect(managerOnly.window_7d.interruptions.total).toBe(0);
    expect(combineAttentionMetrics(null, null)).toBeNull();
  });
  it("keeps rates and response formatting honest about missing samples", () => {
    expect(percent(undefined)).toBe("—");
    expect(percent(0)).toBe("0%");
    expect(percent(0.286)).toBe("29%");
    expect(responseDuration(undefined, 0)).toBe("—");
    expect(responseDuration(3600, 1)).toBe(t("overview-attention.duration_hours", { value: 1 }));
  });
});
