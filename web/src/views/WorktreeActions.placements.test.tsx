// @vitest-environment jsdom
// Focused regression tests for `core/agents.worktree-actions` (#28869 Phase 5-1):
// - Old Hub and default live recommendations preserve all 10 worktree menu actions and status notes
// - Hiding, reordering, and promoting entries works cleanly in ActiveWorktreeActions without dropping status notes
import { act, useSyncExternalStore } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const placementsState = vi.hoisted(() => {
  const listeners = new Set<() => void>();
  let value: import("../lib/ui-placements-client").PublicPlacements | undefined;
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

vi.mock("../lib/ui-placements-client", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../lib/ui-placements-client")>();
  return {
    ...orig,
    usePublicUIPlacements: () => useSyncExternalStore(placementsState.subscribe, placementsState.get, placementsState.get),
  };
});

import { initI18n } from "../i18n";
import { credentialOwner, setToken } from "../lib/api";
import { resetManagerChoice, setRosterDefault } from "../lib/manager-choice";
import type { PublicPlacements } from "../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementEntry,
} from "../lib/ui-placements-wire";
import type { MenuItem } from "../ui/menu-model";
import { ActiveWorktreeActions } from "./WorktreeActionsMenu";
import {
  WORKTREE_ACTIONS_DEFAULTS,
  WORKTREE_ACTIONS_ENTRY_IDS,
  WORKTREE_ACTIONS_REGION,
  WORKTREE_COPY_NAME,
  WORKTREE_COPY_PATH,
  WORKTREE_DELETE,
  WORKTREE_NEW_AGENT,
  WORKTREE_OPEN,
  WORKTREE_RENAME,
  applyWorktreeActionsPlacements,
  projectWorktreeActions,
} from "./worktree-actions-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  const entries: UIPlacementEntry[] = WORKTREE_ACTIONS_ENTRY_IDS.map((id) => ({
    id: uIPlacementID(id),
    visibility: WORKTREE_ACTIONS_DEFAULTS[id],
    binding: { hosts: ["web"] },
  }));
  const baseline: UIPlacementBucket[] = [{ region_id: WORKTREE_ACTIONS_REGION, scope: uIPlacementScope("global"), entries }];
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
  resetManagerChoice();
  setRosterDefault("m1");
  setToken("synthetic-worktree-placements");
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

describe("core/agents.worktree-actions projection and menu host", () => {
  it("preserves order and notes on older Hubs, and applies visibility/pin/reorder on live snapshots", () => {
    const raw: MenuItem[] = [
      { key: "open", label: "Open", onSelect: () => {} },
      { key: "new-agent", label: "New agent", onSelect: () => {} },
      { key: "copy-name", label: "Copy name", divider: true, onSelect: () => {} },
      { key: "copy-path", label: "Copy path", onSelect: () => {} },
      { key: "delete", label: "Delete", divider: true, danger: true, onSelect: () => {} },
      { key: "protected", label: "Protected worktree", note: true, onSelect: () => {} },
    ];

    expect(applyWorktreeActionsPlacements(raw, projectWorktreeActions(undefined, "regular")).map((i) => i.key)).toEqual([
      "open", "new-agent", "copy-name", "copy-path", "delete", "protected",
    ]);

    const snap = makeSnapshot([
      {
        region_id: WORKTREE_ACTIONS_REGION,
        scope: uIPlacementScope("web:regular"),
        entries: [
          { id: uIPlacementID(WORKTREE_COPY_PATH), visibility: "pinned" },
          { id: uIPlacementID(WORKTREE_COPY_NAME), visibility: "hidden" },
          { id: uIPlacementID(WORKTREE_DELETE), visibility: "hidden" },
        ],
        order: [uIPlacementID(WORKTREE_NEW_AGENT), uIPlacementID(WORKTREE_OPEN)],
      },
    ]);
    const applied = applyWorktreeActionsPlacements(raw, projectWorktreeActions(snap, "regular"));
    expect(applied.map((i) => i.key)).toEqual(["copy-path", "new-agent", "open", "protected"]);
    expect(applied[0]?.divider).toBeFalsy();
  });

  it("applies live placements inside ActiveWorktreeActions while preserving status notes", async () => {
    const anchor = document.createElement("button");
    document.body.append(anchor);
    const captured: MenuItem[][] = [];
    const owner = credentialOwner();
    const target = {
      owner,
      manager: "m1",
      machineId: "m1",
      host: "herdr" as const,
      workspaceId: "ws-1",
      cwd: "/repo/wt-1",
      label: "feature/demo",
    };

    const renderWith = async (snap: PublicPlacements | undefined) => {
      captured.length = 0;
      placementsState.set(snap);
      await act(async () => {
        root.render(
          <ActiveWorktreeActions
            request={{ id: 1, target, anchor }}
            registry={new Map()}
            deps={{
              credentialOwner: owner,
              isRequestCurrent: () => true,
              closeRequest: () => {},
              access: "full",
              linkedWorktree: true,
              machines: [{ id: "m1", manager: "m1", name: "Mac", online: true, engine_hosts: ["herdr"] } as never],
              catalog: {
                owner,
                manager: "m1",
                workspaces: [
                  {
                    id: "discovery-1",
                    machine_id: "m1",
                    source: "herdr",
                    source_id: "ws-1",
                    title: "feature/demo",
                    cwd: "/repo/wt-1",
                    branch: "feature/demo",
                    available: true,
                    online: true,
                    is_main: true,
                  } as never,
                ],
              },
              storeSessions: [{}, []],
              renderMenu: ({ items }) => {
                captured.push(items);
                return null;
              },
            }}
          />,
        );
      });
    };

    await renderWith(undefined);
    const defaultKeys = captured.at(-1)!.map((i) => i.key);
    expect(defaultKeys).toContain("open");
    expect(defaultKeys).toContain("copy-name");
    expect(defaultKeys).toContain("protected");

    await renderWith(
      makeSnapshot([
        {
          region_id: WORKTREE_ACTIONS_REGION,
          scope: uIPlacementScope("web:regular"),
          entries: [
            { id: uIPlacementID(WORKTREE_RENAME), visibility: "pinned" },
            { id: uIPlacementID(WORKTREE_COPY_NAME), visibility: "hidden" },
            { id: uIPlacementID(WORKTREE_DELETE), visibility: "hidden" },
          ],
        },
      ]),
    );
    const customKeys = captured.at(-1)!.map((i) => i.key);
    expect(customKeys).not.toContain("copy-name");
    expect(customKeys).not.toContain("delete");
    expect(customKeys.at(-1)).toBe("protected");

    anchor.remove();
  });
});
