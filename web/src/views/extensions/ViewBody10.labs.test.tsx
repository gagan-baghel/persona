// @vitest-environment jsdom
// Settings › Labs "Graph cards that fit a phone" (lib/labs.ts GRAPH_NARROW_KEY), as the web draws a graph with it:
// off, the canvas is exactly the one ViewBody10.test.tsx checks (no arrowheads, one line per title, the page's
// interactive canvas whatever its width); on, every edge ends in a small arrowhead and a title wraps to two lines, and
// a canvas narrower than 600 px lays out a graph that sets no direction top to bottom, as a still preview tall enough
// for the drawing that lets a swipe scroll the chat and opens Full screen. Top to bottom, its lines and labels follow
// lib/graph-route.ts: checked here as geometry read back from the drawing (lines miss every node box and end on their
// target's top in an arrowhead; labels cover no node, fold control, line or other label and sit beside their own
// edge) on three graphs, narrow, in Full screen and on a wide page. Its pixels are checked by hand (light and dark).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readView, type UIItem } from "../../lib/extension-ui";
import { GRAPH_NARROW_KEY, writeGraphNarrowLab } from "../../lib/labs";
import { graphNarrowLabsSource } from "../../lib/labs-graph-narrow";
import { t } from "../../i18n";
import { CONFIGURATION_VERSION, type ConfigurationDocument } from "../../lib/configuration/contract";
import { forgetGraphStores, GraphCanvas } from "./ViewBody10";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});

// A flow of five steps with one fork that turns back left: no direction, so the lab may choose one.
const FLOW = {
  sections: [{ items: [{
    type: "graph",
    key: "flow",
    layout: "layered",
    nodes: [
      { id: "in", title: "Orders arrive from the shop and the web" },
      { id: "screen", title: "Screen" },
      { id: "match", title: "Match" },
      { id: "hold", title: "Hold" },
      { id: "count", title: "Count" },
    ],
    edges: [
      { from: "in", to: "screen" },
      { from: "screen", to: "match" },
      { from: "screen", to: "hold", tone: "caution" },
      { from: "hold", to: "count", label: "Decide held items" },
      { from: "match", to: "count" },
    ],
  }] }],
};

// The fictional order-intake flow of the screenshots (two edges skip rows: Duplicates → Daily count and Weekly count →
// Check), with no direction, so the lab turns it top to bottom.
const ORDER = {
  sections: [{ items: [{
    type: "graph",
    key: "order",
    layout: "layered",
    nodes: [
      { id: "src", title: "Orders in", subtitle: "Shop and web" },
      { id: "cand", title: "First pass", subtitle: "No model call" },
      { id: "distill", title: "① Identify", subtitle: "Model reads the card" },
      { id: "merge", title: "Matched", subtitle: "Merge into product" },
      { id: "prov", title: "② Hold", subtitle: "No match yet" },
      { id: "dedup", title: "③ Duplicates", subtitle: "Name → text → model" },
      { id: "daily", title: "Daily count" },
      { id: "weekly", title: "Weekly count" },
      { id: "check", title: "Check" },
      { id: "do", title: "Stock it", subtitle: "Undoable" },
      { id: "ask", title: "Ask you", subtitle: "You confirm" },
    ],
    edges: [
      { from: "src", to: "cand" },
      { from: "cand", to: "distill" },
      { from: "distill", to: "merge" },
      { from: "distill", to: "prov", tone: "caution" },
      { from: "prov", to: "daily", label: "Decide held items" },
      { from: "dedup", to: "daily" },
      { from: "dedup", to: "weekly" },
      { from: "daily", to: "check" },
      { from: "weekly", to: "check" },
      { from: "check", to: "do", tone: "positive" },
      { from: "check", to: "ask", label: "Merge this kind" },
    ],
  }] }],
};

// Long labeled edges that leave from both ends of a row (so lanes on the left and on the right), and two labeled
// edges into one node.
const CROSS = {
  sections: [{ items: [{
    type: "graph",
    key: "cross",
    layout: "layered",
    nodes: ["start", "left", "right", "mid", "deep", "end"].map((id) => ({ id, title: id[0].toUpperCase() + id.slice(1) })),
    edges: [
      { from: "start", to: "left" },
      { from: "start", to: "right" },
      { from: "left", to: "mid", label: "Then this" },
      { from: "right", to: "mid", label: "Or that" },
      { from: "mid", to: "deep" },
      { from: "deep", to: "end" },
      { from: "left", to: "end", label: "Skip ahead" },
      { from: "right", to: "deep", label: "Shortcut", tone: "positive" },
    ],
  }] }],
};

// A tree whose deepest node feeds two nodes higher up (edges that go back up, one to each side), with labels.
const BACK = {
  sections: [{ items: [{
    type: "graph",
    key: "back",
    layout: "tree",
    nodes: ["plan", "research", "outline", "draft", "budget", "review"].map((id) => ({ id, title: id[0].toUpperCase() + id.slice(1) })),
    edges: [
      { from: "plan", to: "research" },
      { from: "research", to: "outline" },
      { from: "outline", to: "draft", label: "Write it" },
      { from: "plan", to: "budget" },
      { from: "plan", to: "review" },
      { from: "draft", to: "review", label: "Send for review" },
      { from: "draft", to: "budget", label: "Cost it", tone: "caution" },
    ],
  }] }],
};

type Rect = { x: number; y: number; w: number; h: number };
type P = [number, number];
const px = (v: string) => Number.parseFloat(v);
const inside = ([x, y]: P, r: Rect, by: number) => x > r.x + by && x < r.x + r.w - by && y > r.y + by && y < r.y + r.h - by;
const meet = (a: Rect, b: Rect) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
const near = ([x, y]: P, r: Rect) => Math.hypot(Math.max(r.x - x, 0, x - r.x - r.w), Math.max(r.y - y, 0, y - r.y - r.h));

/** The points a path passes through, at most about a pixel apart: M, L, C and Q with absolute coordinates. */
function sample(d: string): P[] {
  const tokens = d.match(/[MLCQ]|-?\d*\.?\d+(?:e-?\d+)?/g)!;
  const out: P[] = [];
  let at: P = [0, 0];
  let cmd = "";
  for (let i = 0; i < tokens.length;) {
    if (/[MLCQ]/.test(tokens[i])) cmd = tokens[i++];
    const take = (n: number) => tokens.slice(i, (i += n)).map(Number);
    const ctrl: P[] = [at];
    for (let k = 0; k < { M: 1, L: 1, C: 3, Q: 2 }[cmd]!; k++) {
      const [x, y] = take(2);
      ctrl.push([x, y]);
    }
    const end = ctrl[ctrl.length - 1];
    if (cmd === "M") {
      out.push(end);
      at = end;
      continue;
    }
    const steps = Math.max(2, Math.ceil(ctrl.slice(1).reduce((n, p, k) => n + Math.hypot(p[0] - ctrl[k][0], p[1] - ctrl[k][1]), 0)));
    for (let s = 1; s <= steps; s++) {
      const t = s / steps;
      const u = 1 - t;
      const w = cmd === "L" ? [u, t] : cmd === "Q" ? [u * u, 2 * u * t, t * t] : [u ** 3, 3 * u * u * t, 3 * u * t * t, t ** 3];
      out.push([w.reduce((n, wk, k) => n + wk * ctrl[k][0], 0), w.reduce((n, wk, k) => n + wk * ctrl[k][1], 0)]);
    }
    at = end;
  }
  return out;
}

/** Every geometric promise of the lab's top-to-bottom drawing, read from the DOM of one canvas. */
function checkGeometry(scope: HTMLElement, withFolds: boolean) {
  const layer = scope.querySelector<HTMLElement>("[data-graph-layer]")!;
  const bounds: Rect = { x: 0, y: 0, w: px(layer.style.width), h: px(layer.style.height) };
  const nodes = new Map<string, Rect>();
  for (const el of scope.querySelectorAll<HTMLElement>("[data-graph-at]")) {
    nodes.set(el.dataset.graphAt!, { x: px(el.style.left), y: px(el.style.top), w: px(el.style.width), h: px(el.style.height) });
  }
  const rows = [...new Set([...nodes.values()].map((r) => r.y))].sort((a, b) => a - b);
  const nodeH = [...nodes.values()][0].h;
  const gap = rows.length > 1 ? rows[1] - rows[0] - nodeH : 0;
  const foldScale = Math.min(1.35, Math.max(1, (gap - 4) / 24)); // the fold control's largest counter-scale in this gap
  const foldOf = new Map([...scope.querySelectorAll<HTMLElement>("[data-graph-fold]")].map((el): [string, Rect] => {
    const n = nodes.get(el.dataset.graphFold!)!;
    const [w, h] = [px(el.style.width), px(el.style.height)];
    const [cx, cy] = [n.x + px(el.style.left) + w / 2, n.y + px(el.style.top) + h / 2];
    return [el.dataset.graphFold!, { x: cx - (w * foldScale) / 2, y: cy - (h * foldScale) / 2, w: w * foldScale, h: h * foldScale }];
  }));
  const folds = [...foldOf.values()];
  if (withFolds) expect(folds.length).toBeGreaterThan(0);
  const edges = [...scope.querySelectorAll<SVGPathElement>("[data-graph-edge]")].map((el) => {
    const [from, to] = el.dataset.graphEdge!.split(" ");
    const points = sample(el.getAttribute("d")!);
    const [ex, ey] = points[points.length - 1];
    const [bx, by] = points[points.length - 2];
    const len = Math.hypot(ex - bx, ey - by) || 1;
    // the arrowhead: 6 px back along the last stretch, 3 px to each side
    const head: P[] = [[ex, ey], [ex - ((ex - bx) / len) * 6 + ((ey - by) / len) * 3, ey - ((ey - by) / len) * 6 - ((ex - bx) / len) * 3], [ex - ((ex - bx) / len) * 6 - ((ey - by) / len) * 3, ey - ((ey - by) / len) * 6 + ((ex - bx) / len) * 3]];
    return { el, from, to, points, head };
  });
  expect(edges.length).toBeGreaterThan(0);
  for (const { el, from, to, points } of edges) {
    const what = `${from} → ${to}`;
    // a line never runs inside a node box, its own two included
    for (const [id, r] of nodes) {
      const bad = points.find((p) => inside(p, r, 0.5));
      expect(bad, `${what} enters ${id} at ${bad}`).toBeUndefined();
    }
    // an edge that turns into a lane (straight stretches, not the curve to the next row) passes no other node's fold
    // control: it leaves through its own source's, like every edge
    if (/ L/.test(el.getAttribute("d")!)) {
      for (const [id, f] of foldOf) {
        if (id === from) continue;
        const bad = points.find((p) => inside(p, f, -1));
        expect(bad, `${what} passes ${id}'s fold control at ${bad}`).toBeUndefined();
      }
    }
    // it starts on its source's foot and ends on its target's top, inside its width, coming down into it
    const s = nodes.get(from)!;
    const t = nodes.get(to)!;
    const [sx, sy] = points[0];
    const [ex, ey] = points[points.length - 1];
    expect(Math.abs(sy - (s.y + s.h)), `${what} leaves its source's foot`).toBeLessThan(0.5);
    expect(sx > s.x && sx < s.x + s.w).toBe(true);
    expect(Math.abs(ey - t.y), `${what} ends on its target's top`).toBeLessThan(0.5);
    expect(ex > t.x + 4 && ex < t.x + t.w - 4, `${what} ends inside its target's width`).toBe(true);
    expect(points[points.length - 2][1]).toBeLessThan(ey);
    // and ends in the lab's small arrowhead
    const marker = el.getAttribute("marker-end")!;
    expect(marker).toMatch(/^url\(#graph-arrow-/);
    expect(scope.querySelector(marker.slice(4, -1))?.tagName.toLowerCase()).toBe("marker");
    // every point stays on the layer
    expect(points.every(([x, y]) => x >= 0 && y >= 0 && x <= bounds.w && y <= bounds.h), `${what} stays on the layer`).toBe(true);
  }
  const labels = [...scope.querySelectorAll<HTMLElement>("[data-graph-edge-label]")];
  expect(labels.length).toBeGreaterThan(0);
  const placed: Rect[] = [];
  for (const el of labels) {
    const what = `label ${el.dataset.graphEdgeLabel}`;
    expect(el.hasAttribute("data-graph-label-hidden"), `${what} has a spot`).toBe(false);
    const r: Rect = { x: px(el.style.left), y: px(el.style.top), w: px(el.style.width), h: px(el.style.height) };
    expect(r.w > 20 && r.h > 10, `${what} has a box`).toBe(true);
    expect(r.x >= 0 && r.y >= 0 && r.x + r.w <= bounds.w && r.y + r.h <= bounds.h, `${what} stays on the layer`).toBe(true);
    for (const [id, n] of nodes) expect(meet(r, n), `${what} covers ${id}`).toBe(false);
    for (const f of folds) expect(meet(r, f), `${what} covers a fold control`).toBe(false);
    for (const o of placed) expect(meet(r, o), `${what} covers another label`).toBe(false);
    for (const { from, to, points, head } of edges) {
      const hit = points.find((p) => near(p, r) < 1);
      expect(hit, `${what} covers the line ${from} → ${to} at ${hit}`).toBeUndefined();
      expect(head.every((p) => !inside(p, r, 0)), `${what} covers the arrowhead of ${from} → ${to}`).toBe(true);
    }
    // beside its own edge: close to it (past a fold control at most), and no other line nearer
    const gapTo = (points: P[]) => Math.min(...points.map((p) => near(p, r)));
    const own = gapTo(edges.find((e) => `${e.from} ${e.to}` === el.dataset.graphEdgeLabel)!.points);
    expect(own, `${what} sits beside its own edge`).toBeLessThan(30);
    for (const e of edges) expect(gapTo(e.points) + 0.5, `${what} is nearer ${e.from} → ${e.to} than its own edge`).toBeGreaterThanOrEqual(own);
    // one line, cut with an ellipsis rather than wrapped
    expect(el.className).toContain("truncate");
    placed.push(r);
  }
}

const draw = (view: unknown, over: Partial<UIItem> = {}) => ({ ...readView(view as object).sections[0].items[0], ...over }) as UIItem;

let host: HTMLDivElement;
let root: Root;
const mount = async (item: UIItem, compact = false) => {
  await act(async () => root.render(<GraphCanvas key={item.key} item={item} compact={compact} busy="" onPress={() => {}} />));
  await act(async () => {});
};
const width = (w: number, h = 800) => {
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(w);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(h);
};
const at = (id: string) => {
  const el = host.querySelector<HTMLElement>(`[data-graph-at="${id}"]`)!;
  return { x: Number.parseFloat(el.style.left), y: Number.parseFloat(el.style.top), w: Number.parseFloat(el.style.width) };
};
const stage = () => host.querySelector<HTMLElement>("[data-graph-stage]")!;

describe("Labs: graph cards that fit a phone", () => {
  beforeEach(() => {
    forgetGraphStores();
    localStorage.clear();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    document.querySelectorAll("[role=dialog]").forEach((d) => d.remove());
    vi.restoreAllMocks();
    localStorage.clear();
  });

  it("off, a narrow page draws its interactive canvas: left to right, the narrow node, one-line titles, arrowheads", async () => {
    // since #31932 every canvas ends its edges in arrowheads and a narrow one draws the narrow node; what the switch
    // still adds is the narrow card (a still preview, top to bottom) and the two-line titles
    width(390);
    await mount(draw(FLOW));
    expect(host.querySelector("[data-graph-narrow]")).toBeNull();
    // the class list as it always was, in its order
    expect(stage().className.startsWith("relative h-full w-full touch-none overflow-hidden overscroll-none select-none rounded-card")).toBe(true);
    expect(host.querySelectorAll("marker").length).toBe(5);
    expect(host.querySelector("[data-graph-edge]")!.getAttribute("marker-end")).toMatch(/^url\(#graph-arrow-/);
    expect(host.querySelector('[data-graph-at="in"] .truncate')).not.toBeNull();
    expect(host.querySelector('[data-graph-at="in"] .line-clamp-2')).toBeNull();
    expect(at("screen").x).toBeGreaterThan(at("in").x); // the default direction: children to the right
    expect(at("screen").y).toBe(at("in").y);
    expect(at("in").w).toBe(152);
  });

  it("on, a narrow card is top to bottom with the narrow node, and a still preview the chat scrolls past", async () => {
    expect(writeGraphNarrowLab(true)).toBe(true);
    expect(localStorage.getItem(GRAPH_NARROW_KEY)).toBe("1");
    width(390);
    await mount(draw(FLOW));
    const card = host.querySelector<HTMLElement>("[data-graph-narrow]")!;
    expect(card).not.toBeNull();
    expect(at("screen").y).toBeGreaterThan(at("in").y); // children below
    expect(at("screen").x).toBe(at("in").x);
    expect(at("in").w).toBe(152);
    // a still preview: no zoom buttons or node presses, and no touch-none, so a swipe scrolls the chat
    const labels = [...host.querySelectorAll("button")].map((b) => b.getAttribute("aria-label"));
    expect(labels).toEqual([t("extensions-viewbody.graph_full_screen")]);
    expect(stage().className).not.toContain("touch-none");
    expect(stage().className).not.toContain("overscroll-none"); // it would stop the swipe chaining to the chat
    // as tall as the drawing needs at this width, more than the 200 px compact preview, at most 70% of the window
    const preview = card.querySelector<HTMLButtonElement>("button")!;
    const h = Number.parseFloat(preview.style.height);
    expect(h).toBeGreaterThan(200);
    expect(h).toBeLessThanOrEqual(Math.round(window.innerHeight * 0.7));
    // pressing it opens Full screen, an interactive canvas of its own, still top to bottom
    act(() => preview.click());
    await act(async () => {});
    const dialog = document.querySelector("[role=dialog]")!;
    expect(dialog.querySelector("[data-graph-stage]")!.className).toContain("touch-none");
    const inDialog = (id: string) => Number.parseFloat(dialog.querySelector<HTMLElement>(`[data-graph-at="${id}"]`)!.style.top);
    expect(inDialog("screen")).toBeGreaterThan(inDialog("in"));
  });

  it("on, a graph that sets its own direction keeps it on a narrow card", async () => {
    writeGraphNarrowLab(true);
    width(390);
    await mount(draw(FLOW, { direction: "right" }));
    expect(at("screen").x).toBeGreaterThan(at("in").x);
    expect(at("screen").y).toBe(at("in").y);
  });

  it("on, a wide page keeps its interactive canvas and direction, and gains arrowheads and two-line titles", async () => {
    writeGraphNarrowLab(true);
    width(900, 500);
    await mount(draw(FLOW));
    expect(host.querySelector("[data-graph-narrow]")).toBeNull();
    expect(stage().className).toContain("touch-none");
    expect(at("screen").x).toBeGreaterThan(at("in").x);
    expect(at("in").w).toBe(224);
    // one arrowhead marker per stroke, each edge ending in the one of its own stroke
    const markers = [...host.querySelectorAll("marker")];
    expect(markers.length).toBe(5);
    const end = (from: string, to: string) => host.querySelector(`[data-graph-edge="${from} ${to}"]`)!.getAttribute("marker-end")!;
    const fill = (ref: string) => host.querySelector(`${ref.slice(4, -1)} path`)!.getAttribute("fill");
    expect(fill(end("in", "screen"))).toBe("currentColor");
    expect(fill(end("screen", "hold"))).toBe("var(--orange)");
    expect(host.querySelector('[data-graph-at="in"] .line-clamp-2')).not.toBeNull();
    expect(host.querySelector('[data-graph-at="in"] .truncate')).toBeNull();
  });

  // ── top-to-bottom geometry with the lab on (lib/graph-route.ts), read back from the drawing itself ──
  const GEOMETRY: [string, UIItem][] = [["the order-intake example", draw(ORDER)], ["lanes on both sides", draw(CROSS)], ["edges back up a tree", draw(BACK)]];
  for (const [name, item] of GEOMETRY) {
    for (const where of ["a narrow card", "its Full screen", "a wide page"] as const) {
      it(`on, ${name} on ${where}: lines miss every node, end on their target with an arrowhead, labels miss everything`, async () => {
        writeGraphNarrowLab(true);
        if (where === "a wide page") {
          width(900, 700);
          await mount({ ...item, direction: "down" });
        } else {
          width(390);
          await mount(item);
          if (where === "its Full screen") {
            act(() => host.querySelector<HTMLButtonElement>("[data-graph-narrow] button")!.click());
            await act(async () => {});
          }
        }
        const scope = where === "its Full screen" ? document.querySelector<HTMLElement>("[role=dialog]")! : host;
        checkGeometry(scope, where !== "a narrow card");
      });
    }
  }

  it("the switch is a browser-local Labs field, off by default, reset to off", async () => {
    const source = graphNarrowLabsSource();
    const doc = (await source.read()) as ConfigurationDocument;
    expect(doc.values.graph_narrow).toBe(false);
    expect(doc.groups[0].fields[0]).toMatchObject({ id: "graph_narrow", kind: "toggle", default: false });
    const on = (await source.update({ schema_version: CONFIGURATION_VERSION, id: doc.id, revision: doc.revision, changes: { graph_narrow: true } })) as ConfigurationDocument;
    expect(on.values.graph_narrow).toBe(true);
    expect(localStorage.getItem(GRAPH_NARROW_KEY)).toBe("1");
    const off = (await source.update({ schema_version: CONFIGURATION_VERSION, id: on.id, revision: on.revision, reset: ["graph_narrow"] })) as ConfigurationDocument;
    expect(off.values.graph_narrow).toBe(false);
    expect(localStorage.getItem(GRAPH_NARROW_KEY)).toBeNull();
  });
});
