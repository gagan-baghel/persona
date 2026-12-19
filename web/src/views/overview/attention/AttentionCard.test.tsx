// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import { ExtensionChart } from "../../extensions/view-sections-lazy";
import { AttentionMetricsCard } from "./AttentionCard";
import { fetchAttentionPanel } from "./api";
import type { AttentionMetrics, AttentionWindow } from "./attention-types";
import type { PushDayTotals } from "../../../lib/push-stats";

vi.mock("./api", () => ({ fetchAttentionPanel: vi.fn() }));
const fetchMock = vi.mocked(fetchAttentionPanel);

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };
  g.matchMedia ??= (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} });
  Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, get: () => 360 });
});

function daily(days: number, total: number, held: number, silenced: number) {
  const end = Date.UTC(2026, 11, 5);
  return Array.from({ length: days }, (_, i) => {
    const date = new Date(end - (days - 1 - i) * 86_400_000).toISOString().slice(0, 10);
    const isLast = i === days - 1;
    return { date, total: isLast ? total : 0, held: isLast ? held : 0, silenced: isLast ? silenced : 0 };
  });
}

function backendWindow(days: 7 | 30): AttentionWindow {
  const thirty = days === 30;
  return {
    days,
    since: thirty ? "2026-11-06T00:00:00Z" : "2026-11-29T00:00:00Z",
    until: "2026-12-05T12:00:00Z",
    sources: {
      interruptions: thirty ? "partial" : "available",
      confirmations: "available", todos: "available", decisions: "available",
      acceptance: "available", reopens: "available", reconcile: thirty ? "unavailable" : "available",
    },
    interruptions: {
      total: thirty ? 22 : 9, held: thirty ? 14 : 6, silenced: thirty ? 8 : 3,
      by_reason: [{ reason: "ln_p1_held", count: thirty ? 14 : 6 }, { reason: "ln_p2_silent", count: thirty ? 8 : 3 }],
      daily: daily(days, thirty ? 22 : 9, thirty ? 14 : 6, thirty ? 8 : 3),
      covered_since: thirty ? "2026-11-21T12:00:00Z" : "2026-11-29T00:00:00Z",
    },
    confirmations: { auto_authorized: thirty ? 30 : 12, user_notified: thirty ? 13 : 5 },
    todos: {
      total_closed: thirty ? 39 : 20, owner_closed: thirty ? 15 : 8,
      auto_closed: thirty ? 14 : 7, review_closed: thirty ? 8 : 4, other_closed: thirty ? 2 : 1,
    },
    queue: {
      decision_pending: 4, acceptance_pending: 2, expired_decision_pending: 1,
      age_buckets: [
        { key: "lt_1d", decision: 1, acceptance: 1, total: 2 },
        { key: "d1_7", decision: 1, acceptance: 1, total: 2 },
        { key: "d7_30", decision: 1, acceptance: 0, total: 1 },
        { key: "gt_30d", decision: 1, acceptance: 0, total: 1 },
      ],
      response_samples: thirty ? 18 : 9, median_response_seconds: thirty ? 5400 : 3720,
      decision_response_samples: thirty ? 10 : 5, median_decision_response_seconds: thirty ? 3600 : 1800,
      acceptance_response_samples: thirty ? 8 : 4, median_acceptance_response_seconds: thirty ? 7200 : 10800,
    },
    guardrails: {
      auto_close: { available: true, closed: thirty ? 82 : 4, reopened: thirty ? 13 : 0, reopen_rate: thirty ? 13 / 82 : 0 },
      reconcile: thirty
        ? { available: false, proposed: 0, confirmed: 0, dismissed: 0, pending: 0 }
        : { available: true, proposed: 8, confirmed: 5, dismissed: 2, pending: 1, dismissal_rate: 2 / 7 },
    },
  };
}

// This is the exact typed GET /api/v1/overview/attention-metrics JSON shape, including optional-source coverage.
const backendAnswer: AttentionMetrics = {
  generated_at: "2026-12-05T12:00:00Z",
  window_7d: backendWindow(7),
  window_30d: backendWindow(30),
};

const panelPushes: PushDayTotals[] = Array.from({ length: 14 }, (_, i) => {
  const held = i === 0 ? 8 : i === 13 ? 6 : 0;
  const silenced = i === 0 ? 5 : i === 13 ? 3 : 0;
  return {
    date: new Date(Date.UTC(2026, 10, 22) + i * 86_400_000).toISOString().slice(0, 10),
    sent: 10, held, silenced, intercepted: held + silenced,
  };
});

let host: HTMLDivElement;
let root: Root | undefined;

beforeEach(() => {
  fetchMock.mockResolvedValue({ metrics: backendAnswer, pushes: panelPushes });
});

afterEach(() => {
  if (root) act(() => root!.unmount());
  root = undefined;
  host?.remove();
  fetchMock.mockReset();
});

async function draw() {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => { root!.render(<AttentionMetricsCard />); });
}

async function until(check: () => void) {
  for (let i = 0; i < 300; i++) {
    await act(async () => { await new Promise((ok) => setTimeout(ok, 10)); });
    try { check(); return; } catch { /* deferred chart chunk or fetch still settling */ }
  }
  check();
}

describe("AttentionMetricsCard", () => {
  it("renders real backend JSON through the lazy chart engine and switches windows", async () => {
    await ExtensionChart.preload();
    await draw();
    await until(() => expect(host.querySelectorAll("svg[role='img']")).toHaveLength(3));
    expect(fetchMock).toHaveBeenCalled();
    expect(host.querySelector("[data-window='7']")).not.toBeNull();
    expect(host.textContent).toContain(t("overview-attention.interruptions"));
    expect(host.textContent).toContain("0%");
    expect(host.textContent).toContain("29%");
    expect(host.querySelector('[data-guardrail-comparison="30"]')?.textContent).toContain("13/82");
    expect(host.querySelector('[data-guardrail-comparison="30"]')?.textContent).toContain("16%");
    expect([...host.querySelectorAll("[data-sample-caution]")].some((node) => node.textContent === t("overview-attention.small_sample_caution", { count: 4 }))).toBe(true);
    const decision = host.querySelector('[data-response-kind="decision"]');
    const acceptance = host.querySelector('[data-response-kind="acceptance"]');
    expect(decision?.textContent).toContain(t("overview-attention.duration_minutes", { value: 30 }));
    expect(acceptance?.textContent).toContain(t("overview-attention.duration_hours", { value: 3 }));
    expect(host.querySelector("[data-response-breakdown]")?.textContent).not.toContain(t("overview-attention.duration_hours", { value: 1 }));
    expect(host.textContent).not.toContain(t("overview-attention.push_partial"));
    expect(host.querySelector("[data-overview-chart-placeholder]")).toBeNull();
    const labels = [...host.querySelectorAll("svg[role='img']")].map((svg) => svg.getAttribute("aria-label") ?? "");
    expect(labels.some((label) => label.includes(t("overview-attention.chart_interruptions")))).toBe(true);
    expect(labels.some((label) => label.includes(t("overview-attention.chart_age")))).toBe(true);

    const thirty = [...host.querySelectorAll("button")].find((button) => button.textContent === t("overview-attention.window_30"));
    expect(thirty).toBeDefined();
    await act(async () => { thirty!.click(); });
    expect(host.querySelector("[data-window='30']")).not.toBeNull();
    expect(host.textContent).toContain(t("overview-attention.push_partial"));
    expect(host.textContent).toContain(t("overview-attention.reconcile_unavailable"));
    expect(host.querySelector('[data-guardrail-comparison="7"]')?.textContent).toContain("0/4");
    expect(host.querySelector('[data-guardrail-comparison="7"]')?.textContent).toContain("0%");
  }, 60_000);

  it("falls back to the pooled median for older responses without kind samples", async () => {
    const legacy = structuredClone(backendAnswer);
    legacy.window_7d.queue.decision_response_samples = 0;
    legacy.window_7d.queue.acceptance_response_samples = 0;
    legacy.window_7d.queue.median_decision_response_seconds = undefined;
    legacy.window_7d.queue.median_acceptance_response_seconds = undefined;
    legacy.window_7d.queue.response_samples = 2;
    legacy.window_7d.queue.median_response_seconds = 3600;
    fetchMock.mockResolvedValue({ metrics: legacy, pushes: null });
    await draw();
    await until(() => expect(host.textContent).toContain(t("overview-attention.response_detail", { samples: 2 })));
    expect(host.querySelector("[data-response-breakdown]")).toBeNull();
    expect(host.querySelector("dl")?.textContent).toContain(t("overview-attention.duration_hours", { value: 1 }));
  });

  it("still renders hub-only push data when the manager read fails", async () => {
    await ExtensionChart.preload();
    fetchMock.mockResolvedValue({ metrics: null, pushes: panelPushes });
    await draw();
    await until(() => expect(host.querySelectorAll("svg[role='img']")).toHaveLength(1));
    expect(host.textContent).toContain(t("overview-attention.interruptions"));
    expect(host.textContent).toContain(t("overview-attention.source_limited"));
    expect(host.textContent).not.toContain(t("overview-attention.metrics_unavailable"));
    expect(host.querySelector("[data-attention-guardrails]")?.textContent).toContain(t("overview-attention.unavailable"));
  });
  it("does not present an all-unavailable answer as zero savings", async () => {
    const empty = structuredClone(backendAnswer);
    empty.window_7d.sources = {};
    empty.window_7d.interruptions = { total: 0, held: 0, silenced: 0 };
    fetchMock.mockResolvedValue({ metrics: empty, pushes: null });
    await draw();
    await until(() => expect(host.textContent).toContain(t("overview-attention.metrics_unavailable")));
    expect(host.querySelector("dl")).toBeNull();
    expect(host.querySelector("svg")).toBeNull();
  });
});
