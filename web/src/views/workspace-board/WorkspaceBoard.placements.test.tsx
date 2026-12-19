// @vitest-environment jsdom
// Focused regression tests for `core/agents.workspace-board-toolbar` (#28869 Phase 5-1):
// - Old Hub and default live recommendations preserve legacy card/column menu order and Select cards button
// - Hiding board-select, board-move, board-pin, board-rename, board-reorder updates BulkControls and menus
// - Reordering or pinning entries updates card/column menu order while keeping Archive/Delete host-protected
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

vi.mock("../../lib/ui-placements-client", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../lib/ui-placements-client")>();
  return {
    ...orig,
    usePublicUIPlacements: () => useSyncExternalStore(placementsState.subscribe, placementsState.get, placementsState.get),
  };
});

import { initI18n } from "../../i18n";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
} from "../../lib/ui-placements-wire";
import type { BoardCard, BoardState } from "../../lib/workspace-board";
import { BulkControls } from "./BulkControls";
import {
  BOARD_MOVE,
  BOARD_PIN,
  BOARD_RENAME,
  BOARD_REORDER,
  BOARD_SELECT,
  WORKSPACE_BOARD_DEFAULTS,
  WORKSPACE_BOARD_ENTRY_IDS,
  WORKSPACE_BOARD_TOOLBAR_REGION,
  projectWorkspaceBoard,
} from "./workspace-board-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  const entries: UIPlacementEntry[] = WORKSPACE_BOARD_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: WORKSPACE_BOARD_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
  const baseline: UIPlacementBucket[] = [{ region_id: WORKSPACE_BOARD_TOOLBAR_REGION, scope: uIPlacementScope("global"), entries }];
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

const sampleCard: BoardCard = {
  id: "card-1",
  column_id: "col-1",
  title: "API Service",
  machine_id: "m1",
  cwd: "/repo/api",
  pinned: false,
  archived: false,
} as unknown as BoardCard;

const sampleBoard: BoardState = {
  revision: 1,
  batch_cards: true,
  columns: [
    { id: "col-1", title: "Active" },
    { id: "col-2", title: "Review" },
  ],
  cards: [sampleCard],
} as unknown as BoardState;

let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  await initI18n("en");
  placementsState.set(undefined);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  placementsState.set(undefined);
});

describe("core/agents.workspace-board-toolbar projection and BulkControls", () => {
  it("preserves legacy menu order on older Hubs and default live recommendations, and honors overrides", () => {
    const legacy = projectWorkspaceBoard(undefined, "regular");
    expect(legacy.showSelect).toBe(true);
    expect(legacy.cardMenuOrder).toEqual([BOARD_RENAME, BOARD_PIN, BOARD_REORDER, BOARD_MOVE]);
    expect(legacy.columnMenuOrder).toEqual([BOARD_RENAME, BOARD_REORDER]);

    const liveDefault = projectWorkspaceBoard(makeSnapshot(), "regular");
    expect(liveDefault.cardMenuOrder).toEqual([BOARD_RENAME, BOARD_PIN, BOARD_REORDER, BOARD_MOVE]);
    expect(liveDefault.columnMenuOrder).toEqual([BOARD_RENAME, BOARD_REORDER]);

    const customized = projectWorkspaceBoard(
      makeSnapshot([
        {
          region_id: WORKSPACE_BOARD_TOOLBAR_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [
            { id: uIPlacementID(BOARD_SELECT), visibility: "hidden" },
            { id: uIPlacementID(BOARD_PIN), visibility: "pinned" },
            { id: uIPlacementID(BOARD_REORDER), visibility: "hidden" },
          ],
          order: [uIPlacementID(BOARD_MOVE), uIPlacementID(BOARD_RENAME)],
        },
      ]),
      "regular",
    );
    expect(customized.showSelect).toBe(false);
    expect(customized.showReorder).toBe(false);
    expect(customized.cardMenuOrder).toEqual([BOARD_PIN, BOARD_MOVE, BOARD_RENAME]);
    expect(customized.columnMenuOrder).toEqual([BOARD_RENAME]);
  });

  it("governs Select cards, Bulk Move, and Bulk Pin in BulkControls while keeping Archive/Done host-protected", async () => {
    const inactiveSelection = {
      active: false,
      containerRef: () => {},
      selectedIDs: new Set<string>(),
      visibleIDs: new Set(["card-1"]),
      toggle: vi.fn(),
      clear: vi.fn(),
      start: vi.fn(),
      finish: vi.fn(),
      selectAll: vi.fn(),
      cards: [],
    };
    const activeSelection = {
      ...inactiveSelection,
      active: true,
      selectedIDs: new Set(["card-1"]),
      cards: [sampleCard],
    };

    placementsState.set(makeSnapshot());
    await act(async () => {
      root.render(
        <BulkControls board={sampleBoard} selection={inactiveSelection} busy={false} archived={false} onApply={async () => true} />,
      );
    });
    expect(host.querySelector(`[data-ui-placement="${BOARD_SELECT}"]`)).not.toBeNull();

    // Hide Select cards
    await act(async () => {
      placementsState.set(
        makeSnapshot([
          {
            region_id: WORKSPACE_BOARD_TOOLBAR_REGION,
            scope: uIPlacementScope("web:regular"),
            entries: [{ id: uIPlacementID(BOARD_SELECT), visibility: "hidden" }],
          },
        ]),
      );
    });
    expect(host.querySelector(`[data-ui-placement="${BOARD_SELECT}"]`)).toBeNull();

    // Active selection with board-move and board-pin hidden still shows host-protected Archive & Done.
    await act(async () => {
      placementsState.set(
        makeSnapshot([
          {
            region_id: WORKSPACE_BOARD_TOOLBAR_REGION,
            scope: uIPlacementScope("web:regular"),
            entries: [
              { id: uIPlacementID(BOARD_MOVE), visibility: "hidden" },
              { id: uIPlacementID(BOARD_PIN), visibility: "hidden" },
            ],
          },
        ]),
      );
      root.render(
        <BulkControls board={sampleBoard} selection={activeSelection} busy={false} archived={false} onApply={async () => true} />,
      );
    });
    expect(host.querySelector(`[data-ui-placement="${BOARD_MOVE}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${BOARD_PIN}"]`)).toBeNull();
    const buttons = [...host.querySelectorAll("button")].map((b) => b.textContent?.trim() ?? "");
    expect(buttons.some((label) => /done/i.test(label))).toBe(true);
    expect(buttons.some((label) => /archive/i.test(label))).toBe(true);
  });
});
