// @vitest-environment jsdom
// Focused regression tests for `core/agents.directory-actions` (#28869 Phase 5-1):
// - Pure projection across bundled fallback, live defaults (`web:regular` vs `web:compact`), visibility, reorder, and limit
// - Live DOM wiring in AgentsPage, AgentsDirectory, AgentsAdd, and AgentFilterMenu with host-protected paths preserved
import { act, useSyncExternalStore } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const placementsState = vi.hoisted(() => {
  const listeners = new Set<() => void>();
  let value: import("../../lib/ui-placements-client").PublicPlacements | undefined;
  return {
    get: () => value,
    set(next: typeof value) {
      value = next;
      for (const fn of listeners) fn();
    },
    subscribe(fn: () => void) {
      listeners.add(fn);
      return () => { listeners.delete(fn); };
    },
  };
});

const mediaState = vi.hoisted(() => ({ compact: false }));

vi.mock("../../lib/ui-placements-client", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../lib/ui-placements-client")>();
  return {
    ...orig,
    usePublicUIPlacements: () => useSyncExternalStore(placementsState.subscribe, placementsState.get, placementsState.get),
  };
});

vi.mock("../../lib/viewport", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../lib/viewport")>();
  return {
    ...orig,
    useMedia: () => mediaState.compact,
  };
});

vi.mock("../HiddenAgentSessions", () => ({ HiddenAgentSessions: () => null }));

import { initI18n } from "../../i18n";
import { DEFAULT_DIMENSION_FILTERS } from "../../lib/agent-chatlist-filter";
import { getState, reset as resetStore } from "../../lib/store";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
} from "../../lib/ui-placements-wire";
import { AgentsPage } from "../AgentsPage";
import { AgentFilterMenu } from "./AgentFilterMenu";
import { AgentsAdd } from "./AgentsAdd";
import { AgentsDirectory } from "./AgentsDirectory";
import {
  AGENTS_DIR_FILTERS,
  AGENTS_DIR_GROUPING,
  AGENTS_DIR_GROUP_ACTIONS,
  AGENTS_DIR_NEW_AGENT,
  AGENTS_DIR_NEW_IN_GROUP,
  AGENTS_DIR_NEW_TERMINAL,
  AGENTS_DIR_SEARCH,
  AGENTS_DIR_SHELL,
  AGENTS_DIR_SORT,
  AGENTS_DIR_STYLE,
  AGENTS_DIR_TERMINAL_HISTORY,
  AGENTS_DIRECTORY_DEFAULTS,
  AGENTS_DIRECTORY_ENTRY_IDS,
  AGENTS_DIRECTORY_REGION,
  projectAgentsDirectory,
} from "./agents-directory-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function makeSnapshot(overrides: UIPlacementBucket[] = [], includeBaseline = true): PublicPlacements {
  const entries: UIPlacementEntry[] = AGENTS_DIRECTORY_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: AGENTS_DIRECTORY_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
  const baseline: UIPlacementBucket[] = includeBaseline
    ? [
        { region_id: AGENTS_DIRECTORY_REGION, scope: uIPlacementScope("global"), entries },
        {
          region_id: AGENTS_DIRECTORY_REGION,
          scope: uIPlacementScope("web:compact"),
          entries: [{ id: uIPlacementID(AGENTS_DIR_NEW_AGENT), visibility: "more" }],
        },
      ]
    : [];
  return {
    layout: {
      owner: { kind: "hub_public", hub_scope: "hub-test", manager_id: uIPlacementManagerID("m1") },
      revision: uIPlacementRevision("rev-1"),
      baseline,
      overrides,
    },
    recommendation: { digest: "d1", baseline },
  };
}

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  resetStore();
  placementsState.set(undefined);
  mediaState.compact = false;
  Object.assign(getState(), {
    loaded: true,
    features: ["terminal_panes"],
    machines: [{ id: "m1", name: "Workstation", online: true, os: "linux" } as never],
    sessions: {
      m1: [
        {
          machine_id: "m1",
          session_id: "s1",
          title: "Refactor build",
          cwd: "/repo/app",
          status: "working",
          updated_at: new Date().toISOString(),
        } as never,
      ],
    },
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  placementsState.set(undefined);
  resetStore();
  vi.restoreAllMocks();
});

describe("core/agents.directory-actions projection", () => {
  it("preserves legacy regular/compact defaults when Hub placements are absent or unadopted", () => {
    const regOld = projectAgentsDirectory(undefined, "regular");
    expect(regOld.live).toBe(false);
    expect(regOld.showSearch).toBe(true);
    expect(regOld.showFilters).toBe(true);
    expect(regOld.showNewAgentInline).toBe(true);
    expect(regOld.toolbarOrder).toEqual([AGENTS_DIR_TERMINAL_HISTORY, AGENTS_DIR_NEW_AGENT]);
    expect(regOld.addMenuOrder).toEqual([AGENTS_DIR_NEW_AGENT, AGENTS_DIR_NEW_TERMINAL, AGENTS_DIR_SHELL]);

    const compactOld = projectAgentsDirectory(undefined, "compact");
    expect(compactOld.showNewAgentInline).toBe(false);
    expect(compactOld.toolbarOrder).toEqual([AGENTS_DIR_TERMINAL_HISTORY]);

    const unadopted = projectAgentsDirectory(makeSnapshot([], false), "regular");
    expect(unadopted.live).toBe(false);
    expect(unadopted.toolbarOrder).toEqual([AGENTS_DIR_TERMINAL_HISTORY, AGENTS_DIR_NEW_AGENT]);
  });

  it("matches recommendation defaults on live Hub and respects visibility, reorder, and compact promotion", () => {
    const liveReg = projectAgentsDirectory(makeSnapshot(), "regular");
    expect(liveReg.live).toBe(true);
    expect(liveReg.toolbarOrder).toEqual([AGENTS_DIR_TERMINAL_HISTORY, AGENTS_DIR_NEW_AGENT]);
    expect(liveReg.groupingVisibility).toBe("pinned");
    expect(liveReg.sortVisibility).toBe("pinned");
    expect(liveReg.styleVisibility).toBe("more");
    expect(liveReg.showNewInGroup).toBe(true);
    expect(liveReg.showGroupActions).toBe(true);

    const liveCompact = projectAgentsDirectory(makeSnapshot(), "compact");
    expect(liveCompact.showNewAgentInline).toBe(false);
    expect(liveCompact.toolbarOrder).toEqual([AGENTS_DIR_TERMINAL_HISTORY]);

    const customized = projectAgentsDirectory(
      makeSnapshot([
        {
          region_id: uIPlacementRegionID("core/agents.directory-actions"),
          scope: uIPlacementScope("web:regular"),
          entries: [
            { id: uIPlacementID(AGENTS_DIR_SEARCH), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_DIR_FILTERS), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_DIR_GROUPING), visibility: "more" },
            { id: uIPlacementID(AGENTS_DIR_SORT), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_DIR_STYLE), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_DIR_NEW_TERMINAL), visibility: "pinned" },
            { id: uIPlacementID(AGENTS_DIR_SHELL), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_DIR_NEW_IN_GROUP), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_DIR_GROUP_ACTIONS), visibility: "hidden" },
          ],
          order: [uIPlacementID(AGENTS_DIR_NEW_TERMINAL), uIPlacementID(AGENTS_DIR_NEW_AGENT), uIPlacementID(AGENTS_DIR_TERMINAL_HISTORY)],
        },
      ]),
      "regular",
    );
    expect(customized.showSearch).toBe(false);
    expect(customized.showFilters).toBe(false);
    expect(customized.groupingVisibility).toBe("more");
    expect(customized.sortVisibility).toBe("hidden");
    expect(customized.styleVisibility).toBe("hidden");
    expect(customized.showNewInGroup).toBe(false);
    expect(customized.showGroupActions).toBe(false);
    expect(customized.toolbarOrder).toEqual([AGENTS_DIR_NEW_TERMINAL, AGENTS_DIR_NEW_AGENT, AGENTS_DIR_TERMINAL_HISTORY]);
    expect(customized.addMenuOrder).toEqual([AGENTS_DIR_NEW_TERMINAL, AGENTS_DIR_NEW_AGENT]);
  });
});

describe("core/agents.directory-actions DOM hosts", () => {
  it("wires AgentsDirectory, AgentsPage search, AgentsAdd, and AgentFilterMenu to live placements", async () => {
    const onNewAgent = vi.fn();
    placementsState.set(makeSnapshot());

    await act(async () => {
      root.render(
        <div>
          <AgentsPage route={{ name: "agent-list" }} onToggleSidebar={() => {}} onNewAgent={onNewAgent} />
          <div data-test-dir>
            <AgentsDirectory route={{ name: "agent-list" }} onNewAgent={onNewAgent} />
          </div>
        </div>,
      );
    });

    expect(host.querySelector(`[data-ui-placement="${AGENTS_DIR_SEARCH}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-test-dir] [data-ui-placement="${AGENTS_DIR_FILTERS}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-test-dir] [data-ui-placement="${AGENTS_DIR_TERMINAL_HISTORY}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-test-dir] [data-ui-placement="${AGENTS_DIR_NEW_AGENT}"]`)).not.toBeNull();

    // Hide search, filters, and terminal history; promote new-terminal and reorder before new-agent.
    await act(async () => {
      placementsState.set(
        makeSnapshot([
          {
            region_id: AGENTS_DIRECTORY_REGION,
            scope: uIPlacementScope("web:regular"),
            entries: [
              { id: uIPlacementID(AGENTS_DIR_SEARCH), visibility: "hidden" },
              { id: uIPlacementID(AGENTS_DIR_FILTERS), visibility: "hidden" },
              { id: uIPlacementID(AGENTS_DIR_TERMINAL_HISTORY), visibility: "hidden" },
              { id: uIPlacementID(AGENTS_DIR_NEW_TERMINAL), visibility: "pinned" },
            ],
            order: [uIPlacementID(AGENTS_DIR_NEW_TERMINAL), uIPlacementID(AGENTS_DIR_NEW_AGENT)],
          },
        ]),
      );
    });

    expect(host.querySelector(`[data-ui-placement="${AGENTS_DIR_SEARCH}"]`)).toBeNull();
    expect(host.querySelector(`[data-test-dir] [data-ui-placement="${AGENTS_DIR_FILTERS}"]`)).toBeNull();
    expect(host.querySelector(`[data-test-dir] [data-ui-placement="${AGENTS_DIR_TERMINAL_HISTORY}"]`)).toBeNull();
    const toolbarIds = [...host.querySelectorAll<HTMLElement>('[data-test-dir] [data-testid="agents-directory-toolbar"] [data-ui-placement]')].map(
      (el) => el.dataset.uiPlacement,
    );
    expect(toolbarIds).toEqual([AGENTS_DIR_NEW_TERMINAL, AGENTS_DIR_NEW_AGENT]);
  });

  it("reorders and hides AgentsAdd menu rows and respects AgentFilterMenu style/filter visibility", async () => {
    const anchor = document.createElement("button");
    document.body.append(anchor);
    placementsState.set(
      makeSnapshot([
        {
          region_id: AGENTS_DIRECTORY_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [
            { id: uIPlacementID(AGENTS_DIR_SHELL), visibility: "hidden" },
            { id: uIPlacementID(AGENTS_DIR_FILTERS), visibility: "hidden" },
          ],
          order: [uIPlacementID(AGENTS_DIR_NEW_TERMINAL), uIPlacementID(AGENTS_DIR_NEW_AGENT)],
        },
      ]),
    );

    await act(async () => {
      root.render(
        <div>
          <AgentsAdd header onNewAgent={() => {}} />
          <AgentFilterMenu
            anchor={anchor}
            filters={DEFAULT_DIMENSION_FILTERS}
            onChange={() => {}}
            facets={{ machines: [], projects: [], harnesses: [], models: [], pinned: 0 }}
            count={0}
            chatList={false}
            onToggleChatList={() => {}}
            onClose={() => {}}
          />
        </div>,
      );
    });

    // Open AgentsAdd menu and verify reordered items (New shell before New agent) with shell hidden.
    const plusBtn = host.querySelector<HTMLButtonElement>("button")!;
    await act(async () => plusBtn.click());
    const menuButtons = [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].map((el) => el.textContent?.trim() ?? "");
    const shellIdx = menuButtons.findIndex((text) => /new shell/i.test(text));
    const agentIdx = menuButtons.findIndex((text) => /new agent/i.test(text));
    expect(shellIdx).toBeGreaterThanOrEqual(0);
    expect(agentIdx).toBeGreaterThan(shellIdx);
    expect(menuButtons.some((text) => /^terminals$/i.test(text) || /open terminals/i.test(text))).toBe(false);
    // FilterMenu had filters hidden but style kept (`more`), so chat-list toggle stays while search scope is hidden.
    expect(menuButtons.some((text) => /chat list/i.test(text))).toBe(true);
    expect(menuButtons.some((text) => /search in/i.test(text))).toBe(false);

    anchor.remove();
  });
});
