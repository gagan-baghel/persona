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

vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: (path: string) => {
      if (path === "/inbox/scopes") {
        return Promise.resolve({
          scopes: [{ id: "ext.id/agents/agent:eng", name: "Engineering", provider: "Agents", provider_id: "ext.id/agents" }],
        });
      }
      if (path.startsWith("/inbox?")) {
        return Promise.resolve({
          items: [
            {
              id: "it-1",
              source: "feishu",
              kind: "group",
              account: "feishu",
              account_name: "Lark",
              tier: "action",
              title: "Design review",
              preview: "Please take a look",
              count: 1,
              folder: "work/design",
              created_at: "2026-12-10T10:00:00Z",
              updated_at: "2026-12-10T10:00:00Z",
            },
          ],
        });
      }
      if (path === "/inbox/folders") return Promise.resolve({ enabled: true, rules: "" });
      if (path === "/mail/accounts") return Promise.resolve({ accounts: [] });
      return Promise.resolve({});
    },
  };
});

vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    useStore: <T,>(sel: (s: ReturnType<typeof real.getState>) => T) =>
      real.useStore((s) => sel({ ...s, loaded: true })),
  };
});

import { initI18n, t } from "../../i18n";
import { resetInboxForTests } from "../../lib/inbox";
import { resetInboxScopesForTests } from "../../lib/inbox-scopes";
import { Inbox } from "./Inbox";
import {
  INBOX_FILTERS,
  INBOX_FOLDERS,
  INBOX_HISTORY,
  INBOX_HISTORY_REFRESH,
  INBOX_LIST_TOOLBAR_REGION,
  INBOX_SEARCH,
  INBOX_SELECTION_ACTIONS,
  INBOX_SOURCE_SCOPES,
  projectInboxListToolbar,
} from "./inbox-list-toolbar-placements";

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

const defaultInboxBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
  entries: [
    webEntry(INBOX_FILTERS, "pinned"),
    webEntry(INBOX_SEARCH, "pinned"),
    webEntry(INBOX_FOLDERS, "pinned"),
    webEntry(INBOX_SOURCE_SCOPES, "pinned"),
    webEntry(INBOX_HISTORY, "pinned"),
    webEntry(INBOX_HISTORY_REFRESH, "pinned"),
    webEntry(INBOX_SELECTION_ACTIONS, "pinned"),
  ],
};

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: [defaultInboxBucket],
      overrides,
    },
    recommendation: {
      digest: "digest-1",
      baseline: [defaultInboxBucket],
    },
  };
}

describe("projectInboxListToolbar", () => {
  it("falls back to bundled defaults and applies Option A scopes, hiding, ordering, and limit", () => {
    const bundled = projectInboxListToolbar(undefined, "regular");
    expect(bundled.listOrder).toEqual([INBOX_SEARCH, INBOX_FILTERS, INBOX_FOLDERS]);
    expect(bundled.showSourceScopes).toBe(true);

    const snapshot = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        order: [uIPlacementID(INBOX_FOLDERS), uIPlacementID(INBOX_SEARCH), uIPlacementID(INBOX_FILTERS)],
        entries: [{ id: uIPlacementID(INBOX_SOURCE_SCOPES), visibility: "hidden" }],
      },
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        limit: 2,
      },
    ]);

    const reg = projectInboxListToolbar(snapshot, "regular");
    expect(reg.listOrder).toEqual([INBOX_FOLDERS, INBOX_SEARCH, INBOX_FILTERS]);
    expect(reg.showSourceScopes).toBe(false);

    const cmp = projectInboxListToolbar(snapshot, "compact");
    expect(cmp.visible).toEqual([INBOX_FILTERS, INBOX_SEARCH]);
    expect(cmp.showFolders).toBe(false);
    expect(cmp.showSourceScopes).toBe(false);
    expect(cmp.showHistory).toBe(false);
    expect(cmp.showHistoryRefresh).toBe(false);
    expect(cmp.showSelectionActions).toBe(false);
  });

  it("keeps unadopted Phase 5-3 tail entries visible on pre-upgrade baselines and honors explicit hides", () => {
    const preUpgradeBucket: UIPlacementBucket = {
      scope: uIPlacementScope("global"),
      region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
      entries: [
        webEntry(INBOX_FILTERS, "pinned"),
        webEntry(INBOX_SEARCH, "pinned"),
        webEntry(INBOX_FOLDERS, "pinned"),
        webEntry(INBOX_SOURCE_SCOPES, "pinned"),
      ],
    };
    const preUpgradeSnap: PublicPlacements = {
      layout: {
        owner,
        revision: uIPlacementRevision("rev-pre"),
        baseline: [preUpgradeBucket],
        overrides: [],
      },
      recommendation: {
        digest: "digest-pre",
        baseline: [defaultInboxBucket],
      },
    };

    const preserved = projectInboxListToolbar(preUpgradeSnap, "regular");
    expect(preserved.showHistory).toBe(true);
    expect(preserved.showHistoryRefresh).toBe(true);
    expect(preserved.showSelectionActions).toBe(true);

    const hiddenTail = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(INBOX_HISTORY), visibility: "hidden" },
          { id: uIPlacementID(INBOX_HISTORY_REFRESH), visibility: "hidden" },
          { id: uIPlacementID(INBOX_SELECTION_ACTIONS), visibility: "hidden" },
        ],
      },
    ]);
    const hidden = projectInboxListToolbar(hiddenTail, "regular");
    expect(hidden.showHistory).toBe(false);
    expect(hidden.showHistoryRefresh).toBe(false);
    expect(hidden.showSelectionActions).toBe(false);
  });
});

describe("Inbox and InboxList runtime placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    placementsState.value = undefined;
    placementsState.narrow = false;
    resetInboxForTests();
    resetInboxScopesForTests();
    vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    placementsState.value = undefined;
    placementsState.narrow = false;
    resetInboxForTests();
    resetInboxScopesForTests();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    await initI18n("zh-Hans");
  });

  it("reorders and hides search, filters, folders, and source-scopes per web:regular / web:compact scope", async () => {
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        order: [uIPlacementID(INBOX_FOLDERS), uIPlacementID(INBOX_FILTERS), uIPlacementID(INBOX_SEARCH)],
      },
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(INBOX_SEARCH), visibility: "hidden" },
          { id: uIPlacementID(INBOX_FOLDERS), visibility: "hidden" },
          { id: uIPlacementID(INBOX_SOURCE_SCOPES), visibility: "hidden" },
        ],
      },
    ]);

    await act(async () => {
      root.render(<Inbox onToggleSidebar={() => {}} />);
    });
    for (let i = 0; i < 6; i++) {
      await act(async () => {
        await Promise.resolve();
        await new Promise((r) => setTimeout(r, 0));
      });
    }

    const regularControls = [...host.querySelectorAll<HTMLElement>("[data-inbox-toolbar] > [data-ui-placement]")].map(
      (el) => el.dataset.uiPlacement,
    );
    expect(regularControls).toEqual([INBOX_FOLDERS, INBOX_FILTERS, INBOX_SEARCH]);
    expect(host.querySelector(`[data-ui-placement="${INBOX_SOURCE_SCOPES}"]`)).not.toBeNull();
    // Core InboxBar stays visible.
    expect(host.querySelector("[data-inbox-bar]")).not.toBeNull();

    placementsState.narrow = true;
    await act(async () => {
      root.render(<Inbox onToggleSidebar={() => {}} />);
    });
    await act(async () => {
      await Promise.resolve();
    });

    const compactControls = [...host.querySelectorAll<HTMLElement>("[data-inbox-toolbar] > [data-ui-placement]")].map(
      (el) => el.dataset.uiPlacement,
    );
    expect(compactControls).toEqual([INBOX_FILTERS]);
    expect(host.querySelector(`[data-ui-placement="${INBOX_SOURCE_SCOPES}"]`)).toBeNull();
    expect(host.querySelector("[data-inbox-bar]")).not.toBeNull();
  });

  it("keeps Clean up all and the overflow settings menu host-protected when core/inbox.filters is hidden", async () => {
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(INBOX_FILTERS), visibility: "hidden" }],
      },
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(INBOX_FILTERS), visibility: "hidden" }],
      },
    ]);

    await act(async () => {
      root.render(<Inbox onToggleSidebar={() => {}} />);
    });
    for (let i = 0; i < 6; i++) {
      await act(async () => {
        await Promise.resolve();
        await new Promise((r) => setTimeout(r, 0));
      });
    }

    // Source/Kind filter menus are hidden by core/inbox.filters = hidden.
    expect(host.querySelector("[data-inbox-filters]")).toBeNull();
    expect(host.querySelector("[data-filter-menu]")).toBeNull();

    // Host-protected toolbar actions (Clean up all + overflow menu) remain reachable.
    const protectedActions = host.querySelector<HTMLElement>('[data-inbox-toolbar] [data-ui-protected="true"]');
    expect(protectedActions).not.toBeNull();
    const cleanAllBtn = protectedActions?.querySelector<HTMLButtonElement>("[data-clean-all]");
    expect(cleanAllBtn).not.toBeNull();
    const moreBtn = protectedActions?.querySelector<HTMLButtonElement>(`button[aria-label="${t("inbox-inboxlist.more")}"]`);
    expect(moreBtn).not.toBeNull();

    await act(async () => {
      moreBtn!.click();
    });
    const menuText = document.body.textContent ?? "";
    expect(menuText).toContain(t("inbox-inboxlist.clean_all"));
    expect(menuText).toContain(t("inbox-inboxlist.muted_list"));
    expect(menuText).toContain(t("inbox-inboxlist.rules_list"));
    expect(menuText).toContain(t("inbox-folders.settings_menu"));

    // Compact scope with filters hidden also keeps protected overflow actions reachable.
    placementsState.narrow = true;
    await act(async () => {
      root.render(<Inbox onToggleSidebar={() => {}} />);
    });
    await act(async () => {
      await Promise.resolve();
    });
    expect(host.querySelector("[data-inbox-filters]")).toBeNull();
    expect(
      host.querySelector(`[data-inbox-toolbar] [data-ui-protected="true"] button[aria-label="${t("inbox-inboxlist.more")}"]`),
    ).not.toBeNull();
  });

  it("governs core/inbox.history and core/inbox.selection-actions while keeping Clean up all protected", async () => {
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(INBOX_LIST_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(INBOX_HISTORY), visibility: "hidden" },
          { id: uIPlacementID(INBOX_SELECTION_ACTIONS), visibility: "hidden" },
        ],
      },
    ]);

    await act(async () => {
      root.render(<Inbox onToggleSidebar={() => {}} />);
    });
    for (let i = 0; i < 6; i++) {
      await act(async () => {
        await Promise.resolve();
        await new Promise((r) => setTimeout(r, 0));
      });
    }

    expect(host.querySelector(`[data-ui-placement="${INBOX_HISTORY}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${INBOX_SELECTION_ACTIONS}"]`)).toBeNull();
    expect(host.querySelector('[data-inbox-toolbar] [data-ui-protected="true"] [data-clean-all]')).not.toBeNull();
    expect(
      host.querySelector(`[data-inbox-toolbar] [data-ui-protected="true"] button[aria-label="${t("inbox-inboxlist.more")}"]`),
    ).not.toBeNull();
  });
});
