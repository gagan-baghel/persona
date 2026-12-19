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

import { initI18n, t } from "../../i18n";
import { resetHostAbilities } from "../../lib/host-abilities";
import type { TermSpace } from "../../lib/terminals";
import { PaneActions } from "../session/terminal/PaneActions";
import { useTabActions } from "./ShellTabs";
import {
  projectTerminalActions,
  TERMINAL_ACTIONS_REGION,
  TERMINAL_CLOSE_TAB,
  TERMINAL_FILES,
  TERMINAL_HISTORY,
  TERMINAL_NEW,
  TERMINAL_PANE_ACTIONS,
  TERMINAL_RECONNECT,
  TERMINAL_RENAME_TAB,
  TERMINAL_SETTINGS,
  TERMINAL_SHORTCUTS,
  TERMINAL_WRAP,
} from "./terminal-actions-placements";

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

const defaultTerminalBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(TERMINAL_ACTIONS_REGION),
  entries: [
    webEntry(TERMINAL_NEW, "pinned"),
    webEntry(TERMINAL_HISTORY, "pinned"),
    webEntry(TERMINAL_RENAME_TAB, "more"),
    webEntry(TERMINAL_CLOSE_TAB, "more"),
    webEntry(TERMINAL_SHORTCUTS, "pinned"),
    webEntry(TERMINAL_WRAP, "more"),
    webEntry(TERMINAL_FILES, "more"),
    webEntry(TERMINAL_SETTINGS, "more"),
    webEntry(TERMINAL_RECONNECT, "more"),
    webEntry(TERMINAL_PANE_ACTIONS, "more"),
  ],
};

function makeSnapshot(overrides: UIPlacementBucket[] = [], baseline: UIPlacementBucket[] = [defaultTerminalBucket]): PublicPlacements {
  return {
    layout: { owner, revision: uIPlacementRevision("rev-1"), baseline, overrides },
    recommendation: { digest: "digest-1", baseline },
  };
}

const flush = async () => {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

describe("projectTerminalActions", () => {
  it("matches bundled defaults on missing or unadopted baselines", () => {
    const bundled = projectTerminalActions(undefined, "regular");
    expect(bundled.pinned).toEqual([TERMINAL_NEW, TERMINAL_HISTORY, TERMINAL_SHORTCUTS]);
    expect(bundled.more).toEqual([
      TERMINAL_RENAME_TAB,
      TERMINAL_CLOSE_TAB,
      TERMINAL_WRAP,
      TERMINAL_FILES,
      TERMINAL_SETTINGS,
      TERMINAL_RECONNECT,
      TERMINAL_PANE_ACTIONS,
    ]);
    expect(bundled.hidden.size).toBe(0);

    const empty = projectTerminalActions(makeSnapshot([], []), "regular");
    expect(empty.pinned).toEqual(bundled.pinned);
    expect(empty.more).toEqual(bundled.more);
  });

  it("applies Option A web:regular and web:compact overrides, reordering, and limit", () => {
    const snap = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TERMINAL_ACTIONS_REGION),
        order: [uIPlacementID(TERMINAL_WRAP), uIPlacementID(TERMINAL_NEW), uIPlacementID(TERMINAL_CLOSE_TAB), uIPlacementID(TERMINAL_RENAME_TAB)],
        limit: 2,
        entries: [
          { id: uIPlacementID(TERMINAL_WRAP), visibility: "pinned" },
          { id: uIPlacementID(TERMINAL_HISTORY), visibility: "hidden" },
        ],
      },
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(TERMINAL_ACTIONS_REGION),
        entries: [
          { id: uIPlacementID(TERMINAL_SHORTCUTS), visibility: "hidden" },
          { id: uIPlacementID(TERMINAL_PANE_ACTIONS), visibility: "pinned" },
        ],
      },
    ]);

    const reg = projectTerminalActions(snap, "regular");
    expect(reg.pinned).toEqual([TERMINAL_WRAP, TERMINAL_NEW]);
    expect(reg.more).toContain(TERMINAL_SHORTCUTS);
    expect(reg.more.indexOf(TERMINAL_CLOSE_TAB)).toBeLessThan(reg.more.indexOf(TERMINAL_RENAME_TAB));
    expect(reg.hidden.has(TERMINAL_HISTORY)).toBe(true);

    const comp = projectTerminalActions(snap, "compact");
    expect(comp.hidden.has(TERMINAL_SHORTCUTS)).toBe(true);
    expect(comp.pinned).toContain(TERMINAL_PANE_ACTIONS);
  });
});

function TabActionsHarness({ onKeys }: { onKeys: (keys: string[]) => void }) {
  const space: TermSpace = {
    id: "sp-1",
    label: "Home",
    host: "herdr",
    branch: "main",
    cwd: "/work",
    canOpen: true,
    tabs: [{ id: "tab-1", label: "zsh", panes: [{ id: "pane-1", title: "zsh" } as never] }],
  };
  const actions = useTabActions({
    mid: "m1",
    online: true,
    listing: {},
    space,
    shells: [{ id: "pane:pane-1", tabId: "tab-1", name: "zsh", kind: "shell" } as never],
    shownId: "pane:pane-1",
    reload: async () => {},
    onShownClosed: () => {},
    onClosed: () => {},
    closed: new Set(),
    setClosed: () => {},
    onGone: () => {},
  });
  const strip = actions.shells[0];
  onKeys(strip ? actions.items(strip).map((i) => i.key) : []);
  return null;
}

describe("ShellTabs and PaneActions runtime placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    placementsState.value = undefined;
    placementsState.narrow = false;
    resetHostAbilities();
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
    vi.restoreAllMocks();
    await initI18n("zh-Hans");
  });

  it("reorders and hides ShellTabs rename-tab and close-tab items via core/terminal.history-and-pane-actions", async () => {
    let keys: string[] = [];
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TERMINAL_ACTIONS_REGION),
        order: [uIPlacementID(TERMINAL_CLOSE_TAB), uIPlacementID(TERMINAL_RENAME_TAB)],
      },
    ]);
    await act(async () => {
      root.render(<TabActionsHarness onKeys={(k) => { keys = k; }} />);
    });
    await flush();
    expect(keys).toEqual(["shell-tab-close", "shell-tab-rename"]);

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TERMINAL_ACTIONS_REGION),
        entries: [{ id: uIPlacementID(TERMINAL_RENAME_TAB), visibility: "hidden" }],
      },
    ]);
    await act(async () => {
      root.render(<TabActionsHarness onKeys={(k) => { keys = k; }} />);
    });
    await flush();
    expect(keys).toEqual(["shell-tab-close"]);
  });

  it("governs PaneActions inline splits and overflow menu for pinned, more, and hidden states", async () => {
    // Default ("more") in compact mode folds splits into overflow ⋯ menu
    placementsState.value = makeSnapshot();
    await act(async () => {
      root.render(<PaneActions mid="m1" sid="pane:pane-1" fullSupported compact onSplit={() => {}} />);
    });
    await flush();
    expect(host.querySelectorAll(`[data-ui-placement="${TERMINAL_PANE_ACTIONS}"]`).length).toBe(1);

    // Pinned in compact mode exposes inline split buttons directly alongside ⋯
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TERMINAL_ACTIONS_REGION),
        entries: [{ id: uIPlacementID(TERMINAL_PANE_ACTIONS), visibility: "pinned" }],
      },
    ]);
    await act(async () => {
      root.render(<PaneActions mid="m1" sid="pane:pane-1" fullSupported compact onSplit={() => {}} />);
    });
    await flush();
    expect(host.querySelectorAll(`[data-ui-placement="${TERMINAL_PANE_ACTIONS}"]`).length).toBeGreaterThan(1);

    // Hidden removes pane controls, yet keeps ⋯ when extraItems are supplied
    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TERMINAL_ACTIONS_REGION),
        entries: [{ id: uIPlacementID(TERMINAL_PANE_ACTIONS), visibility: "hidden" }],
      },
    ]);
    await act(async () => {
      root.render(<PaneActions mid="m1" sid="pane:pane-1" fullSupported compact onSplit={() => {}} />);
    });
    await flush();
    expect(host.querySelectorAll("button").length).toBe(0);

    await act(async () => {
      root.render(
        <PaneActions
          mid="m1"
          sid="pane:pane-1"
          fullSupported
          compact
          onSplit={() => {}}
          extraItems={[{ key: "wrap", label: t("session-terminalpanel.wrap_lines"), onSelect: () => {} }]}
        />,
      );
    });
    await flush();
    const trigger = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("session-terminalpanel.pane_actions")}"]`);
    expect(trigger).not.toBeNull();
    await act(async () => trigger!.click());
    const menuText = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].map((el) => el.textContent ?? "");
    expect(menuText).toEqual([t("session-terminalpanel.wrap_lines")]);
  });
});
