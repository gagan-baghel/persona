// Multi-column Direction Kanban board + right slide-over Quick-Peek Drawer for Global Workspace Overview
// (#19908 P4-14d / P4-16b / P4-19b).
// Reversible rollout (`docs/design/PRINCIPLES.md`, "Reversible rollout for existing UI interaction changes"):
// the entire `task-workspace` module is already gated behind the off-by-default Assistant Labs switch
// (`tasks_kernel` / `module.task-workspace`; see `module.ts` and the Task Workspace integration detail),
// so default primary screens stay 100% pixel-identical when Labs is off (`npm run build:core-only` verifies
// zero module chunks or strings load). Inside the opted-in module, `"auto"` nesting mode is paired with an
// immediate, persisted one-click toolbar switch (`persona.taskWorkspace.kanbanNestingMode`: `"auto"` <->
// `"grouped"`) and preserves full view + cross-direction move affordances on the lifted umbrella header bar.
//
// Domain rule: task phases (needs_you / working / waiting / pending_review / done) are read-only live
// projections from Agent execution and gates. Columns are ALWAYS grouped by Direction with Uncategorized
// pinned first as the triage inbox, empty direction columns hidden by default behind a toolbar toggle
// (while card and umbrella move menus always list every direction). In default "auto" nesting mode, a named
// direction column with a single top-level umbrella parent and >= 1 active subtasks automatically lifts that
// umbrella into a compact clickable header bar (with a quick menu for View details and Move to direction,
// preserving full subtree move semantics) and flattens its direct active subtasks into standalone cards
// (keeping deeper grandchildren converged inside their parent card). Never shown in single-direction mode.
import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createTask, getCachedTaskDetail, type TaskCreateRetry, type TaskSummary } from "../../features/tasks";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { composing } from "../../lib/send-history";
import { useStore } from "../../lib/store";
import type { RolePipelineSummary } from "../../lib/task-core-wire";
import {
  parseTodoBoardSectionKey,
  type TodoBoardProjection,
  type TodoBoardSectionKey,
} from "../../lib/todo-board-wire";
import { Button, IconButton, Menu, Spinner, toast, useMenu } from "../../ui/atoms";
import { CountBadge } from "../../ui/CountBadge";
import { DisclosureButton } from "../../ui/Disclosure";
import { Icon } from "../../ui/icons";
import type { MenuItem } from "../../ui/menu-model";
import { When } from "../../ui/When";
import { TaskDetailView } from "../../views/tasks/TaskDetailView";
import { reorganizeWorkspaceTasks, type WorkspaceFilterOption } from "./api";
import { TaskStatusIndicator } from "./TaskStatusMark";
import type { HydratedTaskMeta } from "./useTaskTitleHydration";
import {
  CLOSED_BUCKETS,
  UNCATEGORIZED_DIRECTION_KEY,
  type WorkspaceSidebarTask,
} from "./workspace-tree";

const RolePipelineMiniRail = lazy(() => import("../../views/assistant/RolePipelineMiniRail"));

const DRAG_MIME = "application/x-persona-task-id";
const MAX_INLINE_SUBTASKS = 3;

export type DirectionKanbanNestingMode = "auto" | "grouped";
export const KANBAN_NESTING_MODE_STORAGE_KEY = "persona.taskWorkspace.kanbanNestingMode";

export function readKanbanNestingModePref(): DirectionKanbanNestingMode {
  try {
    return localStorage.getItem(KANBAN_NESTING_MODE_STORAGE_KEY) === "grouped" ? "grouped" : "auto";
  } catch {
    return "auto";
  }
}

export function writeKanbanNestingModePref(mode: DirectionKanbanNestingMode): void {
  try {
    localStorage.setItem(KANBAN_NESTING_MODE_STORAGE_KEY, mode);
  } catch {
    // ignore storage failures in private browsing
  }
}

export interface DirectionKanbanUmbrellaModel {
  id: string;
  title: string;
  bucket: TodoBoardSectionKey;
  manager?: string;
  childProgress: { done: number; total: number; needsYou: number };
  hasPendingDecision: boolean;
  /** Real direction ID (`""` for Uncategorized). */
  directionId: string;
}

export interface DirectionKanbanSubtaskModel {
  id: string;
  title: string;
  bucket: TodoBoardSectionKey;
  manager?: string;
}

export interface DirectionKanbanCardModel {
  id: string;
  title: string;
  bucket: TodoBoardSectionKey;
  manager?: string;
  updatedAt?: string;
  partOf?: string;
  parentTitle?: string;
  childProgress?: { done: number; total: number; needsYou: number };
  activeSubtasks: DirectionKanbanSubtaskModel[];
  hasPendingDecision: boolean;
  waitReason: string;
  repoLabel?: string;
  /** Real direction ID (`""` for Uncategorized). */
  directionId: string;
  /** The task's already-projected collaboration-role summary; absent while the Labs switch is off. */
  rolePipeline?: RolePipelineSummary;
}

export interface DirectionKanbanColumnModel {
  /** Stable key: real direction ID, or `UNCATEGORIZED_DIRECTION_KEY` for uncategorized. */
  key: string;
  /** Direction ID passed to `reorganizeWorkspaceTasks` (`""` for uncategorized). */
  directionId: string;
  label: string;
  uncategorized: boolean;
  doneCount: number;
  /** Total active tasks in this column (umbrella parent if lifted + top-level cards + converged active subtasks). */
  activeTaskCount: number;
  /** Non-null when "auto" mode lifts a single umbrella parent shell to the column header bar. */
  umbrellaParent: DirectionKanbanUmbrellaModel | null;
  cards: DirectionKanbanCardModel[];
}

function bucketLabel(key: string): string {
  const parsed = parseTodoBoardSectionKey(key);
  switch (parsed) {
    case "needs_you":
      return t("task-workspace.bucket_needs_you");
    case "can_wait":
      return t("task-workspace.bucket_can_wait");
    case "in_progress":
      return t("task-workspace.bucket_in_progress");
    case "pending_review":
      return t("task-workspace.bucket_pending_review");
    case "waiting":
      return t("task-workspace.bucket_waiting");
    case "todo":
      return t("task-workspace.bucket_todo");
    case "someday":
      return t("task-workspace.bucket_someday");
    case "done":
      return t("task-workspace.bucket_done");
    case "cancelled":
      return t("task-workspace.bucket_cancelled");
    default:
      return t("task-workspace.bucket_unknown");
  }
}

interface BuildColumnsInput {
  board: TodoBoardProjection | null;
  manager?: string;
  openTaskById?: ReadonlyMap<string, WorkspaceSidebarTask>;
  taskById: ReadonlyMap<string, TaskSummary>;
  hydratedTitles: Readonly<Record<string, HydratedTaskMeta>>;
  directionByTask: ReadonlyMap<string, { id: string; label: string }>;
  directionOptions: readonly WorkspaceFilterOption[];
  directionLabelById?: ReadonlyMap<string, string>;
  resolveTitle: (id: string) => string;
  uncategorizedLabel: string;
  optimisticMoves: Readonly<Record<string, string>>;
  optimisticCreated: readonly DirectionKanbanCardModel[];
  nestingMode?: DirectionKanbanNestingMode;
}

/**
 * Converges open child tasks inside their top-level parent card when both reside in the same
 * column, guarding against cycles so no task ever disappears. When `allowSingleUmbrellaFlatten`
 * is true and the column has exactly 1 top-level task with >= 1 active descendant, lifts that
 * umbrella parent into a compact column header bar and flattens its direct children into
 * standalone cards (while still converging grandchildren beneath each child card).
 */
function convergeColumnCards(
  rawCards: readonly DirectionKanbanCardModel[],
  allowSingleUmbrellaFlatten = false,
): {
  cards: DirectionKanbanCardModel[];
  umbrellaParent: DirectionKanbanUmbrellaModel | null;
  activeTaskCount: number;
} {
  if (rawCards.length === 0) return { cards: [], umbrellaParent: null, activeTaskCount: 0 };

  const byId = new Map<string, DirectionKanbanCardModel>();
  for (const card of rawCards) {
    if (!byId.has(card.id)) byId.set(card.id, card);
  }

  const resolveColumnRoot = (card: DirectionKanbanCardModel): string | null => {
    const firstParent = card.partOf?.trim();
    if (!firstParent || firstParent === card.id || !byId.has(firstParent)) return null;
    const seen = new Set<string>([card.id]);
    let cur: string | undefined = firstParent;
    let rootId: string | null = null;
    while (cur) {
      if (seen.has(cur)) return null; // cycle: keep as top-level
      seen.add(cur);
      const ancestor = byId.get(cur);
      if (!ancestor) break;
      rootId = ancestor.id;
      const nextParent = ancestor.partOf?.trim();
      cur = nextParent && byId.has(nextParent) ? nextParent : undefined;
    }
    return rootId;
  };

  const subtasksByRoot = new Map<string, DirectionKanbanSubtaskModel[]>();
  const topLevelCards: DirectionKanbanCardModel[] = [];

  for (const card of rawCards) {
    const rootId = resolveColumnRoot(card);
    if (rootId && rootId !== card.id) {
      const list = subtasksByRoot.get(rootId) ?? [];
      list.push({
        id: card.id,
        title: card.title,
        bucket: card.bucket,
        manager: card.manager,
      });
      subtasksByRoot.set(rootId, list);
    } else {
      topLevelCards.push(card);
    }
  }

  if (allowSingleUmbrellaFlatten && topLevelCards.length === 1 && rawCards.length > 1) {
    const umbrella = topLevelCards[0]!;
    const remainingCards = rawCards.filter((card) => card.id !== umbrella.id);
    if (remainingCards.length > 0) {
      const nestedNeedsYou = remainingCards.filter((item) => item.bucket === "needs_you").length;
      const prev = umbrella.childProgress;
      const childProgress = prev
        ? {
            done: prev.done,
            total: Math.max(prev.total, prev.done + remainingCards.length),
            needsYou: Math.max(prev.needsYou, nestedNeedsYou),
          }
        : {
            done: 0,
            total: remainingCards.length,
            needsYou: nestedNeedsYou,
          };
      // Flatten one level only: direct children become standalone cards, while deeper grandchildren
      // still converge cleanly inside their direct parent card.
      const flattened = convergeColumnCards(remainingCards, false);
      return {
        cards: flattened.cards,
        umbrellaParent: {
          id: umbrella.id,
          title: umbrella.title,
          bucket: umbrella.bucket,
          manager: umbrella.manager,
          childProgress,
          hasPendingDecision: umbrella.hasPendingDecision,
          directionId: umbrella.directionId,
        },
        activeTaskCount: rawCards.length,
      };
    }
  }

  const cards = topLevelCards.map((card) => {
    const nested = subtasksByRoot.get(card.id) ?? [];
    if (nested.length === 0) return card;

    const nestedNeedsYou = nested.filter((item) => item.bucket === "needs_you").length;
    const prev = card.childProgress;
    const childProgress = prev
      ? {
          done: prev.done,
          total: Math.max(prev.total, prev.done + nested.length),
          needsYou: Math.max(prev.needsYou, nestedNeedsYou),
        }
      : {
          done: 0,
          total: nested.length,
          needsYou: nestedNeedsYou,
        };
    return {
      ...card,
      activeSubtasks: nested,
      childProgress,
    };
  });

  return { cards, umbrellaParent: null, activeTaskCount: rawCards.length };
}

/**
 * Walks `part_of` links across the full board projection (and any optimistically created cards)
 * to collect every descendant of `rootId` with cycle protection, so an `include_children: true`
 * move updates cross-column descendants optimistically alongside same-column converged children.
 */
function collectSubtreeDescendantIds(
  board: TodoBoardProjection | null,
  optimisticCreated: readonly DirectionKanbanCardModel[],
  rootId: string,
  convergedSubtasks: readonly DirectionKanbanSubtaskModel[],
): string[] {
  const childrenByParent = new Map<string, string[]>();
  const addEdge = (parentId: string | undefined, childId: string) => {
    const p = parentId?.trim();
    if (!p || p === childId) return;
    const list = childrenByParent.get(p);
    if (list) {
      if (!list.includes(childId)) list.push(childId);
    } else {
      childrenByParent.set(p, [childId]);
    }
  };
  for (const group of board?.status_groups ?? []) {
    for (const entry of group.entries) {
      addEdge(entry.part_of, entry.todo_id);
    }
  }
  for (const created of optimisticCreated) {
    addEdge(created.partOf, created.id);
  }
  for (const sub of convergedSubtasks) {
    addEdge(rootId, sub.id);
  }

  const visited = new Set<string>([rootId]);
  const descendants: string[] = [];
  const queue: string[] = [rootId];
  while (queue.length > 0) {
    const cur = queue.shift()!;
    for (const childId of childrenByParent.get(cur) ?? []) {
      if (visited.has(childId)) continue;
      visited.add(childId);
      descendants.push(childId);
      queue.push(childId);
    }
  }
  return descendants;
}

export function buildDirectionKanbanColumns({
  board,
  manager,
  openTaskById,
  taskById,
  hydratedTitles,
  directionByTask,
  directionOptions,
  directionLabelById,
  resolveTitle,
  uncategorizedLabel,
  optimisticMoves,
  optimisticCreated,
  nestingMode = "auto",
}: BuildColumnsInput): DirectionKanbanColumnModel[] {
  const columnsById = new Map<string, DirectionKanbanColumnModel>();
  const columnOrder: string[] = [];

  const ensureNamedColumn = (dirId: string, label: string, doneCount = 0): DirectionKanbanColumnModel => {
    const existing = columnsById.get(dirId);
    if (existing) {
      if (label && existing.label === dirId) existing.label = label;
      if (doneCount > existing.doneCount) existing.doneCount = doneCount;
      return existing;
    }
    const col: DirectionKanbanColumnModel = {
      key: dirId,
      directionId: dirId,
      label: label || dirId,
      uncategorized: false,
      doneCount,
      activeTaskCount: 0,
      umbrellaParent: null,
      cards: [],
    };
    columnsById.set(dirId, col);
    columnOrder.push(dirId);
    return col;
  };

  let uncategorizedDoneCount = 0;

  for (const dg of board?.direction_groups ?? []) {
    const rawId = dg.direction_id?.trim() ?? "";
    if (!rawId) {
      uncategorizedDoneCount += dg.counts.done;
      continue;
    }
    const label = dg.label?.trim() || directionLabelById?.get(rawId) || rawId;
    ensureNamedColumn(rawId, label, dg.counts.done);
  }

  for (const opt of directionOptions) {
    const id = opt.id.trim();
    if (!id) continue;
    ensureNamedColumn(id, opt.label?.trim() || directionLabelById?.get(id) || id);
  }

  const uncategorizedCol: DirectionKanbanColumnModel = {
    key: UNCATEGORIZED_DIRECTION_KEY,
    directionId: "",
    label: uncategorizedLabel,
    uncategorized: true,
    doneCount: uncategorizedDoneCount,
    activeTaskCount: 0,
    umbrellaParent: null,
    cards: [],
  };

  const pendingDecisionSet = new Set<string>(
    (board?.pending_decisions ?? []).map((item) => item.todo_id),
  );

  const placedIds = new Set<string>();
  const placeCard = (card: DirectionKanbanCardModel) => {
    if (placedIds.has(card.id)) return;
    placedIds.add(card.id);
    const effectiveDir = Object.prototype.hasOwnProperty.call(optimisticMoves, card.id)
      ? optimisticMoves[card.id]!
      : card.directionId;
    const normalizedCard = effectiveDir === card.directionId ? card : { ...card, directionId: effectiveDir };
    if (effectiveDir) {
      const targetCol = ensureNamedColumn(
        effectiveDir,
        directionLabelById?.get(effectiveDir) || effectiveDir,
      );
      targetCol.cards.push(normalizedCard);
    } else {
      uncategorizedCol.cards.push(normalizedCard);
    }
  };

  // Walk open status groups in server priority order (needs_you -> in_progress -> pending_review -> ...).
  for (const group of board?.status_groups ?? []) {
    if (CLOSED_BUCKETS.has(group.key)) continue;
    for (const entry of group.entries) {
      const id = entry.todo_id;
      const sidebarTask = openTaskById?.get(id);
      const summary = taskById.get(id);
      const cached = getCachedTaskDetail(manager, id)?.detail.task;
      const hydrated = hydratedTitles[id];
      const serverDirId = sidebarTask?.direction?.id ?? directionByTask.get(id)?.id ?? "";
      const childSummary = entry.child_summary;

      placeCard({
        id,
        title: sidebarTask?.title || summary?.title || cached?.title || hydrated?.title || resolveTitle(id),
        bucket: group.key,
        manager: sidebarTask?.manager || summary?.manager || cached?.manager || hydrated?.manager || manager,
        updatedAt: sidebarTask?.updatedAt || summary?.updated_at || cached?.updated_at || hydrated?.updated_at,
        partOf: entry.part_of?.trim() || undefined,
        parentTitle: entry.parent_title?.trim() || undefined,
        childProgress:
          childSummary && childSummary.total > 0
            ? {
                done: childSummary.done,
                total: childSummary.total,
                needsYou: childSummary.needs_you,
              }
            : undefined,
        activeSubtasks: [],
        hasPendingDecision: sidebarTask?.hasPendingDecision ?? pendingDecisionSet.has(id),
        waitReason: sidebarTask?.waitReason || summary?.wait?.reason?.trim() || hydrated?.waitReason?.trim() || "",
        repoLabel: sidebarTask?.repos?.[0]?.label,
        directionId: serverDirId,
        rolePipeline: summary?.role_pipeline ?? cached?.role_pipeline,
      });
    }
  }

  // Append newly quick-created optimistic cards until the authoritative board reload includes them.
  for (const created of optimisticCreated) {
    placeCard(created);
  }

  const orderedNamed = columnOrder
    .map((id) => columnsById.get(id))
    .filter((c): c is DirectionKanbanColumnModel => Boolean(c));

  // Uncategorized is pinned first as the inbound triage column, followed by named directions.
  return [uncategorizedCol, ...orderedNamed].map((col) => {
    const converged = convergeColumnCards(col.cards, nestingMode === "auto" && !col.uncategorized);
    return {
      ...col,
      cards: converged.cards,
      umbrellaParent: converged.umbrellaParent,
      activeTaskCount: converged.activeTaskCount,
    };
  });
}

export interface TaskWorkspaceDirectionKanbanProps {
  manager?: string;
  owner: string;
  canWrite: boolean;
  board: TodoBoardProjection | null;
  openTaskById?: ReadonlyMap<string, WorkspaceSidebarTask>;
  taskById: ReadonlyMap<string, TaskSummary>;
  hydratedTitles: Readonly<Record<string, HydratedTaskMeta>>;
  directionByTask: ReadonlyMap<string, { id: string; label: string }>;
  directionOptions: readonly WorkspaceFilterOption[];
  directionLabelById?: ReadonlyMap<string, string>;
  resolveTitle: (id: string) => string;
  showEmptyDirections?: boolean;
  nestingMode?: DirectionKanbanNestingMode;
  onEmptyCountChange?: (count: number) => void;
  onSelectDirection: (directionId: string) => void;
  onSelectTask: (id: string, manager?: string) => void;
  onRefresh: () => void;
}

export function TaskWorkspaceDirectionKanban({
  manager,
  owner,
  canWrite,
  board,
  openTaskById,
  taskById,
  hydratedTitles,
  directionByTask,
  directionOptions,
  directionLabelById,
  resolveTitle,
  showEmptyDirections = false,
  nestingMode = "auto",
  onEmptyCountChange,
  onSelectDirection,
  onSelectTask,
  onRefresh,
}: TaskWorkspaceDirectionKanbanProps) {
  const uncategorizedLabel = t("task-workspace.uncategorized_direction");

  const [optimisticMoves, setOptimisticMoves] = useState<Record<string, string>>({});
  const rolesOn = useStore((s) => s.assistant?.collaboration_roles === true);
  const [optimisticCreated, setOptimisticCreated] = useState<DirectionKanbanCardModel[]>([]);
  const [draggingId, setDraggingId] = useState<string | null>(null);
  const [dragOverKey, setDragOverKey] = useState<string | null>(null);
  const [drawerTask, setDrawerTask] = useState<{ id: string; manager?: string } | null>(null);
  const [expandedSubtasks, setExpandedSubtasks] = useState<Record<string, boolean>>({});
  const [scrollFade, setScrollFade] = useState<{ left: boolean; right: boolean }>({ left: false, right: false });

  // Per-column inline quick-create state
  const [addingColKey, setAddingColKey] = useState<string | null>(null);
  const [addDraft, setAddDraft] = useState("");
  const [addSubmitting, setAddSubmitting] = useState(false);

  // Accessible "Move to direction" quick menu state (shared by cards and lifted umbrella header bars)
  const moveMenu = useMenu();
  const [moveMenuTarget, setMoveMenuTarget] = useState<{
    id: string;
    title: string;
    manager?: string;
    directionId: string;
    includeViewDetails?: boolean;
  } | null>(null);

  const inFlightMovesRef = useRef<Set<string>>(new Set());
  const draggingIdRef = useRef<string | null>(null);
  const lanesRef = useRef<HTMLDivElement>(null);
  const addInputRef = useRef<HTMLInputElement>(null);
  const addRetry = useRef<TaskCreateRetry>({});
  const drawerPanelRef = useRef<HTMLElement>(null);
  const drawerCloseBtnRef = useRef<HTMLButtonElement>(null);

  // Reconcile optimistic entries once a fresh authoritative board projection arrives.
  useEffect(() => {
    setOptimisticMoves((prev) => {
      const keys = Object.keys(prev);
      if (keys.length === 0) return prev;
      const next: Record<string, string> = {};
      let kept = false;
      for (const id of keys) {
        if (inFlightMovesRef.current.has(id)) {
          next[id] = prev[id]!;
          kept = true;
        }
      }
      return kept ? next : {};
    });
    if (board) {
      const serverOpenIds = new Set<string>();
      for (const group of board.status_groups) {
        for (const entry of group.entries) serverOpenIds.add(entry.todo_id);
      }
      setOptimisticCreated((prev) => {
        if (prev.length === 0) return prev;
        const filtered = prev.filter((item) => !serverOpenIds.has(item.id));
        return filtered.length === prev.length ? prev : filtered;
      });
    }
  }, [board]);

  // Reset transient UI when owner or manager changes.
  useEffect(() => {
    setOptimisticMoves({});
    setOptimisticCreated([]);
    setDrawerTask(null);
    setAddingColKey(null);
    setAddDraft("");
    setExpandedSubtasks({});
    inFlightMovesRef.current.clear();
  }, [owner, manager]);

  // Move focus into the Quick-Peek Drawer when it opens and close on Escape unless an inner control handles it.
  useEffect(() => {
    if (!drawerTask) return;
    drawerPanelRef.current?.focus({ preventScroll: true });
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented) return;
      // Leave Escape to open popover menus or modal confirmation dialogs mounted in portals.
      if (document.querySelector('[data-menu], [role="dialog"][aria-modal="true"]')) return;
      const active = document.activeElement as HTMLElement | null;
      if (
        active &&
        drawerPanelRef.current?.contains(active) &&
        (active.tagName === "INPUT" || active.tagName === "TEXTAREA" || active.isContentEditable)
      ) {
        return;
      }
      e.preventDefault();
      setDrawerTask(null);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [drawerTask]);

  const columns = useMemo(
    () =>
      buildDirectionKanbanColumns({
        board,
        manager,
        openTaskById,
        taskById,
        hydratedTitles,
        directionByTask,
        directionOptions,
        directionLabelById,
        resolveTitle,
        uncategorizedLabel,
        optimisticMoves,
        optimisticCreated,
        nestingMode,
      }),
    [
      board,
      manager,
      openTaskById,
      taskById,
      hydratedTitles,
      directionByTask,
      directionOptions,
      directionLabelById,
      resolveTitle,
      uncategorizedLabel,
      optimisticMoves,
      optimisticCreated,
      nestingMode,
    ],
  );

  const emptyCount = useMemo(
    () => columns.filter((col) => col.cards.length === 0).length,
    [columns],
  );

  const hasAnyActiveCards = useMemo(
    () => columns.some((col) => col.cards.length > 0),
    [columns],
  );

  const visibleColumns = useMemo(
    () => (showEmptyDirections || !hasAnyActiveCards ? columns : columns.filter((col) => col.cards.length > 0)),
    [columns, showEmptyDirections, hasAnyActiveCards],
  );

  useEffect(() => {
    onEmptyCountChange?.(hasAnyActiveCards ? emptyCount : 0);
  }, [emptyCount, hasAnyActiveCards, onEmptyCountChange]);

  // Dynamically measure horizontal scroll overflow for left/right edge fade indicators.
  const updateScrollFade = useCallback(() => {
    const el = lanesRef.current;
    if (!el) return;
    const left = el.scrollLeft > 4;
    const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 4;
    setScrollFade((prev) => (prev.left === left && prev.right === right ? prev : { left, right }));
  }, []);

  useEffect(() => {
    updateScrollFade();
    const el = lanesRef.current;
    if (!el) return;
    const onScroll = () => updateScrollFade();
    el.addEventListener("scroll", onScroll, { passive: true });
    let ro: ResizeObserver | undefined;
    if (typeof ResizeObserver !== "undefined") {
      ro = new ResizeObserver(updateScrollFade);
      ro.observe(el);
    }
    return () => {
      el.removeEventListener("scroll", onScroll);
      ro?.disconnect();
    };
  }, [updateScrollFade, visibleColumns.length]);

  const cardById = useMemo(() => {
    const map = new Map<string, DirectionKanbanCardModel>();
    for (const col of columns) {
      for (const card of col.cards) {
        map.set(card.id, card);
      }
    }
    return map;
  }, [columns]);

  const umbrellaById = useMemo(() => {
    const map = new Map<string, DirectionKanbanUmbrellaModel>();
    for (const col of columns) {
      if (col.umbrellaParent) {
        map.set(col.umbrellaParent.id, col.umbrellaParent);
      }
    }
    return map;
  }, [columns]);

  const directionNameFor = useCallback(
    (dirId: string): string => {
      if (!dirId) return uncategorizedLabel;
      const col = columns.find((c) => c.directionId === dirId);
      return col?.label || directionLabelById?.get(dirId) || dirId;
    },
    [columns, directionLabelById, uncategorizedLabel],
  );

  const moveTaskToDirection = useCallback(
    async (taskId: string, targetDirectionId: string) => {
      if (!canWrite) return;
      const currentCard = cardById.get(taskId);
      const currentUmbrella = umbrellaById.get(taskId);
      const currentDirId =
        currentCard?.directionId ??
        currentUmbrella?.directionId ??
        directionByTask.get(taskId)?.id ??
        "";
      if (currentDirId === targetDirectionId) return;

      const convergedSubtasks = currentCard?.activeSubtasks ?? [];
      const descendantIds = collectSubtreeDescendantIds(board, optimisticCreated, taskId, convergedSubtasks);
      const includeChildren = descendantIds.length > 0;
      const affectedIds = [taskId, ...descendantIds];
      const prevOptimistic: Record<string, string | undefined> = {};
      for (const id of affectedIds) {
        prevOptimistic[id] = optimisticMoves[id];
        inFlightMovesRef.current.add(id);
      }

      setOptimisticMoves((prev) => {
        const next = { ...prev };
        for (const id of affectedIds) next[id] = targetDirectionId;
        return next;
      });

      try {
        const result = await reorganizeWorkspaceTasks(
          {
            ids: [taskId],
            direction_id: targetDirectionId,
            ...(includeChildren ? { include_children: true } : {}),
          },
          { manager, owner },
        );
        for (const id of affectedIds) inFlightMovesRef.current.delete(id);
        if (result.updated.length > 0) {
          setOptimisticMoves((prev) => {
            const next = { ...prev };
            for (const item of result.updated) {
              if (!item.id) continue;
              next[item.id] = item.direction_id ?? targetDirectionId;
            }
            return next;
          });
        }
        toast(
          t("task-workspace.kanban_moved", { direction: directionNameFor(targetDirectionId) }),
          "ok",
        );
        onRefresh();
      } catch (err) {
        for (const id of affectedIds) inFlightMovesRef.current.delete(id);
        setOptimisticMoves((prev) => {
          const next = { ...prev };
          for (const id of affectedIds) {
            if (prevOptimistic[id] !== undefined) next[id] = prevOptimistic[id]!;
            else delete next[id];
          }
          return next;
        });
        toast(t("task-workspace.kanban_move_failed", { error: errorText(err) }), "error");
      }
    },
    [
      canWrite,
      board,
      optimisticCreated,
      cardById,
      umbrellaById,
      directionByTask,
      optimisticMoves,
      manager,
      owner,
      directionNameFor,
      onRefresh,
    ],
  );

  const openInlineAdd = (colKey: string) => {
    setAddingColKey(colKey);
    setAddDraft("");
    requestAnimationFrame(() => addInputRef.current?.focus());
  };

  const closeInlineAdd = () => {
    setAddingColKey(null);
    setAddDraft("");
  };

  const submitInlineCreate = async (col: DirectionKanbanColumnModel) => {
    const title = addDraft.trim();
    if (!title || addSubmitting || !canWrite) return;
    setAddSubmitting(true);
    try {
      const reply = await createTask({ title }, manager, undefined, addRetry.current);
      const createdId = reply.task.id;
      const createdMgr = reply.task.manager || manager;

      let assignFailed = false;
      if (col.directionId) {
        try {
          await reorganizeWorkspaceTasks(
            { ids: [createdId], direction_id: col.directionId },
            { manager: createdMgr, owner },
          );
        } catch (err) {
          assignFailed = true;
          toast(t("task-workspace.kanban_assign_failed", { error: errorText(err) }), "error");
        }
      }

      const assignedDirId = assignFailed ? "" : col.directionId;
      setOptimisticCreated((prev) => [
        ...prev,
        {
          id: createdId,
          title: reply.task.title || title,
          bucket: "todo",
          manager: createdMgr,
          updatedAt: reply.task.updated_at || new Date().toISOString(),
          activeSubtasks: [],
          hasPendingDecision: false,
          waitReason: "",
          directionId: assignedDirId,
        },
      ]);

      setAddDraft("");
      onRefresh();

      if (!assignFailed) {
        toast(t("task-workspace.kanban_quick_created", { title: reply.task.title || title }), "ok", {
          label: t("task-workspace.kanban_view_details"),
          run: () => setDrawerTask({ id: createdId, manager: createdMgr }),
        });
      }
      requestAnimationFrame(() => addInputRef.current?.focus());
    } catch (err) {
      toast(t("task-workspace.kanban_create_failed", { error: errorText(err) }), "error");
    } finally {
      setAddSubmitting(false);
    }
  };

  // Always list ALL directions (including hidden empty ones) in card and umbrella move menus.
  const moveMenuItems: MenuItem[] = useMemo(() => {
    if (!moveMenuTarget) return [];
    const items: MenuItem[] = [];
    if (moveMenuTarget.includeViewDetails) {
      items.push({
        key: "tw-umbrella-view-details",
        label: t("task-workspace.kanban_view_details"),
        icon: "eye",
        onSelect: () => {
          setDrawerTask({ id: moveMenuTarget.id, manager: moveMenuTarget.manager });
        },
      });
    }
    if (canWrite) {
      items.push({
        key: "tw-move-heading",
        label: t("task-workspace.kanban_move_to"),
        heading: true,
        divider: items.length > 0,
        onSelect: () => {},
      });
      for (const col of columns) {
        items.push({
          key: `tw-move-to-${col.key}`,
          label: col.label,
          icon: col.uncategorized ? "inbox" : "target",
          checked: moveMenuTarget.directionId === col.directionId,
          radio: true,
          disabled: moveMenuTarget.directionId === col.directionId,
          onSelect: () => {
            void moveTaskToDirection(moveMenuTarget.id, col.directionId);
          },
        });
      }
    }
    return items;
  }, [moveMenuTarget, canWrite, columns, moveTaskToDirection]);

  const handleCardDragStart = (e: React.DragEvent, taskId: string) => {
    if (!canWrite) return;
    draggingIdRef.current = taskId;
    setDraggingId(taskId);
    e.dataTransfer?.setData(DRAG_MIME, taskId);
    e.dataTransfer?.setData("text/plain", taskId);
    if (e.dataTransfer) e.dataTransfer.effectAllowed = "move";
  };

  const handleCardDragEnd = () => {
    draggingIdRef.current = null;
    setDraggingId(null);
    setDragOverKey(null);
  };

  const handleColumnDragOver = (e: React.DragEvent, colKey: string) => {
    if (!canWrite) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = "move";
    if (dragOverKey !== colKey) setDragOverKey(colKey);
  };

  const handleColumnDragLeave = (e: React.DragEvent, colKey: string) => {
    if (dragOverKey !== colKey) return;
    const related = e.relatedTarget as Node | null;
    if (related && e.currentTarget.contains(related)) return;
    setDragOverKey(null);
  };

  const handleColumnDrop = (e: React.DragEvent, col: DirectionKanbanColumnModel) => {
    if (!canWrite) return;
    e.preventDefault();
    setDragOverKey(null);
    const taskId =
      e.dataTransfer?.getData(DRAG_MIME) ||
      e.dataTransfer?.getData("text/plain") ||
      draggingIdRef.current ||
      "";
    draggingIdRef.current = null;
    setDraggingId(null);
    if (!taskId.trim()) return;
    void moveTaskToDirection(taskId.trim(), col.directionId);
  };

  return (
    <div className="tw-kanban-shell" data-testid="tw-direction-kanban" data-nesting-mode={nestingMode}>
      <div
        className="tw-kanban-lanes-wrap"
        data-testid="tw-kanban-lanes-wrap"
        data-fade-left={scrollFade.left ? "true" : "false"}
        data-fade-right={scrollFade.right ? "true" : "false"}
      >
        <div
          ref={lanesRef}
          className="tw-kanban-lanes"
          role="region"
          aria-label={t("task-workspace.kanban_label")}
        >
          {visibleColumns.map((col) => {
            const isDropTarget = dragOverKey === col.key;
            const isAdding = addingColKey === col.key;
            const addButtonLabel = col.uncategorized
              ? t("task-workspace.kanban_quick_add")
              : t("task-workspace.kanban_add_to_direction");

            return (
              <section
                key={col.key}
                className="tw-kanban-col"
                data-testid="tw-kanban-column"
                data-direction-id={col.directionId}
                data-uncategorized={col.uncategorized ? "true" : "false"}
                data-flattened={col.umbrellaParent ? "true" : "false"}
                data-drop-target={isDropTarget ? "true" : "false"}
                aria-label={col.label}
                onDragOver={(e) => handleColumnDragOver(e, col.key)}
                onDragLeave={(e) => handleColumnDragLeave(e, col.key)}
                onDrop={(e) => handleColumnDrop(e, col)}
              >
                <header className="tw-kanban-col-header">
                  <div className="flex min-w-0 flex-1 items-center gap-1.5">
                    <Icon
                      name={col.uncategorized ? "inbox" : "target"}
                      size={13}
                      stroke={2}
                      className="shrink-0 text-ink-3"
                    />
                    {col.uncategorized ? (
                      <h3 className="truncate text-label font-semibold text-ink">{col.label}</h3>
                    ) : (
                      <button
                        type="button"
                        className="tw-kanban-col-title"
                        title={t("task-workspace.open_direction_workspace", { direction: col.label })}
                        onClick={() => onSelectDirection(col.directionId)}
                      >
                        <span className="truncate">{col.label}</span>
                      </button>
                    )}
                    <CountBadge count={col.activeTaskCount} tone="neutral" data-testid="tw-kanban-col-active-count" />
                  </div>

                  {col.doneCount > 0 && (
                    <span
                      className="inline-flex shrink-0 items-center gap-1 text-submeta text-ink-3 tabular-nums whitespace-nowrap"
                      data-testid="tw-kanban-col-done-count"
                    >
                      <Icon name="check" size={10} stroke={2.3} className="shrink-0 text-green" />
                      <span>{t("task-workspace.direction_done_count", { count: col.doneCount })}</span>
                    </span>
                  )}
                </header>

                {col.umbrellaParent && (() => {
                  const umbrella = col.umbrellaParent;
                  const isUmbrellaSelected = drawerTask?.id === umbrella.id;
                  const isUmbrellaDragging = draggingId === umbrella.id;
                  const isUmbrellaMenuOpen = Boolean(moveMenu.anchor && moveMenuTarget?.id === umbrella.id);
                  const progressText = t("task-workspace.child_progress", {
                    done: umbrella.childProgress.done,
                    total: umbrella.childProgress.total,
                  });
                  return (
                    <div className="tw-kanban-umbrella-wrap">
                      <div
                        className="tw-kanban-umbrella-bar"
                        draggable={canWrite}
                        onDragStart={(e) => handleCardDragStart(e, umbrella.id)}
                        onDragEnd={handleCardDragEnd}
                        data-testid="tw-kanban-umbrella-bar"
                        data-task-id={umbrella.id}
                        data-direction-id={col.directionId}
                        data-selected={isUmbrellaSelected ? "true" : "false"}
                        data-dragging={isUmbrellaDragging ? "true" : "false"}
                        onClick={(e) => {
                          if ((e.target as HTMLElement).closest("button[data-tw-card-action]")) return;
                          setDrawerTask({ id: umbrella.id, manager: umbrella.manager });
                        }}
                      >
                        <button
                          type="button"
                          className="tw-kanban-umbrella-hit"
                          data-testid="tw-kanban-umbrella-hit"
                          title={`${umbrella.title} (${progressText})`}
                          aria-label={t("task-workspace.kanban_umbrella_open_label", {
                            title: umbrella.title,
                            done: umbrella.childProgress.done,
                            total: umbrella.childProgress.total,
                          })}
                          onClick={(e) => {
                            e.stopPropagation();
                            setDrawerTask({ id: umbrella.id, manager: umbrella.manager });
                          }}
                        />
                        <div className="tw-kanban-umbrella-content">
                          <Icon
                            name="layers"
                            size={12}
                            stroke={1.9}
                            className="tw-kanban-umbrella-icon shrink-0"
                          />
                          <span
                            className="tw-kanban-umbrella-title min-w-0 flex-1 truncate"
                            title={umbrella.title}
                          >
                            {umbrella.title}
                          </span>
                          <span
                            className="tw-kanban-umbrella-progress shrink-0 tabular-nums"
                            data-testid="tw-kanban-umbrella-progress"
                          >
                            {progressText}
                          </span>
                          <button
                            type="button"
                            draggable={false}
                            data-tw-card-action="true"
                            data-testid={`tw-kanban-umbrella-menu-btn-${umbrella.id}`}
                            aria-label={
                              canWrite
                                ? t("task-workspace.kanban_move_to_label", { title: umbrella.title })
                                : t("task-workspace.kanban_view_details")
                            }
                            title={
                              canWrite
                                ? t("task-workspace.kanban_move_to")
                                : t("task-workspace.kanban_view_details")
                            }
                            aria-haspopup="menu"
                            aria-expanded={isUmbrellaMenuOpen}
                            onDragStart={(e) => {
                              e.preventDefault();
                              e.stopPropagation();
                            }}
                            onClick={(e) => {
                              e.stopPropagation();
                              setMoveMenuTarget({
                                id: umbrella.id,
                                title: umbrella.title,
                                manager: umbrella.manager,
                                directionId: umbrella.directionId,
                                includeViewDetails: true,
                              });
                              moveMenu.open(e);
                            }}
                            className="tw-kanban-umbrella-menu-btn touch-hit"
                          >
                            <Icon name="more" size={12} />
                          </button>
                        </div>
                      </div>
                    </div>
                  );
                })()}

                <div className="tw-kanban-col-body" role="list">
                  {col.cards.length === 0 ? (
                    <div className="tw-kanban-empty" data-testid="tw-kanban-col-empty">
                      {t("task-workspace.kanban_column_empty")}
                    </div>
                  ) : (
                    col.cards.map((card) => {
                      const phaseName = bucketLabel(card.bucket);
                      const isSelectedInDrawer = drawerTask?.id === card.id;
                      const isDragging = draggingId === card.id;
                      const isSubtasksExpanded = Boolean(expandedSubtasks[card.id]);
                      const shownSubtasks = isSubtasksExpanded
                        ? card.activeSubtasks
                        : card.activeSubtasks.slice(0, MAX_INLINE_SUBTASKS);
                      const hiddenSubtaskCount = Math.max(0, card.activeSubtasks.length - shownSubtasks.length);
                      const hideUmbrellaParentChip = Boolean(
                        col.umbrellaParent && card.partOf === col.umbrellaParent.id,
                      );

                      return (
                        <div
                          key={card.id}
                          role="listitem"
                          draggable={canWrite}
                          onDragStart={(e) => handleCardDragStart(e, card.id)}
                          onDragEnd={handleCardDragEnd}
                          data-testid="tw-kanban-card"
                          data-task-id={card.id}
                          data-direction-id={card.directionId}
                          data-selected={isSelectedInDrawer ? "true" : "false"}
                          data-dragging={isDragging ? "true" : "false"}
                          className="tw-kanban-card"
                          onClick={(e) => {
                            if ((e.target as HTMLElement).closest("button[data-tw-card-action]")) return;
                            setDrawerTask({ id: card.id, manager: card.manager });
                          }}
                        >
                          <button
                            type="button"
                            className="tw-kanban-card-hit"
                            aria-label={card.title}
                            onClick={() => setDrawerTask({ id: card.id, manager: card.manager })}
                          />

                          <div className="tw-kanban-card-content">
                            <div className="flex min-w-0 items-start gap-1.5">
                              <span className="mt-1 flex shrink-0" title={phaseName}>
                                <TaskStatusIndicator bucket={card.bucket} />
                              </span>
                              <span
                                className="tw-kanban-card-title min-w-0 flex-1 text-meta font-medium text-ink"
                                title={card.title}
                              >
                                {card.title}
                              </span>
                              {canWrite && (
                                <button
                                  type="button"
                                  data-tw-card-action="true"
                                  data-testid={`tw-kanban-move-btn-${card.id}`}
                                  aria-label={t("task-workspace.kanban_move_to_label", { title: card.title })}
                                  title={t("task-workspace.kanban_move_to")}
                                  aria-haspopup="menu"
                                  aria-expanded={Boolean(moveMenu.anchor && moveMenuTarget?.id === card.id)}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    setMoveMenuTarget({
                                      id: card.id,
                                      title: card.title,
                                      manager: card.manager,
                                      directionId: card.directionId,
                                    });
                                    moveMenu.open(e);
                                  }}
                                  className="tw-kanban-move-btn touch-hit"
                                >
                                  <Icon name="more" size={13} />
                                </button>
                              )}
                            </div>

                            {card.waitReason && (
                              <p
                                className="tw-kanban-wait-reason"
                                title={card.waitReason}
                                data-testid="tw-kanban-wait-reason"
                              >
                                {card.waitReason}
                              </p>
                            )}

                            {rolesOn && card.rolePipeline && (
                              <div className="mt-1 pl-3.5" onClick={(e) => e.stopPropagation()}>
                                <Suspense fallback={null}>
                                  <RolePipelineMiniRail todo={{ id: card.id, manager: card.manager, role_pipeline: card.rolePipeline }} />
                                </Suspense>
                              </div>
                            )}

                            <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 pl-3.5 text-submeta text-ink-3">
                              <span className="whitespace-nowrap">
                                {phaseName}
                              </span>

                              {card.childProgress && (
                                <span
                                  className="tw-kanban-subtask-pill tabular-nums"
                                  data-testid="tw-kanban-child-progress"
                                >
                                  {t("task-workspace.child_progress", {
                                    done: card.childProgress.done,
                                    total: card.childProgress.total,
                                  })}
                                </span>
                              )}

                              {card.hasPendingDecision && (
                                <span className="font-medium text-attention whitespace-nowrap">
                                  {t("task-workspace.pending_decision")}
                                </span>
                              )}

                              {!card.hasPendingDecision && card.parentTitle && !hideUmbrellaParentChip && (
                                <span
                                  className="inline-flex min-w-0 max-w-32 items-center gap-1 truncate text-ink-3"
                                  data-testid="tw-kanban-parent-chip"
                                >
                                  <Icon name="layers" size={10} className="shrink-0" />
                                  <span className="truncate">{card.parentTitle}</span>
                                </span>
                              )}

                              {card.repoLabel && (
                                <span className="inline-flex min-w-0 max-w-28 items-center gap-1 truncate text-ink-3">
                                  <Icon name="git" size={10} className="shrink-0" />
                                  <span className="truncate">{card.repoLabel}</span>
                                </span>
                              )}

                              {card.updatedAt && <When at={card.updatedAt} className="ml-auto shrink-0 whitespace-nowrap" />}
                            </div>

                            {card.activeSubtasks.length > 0 && (
                              <div className="tw-kanban-subtasks" data-testid="tw-kanban-subtasks">
                                {shownSubtasks.map((sub) => {
                                  const subSelected = drawerTask?.id === sub.id;
                                  return (
                                    <button
                                      key={sub.id}
                                      type="button"
                                      draggable={false}
                                      data-tw-card-action="true"
                                      data-testid="tw-kanban-subtask-row"
                                      data-task-id={sub.id}
                                      data-selected={subSelected ? "true" : "false"}
                                      onDragStart={(e) => {
                                        e.preventDefault();
                                        e.stopPropagation();
                                      }}
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        setDrawerTask({ id: sub.id, manager: sub.manager });
                                      }}
                                      className="tw-kanban-subtask-row"
                                    >
                                      <TaskStatusIndicator bucket={sub.bucket} />
                                      <span className="min-w-0 flex-1 truncate" title={sub.title}>
                                        {sub.title}
                                      </span>
                                    </button>
                                  );
                                })}

                                {(hiddenSubtaskCount > 0 || isSubtasksExpanded) && (
                                  // the card's click opens its drawer unless it came from a card action; a drag from
                                  // here is not the card's
                                  <span
                                    draggable={false}
                                    onDragStart={(e) => {
                                      e.preventDefault();
                                      e.stopPropagation();
                                    }}
                                    className="self-start"
                                  >
                                    <DisclosureButton
                                      kind="all"
                                      count={card.activeSubtasks.length}
                                      open={isSubtasksExpanded}
                                      testId="tw-kanban-subtask-more"
                                      data-tw-card-action="true"
                                      onToggle={() =>
                                        setExpandedSubtasks((prev) => ({
                                          ...prev,
                                          [card.id]: !isSubtasksExpanded,
                                        }))
                                      }
                                    />
                                  </span>
                                )}
                              </div>
                            )}
                          </div>
                        </div>
                      );
                    })
                  )}
                </div>

                {canWrite && (
                  <div className="tw-kanban-col-footer">
                    {isAdding ? (
                      <div
                        className="tw-kanban-quick-add"
                        data-testid={`tw-kanban-quick-add-${col.key}`}
                      >
                        <input
                          ref={addInputRef}
                          type="text"
                          value={addDraft}
                          disabled={addSubmitting}
                          data-testid={`tw-kanban-quick-input-${col.key}`}
                          aria-label={addButtonLabel}
                          placeholder={t("task-workspace.kanban_add_placeholder")}
                          onChange={(e) => setAddDraft(e.target.value)}
                          onKeyDown={(e) => {
                            if (composing(e.nativeEvent)) return;
                            if (e.key === "Enter") {
                              e.preventDefault();
                              void submitInlineCreate(col);
                            } else if (e.key === "Escape") {
                              e.preventDefault();
                              e.stopPropagation();
                              closeInlineAdd();
                            }
                          }}
                          className="tw-kanban-quick-input"
                        />
                        <div className="flex shrink-0 items-center gap-1">
                          {addSubmitting ? (
                            <Spinner size={12} />
                          ) : (
                            <>
                              <IconButton
                                icon="enter"
                                size={24}
                                iconSize={12}
                                label={addButtonLabel}
                                disabled={!addDraft.trim()}
                                onClick={() => void submitInlineCreate(col)}
                              />
                              <IconButton
                                icon="x"
                                size={24}
                                iconSize={12}
                                label={t("task-workspace.cancel")}
                                onClick={closeInlineAdd}
                              />
                            </>
                          )}
                        </div>
                      </div>
                    ) : (
                      <button
                        type="button"
                        data-testid={`tw-kanban-add-btn-${col.key}`}
                        onClick={() => openInlineAdd(col.key)}
                        className="tw-kanban-add-trigger"
                      >
                        <Icon name="plus" size={13} stroke={2.1} className="shrink-0" />
                        <span>{addButtonLabel}</span>
                      </button>
                    )}
                  </div>
                )}
              </section>
            );
          })}
        </div>
      </div>

      {moveMenu.anchor && moveMenuTarget && (
        <Menu
          anchor={moveMenu.anchor}
          onClose={() => {
            moveMenu.close();
            setMoveMenuTarget(null);
          }}
          align="right"
          width={216}
          items={moveMenuItems}
        />
      )}

      {/* Smooth right-side Quick-Peek Drawer preserving behind-board scroll position */}
      {drawerTask && (
        <div
          className="tw-drawer-overlay"
          data-testid="tw-kanban-drawer-overlay"
          onMouseDown={(e) => {
            if (e.target === e.currentTarget) setDrawerTask(null);
          }}
        >
          <aside
            ref={drawerPanelRef}
            tabIndex={-1}
            className="tw-drawer-panel outline-none"
            role="dialog"
            aria-label={t("task-workspace.drawer_label")}
            data-testid="tw-kanban-drawer"
            data-task-id={drawerTask.id}
          >
            <div className="tw-drawer-bar">
              <span className="truncate text-submeta font-medium text-ink-3">
                {t("task-workspace.drawer_label")}
              </span>
              <div className="flex shrink-0 items-center gap-1.5">
                <Button
                  tone="quiet"
                  size="sm"
                  icon="expand"
                  testId="tw-kanban-drawer-expand"
                  onClick={() => {
                    const target = drawerTask;
                    setDrawerTask(null);
                    onSelectTask(target.id, target.manager);
                  }}
                >
                  {t("task-workspace.drawer_expand")}
                </Button>
                <Button
                  ref={drawerCloseBtnRef}
                  tone="quiet"
                  size="sm"
                  icon="x"
                  testId="tw-kanban-drawer-close"
                  title={`${t("task-workspace.drawer_close")} (Esc)`}
                  onClick={() => setDrawerTask(null)}
                >
                  {t("task-workspace.drawer_close")}
                </Button>
              </div>
            </div>
            <div className="tw-drawer-body">
              <TaskDetailView
                taskId={drawerTask.id}
                manager={drawerTask.manager}
                canWrite={canWrite}
                onMutated={onRefresh}
                onOpenTask={(nextId, nextMgr) => setDrawerTask({ id: nextId, manager: nextMgr || manager })}
                onDeleted={() => {
                  setDrawerTask(null);
                  onRefresh();
                }}
              />
            </div>
          </aside>
        </div>
      )}
    </div>
  );
}
