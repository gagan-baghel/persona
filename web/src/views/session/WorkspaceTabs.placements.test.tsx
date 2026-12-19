// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";

const placementsState = vi.hoisted(() => ({
  value: undefined as PublicPlacements | undefined,
  narrow: false,
  features: [] as string[],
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

vi.mock("../../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => placementsState.value,
}));

vi.mock("../../lib/viewport", async (original) => ({
  ...(await original<typeof import("../../lib/viewport")>()),
  useMedia: () => placementsState.narrow,
}));

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(sel: (s: ReturnType<typeof real.getState>) => T) =>
      real.useStore((s) => sel({ ...s, features: placementsState.features })),
  };
});

import { initI18n } from "../../i18n";
import { setToken } from "../../lib/api";
import { REVIEW_FEATURE } from "../../lib/session-review";
import { WorktreeActionsButton } from "../WorktreeActions";
import { GitPanel } from "./GitPanel";
import { ReviewPanel } from "./ReviewPanel";
import {
  projectWorkspaceTabs,
  WORKSPACE_BROWSER,
  WORKSPACE_CHANGES,
  WORKSPACE_DIFF_SCOPE,
  WORKSPACE_DIFF_VIEW,
  WORKSPACE_GIT,
  WORKSPACE_GIT_HISTORY,
  WORKSPACE_GIT_REFRESH,
  WORKSPACE_REVIEW,
  WORKSPACE_REVIEW_COMMIT,
  WORKSPACE_TABS_REGION,
  WORKSPACE_WORKTREE_MENU,
} from "./files/workspace-tabs-placements";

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

const defaultWorkspaceBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(WORKSPACE_TABS_REGION),
  entries: [
    webEntry(WORKSPACE_BROWSER, "pinned"),
    webEntry(WORKSPACE_GIT, "pinned"),
    webEntry(WORKSPACE_CHANGES, "pinned"),
    webEntry(WORKSPACE_REVIEW, "pinned"),
    webEntry(WORKSPACE_GIT_REFRESH, "pinned"),
    webEntry(WORKSPACE_GIT_HISTORY, "pinned"),
    webEntry(WORKSPACE_DIFF_SCOPE, "pinned"),
    webEntry(WORKSPACE_DIFF_VIEW, "pinned"),
    webEntry(WORKSPACE_REVIEW_COMMIT, "pinned"),
    webEntry(WORKSPACE_WORKTREE_MENU, "more"),
  ],
};

function makeSnapshot(overrides: UIPlacementBucket[] = [], baseline: UIPlacementBucket[] = [defaultWorkspaceBucket]): PublicPlacements {
  return {
    layout: { owner, revision: uIPlacementRevision("rev-1"), baseline, overrides },
    recommendation: { digest: "digest-1", baseline },
  };
}

const flush = async () => {
  for (let i = 0; i < 8; i++) {
    await act(async () => {
      await Promise.resolve();
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

describe("projectWorkspaceTabs", () => {
  it("matches bundled defaults on missing or unadopted baselines", () => {
    const bundled = projectWorkspaceTabs(undefined, "regular");
    expect(bundled.pinned).toEqual([
      WORKSPACE_BROWSER,
      WORKSPACE_GIT,
      WORKSPACE_CHANGES,
      WORKSPACE_REVIEW,
      WORKSPACE_GIT_REFRESH,
      WORKSPACE_GIT_HISTORY,
      WORKSPACE_DIFF_SCOPE,
      WORKSPACE_DIFF_VIEW,
      WORKSPACE_REVIEW_COMMIT,
    ]);
    expect(bundled.more).toEqual([WORKSPACE_WORKTREE_MENU]);
    expect(bundled.hidden.size).toBe(0);

    const empty = projectWorkspaceTabs(makeSnapshot([], []), "regular");
    expect(empty.pinned).toEqual(bundled.pinned);
    expect(empty.more).toEqual(bundled.more);
  });

  it("applies web:regular and web:compact overrides, reordering, and limit", () => {
    const snap = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(WORKSPACE_TABS_REGION),
        order: [uIPlacementID(WORKSPACE_GIT_REFRESH), uIPlacementID(WORKSPACE_BROWSER)],
        limit: 2,
        entries: [
          { id: uIPlacementID(WORKSPACE_REVIEW), visibility: "hidden" },
          { id: uIPlacementID(WORKSPACE_WORKTREE_MENU), visibility: "hidden" },
        ],
      },
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(WORKSPACE_TABS_REGION),
        entries: [
          { id: uIPlacementID(WORKSPACE_DIFF_VIEW), visibility: "hidden" },
          { id: uIPlacementID(WORKSPACE_WORKTREE_MENU), visibility: "pinned" },
        ],
      },
    ]);

    const reg = projectWorkspaceTabs(snap, "regular");
    expect(reg.pinned).toEqual([WORKSPACE_GIT_REFRESH, WORKSPACE_GIT]);
    expect(reg.more).toContain(WORKSPACE_BROWSER);
    expect(reg.hidden.has(WORKSPACE_REVIEW)).toBe(true);
    expect(reg.hidden.has(WORKSPACE_WORKTREE_MENU)).toBe(true);

    const comp = projectWorkspaceTabs(snap, "compact");
    expect(comp.hidden.has(WORKSPACE_DIFF_VIEW)).toBe(true);
    expect(comp.pinned).toContain(WORKSPACE_WORKTREE_MENU);
  });
});

describe("GitPanel, ReviewPanel, and WorktreeActionsButton placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    setToken("synthetic-token");
    placementsState.value = undefined;
    placementsState.narrow = false;
    placementsState.features = ["git_commit", REVIEW_FEATURE];
    vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal(
      "fetch",
      vi.fn<typeof fetch>(async (input) => {
        const u = new URL(String(input), "https://hub.invalid");
        if (u.pathname === "/api/v1/machines/m1/git/status") {
          return new Response(
            JSON.stringify({
              is_repo: true,
              branch: "main",
              root: "/work",
              commits: [],
              files: [{ path: "a.ts", staged: "M", unstaged: " ", added: 2, deleted: 1 }],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        if (u.pathname === "/api/v1/machines/m1/git/review") {
          return new Response(
            JSON.stringify({
              branch: "main",
              root: "/work",
              scope: "uncommitted",
              base: { short: "abc1234", hash: "abc1234567" },
              target: { short: "def5678", hash: "def5678901" },
              files: [{ path: "a.ts", status: "M", add: 2, del: 1, diff: "@@ -1 +1 @@\n-old\n+new\n" }],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        return new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
      }),
    );
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    setToken("");
    placementsState.value = undefined;
    placementsState.narrow = false;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    await initI18n("zh-Hans");
  });

  it("hides and reorders GitPanel controls via core/files.workspace-tabs", async () => {
    placementsState.value = makeSnapshot();
    await act(async () => {
      root.render(<GitPanel mid="m1" sid="s1" cwd="/work" onClose={() => {}} />);
    });
    await flush();

    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_BROWSER}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_GIT_REFRESH}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_REVIEW}"]`)).not.toBeNull();

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(WORKSPACE_TABS_REGION),
        entries: [
          { id: uIPlacementID(WORKSPACE_BROWSER), visibility: "hidden" },
          { id: uIPlacementID(WORKSPACE_REVIEW), visibility: "hidden" },
          { id: uIPlacementID(WORKSPACE_GIT_HISTORY), visibility: "hidden" },
        ],
      },
    ]);
    await act(async () => {
      root.render(<GitPanel mid="m1" sid="s1" cwd="/work" onClose={() => {}} />);
    });
    await flush();

    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_BROWSER}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_REVIEW}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_GIT_HISTORY}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_GIT_REFRESH}"]`)).not.toBeNull();
  });

  it("wires diff-scope, diff-view, git-refresh, and review-commit in ReviewPanel", async () => {
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(WORKSPACE_TABS_REGION),
        entries: [
          { id: uIPlacementID(WORKSPACE_GIT_REFRESH), visibility: "hidden" },
          { id: uIPlacementID(WORKSPACE_REVIEW_COMMIT), visibility: "hidden" },
          { id: uIPlacementID(WORKSPACE_DIFF_SCOPE), visibility: "hidden" },
        ],
      },
    ]);
    await act(async () => {
      root.render(<ReviewPanel mid="m1" sid="s1" cwd="/work" onClose={() => {}} />);
    });
    await flush();

    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_GIT_REFRESH}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_REVIEW_COMMIT}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_DIFF_SCOPE}"]`)).toBeNull();
  });

  it("hides WorktreeActionsButton when core/files.worktree-menu is hidden", async () => {
    const target = {
      machineId: "m1",
      workspaceId: "ws-1",
      host: "herdr",
      cwd: "/work",
    };

    placementsState.value = makeSnapshot();
    await act(async () => {
      root.render(<WorktreeActionsButton target={target} />);
    });
    await flush();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_WORKTREE_MENU}"]`)).not.toBeNull();

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(WORKSPACE_TABS_REGION),
        entries: [{ id: uIPlacementID(WORKSPACE_WORKTREE_MENU), visibility: "hidden" }],
      },
    ]);
    await act(async () => {
      root.render(<WorktreeActionsButton target={target} />);
    });
    await flush();
    expect(host.querySelector(`[data-ui-placement="${WORKSPACE_WORKTREE_MENU}"]`)).toBeNull();
  });
});
