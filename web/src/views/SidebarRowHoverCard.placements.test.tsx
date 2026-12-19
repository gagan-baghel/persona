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

const hoverPlacementsState = vi.hoisted(() => ({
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
  usePublicUIPlacements: () => hoverPlacementsState.value,
  publicPlacementsSnapshot: () => hoverPlacementsState.value,
}));

vi.mock("../lib/viewport", async (original) => ({
  ...(await original<typeof import("../lib/viewport")>()),
  useMedia: () => hoverPlacementsState.narrow,
}));

const MOCK_MACHINES = [{ id: "m1", name: "Studio Mac", online: true }] as never[];

vi.mock("../lib/store", async (original) => {
  const real = await original<typeof import("../lib/store")>();
  return {
    ...real,
    useStore: <T,>(sel: (s: ReturnType<typeof real.getState>) => T) =>
      real.useStore((s) =>
        sel({
          ...s,
          loaded: true,
          machines: MOCK_MACHINES,
        }),
      ),
  };
});

import { initI18n } from "../i18n";
import type { Session } from "../lib/types";
import SidebarRowHoverCard from "./SidebarRowHoverCard";
import {
  NAV_HOVER_ACTIVITY,
  NAV_HOVER_BRANCH,
  NAV_HOVER_CHIPS,
  NAV_HOVER_MACHINE,
  NAV_HOVER_PREVIEW,
  NAV_HOVER_SOURCE,
  NAV_HOVER_TODO,
  NAV_HOVER_WORKSPACE,
  SIDEBAR_HOVER_CARD_REGION,
  projectSidebarHoverCard,
} from "./sidebar-hover-card-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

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

const defaultHoverBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(SIDEBAR_HOVER_CARD_REGION),
  entries: [
    webEntry(NAV_HOVER_PREVIEW, "pinned"),
    webEntry(NAV_HOVER_CHIPS, "pinned"),
    webEntry(NAV_HOVER_ACTIVITY, "pinned"),
    webEntry(NAV_HOVER_MACHINE, "pinned"),
    webEntry(NAV_HOVER_WORKSPACE, "pinned"),
    webEntry(NAV_HOVER_BRANCH, "pinned"),
    webEntry(NAV_HOVER_SOURCE, "pinned"),
    webEntry(NAV_HOVER_TODO, "pinned"),
  ],
};

function makeHoverSnapshot(overrides: UIPlacementBucket[] = [], adopted = true): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: adopted ? [defaultHoverBucket] : [],
      overrides,
    },
    recommendation: {
      digest: "digest-hover-1",
      baseline: [defaultHoverBucket],
    },
  };
}

const sampleSession: Session = {
  machine_id: "m1",
  session_id: "sess-1",
  title: "Phase 8-1 Placement Rollout",
  cwd: "/workspace/persona",
  branch: "feat/phase-8-1",
  status: "working",
  state: "working",
  agent: "claude",
  model: "claude-sonnet-4-5",
  last_text: "Wiring hover preview card placements cleanly.",
  updated_at: "2026-12-11T14:20:00Z",
  todo: { id: "todo-1", title: "Ship Phase 8-1 Web" },
};

describe("core/navigation.sidebar-hover-card placements", () => {
  let host: HTMLDivElement;
  let sidebar: HTMLDivElement;
  let row: HTMLAnchorElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    hoverPlacementsState.value = undefined;
    hoverPlacementsState.narrow = false;
    host = document.createElement("div");
    sidebar = document.createElement("div");
    row = document.createElement("a");
    sidebar.append(row);
    document.body.append(sidebar, host);
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({
      top: 120,
      bottom: 152,
      left: 0,
      right: 280,
      width: 280,
      height: 32,
      x: 0,
      y: 120,
      toJSON() {},
    } as DOMRect);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    sidebar.remove();
    document.body.innerHTML = "";
    hoverPlacementsState.value = undefined;
    hoverPlacementsState.narrow = false;
    vi.restoreAllMocks();
    await initI18n("zh-Hans");
  });

  it("falls back to all 8 pinned when unadopted and honors per-scope visibility and detail ordering", () => {
    const unadopted = projectSidebarHoverCard(makeHoverSnapshot([], false), "regular");
    expect(unadopted.showPreview).toBe(true);
    expect(unadopted.showChips).toBe(true);
    expect(unadopted.detailOrder).toEqual([
      NAV_HOVER_ACTIVITY,
      NAV_HOVER_MACHINE,
      NAV_HOVER_WORKSPACE,
      NAV_HOVER_BRANCH,
      NAV_HOVER_SOURCE,
      NAV_HOVER_TODO,
    ]);

    const scoped = makeHoverSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(SIDEBAR_HOVER_CARD_REGION),
        order: [
          uIPlacementID(NAV_HOVER_TODO),
          uIPlacementID(NAV_HOVER_BRANCH),
          uIPlacementID(NAV_HOVER_ACTIVITY),
          uIPlacementID(NAV_HOVER_MACHINE),
          uIPlacementID(NAV_HOVER_WORKSPACE),
          uIPlacementID(NAV_HOVER_SOURCE),
        ],
        entries: [
          { id: uIPlacementID(NAV_HOVER_PREVIEW), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_MACHINE), visibility: "hidden" },
        ],
      },
    ]);

    const reg = projectSidebarHoverCard(scoped, "regular");
    expect(reg.showPreview).toBe(false);
    expect(reg.showMachine).toBe(false);
    expect(reg.detailOrder[0]).toBe(NAV_HOVER_TODO);
    expect(reg.detailOrder[1]).toBe(NAV_HOVER_BRANCH);
    expect(reg.detailOrder).not.toContain(NAV_HOVER_MACHINE);

    const cmp = projectSidebarHoverCard(scoped, "compact");
    expect(cmp.showPreview).toBe(true);
    expect(cmp.showMachine).toBe(true);
  });

  it("renders all 8 fields when unadopted, hides/reorders via placements, keeps title protected, and omits empty <dl> divider", () => {
    const renderCard = () => {
      act(() => {
        root.render(
          <SidebarRowHoverCard
            hover={{
              row,
              sidebar,
              detail: {
                title: sampleSession.title!,
                session: sampleSession,
                tab: "Main Tab",
              },
            }}
            onClose={() => {}}
          />,
        );
      });
    };

    // 1. Unadopted default renders title + preview + chips + all 6 detail rows.
    hoverPlacementsState.value = makeHoverSnapshot([], false);
    renderCard();
    const card = () => document.querySelector<HTMLElement>("[data-sidebar-row-hover-card]")!;
    expect(card().querySelector('[data-ui-protected="true"]')?.textContent).toBe(sampleSession.title);
    expect(card().querySelector(`[data-ui-placement="${NAV_HOVER_PREVIEW}"]`)).not.toBeNull();
    expect(card().querySelector(`[data-ui-placement="${NAV_HOVER_CHIPS}"]`)).not.toBeNull();
    expect(card().querySelectorAll("dl > [data-ui-placement]").length).toBe(6);

    // 2. Reordering todo before activity and hiding preview + workspace updates live DOM.
    hoverPlacementsState.value = makeHoverSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(SIDEBAR_HOVER_CARD_REGION),
        order: [
          uIPlacementID(NAV_HOVER_TODO),
          uIPlacementID(NAV_HOVER_ACTIVITY),
          uIPlacementID(NAV_HOVER_MACHINE),
          uIPlacementID(NAV_HOVER_WORKSPACE),
          uIPlacementID(NAV_HOVER_BRANCH),
          uIPlacementID(NAV_HOVER_SOURCE),
        ],
        entries: [
          { id: uIPlacementID(NAV_HOVER_PREVIEW), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_WORKSPACE), visibility: "hidden" },
        ],
      },
    ]);
    renderCard();
    expect(card().querySelector(`[data-ui-placement="${NAV_HOVER_PREVIEW}"]`)).toBeNull();
    expect(card().querySelector(`[data-ui-placement="${NAV_HOVER_WORKSPACE}"]`)).toBeNull();
    const detailIds = [...card().querySelectorAll<HTMLElement>("dl > [data-ui-placement]")].map(
      (el) => el.dataset.uiPlacement,
    );
    expect(detailIds[0]).toBe(NAV_HOVER_TODO);
    expect(detailIds[1]).toBe(NAV_HOVER_ACTIVITY);

    // 3. Hiding all 6 detail lines omits <dl> completely while keeping host-protected title visible.
    hoverPlacementsState.value = makeHoverSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(SIDEBAR_HOVER_CARD_REGION),
        entries: [
          { id: uIPlacementID(NAV_HOVER_CHIPS), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_ACTIVITY), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_MACHINE), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_WORKSPACE), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_BRANCH), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_SOURCE), visibility: "hidden" },
          { id: uIPlacementID(NAV_HOVER_TODO), visibility: "hidden" },
        ],
      },
    ]);
    renderCard();
    expect(card().querySelector('[data-ui-protected="true"]')?.textContent).toBe(sampleSession.title);
    expect(card().querySelector(`[data-ui-placement="${NAV_HOVER_CHIPS}"]`)).toBeNull();
    expect(card().querySelector("dl")).toBeNull();
  });
});
