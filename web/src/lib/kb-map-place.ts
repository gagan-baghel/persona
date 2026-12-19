// Where the topic tree map was left (Labs, kb_topic_tree): which nodes the person opened or closed and the node they last
// picked, kept in this browser only, for the selected assistant. Only the topic tree has node ids that stay the same when
// the map is rebuilt (`t:<slug>`, `t:<slug>/<subtopic>`), so only it keeps a place. Pure but for the storage calls.
import { storedValue, storeValue } from "./compatibility";
import type { MapNode } from "./kb-map";

const KEY = "persona.kbmap.place";
/** The most opened / closed nodes kept (the oldest change goes first) and the longest way down to the picked node. */
export const PLACE_MAX_FOLDS = 200;
export const PLACE_MAX_PATH = 16;

export interface Place {
  /** node id → closed? for every node the person changed from how it was first drawn, oldest first */
  folds: [string, boolean][];
  /** the picked node's way down from the top: the ids from a top-level topic to the node */
  sel: string[];
}

const EMPTY: Place = { folds: [], sel: [] };
const key = (scope: string) => `${KEY}:${scope}`;

const strings = (v: unknown, max: number): string[] => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string").slice(-max) : []);

export function readPlace(scope: string): Place {
  try {
    const raw = storedValue(key(scope));
    if (!raw) return EMPTY;
    const v = JSON.parse(raw) as { folds?: unknown; sel?: unknown };
    const folds = (Array.isArray(v.folds) ? v.folds : [])
      .filter((x): x is [string, boolean] => Array.isArray(x) && typeof x[0] === "string" && typeof x[1] === "boolean")
      .slice(-PLACE_MAX_FOLDS);
    return { folds, sel: strings(v.sel, PLACE_MAX_PATH) };
  } catch {
    return EMPTY;
  }
}

export function writePlace(scope: string, p: Place) {
  try {
    storeValue(key(scope), JSON.stringify({ folds: p.folds.slice(-PLACE_MAX_FOLDS), sel: p.sel.slice(-PLACE_MAX_PATH) }));
  } catch {
    // a full or blocked storage: the place is not kept, nothing else changes
  }
}

/** The place after a node was opened or closed: the latest change of a node is the only one kept. */
export function withFold(p: Place, id: string, closed: boolean): Place {
  return { ...p, folds: [...p.folds.filter(([x]) => x !== id), [id, closed] as [string, boolean]].slice(-PLACE_MAX_FOLDS) };
}

/** The place after a node was picked; the root (or nothing) clears the pick. */
export function withPick(p: Place, path: string[]): Place {
  return { ...p, sel: path.slice(-PLACE_MAX_PATH) };
}

/** A node's way down from the top-level topics, as the ids to keep (`parents` as the page has them). */
export function wayTo(id: string, parents: Map<string, MapNode | null>): string[] {
  const out = [id];
  for (let p = parents.get(id); p && p.kind !== "root"; p = parents.get(p.id)) out.unshift(p.id);
  return out;
}

/** The kept openings and closings drawn on a freshly built tree (only for nodes still there). */
export function applyFolds(root: MapNode, p: Place) {
  const by = new Map<string, MapNode>();
  const stack = [root];
  for (let n = stack.pop(); n; n = stack.pop()) {
    by.set(n.id, n);
    stack.push(...n.kids);
  }
  for (const [id, closed] of p.folds) {
    const n = by.get(id);
    if (n && n.kids.length) n.collapsed = closed;
  }
  return by;
}

/** The node to pick again: the picked one, or, when it is gone, the nearest above it that is still in the tree. The
 *  topics above it are opened, so it is drawn when the map first is. */
export function pickAgain(by: Map<string, MapNode>, p: Place): string {
  for (let i = p.sel.length - 1; i >= 0; i--) {
    if (!by.has(p.sel[i]!)) continue;
    for (const above of p.sel.slice(0, i)) {
      const n = by.get(above);
      if (n) n.collapsed = false;
    }
    return p.sel[i]!;
  }
  return "";
}
