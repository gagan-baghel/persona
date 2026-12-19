// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from "vitest";
import {
  addSplitPane,
  applySplitPreset,
  assignSplitPane,
  autoFillSplitPanes,
  closeSplitPane,
  collectPanes,
  countPanes,
  decodeDraggedSession,
  dockSessionIntoSplitPane,
  encodeDraggedSession,
  equalizeAllSplitBranches,
  getSplitStageState,
  MAX_SPLIT_PANES,
  MIN_PANE_RATIO,
  moveOrDockPane,
  normalizeSizes,
  openInFocusedOrEmptySplitPane,
  openSessionInSplitStage,
  resetSplitStageForTests,
  resolveFiveRegionDropDirection,
  setSplitBranchSizes,
  splitStagePane,
  splitWithTwoSessions,
  swapSplitPanes,
  toggleMaximizeSplitPane,
} from "./split-stage";
import { endSplitDrag, getActiveSplitDrag, parseSplitDragPayload, readSplitDragPayload, startSplitDrag } from "./split-drag";
import type { Session } from "./types";

function fakeSession(id: string, machine = "node-a"): Session {
  return {
    machine_id: machine,
    session_id: id,
    agent: "paseo",
    title: `Session ${id}`,
    cwd: "/tmp/project",
    state: "working",
    updated_at: "2026-12-06T00:00:00Z",
  } as Session;
}

beforeEach(() => {
  localStorage.clear();
  resetSplitStageForTests();
});

describe("split-stage layout model", () => {
  it("normalizes and clamps split ratios to MIN_PANE_RATIO", () => {
    const out = normalizeSizes([0.01, 0.99], 2);
    expect(out).toHaveLength(2);
    expect(out[0]).toBeGreaterThanOrEqual(MIN_PANE_RATIO - 1e-6);
    expect(out[0]! + out[1]!).toBeCloseTo(1, 6);
  });

  it("builds all layout presets and preserves existing assigned targets", () => {
    const first = collectPanes(getSplitStageState().layout)[0]!;
    assignSplitPane(first.id, { mid: "m1", sid: "s1" });

    applySplitPreset("grid-2x2");
    const gridPanes = collectPanes(getSplitStageState().layout);
    expect(gridPanes).toHaveLength(4);
    expect(gridPanes[0]!.target).toEqual({ mid: "m1", sid: "s1" });

    applySplitPreset("focus-left");
    const focusPanes = collectPanes(getSplitStageState().layout);
    expect(focusPanes).toHaveLength(3);
    expect(focusPanes[0]!.target).toEqual({ mid: "m1", sid: "s1" });
  });

  it("enforces MAX_SPLIT_PANES when splitting repeatedly", () => {
    for (let i = 0; i < 10; i += 1) {
      const panes = collectPanes(getSplitStageState().layout);
      splitStagePane(panes[0]!.id, i % 2 === 0 ? "horizontal" : "vertical");
    }
    expect(countPanes(getSplitStageState().layout)).toBe(MAX_SPLIT_PANES);
  });

  it("swaps instead of duplicating when assigning an already-open session", () => {
    const [p1, p2] = collectPanes(getSplitStageState().layout);
    assignSplitPane(p1!.id, { mid: "m1", sid: "s1" });
    assignSplitPane(p2!.id, { mid: "m1", sid: "s2" });

    assignSplitPane(p2!.id, { mid: "m1", sid: "s1" });
    const after = collectPanes(getSplitStageState().layout);
    expect(after[0]!.target).toEqual({ mid: "m1", sid: "s2" });
    expect(after[1]!.target).toEqual({ mid: "m1", sid: "s1" });
  });

  it("closes panes and clears the last remaining pane instead of emptying the tree", () => {
    const [p1, p2] = collectPanes(getSplitStageState().layout);
    assignSplitPane(p1!.id, { mid: "m1", sid: "s1" });
    closeSplitPane(p2!.id);
    expect(countPanes(getSplitStageState().layout)).toBe(1);

    const last = collectPanes(getSplitStageState().layout)[0]!;
    closeSplitPane(last.id);
    expect(countPanes(getSplitStageState().layout)).toBe(1);
    expect(collectPanes(getSplitStageState().layout)[0]!.target).toBeNull();
  });

  it("supports swap, resize, docking, autoFill, and openSessionInSplitStage", () => {
    autoFillSplitPanes([fakeSession("a"), fakeSession("b"), fakeSession("c")]);
    const [p1, p2] = collectPanes(getSplitStageState().layout);
    expect(p1!.target).toEqual({ mid: "node-a", sid: "a" });
    expect(p2!.target).toEqual({ mid: "node-a", sid: "b" });

    swapSplitPanes(p1!.id, p2!.id);
    expect(collectPanes(getSplitStageState().layout)[0]!.target?.sid).toBe("b");

    const root = getSplitStageState().layout;
    if (root.kind === "split") {
      setSplitBranchSizes(root.id, [0.7, 0.3]);
      const updated = getSplitStageState().layout;
      if (updated.kind === "split") {
        expect(updated.sizes[0]).toBeCloseTo(0.7, 4);
      }
    }

    openSessionInSplitStage({ mid: "node-a", sid: "c" });
    expect(countPanes(getSplitStageState().layout)).toBe(3);

    const targetPane = collectPanes(getSplitStageState().layout)[0]!;
    dockSessionIntoSplitPane(targetPane.id, "bottom", { mid: "node-a", sid: "d" });
    expect(countPanes(getSplitStageState().layout)).toBe(4);
  });

  it("resolves five-region drop coordinates and session drag payload", () => {
    expect(resolveFiveRegionDropDirection(50, 50, 100, 100)).toBe("center");
    expect(resolveFiveRegionDropDirection(10, 50, 100, 100)).toBe("left");
    expect(resolveFiveRegionDropDirection(90, 50, 100, 100)).toBe("right");
    expect(resolveFiveRegionDropDirection(50, 10, 100, 100)).toBe("top");
    expect(resolveFiveRegionDropDirection(50, 90, 100, 100)).toBe("bottom");

    const raw = encodeDraggedSession({ mid: "m1", sid: "s9" });
    expect(decodeDraggedSession(raw)).toEqual({ mid: "m1", sid: "s9" });
    expect(decodeDraggedSession("invalid-json")).toBeNull();
  });

  it("never duplicates a session on same-pane edge drop and clears maximize when opening another pane", () => {
    autoFillSplitPanes([fakeSession("a")]);
    const [p1, p2] = collectPanes(getSplitStageState().layout);
    expect(p1!.target).toEqual({ mid: "node-a", sid: "a" });
    expect(p2!.target).toBeNull();

    // Dragging session "a" onto its own pane's right edge must NOT create a duplicate pane.
    dockSessionIntoSplitPane(p1!.id, "right", { mid: "node-a", sid: "a" });
    const afterSelfDrop = collectPanes(getSplitStageState().layout);
    expect(afterSelfDrop).toHaveLength(2);
    expect(afterSelfDrop.filter((p) => p.target?.sid === "a")).toHaveLength(1);

    // Maximizing p1 then opening a brand-new session "b" into empty p2 must clear maximizedPaneId so p2 is visible.
    toggleMaximizeSplitPane(p1!.id);
    expect(getSplitStageState().maximizedPaneId).toBe(p1!.id);
    openSessionInSplitStage({ mid: "node-a", sid: "b" });
    expect(getSplitStageState().maximizedPaneId).toBeNull();
    expect(getSplitStageState().focusedPaneId).toBe(p2!.id);
  });

  it("moves and re-docks panes freely (2-col -> 2-row, swap, and at 6/6 max panes) and equalizes all branches", () => {
    autoFillSplitPanes([fakeSession("a"), fakeSession("b")]);
    const [p1, p2] = collectPanes(getSplitStageState().layout);
    const initialLayout = getSplitStageState().layout;
    expect(initialLayout.kind).toBe("split");
    if (initialLayout.kind === "split") {
      expect(initialLayout.direction).toBe("horizontal");
    }

    // Drag right pane onto the bottom edge of the left pane -> converts horizontal 2-col into vertical 2-row cleanly!
    moveOrDockPane(p2!.id, p1!.id, "bottom");
    const verticalLayout = getSplitStageState().layout;
    expect(countPanes(verticalLayout)).toBe(2);
    expect(verticalLayout.kind).toBe("split");
    if (verticalLayout.kind === "split") {
      expect(verticalLayout.direction).toBe("vertical");
      setSplitBranchSizes(verticalLayout.id, [0.72, 0.28]);
    }
    equalizeAllSplitBranches();
    const eq = getSplitStageState().layout;
    if (eq.kind === "split") {
      expect(eq.sizes[0]).toBeCloseTo(0.5, 4);
      expect(eq.sizes[1]).toBeCloseTo(0.5, 4);
    }

    // Add panes up to MAX_SPLIT_PANES (6) and verify moving a pane at 6/6 still re-docks without dropping any pane!
    for (let i = 0; i < 6; i++) addSplitPane();
    expect(countPanes(getSplitStageState().layout)).toBe(MAX_SPLIT_PANES);
    const six = collectPanes(getSplitStageState().layout);
    for (let i = 0; i < six.length; i++) {
      assignSplitPane(six[i]!.id, { mid: "node-a", sid: `s${i}` });
    }
    // Auto preset with 6 assigned sessions must preserve all 6 panes (never truncating to 4).
    applySplitPreset("auto");
    expect(countPanes(getSplitStageState().layout)).toBe(MAX_SPLIT_PANES);
    expect(collectPanes(getSplitStageState().layout).map((p) => p.target?.sid)).toEqual(["s0", "s1", "s2", "s3", "s4", "s5"]);

    // Self-drop is a true no-op and must not clear maximizedPaneId.
    const sixAfterAuto = collectPanes(getSplitStageState().layout);
    toggleMaximizeSplitPane(sixAfterAuto[0]!.id);
    moveOrDockPane(sixAfterAuto[0]!.id, sixAfterAuto[0]!.id, "left");
    expect(getSplitStageState().maximizedPaneId).toBe(sixAfterAuto[0]!.id);

    moveOrDockPane(sixAfterAuto[5]!.id, sixAfterAuto[0]!.id, "left");
    expect(countPanes(getSplitStageState().layout)).toBe(MAX_SPLIT_PANES);
  });

  it("handles sidebar clicks inside Split Stage, drag-to-split from single chat, and split-drag bus payloads", () => {
    autoFillSplitPanes([fakeSession("a"), fakeSession("b")]);
    const [p1, p2] = collectPanes(getSplitStageState().layout);

    // Clicking an already-open session focuses it without changing layout.
    openInFocusedOrEmptySplitPane({ mid: "node-a", sid: "b" });
    expect(getSplitStageState().focusedPaneId).toBe(p2!.id);
    expect(countPanes(getSplitStageState().layout)).toBe(2);

    // Clicking a new session replaces focused pane (p2) when no empty pane exists.
    openInFocusedOrEmptySplitPane({ mid: "node-b", sid: "l1" });
    expect(collectPanes(getSplitStageState().layout).map((p) => p.target)).toEqual([
      { mid: "node-a", sid: "a" },
      { mid: "node-b", sid: "l1" },
    ]);

    // Drag-to-split from a single chat creates a 2-pane split with the incoming session in the dropped side.
    splitWithTwoSessions({ mid: "node-a", sid: "cur" }, { mid: "node-b", sid: "inc" }, "bottom");
    const stacked = getSplitStageState().layout;
    expect(stacked.kind).toBe("split");
    if (stacked.kind === "split") {
      expect(stacked.direction).toBe("vertical");
    }
    expect(collectPanes(stacked).map((p) => p.target?.sid)).toEqual(["cur", "inc"]);

    // Drag bus preserves payload even when DataTransfer is unavailable.
    startSplitDrag({ kind: "pane", paneId: p1!.id, target: { mid: "node-b", sid: "l1" }, title: "Remote Node" });
    expect(getActiveSplitDrag()?.kind).toBe("pane");
    expect(readSplitDragPayload(null)).toEqual({
      kind: "pane",
      paneId: p1!.id,
      target: { mid: "node-b", sid: "l1" },
      title: "Remote Node",
    });
    expect(parseSplitDragPayload(`persona-split:${JSON.stringify({ kind: "session", mid: "node-b", sid: "s2" })}`)).toEqual({
      kind: "session",
      mid: "node-b",
      sid: "s2",
      title: undefined,
    });
    endSplitDrag();
    expect(getActiveSplitDrag()).toBeNull();
  });
});
