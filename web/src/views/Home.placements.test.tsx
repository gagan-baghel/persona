// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Todo } from "../lib/todos";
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

const state = vi.hoisted(() => ({
  placements: undefined as PublicPlacements | undefined,
  narrow: false,
  todos: [] as Todo[],
}));

vi.hoisted(() => {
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
  usePublicUIPlacements: () => state.placements,
}));

vi.mock("../lib/viewport", async (original) => ({
  ...(await original<typeof import("../lib/viewport")>()),
  useMedia: () => state.narrow,
}));

vi.mock("../lib/store", async (original) => {
  const real = await original<typeof import("../lib/store")>();
  return {
    ...real,
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T) =>
      select({ ...real.getState(), loaded: true, machines: [], interactions: [], todos: state.todos }),
  };
});

vi.mock("../lib/sessions", async (original) => {
  const real = await original<typeof import("../lib/sessions")>();
  return { ...real, useAgentSessions: () => [] };
});

vi.mock("./extensions/ExtensionPlaces", () => ({
  OverviewCards: () => null,
  OverviewArrangeButton: ({ active, onClick }: { active: boolean; onClick: () => void }) => (
    <button type="button" data-testid="overview-arrange-btn" data-ui-protected="true" aria-pressed={active} onClick={onClick}>
      Arrange
    </button>
  ),
  OverviewArranging: () => null,
}));

import { initI18n } from "../i18n";
import { Home } from "./Home";
import { OVERVIEW_FOLLOW_ALL, OVERVIEW_HEADER_REGION, projectOverviewHeader } from "./overview-header-placements";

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

const defaultBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(OVERVIEW_HEADER_REGION),
  entries: [webEntry(OVERVIEW_FOLLOW_ALL, "pinned")],
};

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: [defaultBucket],
      overrides,
    },
    recommendation: {
      digest: "digest-1",
      baseline: [defaultBucket],
    },
  };
}

describe("projectOverviewHeader", () => {
  it("defaults to showing follow-all on legacy hubs and honors web:regular / web:compact overrides", () => {
    expect(projectOverviewHeader(undefined, "regular").showFollowAll).toBe(true);
    expect(projectOverviewHeader(undefined, "compact").showFollowAll).toBe(true);

    const snap = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(OVERVIEW_HEADER_REGION),
        entries: [{ id: uIPlacementID(OVERVIEW_FOLLOW_ALL), visibility: "hidden" }],
      },
    ]);
    expect(projectOverviewHeader(snap, "regular").showFollowAll).toBe(false);
    expect(projectOverviewHeader(snap, "compact").showFollowAll).toBe(true);
  });
});

describe("Home core/overview.header runtime placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    state.placements = undefined;
    state.narrow = false;
    state.todos = Array.from({ length: 6 }, (_, i) => ({
      id: `todo_${i}`,
      title: `Follow up task ${i}`,
      origin: "main",
      created_at: "2026-12-01T08:00:00Z",
      updated_at: "2026-12-01T08:00:00Z",
      due_at: "2026-12-01T18:00:00Z",
      view: { phase: "todo", section: "todo", reason: "rest", rank: i },
    }));
    vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(Response.json({ tasks: [] }))));
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    state.placements = undefined;
    state.narrow = false;
    state.todos = [];
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    await initI18n("zh-Hans");
  });

  it("hides core/overview.follow-all when overridden while preserving host-protected Arrange", async () => {
    await act(async () => {
      root.render(<Home onToggleSidebar={() => {}} />);
    });
    expect(host.querySelector(`[data-ui-placement="${OVERVIEW_FOLLOW_ALL}"]`)).not.toBeNull();
    expect(host.querySelector('[data-testid="overview-arrange-btn"]')).not.toBeNull();

    state.placements = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(OVERVIEW_HEADER_REGION),
        entries: [{ id: uIPlacementID(OVERVIEW_FOLLOW_ALL), visibility: "hidden" }],
      },
    ]);
    await act(async () => {
      root.render(<Home onToggleSidebar={() => {}} />);
    });
    expect(host.querySelector(`[data-ui-placement="${OVERVIEW_FOLLOW_ALL}"]`)).toBeNull();
    expect(host.querySelector('[data-testid="overview-arrange-btn"]')).not.toBeNull();
  });
});
