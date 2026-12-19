// The lines and labels of a graph drawn top to bottom without bands (#30400 began it as a Labs trial; #31932 made it
// the default). The shared slot layout (graph-layout.ts) still places every node; this only decides, in the layer's own
// pixels, how each edge runs and where its label goes (views/extensions/ViewBody10.tsx draws exactly this):
// - an edge into the next row is the usual curve from its source's foot to its target's top; several edges into one
//   node end at their own points along its top, ordered by where they come from, so they do not pile into one arrow;
// - any other edge (one that skips rows, or goes back up) leaves its source downwards, turns in the row gap to a lane
//   outside the nodes (the side it is nearer to), runs along the lane and turns in the gap above its target into the
//   target's top, so it never passes under a node; one source's edges on one side share a lane, and the lanes that
//   run longer lie further out;
// - a label sits beside its own edge on the first spot that covers no node, fold control, line or other label (a
//   little further out when a fold control is in the way); with no free spot at its full width it is shortened (an
//   ellipsis), and with none at all it is left out of the drawing (the edge still reads it out). `placeLabels` is that
//   rule on its own, for any polylines: the bands layout (graph-bands.ts) and the left-to-right curves use it too.
// Pure and deterministic, so its geometry is checked without a browser (ViewBody10.labs.test.tsx).

export type Pt = [number, number];
export interface Box { x: number; y: number; w: number; h: number }

export interface RouteInput {
  /** Each visible node's box in the layer, before any lane room is added. */
  boxes: Record<string, Box>;
  /** Each visible node's row. */
  depth: Record<string, number>;
  /** The edges drawn, in the view's order. */
  edges: [string, string][];
  /** Edge labels by `from + " " + to`. */
  labels: Record<string, string | undefined>;
  /** The nodes with a fold control, each with the control's largest size (it is centred in the gap under its node). */
  folds: Record<string, [number, number]>;
  /** The vertical gap between two rows. */
  gap: number;
  /** The layer's size before any lane room. */
  width: number;
  height: number;
  /** The label's font size and its box height; the widest a label may be. */
  fontPx: number;
  labelH: number;
  labelMax: number;
}

export interface RoutedEdge { from: string; to: string; d: string; points: Pt[] }
/** `align`: the side of its box the text keeps to, the one nearer its edge (its box is a little wider than the text). */
export interface RoutedLabel { from: string; to: string; text: string; box: Box | null; truncated: boolean; align: "left" | "right" | "center" }
export interface Route {
  /** How far every node moves right to make room for left lanes, and the layer's new size (lanes may need more room
   *  under the last row too). */
  shift: number;
  width: number;
  height: number;
  edges: RoutedEdge[];
  labels: RoutedLabel[];
}

const LANE_PAD = 12; // from the outermost node to the first lane
const LANE_GAP = 8; // between two lanes
const EDGE_PAD = 8; // from the last lane to the layer's edge
const CORNER = 6;
const LABEL_GAP = 4; // between a label and its own edge
const LINE_CLEAR = 3; // between a label and any line (an arrowhead is 6 px wide)
const LABEL_PAD = 4; // the label's own padding on each side
const LABEL_MIN = 30;
const LABEL_STEPS = [0, 8, 16, 24]; // how much further from its edge a label may move (past a fold control) before it is cut
const ANCHORS = [0.5, 0.4, 0.6, 0.3, 0.7, 0.2, 0.8, 0.12, 0.88];

/** A label's width at `fontPx`, from the characters' usual widths in the UI font (a little generous, never narrow). */
export function labelWidth(text: string, fontPx: number): number {
  let em = 0;
  for (const ch of text) {
    const c = ch.codePointAt(0) ?? 0;
    em += c >= 0x2e80 ? 1 : ch === " " ? 0.3 : /[A-Z0-9mw@%&]/.test(ch) ? 0.68 : /[il.,:;'!|]/.test(ch) ? 0.32 : 0.58;
  }
  return Math.ceil(em * fontPx) + 2 * LABEL_PAD + 3; // 3 px for the glyphs' own rounding: an exact fit still ends in an ellipsis
}

const dist = (a: Pt, b: Pt) => Math.hypot(b[0] - a[0], b[1] - a[1]);
const toward = (a: Pt, b: Pt, r: number): Pt => {
  const d = dist(a, b) || 1;
  return [a[0] + ((b[0] - a[0]) * r) / d, a[1] + ((b[1] - a[1]) * r) / d];
};

/** Does segment a–b touch box r (its border included)? Liang–Barsky clipping. */
export function segmentHitsBox(a: Pt, b: Pt, r: Box): boolean {
  let t0 = 0;
  let t1 = 1;
  const dx = b[0] - a[0];
  const dy = b[1] - a[1];
  for (const [p, q] of [[-dx, a[0] - r.x], [dx, r.x + r.w - a[0]], [-dy, a[1] - r.y], [dy, r.y + r.h - a[1]]]) {
    if (p === 0) {
      if (q < 0) return false;
      continue;
    }
    const t = q / p;
    if (p < 0) {
      if (t > t1) return false;
      t0 = Math.max(t0, t);
    } else {
      if (t < t0) return false;
      t1 = Math.min(t1, t);
    }
  }
  return true;
}

const fromBox = ([x, y]: Pt, r: Box) => Math.hypot(Math.max(r.x - x, 0, x - r.x - r.w), Math.max(r.y - y, 0, y - r.y - r.h));
const fromSegment = ([x, y]: Pt, a: Pt, b: Pt) => {
  const [dx, dy] = [b[0] - a[0], b[1] - a[1]];
  const t = Math.max(0, Math.min(1, ((x - a[0]) * dx + (y - a[1]) * dy) / (dx * dx + dy * dy || 1)));
  return Math.hypot(x - a[0] - t * dx, y - a[1] - t * dy);
};
/** The distance between segment a–b and box r (0 when they touch). */
export function segmentToBox(a: Pt, b: Pt, r: Box): number {
  if (segmentHitsBox(a, b, r)) return 0;
  const corners: Pt[] = [[r.x, r.y], [r.x + r.w, r.y], [r.x, r.y + r.h], [r.x + r.w, r.y + r.h]];
  return Math.min(fromBox(a, r), fromBox(b, r), ...corners.map((c) => fromSegment(c, a, b)));
}

export const boxesMeet = (a: Box, b: Box) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
export const grow = (b: Box, by: number): Box => ({ x: b.x - by, y: b.y - by, w: b.w + 2 * by, h: b.h + 2 * by });

/** An orthogonal polyline with rounded corners: its path and the points it passes through (corners sampled). */
function rounded(p: Pt[]): { d: string; points: Pt[] } {
  let d = `M${p[0][0]} ${p[0][1]}`;
  const points: Pt[] = [p[0]];
  for (let i = 1; i < p.length - 1; i++) {
    const [a, b, c] = [p[i - 1], p[i], p[i + 1]];
    const r = Math.min(CORNER, dist(a, b) / 2, dist(b, c) / 2);
    const p1 = toward(b, a, r);
    const p2 = toward(b, c, r);
    d += ` L${p1[0]} ${p1[1]} Q${b[0]} ${b[1]} ${p2[0]} ${p2[1]}`;
    points.push(p1);
    for (let s = 1; s <= 4; s++) {
      const t = s / 4;
      points.push([(1 - t) ** 2 * p1[0] + 2 * t * (1 - t) * b[0] + t * t * p2[0], (1 - t) ** 2 * p1[1] + 2 * t * (1 - t) * b[1] + t * t * p2[1]]);
    }
  }
  const last = p[p.length - 1];
  d += ` L${last[0]} ${last[1]}`;
  points.push(last);
  return { d, points };
}

/** The usual top-to-bottom curve (ViewBody10's own), and the points it passes through. */
function curve(sx: number, sy: number, ex: number, ey: number): { d: string; points: Pt[] } {
  const k = Math.max(24, (ey - sy) / 2);
  const c: Pt[] = [[sx, sy], [sx, sy + k], [ex, ey - k], [ex, ey]];
  const points: Pt[] = [];
  for (let s = 0; s <= 24; s++) {
    const t = s / 24;
    const u = 1 - t;
    const w = [u ** 3, 3 * u * u * t, 3 * u * t * t, t ** 3];
    points.push([w.reduce((n, wi, i) => n + wi * c[i][0], 0), w.reduce((n, wi, i) => n + wi * c[i][1], 0)]);
  }
  return { d: `M${sx} ${sy} C${sx} ${sy + k}, ${ex} ${ey - k}, ${ex} ${ey}`, points };
}

/** The point a fraction `f` of the way along a polyline. */
function along(points: Pt[], f: number): Pt {
  const lengths = points.slice(1).map((p, i) => dist(points[i], p));
  let left = lengths.reduce((n, l) => n + l, 0) * f;
  for (let i = 0; i < lengths.length; i++) {
    if (left <= lengths[i]) return toward(points[i], points[i + 1], left);
    left -= lengths[i];
  }
  return points[points.length - 1];
}

export function routeGraph(g: RouteInput): Route {
  const edgeId = ([f, t]: [string, string]) => `${f} ${t}`;
  const all = Object.values(g.boxes);
  const minX = Math.min(...all.map((b) => b.x));
  const maxX = Math.max(...all.map((b) => b.x + b.w));
  const mid = (id: string) => g.boxes[id].x + g.boxes[id].w / 2;
  const span = ([f, t]: [string, string]) => g.depth[t] - g.depth[f];

  // Lanes for the edges that are not one row down: each on the side it is nearer to, one per source and side, the
  // ones that run fewer rows nearer the nodes.
  const groups = new Map<string, { left: boolean; reach: number; edges: string[] }>();
  for (const e of g.edges.filter((e) => span(e) !== 1)) {
    const left = mid(e[0]) + mid(e[1]) < minX + maxX;
    const k = `${e[0]} ${left ? "L" : "R"}`;
    const lg = groups.get(k) ?? { left, reach: 0, edges: [] };
    lg.reach = Math.max(lg.reach, Math.abs(span(e)) + 0.5 * Number(span(e) < 1));
    lg.edges.push(edgeId(e));
    groups.set(k, lg);
  }
  const lane = new Map<string, number>();
  const placed = { left: 0, right: 0 };
  for (const lg of [...groups.values()].sort((a, b) => a.reach - b.reach)) {
    const x = lg.left ? minX - LANE_PAD - LANE_GAP * placed.left++ : maxX + LANE_PAD + LANE_GAP * placed.right++;
    for (const id of lg.edges) lane.set(id, x);
  }
  const lanes = [...lane.values()];
  const shift = Math.max(0, EDGE_PAD - Math.min(Infinity, ...lanes));
  const width = Math.max(g.width + shift, Math.max(-Infinity, ...lanes) + shift + EDGE_PAD);
  const box = (id: string): Box => ({ ...g.boxes[id], x: g.boxes[id].x + shift });

  // Where each edge comes into its target's top: one point per incoming edge, in the order they arrive from.
  const entry = new Map<string, number>();
  const into = new Map<string, [string, string][]>();
  for (const e of g.edges) into.set(e[1], [...(into.get(e[1]) ?? []), e]);
  for (const [to, list] of into) {
    const from = (e: [string, string]) => lane.get(edgeId(e)) ?? mid(e[0]);
    const t = box(to);
    [...list].sort((a, b) => from(a) - from(b)).forEach((e, i) => entry.set(edgeId(e), t.x + (t.w * (i + 1)) / (list.length + 1)));
  }

  // The fold controls, each centred in the gap under its node; a lane's turns pass above or below the others' controls.
  const foldBoxes = Object.entries(g.folds).filter(([id]) => g.boxes[id]).map(([id, [w, h]]): [string, Box] => {
    const b = box(id);
    return [id, { x: b.x + b.w / 2 - w / 2, y: b.y + b.h + g.gap / 2 - h / 2, w, h }];
  });
  const fh = Math.max(0, ...foldBoxes.map(([, b]) => b.h));
  const clearOfFolds = (own: string, ...legs: [Pt, Pt][]) => !foldBoxes.some(([id, b]) => id !== own && legs.some(([p, q]) => segmentHitsBox(p, q, grow(b, 1))));
  const edges: RoutedEdge[] = g.edges.map((e) => {
    const [s, t] = [box(e[0]), box(e[1])];
    const [sx, sy, ex, ey] = [s.x + s.w / 2, s.y + s.h, entry.get(edgeId(e))!, t.y];
    const l = lane.get(edgeId(e));
    if (l === undefined) return { from: e[0], to: e[1], ...curve(sx, sy, ex, ey) };
    const lx = l + shift;
    const out = [g.gap / 2, g.gap / 2 + fh / 2 + 2, g.gap / 2 - fh / 2 - 2].map((d) => sy + d)
      .find((y) => y > sy + 2 && y < sy + g.gap - 2 && clearOfFolds(e[0], [[sx, y], [lx, y]])) ?? sy + g.gap / 2;
    const into = [g.gap * 0.3, g.gap / 2 - fh / 2 - 2, g.gap / 2 + fh / 2 + 2].map((d) => Math.max(2, ey - d))
      .find((y) => y < ey - 3 && y > ey - g.gap + 2 && clearOfFolds("", [[lx, y], [ex, y]], [[ex, y], [ex, ey]])) ?? Math.max(2, ey - g.gap * 0.3);
    return { from: e[0], to: e[1], ...rounded([[sx, sy], [sx, out], [lx, out], [lx, into], [ex, into], [ex, ey]]) };
  });
  const height = Math.max(g.height, ...edges.flatMap((e) => e.points.map((p) => p[1] + EDGE_PAD)));

  const blocked: Box[] = [...Object.keys(g.boxes).map((id) => grow(box(id), 2)), ...foldBoxes.map(([, b]) => b)];
  const labels = placeLabels({ edges, blocked, width, height, labels: g.labels, fontPx: g.fontPx, labelH: g.labelH, labelMax: g.labelMax });
  return { shift, width, height, edges, labels };
}

/** What `placeLabels` reads: the drawn edges (their points, about a few pixels apart at corners), what a label may not
 *  cover (node boxes grown a little, fold controls, frame titles), the layer's size, the label texts by `from to`. */
export interface LabelInput {
  edges: { from: string; to: string; points: Pt[] }[];
  blocked: Box[];
  width: number;
  height: number;
  labels: Record<string, string | undefined>;
  fontPx: number;
  labelH: number;
  labelMax: number;
  /** A label may sit on its own line, centred on the middle of its longest straight stretch, before it looks beside it
   *  (the bands layout's runs and channels are straight and leave room for it there). */
  onLine?: boolean;
}

/** Labels: beside their own edge, clear of every blocked box, line and label already placed, in the edges' order. */
export function placeLabels(g: LabelInput): RoutedLabel[] {
  const { edges, width, height } = g;
  const blocked = [...g.blocked];
  const segments = edges.flatMap((e, n) => e.points.slice(1).map((p, i) => {
    const q = e.points[i];
    return { n, p, q, box: { x: Math.min(p[0], q[0]), y: Math.min(p[1], q[1]), w: Math.abs(p[0] - q[0]), h: Math.abs(p[1] - q[1]) } };
  }));
  // A spot is free when it is on the layer, covers nothing, and no other line is nearer to it than its own edge `n`.
  const free = (b: Box, n: number, own = false) => {
    if (b.x < 0 || b.y < 0 || b.x + b.w > width || b.y + b.h > height || blocked.some((o) => boxesMeet(b, o))) return false;
    const clear = grow(b, LINE_CLEAR);
    if (segments.some(({ n: m, p, q, box: sb }) => !(own && m === n) && boxesMeet(clear, grow(sb, 0.01)) && segmentHitsBox(p, q, clear))) return false;
    const near = (mine: boolean) => Math.min(...segments.filter((sg) => (sg.n === n) === mine).map(({ p, q }) => segmentToBox(p, q, b)));
    return near(false) >= near(true);
  };
  const h = g.labelH;
  // Beside the point (`d` further out), right or left of it at a few heights, then above or below it.
  const spots = (ax: number, ay: number, w: number, d: number): Box[] => [
    ...[-h / 2, -h / 2 - 5, -h / 2 + 5, -h - LABEL_GAP, LABEL_GAP].flatMap((dy) => [
      { x: ax + LABEL_GAP + d, y: ay + dy, w, h }, { x: ax - LABEL_GAP - d - w, y: ay + dy, w, h },
    ]),
    ...[-w / 2, -w + 8, -8].flatMap((dx) => [{ x: ax + dx, y: ay - LABEL_GAP - d - h, w, h }, { x: ax + dx, y: ay + LABEL_GAP + d, w, h }]),
  ];
  const labels: RoutedLabel[] = [];
  edges.forEach((e, n) => {
    const text = g.labels[`${e.from} ${e.to}`];
    if (!text) return;
    const full = Math.min(labelWidth(text, g.fontPx), g.labelMax);
    let found: Box | null = null;
    let anchor: Pt = [0, 0];
    // on its own line: the middle of its longest straight stretch, then the usual fractions of the way
    const longest = e.points.slice(1).reduce<[Pt, Pt, number]>((best, p, i) => {
      const len = dist(e.points[i], p);
      return len > best[2] ? [e.points[i], p, len] : best;
    }, [e.points[0], e.points[0], -1]);
    const middles: Pt[] = [[(longest[0][0] + longest[1][0]) / 2, (longest[0][1] + longest[1][1]) / 2], ...ANCHORS.map((f) => along(e.points, f))];
    for (const w of [full, full * 0.75, full * 0.55, LABEL_MIN].filter((w, i, ws) => w <= full && ws.indexOf(w) === i)) {
      if (g.onLine) {
        for (const [ax, ay] of middles) {
          const b = { x: ax - w / 2, y: ay - h / 2, w, h };
          if (free(b, n, true)) {
            [found, anchor] = [b, [ax, ay]];
            break;
          }
        }
        if (found) break;
      }
      for (const d of LABEL_STEPS) {
        for (const f of ANCHORS) {
          const [ax, ay] = (anchor = along(e.points, f));
          found = spots(ax, ay, w, d).find((b) => free(b, n)) ?? null;
          if (found) break;
        }
        if (found) break;
      }
      if (found) break;
    }
    if (found) blocked.push(grow(found, 2));
    const align = !found ? "left" : found.x >= anchor[0] ? "left" : found.x + found.w <= anchor[0] ? "right" : "center";
    labels.push({ from: e.from, to: e.to, text, box: found, truncated: !!found && found.w < full, align });
  });
  return labels;
}

/** The points a cubic curve passes through (25 of them), for `placeLabels`. */
export function cubicPoints(c: [Pt, Pt, Pt, Pt]): Pt[] {
  const points: Pt[] = [];
  for (let s = 0; s <= 24; s++) {
    const t = s / 24;
    const u = 1 - t;
    const w = [u ** 3, 3 * u * u * t, 3 * u * t * t, t ** 3];
    points.push([w.reduce((n, wi, i) => n + wi * c[i][0], 0), w.reduce((n, wi, i) => n + wi * c[i][1], 0)]);
  }
  return points;
}

/** An orthogonal polyline with rounded corners (`rounded` above, for other layouts). */
export const roundedPath = (p: Pt[]): { d: string; points: Pt[] } => rounded(p);
