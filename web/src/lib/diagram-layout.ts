// Deterministic, dependency-free diagram auto-layout for wire.View UI v14 `diagram` components.
//
// A Sugiyama-lite layered layout (longest-path layering + stable barycenter ordering) followed by
// exact rectangle-anchor geometry and safe cubic edge paths. The same input always produces the same
// output: no randomness, no clock, no DOM measurement; every coordinate is a finite rounded number.
//
// Bounds mirror the wire schema (`diagram.nodes` <= 128 primitives): inputs are capped so a caller
// can never drive the layout into unbounded work or canvas size.

export const DIAGRAM_LAYOUT_MAX_NODES = 128;
export const DIAGRAM_LAYOUT_MAX_EDGES = 256;

export type DiagramLayoutDirection = "lr" | "tb";

export interface DiagramLayoutNodeInput {
  id: string;
  /** Explicit box width; omitted uses the option default. */
  width?: number;
  /** Explicit box height; omitted uses the option default. */
  height?: number;
  /** Force a layer (0-based); omitted is derived from edge longest paths. */
  layer?: number;
}

export interface DiagramLayoutEdgeInput {
  from: string;
  to: string;
}

export interface DiagramLayoutOptions {
  /** Layer advance direction: left-to-right (default) or top-to-bottom. */
  direction?: DiagramLayoutDirection;
  /** Default node box size. */
  nodeWidth?: number;
  nodeHeight?: number;
  minNodeWidth?: number;
  maxNodeWidth?: number;
  minNodeHeight?: number;
  maxNodeHeight?: number;
  /** Distance between layers along the primary axis. */
  gapAlong?: number;
  /** Distance between stacked nodes inside one layer. */
  gapCross?: number;
  /** Outer padding around the whole canvas. */
  padding?: number;
}

export interface LaidOutDiagramNode {
  id: string;
  layer: number;
  /** Top-left corner in viewBox units. */
  x: number;
  y: number;
  w: number;
  h: number;
  /** Center. */
  cx: number;
  cy: number;
  /** Stable reading order inside its layer (0-based). */
  order: number;
}

export interface LaidOutDiagramEdge {
  from: string;
  to: string;
  /** Border anchor points. */
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  /** Cubic path `d` (matches the renderer's strict safe-path allowlist). */
  path: string;
  /** Optional filled arrowhead triangle `d` ending at (x2, y2); "" for degenerate edges. */
  arrow: string;
  /** Point on the curve midpoint, useful for edge labels. */
  labelX: number;
  labelY: number;
}

export interface DiagramLayout {
  direction: DiagramLayoutDirection;
  width: number;
  height: number;
  /** SVG viewBox [minX, minY, width, height]. */
  viewBox: [number, number, number, number];
  nodes: LaidOutDiagramNode[];
  edges: LaidOutDiagramEdge[];
}

interface NormalizedNode {
  id: string;
  index: number;
  w: number;
  h: number;
  forcedLayer?: number;
}

interface NormalizedEdge {
  from: string;
  to: string;
  index: number;
}

const DEFAULTS = {
  direction: "lr" as DiagramLayoutDirection,
  nodeWidth: 168,
  nodeHeight: 56,
  minNodeWidth: 64,
  maxNodeWidth: 320,
  minNodeHeight: 36,
  maxNodeHeight: 200,
  gapAlong: 56,
  gapCross: 20,
  padding: 24,
};

function clamp(v: number, lo: number, hi: number): number {
  if (!Number.isFinite(v)) return lo;
  return Math.max(lo, Math.min(hi, v));
}

/** Round to 2 decimals so output is stable and SVG paths stay compact. */
function r2(v: number): number {
  return Math.round(v * 100) / 100;
}

/**
 * Estimate a box size for a label without DOM measurement. CJK runes count as roughly one em,
 * other scripts as ~0.56em. Deterministic; callers may still pass explicit width/height.
 */
export function estimateNodeSize(
  label: string,
  options?: { fontSize?: number; padX?: number; minWidth?: number; maxWidth?: number; minHeight?: number; height?: number },
): { w: number; h: number } {
  const fontSize = options?.fontSize ?? 12;
  const padX = options?.padX ?? 28;
  let em = 0;
  for (const ch of label) {
    const code = ch.codePointAt(0) ?? 0;
    // Rough CJK / Hangul / Kana range -> full-width glyph.
    const fullWidth =
      (code >= 0x1100 && code <= 0x115f) ||
      (code >= 0x2e80 && code <= 0xa4cf) ||
      (code >= 0xac00 && code <= 0xd7a3) ||
      (code >= 0xf900 && code <= 0xfaff) ||
      (code >= 0xfe30 && code <= 0xfe4f) ||
      (code >= 0xff00 && code <= 0xff60) ||
      (code >= 0xffe0 && code <= 0xffe6) ||
      (code >= 0x20000 && code <= 0x3fffd);
    em += fullWidth ? 1 : 0.56;
  }
  const textWidth = em * fontSize;
  const minWidth = options?.minWidth ?? 96;
  const maxWidth = options?.maxWidth ?? 280;
  const w = clamp(Math.ceil(textWidth + padX * 2), minWidth, maxWidth);
  const h = options?.height ?? options?.minHeight ?? 56;
  return { w, h: options?.minHeight !== undefined ? Math.max(options.minHeight, h) : h };
}

/** Rectangle-border intersection of the ray from the node center toward (tx, ty). */
function borderAnchor(n: { cx: number; cy: number; w: number; h: number }, tx: number, ty: number): { x: number; y: number } {
  const dx = tx - n.cx;
  const dy = ty - n.cy;
  if (dx === 0 && dy === 0) return { x: n.cx, y: n.cy };
  const sx = dx !== 0 ? n.w / 2 / Math.abs(dx) : Number.POSITIVE_INFINITY;
  const sy = dy !== 0 ? n.h / 2 / Math.abs(dy) : Number.POSITIVE_INFINITY;
  const t = Math.min(sx, sy);
  return { x: n.cx + dx * t, y: n.cy + dy * t };
}

function cubicMid(p0: number, p1: number, p2: number, p3: number): number {
  return 0.125 * p0 + 0.375 * p1 + 0.375 * p2 + 0.125 * p3;
}

/**
 * Lay out a diagram. Pure and deterministic for the same `nodes`/`edges`/`options`.
 * Nodes/edges beyond the schema bounds are capped (first occurrences win).
 */
export function layoutDiagram(
  inputNodes: readonly DiagramLayoutNodeInput[],
  inputEdges: readonly DiagramLayoutEdgeInput[] = [],
  options: DiagramLayoutOptions = {},
): DiagramLayout {
  const opts = { ...DEFAULTS, ...options };
  const direction = opts.direction === "tb" ? "tb" : "lr";

  // ── Normalize nodes (dedupe by id, first wins; cap) ──────────────────────
  const nodeById = new Map<string, NormalizedNode>();
  const nodes: NormalizedNode[] = [];
  for (const raw of inputNodes) {
    if (!raw || typeof raw.id !== "string" || raw.id.length === 0) continue;
    if (nodeById.has(raw.id)) continue;
    if (nodes.length >= DIAGRAM_LAYOUT_MAX_NODES) break;
    const w = clamp(
      typeof raw.width === "number" && Number.isFinite(raw.width) ? raw.width : opts.nodeWidth,
      opts.minNodeWidth,
      opts.maxNodeWidth,
    );
    const h = clamp(
      typeof raw.height === "number" && Number.isFinite(raw.height) ? raw.height : opts.nodeHeight,
      opts.minNodeHeight,
      opts.maxNodeHeight,
    );
    const node: NormalizedNode = {
      id: raw.id,
      index: nodes.length,
      w,
      h,
      ...(typeof raw.layer === "number" && Number.isFinite(raw.layer) && raw.layer >= 0
        ? { forcedLayer: Math.trunc(raw.layer) }
        : {}),
    };
    nodeById.set(raw.id, node);
    nodes.push(node);
  }

  // ── Normalize edges (known endpoints, dedupe identical pairs, cap) ───────
  const edgeKey = (from: string, to: string) => `${from}\u0000${to}`;
  const seenEdges = new Set<string>();
  const edges: NormalizedEdge[] = [];
  for (const raw of inputEdges) {
    if (!raw || typeof raw.from !== "string" || typeof raw.to !== "string") continue;
    if (!nodeById.has(raw.from) || !nodeById.has(raw.to)) continue;
    const key = edgeKey(raw.from, raw.to);
    if (seenEdges.has(key)) continue;
    if (edges.length >= DIAGRAM_LAYOUT_MAX_EDGES) break;
    seenEdges.add(key);
    edges.push({ from: raw.from, to: raw.to, index: edges.length });
  }

  // ── Cycle breaking for layering only (deterministic DFS) ───────────────
  // Run a DFS in node/edge input order and mark every edge that reaches a
  // still-gray (on-stack) target as a back edge. Removing exactly the back
  // edges leaves a DAG: without this, longest-path relaxation around a cycle
  // keeps inflating layers by an arbitrary phase and can reverse the main
  // chain (e.g. input->process->output->feedback->process). Back edges stay
  // in `edges` below and are still drawn; they only skip layering relaxation.
  const backEdgeIndices = new Set<number>();
  {
    const color = new Map<string, 0 | 1 | 2>(); // 0 = white, 1 = gray, 2 = black
    for (const n of nodes) color.set(n.id, 0);
    const outgoing = new Map<string, NormalizedEdge[]>();
    for (const e of edges) {
      const list = outgoing.get(e.from);
      if (list) list.push(e);
      else outgoing.set(e.from, [e]);
    }
    const visit = (id: string): void => {
      color.set(id, 1);
      for (const e of outgoing.get(id) ?? []) {
        const targetColor = color.get(e.to) ?? 0;
        if (targetColor === 0) {
          visit(e.to);
        } else if (targetColor === 1) {
          backEdgeIndices.add(e.index);
        }
      }
      color.set(id, 2);
    };
    // Node input order makes root selection deterministic.
    for (const n of nodes) {
      if ((color.get(n.id) ?? 0) === 0) visit(n.id);
    }
  }

  // ── Layer assignment: longest-path relaxation on the DAG (terminates) ──
  const layerOf = new Map<string, number>();
  for (const n of nodes) layerOf.set(n.id, 0);
  const layerEdges = edges.filter((e) => !backEdgeIndices.has(e.index));
  const passes = Math.max(1, nodes.length);
  for (let pass = 0; pass < passes; pass += 1) {
    let changed = false;
    for (const e of layerEdges) {
      const lv = layerOf.get(e.from) ?? 0;
      const candidate = lv + 1;
      const cur = layerOf.get(e.to) ?? 0;
      if (candidate > cur) {
        layerOf.set(e.to, candidate);
        changed = true;
      }
    }
    if (!changed) break;
  }
  for (const n of nodes) {
    if (n.forcedLayer !== undefined) layerOf.set(n.id, n.forcedLayer);
  }

  // ── Group into layers with stable initial order (input order) ────────────
  const layerMap = new Map<number, NormalizedNode[]>();
  for (const n of nodes) {
    const layer = layerOf.get(n.id) ?? 0;
    const bucket = layerMap.get(layer);
    if (bucket) bucket.push(n);
    else layerMap.set(layer, [n]);
  }
  const layers: number[] = [...layerMap.keys()].sort((a, b) => a - b);
  const ordered = new Map<number, NormalizedNode[]>();
  for (const l of layers) ordered.set(l, [...(layerMap.get(l) ?? [])].sort((a, b) => a.index - b.index));

  // ── Barycenter crossing reduction (deterministic forward/back sweeps) ─────
  // Adjacency is undirected for ranking. Same-layer edges are excluded from a
  // node's score: they cannot move it between layers, and reading the layer's
  // own in-place order inside the comparator would be a strict-weak-order
  // violation.
  const adjacent = new Map<string, { id: string; layer: number }[]>();
  for (const n of nodes) adjacent.set(n.id, []);
  for (const e of edges) {
    if (e.from === e.to) continue;
    const lf = layerOf.get(e.from) ?? 0;
    const lt = layerOf.get(e.to) ?? 0;
    adjacent.get(e.from)?.push({ id: e.to, layer: lt });
    adjacent.get(e.to)?.push({ id: e.from, layer: lf });
  }
  const sortLayer = (layer: number) => {
    const arr = ordered.get(layer);
    if (!arr || arr.length < 2) return;
    // Snapshot every node's current in-layer rank BEFORE mutating this layer.
    const rankById = new Map<string, number>();
    for (const l of layers) {
      const cur = ordered.get(l) ?? [];
      for (let i = 0; i < cur.length; i += 1) rankById.set(cur[i].id, i);
    }
    // Precompute this layer's barycenter scores from the snapshot (scanning
    // neighbors in other layers only), so the comparator is a pure comparison
    // of fixed numbers and behaves identically across JS engines.
    const scoreById = new Map<string, number>();
    for (const n of arr) {
      const refs = (adjacent.get(n.id) ?? []).filter((r) => r.layer !== layer);
      if (refs.length === 0) {
        scoreById.set(n.id, n.index);
        continue;
      }
      let sum = 0;
      for (const r of refs) sum += rankById.get(r.id) ?? 0;
      scoreById.set(n.id, sum / refs.length);
    }
    arr.sort((a, b) => {
      const sa = scoreById.get(a.id) ?? a.index;
      const sb = scoreById.get(b.id) ?? b.index;
      if (sa !== sb) return sa - sb;
      return a.index - b.index;
    });
  };
  for (let sweep = 0; sweep < 2; sweep += 1) {
    for (const l of layers) sortLayer(l);
    for (let i = layers.length - 1; i >= 0; i -= 1) sortLayer(layers[i]);
  }

  // ── Geometry ──────────────────────────────────────────────────────────────
  const placed = new Map<string, LaidOutDiagramNode>();
  const pad = Math.max(0, opts.padding);
  const gapAlong = Math.max(0, opts.gapAlong);
  const gapCross = Math.max(0, opts.gapCross);

  if (direction === "lr") {
    const colWidth = new Map<number, number>();
    const colHeight = new Map<number, number>();
    for (const l of layers) {
      const arr = ordered.get(l) ?? [];
      colWidth.set(l, arr.reduce((m, n) => Math.max(m, n.w), 0));
      colHeight.set(l, arr.reduce((sum, n) => sum + n.h, 0) + Math.max(0, arr.length - 1) * gapCross);
    }
    const colX = new Map<number, number>();
    let cursorX = pad;
    for (const l of layers) {
      colX.set(l, cursorX);
      cursorX += (colWidth.get(l) ?? 0) + gapAlong;
    }
    const maxColHeight = Math.max(0, ...[...colHeight.values()]);
    for (const l of layers) {
      const arr = ordered.get(l) ?? [];
      const colW = colWidth.get(l) ?? 0;
      const totalH = colHeight.get(l) ?? 0;
      let y = pad + Math.max(0, maxColHeight - totalH) / 2;
      arr.forEach((n, order) => {
        const x = (colX.get(l) ?? pad) + (colW - n.w) / 2;
        const laid: LaidOutDiagramNode = {
          id: n.id,
          layer: l,
          x: r2(x),
          y: r2(y),
          w: n.w,
          h: n.h,
          cx: r2(x + n.w / 2),
          cy: r2(y + n.h / 2),
          order,
        };
        placed.set(n.id, laid);
        y += n.h + gapCross;
      });
    }
  } else {
    const rowHeight = new Map<number, number>();
    const rowWidth = new Map<number, number>();
    for (const l of layers) {
      const arr = ordered.get(l) ?? [];
      rowHeight.set(l, arr.reduce((m, n) => Math.max(m, n.h), 0));
      rowWidth.set(l, arr.reduce((sum, n) => sum + n.w, 0) + Math.max(0, arr.length - 1) * gapCross);
    }
    const rowY = new Map<number, number>();
    let cursorY = pad;
    for (const l of layers) {
      rowY.set(l, cursorY);
      cursorY += (rowHeight.get(l) ?? 0) + gapAlong;
    }
    const maxRowWidth = Math.max(0, ...[...rowWidth.values()]);
    for (const l of layers) {
      const arr = ordered.get(l) ?? [];
      const rowH = rowHeight.get(l) ?? 0;
      const totalW = rowWidth.get(l) ?? 0;
      let x = pad + Math.max(0, maxRowWidth - totalW) / 2;
      arr.forEach((n, order) => {
        const y = (rowY.get(l) ?? pad) + (rowH - n.h) / 2;
        const laid: LaidOutDiagramNode = {
          id: n.id,
          layer: l,
          x: r2(x),
          y: r2(y),
          w: n.w,
          h: n.h,
          cx: r2(x + n.w / 2),
          cy: r2(y + n.h / 2),
          order,
        };
        placed.set(n.id, laid);
        x += n.w + gapCross;
      });
    }
  }

  const laidNodes = nodes.flatMap((n) => {
    const laid = placed.get(n.id);
    return laid ? [laid] : [];
  });

  // ── Canvas bounds ────────────────────────────────────────────────────────
  let right = pad;
  let bottom = pad;
  for (const n of laidNodes) {
    right = Math.max(right, n.x + n.w);
    bottom = Math.max(bottom, n.y + n.h);
  }
  const width = r2(right + pad);
  const height = r2(bottom + pad);

  // ── Edge anchors + paths ────────────────────────────────────────────────
  const laidEdges: LaidOutDiagramEdge[] = [];
  for (const e of edges) {
    const a = placed.get(e.from);
    const b = placed.get(e.to);
    if (!a || !b) continue;

    let p1: { x: number; y: number };
    let p2: { x: number; y: number };
    let c1: { x: number; y: number };
    let c2: { x: number; y: number };

    if (e.from === e.to) {
      // Deterministic self-loop arching over the top edge.
      const sx = a.cx - a.w * 0.26;
      const ex = a.cx + a.w * 0.26;
      p1 = { x: r2(sx), y: a.y };
      p2 = { x: r2(ex), y: a.y };
      c1 = { x: r2(sx), y: r2(a.y - 30) };
      c2 = { x: r2(ex), y: r2(a.y - 30) };
    } else {
      p1 = borderAnchor(a, b.cx, b.cy);
      p2 = borderAnchor(b, a.cx, a.cy);
      const dx = p2.x - p1.x;
      const dy = p2.y - p1.y;
      const k = clamp(Math.abs(dx) >= Math.abs(dy) ? Math.abs(dx) * 0.5 : Math.abs(dy) * 0.5, 14, 64);
      if (Math.abs(dx) >= Math.abs(dy)) {
        const s = dx === 0 ? 1 : Math.sign(dx);
        c1 = { x: r2(p1.x + s * k), y: r2(p1.y) };
        c2 = { x: r2(p2.x - s * k), y: r2(p2.y) };
      } else {
        const s = dy === 0 ? 1 : Math.sign(dy);
        c1 = { x: r2(p1.x), y: r2(p1.y + s * k) };
        c2 = { x: r2(p2.x), y: r2(p2.y - s * k) };
      }
      p1 = { x: r2(p1.x), y: r2(p1.y) };
      p2 = { x: r2(p2.x), y: r2(p2.y) };
    }

    const path = `M ${p1.x} ${p1.y} C ${c1.x} ${c1.y}, ${c2.x} ${c2.y}, ${p2.x} ${p2.y}`;

    // Arrowhead: derivative at the curve end points from c2 to p2.
    let arrow = "";
    const tx = p2.x - c2.x;
    const ty = p2.y - c2.y;
    const len = Math.hypot(tx, ty);
    if (len > 0.0001) {
      const ux = tx / len;
      const uy = ty / len;
      const headLen = 11;
      const halfW = 4.5;
      const bx = p2.x - ux * headLen;
      const by = p2.y - uy * headLen;
      const px = -uy * halfW;
      const py = ux * halfW;
      const lx = r2(bx + px);
      const ly = r2(by + py);
      const rx = r2(bx - px);
      const ry = r2(by - py);
      arrow = `M ${r2(p2.x)} ${r2(p2.y)} L ${lx} ${ly} L ${rx} ${ry} Z`;
    }

    laidEdges.push({
      from: e.from,
      to: e.to,
      x1: p1.x,
      y1: p1.y,
      x2: p2.x,
      y2: p2.y,
      path,
      arrow,
      labelX: r2(cubicMid(p1.x, c1.x, c2.x, p2.x)),
      labelY: r2(cubicMid(p1.y, c1.y, c2.y, p2.y)),
    });
  }

  return {
    direction,
    width,
    height,
    viewBox: [0, 0, width, height],
    nodes: laidNodes,
    edges: laidEdges,
  };
}
