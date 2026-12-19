// The bands layout (#31932): how the web draws a `layered` graph whose nodes have groups (an architecture or a flow
// with its parts named). The shared rules (graph-layout.ts) still give each node its layer, the reading order and the
// fold counts; this places the nodes in the layer's own pixels so that a group reads as one thing:
// - each group is one band across every layer it spans, so it has one frame with one title (the shared slots draw a
//   frame per layer); a node without a group is a band of its own, with no frame;
// - bands whose layers do not overlap share a column when an edge joins them (a later stage under an earlier one), and
//   the columns keep the order of the shared layout's slots, so its crossings stay few;
// - an edge that skips layers runs in a channel of its own through the layers it passes (inside its group's band when
//   both ends are in it, else in the gap between two columns), never under a node; a labelled channel is as wide as
//   its label, so the label fits beside its line;
// - every edge is an orthogonal polyline with rounded corners from its own point on its source's far side to its own
//   point on its target's near side, the points spread in the order of where the edges go or come from; its runs across
//   a gap keep clear of each other, of the frames' titles and of other nodes' fold controls;
// - a label sits on its own line, on the middle of its longest straight stretch, else beside it (graph-route.ts's
//   `placeLabels`), never on a node, a frame's title, another line or another label.
// Top to bottom (`down`) the layers are rows; left to right they are columns: the same rules on swapped axes. Pure and
// deterministic: checked without a browser (graph-bands.test.ts), drawn by views/extensions/ViewBody10.tsx.
import { grow, labelWidth, placeLabels, roundedPath, segmentHitsBox, type Box, type Pt, type RoutedEdge, type RoutedLabel } from "./graph-route";

export interface BandsInput {
  /** The visible nodes in the view's order: their group ("" when none), layer and the shared layout's slot. */
  nodes: { id: string; group: string; layer: number; slot: number }[];
  /** The drawn edges, in the view's order (both ends visible, the source not folded). */
  edges: [string, string][];
  /** Edge labels by `from + " " + to`. */
  labels: Record<string, string | undefined>;
  /** Top to bottom; else left to right. */
  down: boolean;
  /** The node token, already multiplied by the text size. */
  nodeW: number;
  nodeH: number;
  /** The text size's factor (gaps and paddings grow with it). */
  scale: number;
  /** The nodes with a fold control and the control's largest size; it is centred in the gap on its node's far side. */
  folds: Record<string, [number, number]>;
  /** A label's font size and box height, the widest a label may be; a frame title's font size. */
  fontPx: number;
  labelH: number;
  labelMax: number;
}

export interface BandFrame { group: string; x: number; y: number; w: number; h: number; title: Box }

export interface BandsLayout {
  boxes: Record<string, Box>;
  frames: BandFrame[];
  edges: RoutedEdge[];
  labels: RoutedLabel[];
  width: number;
  height: number;
  /** The gap on a node's far side where its fold control sits (the plain gap between two layers). */
  foldGap: number;
}

// At the standard text size (× scale).
const MARGIN = 32;
const CAPTION = 28; // a frame's title row, on the side where it starts
const PAD = 12; // a frame around its members on the other sides
const NODE_GAP = { down: 48, right: 28 }; // between two nodes of one layer in a band
const COLUMN_GAP = 32; // between two columns (and the channels in that gap)
const ROW_GAP = { down: 32, right: 56 }; // between two layers without labels
const LABEL_ROW_GAP = 56; // top to bottom with labels: a label sits beside a line in it
const CHANNEL = 24; // an unlabelled channel; a labelled one is its label's width plus this
const BETWEEN_FRAMES = 16; // between a frame that ends and one that starts in the same column

interface Band {
  key: string;
  group: string;
  members: string[];
  lo: number;
  hi: number;
  bary: number;
  first: number;
  column: number;
  /** Per layer: the band's items in cross order (nodes and the channels of its own long edges). */
  rows: Map<number, Item[]>;
  inner: number; // cross size of its widest row
  start: number; // cross position of its frame's start
  outer: number; // cross size with its frame's padding
}
interface Item { kind: "node" | "channel"; id: string; size: number; line: number; pos: number }

export function bandGraph(g: BandsInput): BandsLayout {
  if (!g.nodes.length) return { boxes: {}, frames: [], edges: [], labels: [], width: 0, height: 0, foldGap: 0 };
  const s = g.scale;
  const down = g.down;
  const crossSize = down ? g.nodeW : g.nodeH;
  const rankSize = down ? g.nodeH : g.nodeW;
  const index = new Map(g.nodes.map((n, i) => [n.id, i]));
  const node = new Map(g.nodes.map((n) => [n.id, n]));
  const layerOf = (id: string) => node.get(id)!.layer;
  const labelW = (e: [string, string]) => {
    const text = g.labels[`${e[0]} ${e[1]}`];
    return text ? Math.min(labelWidth(text, g.fontPx), g.labelMax) : 0;
  };
  const hasLabels = g.edges.some((e) => labelW(e) > 0);
  // a channel's cross size: top to bottom a label stands beside its line; left to right it lies above or below it
  const channelSize = (e: [string, string]) => {
    const w = labelW(e);
    if (!w) return CHANNEL * s;
    return (down ? w : g.labelH) + CHANNEL * s;
  };
  const framed = (b: Band) => b.group !== "";
  // a frame's padding: its title row where it starts (the top, both ways: a row of layers top to bottom, the band's
  // own start left to right)
  const rankPad = (start: boolean) => (down ? (start ? CAPTION : PAD) : PAD) * s;
  const crossPad = (start: boolean) => (down ? PAD : start ? CAPTION : PAD) * s;

  // ── bands ──
  const bands = new Map<string, Band>();
  for (const n of g.nodes) {
    const key = n.group ? `g\u0000${n.group}` : `n\u0000${n.id}`;
    let b = bands.get(key);
    if (!b) {
      b = { key, group: n.group, members: [], lo: n.layer, hi: n.layer, bary: 0, first: index.get(n.id)!, column: -1, rows: new Map(), inner: 0, start: 0, outer: 0 };
      bands.set(key, b);
    }
    b.members.push(n.id);
    b.lo = Math.min(b.lo, n.layer);
    b.hi = Math.max(b.hi, n.layer);
  }
  const bandOf = new Map<string, Band>();
  for (const b of bands.values()) {
    b.bary = b.members.reduce((t, id) => t + node.get(id)!.slot, 0) / b.members.length;
    for (const id of b.members) bandOf.set(id, b);
  }
  const links = new Map<string, number>();
  const linkKey = (a: Band, b: Band) => (a.key < b.key ? `${a.key}\u0001${b.key}` : `${b.key}\u0001${a.key}`);
  for (const [f, t] of g.edges) {
    const a = bandOf.get(f)!, b = bandOf.get(t)!;
    if (a !== b) links.set(linkKey(a, b), (links.get(linkKey(a, b)) ?? 0) + 1);
  }

  // ── columns: bands in slot order; a band joins a column whose layers it does not share and that an edge joins it to ──
  const ordered = [...bands.values()].sort((a, b) => a.bary - b.bary || a.first - b.first);
  const columns: Band[][] = [];
  for (const b of ordered) {
    let best = -1;
    let bestLinks = 0;
    let bestDist = Infinity;
    columns.forEach((col, c) => {
      if (col.some((o) => !(o.hi < b.lo || o.lo > b.hi))) return;
      const n = col.reduce((t, o) => t + (links.get(linkKey(o, b)) ?? 0), 0);
      const dist = Math.abs(col.reduce((t, o) => t + o.bary, 0) / col.length - b.bary);
      if (n > bestLinks || (n === bestLinks && n > 0 && dist < bestDist)) [best, bestLinks, bestDist] = [c, n, dist];
    });
    if (best < 0) {
      columns.push([b]);
      b.column = columns.length - 1;
    } else {
      columns[best].push(b);
      b.column = best;
    }
  }

  // Then the columns' order: move one column to where it brings joined bands closest (each edge counts) while that helps,
  // the shortest move first on a tie, so a column fed by one other sits beside it and the slots' order otherwise stays.
  const cost = (order: number[]) => {
    const at = new Map(order.map((c, i) => [c, i]));
    let n = 0;
    for (const [k, count] of links) {
      const [a, b] = k.split("\u0001").map((key) => bands.get(key)!);
      n += count * Math.abs(at.get(a.column)! - at.get(b.column)!);
    }
    return n;
  };
  let order = columns.map((_, c) => c);
  for (let pass = 0; pass < columns.length * 2; pass++) {
    const now = cost(order);
    let best: { order: number[]; gain: number; moved: number } | null = null;
    for (let i = 0; i < order.length; i++) {
      for (let j = 0; j < order.length; j++) {
        if (i === j) continue;
        const moved = [...order];
        moved.splice(j, 0, ...moved.splice(i, 1));
        const gain = now - cost(moved);
        if (gain > 0 && (!best || gain > best.gain || (gain === best.gain && Math.abs(i - j) < best.moved))) best = { order: moved, gain, moved: Math.abs(i - j) };
      }
    }
    if (!best) break;
    order = best.order;
  }
  const reordered = order.map((c) => columns[c]);
  columns.splice(0, columns.length, ...reordered);
  columns.forEach((col, c) => col.forEach((b) => (b.column = c)));

  // ── long edges: inside their band when both ends are in one group, else in the gap beside the target's column ──
  const longEdges = g.edges.filter(([f, t]) => layerOf(t) - layerOf(f) >= 2);
  const inside = new Map<string, Band>();
  const gapChannels = new Map<number, [string, string][]>(); // gap c is left of column c (columns.length: the right end)
  for (const e of longEdges) {
    const a = bandOf.get(e[0])!, b = bandOf.get(e[1])!;
    if (a === b && framed(a)) inside.set(`${e[0]} ${e[1]}`, a);
    else {
      const gap = a.column > b.column ? b.column + 1 : a.column < b.column ? b.column : b.column + 1;
      gapChannels.set(gap, [...(gapChannels.get(gap) ?? []), e]);
    }
  }

  // ── each band's rows: its nodes by slot; then its own channels where their ends' centres put them; widths ──
  const pack = (b: Band) => {
    let inner = 0;
    const width = new Map<number, number>();
    for (const [L, row] of b.rows) {
      row.sort((x, y) => x.pos - y.pos || (x.kind === y.kind ? 0 : x.kind === "node" ? -1 : 1));
      let at = 0;
      row.forEach((it, i) => {
        if (i > 0 && row[i - 1].kind === "node" && it.kind === "node") at += (down ? NODE_GAP.down : NODE_GAP.right) * s;
        it.pos = at;
        it.line = it.kind === "channel" ? at + CHANNEL * s * 0.5 : at + it.size / 2;
        at += it.size;
      });
      width.set(L, at);
      inner = Math.max(inner, at);
    }
    b.inner = inner;
    b.outer = inner + (framed(b) ? crossPad(true) + crossPad(false) : 0);
    return width;
  };
  for (const b of bands.values()) {
    for (let L = b.lo; L <= b.hi; L++) b.rows.set(L, []);
    for (const id of b.members) b.rows.get(layerOf(id))!.push({ kind: "node", id, size: crossSize, line: 0, pos: node.get(id)!.slot });
    const width = pack(b);
    // a node's centre in the band with its rows centred, before any channel
    const centreIn = new Map<string, number>();
    for (const [L, row] of b.rows) for (const it of row) centreIn.set(it.id, (b.inner - width.get(L)!) / 2 + it.line);
    for (const [key, band] of inside) {
      if (band !== b) continue;
      const [f, t] = key.split(" ");
      const want = (centreIn.get(f)! + centreIn.get(t)!) / 2;
      const size = channelSize([f, t]);
      for (let L = layerOf(f) + 1; L < layerOf(t); L++) {
        const row = b.rows.get(L)!;
        // the channel goes before the first node whose centre is past where its line wants to be
        for (const it of row) it.pos = it.kind === "node" ? centreIn.get(it.id)! : it.pos;
        row.push({ kind: "channel", id: key, size, line: 0, pos: want });
      }
    }
    pack(b);
  }

  // ── cross positions: gap 0, column 0, gap 1, column 1, …; a band centred in its column, a row centred in its band ──
  const columnSize = columns.map((col) => Math.max(...col.map((b) => b.outer)));
  const gapLine = new Map<string, number>(); // a gap channel's line
  let at = MARGIN * s;
  const columnStart: number[] = [];
  for (let c = 0; c <= columns.length; c++) {
    // after the previous column a whole gap, or half of it on each side of this gap's channels
    const channels = gapChannels.get(c) ?? [];
    if (c > 0) at += (COLUMN_GAP * s) / (channels.length ? 2 : 1);
    for (const e of channels) {
      gapLine.set(`${e[0]} ${e[1]}`, at + CHANNEL * s * 0.5);
      at += channelSize(e);
    }
    if (c === columns.length) break;
    if (channels.length) at += (COLUMN_GAP * s) / 2;
    columnStart.push(at);
    at += columnSize[c];
  }
  const crossEnd = at + MARGIN * s;
  for (const b of bands.values()) b.start = columnStart[b.column] + (columnSize[b.column] - b.outer) / 2;
  const crossOf = new Map<string, number>(); // a node's cross start
  // an inside channel's line in each layer it passes (rows are centred one by one, so it may step between two of them)
  const insideLine = new Map<string, Map<number, number>>();
  for (const b of bands.values()) {
    const base = b.start + (framed(b) ? crossPad(true) : 0);
    for (const [L, row] of b.rows) {
      const width = row.length ? row[row.length - 1].pos + row[row.length - 1].size : 0;
      const off = base + (b.inner - width) / 2;
      for (const it of row) {
        if (it.kind === "node") crossOf.set(it.id, off + it.pos);
        else insideLine.set(it.id, (insideLine.get(it.id) ?? new Map()).set(L, off + it.line));
      }
    }
  }

  // ── rank positions: each gap as wide as the frames that end and start across it need, at least the plain gap ──
  const layers = Math.max(...g.nodes.map((n) => n.layer)) + 1;
  const plain = (down ? (hasLabels ? LABEL_ROW_GAP : ROW_GAP.down) : hasLabels ? Math.max(64, Math.min(160, Math.max(...g.edges.map(labelW)) / s + 32)) : ROW_GAP.right) * s;
  const rankAt: number[] = [];
  const startPad = (L: number) => Math.max(0, ...[...bands.values()].filter((b) => framed(b) && b.lo === L).map(() => rankPad(true)));
  rankAt[0] = MARGIN * s + startPad(0);
  for (let L = 1; L < layers; L++) {
    let need = plain;
    for (const col of columns) {
      const ends = col.some((b) => framed(b) && b.hi === L - 1);
      const starts = col.some((b) => framed(b) && b.lo === L);
      const crossing = col.some((b) => framed(b) && b.lo < L && b.hi >= L); // a frame that runs through: plain gap
      if (crossing) continue;
      need = Math.max(need, (ends ? rankPad(false) : 0) + (starts ? rankPad(true) : 0) + (ends && starts ? BETWEEN_FRAMES * s : 0) + (ends || starts ? plain / 2 : 0));
    }
    rankAt[L] = rankAt[L - 1] + rankSize + need;
  }
  const endPad = Math.max(0, ...[...bands.values()].filter((b) => framed(b) && b.hi === layers - 1).map(() => rankPad(false)));
  const rankEnd = rankAt[layers - 1] + rankSize + endPad + MARGIN * s;

  // ── to the page's axes ──
  const xy = (cross: number, rank: number): Pt => (down ? [cross, rank] : [rank, cross]);
  const box = (cross: number, rank: number, cs: number, rs: number): Box => {
    const [x, y] = xy(cross, rank);
    return down ? { x, y, w: cs, h: rs } : { x, y, w: rs, h: cs };
  };
  const boxes: Record<string, Box> = {};
  for (const n of g.nodes) boxes[n.id] = box(crossOf.get(n.id)!, rankAt[n.layer], crossSize, rankSize);
  const titleH = g.labelH;
  const frames: BandFrame[] = [];
  for (const b of bands.values()) {
    if (!framed(b)) continue;
    const r0 = rankAt[b.lo] - rankPad(true);
    const r1 = rankAt[b.hi] + rankSize + rankPad(false);
    const f = box(b.start, r0, b.outer, r1 - r0);
    const tw = Math.min(labelWidth(b.group, g.fontPx), f.w - 2 * PAD * s);
    frames.push({ group: b.group, ...f, title: { x: f.x + PAD * s, y: f.y + 6 * s, w: tw, h: titleH } });
  }
  frames.sort((a, b) => bands.get(`g\u0000${a.group}`)!.first - bands.get(`g\u0000${b.group}`)!.first);
  const foldGap = plain;
  const foldBoxes: [string, Box][] = Object.entries(g.folds).filter(([id]) => boxes[id]).map(([id, [w, h]]) => {
    const b = boxes[id];
    return [id, down ? { x: b.x + b.w / 2 - w / 2, y: b.y + b.h + foldGap / 2 - h / 2, w, h } : { x: b.x + b.w + foldGap / 2 - w / 2, y: b.y + b.h / 2 - h / 2, w, h }];
  });

  // ── ports: each edge its own point on its source's far side and its target's near side ──
  /** Where an edge passes each layer between its ends (none for an edge into the next layer). */
  const waypoints = (e: [string, string]): number[] => {
    const key = `${e[0]} ${e[1]}`;
    const out: number[] = [];
    for (let L = layerOf(e[0]) + 1; L < layerOf(e[1]); L++) out.push(insideLine.get(key)?.get(L) ?? gapLine.get(key)!);
    return out;
  };
  const way = new Map(g.edges.map((e) => [`${e[0]} ${e[1]}`, waypoints(e)]));
  const lineOf = (e: [string, string], last = false) => {
    const w = way.get(`${e[0]} ${e[1]}`)!;
    return w.length ? w[last ? w.length - 1 : 0] : undefined;
  };
  const centre = (id: string) => crossOf.get(id)! + crossSize / 2;
  const outPort = new Map<string, number>();
  const inPort = new Map<string, number>();
  const spread = (id: string, list: [string, string][], toward: (e: [string, string]) => number, out: Map<string, number>) => {
    const sorted = [...list].sort((a, b) => toward(a) - toward(b));
    const lo = crossOf.get(id)!;
    sorted.forEach((e, i) => out.set(`${e[0]} ${e[1]}`, sorted.length === 1 ? centre(id) : lo + (crossSize * (i + 1)) / (sorted.length + 1)));
  };
  for (const n of g.nodes) {
    spread(n.id, g.edges.filter((e) => e[0] === n.id), (e) => lineOf(e) ?? centre(e[1]), outPort);
    spread(n.id, g.edges.filter((e) => e[1] === n.id), (e) => lineOf(e, true) ?? centre(e[0]), inPort);
  }
  // an edge whose channel passes over its own end takes its port there, so it runs straight on (no small step), when
  // no other port of that side is near it
  const snap = (id: string, list: [string, string][], ports: Map<string, number>, line: (e: [string, string]) => number | undefined) => {
    const lo = crossOf.get(id)! + 8 * s, hi = crossOf.get(id)! + crossSize - 8 * s;
    for (const e of list) {
      const x = line(e);
      const key = `${e[0]} ${e[1]}`;
      if (x === undefined || x < lo || x > hi) continue;
      if (list.some((o) => o !== e && Math.abs(ports.get(`${o[0]} ${o[1]}`)! - x) < 12 * s)) continue;
      ports.set(key, x);
    }
  };
  for (const n of g.nodes) {
    snap(n.id, g.edges.filter((e) => e[0] === n.id), outPort, (e) => lineOf(e));
    snap(n.id, g.edges.filter((e) => e[1] === n.id), inPort, (e) => lineOf(e, true));
  }

  // ── the runs across each gap: their own track, clear of other runs, titles and other nodes' fold controls ──
  // An edge's runs: from its port to its first waypoint (or its target's port), from one waypoint to the next, from
  // its last waypoint to its target's port; each in the gap after the layer it leaves.
  type Run = { e: string; gap: number; a: number; b: number; own: string };
  const runs: Run[] = [];
  const legs = new Map<string, Run[]>();
  for (const e of g.edges) {
    const key = `${e[0]} ${e[1]}`;
    const stops = [outPort.get(key)!, ...way.get(key)!, inPort.get(key)!];
    const lf = layerOf(e[0]);
    const list = stops.slice(1).map((b, i): Run => ({ e: key, gap: lf + i, a: stops[i], b, own: i === 0 ? e[0] : "" }));
    runs.push(...list);
    legs.set(key, list);
  }
  const obstacles = [...frames.map((f) => grow(f.title, 2)), ...foldBoxes.map(([, b]) => grow(b, 1))];
  const ownFold = new Map(foldBoxes.map(([id, b]) => [id, grow(b, 1)]));
  const track = new Map<Run, number>();
  for (let L = 0; L < layers - 1; L++) {
    const lo = rankAt[L] + rankSize, hi = rankAt[L + 1];
    const mid = (lo + hi) / 2;
    const step = 8 * s;
    const candidates: number[] = [mid];
    for (let k = 1; mid - k * step > lo + 4 * s || mid + k * step < hi - 4 * s; k++) {
      if (mid + k * step < hi - 4 * s) candidates.push(mid + k * step);
      if (mid - k * step > lo + 4 * s) candidates.push(mid - k * step);
    }
    const placed: { r: number; a: number; b: number }[] = [];
    const inGap = runs.filter((r) => r.gap === L).sort((x, y) => Math.abs(y.b - y.a) - Math.abs(x.b - x.a));
    for (const r of inGap) {
      const [a, b] = [Math.min(r.a, r.b), Math.max(r.a, r.b)];
      if (b - a < 0.5) {
        track.set(r, mid); // straight on: no run across the gap, so no track to keep clear
        continue;
      }
      const fold = ownFold.get(r.own);
      const ok = (rank: number) => {
        if (placed.some((p) => Math.abs(p.r - rank) < 8 * s && p.a < b + 6 * s && a < p.b + 6 * s)) return false;
        const [p, q] = [xy(a, rank), xy(b, rank)];
        return !obstacles.some((o) => o !== fold && segmentHitsBox(p, q, o));
      };
      const rank = candidates.find(ok) ?? mid;
      track.set(r, rank);
      placed.push({ r: rank, a, b });
    }
  }

  // ── the polylines ──
  const edges: RoutedEdge[] = g.edges.map((e) => {
    const key = `${e[0]} ${e[1]}`;
    const list = legs.get(key)!;
    const r0 = rankAt[layerOf(e[0])] + rankSize, r1 = rankAt[layerOf(e[1])];
    const pts: Pt[] = [xy(list[0].a, r0)];
    for (const run of list) {
      const t = track.get(run)!;
      pts.push(xy(run.a, t), xy(run.b, t));
    }
    pts.push(xy(list[list.length - 1].b, r1));
    // drop the zero-length legs a straight run leaves, so the corners stay round
    const clean = pts.filter((p, i) => i === 0 || Math.hypot(p[0] - pts[i - 1][0], p[1] - pts[i - 1][1]) > 0.01);
    return { from: e[0], to: e[1], ...roundedPath(clean) };
  });

  const [width, height] = down ? [crossEnd, rankEnd] : [rankEnd, crossEnd];
  const blocked = [...Object.values(boxes).map((b) => grow(b, 2)), ...foldBoxes.map(([, b]) => b), ...frames.map((f) => grow(f.title, 2))];
  const labels = placeLabels({ edges, blocked, width, height, labels: g.labels, fontPx: g.fontPx, labelH: g.labelH, labelMax: g.labelMax, onLine: true });
  return { boxes, frames, edges, labels, width, height, foldGap };
}
