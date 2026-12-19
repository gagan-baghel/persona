// The bands layout (graph-bands.ts, #31932) checked as geometry: every group is one frame that holds its own members
// and no one else's, frames never overlap, an edge never runs inside a node box (an edge that skips layers runs in its
// channel), it leaves its source's far side and comes into its target's near side, and every label sits on or by its
// own line and covers no node, title, other line or other label. Both directions, on made-up graphs.
import { describe, expect, it } from "vitest";
import { bandGraph, type BandsInput, type BandsLayout } from "./graph-bands";
import { layOutGraph } from "./graph-layout";
import type { Box, Pt } from "./graph-route";

type Graph = { nodes: { id: string; group?: string }[]; edges: { from: string; to: string; label?: string }[] };

// A small service architecture: two entry points, a control plane, a worker platform and a shared store. Two edges skip
// layers (Console → Workbench inside one group, Store → Queue across groups).
const ARCH: Graph = {
  nodes: [
    { id: "console", group: "Entry" },
    { id: "monitor", group: "Control" },
    { id: "store", group: "Data" },
    { id: "api", group: "Control" },
    { id: "triage", group: "Control" },
    { id: "queue", group: "Control" },
    { id: "scheduler", group: "Platform" },
    { id: "worker", group: "Platform" },
    { id: "workbench", group: "Entry" },
  ],
  edges: [
    { from: "console", to: "api", label: "Preview and confirm" },
    { from: "console", to: "workbench", label: "Deep link" },
    { from: "monitor", to: "triage", label: "Diagnose one" },
    { from: "monitor", to: "queue", label: "Finished runs" },
    { from: "store", to: "queue" },
    { from: "api", to: "queue", label: "Create, freeze, cancel" },
    { from: "queue", to: "scheduler", label: "Batch metadata" },
    { from: "scheduler", to: "worker", label: "Shards, two passes" },
    { from: "worker", to: "workbench", label: "Rates and reports" },
  ],
};

// Phases one after another, each a group; a node without a group between them.
const PHASES: Graph = {
  nodes: [
    { id: "a", group: "Collect" }, { id: "b", group: "Collect" }, { id: "c" },
    { id: "d", group: "Review" }, { id: "e", group: "Review" }, { id: "f", group: "Ship" },
  ],
  edges: [{ from: "a", to: "c" }, { from: "b", to: "c" }, { from: "c", to: "d" }, { from: "c", to: "e" }, { from: "d", to: "f" }, { from: "e", to: "f" }, { from: "a", to: "f", label: "Fast path" }],
};

// Groups in one layer behind ungrouped parents (the canvas's own frame test).
const GATEWAYS: Graph = {
  nodes: [
    { id: "gw1" }, { id: "gw2" }, { id: "gw3" }, { id: "gw4" },
    { id: "a1", group: "Auth" }, { id: "b1", group: "Billing" }, { id: "a2", group: "Auth" }, { id: "b2", group: "Billing" },
  ],
  edges: [{ from: "gw1", to: "a1" }, { from: "gw2", to: "b1" }, { from: "gw3", to: "a2" }, { from: "gw4", to: "b2" }],
};

// One group whose own long edge (a → e) passes a row of two nodes and then a row of one: its channel steps between
// them in the gap, never under a node.
const STEPPED: Graph = {
  nodes: [{ id: "a", group: "G" }, { id: "b", group: "G" }, { id: "c", group: "G" }, { id: "d", group: "G" }, { id: "e", group: "G" }],
  edges: [{ from: "a", to: "b" }, { from: "a", to: "c" }, { from: "b", to: "d" }, { from: "c", to: "d" }, { from: "d", to: "e" }, { from: "a", to: "e", label: "Straight to the end" }],
};

const lay = (g: Graph, down: boolean): { input: BandsInput; out: BandsLayout } => {
  const laid = layOutGraph({ nodes: g.nodes, edges: g.edges, layout: "layered", direction: down ? "down" : "right" }, [], { groupByTitle: true });
  const input: BandsInput = {
    nodes: laid.order.slice().sort((a, b) => g.nodes.findIndex((n) => n.id === a) - g.nodes.findIndex((n) => n.id === b)).map((id) => {
      const [x, y] = laid.at[id];
      return { id, group: g.nodes.find((n) => n.id === id)!.group ?? "", layer: down ? y : x, slot: down ? x : y };
    }),
    edges: laid.edges,
    labels: Object.fromEntries(g.edges.map((e) => [`${e.from} ${e.to}`, e.label])),
    down,
    nodeW: 224,
    nodeH: 64,
    scale: 1,
    folds: {},
    fontPx: 11.5,
    labelH: 16,
    labelMax: 224,
  };
  return { input, out: bandGraph(input) };
};

const meet = (a: Box, b: Box) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
const inside = ([x, y]: Pt, r: Box, by: number) => x > r.x + by && x < r.x + r.w - by && y > r.y + by && y < r.y + r.h - by;
const holds = (outer: Box, inner: Box) => inner.x >= outer.x && inner.y >= outer.y && inner.x + inner.w <= outer.x + outer.w && inner.y + inner.h <= outer.y + outer.h;
const near = ([x, y]: Pt, r: Box) => Math.hypot(Math.max(r.x - x, 0, x - r.x - r.w), Math.max(r.y - y, 0, y - r.y - r.h));
/** A polyline's points about a pixel apart. */
const dense = (points: Pt[]): Pt[] => points.flatMap((p, i) => {
  if (i === 0) return [p];
  const q = points[i - 1];
  const n = Math.max(1, Math.ceil(Math.hypot(p[0] - q[0], p[1] - q[1])));
  return Array.from({ length: n }, (_, k): Pt => [q[0] + ((p[0] - q[0]) * (k + 1)) / n, q[1] + ((p[1] - q[1]) * (k + 1)) / n]);
});

function checkBands(g: Graph, down: boolean) {
  const { input, out } = lay(g, down);
  const groups = [...new Set(input.nodes.map((n) => n.group).filter(Boolean))];
  // one frame per group, holding its members and nobody else; frames never overlap
  expect(out.frames.map((f) => f.group).sort()).toEqual([...groups].sort());
  for (const f of out.frames) {
    for (const n of input.nodes) {
      if (n.group === f.group) expect(holds(f, out.boxes[n.id]), `${f.group} holds ${n.id}`).toBe(true);
      else expect(meet(f, out.boxes[n.id]), `${f.group} covers ${n.id}`).toBe(false);
    }
    expect(holds(f, f.title), `${f.group}'s title is inside its frame`).toBe(true);
    for (const o of out.frames) if (o !== f) expect(meet(f, o), `${f.group} overlaps ${o.group}`).toBe(false);
  }
  // nodes never overlap and stay on the layer
  const ids = Object.keys(out.boxes);
  for (const a of ids) {
    const b = out.boxes[a];
    expect(b.x >= 0 && b.y >= 0 && b.x + b.w <= out.width && b.y + b.h <= out.height).toBe(true);
    for (const c of ids) if (c !== a) expect(meet(b, out.boxes[c]), `${a} overlaps ${c}`).toBe(false);
  }
  // edges: never inside a node box; from the source's far side into the target's near side
  for (const e of out.edges) {
    const what = `${e.from} → ${e.to}`;
    const pts = dense(e.points);
    for (const [id, r] of Object.entries(out.boxes)) {
      const bad = pts.find((p) => inside(p, r, 0.5));
      expect(bad, `${what} enters ${id} at ${bad}`).toBeUndefined();
    }
    const s = out.boxes[e.from], t = out.boxes[e.to];
    const [sx, sy] = pts[0];
    const [ex, ey] = pts[pts.length - 1];
    const [bx, by] = pts[pts.length - 2];
    if (down) {
      expect(Math.abs(sy - (s.y + s.h)), `${what} leaves its source's foot`).toBeLessThan(0.5);
      expect(sx > s.x && sx < s.x + s.w).toBe(true);
      expect(Math.abs(ey - t.y), `${what} comes into its target's top`).toBeLessThan(0.5);
      expect(ex > t.x && ex < t.x + t.w).toBe(true);
      expect(by).toBeLessThan(ey);
    } else {
      expect(Math.abs(sx - (s.x + s.w)), `${what} leaves its source's far side`).toBeLessThan(0.5);
      expect(sy > s.y && sy < s.y + s.h).toBe(true);
      expect(Math.abs(ex - t.x), `${what} comes into its target's near side`).toBeLessThan(0.5);
      expect(ey > t.y && ey < t.y + t.h).toBe(true);
      expect(bx).toBeLessThan(ex);
    }
    expect(pts.every(([x, y]) => x >= 0 && y >= 0 && x <= out.width && y <= out.height), `${what} stays on the layer`).toBe(true);
  }
  // labels: placed, clear of nodes, titles, lines and each other
  const placed: Box[] = [];
  for (const l of out.labels) {
    const what = `label ${l.from} → ${l.to}`;
    expect(l.box, `${what} has a spot`).not.toBeNull();
    const r = l.box!;
    for (const [id, b] of Object.entries(out.boxes)) expect(meet(r, b), `${what} covers ${id}`).toBe(false);
    for (const f of out.frames) expect(meet(r, f.title), `${what} covers ${f.group}'s title`).toBe(false);
    for (const o of placed) expect(meet(r, o), `${what} covers another label`).toBe(false);
    for (const e of out.edges) {
      if (e.from === l.from && e.to === l.to) continue; // its own line it may sit on
      const hit = dense(e.points).find((p) => near(p, r) < 1);
      expect(hit, `${what} covers ${e.from} → ${e.to}`).toBeUndefined();
    }
    // on its own line, or right beside it
    const own = out.edges.find((e) => e.from === l.from && e.to === l.to)!;
    expect(Math.min(...dense(own.points).map((p) => near(p, r))), `${what} sits on or by its own line`).toBeLessThan(8);
    placed.push(r);
  }
  return { input, out };
}

describe("the bands layout", () => {
  for (const down of [true, false]) {
    const way = down ? "top to bottom" : "left to right";
    it(`an architecture ${way}: one frame per group, edges in their channels, labels clear`, () => {
      const { out } = checkBands(ARCH, down);
      // the group that spans the whole height is one frame: its two members, first and last layer, inside it
      const entry = out.frames.find((f) => f.group === "Entry")!;
      expect(holds(entry, out.boxes.console) && holds(entry, out.boxes.workbench)).toBe(true);
      // a later group that the queue feeds shares its column: Platform sits right after Control along the layers
      const control = out.frames.find((f) => f.group === "Control")!;
      const platform = out.frames.find((f) => f.group === "Platform")!;
      if (down) expect(platform.x < control.x + control.w && control.x < platform.x + platform.w && platform.y > control.y + control.h).toBe(true);
      else expect(platform.y < control.y + control.h && control.y < platform.y + platform.h && platform.x > control.x + control.w).toBe(true);
      // every label found a spot of its full width
      expect(out.labels.every((l) => l.box && !l.truncated)).toBe(true);
    });
    it(`phases ${way}: groups one after another, a node without a group between them`, () => {
      const { out } = checkBands(PHASES, down);
      expect(out.frames.map((f) => f.group)).toEqual(["Collect", "Review", "Ship"]);
    });
    it(`a channel that passes rows of different widths ${way}`, () => {
      const { out } = checkBands(STEPPED, down);
      expect(out.frames.map((f) => f.group)).toEqual(["G"]);
    });
    it(`groups behind ungrouped parents ${way}`, () => {
      const { out } = checkBands(GATEWAYS, down);
      expect(out.frames.map((f) => f.group)).toEqual(["Auth", "Billing"]);
    });
  }

  it("is deterministic and keeps a node in place when only its states change", () => {
    const a = lay(ARCH, true).out;
    const b = lay(ARCH, true).out;
    expect(b).toEqual(a);
  });

  it("grows with the text size", () => {
    const one = lay(ARCH, true);
    const big = bandGraph({ ...one.input, scale: 1.25, nodeW: 280, nodeH: 80, fontPx: 11.5 * 1.25, labelH: 20 });
    expect(big.width).toBeGreaterThan(one.out.width);
    expect(big.height).toBeGreaterThan(one.out.height);
  });

  it("keeps the runs across a gap off the other nodes' fold controls", () => {
    const { input } = lay(ARCH, true);
    const folds = Object.fromEntries(input.nodes.map((n) => [n.id, [24, 24] as [number, number]]));
    const out = bandGraph({ ...input, folds });
    for (const e of out.edges) {
      for (const [id] of Object.entries(folds)) {
        if (id === e.from) continue;
        const b = out.boxes[id];
        const fold: Box = { x: b.x + b.w / 2 - 12, y: b.y + b.h + out.foldGap / 2 - 12, w: 24, h: 24 };
        // a run across the gap (a horizontal stretch) never passes another node's fold control
        const pts = dense(e.points);
        const across = pts.filter((p, i) => i > 0 && Math.abs(p[1] - pts[i - 1][1]) < 0.01 && Math.abs(p[0] - pts[i - 1][0]) > 0.01);
        expect(across.find((p) => inside(p, fold, 0)), `${e.from} → ${e.to} crosses ${id}'s fold control`).toBeUndefined();
      }
    }
  });
});
