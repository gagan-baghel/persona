// @vitest-environment jsdom
// The OverviewDigest section wiring: the server payload renders localized reason labels, kind badges, duration,
// cluster cards and the lazy-chart slot; the axis switch refetches with the new axis; the empty payload shows the
// quiet state. The network client and the lazy chart chunk are mocked so this stays a fast wiring test.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { OverviewDigest } from "./OverviewDigest";
import type { OverviewDigest as DigestData } from "./digest-types";

const fetchMock = vi.hoisted(() => vi.fn());
const hubListeners = vi.hoisted(() => new Map<string, Set<() => void>>());

vi.mock("./digest-client", () => ({
  fetchOverviewDigest: (...args: unknown[]) => fetchMock(...args),
}));

vi.mock("../../../lib/store", () => ({
  onHubEvent: (type: string, listener: () => void) => {
    if (!hubListeners.has(type)) hubListeners.set(type, new Set());
    hubListeners.get(type)!.add(listener);
    return () => hubListeners.get(type)?.delete(listener);
  },
}));

vi.mock("./DigestCharts", () => ({
  DigestClusterCharts: () => <div data-testid="digest-charts" />,
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const fixture: DigestData = {
  axis: "category",
  top_n: [
    {
      id: "todo_ask_1",
      kind: "ask",
      title: "Approve the digest rollout",
      score: 124,
      waiting_seconds: 86_400,
      observed_at: "2026-12-05T11:00:00Z",
      reasons: [
        { code: "owner_decision_waiting_age", params: { age_days: 1 } },
        { code: "p0_card" },
      ],
      deep_link: { todo_id: "todo_ask_1" },
    },
  ],
  clusters: [
    {
      key: "cat_eng",
      label: "Engineering",
      total: 2,
      open: 1,
      needs_you: 1,
      buckets: { needs_you: 1, done: 1 },
      age_buckets: { d1_7: 2 },
    },
    { key: "ungrouped", total: 1, open: 1 },
  ],
  totals: { waiting_on_owner: 1, top_n: 1, clusters: 2 },
};

let host: HTMLDivElement;
let root: Root;

const flush = () => act(async () => {
  await new Promise((resolve) => setTimeout(resolve, 0));
});

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  fetchMock.mockReset();
  fetchMock.mockResolvedValue(fixture);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("OverviewDigest", () => {
  it("renders the ranked item, localized reasons and cluster cards, and switches axis", async () => {
    act(() => root.render(<OverviewDigest />));
    await flush();

    expect(fetchMock).toHaveBeenCalledWith("category", 10);
    expect(host.textContent).toContain("Approve the digest rollout");
    // The Vitest setup loads the zh-Hans client catalog.
    expect(host.textContent).toContain("等你决策");
    expect(host.textContent).toContain("P0 卡片");
    expect(host.textContent).toContain("决策卡");
    expect(host.textContent).toContain("1 天");
    expect(host.textContent).toContain("观测时间");
    expect(host.querySelector('time[datetime="2026-12-05T11:00:00Z"]')).not.toBeNull();
    expect(host.textContent).toContain("Engineering");
    expect(host.textContent).toContain("1 活跃");
    expect(host.textContent).toContain("2 项");
    expect(host.querySelector('[data-testid="digest-charts"]')).not.toBeNull();
    expect(host.querySelector('a[data-digest-item="todo_ask_1"]')?.getAttribute("href")).toBe("/todos?id=todo_ask_1");

    const directionButton = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("方向"));
    expect(directionButton).toBeDefined();
    await act(async () => {
      directionButton!.click();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    expect(fetchMock).toHaveBeenLastCalledWith("direction", 10);
  });

  it("refetches after todo hub events settle and unsubscribes on unmount", async () => {
    act(() => root.render(<OverviewDigest />));
    await flush();
    const before = fetchMock.mock.calls.length;
    const listeners = hubListeners.get("todos");
    expect(listeners?.size).toBe(1);
    await act(async () => {
      listeners?.forEach((listener) => listener());
      await new Promise((resolve) => setTimeout(resolve, 300));
    });
    expect(fetchMock.mock.calls.length).toBe(before + 1);
    act(() => root.unmount());
    expect(hubListeners.get("todos")?.size).toBe(0);
  });

  it("keeps the last good digest when a background refresh fails and clears the stale mark on the next success", async () => {
    act(() => root.render(<OverviewDigest />));
    await flush();
    expect(host.textContent).toContain("Approve the digest rollout");
    fetchMock.mockRejectedValue(new Error("network"));
    await act(async () => {
      hubListeners.get("todos")?.forEach((listener) => listener());
      await new Promise((resolve) => setTimeout(resolve, 300));
    });
    // Content stays; only a non-blocking stale line appears.
    expect(host.textContent).toContain("Approve the digest rollout");
    expect(host.querySelector("[data-overview-digest-stale]")).not.toBeNull();
    expect(host.querySelector('[aria-busy="true"]')).toBeNull();
    fetchMock.mockResolvedValue(fixture);
    await act(async () => {
      hubListeners.get("todos")?.forEach((listener) => listener());
      await new Promise((resolve) => setTimeout(resolve, 300));
    });
    expect(host.querySelector("[data-overview-digest-stale]")).toBeNull();
    expect(host.textContent).toContain("Approve the digest rollout");
  });

  it("still fails loudly when switching to an axis that has never loaded", async () => {
    act(() => root.render(<OverviewDigest />));
    await flush();
    fetchMock.mockRejectedValue(new Error("network"));
    const directionButton = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("方向"));
    await act(async () => {
      directionButton!.click();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    expect(host.textContent).toContain("总览摘要加载失败");
    expect(host.textContent).not.toContain("Approve the digest rollout");
  });

  it("caps a continuous event stream with a max wait instead of starving the refresh", async () => {
    vi.useFakeTimers();
    try {
      act(() => root.render(<OverviewDigest />));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      const before = fetchMock.mock.calls.length;
      // An event every 100 ms for 2.5 s never leaves a 250 ms quiet gap.
      for (let i = 0; i < 25; i++) {
        await act(async () => {
          hubListeners.get("todos")?.forEach((listener) => listener());
          await vi.advanceTimersByTimeAsync(100);
        });
      }
      expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(before + 1);
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not poll or refetch while the tab is hidden and catches up once when shown", async () => {
    vi.useFakeTimers();
    const visibility = vi.spyOn(document, "visibilityState", "get").mockReturnValue("hidden");
    try {
      act(() => root.render(<OverviewDigest />));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      const before = fetchMock.mock.calls.length;
      await act(async () => {
        hubListeners.get("todos")?.forEach((listener) => listener());
        await vi.advanceTimersByTimeAsync(3 * 60_000);
      });
      expect(fetchMock.mock.calls.length).toBe(before);
      visibility.mockReturnValue("visible");
      await act(async () => {
        document.dispatchEvent(new Event("visibilitychange"));
        await vi.advanceTimersByTimeAsync(300);
      });
      expect(fetchMock.mock.calls.length).toBe(before + 1);
    } finally {
      visibility.mockRestore();
      vi.useRealTimers();
    }
  });

  it("hides zero-open project history until explicitly requested", async () => {
    const projectFixture: DigestData = {
      axis: "project",
      top_n: [],
      clusters: [
        { key: "active", label: "Active project", total: 3, open: 2, buckets: { in_progress: 2, done: 1 } },
        { key: "legacy", label: "Legacy project", total: 1 },
        { key: "historical", label: "Historical project", total: 128, open: 0, buckets: { done: 121, cancelled: 7 } },
      ],
    };
    fetchMock.mockImplementation((axis: string) => Promise.resolve(axis === "project" ? projectFixture : fixture));
    act(() => root.render(<OverviewDigest />));
    await flush();
    const project = [...host.querySelectorAll("button")].find((button) => button.textContent?.includes("项目"));
    await act(async () => { project!.click(); await new Promise((resolve) => setTimeout(resolve, 0)); });
    expect(host.textContent).toContain("Active project");
    expect(host.textContent).toContain("Legacy project");
    expect(host.textContent).not.toContain("Historical project");
    const toggle = host.querySelector<HTMLButtonElement>("[data-history-toggle]");
    expect(toggle).not.toBeNull();
    await act(async () => { toggle!.click(); });
    expect(host.textContent).toContain("Historical project");
    await act(async () => { toggle!.click(); });
    expect(host.textContent).not.toContain("Historical project");
  });

  it("suppresses a category chart with only one ungrouped cluster", async () => {
    fetchMock.mockResolvedValue({ axis: "category", top_n: [], clusters: [{ key: "ungrouped", total: 3, open: 1 }] });
    act(() => root.render(<OverviewDigest />));
    await flush();
    expect(host.querySelector('[data-testid="digest-charts"]')).toBeNull();
  });

  it("suppresses a direction chart with only one ungrouped cluster", async () => {
    act(() => root.render(<OverviewDigest />));
    await flush();
    fetchMock.mockResolvedValue({ axis: "direction", top_n: [], clusters: [{ key: "ungrouped", total: 3, open: 1 }] });
    const direction = [...host.querySelectorAll("button")].find((button) => button.textContent?.includes("方向"));
    await act(async () => { direction!.click(); await new Promise((resolve) => setTimeout(resolve, 0)); });
    expect(host.querySelector('[data-testid="digest-charts"]')).toBeNull();
  });

  it("renders acceptance as verification, not an owner decision, and keeps its to-do deep link", async () => {
    fetchMock.mockResolvedValue({
      top_n: [{
        id: "todo_synthetic_verification",
        kind: "acceptance",
        wait_kind: "acceptance",
        title: "Synthetic accepted work",
        score: 126,
        waiting_seconds: 93_600,
        reasons: [{ code: "acceptance_waiting_age", params: { age_hours: 26 } }],
        deep_link: { todo_id: "todo_synthetic_verification" },
      }],
      totals: { waiting_on_owner: 0, acceptance_pending: 1, top_n: 1 },
    } satisfies DigestData);
    act(() => root.render(<OverviewDigest />));
    await flush();

    expect(host.textContent).toContain("等你验收");
    expect(host.textContent).toContain("待验收");
    expect(host.textContent).not.toContain("等你决策");
    expect(host.querySelector('a[data-digest-item="todo_synthetic_verification"]')?.getAttribute("href")).toBe("/todos?id=todo_synthetic_verification");
  });

  it("shows the quiet empty state when nothing is ranked or clustered", async () => {
    fetchMock.mockResolvedValue({ top_n: [], clusters: [] } satisfies DigestData);
    act(() => root.render(<OverviewDigest />));
    await flush();
    expect(host.textContent).toContain("暂无紧急事项，当前无待定决策、逾期或停滞任务。");
    expect(host.querySelector('[data-testid="digest-charts"]')).toBeNull();
  });

  it("shows the error state with a retry action", async () => {
    fetchMock.mockRejectedValue(new Error("network"));
    act(() => root.render(<OverviewDigest />));
    await flush();
    expect(host.textContent).toContain("总览摘要加载失败");
    const retry = [...host.querySelectorAll("button")].find((b) => b.textContent?.includes("重试"));
    expect(retry).toBeDefined();
    fetchMock.mockResolvedValue(fixture);
    await act(async () => {
      retry!.click();
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    expect(host.textContent).toContain("Approve the digest rollout");
  });
});
