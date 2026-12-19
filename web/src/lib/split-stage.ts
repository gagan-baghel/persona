// Multi-session split stage state machine and layout tree for Persona Web.
// Supports arbitrary recursive horizontal/vertical splits up to MAX_SPLIT_PANES,
// drag-to-resize proportions, 5-region drop docking, preset layouts, and localStorage persistence.
import { useSyncExternalStore } from "react";
import { SPLIT_SESSION_DRAG_MIME } from "./split-drag";
import type { Session } from "./types";

export { SPLIT_SESSION_DRAG_MIME };
export const MAX_SPLIT_PANES = 6;
export const MIN_PANE_RATIO = 0.16;
export const SPLIT_STAGE_STORAGE_KEY = "persona.splitStage.v1";

export type SplitPresetId = "auto" | "cols-2" | "cols-3" | "rows-2" | "grid-2x2" | "focus-left";
export type SplitDirection = "horizontal" | "vertical";
export type SplitDockRegion = "center" | "left" | "right" | "top" | "bottom";

export interface SplitSessionTarget {
  mid: string;
  sid: string;
}

export interface SplitPaneNode {
  kind: "pane";
  id: string;
  target: SplitSessionTarget | null;
}

export interface SplitContainerNode {
  kind: "split";
  id: string;
  direction: SplitDirection;
  sizes: number[];
  children: SplitStageNode[];
}

export type SplitStageNode = SplitPaneNode | SplitContainerNode;

export interface SplitStageState {
  layout: SplitStageNode;
  focusedPaneId: string | null;
  maximizedPaneId: string | null;
  activePreset: SplitPresetId;
}

let idCounter = 0;
function nextNodeId(prefix: string): string {
  idCounter += 1;
  return `${prefix}-${Date.now().toString(36)}-${idCounter.toString(36)}`;
}

export function sameTarget(a: SplitSessionTarget | null | undefined, b: SplitSessionTarget | null | undefined): boolean {
  if (!a || !b) return false;
  return a.mid === b.mid && a.sid === b.sid;
}

export function targetKey(t: SplitSessionTarget): string {
  return `${t.mid}\u0000${t.sid}`;
}

export function normalizeSizes(sizes: readonly number[], count: number): number[] {
  if (count <= 0) return [];
  if (count === 1) return [1];
  const minRatio = Math.min(MIN_PANE_RATIO, 1 / count);
  const raw = Array.from({ length: count }, (_, i) => {
    const v = sizes[i];
    return typeof v === "number" && Number.isFinite(v) && v > 0 ? v : 1 / count;
  });
  const total = raw.reduce((acc, v) => acc + v, 0);
  const out = raw.map((v) => (total > 0 ? v / total : 1 / count));
  const fixed = new Array<boolean>(count).fill(false);

  for (let iter = 0; iter < count; iter++) {
    let fixedSum = 0;
    let freeSum = 0;
    let newlyFixed = false;
    for (let i = 0; i < count; i++) {
      if (fixed[i]) {
        fixedSum += minRatio;
      } else if (out[i]! < minRatio - 1e-12) {
        fixed[i] = true;
        out[i] = minRatio;
        fixedSum += minRatio;
        newlyFixed = true;
      } else {
        freeSum += out[i]!;
      }
    }
    const remaining = Math.max(0, 1 - fixedSum);
    let freeCount = 0;
    for (let i = 0; i < count; i++) if (!fixed[i]) freeCount++;
    if (freeCount === 0) return new Array<number>(count).fill(1 / count);
    for (let i = 0; i < count; i++) {
      if (!fixed[i]) {
        out[i] = freeSum > 0 ? (out[i]! / freeSum) * remaining : remaining / freeCount;
      }
    }
    if (!newlyFixed) break;
  }
  return out;
}

export function collectPanes(node: SplitStageNode): SplitPaneNode[] {
  if (node.kind === "pane") return [node];
  return node.children.flatMap(collectPanes);
}

export function countPanes(node: SplitStageNode): number {
  if (node.kind === "pane") return 1;
  return node.children.reduce((acc, c) => acc + countPanes(c), 0);
}

export function findPaneById(node: SplitStageNode, paneId: string): SplitPaneNode | null {
  if (node.kind === "pane") return node.id === paneId ? node : null;
  for (const child of node.children) {
    const found = findPaneById(child, paneId);
    if (found) return found;
  }
  return null;
}

export function findPaneByTarget(node: SplitStageNode, target: SplitSessionTarget): SplitPaneNode | null {
  if (node.kind === "pane") return sameTarget(node.target, target) ? node : null;
  for (const child of node.children) {
    const found = findPaneByTarget(child, target);
    if (found) return found;
  }
  return null;
}

export function makePane(target: SplitSessionTarget | null = null, id?: string): SplitPaneNode {
  return { kind: "pane", id: id ?? nextNodeId("pane"), target };
}

export function buildPresetLayout(preset: SplitPresetId, existingTargets: readonly (SplitSessionTarget | null)[]): SplitStageNode {
  const unique: (SplitSessionTarget | null)[] = [];
  const seen = new Set<string>();
  for (const t of existingTargets) {
    if (!t) continue;
    const k = targetKey(t);
    if (seen.has(k)) continue;
    seen.add(k);
    unique.push(t);
  }
  const at = (i: number): SplitSessionTarget | null => unique[i] ?? null;

  if (preset === "auto" && unique.length >= 5) {
    return {
      kind: "split",
      id: nextNodeId("split"),
      direction: "vertical",
      sizes: [0.5, 0.5],
      children: [
        {
          kind: "split",
          id: nextNodeId("split"),
          direction: "horizontal",
          sizes: [1 / 3, 1 / 3, 1 / 3],
          children: [makePane(at(0)), makePane(at(1)), makePane(at(2))],
        },
        {
          kind: "split",
          id: nextNodeId("split"),
          direction: "horizontal",
          sizes: unique.length === 5 ? [0.5, 0.5] : [1 / 3, 1 / 3, 1 / 3],
          children:
            unique.length === 5
              ? [makePane(at(3)), makePane(at(4))]
              : [makePane(at(3)), makePane(at(4)), makePane(at(5))],
        },
      ],
    };
  }

  const effective: Exclude<SplitPresetId, "auto"> =
    preset === "auto"
      ? unique.length <= 2
        ? "cols-2"
        : unique.length === 3
          ? "cols-3"
          : "grid-2x2"
      : preset;

  switch (effective) {
    case "cols-2":
      return {
        kind: "split",
        id: nextNodeId("split"),
        direction: "horizontal",
        sizes: [0.5, 0.5],
        children: [makePane(at(0)), makePane(at(1))],
      };
    case "cols-3":
      return {
        kind: "split",
        id: nextNodeId("split"),
        direction: "horizontal",
        sizes: [1 / 3, 1 / 3, 1 / 3],
        children: [makePane(at(0)), makePane(at(1)), makePane(at(2))],
      };
    case "rows-2":
      return {
        kind: "split",
        id: nextNodeId("split"),
        direction: "vertical",
        sizes: [0.5, 0.5],
        children: [makePane(at(0)), makePane(at(1))],
      };
    case "grid-2x2":
      return {
        kind: "split",
        id: nextNodeId("split"),
        direction: "vertical",
        sizes: [0.5, 0.5],
        children: [
          {
            kind: "split",
            id: nextNodeId("split"),
            direction: "horizontal",
            sizes: [0.5, 0.5],
            children: [makePane(at(0)), makePane(at(1))],
          },
          {
            kind: "split",
            id: nextNodeId("split"),
            direction: "horizontal",
            sizes: [0.5, 0.5],
            children: [makePane(at(2)), makePane(at(3))],
          },
        ],
      };
    case "focus-left":
      return {
        kind: "split",
        id: nextNodeId("split"),
        direction: "horizontal",
        sizes: [0.62, 0.38],
        children: [
          makePane(at(0)),
          {
            kind: "split",
            id: nextNodeId("split"),
            direction: "vertical",
            sizes: [0.5, 0.5],
            children: [makePane(at(1)), makePane(at(2))],
          },
        ],
      };
  }
}

function simplifyTree(node: SplitStageNode): SplitStageNode {
  if (node.kind === "pane") return node;
  const flattened: SplitStageNode[] = [];
  const rawSizes: number[] = [];
  const parentSizes = normalizeSizes(node.sizes, node.children.length);
  for (let i = 0; i < node.children.length; i += 1) {
    const child = simplifyTree(node.children[i]!);
    const weight = parentSizes[i] ?? 1 / node.children.length;
    if (child.kind === "split" && child.direction === node.direction) {
      const childSizes = normalizeSizes(child.sizes, child.children.length);
      for (let j = 0; j < child.children.length; j += 1) {
        flattened.push(child.children[j]!);
        rawSizes.push(weight * (childSizes[j] ?? 1 / child.children.length));
      }
    } else {
      flattened.push(child);
      rawSizes.push(weight);
    }
  }
  if (flattened.length === 0) return makePane(null);
  if (flattened.length === 1) return flattened[0]!;
  return {
    ...node,
    children: flattened,
    sizes: normalizeSizes(rawSizes, flattened.length),
  };
}

export function assignPaneInTree(node: SplitStageNode, paneId: string, target: SplitSessionTarget | null): SplitStageNode {
  if (node.kind === "pane") {
    return node.id === paneId ? { ...node, target } : node;
  }
  let changed = false;
  const children = node.children.map((c) => {
    const next = assignPaneInTree(c, paneId, target);
    if (next !== c) changed = true;
    return next;
  });
  return changed ? { ...node, children } : node;
}

export function splitPaneInTree(
  node: SplitStageNode,
  paneId: string,
  direction: SplitDirection,
  newTarget: SplitSessionTarget | null = null,
  placeBefore = false,
): { tree: SplitStageNode; createdPaneId: string | null } {
  if (countPanes(node) >= MAX_SPLIT_PANES) {
    return { tree: node, createdPaneId: null };
  }
  let createdPaneId: string | null = null;
  const visit = (cur: SplitStageNode): SplitStageNode => {
    if (cur.kind === "pane") {
      if (cur.id !== paneId) return cur;
      const fresh = makePane(newTarget);
      createdPaneId = fresh.id;
      return {
        kind: "split",
        id: nextNodeId("split"),
        direction,
        sizes: [0.5, 0.5],
        children: placeBefore ? [fresh, cur] : [cur, fresh],
      };
    }
    let changed = false;
    const children = cur.children.map((c) => {
      const next = visit(c);
      if (next !== c) changed = true;
      return next;
    });
    return changed ? { ...cur, children } : cur;
  };
  const next = simplifyTree(visit(node));
  return { tree: next, createdPaneId };
}

export function closePaneInTree(node: SplitStageNode, paneId: string): SplitStageNode {
  if (countPanes(node) <= 1) {
    return node.kind === "pane" && node.id === paneId ? { ...node, target: null } : node;
  }
  const remove = (cur: SplitStageNode): SplitStageNode | null => {
    if (cur.kind === "pane") return cur.id === paneId ? null : cur;
    const keptChildren: SplitStageNode[] = [];
    const keptSizes: number[] = [];
    const norm = normalizeSizes(cur.sizes, cur.children.length);
    for (let i = 0; i < cur.children.length; i += 1) {
      const next = remove(cur.children[i]!);
      if (next) {
        keptChildren.push(next);
        keptSizes.push(norm[i]!);
      }
    }
    if (keptChildren.length === 0) return null;
    if (keptChildren.length === 1) return keptChildren[0]!;
    return {
      ...cur,
      children: keptChildren,
      sizes: normalizeSizes(keptSizes, keptChildren.length),
    };
  };
  return simplifyTree(remove(node) ?? makePane(null));
}

export function updateSplitSizesInTree(node: SplitStageNode, splitId: string, sizes: readonly number[]): SplitStageNode {
  if (node.kind === "pane") return node;
  if (node.id === splitId) {
    return { ...node, sizes: normalizeSizes(sizes, node.children.length) };
  }
  let changed = false;
  const children = node.children.map((c) => {
    const next = updateSplitSizesInTree(c, splitId, sizes);
    if (next !== c) changed = true;
    return next;
  });
  return changed ? { ...node, children } : node;
}

export function swapPanesInTree(node: SplitStageNode, aId: string, bId: string): SplitStageNode {
  if (aId === bId) return node;
  const paneA = findPaneById(node, aId);
  const paneB = findPaneById(node, bId);
  if (!paneA || !paneB) return node;
  const targetA = paneA.target;
  const targetB = paneB.target;
  const step1 = assignPaneInTree(node, aId, targetB);
  return assignPaneInTree(step1, bId, targetA);
}

/** Resolve pointer drop coordinates inside a pane rectangle into one of 5 docking regions. */
export function resolveFiveRegionDropDirection(
  relX: number,
  relY: number,
  width: number,
  height: number,
): SplitDockRegion {
  if (width <= 0 || height <= 0) return "center";
  const nx = Math.max(0, Math.min(1, relX / width));
  const ny = Math.max(0, Math.min(1, relY / height));
  const edge = 0.28;
  const dLeft = nx;
  const dRight = 1 - nx;
  const dTop = ny;
  const dBottom = 1 - ny;
  const minDist = Math.min(dLeft, dRight, dTop, dBottom);
  if (minDist > edge) return "center";
  if (minDist === dLeft) return "left";
  if (minDist === dRight) return "right";
  if (minDist === dTop) return "top";
  return "bottom";
}

export function encodeDraggedSession(target: SplitSessionTarget): string {
  return JSON.stringify({ mid: target.mid, sid: target.sid });
}

export function decodeDraggedSession(raw: string | null | undefined): SplitSessionTarget | null {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object") return null;
    const obj = parsed as Record<string, unknown>;
    if (typeof obj.mid === "string" && obj.mid && typeof obj.sid === "string" && obj.sid) {
      return { mid: obj.mid, sid: obj.sid };
    }
  } catch {
    return null;
  }
  return null;
}

function isValidTarget(v: unknown): v is SplitSessionTarget | null {
  if (v === null) return true;
  if (!v || typeof v !== "object") return false;
  const o = v as Record<string, unknown>;
  return typeof o.mid === "string" && o.mid.length > 0 && typeof o.sid === "string" && o.sid.length > 0;
}

function parseNode(v: unknown, depth = 0): SplitStageNode | null {
  if (depth > 8 || !v || typeof v !== "object") return null;
  const o = v as Record<string, unknown>;
  if (o.kind === "pane" && typeof o.id === "string" && o.id && isValidTarget(o.target)) {
    return { kind: "pane", id: o.id, target: o.target };
  }
  if (
    o.kind === "split" &&
    typeof o.id === "string" &&
    o.id &&
    (o.direction === "horizontal" || o.direction === "vertical") &&
    Array.isArray(o.children) &&
    o.children.length >= 2
  ) {
    const children: SplitStageNode[] = [];
    for (const child of o.children) {
      const parsed = parseNode(child, depth + 1);
      if (!parsed) return null;
      children.push(parsed);
    }
    const rawSizes = Array.isArray(o.sizes) ? o.sizes.filter((x): x is number => typeof x === "number") : [];
    return {
      kind: "split",
      id: o.id,
      direction: o.direction,
      sizes: normalizeSizes(rawSizes, children.length),
      children,
    };
  }
  return null;
}

function defaultState(): SplitStageState {
  const layout = buildPresetLayout("cols-2", []);
  const panes = collectPanes(layout);
  return {
    layout,
    focusedPaneId: panes[0]?.id ?? null,
    maximizedPaneId: null,
    activePreset: "cols-2",
  };
}

function readPersistedState(): SplitStageState {
  try {
    const raw = localStorage.getItem(SPLIT_STAGE_STORAGE_KEY);
    if (!raw) return defaultState();
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const layout = parseNode(parsed.layout);
    if (!layout || countPanes(layout) > MAX_SPLIT_PANES) return defaultState();
    const panes = collectPanes(layout);
    const focused =
      typeof parsed.focusedPaneId === "string" && panes.some((p) => p.id === parsed.focusedPaneId)
        ? parsed.focusedPaneId
        : (panes[0]?.id ?? null);
    const preset: SplitPresetId =
      parsed.activePreset === "auto" ||
      parsed.activePreset === "cols-2" ||
      parsed.activePreset === "cols-3" ||
      parsed.activePreset === "rows-2" ||
      parsed.activePreset === "grid-2x2" ||
      parsed.activePreset === "focus-left"
        ? parsed.activePreset
        : "cols-2";
    return {
      layout: deduplicateLayoutTargets(simplifyTree(layout)),
      focusedPaneId: focused,
      maximizedPaneId: null,
      activePreset: preset,
    };
  } catch {
    return defaultState();
  }
}

let state: SplitStageState = readPersistedState();
const listeners = new Set<() => void>();

function persist(next: SplitStageState) {
  try {
    localStorage.setItem(
      SPLIT_STAGE_STORAGE_KEY,
      JSON.stringify({
        layout: next.layout,
        focusedPaneId: next.focusedPaneId,
        activePreset: next.activePreset,
      }),
    );
  } catch {
    // Ignore storage quota/privacy failures.
  }
}

function deduplicateLayoutTargets(node: SplitStageNode, seen = new Set<string>()): SplitStageNode {
  if (node.kind === "pane") {
    if (!node.target) return node;
    const key = targetKey(node.target);
    if (seen.has(key)) {
      return { ...node, target: null };
    }
    seen.add(key);
    return node;
  }
  let changed = false;
  const children = node.children.map((child) => {
    const next = deduplicateLayoutTargets(child, seen);
    if (next !== child) changed = true;
    return next;
  });
  return changed ? { ...node, children } : node;
}

function commit(next: SplitStageState) {
  const dedupedLayout = deduplicateLayoutTargets(next.layout);
  const panes = collectPanes(dedupedLayout);
  const focusedPaneId =
    next.focusedPaneId && panes.some((p) => p.id === next.focusedPaneId)
      ? next.focusedPaneId
      : (panes[0]?.id ?? null);
  const maximizedPaneId =
    next.maximizedPaneId && panes.some((p) => p.id === next.maximizedPaneId) ? next.maximizedPaneId : null;
  const clean: SplitStageState = {
    ...next,
    layout: dedupedLayout,
    focusedPaneId,
    maximizedPaneId,
  };
  state = clean;
  persist(clean);
  listeners.forEach((fn) => fn());
}

export function getSplitStageState(): SplitStageState {
  return state;
}

export function resetSplitStageForTests() {
  try {
    localStorage.removeItem(SPLIT_STAGE_STORAGE_KEY);
  } catch {
    // Ignore storage failures in headless tests.
  }
  state = defaultState();
  listeners.forEach((fn) => fn());
}

export function useSplitStageState(): SplitStageState {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => {
        listeners.delete(l);
      };
    },
    getSplitStageState,
    getSplitStageState,
  );
}

export function setFocusedSplitPane(paneId: string | null) {
  if (state.focusedPaneId === paneId) return;
  commit({ ...state, focusedPaneId: paneId });
}

export function toggleMaximizeSplitPane(paneId: string) {
  const next = state.maximizedPaneId === paneId ? null : paneId;
  commit({ ...state, maximizedPaneId: next, focusedPaneId: paneId });
}

export function applySplitPreset(preset: SplitPresetId, fallbackSessions: readonly Session[] = []) {
  const existing = collectPanes(state.layout).map((p) => p.target);
  const seen = new Set(existing.filter((t): t is SplitSessionTarget => Boolean(t)).map(targetKey));
  const filled: (SplitSessionTarget | null)[] = [...existing.filter((t): t is SplitSessionTarget => Boolean(t))];
  for (const s of fallbackSessions) {
    if (filled.length >= MAX_SPLIT_PANES) break;
    const t: SplitSessionTarget = { mid: s.machine_id, sid: s.session_id };
    const k = targetKey(t);
    if (!seen.has(k)) {
      seen.add(k);
      filled.push(t);
    }
  }
  const layout = buildPresetLayout(preset, filled);
  const panes = collectPanes(layout);
  commit({
    layout,
    focusedPaneId: panes[0]?.id ?? null,
    maximizedPaneId: null,
    activePreset: preset,
  });
}

export function assignSplitPane(paneId: string, target: SplitSessionTarget | null) {
  let layout = state.layout;
  const nextMax = state.maximizedPaneId && state.maximizedPaneId !== paneId ? null : state.maximizedPaneId;
  // Avoid duplicating the same live session in two panes: if already shown elsewhere, swap them cleanly.
  if (target) {
    const existing = findPaneByTarget(layout, target);
    if (existing && existing.id !== paneId) {
      layout = swapPanesInTree(layout, existing.id, paneId);
      commit({ ...state, layout, focusedPaneId: paneId, maximizedPaneId: nextMax });
      return;
    }
  }
  layout = assignPaneInTree(layout, paneId, target);
  commit({ ...state, layout, focusedPaneId: paneId, maximizedPaneId: nextMax });
}

export function splitStagePane(paneId: string, direction: SplitDirection, target: SplitSessionTarget | null = null) {
  const { tree, createdPaneId } = splitPaneInTree(state.layout, paneId, direction, target);
  if (!createdPaneId) return;
  commit({
    ...state,
    layout: tree,
    focusedPaneId: createdPaneId,
    maximizedPaneId: null,
  });
}

export function closeSplitPane(paneId: string) {
  const layout = closePaneInTree(state.layout, paneId);
  const panes = collectPanes(layout);
  const focusedPaneId =
    state.focusedPaneId && panes.some((p) => p.id === state.focusedPaneId)
      ? state.focusedPaneId
      : (panes[0]?.id ?? null);
  const maximizedPaneId =
    state.maximizedPaneId && panes.some((p) => p.id === state.maximizedPaneId) ? state.maximizedPaneId : null;
  commit({ ...state, layout, focusedPaneId, maximizedPaneId });
}

export function setSplitBranchSizes(splitId: string, sizes: readonly number[]) {
  const layout = updateSplitSizesInTree(state.layout, splitId, sizes);
  commit({ ...state, layout });
}

export function equalizeSplitBranch(splitId: string) {
  const findSplit = (n: SplitStageNode): SplitContainerNode | null => {
    if (n.kind === "pane") return null;
    if (n.id === splitId) return n;
    for (const c of n.children) {
      const found = findSplit(c);
      if (found) return found;
    }
    return null;
  };
  const branch = findSplit(state.layout);
  if (!branch) return;
  const equal = branch.children.map(() => 1 / branch.children.length);
  setSplitBranchSizes(splitId, equal);
}

/** Recursively reset every split container in the layout back to equal proportions. */
export function equalizeAllSplitBranches() {
  const walk = (n: SplitStageNode): SplitStageNode => {
    if (n.kind === "pane") return n;
    const children = n.children.map(walk);
    const equal = children.map(() => 1 / children.length);
    return { ...n, children, sizes: equal };
  };
  commit({ ...state, layout: walk(state.layout) });
}

/** Add a new empty pane by splitting the focused pane (alternating direction cleanly). */
export function addSplitPane() {
  const panes = collectPanes(state.layout);
  if (panes.length >= MAX_SPLIT_PANES) return;
  const anchor =
    state.focusedPaneId && panes.some((p) => p.id === state.focusedPaneId)
      ? state.focusedPaneId
      : panes[panes.length - 1]?.id;
  if (!anchor) return;
  const direction: SplitDirection = panes.length >= 2 && panes.length % 2 === 0 ? "vertical" : "horizontal";
  splitStagePane(anchor, direction, null);
}

export function swapSplitPanes(aId: string, bId: string) {
  const layout = swapPanesInTree(state.layout, aId, bId);
  commit({ ...state, layout, focusedPaneId: bId, maximizedPaneId: null });
}

/** Move or swap an existing split pane onto any of the 5 dock regions of another pane. */
export function moveOrDockPane(sourcePaneId: string, targetPaneId: string, region: SplitDockRegion) {
  if (sourcePaneId === targetPaneId) {
    return;
  }
  const sourcePane = findPaneById(state.layout, sourcePaneId);
  const targetPane = findPaneById(state.layout, targetPaneId);
  if (!sourcePane || !targetPane) return;

  if (region === "center") {
    swapSplitPanes(sourcePaneId, targetPaneId);
    return;
  }

  // Close the source slot first so moving never wastes a pane slot or leaves an empty hole (works even at 6/6 panes).
  const withoutSource = closePaneInTree(state.layout, sourcePaneId);
  const direction: SplitDirection = region === "left" || region === "right" ? "horizontal" : "vertical";
  const placeBefore = region === "left" || region === "top";
  const { tree, createdPaneId } = splitPaneInTree(withoutSource, targetPaneId, direction, sourcePane.target, placeBefore);
  if (!createdPaneId) {
    swapSplitPanes(sourcePaneId, targetPaneId);
    return;
  }
  commit({
    ...state,
    layout: tree,
    focusedPaneId: createdPaneId,
    maximizedPaneId: null,
  });
}

/** Open a sidebar session while already inside Split Stage: focus if open, else fill empty pane, else replace focused pane. */
export function openInFocusedOrEmptySplitPane(target: SplitSessionTarget) {
  const existing = findPaneByTarget(state.layout, target);
  if (existing) {
    commit({ ...state, focusedPaneId: existing.id, maximizedPaneId: null });
    return;
  }
  const panes = collectPanes(state.layout);
  const empty = panes.find((p) => !p.target);
  if (empty) {
    assignSplitPane(empty.id, target);
    return;
  }
  const targetId =
    state.focusedPaneId && panes.some((p) => p.id === state.focusedPaneId)
      ? state.focusedPaneId
      : panes[0]?.id;
  if (targetId) {
    assignSplitPane(targetId, target);
  }
}

/** Enter Split Stage directly by dragging an incoming session onto the right/bottom/left/top edge of the active single chat. */
export function splitWithTwoSessions(
  current: SplitSessionTarget,
  incoming: SplitSessionTarget,
  region: Exclude<SplitDockRegion, "center"> = "right",
) {
  if (sameTarget(current, incoming)) {
    openSessionInSplitStage(current);
    return;
  }
  const direction: SplitDirection = region === "left" || region === "right" ? "horizontal" : "vertical";
  const placeBefore = region === "left" || region === "top";
  const currentPane = makePane(current);
  const incomingPane = makePane(incoming);
  const children: SplitStageNode[] = placeBefore ? [incomingPane, currentPane] : [currentPane, incomingPane];
  const layout: SplitContainerNode = {
    kind: "split",
    id: nextNodeId("split"),
    direction,
    sizes: [0.5, 0.5],
    children,
  };
  commit({
    layout,
    focusedPaneId: incomingPane.id,
    maximizedPaneId: null,
    activePreset: direction === "horizontal" ? "cols-2" : "rows-2",
  });
}

export function dockSessionIntoSplitPane(targetPaneId: string, region: SplitDockRegion, session: SplitSessionTarget) {
  if (region === "center") {
    assignSplitPane(targetPaneId, session);
    return;
  }
  const existing = findPaneByTarget(state.layout, session);
  // If already shown in another pane, move that pane cleanly (no empty hole, works even at MAX_SPLIT_PANES).
  if (existing) {
    moveOrDockPane(existing.id, targetPaneId, region);
    return;
  }
  const direction: SplitDirection = region === "left" || region === "right" ? "horizontal" : "vertical";
  const placeBefore = region === "left" || region === "top";
  const { tree, createdPaneId } = splitPaneInTree(state.layout, targetPaneId, direction, session, placeBefore);
  if (!createdPaneId) {
    assignSplitPane(targetPaneId, session);
    return;
  }
  commit({
    ...state,
    layout: tree,
    focusedPaneId: createdPaneId,
    maximizedPaneId: null,
  });
}

/** Auto-fill empty panes (or all panes when force=true) with prioritized unique sessions. */
export function autoFillSplitPanes(sessions: readonly Session[], force = false) {
  const panes = collectPanes(state.layout);
  const used = new Set<string>();
  if (!force) {
    for (const p of panes) {
      if (p.target) used.add(targetKey(p.target));
    }
  }
  const pool: SplitSessionTarget[] = [];
  for (const s of sessions) {
    const t = { mid: s.machine_id, sid: s.session_id };
    const k = targetKey(t);
    if (!used.has(k)) {
      used.add(k);
      pool.push(t);
    }
  }
  let layout = state.layout;
  let idx = 0;
  for (const p of panes) {
    if (!force && p.target) continue;
    const next = pool[idx];
    if (!next) break;
    idx += 1;
    layout = assignPaneInTree(layout, p.id, next);
  }
  if (layout !== state.layout) {
    commit({ ...state, layout });
  }
}

/** Open a specific session inside the Split Stage: focus if already present, else fill an empty pane, else split. */
export function openSessionInSplitStage(target: SplitSessionTarget) {
  const existing = findPaneByTarget(state.layout, target);
  if (existing) {
    commit({ ...state, focusedPaneId: existing.id, maximizedPaneId: null });
    return;
  }
  const panes = collectPanes(state.layout);
  const empty = panes.find((p) => !p.target);
  if (empty) {
    assignSplitPane(empty.id, target);
    return;
  }
  const anchor = state.focusedPaneId && panes.some((p) => p.id === state.focusedPaneId)
    ? state.focusedPaneId
    : panes[panes.length - 1]?.id;
  if (anchor && panes.length < MAX_SPLIT_PANES) {
    splitStagePane(anchor, "horizontal", target);
    return;
  }
  if (anchor) {
    assignSplitPane(anchor, target);
  }
}
