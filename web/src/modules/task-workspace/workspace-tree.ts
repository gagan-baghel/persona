// Pure tree & grouping projections for the Task Workspace left sidebar (#19908 P4-14c / P4-16b).
// Aligns with the Direction Kanban: Uncategorized pinned first as the triage inbox,
// active parent/child nesting via `part_of`, and unified Completed/Cancelled history folds.
import type { TodoBoardEntry, TodoBoardProjection, TodoBoardSectionKey } from "../../lib/todo-board-wire";

export type WorkspaceGrouping = "direction" | "status" | "project";

export const CLOSED_BUCKETS: ReadonlySet<string> = new Set(["done", "cancelled"]);
export const UNCATEGORIZED_DIRECTION_KEY = "__uncategorized__";

export interface WorkspaceSidebarTask {
  id: string;
  bucket: TodoBoardSectionKey;
  isClosed: boolean;
  entry: TodoBoardEntry;
  title: string;
  manager?: string;
  updatedAt?: string;
  waitReason: string;
  /** Why the task is idle when the hub says and the row should show it ("Nobody is working on this"), #24266. */
  idleCue?: string;
  hasPendingDecision: boolean;
  direction?: { id: string; label: string };
  repos: readonly { id: string; label: string }[];
  /** The already-projected collaboration-role summary, only while the Labs switch is on. */
  rolePipeline?: import("../../lib/task-core-wire").RolePipelineSummary;
}

export interface WorkspaceChildProgress {
  done: number;
  total: number;
  needsYou: number;
}

export interface WorkspaceTreeNode {
  task: WorkspaceSidebarTask;
  children: WorkspaceTreeNode[];
  /** Compact subtask progress shown on parent rows (e.g. `2/5`), combining server `child_summary` and open children. */
  progress?: WorkspaceChildProgress;
  /** True when this task is rendered indented under its `part_of` parent inside the current tree. */
  nested: boolean;
}

export interface WorkspaceDirectionSectionModel {
  id: string;
  label: string;
  uncategorized: boolean;
  openCount: number;
  needsYouCount: number;
  doneCount: number;
  hasRunning: boolean;
  roots: WorkspaceTreeNode[];
  openTaskIds: ReadonlySet<string>;
}

export interface WorkspaceProjectSectionModel {
  key: string;
  label: string;
  uncategorized: boolean;
  openCount: number;
  needsYouCount: number;
  roots: WorkspaceTreeNode[];
  openTaskIds: ReadonlySet<string>;
}

export interface WorkspaceStatusSectionModel {
  key: TodoBoardSectionKey;
  totalCount: number;
  tasks: WorkspaceSidebarTask[];
}

export interface WorkspaceDoneDirectionBucket {
  id: string;
  label: string;
  uncategorized: boolean;
  count: number;
  tasks: WorkspaceSidebarTask[];
}

/** Whether a sidebar task matches a trimmed, lowercased search query. */
export function matchesTaskSearch(task: WorkspaceSidebarTask, normalizedQuery: string): boolean {
  if (!normalizedQuery) return true;
  if (task.title.toLowerCase().includes(normalizedQuery)) return true;
  if (task.entry.parent_title?.toLowerCase().includes(normalizedQuery)) return true;
  if (task.direction?.label.toLowerCase().includes(normalizedQuery)) return true;
  if (task.waitReason.toLowerCase().includes(normalizedQuery)) return true;
  for (const repo of task.repos) {
    if (repo.label.toLowerCase().includes(normalizedQuery)) return true;
  }
  return false;
}

/**
 * Checks whether attaching `childId` under `parentId` would introduce a cycle via `part_of`.
 */
function createsCycle(
  childId: string,
  parentId: string,
  byId: ReadonlyMap<string, WorkspaceSidebarTask>,
): boolean {
  const seen = new Set<string>([childId]);
  let cur: string | undefined = parentId;
  while (cur) {
    if (seen.has(cur)) return true;
    seen.add(cur);
    cur = byId.get(cur)?.entry.part_of?.trim() || undefined;
  }
  return false;
}

/**
 * Builds an in-place parent/child tree from a flat ordered list of open tasks using each entry's
 * `part_of` pointer (supplied by `board?include_open_children=true`).
 * - Preserves input priority order for both roots and siblings.
 * - Guards against self-references and cycles so no task ever disappears.
 * - Computes compact `done/total` progress combining server `child_summary` and visible open children.
 */
export function buildSectionTaskTree(tasks: readonly WorkspaceSidebarTask[]): WorkspaceTreeNode[] {
  if (tasks.length === 0) return [];
  const byId = new Map<string, WorkspaceSidebarTask>();
  for (const task of tasks) {
    if (!byId.has(task.id)) byId.set(task.id, task);
  }

  const childrenMap = new Map<string, WorkspaceSidebarTask[]>();
  const rootTasks: WorkspaceSidebarTask[] = [];

  for (const task of tasks) {
    const parentId = task.entry.part_of?.trim();
    if (
      parentId &&
      parentId !== task.id &&
      byId.has(parentId) &&
      !createsCycle(task.id, parentId, byId)
    ) {
      const list = childrenMap.get(parentId);
      if (list) list.push(task);
      else childrenMap.set(parentId, [task]);
    } else {
      rootTasks.push(task);
    }
  }

  const buildNode = (task: WorkspaceSidebarTask, nested: boolean): WorkspaceTreeNode => {
    const rawChildren = childrenMap.get(task.id) ?? [];
    const children = rawChildren.map((child) => buildNode(child, true));
    const summary = task.entry.child_summary;

    let progress: WorkspaceChildProgress | undefined;
    if (summary && summary.total > 0) {
      const openChildrenNeedsYou = children.reduce(
        (n, c) => n + (c.task.bucket === "needs_you" ? 1 : 0) + (c.progress?.needsYou ?? 0),
        0,
      );
      progress = {
        done: summary.done,
        total: Math.max(summary.total, summary.done + children.length),
        needsYou: Math.max(summary.needs_you, openChildrenNeedsYou),
      };
    } else if (children.length > 0) {
      const needsYou = children.reduce(
        (n, c) => n + (c.task.bucket === "needs_you" ? 1 : 0) + (c.progress?.needsYou ?? 0),
        0,
      );
      progress = { done: 0, total: children.length, needsYou };
    }

    return {
      task,
      children,
      ...(progress ? { progress } : {}),
      nested,
    };
  };

  return rootTasks.map((root) => buildNode(root, false));
}

/**
 * Filters a task tree by search query while preserving ancestor context for matching children
 * (and keeping children of a directly matched parent).
 */
export function filterTreeBySearch(
  roots: readonly WorkspaceTreeNode[],
  normalizedQuery: string,
): WorkspaceTreeNode[] {
  if (!normalizedQuery) return [...roots];
  const walk = (node: WorkspaceTreeNode): WorkspaceTreeNode | null => {
    const selfMatches = matchesTaskSearch(node.task, normalizedQuery);
    if (selfMatches) return node;
    const matchedChildren: WorkspaceTreeNode[] = [];
    for (const child of node.children) {
      const next = walk(child);
      if (next) matchedChildren.push(next);
    }
    if (matchedChildren.length === 0) return null;
    return { ...node, children: matchedChildren };
  };
  const out: WorkspaceTreeNode[] = [];
  for (const root of roots) {
    const next = walk(root);
    if (next) out.push(next);
  }
  return out;
}

/** Counts total tasks across a forest of tree nodes. */
export function countTreeNodes(roots: readonly WorkspaceTreeNode[]): number {
  let total = 0;
  const walk = (nodes: readonly WorkspaceTreeNode[]) => {
    for (const n of nodes) {
      total++;
      if (n.children.length > 0) walk(n.children);
    }
  };
  walk(roots);
  return total;
}

/** Collects all task IDs present in a forest of tree nodes. */
export function collectTreeTaskIds(roots: readonly WorkspaceTreeNode[]): Set<string> {
  const ids = new Set<string>();
  const walk = (nodes: readonly WorkspaceTreeNode[]) => {
    for (const n of nodes) {
      ids.add(n.task.id);
      if (n.children.length > 0) walk(n.children);
    }
  };
  walk(roots);
  return ids;
}

/** Finds all ancestor task IDs leading to `targetId` in a forest so selected subtasks auto-expand. */
export function findAncestorTaskIds(
  roots: readonly WorkspaceTreeNode[],
  targetId: string | undefined,
): Set<string> {
  const ancestors = new Set<string>();
  if (!targetId) return ancestors;
  const dfs = (nodes: readonly WorkspaceTreeNode[], chain: string[]): boolean => {
    for (const node of nodes) {
      if (node.task.id === targetId) {
        for (const id of chain) ancestors.add(id);
        return true;
      }
      if (node.children.length > 0 && dfs(node.children, [...chain, node.task.id])) {
        return true;
      }
    }
    return false;
  };
  dfs(roots, []);
  return ancestors;
}

/**
 * Builds the default Direction-grouped sidebar sections:
 * - Uncategorized direction (`direction_id === ""`) pinned first as the triage inbox (matching Direction Kanban).
 * - Named directions follow in server order, each with an in-place indented active parent/child tree.
 */
export function buildDirectionSections({
  board,
  openTaskById,
  directionLabelById,
  uncategorizedLabel,
  normalizedQuery,
  activeDirectionId,
  endedIds,
}: {
  board: TodoBoardProjection | null;
  openTaskById: ReadonlyMap<string, WorkspaceSidebarTask>;
  directionLabelById: ReadonlyMap<string, string>;
  uncategorizedLabel: string;
  normalizedQuery: string;
  activeDirectionId: string;
  endedIds?: ReadonlySet<string>;
}): WorkspaceDirectionSectionModel[] {
  if (!board) return [];

  const namedSections: WorkspaceDirectionSectionModel[] = [];
  const assignedOpenIds = new Set<string>();
  let uncategorizedDoneCount = 0;
  const uncategorizedOpenTasks: WorkspaceSidebarTask[] = [];
  const uncategorizedSeen = new Set<string>();

  for (const dg of board.direction_groups ?? []) {
    const rawId = dg.direction_id?.trim() ?? "";
    const openTasks: WorkspaceSidebarTask[] = [];
    const seen = new Set<string>();
    for (const tid of dg.todo_ids ?? []) {
      if (seen.has(tid)) continue;
      seen.add(tid);
      const task = openTaskById.get(tid);
      if (!task) continue;
      if (!rawId) {
        if (!uncategorizedSeen.has(tid)) {
          uncategorizedSeen.add(tid);
          uncategorizedOpenTasks.push(task);
        }
      } else {
        assignedOpenIds.add(tid);
        openTasks.push(task);
      }
    }

    if (!rawId) {
      uncategorizedDoneCount += dg.counts.done;
      continue;
    }

    const fullTree = buildSectionTaskTree(openTasks);
    const roots = filterTreeBySearch(fullTree, normalizedQuery);
    const visibleOpenIds = collectTreeTaskIds(roots);
    const openCount = visibleOpenIds.size;
    const doneCount = normalizedQuery ? 0 : dg.counts.done;

    if (openCount === 0 && doneCount === 0 && rawId !== activeDirectionId && !endedIds?.has(rawId)) {
      continue;
    }
    if (normalizedQuery && openCount === 0) {
      continue;
    }

    let needsYouCount = 0;
    let hasRunning = false;
    for (const tid of visibleOpenIds) {
      const task = openTaskById.get(tid);
      if (!task) continue;
      if (task.bucket === "needs_you") needsYouCount++;
      if (task.bucket === "in_progress") hasRunning = true;
    }

    namedSections.push({
      id: rawId,
      label: dg.label?.trim() || directionLabelById.get(rawId) || rawId,
      uncategorized: false,
      openCount,
      needsYouCount: normalizedQuery ? needsYouCount : Math.max(needsYouCount, dg.counts.needs_you),
      doneCount,
      hasRunning,
      roots,
      openTaskIds: visibleOpenIds,
    });
  }

  // Catch any open task that didn't appear in a named direction_group.
  for (const [tid, task] of openTaskById) {
    if (!assignedOpenIds.has(tid) && !uncategorizedSeen.has(tid)) {
      uncategorizedSeen.add(tid);
      uncategorizedOpenTasks.push(task);
    }
  }

  const uncatFullTree = buildSectionTaskTree(uncategorizedOpenTasks);
  const uncatRoots = filterTreeBySearch(uncatFullTree, normalizedQuery);
  const uncatOpenIds = collectTreeTaskIds(uncatRoots);
  const uncatOpenCount = uncatOpenIds.size;
  const uncatDone = normalizedQuery ? 0 : uncategorizedDoneCount;

  let uncatSection: WorkspaceDirectionSectionModel | null = null;
  if (uncatOpenCount > 0 || (!normalizedQuery && uncatDone > 0)) {
    let needsYouCount = 0;
    let hasRunning = false;
    for (const tid of uncatOpenIds) {
      const task = openTaskById.get(tid);
      if (!task) continue;
      if (task.bucket === "needs_you") needsYouCount++;
      if (task.bucket === "in_progress") hasRunning = true;
    }
    uncatSection = {
      id: UNCATEGORIZED_DIRECTION_KEY,
      label: uncategorizedLabel,
      uncategorized: true,
      openCount: uncatOpenCount,
      needsYouCount,
      doneCount: uncatDone,
      hasRunning,
      roots: uncatRoots,
      openTaskIds: uncatOpenIds,
    };
  }

  return uncatSection ? [uncatSection, ...namedSections] : namedSections;
}

/** Reorder only the direction rail. The board, Kanban and history filters keep hub order. */
export function focusDirectionSections(
  sections: readonly WorkspaceDirectionSectionModel[],
  openTasks: ReadonlyMap<string, WorkspaceSidebarTask>,
  ended: ReadonlySet<string>,
  leaders: readonly string[],
) {
  const pins = new Map(leaders.map((id, index) => [id, index]));
  const history: WorkspaceDirectionSectionModel[] = [];
  const active: WorkspaceDirectionSectionModel[] = [];
  const latest = new Map<string, number>();
  let loose: WorkspaceDirectionSectionModel | undefined;
  for (const section of sections) {
    if (section.uncategorized) {
      loose = section;
    } else if (!section.openCount) {
      history.push(section);
    } else {
      active.push(section);
      let time = 0;
      for (const id of section.openTaskIds) {
        const updated = openTasks.get(id)?.updatedAt;
        if (updated) time = Math.max(time, Date.parse(updated) || 0);
      }
      latest.set(section.id, time);
    }
  }
  active.sort((a, b) =>
    Number(ended.has(a.id)) - Number(ended.has(b.id)) ||
    (pins.get(a.id) ?? pins.size) - (pins.get(b.id) ?? pins.size) ||
    b.needsYouCount - a.needsYouCount ||
    latest.get(b.id)! - latest.get(a.id)! ||
    a.label.localeCompare(b.label),
  );
  return { active, loose, history };
}

/**
 * Builds Project-grouped sidebar sections from `board.project_groups` with in-place parent/child trees.
 */
export function buildProjectSections({
  board,
  openTaskById,
  uncategorizedLabel,
  normalizedQuery,
}: {
  board: TodoBoardProjection | null;
  openTaskById: ReadonlyMap<string, WorkspaceSidebarTask>;
  uncategorizedLabel: string;
  normalizedQuery: string;
}): WorkspaceProjectSectionModel[] {
  if (!board) return [];

  const sections: WorkspaceProjectSectionModel[] = [];
  const assignedOpenIds = new Set<string>();

  for (const pg of board.project_groups ?? []) {
    const openTasks: WorkspaceSidebarTask[] = [];
    const seen = new Set<string>();
    for (const tid of pg.todo_ids ?? []) {
      if (seen.has(tid)) continue;
      seen.add(tid);
      const task = openTaskById.get(tid);
      if (!task) continue;
      assignedOpenIds.add(tid);
      openTasks.push(task);
    }
    const fullTree = buildSectionTaskTree(openTasks);
    const roots = filterTreeBySearch(fullTree, normalizedQuery);
    const visibleOpenIds = collectTreeTaskIds(roots);
    if (visibleOpenIds.size === 0) continue;

    let needsYouCount = 0;
    for (const tid of visibleOpenIds) {
      if (openTaskById.get(tid)?.bucket === "needs_you") needsYouCount++;
    }
    const repoLabel = pg.repositories?.[0]?.label?.trim();
    const label = pg.label?.trim() || pg.project?.trim() || repoLabel || pg.key;
    sections.push({
      key: pg.key,
      label,
      uncategorized: false,
      openCount: visibleOpenIds.size,
      needsYouCount,
      roots,
      openTaskIds: visibleOpenIds,
    });
  }

  const remaining: WorkspaceSidebarTask[] = [];
  for (const [tid, task] of openTaskById) {
    if (!assignedOpenIds.has(tid)) remaining.push(task);
  }
  const restRoots = filterTreeBySearch(buildSectionTaskTree(remaining), normalizedQuery);
  const restIds = collectTreeTaskIds(restRoots);
  if (restIds.size > 0) {
    let needsYouCount = 0;
    for (const tid of restIds) {
      if (openTaskById.get(tid)?.bucket === "needs_you") needsYouCount++;
    }
    sections.push({
      key: UNCATEGORIZED_DIRECTION_KEY,
      label: uncategorizedLabel,
      uncategorized: true,
      openCount: restIds.size,
      needsYouCount,
      roots: restRoots,
      openTaskIds: restIds,
    });
  }

  return sections;
}

/**
 * Builds Status-grouped sidebar sections for open buckets only (closed tasks live in the bottom fold).
 */
export function buildOpenStatusSections({
  board,
  openTaskById,
  normalizedQuery,
}: {
  board: TodoBoardProjection | null;
  openTaskById: ReadonlyMap<string, WorkspaceSidebarTask>;
  normalizedQuery: string;
}): WorkspaceStatusSectionModel[] {
  if (!board) return [];
  const sections: WorkspaceStatusSectionModel[] = [];
  for (const group of board.status_groups ?? []) {
    if (CLOSED_BUCKETS.has(group.key)) continue;
    const tasks: WorkspaceSidebarTask[] = [];
    for (const entry of group.entries ?? []) {
      const task = openTaskById.get(entry.todo_id);
      if (!task) continue;
      if (!matchesTaskSearch(task, normalizedQuery)) continue;
      tasks.push(task);
    }
    if (tasks.length === 0) continue;
    sections.push({
      key: group.key,
      totalCount: normalizedQuery ? tasks.length : Math.max(tasks.length, group.total_count),
      tasks,
    });
  }
  return sections;
}

/**
 * Groups completed task counts and local fallback entries by direction for the bottom Completed fold's
 * compact direction selector. Always includes directions with server-reported completed counts (including
 * folded completed subtasks) so selecting any direction works both with and without search active.
 */
export function buildDoneDirectionBuckets({
  board,
  doneTasks,
  directionLabelById,
  uncategorizedLabel,
  normalizedQuery,
}: {
  board: TodoBoardProjection | null;
  doneTasks: readonly WorkspaceSidebarTask[];
  directionLabelById: ReadonlyMap<string, string>;
  uncategorizedLabel: string;
  normalizedQuery: string;
}): WorkspaceDoneDirectionBucket[] {
  const byDir = new Map<string, WorkspaceDoneDirectionBucket>();

  for (const dg of board?.direction_groups ?? []) {
    if (dg.counts.done <= 0) continue;
    const rawId = dg.direction_id?.trim() ?? "";
    const id = rawId || UNCATEGORIZED_DIRECTION_KEY;
    const existing = byDir.get(id);
    if (existing) {
      existing.count += dg.counts.done;
    } else {
      byDir.set(id, {
        id,
        label: rawId ? (dg.label?.trim() || directionLabelById.get(rawId) || rawId) : uncategorizedLabel,
        uncategorized: !rawId,
        count: dg.counts.done,
        tasks: [],
      });
    }
  }

  for (const task of doneTasks) {
    const id = task.direction?.id?.trim() || UNCATEGORIZED_DIRECTION_KEY;
    const existing = byDir.get(id);
    if (existing) {
      existing.tasks.push(task);
      if (!normalizedQuery && existing.tasks.length > existing.count) {
        existing.count = existing.tasks.length;
      }
    } else {
      byDir.set(id, {
        id,
        label: task.direction?.label || uncategorizedLabel,
        uncategorized: id === UNCATEGORIZED_DIRECTION_KEY,
        count: 1,
        tasks: [task],
      });
    }
  }

  const named: WorkspaceDoneDirectionBucket[] = [];
  let uncat: WorkspaceDoneDirectionBucket | undefined;
  for (const bucket of byDir.values()) {
    if (bucket.uncategorized) uncat = bucket;
    else named.push(bucket);
  }
  if (uncat) named.push(uncat);
  return named;
}
