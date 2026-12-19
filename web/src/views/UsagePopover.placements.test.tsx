// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementVisibility,
} from "../lib/ui-placements-wire";

const usagePlacementsState = vi.hoisted(() => ({
  value: undefined as PublicPlacements | undefined,
  narrow: false,
}));

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => usagePlacementsState.value,
  publicPlacementsSnapshot: () => usagePlacementsState.value,
}));

vi.mock("../ui/overlay", async (original) => ({
  ...(await original<typeof import("../ui/overlay")>()),
  useMedia: () => usagePlacementsState.narrow,
}));

import { initI18n } from "../i18n";
import {
  resetPinnedUsageAccounts,
  togglePinnedUsageAccount,
  type UnconnectedProvider,
  type UsageAccount,
} from "../lib/usage-windows";
import { UsagePanel, UsagePopover } from "./UsagePopover";
import {
  USAGE_PINNED_BAR,
  USAGE_POPOVER_REGION,
  USAGE_REFRESH,
  USAGE_RESET_TIMELINE,
  USAGE_SCALE_TOGGLE,
  USAGE_UNCONNECTED,
  USAGE_VIEW_TOGGLE,
  projectUsagePopover,
} from "./usage-popover-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const NOW = Date.UTC(2026, 11, 11, 12, 0, 0);

const owner = {
  kind: "hub_public" as const,
  hub_scope: "hub-1",
  manager_id: uIPlacementManagerID("default"),
};

const webEntry = (id: string, visibility: UIPlacementVisibility) => ({
  id: uIPlacementID(id),
  visibility,
  binding: { hosts: ["web"] },
});

const defaultUsageBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(USAGE_POPOVER_REGION),
  entries: [
    webEntry(USAGE_REFRESH, "pinned"),
    webEntry(USAGE_VIEW_TOGGLE, "pinned"),
    webEntry(USAGE_SCALE_TOGGLE, "pinned"),
    webEntry(USAGE_PINNED_BAR, "pinned"),
    webEntry(USAGE_RESET_TIMELINE, "pinned"),
    webEntry(USAGE_UNCONNECTED, "pinned"),
  ],
};

function makeUsageSnapshot(overrides: UIPlacementBucket[] = [], adopted = true): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: adopted ? [defaultUsageBucket] : [],
      overrides,
    },
    recommendation: {
      digest: "digest-usage-1",
      baseline: [defaultUsageBucket],
    },
  };
}

const sampleAccounts: UsageAccount[] = [
  {
    id: "codex-1",
    provider: "codex",
    name: "Codex Plus",
    plan: "Plus",
    sampled_at: new Date(NOW - 60_000).toISOString(),
    windows: [
      {
        label: "5h",
        window_minutes: 300,
        used_percent: 35,
        resets_at: new Date(NOW + 2 * 3600_000).toISOString(),
      },
    ],
  },
];

const sampleUnconnected: UnconnectedProvider[] = [
  { id: "claude", agent: "claude", title: "Claude" },
];

describe("core/usage.popover placements", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    localStorage.clear();
    resetPinnedUsageAccounts();
    togglePinnedUsageAccount("codex-1");
    usagePlacementsState.value = undefined;
    usagePlacementsState.narrow = false;
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    resetPinnedUsageAccounts();
    localStorage.clear();
    usagePlacementsState.value = undefined;
    usagePlacementsState.narrow = false;
    vi.restoreAllMocks();
    await initI18n("zh-Hans");
  });

  it("falls back to all 6 pinned when unadopted and honors per-scope visibility and header ordering", () => {
    const unadopted = projectUsagePopover(makeUsageSnapshot([], false), "regular");
    expect(unadopted).toEqual({
      showRefresh: true,
      showViewToggle: true,
      showScaleToggle: true,
      showPinnedBar: true,
      showResetTimeline: true,
      showUnconnected: true,
      headerActionOrder: [USAGE_REFRESH, USAGE_SCALE_TOGGLE, USAGE_VIEW_TOGGLE],
    });

    const scoped = makeUsageSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(USAGE_POPOVER_REGION),
        order: [uIPlacementID(USAGE_VIEW_TOGGLE), uIPlacementID(USAGE_REFRESH)],
        entries: [
          { id: uIPlacementID(USAGE_SCALE_TOGGLE), visibility: "hidden" },
          { id: uIPlacementID(USAGE_PINNED_BAR), visibility: "hidden" },
          { id: uIPlacementID(USAGE_RESET_TIMELINE), visibility: "hidden" },
          { id: uIPlacementID(USAGE_UNCONNECTED), visibility: "hidden" },
        ],
      },
    ]);

    const reg = projectUsagePopover(scoped, "regular");
    expect(reg.showRefresh).toBe(true);
    expect(reg.showViewToggle).toBe(true);
    expect(reg.showScaleToggle).toBe(false);
    expect(reg.showPinnedBar).toBe(false);
    expect(reg.showResetTimeline).toBe(false);
    expect(reg.showUnconnected).toBe(false);
    expect(reg.headerActionOrder).toEqual([USAGE_VIEW_TOGGLE, USAGE_REFRESH]);

    const cmp = projectUsagePopover(scoped, "compact");
    expect(cmp.showScaleToggle).toBe(true);
    expect(cmp.showPinnedBar).toBe(true);
    expect(cmp.showResetTimeline).toBe(true);
    expect(cmp.showUnconnected).toBe(true);
  });

  it("wires all 6 controls in UsagePopover and UsagePanel with zero disturbance when unadopted", () => {
    // 1. Unadopted UsagePopover renders all 6 controls.
    usagePlacementsState.value = makeUsageSnapshot([], false);
    act(() => {
      root.render(
        <UsagePopover
          open
          accounts={sampleAccounts}
          unconnected={sampleUnconnected}
          now={NOW}
          refreshable
        />,
      );
    });
    expect(host.querySelector(`[data-ui-placement="${USAGE_REFRESH}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_VIEW_TOGGLE}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_SCALE_TOGGLE}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_PINNED_BAR}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_RESET_TIMELINE}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_UNCONNECTED}"]`)).not.toBeNull();

    // 2. Reorder view toggle before refresh and hide scale, pinned bar, timeline, unconnected.
    usagePlacementsState.value = makeUsageSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(USAGE_POPOVER_REGION),
        order: [uIPlacementID(USAGE_VIEW_TOGGLE), uIPlacementID(USAGE_REFRESH)],
        entries: [
          { id: uIPlacementID(USAGE_SCALE_TOGGLE), visibility: "hidden" },
          { id: uIPlacementID(USAGE_PINNED_BAR), visibility: "hidden" },
          { id: uIPlacementID(USAGE_RESET_TIMELINE), visibility: "hidden" },
          { id: uIPlacementID(USAGE_UNCONNECTED), visibility: "hidden" },
        ],
      },
    ]);
    act(() => {
      root.render(
        <UsagePopover
          open
          accounts={sampleAccounts}
          unconnected={sampleUnconnected}
          now={NOW}
          refreshable
        />,
      );
    });
    const headerIds = [
      ...host.querySelectorAll<HTMLElement>("[data-usage-header] [data-ui-placement]"),
    ].map((el) => el.dataset.uiPlacement);
    expect(headerIds).toEqual([USAGE_VIEW_TOGGLE, USAGE_REFRESH]);
    expect(host.querySelector(`[data-ui-placement="${USAGE_SCALE_TOGGLE}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_PINNED_BAR}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_RESET_TIMELINE}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_UNCONNECTED}"]`)).toBeNull();
    expect(host.querySelector(".usage-popover-footer")).toBeNull();

    // 3. UsagePanel honors the same placement visibility when all 6 are hidden.
    usagePlacementsState.value = makeUsageSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(USAGE_POPOVER_REGION),
        entries: [
          { id: uIPlacementID(USAGE_REFRESH), visibility: "hidden" },
          { id: uIPlacementID(USAGE_VIEW_TOGGLE), visibility: "hidden" },
          { id: uIPlacementID(USAGE_SCALE_TOGGLE), visibility: "hidden" },
          { id: uIPlacementID(USAGE_PINNED_BAR), visibility: "hidden" },
          { id: uIPlacementID(USAGE_RESET_TIMELINE), visibility: "hidden" },
          { id: uIPlacementID(USAGE_UNCONNECTED), visibility: "hidden" },
        ],
      },
    ]);
    act(() => {
      root.render(
        <UsagePanel
          onClose={() => {}}
          accounts={sampleAccounts}
          unconnected={sampleUnconnected}
          now={NOW}
          refreshable
        />,
      );
    });
    expect(host.querySelector(`[data-ui-placement="${USAGE_REFRESH}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_VIEW_TOGGLE}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_SCALE_TOGGLE}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_PINNED_BAR}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_RESET_TIMELINE}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${USAGE_UNCONNECTED}"]`)).toBeNull();
  });
});
