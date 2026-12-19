import type { ExtensionViewRecord } from './ExtensionViewTree';
import type { ViewVisibility } from './ViewExpr';

export interface GraphStepEdge {
  from: string;
  to: string;
}

export interface GraphEdge extends GraphStepEdge {
  label?: string;
  tone?: string;
}

export interface GraphStep {
  title: string;
  detail?: string;
  nodes?: string[];
  edges?: GraphStepEdge[];
}

export interface GraphNodeLink {
  title: string;
  url: string;
}

export interface GraphNodeFact {
  label: string;
  value: string;
  icon: string;
}

export interface GraphNode {
  id: string;
  title: string;
  subtitle?: string;
  group?: string;
  tone?: string;
  color?: string;
  icon?: string;
  badge?: ExtensionViewRecord;
  progress?: number;
  facts?: GraphNodeFact[];
  detail?: string;
  links?: GraphNodeLink[];
  action?: ExtensionViewRecord;
}

export interface GraphComponent extends ViewVisibility {
  type: 'graph';
  nodes: GraphNode[];
  edges?: GraphEdge[];
  steps?: GraphStep[];
  layout?: 'tree' | 'layered';
  direction?: 'right' | 'down';
  selected?: string;
  folded?: string[];
}

export interface GraphPoint { x: number; y: number; }

export interface GraphFrame { group: string; members: string[]; }

export interface GraphRenderLayout {
  at: Map<string, GraphPoint>;
  width: number;
  height: number;
  edges: GraphEdge[];
  order: string[];
  depth: Map<string, number>;
  folds: Map<string, number>;
  frames: GraphFrame[];
}

interface GraphTopology {
  nodes: Map<string, GraphNode>;
  parents: Map<string, string[]>;
  children: Map<string, string[]>;
  edges: GraphEdge[];
  roots: string[];
}

interface GraphPlacement {
  slots: Map<string, number>;
  levels: Map<string, number>;
  frames: GraphFrame[];
}

const MAX_NODES = 300;
const MAX_EDGES = 600;
const GROUP_GAP = 0.25;

function record(value: Object | undefined): ExtensionViewRecord {
  return value && typeof value === 'object' && !Array.isArray(value) ? value as ExtensionViewRecord : {};
}

function items(value: Object | undefined, limit: number): Object[] {
  return Array.isArray(value) ? (value as Object[]).slice(0, limit) : [];
}

function text(value: ExtensionViewRecord, key: string): string {
  const raw = value[key];
  return typeof raw === 'string' ? raw as string : '';
}

function strings(value: Object | undefined, limit: number): string[] {
  return items(value, limit).filter((raw: Object): boolean => typeof raw === 'string') as string[];
}

function decodeStepEdge(raw: Object): GraphStepEdge {
  const value = record(raw);
  return { from: text(value, 'from'), to: text(value, 'to') };
}

export function decodeGraphComponent(item: ExtensionViewRecord): GraphComponent {
  const nodes: GraphNode[] = [];
  for (const raw of items(item['nodes'], MAX_NODES)) {
    const value = record(raw);
    const id = text(value, 'id'), title = text(value, 'title');
    if (!id || !title) continue;
    const progress = value['progress'];
    const facts = items(value['facts'], 8).map((rawFact: Object): GraphNodeFact => {
      const fact = record(rawFact);
      return { label: text(fact, 'label'), value: text(fact, 'value'), icon: text(fact, 'icon') };
    }).filter((fact: GraphNodeFact): boolean => fact.value.length > 0);
    const links = items(value['links'], 8).map((rawLink: Object): GraphNodeLink => {
      const link = record(rawLink);
      return { title: text(link, 'title'), url: text(link, 'url') };
    }).filter((link: GraphNodeLink): boolean => link.title.length > 0 && link.url.length > 0);
    nodes.push({
      id: id, title: title, group: text(value, 'group'), subtitle: text(value, 'subtitle'),
      tone: text(value, 'tone'), color: text(value, 'color'), icon: text(value, 'icon'),
      progress: typeof progress === 'number' && Number.isFinite(progress as number) ?
        Math.max(0, Math.min(1, progress as number)) : undefined,
      badge: record(value['badge']), facts: facts, detail: text(value, 'detail'), links: links,
      action: record(value['action'])
    });
  }
  const edges = items(item['edges'], MAX_EDGES).map((raw: Object): GraphEdge => {
    const edge = record(raw);
    return { from: text(edge, 'from'), to: text(edge, 'to'), label: text(edge, 'label'), tone: text(edge, 'tone') };
  });
  const steps = items(item['steps'], 20).map((raw: Object): GraphStep => {
    const step = record(raw);
    return {
      title: text(step, 'title'), detail: text(step, 'detail'),
      nodes: strings(step['nodes'], 60),
      edges: items(step['edges'], 120).map(decodeStepEdge)
    };
  }).filter((step: GraphStep): boolean => step.title.length > 0);
  return {
    type: 'graph', nodes: nodes, edges: edges, steps: steps, selected: text(item, 'selected'),
    folded: strings(item['folded'], MAX_NODES),
    layout: item['layout'] === 'layered' ? 'layered' : 'tree',
    direction: item['direction'] === 'down' ? 'down' : 'right'
  };
}

export function graphEdgeKey(edge: GraphStepEdge): string {
  return JSON.stringify([edge.from, edge.to]);
}

function neighbors(byNode: Map<string, string[]>, id: string): string[] {
  return byNode.get(id) || [];
}

function topology(graph: GraphComponent): GraphTopology {
  const nodes = new Map<string, GraphNode>();
  for (const node of graph.nodes.slice(0, MAX_NODES)) if (node.id && !nodes.has(node.id)) nodes.set(node.id, node);
  const parents = new Map<string, string[]>();
  const children = new Map<string, string[]>();
  for (const id of nodes.keys()) {
    parents.set(id, []);
    children.set(id, []);
  }

  const edges: GraphEdge[] = [];
  for (const edge of (graph.edges || []).slice(0, MAX_EDGES)) {
    const from = children.get(edge.from), to = parents.get(edge.to);
    if (!from || !to || edge.from === edge.to || from.includes(edge.to)) continue;
    if (graph.layout !== 'layered' && to.length > 0) continue;
    from.push(edge.to);
    to.push(edge.from);
    edges.push(edge);
  }

  // A malformed payload can contain a cycle. Drop cyclic back edges and keep every valid node.
  const active = new Set<string>();
  const visited = new Set<string>();
  const backEdges = new Set<string>();
  const visit = (id: string): void => {
    visited.add(id);
    active.add(id);
    for (const child of neighbors(children, id)) {
      if (active.has(child)) backEdges.add(graphEdgeKey({ from: id, to: child }));
      else if (!visited.has(child)) visit(child);
    }
    active.delete(id);
  };
  for (const id of nodes.keys()) if (!visited.has(id)) visit(id);

  const safeEdges = edges.filter((edge: GraphEdge): boolean => {
    if (!backEdges.has(graphEdgeKey(edge))) return true;
    const from = neighbors(children, edge.from), to = neighbors(parents, edge.to);
    from.splice(from.indexOf(edge.to), 1);
    to.splice(to.indexOf(edge.from), 1);
    return false;
  });
  const roots = Array.from(nodes.keys()).filter((id: string): boolean => neighbors(parents, id).length === 0);
  return { nodes: nodes, parents: parents, children: children, edges: safeEdges, roots: roots };
}

function groupOf(tree: GraphTopology, id: string): string {
  return tree.nodes.get(id)?.group || '';
}

function groupChanges(before: string, after: string): boolean {
  return before !== after && (before.length > 0 || after.length > 0);
}

function regroup(run: string[], key: (id: string) => string): string[] {
  const groups = new Map<string, string[]>();
  for (const id of run) {
    const name = key(id);
    if (!name) continue;
    const group = groups.get(name) || [];
    group.push(id);
    groups.set(name, group);
  }
  const ordered: string[] = [];
  for (const id of run) {
    const name = key(id);
    if (!name) ordered.push(id);
    else {
      const group = groups.get(name);
      if (group) {
        ordered.push(...group);
        groups.delete(name);
      }
    }
  }
  return ordered;
}

function groupFrames(tree: GraphTopology, run: string[], key: (id: string) => string, frames: GraphFrame[]): void {
  let start = 0;
  while (start < run.length) {
    const group = key(run[start]);
    let end = start + 1;
    while (end < run.length && key(run[end]) === group) end++;
    if (group) frames.push({ group: groupOf(tree, run[start]), members: run.slice(start, end) });
    start = end;
  }
}

function reachable(roots: string[], children: Map<string, string[]>, folded: Set<string>): Set<string> {
  const seen = new Set<string>(roots);
  const queue = roots.slice();
  for (let i = 0; i < queue.length; i++) {
    if (folded.has(queue[i])) continue;
    for (const id of neighbors(children, queue[i])) {
      if (seen.has(id)) continue;
      seen.add(id);
      queue.push(id);
    }
  }
  return seen;
}

function treePlacement(tree: GraphTopology, roots: string[], kids: (id: string) => string[]): GraphPlacement {
  const slots = new Map<string, number>(), levels = new Map<string, number>();
  const frames: GraphFrame[] = [];
  const group = (id: string): string => groupOf(tree, id);
  groupFrames(tree, roots, group, frames);
  let next = 0;
  const place = (id: string, level: number): void => {
    levels.set(id, level);
    const children = kids(id);
    if (children.length === 0) {
      slots.set(id, next++);
      return;
    }
    groupFrames(tree, children, group, frames);
    for (let i = 0; i < children.length; i++) {
      if (i > 0 && groupChanges(group(children[i - 1]), group(children[i]))) next += GROUP_GAP;
      place(children[i], level + 1);
    }
    slots.set(id, ((slots.get(children[0]) || 0) + (slots.get(children[children.length - 1]) || 0)) / 2);
  };
  for (let i = 0; i < roots.length; i++) {
    if (i > 0) next += 0.5;
    place(roots[i], 0);
  }
  return { slots: slots, levels: levels, frames: frames };
}

interface MeanPosition {
  id: string;
  original: number;
  sum: number;
  count: number;
}

function orderLayer(row: string[], positions: Map<string, number>, related: Map<string, string[]>): string[] {
  const keys = row.map((id: string, original: number): MeanPosition => {
    const near = neighbors(related, id);
    const own = positions.get(id) || 0;
    const sum = near.reduce((total: number, id: string): number => total + (positions.get(id) || 0), 0);
    return { id: id, original: original, sum: near.length > 0 ? sum : own, count: Math.max(1, near.length) };
  });
  keys.sort((a: MeanPosition, b: MeanPosition): number => a.sum * b.count - b.sum * a.count || a.original - b.original);
  const sorted = keys.map((key: MeanPosition): string => key.id);
  sorted.forEach((id: string, index: number): void => { positions.set(id, index); });
  return sorted;
}

function layeredPlacement(tree: GraphTopology, visible: Set<string>, folded: Set<string>): GraphPlacement {
  const ids = Array.from(tree.nodes.keys()).filter((id: string): boolean => visible.has(id));
  const layers: string[][] = [];
  const parents = new Map<string, string[]>(), children = new Map<string, string[]>();
  const pending = new Map<string, number>(), levels = new Map<string, number>();
  const queue: string[] = [];
  for (const id of ids) {
    const upstream = neighbors(tree.parents, id).filter((p: string): boolean => visible.has(p) && !folded.has(p));
    parents.set(id, upstream);
    children.set(id, folded.has(id) ? [] : neighbors(tree.children, id).filter((c: string): boolean => visible.has(c)));
    pending.set(id, upstream.length);
    if (upstream.length === 0) queue.push(id);
  }
  for (let i = 0; i < queue.length; i++) {
    const id = queue[i];
    let level = 0;
    for (const from of neighbors(parents, id)) level = Math.max(level, (levels.get(from) || 0) + 1);
    levels.set(id, level);
    for (const child of neighbors(children, id)) {
      const count = (pending.get(child) || 0) - 1;
      pending.set(child, count);
      if (count === 0) queue.push(child);
    }
  }
  const positions = new Map<string, number>();
  for (const id of ids) {
    const level = levels.get(id) || 0;
    if (!layers[level]) layers[level] = [];
    positions.set(id, layers[level].length);
    layers[level].push(id);
  }
  for (let i = 1; i < layers.length; i++) layers[i] = orderLayer(layers[i], positions, parents);
  for (let i = layers.length - 2; i >= 0; i--) layers[i] = orderLayer(layers[i], positions, children);

  const keys = new Map<string, string>();
  for (const id of ids) {
    const group = groupOf(tree, id);
    if (group) keys.set(id, JSON.stringify([neighbors(parents, id).slice().sort(), group]));
  }
  const key = (id: string): string => keys.get(id) || '';
  const slots = new Map<string, number>(), widths: number[] = [];
  const frames: GraphFrame[] = [];
  let widest = 0;
  for (let row = 0; row < layers.length; row++) {
    const run = regroup(layers[row], key);
    layers[row] = run;
    let slot = 0;
    for (let i = 0; i < run.length; i++) {
      if (i > 0) slot += 1 + (groupChanges(key(run[i - 1]), key(run[i])) ? GROUP_GAP : 0);
      slots.set(run[i], slot);
    }
    widths.push(slot + 1);
    widest = Math.max(widest, slot + 1);
    groupFrames(tree, run, key, frames);
  }
  for (let row = 0; row < layers.length; row++) {
    const offset = (widest - widths[row]) / 2;
    for (const id of layers[row]) slots.set(id, (slots.get(id) || 0) + offset);
  }
  return { slots: slots, levels: levels, frames: frames };
}

/** Follows the shared graph-layout fixtures. The coordinates are in node slots. */
export function layoutGraph(graph: GraphComponent, foldOverride?: string[]): GraphRenderLayout {
  const tree = topology(graph);
  const folded = new Set<string>(foldOverride || graph.folded || []);
  const visible = reachable(tree.roots, tree.children, folded);
  const group = (id: string): string => groupOf(tree, id);
  const roots = regroup(tree.roots, group);
  const kids = (id: string): string[] =>
    folded.has(id) ? [] : regroup(neighbors(tree.children, id).filter((c: string): boolean => visible.has(c)), group);
  const order: string[] = [], depth = new Map<string, number>();
  const read = (id: string, level: number): void => {
    if (depth.has(id)) return;
    order.push(id);
    depth.set(id, level);
    for (const child of kids(id)) read(child, level + 1);
  };
  for (const root of roots) read(root, 0);

  const placed = graph.layout === 'layered' ? layeredPlacement(tree, visible, folded) : treePlacement(tree, roots, kids);
  const at = new Map<string, GraphPoint>(), folds = new Map<string, number>();
  let width = 0, height = 0;
  for (const id of order) {
    const level = placed.levels.get(id) || 0, slot = placed.slots.get(id) || 0;
    const point: GraphPoint = graph.direction === 'down' ? { x: slot, y: level } : { x: level, y: slot };
    at.set(id, point);
    width = Math.max(width, point.x);
    height = Math.max(height, point.y);
    const children = neighbors(tree.children, id);
    if (children.length > 0) {
      let hidden = 0;
      if (folded.has(id)) {
        for (const child of reachable(children, tree.children, new Set<string>())) if (!visible.has(child)) hidden++;
      }
      folds.set(id, hidden);
    }
  }
  const edges = tree.edges.filter((edge: GraphEdge): boolean =>
    visible.has(edge.from) && visible.has(edge.to) && !folded.has(edge.from));
  return { at: at, width: width + 1, height: height + 1, edges: edges, order: order, depth: depth, folds: folds, frames: placed.frames };
}

export interface GraphStepSelection {
  title: string;
  detail: string;
  nodes: Set<string>;
  edges: Set<string>;
}

export function graphStepSelection(graph: GraphComponent, layout: GraphRenderLayout, index: number): GraphStepSelection | undefined {
  const step = graph.steps?.[index];
  if (!step) return undefined;
  const visibleEdges = new Set<string>(layout.edges.map(graphEdgeKey));
  const nodes = (step.nodes || []).filter((id: string): boolean => layout.at.has(id));
  const edges = (step.edges || []).map(graphEdgeKey).filter((key: string): boolean => visibleEdges.has(key));
  return { title: step.title, detail: step.detail || '', nodes: new Set<string>(nodes), edges: new Set<string>(edges) };
}
