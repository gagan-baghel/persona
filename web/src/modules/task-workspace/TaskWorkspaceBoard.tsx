// Dual-pane Task Workspace (`tasks.page` slot, #19908 P4-6/P4-14b/P4-14c).
// Left rail: todos_v2-style calm Direction tree with in-place indented active parent/child
// expansion (`include_open_children=true`), minimal search + filter popover + grouping switch,
// lightweight "All workspace" entry row (zero alert noise unless decisions or conflicts > 0),
// and unified bottom Completed / Cancelled folds.
// Right pane: dual-mode canvas — Global or Direction Workspace Canvas (5 governance tabs
// automatically scoped to the active direction) or Specific Task Mode (Core TaskDetailView).
import { useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties } from "react";
import type { TasksPageSlotProps } from "../../core/module-host";
import { getCachedTaskDetail, taskCompositeKey, taskIdleCue, type TaskSummary } from "../../features/tasks";
import { t } from "../../i18n";
import { credentialOwner, errorText, subscribeCredentialOwner } from "../../lib/api";
import { sameManager } from "../../lib/manager-choice";
import { useStore } from "../../lib/store";
import { useUILab } from "../../lib/ui-lab-preferences";
import { navigate } from "../../lib/router";
import { parseTodoBoardSectionKey, type TodoBoardProjection } from "../../lib/todo-board-wire";
import { Button, cx, IconButton, Menu, PageLoading, useMenu } from "../../ui/atoms";
import { CheckMark } from "../../ui/CheckMark";
import { CountBadge } from "../../ui/CountBadge";
import { DisclosureButton, DisclosureChevron, DisclosurePanel } from "../../ui/Disclosure";
import { Empty } from "../../ui/Empty";
import { ErrorDetailsText, ErrorNotice } from "../../ui/ErrorNotice";
import { ListError, ListLoading } from "../../ui/ListError";
import { DisclosureBody, DisclosureHeader } from "../../ui/DisclosureSection";
import RolePipelineMiniRail from "../../views/assistant/RolePipelineMiniRail";
import { Icon } from "../../ui/icons";
import type { MenuItem } from "../../ui/menu-model";
import { SearchField } from "../../ui/SearchField";
import { StatusMark } from "../../ui/StatusMark";
import { scrollBehavior } from "../../ui/stream/motion";
import { TreePaneSplitter } from "../../ui/TreePaneSplitter";
import { When } from "../../ui/When";
import {
  buildDirectionOptions,
  buildRepositoryOptions,
  collectDirectionScopedTaskIds,
  DEFAULT_STALE_HOURS,
  fetchWorkspaceBoard,
  fetchWorkspaceDirections,
  fetchWorkspaceRepositories,
  fetchWorkspaceWriteConflicts,
  filterWriteConflictsByTasks,
  getCachedWorkspaceSnapshot,
  isWorkspaceManagerOfflineError,
  isWorkspaceModuleUnavailableError,
  parseStaleHours,
  scopeBoardToDirection,
  type WorkspaceDirectionItem,
  type WorkspaceHistoryItem,
  type WorkspaceRepositoryItem,
  type WorkspaceWriteConflict,
} from "./api";
import { settingsFieldClass } from "../../views/settings/SettingsParts";
import { useTasksRailCollapsed, useTasksSplitWidth } from "../../views/tasks/tasks-split-layout";
import { taskRowHover } from "../../views/tasks/TaskRowHover";
import { TasksViewSwitcher } from "../../views/tasks/TasksViewSwitcher";
import { TaskStatusIndicator } from "./TaskStatusMark";
import { TaskWorkspaceCanvas, type WorkspaceCanvasTab } from "./TaskWorkspaceCanvas";
import type { WorkspaceTaskOption } from "./TaskWorkspaceGovernance";
import { useTaskTitleHydration } from "./useTaskTitleHydration";
import { useWorkspaceHistoryFeed, type WorkspaceHistoryFeed } from "./useWorkspaceHistory";
import {
  usePublishWorkspaceScope,
  WorkspaceScopeContext,
  type WorkspaceScopeContextValue,
} from "./WorkspaceScopeContext";
import {
  buildDirectionSections,
  buildDoneDirectionBuckets,
  buildOpenStatusSections,
  buildProjectSections,
  CLOSED_BUCKETS,
  focusDirectionSections,
  type WorkspaceDirectionSectionModel,
  matchesTaskSearch,
  UNCATEGORIZED_DIRECTION_KEY,
  type WorkspaceGrouping,
  type WorkspaceSidebarTask,
  type WorkspaceTreeNode,
} from "./workspace-tree";

const MAX_COLD_HYDRATE = 12;
const HISTORY_SEARCH_DEBOUNCE_MS = 200;
const GROUPING_STORAGE_KEY = "persona.task-workspace.grouping";

function sidebarTaskToHistoryItem(
  task: WorkspaceSidebarTask,
  phase: "done" | "cancelled",
): WorkspaceHistoryItem {
  return {
    id: task.id,
    title: task.title,
    phase,
    updated_at: task.updatedAt ?? "",
    direction_id: task.direction?.id ?? "",
    direction_label: task.direction?.label ?? "",
    part_of: task.entry.part_of ?? "",
    parent_title: task.entry.parent_title ?? "",
  };
}

function readGroupingPref(): WorkspaceGrouping {
  try {
    const raw = localStorage.getItem(GROUPING_STORAGE_KEY);
    if (raw === "status" || raw === "project" || raw === "direction") return raw;
  } catch {
    // ignore storage failures in private browsing
  }
  return "direction";
}

function writeGroupingPref(next: WorkspaceGrouping): void {
  try {
    if (next === "direction") localStorage.removeItem(GROUPING_STORAGE_KEY);
    else localStorage.setItem(GROUPING_STORAGE_KEY, next);
  } catch {
    // ignore storage failures in private browsing
  }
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

function groupingLabel(g: WorkspaceGrouping): string {
  switch (g) {
    case "status":
      return t("task-workspace.grouping_status");
    case "project":
      return t("task-workspace.grouping_project");
    default:
      return t("task-workspace.grouping_direction");
  }
}

function groupingIcon(g: WorkspaceGrouping): "target" | "list" | "folder" {
  switch (g) {
    case "status":
      return "list";
    case "project":
      return "folder";
    default:
      return "target";
  }
}

export function TaskWorkspaceBoard({
  selectedId,
  manager,
  detailManager,
  tasks,
  canWrite,
  narrow,
  refreshTick,
  onSelectTask,
  onSwitchToBasic,
  onRefresh,
  onNewTask,
  onToggleSidebar,
  composerSlot,
  detailPane,
}: TasksPageSlotProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const focused = useUILab("focused_directions", manager);
  const leaders = useStore(({ assistant }) =>
    focused && sameManager(assistant?.manager, manager) ? assistant?.leaders : undefined,
  );
  const currentScope = `${owner}\u0000${manager?.trim() || ""}`;
  const initialSnap = getCachedWorkspaceSnapshot(owner, manager);

  const [boardState, setBoardState] = useState<{ scope: string; data: TodoBoardProjection | null }>(() => ({
    scope: currentScope,
    data: initialSnap?.board ?? null,
  }));
  const [directions, setDirections] = useState<WorkspaceDirectionItem[]>(() => initialSnap?.directions ?? []);
  const [repositories, setRepositories] = useState<WorkspaceRepositoryItem[]>(() => initialSnap?.repositories ?? []);
  const [loading, setLoading] = useState(!initialSnap?.board);
  const [boardError, setBoardError] = useState<unknown>(null);
  const [localRefresh, setLocalRefresh] = useState(0);

  // Left-rail navigation, grouping & lightweight filters
  const [grouping, setGrouping] = useState<WorkspaceGrouping>(readGroupingPref);
  const [searchQuery, setSearchQuery] = useState("");
  const [debouncedHistoryQuery, setDebouncedHistoryQuery] = useState("");
  const [activeDirectionId, setActiveDirectionId] = useState("");
  const [repositoryFilters, setRepositoryFilters] = useState<string[]>([]);
  const [repoSearchQuery, setRepoSearchQuery] = useState("");
  const [staleOnly, setStaleOnly] = useState(false);
  const [staleHoursDraft, setStaleHoursDraft] = useState(() => String(DEFAULT_STALE_HOURS));
  const [staleHours, setStaleHours] = useState<number>(DEFAULT_STALE_HOURS);
  const [staleHoursInvalid, setStaleHoursInvalid] = useState(false);
  const [filterOpen, setFilterOpen] = useState(false);

  // Tree fold states (active directions/parents default expanded; bottom history folds default collapsed)
  const [foldedDirections, setFoldedDirections] = useState<Record<string, boolean>>({});
  const [foldedProjects, setFoldedProjects] = useState<Record<string, boolean>>({});
  const [foldedStatuses, setFoldedStatuses] = useState<Record<string, boolean>>({});
  const rolesOn = useStore((s) => s.assistant?.collaboration_roles === true);
  const [collapsedParents, setCollapsedParents] = useState<Record<string, boolean>>({});
  const [revealedSelectionKey, setRevealedSelectionKey] = useState<string | null>(null);
  const [pastDirectionsOpen, setPastDirectionsOpen] = useState(false);
  const [doneOpen, setDoneOpen] = useState(false);
  const [cancelledOpen, setCancelledOpen] = useState(false);
  const [doneDirectionFilter, setDoneDirectionFilter] = useState<string | null>(null);

  // Right-pane workspace canvas tab & narrow-viewport canvas drawer flag
  const [canvasTab, setCanvasTab] = useState<WorkspaceCanvasTab>("overview");
  const [narrowCanvasOpen, setNarrowCanvasOpen] = useState(false);
  const rail = useTasksRailCollapsed({ narrow });
  const [writeConflicts, setWriteConflicts] = useState<WorkspaceWriteConflict[]>([]);
  const [conflictsLoading, setConflictsLoading] = useState(false);
  const [conflictsError, setConflictsError] = useState<unknown>(null);
  const [conflictsReload, setConflictsReload] = useState(0);
  const [liveDecisionCount, setLiveDecisionCount] = useState<number | null>(null);
  const [liveMergeTrainCount, setLiveMergeTrainCount] = useState<number | null>(null);

  const filterWrapRef = useRef<HTMLDivElement>(null);
  const filterPopoverRef = useRef<HTMLDivElement>(null);
  const [errorOriginalOpen, setErrorOriginalOpen] = useState(false);
  const doneFoldRef = useRef<HTMLDivElement>(null);
  const splitContainerRef = useRef<HTMLElement | null>(null);
  const splitPaneId = useId();
  const groupingMenu = useMenu();
  const doneDirectionMenu = useMenu();

  const normalizedQuery = searchQuery.trim().toLowerCase();
  const activeServerFilterCount = repositoryFilters.length + (staleOnly ? 1 : 0);
  const hasServerFilters = activeServerFilterCount > 0;
  const hasAnyFilters = Boolean(normalizedQuery || hasServerFilters);
  const scopeMatches = boardState.scope === currentScope;
  const board = scopeMatches ? boardState.data : (initialSnap?.board ?? null);
  const isColdLoading = (loading || !scopeMatches) && !board;

  // Reset scope-specific filter selections when owner or target manager changes.
  useEffect(() => {
    const snap = getCachedWorkspaceSnapshot(owner, manager);
    setBoardState({ scope: currentScope, data: snap?.board ?? null });
    setDirections(snap?.directions ?? []);
    setRepositories(snap?.repositories ?? []);
    setBoardError(null);
    setLoading(!snap?.board);
    setSearchQuery("");
    setDebouncedHistoryQuery("");
    setActiveDirectionId("");
    setRepositoryFilters((prev) => (prev.length ? [] : prev));
    setRepoSearchQuery("");
    setStaleOnly(false);
    setFilterOpen(false);
    setPastDirectionsOpen(false);
    setDoneOpen(false);
    setCancelledOpen(false);
    setDoneDirectionFilter(null);
    doneDirectionMenu.close();
    setCanvasTab("overview");
    setNarrowCanvasOpen(false);
    setWriteConflicts([]);
    setConflictsError(null);
    setLiveDecisionCount(null);
    setLiveMergeTrainCount(null);
  }, [owner, manager, currentScope]);

  // Clear live tab counters whenever scope or server filters change so board counts reflect the active slice immediately.
  useEffect(() => {
    setLiveDecisionCount(null);
    setLiveMergeTrainCount(null);
  }, [activeDirectionId, repositoryFilters, staleOnly]);

  // Reset inline repository search whenever the filter popover closes.
  useEffect(() => {
    if (!filterOpen) setRepoSearchQuery("");
  }, [filterOpen]);

  // Debounce top search input before querying `/modules/task-workspace/history` (instant reset when cleared).
  useEffect(() => {
    const trimmed = searchQuery.trim();
    if (!trimmed) {
      setDebouncedHistoryQuery("");
      return;
    }
    const timer = window.setTimeout(() => {
      setDebouncedHistoryQuery(trimmed);
    }, HISTORY_SEARCH_DEBOUNCE_MS);
    return () => window.clearTimeout(timer);
  }, [searchQuery]);

  // Close narrow workspace canvas whenever a specific task is opened.
  useEffect(() => {
    if (selectedId) {
      setNarrowCanvasOpen(false);
    }
  }, [selectedId]);

  // Dismiss filter popover on outside click or Escape.
  useEffect(() => {
    if (!filterOpen) return;
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (filterWrapRef.current?.contains(target) || filterPopoverRef.current?.contains(target)) return;
      setFilterOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setFilterOpen(false);
      }
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [filterOpen]);

  // Fetch active write-scope conflicts so workspace badges reflect live conflicts without opening a drawer.
  useEffect(() => {
    const ac = new AbortController();
    setConflictsLoading(true);
    setConflictsError(null);
    fetchWorkspaceWriteConflicts({ manager, signal: ac.signal, owner })
      .then((res) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        setWriteConflicts(res.conflicts);
        setConflictsLoading(false);
      })
      .catch((err) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        if (isWorkspaceModuleUnavailableError(err)) {
          setWriteConflicts([]);
          setConflictsLoading(false);
          return;
        }
        setConflictsError(err);
        setConflictsLoading(false);
      });
    return () => ac.abort();
  }, [owner, manager, refreshTick, localRefresh, conflictsReload]);

  // Fetch directions & repositories catalogs (non-fatal if absent).
  useEffect(() => {
    const ac = new AbortController();
    fetchWorkspaceDirections({ manager, signal: ac.signal, owner })
      .then((list) => {
        if (!ac.signal.aborted && credentialOwner() === owner) setDirections(list);
      })
      .catch(() => {
        // Board projection groups remain available as fallback options.
      });
    fetchWorkspaceRepositories({ manager, signal: ac.signal, owner })
      .then((list) => {
        if (!ac.signal.aborted && credentialOwner() === owner) setRepositories(list);
      })
      .catch(() => {
        // Board project_groups repositories remain available as fallback options.
      });
    return () => ac.abort();
  }, [owner, manager, refreshTick, localRefresh]);

  // Fetch the board projection with `include_open_children=true` so the left tree expands open
  // parent/child tasks in place via `part_of` while keeping completed descendants folded.
  useEffect(() => {
    const ac = new AbortController();
    const snap = getCachedWorkspaceSnapshot(owner, manager);
    setBoardError(null);
    setLoading((prev) => prev || (!snap?.board && !hasServerFilters) || !board);

    fetchWorkspaceBoard({
      manager,
      repositories: repositoryFilters.length > 0 ? repositoryFilters : undefined,
      includeOpenChildren: true,
      stale: staleOnly,
      staleHours: staleOnly ? staleHours : undefined,
      signal: ac.signal,
      owner,
    })
      .then((next) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        setBoardState({ scope: currentScope, data: next });
        setBoardError(null);
        setLoading(false);
      })
      .catch((err) => {
        if (ac.signal.aborted || credentialOwner() !== owner) return;
        setBoardError(err);
        setLoading(false);
      });

    return () => ac.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [owner, manager, currentScope, repositoryFilters, staleOnly, staleHours, refreshTick, localRefresh]);

  const taskById = useMemo(() => {
    const map = new Map<string, TaskSummary>();
    for (const item of tasks) {
      if (!map.has(item.id)) map.set(item.id, item);
    }
    return map;
  }, [tasks]);

  const directionLabelById = useMemo(() => {
    const map = new Map<string, string>();
    for (const d of directions) {
      if (d.id) map.set(d.id, d.name?.trim() || d.title?.trim() || d.id);
    }
    for (const dg of board?.direction_groups ?? []) {
      const id = dg.direction_id?.trim();
      if (id && dg.label?.trim()) map.set(id, dg.label.trim());
    }
    return map;
  }, [directions, board]);

  const directionByTask = useMemo(() => {
    const map = new Map<string, { id: string; label: string }>();
    for (const dg of board?.direction_groups ?? []) {
      const id = dg.direction_id?.trim();
      if (!id) continue;
      const label = dg.label?.trim() || directionLabelById.get(id) || id;
      for (const tid of dg.todo_ids) {
        if (!map.has(tid)) map.set(tid, { id, label });
      }
    }
    return map;
  }, [board, directionLabelById]);

  const historyRefreshKey = refreshTick + localRefresh;

  const doneFeed = useWorkspaceHistoryFeed({
    enabled: doneOpen,
    status: "done",
    direction: doneDirectionFilter ?? undefined,
    repositories: repositoryFilters,
    q: debouncedHistoryQuery,
    manager,
    owner,
    refreshKey: historyRefreshKey,
  });

  const cancelledFeed = useWorkspaceHistoryFeed({
    enabled: cancelledOpen,
    status: "cancelled",
    repositories: repositoryFilters,
    q: debouncedHistoryQuery,
    manager,
    owner,
    refreshKey: historyRefreshKey,
  });

  const visibleHydrateIds = useMemo(() => {
    if (!board) return [];
    const ids: string[] = [];
    for (const group of board.status_groups) {
      if (CLOSED_BUCKETS.has(group.key)) {
        // New hubs return full titles/metadata via `/modules/task-workspace/history` (zero N+1 detail fetches).
        // Only hydrate visible closed entries when an older hub returns 404 and the fold is expanded.
        if (group.key === "done" && doneOpen && doneFeed.fallback404) {
          for (const entry of group.entries) {
            if (doneDirectionFilter) {
              const entryDirId = directionByTask.get(entry.todo_id)?.id?.trim() || UNCATEGORIZED_DIRECTION_KEY;
              if (entryDirId !== doneDirectionFilter) continue;
            }
            ids.push(entry.todo_id);
          }
        } else if (group.key === "cancelled" && cancelledOpen && cancelledFeed.fallback404) {
          for (const entry of group.entries) {
            ids.push(entry.todo_id);
          }
        }
        continue;
      }
      for (const entry of group.entries) {
        ids.push(entry.todo_id);
      }
    }
    return ids;
  }, [
    board,
    doneOpen,
    doneFeed.fallback404,
    doneDirectionFilter,
    cancelledOpen,
    cancelledFeed.fallback404,
    directionByTask,
  ]);

  const { hydratedById: hydratedTitles, resolveTaskTitle } = useTaskTitleHydration({
    taskIds: visibleHydrateIds,
    manager,
    owner,
    knownTasks: taskById,
    maxBatch: MAX_COLD_HYDRATE,
  });

  const reposByTask = useMemo(() => {
    const map = new Map<string, { id: string; label: string }[]>();
    for (const pg of board?.project_groups ?? []) {
      const repos = (pg.repositories ?? []).filter((r) => r.repo_id?.trim());
      if (!repos.length) continue;
      for (const tid of pg.todo_ids) {
        const list = map.get(tid) ?? [];
        for (const r of repos) {
          if (!list.some((existing) => existing.id === r.repo_id)) {
            list.push({ id: r.repo_id, label: r.label?.trim() || r.repo_id });
          }
        }
        map.set(tid, list);
      }
    }
    return map;
  }, [board]);

  const pendingDecisionByTask = useMemo(() => {
    const map = new Map<string, string>();
    for (const item of board?.pending_decisions ?? []) {
      if (item.todo_id && !map.has(item.todo_id)) {
        map.set(item.todo_id, item.ask?.verdict?.trim() || "");
      }
    }
    return map;
  }, [board]);

  const unfilteredSnap = getCachedWorkspaceSnapshot(owner, manager);
  const directionOptions = useMemo(
    () => buildDirectionOptions(unfilteredSnap?.board ?? board, directions),
    [unfilteredSnap?.board, board, directions],
  );
  const repositoryOptions = useMemo(
    () => buildRepositoryOptions(unfilteredSnap?.board ?? board, repositories),
    [unfilteredSnap?.board, board, repositories],
  );

  // Build resolved sidebar task records for open, done, and cancelled entries.
  const { openTaskById, doneTasks, cancelledTasks } = useMemo(() => {
    const openMap = new Map<string, WorkspaceSidebarTask>();
    const doneList: WorkspaceSidebarTask[] = [];
    const cancelledList: WorkspaceSidebarTask[] = [];
    const untitled = t("task-workspace.untitled_task");

    for (const group of board?.status_groups ?? []) {
      const closed = CLOSED_BUCKETS.has(group.key);
      for (const entry of group.entries) {
        const id = entry.todo_id;
        const summary = taskById.get(id);
        const cachedDetail = getCachedTaskDetail(manager, id)?.detail.task;
        const hydrated = hydratedTitles[id];
        const task: WorkspaceSidebarTask = {
          id,
          bucket: group.key,
          isClosed: closed,
          entry,
          title: summary?.title || cachedDetail?.title || hydrated?.title || untitled,
          manager: summary?.manager || cachedDetail?.manager || hydrated?.manager || manager,
          updatedAt: summary?.updated_at || cachedDetail?.updated_at || hydrated?.updated_at,
          waitReason: summary?.wait?.reason?.trim() || hydrated?.waitReason?.trim() || "",
          idleCue: closed ? undefined : taskIdleCue(summary),
          hasPendingDecision: pendingDecisionByTask.has(id),
          direction: directionByTask.get(id),
          repos: reposByTask.get(id) ?? [],
          rolePipeline: summary?.role_pipeline ?? cachedDetail?.role_pipeline,
        };
        if (group.key === "done") doneList.push(task);
        else if (group.key === "cancelled") cancelledList.push(task);
        else if (!openMap.has(id)) openMap.set(id, task);
      }
    }
    return { openTaskById: openMap, doneTasks: doneList, cancelledTasks: cancelledList };
  }, [board, taskById, manager, hydratedTitles, pendingDecisionByTask, directionByTask, reposByTask]);

  const uncategorizedLabel = t("task-workspace.uncategorized_direction");

  const endedIds = useMemo(() => focused
    ? new Set(directions.filter((d) => d.ended_at).map((d) => d.id))
    : undefined, [directions, focused]);
  const directionSections = useMemo(
    () =>
      buildDirectionSections({
        board,
        openTaskById,
        directionLabelById,
        uncategorizedLabel,
        normalizedQuery,
        activeDirectionId,
        endedIds,
      }),
    [board, openTaskById, directionLabelById, uncategorizedLabel, normalizedQuery, activeDirectionId, endedIds],
  );

  const railGroups = useMemo(() => endedIds && grouping === "direction"
    ? focusDirectionSections(directionSections, openTaskById, endedIds, leaders ?? [])
    : null, [endedIds, grouping, directionSections, openTaskById, leaders]);

  const projectSections = useMemo(
    () =>
      buildProjectSections({
        board,
        openTaskById,
        uncategorizedLabel,
        normalizedQuery,
      }),
    [board, openTaskById, uncategorizedLabel, normalizedQuery],
  );

  const openStatusSections = useMemo(
    () =>
      buildOpenStatusSections({
        board,
        openTaskById,
        normalizedQuery,
      }),
    [board, openTaskById, normalizedQuery],
  );

  const filteredDoneTasks = useMemo(
    () => (normalizedQuery ? doneTasks.filter((item) => matchesTaskSearch(item, normalizedQuery)) : doneTasks),
    [doneTasks, normalizedQuery],
  );

  const filteredCancelledTasks = useMemo(
    () => (normalizedQuery ? cancelledTasks.filter((item) => matchesTaskSearch(item, normalizedQuery)) : cancelledTasks),
    [cancelledTasks, normalizedQuery],
  );

  const doneDirectionBuckets = useMemo(
    () =>
      buildDoneDirectionBuckets({
        board,
        doneTasks: filteredDoneTasks,
        directionLabelById,
        uncategorizedLabel,
        normalizedQuery,
      }),
    [board, filteredDoneTasks, directionLabelById, uncategorizedLabel, normalizedQuery],
  );

  const boardDoneTotal = Math.max(board?.counts.done ?? 0, doneTasks.length);
  const boardCancelledTotal = Math.max(board?.counts.cancelled ?? 0, cancelledTasks.length);

  const activeDoneBucket = doneDirectionFilter
    ? doneDirectionBuckets.find((b) => b.id === doneDirectionFilter) ?? null
    : null;

  const doneFallbackItems = useMemo<WorkspaceHistoryItem[]>(() => {
    if (!doneFeed.fallback404) return [];
    const source = activeDoneBucket
      ? activeDoneBucket.tasks
      : doneDirectionFilter
        ? []
        : filteredDoneTasks;
    return source.map((task) => sidebarTaskToHistoryItem(task, "done"));
  }, [doneFeed.fallback404, activeDoneBucket, doneDirectionFilter, filteredDoneTasks]);

  const cancelledFallbackItems = useMemo<WorkspaceHistoryItem[]>(() => {
    if (!cancelledFeed.fallback404) return [];
    return filteredCancelledTasks.map((task) => sidebarTaskToHistoryItem(task, "cancelled"));
  }, [cancelledFeed.fallback404, filteredCancelledTasks]);

  const doneDisplayItems = doneFeed.fallback404 ? doneFallbackItems : doneFeed.items;
  const cancelledDisplayItems = cancelledFeed.fallback404 ? cancelledFallbackItems : cancelledFeed.items;

  const showDoneFold = boardDoneTotal > 0 || doneOpen;
  const showCancelledFold = boardCancelledTotal > 0 || cancelledOpen;

  const totalDoneCount = doneOpen
    ? doneFeed.fallback404
      ? normalizedQuery
        ? filteredDoneTasks.length
        : boardDoneTotal
      : doneFeed.totalCount !== null && (Boolean(normalizedQuery) || doneDirectionFilter === null)
        ? doneFeed.totalCount
        : boardDoneTotal
    : boardDoneTotal;

  const totalCancelledCount = cancelledOpen
    ? cancelledFeed.fallback404
      ? normalizedQuery
        ? filteredCancelledTasks.length
        : boardCancelledTotal
      : cancelledFeed.totalCount !== null
        ? cancelledFeed.totalCount
        : boardCancelledTotal
    : boardCancelledTotal;

  // Auto-reveal the selected task's rail group(s) and open parent chain only when the selection
  // changes (or first resolves against a loaded board), so explicit user collapse clicks always win.
  const selectedOpenTask = selectedId ? openTaskById.get(selectedId) : undefined;
  const selectionKey = selectedId ? `${currentScope}\u0000${selectedId}` : null;
  if (!selectionKey) {
    if (revealedSelectionKey !== null) setRevealedSelectionKey(null);
  } else if (!board || !selectedOpenTask) {
    if (revealedSelectionKey !== null && revealedSelectionKey !== selectionKey) {
      setRevealedSelectionKey(null);
    }
  } else {
    const namedDirectionIds: string[] = [];
    for (const dg of board.direction_groups ?? []) {
      const id = dg.direction_id?.trim();
      if (id && dg.todo_ids?.some((tid) => tid === selectedId)) {
        namedDirectionIds.push(id);
      }
    }
    const isSelectedUncategorized = namedDirectionIds.length === 0;

    if (revealedSelectionKey !== selectionKey) {
      setRevealedSelectionKey(selectionKey);

      // 1. Direction / Uncategorized group(s)
      if (isSelectedUncategorized) {
        const foldKey = focused ? "focused:loose" : UNCATEGORIZED_DIRECTION_KEY;
        const needsUnfold = focused
          ? foldedDirections[foldKey] !== false
          : Boolean(foldedDirections[foldKey]);
        if (needsUnfold) {
          setFoldedDirections((prev) => ({ ...prev, [foldKey]: false }));
        }
      } else if (namedDirectionIds.some((id) => foldedDirections[id])) {
        setFoldedDirections((prev) => {
          let next: Record<string, boolean> | null = null;
          for (const id of namedDirectionIds) {
            if (prev[id]) {
              next ??= { ...prev };
              next[id] = false;
            }
          }
          return next ?? prev;
        });
      }

      // 2. Status group
      const statusKey = selectedOpenTask.bucket;
      if (foldedStatuses[statusKey]) {
        setFoldedStatuses((prev) => (prev[statusKey] ? { ...prev, [statusKey]: false } : prev));
      }

      // 3. Project group(s)
      const projectKeys: string[] = [];
      for (const pg of board.project_groups ?? []) {
        if (pg.todo_ids?.some((tid) => tid === selectedId)) {
          projectKeys.push(pg.key);
        }
      }
      if (projectKeys.length === 0) {
        projectKeys.push(UNCATEGORIZED_DIRECTION_KEY);
      }
      if (projectKeys.some((key) => foldedProjects[key])) {
        setFoldedProjects((prev) => {
          let next: Record<string, boolean> | null = null;
          for (const key of projectKeys) {
            if (prev[key]) {
              next ??= { ...prev };
              next[key] = false;
            }
          }
          return next ?? prev;
        });
      }

      // 4. Open ancestor parent tasks via `part_of`
      const ancestorIds: string[] = [];
      const seenAncestors = new Set<string>([selectedId!]);
      let parentId = selectedOpenTask.entry.part_of?.trim();
      while (parentId && !seenAncestors.has(parentId) && openTaskById.has(parentId)) {
        seenAncestors.add(parentId);
        ancestorIds.push(parentId);
        parentId = openTaskById.get(parentId)?.entry.part_of?.trim();
      }
      if (ancestorIds.some((id) => collapsedParents[id])) {
        setCollapsedParents((prev) => {
          let next: Record<string, boolean> | null = null;
          for (const id of ancestorIds) {
            if (prev[id]) {
              next ??= { ...prev };
              next[id] = false;
            }
          }
          return next ?? prev;
        });
      }
    } else if (
      focused &&
      isSelectedUncategorized &&
      foldedDirections["focused:loose"] === undefined &&
      foldedDirections[UNCATEGORIZED_DIRECTION_KEY] !== true
    ) {
      // If `focused_directions` hydrates to `true` after this selection was already revealed,
      // keep the focused uncategorized bucket open unless the user explicitly collapsed it.
      setFoldedDirections((prev) =>
        prev["focused:loose"] === undefined && prev[UNCATEGORIZED_DIRECTION_KEY] !== true
          ? { ...prev, "focused:loose": false }
          : prev,
      );
    }
  }

  // Scoped projection for the right-hand Global / Direction Workspace Canvas.
  const canvasBoard = useMemo(
    () => scopeBoardToDirection(board, activeDirectionId),
    [board, activeDirectionId],
  );

  const [directionDoneExpanded, setDirectionDoneExpanded] = useState<boolean>();
  const directionDoneCount = activeDirectionId ? canvasBoard?.counts.done ?? 0 : 0;
  const directionDoneOpen = directionDoneExpanded ?? (canvasBoard?.counts.open_total === 0);
  const directionDoneRef = useRef<HTMLButtonElement>(null);
  const directionFeed = useWorkspaceHistoryFeed({
    enabled: directionDoneCount > 0 && directionDoneOpen && canvasTab === "overview" && !selectedId && (!narrow || narrowCanvasOpen),
    status: "done",
    direction: activeDirectionId,
    repositories: repositoryFilters,
    q: "",
    manager,
    owner,
    refreshKey: historyRefreshKey,
  });

  const scopedTaskIds = useMemo(
    () => collectDirectionScopedTaskIds(activeDirectionId, board, unfilteredSnap?.board),
    [activeDirectionId, board, unfilteredSnap?.board],
  );

  const scopedConflicts = useMemo(
    () => filterWriteConflictsByTasks(writeConflicts, scopedTaskIds),
    [writeConflicts, scopedTaskIds],
  );

  const workspaceTaskOptions = useMemo<WorkspaceTaskOption[]>(() => {
    const seen = new Set<string>();
    const options: WorkspaceTaskOption[] = [];
    const sourceBoard = activeDirectionId ? canvasBoard : (unfilteredSnap?.board ?? board);
    for (const group of sourceBoard?.status_groups ?? []) {
      for (const entry of group.entries) {
        if (seen.has(entry.todo_id)) continue;
        seen.add(entry.todo_id);
        const title = resolveTaskTitle(entry.todo_id, entry.todo_id);
        options.push({
          id: entry.todo_id,
          title,
          directionLabel: directionByTask.get(entry.todo_id)?.label,
          parentTitle: entry.parent_title,
        });
      }
    }
    if (!activeDirectionId) {
      for (const item of tasks) {
        if (seen.has(item.id)) continue;
        seen.add(item.id);
        options.push({
          id: item.id,
          title: item.title,
          directionLabel: directionByTask.get(item.id)?.label,
        });
      }
    }
    return options;
  }, [activeDirectionId, canvasBoard, unfilteredSnap?.board, board, tasks, resolveTaskTitle, directionByTask]);

  const globalBoardDecisionCount = (board?.pending_decisions ?? []).length;
  const scopedBoardDecisionCount = useMemo(() => {
    const items = board?.pending_decisions ?? [];
    if (!scopedTaskIds) return items.length;
    return items.filter((item) => scopedTaskIds.has(item.todo_id)).length;
  }, [board, scopedTaskIds]);

  const pendingDecisionCount = liveDecisionCount ?? scopedBoardDecisionCount;
  const globalDecisionBadgeCount = !activeDirectionId && liveDecisionCount !== null
    ? liveDecisionCount
    : globalBoardDecisionCount;
  const globalConflictBadgeCount = writeConflicts.length;

  const activeDirectionLabel = useMemo(() => {
    if (!activeDirectionId) return undefined;
    return (
      directionOptions.find((opt) => opt.id === activeDirectionId)?.label ??
      directionLabelById.get(activeDirectionId) ??
      activeDirectionId
    );
  }, [activeDirectionId, directionOptions, directionLabelById]);

  const resolveBoardTaskTitle = useCallback(
    (id: string) => resolveTaskTitle(id, id),
    [resolveTaskTitle],
  );

  const openWorkspaceScope = useCallback(
    (nextDirectionId: string, tab?: WorkspaceCanvasTab) => {
      setDirectionDoneExpanded(undefined);
      setActiveDirectionId(nextDirectionId);
      if (tab) setCanvasTab(tab);
      else if (focused && nextDirectionId) setCanvasTab("overview");
      if (selectedId) {
        navigate({ name: "tasks" });
      }
      if (narrow) {
        setNarrowCanvasOpen(true);
      }
    },
    [selectedId, narrow, focused],
  );

  const scopeContextValue = useMemo<WorkspaceScopeContextValue>(
    () => ({
      activeDirectionId,
      openWorkspaceScope: (dirId: string) => openWorkspaceScope(dirId),
    }),
    [activeDirectionId, openWorkspaceScope],
  );
  usePublishWorkspaceScope(scopeContextValue);

  const chooseGrouping = useCallback((next: WorkspaceGrouping) => {
    setGrouping(next);
    writeGroupingPref(next);
  }, []);

  const handleRefresh = useCallback(() => {
    setLocalRefresh((n) => n + 1);
    onRefresh();
  }, [onRefresh]);

  const handleResetFilters = useCallback(() => {
    setSearchQuery("");
    setRepositoryFilters((prev) => (prev.length ? [] : prev));
    setRepoSearchQuery("");
    setStaleOnly(false);
    setStaleHoursDraft(String(DEFAULT_STALE_HOURS));
    setStaleHours(DEFAULT_STALE_HOURS);
    setStaleHoursInvalid(false);
  }, []);

  const toggleRepositoryFilter = useCallback((repoId: string) => {
    setRepositoryFilters((prev) =>
      prev.includes(repoId) ? prev.filter((id) => id !== repoId) : [...prev, repoId],
    );
  }, []);

  const removeRepositoryFilter = useCallback((repoId: string) => {
    setRepositoryFilters((prev) => prev.filter((id) => id !== repoId));
  }, []);

  const clearRepositoryFilters = useCallback(() => {
    setRepositoryFilters((prev) => (prev.length ? [] : prev));
  }, []);

  const handleStaleHoursChange = (raw: string) => {
    setStaleHoursDraft(raw);
    const parsed = parseStaleHours(raw);
    if (parsed === undefined) {
      setStaleHoursInvalid(true);
      return;
    }
    setStaleHoursInvalid(false);
    setStaleHours(parsed);
  };

  const openDoneHistoryForDirection = useCallback((dirKey: string) => {
    setDoneOpen(true);
    setDoneDirectionFilter(dirKey);
    requestAnimationFrame(() => {
      doneFoldRef.current?.scrollIntoView?.({ behavior: scrollBehavior(), block: "nearest" });
    });
  }, []);

  const selectedDoneDirectionLabel = useMemo(() => {
    if (!doneDirectionFilter) return t("task-workspace.done_filter_all_directions");
    if (activeDoneBucket) return activeDoneBucket.label;
    if (doneDirectionFilter === UNCATEGORIZED_DIRECTION_KEY) return uncategorizedLabel;
    return directionLabelById.get(doneDirectionFilter) ?? doneDirectionFilter;
  }, [doneDirectionFilter, activeDoneBucket, uncategorizedLabel, directionLabelById]);

  const selectedDoneDirectionUncategorized =
    doneDirectionFilter === UNCATEGORIZED_DIRECTION_KEY || Boolean(activeDoneBucket?.uncategorized);

  const selectedDoneDirectionCount = useMemo<number | null>(() => {
    if (doneFeed.fallback404) return doneFallbackItems.length;
    if (normalizedQuery) {
      return !doneFeed.loading && doneFeed.totalCount !== null ? doneFeed.totalCount : null;
    }
    if (doneFeed.totalCount !== null) return doneFeed.totalCount;
    if (!doneDirectionFilter) return boardDoneTotal;
    return activeDoneBucket?.count ?? null;
  }, [
    doneFeed.fallback404,
    doneFeed.loading,
    doneFeed.totalCount,
    doneFallbackItems.length,
    normalizedQuery,
    doneDirectionFilter,
    boardDoneTotal,
    activeDoneBucket,
  ]);

  const doneDirectionMenuItems = useMemo<MenuItem[]>(() => {
    const items: MenuItem[] = [
      {
        key: "tw-done-dir-heading",
        label: t("task-workspace.done_direction_filter_label"),
        heading: true,
        onSelect: () => {},
      },
      {
        key: "tw-done-dir-all",
        label: t("task-workspace.done_filter_all_directions"),
        icon: "target",
        hint: normalizedQuery ? undefined : String(boardDoneTotal),
        checked: doneDirectionFilter === null,
        radio: true,
        onSelect: () => setDoneDirectionFilter(null),
      },
    ];

    const seenBucketIds = new Set<string>();
    doneDirectionBuckets.forEach((bucket, index) => {
      seenBucketIds.add(bucket.id);
      items.push({
        key: `tw-done-dir-${bucket.id}`,
        label: bucket.label,
        tip: bucket.label,
        icon: bucket.uncategorized ? "inbox" : "target",
        hint: normalizedQuery ? undefined : String(bucket.count),
        checked: doneDirectionFilter === bucket.id,
        radio: true,
        divider: index === 0,
        onSelect: () => setDoneDirectionFilter(bucket.id),
      });
    });

    if (doneDirectionFilter && !seenBucketIds.has(doneDirectionFilter)) {
      items.push({
        key: `tw-done-dir-${doneDirectionFilter}`,
        label: selectedDoneDirectionLabel,
        tip: selectedDoneDirectionLabel,
        icon: selectedDoneDirectionUncategorized ? "inbox" : "target",
        hint: !normalizedQuery && doneFeed.totalCount !== null ? String(doneFeed.totalCount) : undefined,
        checked: true,
        radio: true,
        divider: doneDirectionBuckets.length === 0,
        onSelect: () => setDoneDirectionFilter(doneDirectionFilter),
      });
    }

    return items;
  }, [
    doneDirectionBuckets,
    doneDirectionFilter,
    boardDoneTotal,
    normalizedQuery,
    selectedDoneDirectionLabel,
    selectedDoneDirectionUncategorized,
    doneFeed.totalCount,
  ]);

  const groupingMenuItems: MenuItem[] = useMemo(
    () => [
      { key: "tw-grouping-heading", label: t("task-workspace.grouping_label"), heading: true, onSelect: () => {} },
      ...(["direction", "status", "project"] as const).map(
        (g): MenuItem => ({
          key: `tw-grouping-${g}`,
          label: groupingLabel(g),
          icon: groupingIcon(g),
          checked: grouping === g,
          radio: true,
          onSelect: () => chooseGrouping(g),
        }),
      ),
    ],
    [grouping, chooseGrouping],
  );

  const selectedRepositorySet = useMemo(() => new Set(repositoryFilters), [repositoryFilters]);

  const selectedRepositoryItems = useMemo(() => {
    const labelById = new Map(repositoryOptions.map((r) => [r.id, r.label]));
    return repositoryFilters.map((id) => ({
      id,
      label: labelById.get(id) ?? id,
    }));
  }, [repositoryFilters, repositoryOptions]);

  const showRepoSearch = repositoryOptions.length > 5;
  const normalizedRepoSearch = repoSearchQuery.trim().toLowerCase();
  const filteredRepositoryOptions = useMemo(() => {
    if (!normalizedRepoSearch) return repositoryOptions;
    return repositoryOptions.filter(
      (opt) =>
        opt.label.toLowerCase().includes(normalizedRepoSearch) ||
        opt.id.toLowerCase().includes(normalizedRepoSearch),
    );
  }, [repositoryOptions, normalizedRepoSearch]);

  const filterTriggerLabel = hasServerFilters
    ? t("task-workspace.filters_label_active", { count: activeServerFilterCount })
    : t("task-workspace.filters_label");

  const isParentExpanded = (taskId: string) =>
    !collapsedParents[taskId] || Boolean(normalizedQuery);

  const renderTaskRow = (
    task: WorkspaceSidebarTask,
    opts: {
      node?: WorkspaceTreeNode;
      hideDirectionTag?: boolean;
      nested?: boolean;
    } = {},
  ) => {
    const { node, hideDirectionTag = false, nested = false } = opts;
    const isSelected = Boolean(
      selectedId &&
        taskCompositeKey(detailManager, selectedId) === taskCompositeKey(task.manager || detailManager, task.id),
    );
    const hasOpenChildren = Boolean(node && node.children.length > 0);
    const parentExpanded = isParentExpanded(task.id);
    const progress = node?.progress ?? (
      task.entry.child_summary && task.entry.child_summary.total > 0
        ? {
            done: task.entry.child_summary.done,
            total: task.entry.child_summary.total,
            needsYou: task.entry.child_summary.needs_you,
          }
        : undefined
    );

    const showCollapsedNeedsYou =
      Boolean(hasOpenChildren && !parentExpanded && progress && progress.needsYou > 0);
    const showParentHint = Boolean(!nested && task.entry.parent_title);
    const showDirectionTag = Boolean(!hideDirectionTag && task.direction);
    const line2Cue = task.hasPendingDecision
      ? { text: t("task-workspace.pending_decision"), tone: "attention" as const }
      : task.waitReason
        ? { text: task.waitReason, tone: "muted" as const }
        : task.idleCue
          ? { text: task.idleCue, tone: "muted" as const }
          : null;
    const hasLine2 = Boolean(line2Cue || showParentHint || showDirectionTag || showCollapsedNeedsYou);

    return (
      <div
        key={task.id}
        role="listitem"
        className="tw-task-row"
        data-tw-task={task.id}
        data-nested={nested ? "true" : "false"}
        data-closed={task.isClosed ? "true" : "false"}
        data-selected={isSelected ? "true" : "false"}
        onClick={(e) => {
          if ((e.target as HTMLElement).closest("button[data-tw-row-action]")) return;
          onSelectTask(task.id, task.manager);
        }}
        {...taskRowHover({ id: task.id, manager: task.manager || detailManager, title: task.title })}
      >
        <button
          type="button"
          className="tw-task-row-hit"
          aria-label={task.title}
          aria-current={isSelected ? "true" : undefined}
          onClick={() => onSelectTask(task.id, task.manager)}
        />

        <div className="tw-task-row-content">
          {/* Line 1: status mark + title + compact right anchor (progress toggle or relative time) */}
          <div className="flex min-w-0 items-center gap-1.5">
            <TaskStatusIndicator bucket={task.bucket} />
            <span
              data-testid="tw-task-title"
              className={cx(
                "min-w-0 flex-1 truncate text-tree-row",
                task.isClosed
                  ? "font-normal text-ink-3 line-through"
                  : isSelected
                    ? "font-medium text-ink"
                    : "font-normal text-ink",
              )}
            >
              {task.title}
            </span>

            <span className="flex shrink-0 items-center gap-1.5 text-submeta text-ink-3 tabular-nums">
              {hasOpenChildren && progress ? (
                <button
                  type="button"
                  data-tw-row-action="true"
                  data-testid="tw-parent-toggle"
                  data-parent-id={task.id}
                  aria-expanded={parentExpanded}
                  aria-label={t(
                    parentExpanded ? "task-workspace.collapse_subtasks" : "task-workspace.expand_subtasks",
                    { title: task.title, done: progress.done, total: progress.total },
                  )}
                  onClick={(e) => {
                    e.stopPropagation();
                    setCollapsedParents((prev) => ({ ...prev, [task.id]: parentExpanded }));
                  }}
                  className="tw-parent-progress-btn touch-hit"
                >
                  <DisclosureChevron open={parentExpanded} size={10} className="shrink-0 opacity-70" />
                  <span data-testid="tw-child-progress">
                    {t("task-workspace.child_progress", { done: progress.done, total: progress.total })}
                  </span>
                </button>
              ) : progress ? (
                <span className="tw-parent-progress-pill" data-testid="tw-child-progress">
                  {t("task-workspace.child_progress", { done: progress.done, total: progress.total })}
                </span>
              ) : task.updatedAt ? (
                <When at={task.updatedAt} className="whitespace-nowrap" />
              ) : null}
            </span>
          </div>

          {/* Line 2: restrained secondary metadata only when genuinely informative */}
          {hasLine2 && (
            <div className="mt-0.5 flex min-w-0 items-center gap-1.5 pl-4 text-submeta text-ink-3">
              {showCollapsedNeedsYou && progress && (
                <span className="shrink-0 font-medium whitespace-nowrap text-attention" data-testid="tw-collapsed-needs-you">
                  {t("task-workspace.child_needs_you", { count: progress.needsYou })}
                </span>
              )}
              {line2Cue && (
                <span
                  data-testid={task.hasPendingDecision ? "tw-decision-chip" : undefined}
                  className={cx(
                    "min-w-0 truncate",
                    line2Cue.tone === "attention" ? "shrink-0 font-medium text-attention" : "flex-1 text-ink-2",
                  )}
                >
                  {line2Cue.text}
                </span>
              )}
              {showDirectionTag && task.direction && (
                <span className="max-w-28 shrink-0 truncate text-ink-3" data-testid="tw-direction-chip" title={task.direction.label}>
                  {task.direction.label}
                </span>
              )}
              {showParentHint && task.entry.parent_title && (
                <span className="inline-flex min-w-0 shrink items-center gap-1 truncate text-ink-3">
                  <Icon name="layers" size={10} stroke={2} className="shrink-0" />
                  <span className="truncate">{t("task-workspace.parent_hint", { title: task.entry.parent_title })}</span>
                </span>
              )}
            </div>
          )}

          {rolesOn && task.rolePipeline && (
            <div className="pl-4" onClick={(e) => e.stopPropagation()}>
              <RolePipelineMiniRail todo={{ id: task.id, manager: task.manager, role_pipeline: task.rolePipeline }} />
            </div>
          )}
        </div>
      </div>
    );
  };

  const renderTreeNode = (
    node: WorkspaceTreeNode,
    opts: { hideDirectionTag?: boolean; depth?: number } = {},
  ) => {
    const depth = opts.depth ?? 0;
    const hasOpenChildren = node.children.length > 0;
    const expanded = isParentExpanded(node.task.id);

    return (
      <div
        key={node.task.id}
        data-testid="tw-tree-node"
        data-task-id={node.task.id}
        data-depth={depth}
        className="flex flex-col"
      >
        {renderTaskRow(node.task, {
          node,
          hideDirectionTag: opts.hideDirectionTag,
          nested: depth > 0,
        })}
        {hasOpenChildren && expanded && (
          <div
            data-testid="tw-tree-children"
            data-parent-id={node.task.id}
            className={cx("tw-tree-children", depth >= 1 && "tw-tree-children-deep")}
          >
            {node.children.map((child) =>
              renderTreeNode(child, { hideDirectionTag: opts.hideDirectionTag, depth: depth + 1 }),
            )}
          </div>
        )}
      </div>
    );
  };

  const renderHistoryFeed = (opts: {
    status: "done" | "cancelled";
    feed: WorkspaceHistoryFeed;
    items: readonly WorkspaceHistoryItem[];
    hideDirection: boolean;
  }) => {
    const { status, feed, items, hideDirection } = opts;
    const isDone = status === "done";
    const hasMore = !feed.fallback404 && Boolean(feed.nextCursor);
    const remainingCount =
      feed.totalCount !== null ? Math.max(0, feed.totalCount - items.length) : 0;

    if (feed.loading && items.length === 0) {
      return (
        <div data-testid={isDone ? "tw-done-loading" : "tw-cancelled-loading"}>
          <ListLoading />
        </div>
      );
    }

    if (feed.error && items.length === 0) {
      return (
        <div data-testid={isDone ? "tw-done-error" : "tw-cancelled-error"}>
          <ListError text={t("task-workspace.history_load_error")} original={errorText(feed.error)} onRetry={feed.retry} />
        </div>
      );
    }

    if (items.length === 0) {
      const emptyText = normalizedQuery
        ? t(isDone ? "task-workspace.history_empty_search_done" : "task-workspace.history_empty_search_cancelled")
        : t(isDone ? "task-workspace.history_empty_done" : "task-workspace.history_empty_cancelled");
      return (
        <p
          className="tw-history-empty"
          data-testid={isDone ? "tw-done-empty" : "tw-cancelled-empty"}
        >
          {emptyText}
        </p>
      );
    }

    return (
      <>
        <div className="tw-history-feed" role="list">
          {items.map((item) => {
            const title = item.title.trim() || t("task-workspace.untitled_task");
            const taskMgr = taskById.get(item.id)?.manager || manager;
            const isSelected = Boolean(
              selectedId &&
                taskCompositeKey(detailManager, selectedId) === taskCompositeKey(taskMgr || detailManager, item.id),
            );
            const parentTitle = item.parent_title?.trim() || "";
            const dirLabel = !hideDirection
              ? item.direction_label?.trim() ||
                (item.direction_id ? directionLabelById.get(item.direction_id) || "" : "")
              : "";
            const hasContext = Boolean(parentTitle || dirLabel);

            return (
              <div
                key={item.id}
                role="listitem"
                className="tw-history-row"
                data-tw-task={item.id}
                data-closed="true"
                data-selected={isSelected ? "true" : "false"}
                onClick={() => onSelectTask(item.id, taskMgr)}
                {...taskRowHover({ id: item.id, manager: taskMgr || detailManager, title })}
              >
                <button
                  type="button"
                  className="tw-task-row-hit"
                  aria-label={title}
                  aria-current={isSelected ? "true" : undefined}
                  onClick={(e) => {
                    e.stopPropagation();
                    onSelectTask(item.id, taskMgr);
                  }}
                />

                <div className="tw-task-row-content">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <Icon
                      name={isDone ? "check" : "x"}
                      size={12}
                      stroke={2.2}
                      className={cx("shrink-0", isDone ? "text-green opacity-80" : "text-ink-3")}
                      aria-hidden
                    />
                    <span
                      data-testid="tw-task-title"
                      className={cx(
                        "min-w-0 flex-1 truncate text-tree-row",
                        isSelected
                          ? "font-medium text-ink"
                          : isDone
                            ? "font-normal text-ink-2"
                            : "font-normal text-ink-3",
                      )}
                    >
                      {title}
                    </span>
                    {item.updated_at && (
                      <span data-testid="tw-history-time" className="shrink-0 whitespace-nowrap text-submeta text-ink-3">
                        <When at={item.updated_at} />
                      </span>
                    )}
                  </div>

                  {hasContext && (
                    <div className="tw-history-meta" data-testid="tw-history-meta">
                      {dirLabel && (
                        <span
                          className="tw-history-dir-label"
                          data-testid="tw-history-direction"
                          title={dirLabel}
                        >
                          {dirLabel}
                        </span>
                      )}
                      {dirLabel && parentTitle && (
                        <span className="shrink-0 opacity-60" aria-hidden="true">
                          ·
                        </span>
                      )}
                      {parentTitle && (
                        <span
                          className="tw-history-parent-label"
                          data-testid="tw-history-parent"
                          title={parentTitle}
                        >
                          {`↳ ${parentTitle}`}
                        </span>
                      )}
                    </div>
                  )}
                </div>
              </div>
            );
          })}
        </div>

        {feed.error && (
          <div data-testid={isDone ? "tw-done-error" : "tw-cancelled-error"}>
            <ListError text={t("task-workspace.history_load_error")} original={errorText(feed.error)} onRetry={feed.retry} />
          </div>
        )}

        {hasMore && (
          <Button
            tone="secondary"
            size="sm"
            busy={feed.loadingMore}
            onClick={feed.loadMore}
            testId={isDone ? "tw-done-load-more" : "tw-cancelled-load-more"}
            className="touch-hit w-full"
          >
            {feed.loadingMore
              ? t("task-workspace.history_loading_more")
              : remainingCount > 0
                ? t("task-workspace.history_load_more_remaining", { count: remainingCount })
                : t("task-workspace.history_load_more")}
          </Button>
        )}
      </>
    );
  };

  const activeError = scopeMatches ? boardError : null;
  const unavailable = isWorkspaceModuleUnavailableError(activeError);
  const offline = isWorkspaceManagerOfflineError(activeError);

  const hasMainContent =
    (grouping === "direction" && directionSections.length > 0) ||
    (grouping === "status" && openStatusSections.length > 0) ||
    (grouping === "project" && projectSections.length > 0) ||
    showDoneFold ||
    showCancelledFold;

  const hostRendersDetail = Boolean(selectedId && detailPane === null);
  const showBoardPane = !narrow || (!selectedId && !narrowCanvasOpen);
  const showRightPane = !hostRendersDetail && (!narrow || Boolean(selectedId) || narrowCanvasOpen);
  const isRailCollapsed = rail.collapsed;
  const showDesktopSplitter = !narrow && showBoardPane && !isRailCollapsed;

  // When hostRendersDetail is true, .tw-shell and .tw-body use display: contents so the real box
  // owning the split geometry is the host's .tasks-core-body container.
  const setBodyNode = useCallback(
    (el: HTMLDivElement | null) => {
      if (!el) {
        splitContainerRef.current = null;
        return;
      }
      splitContainerRef.current = hostRendersDetail
        ? (el.closest<HTMLElement>(".tasks-core-body") ?? el.parentElement?.parentElement ?? el)
        : el;
    },
    [hostRendersDetail],
  );

  const splitPane = useTasksSplitWidth({
    containerRef: splitContainerRef,
    observeKey: `${hostRendersDetail ? "host" : "self"}:${showDesktopSplitter ? "on" : "off"}`,
  });

  function renderDirection(dir: WorkspaceDirectionSectionModel) {
    const foldKey = focused && dir.uncategorized ? "focused:loose" : dir.id;
    const isFolded =
      !normalizedQuery && (foldedDirections[foldKey] ?? (focused && dir.uncategorized));
    const isScopeActive =
      !selectedId && !dir.uncategorized && activeDirectionId === dir.id;
    const toggleDir = () =>
      setFoldedDirections((prev) => ({ ...prev, [foldKey]: !isFolded }));

    return (
      <section
        key={dir.id}
        className="tw-dir-section"
        data-testid="tw-direction-section"
        data-direction-id={dir.id}
        data-uncategorized={dir.uncategorized ? "true" : "false"}
        aria-label={dir.label}
      >
        <div
          className="tw-dir-row"
          data-testid="tw-direction-row"
          data-active={isScopeActive ? "true" : "false"}
        >
          {dir.openCount > 0 ? (
            <button
              type="button"
              data-testid="tw-direction-toggle"
              data-direction-id={dir.id}
              aria-expanded={!isFolded}
              aria-label={t("task-workspace.direction_toggle", { direction: dir.label })}
              onClick={toggleDir}
              className="tw-dir-chevron-btn touch-hit"
            >
              <DisclosureChevron open={!isFolded} size={11} className="shrink-0" />
            </button>
          ) : (
            <span className="tw-dir-chevron-spacer" aria-hidden="true" />
          )}

          <button
            type="button"
            data-testid={
              dir.uncategorized ? "tw-direction-uncategorized" : `tw-scope-dir-${dir.id}`
            }
            data-active={isScopeActive ? "true" : "false"}
            aria-current={isScopeActive ? "page" : undefined}
            title={
              dir.uncategorized
                ? dir.label
                : t("task-workspace.open_direction_workspace", { direction: dir.label })
            }
            onClick={
              dir.uncategorized
                ? toggleDir
                : () => openWorkspaceScope(dir.id)
            }
            className="tw-dir-title-btn"
          >
            <Icon
              name={dir.uncategorized ? "inbox" : "target"}
              size={13}
              stroke={2}
              className={cx("shrink-0", dir.uncategorized ? "text-ink-3" : "text-ink-2")}
            />
            <span
              data-testid="tw-direction-title"
              className="min-w-0 flex-1 truncate text-meta font-semibold text-ink"
            >
              {dir.label}
            </span>
            {leaders?.includes(dir.id) && <Icon name="pin" size={12} className="shrink-0 text-ink-3" />}
            {isFolded && dir.hasRunning && (
              <StatusMark state="working" size="sm" label={false} />
            )}
            {isFolded && dir.needsYouCount > 0 && (
              <span className="shrink-0 text-submeta font-medium whitespace-nowrap text-attention tabular-nums">
                {t("task-workspace.direction_needs_you_compact", { count: dir.needsYouCount })}
              </span>
            )}
            <span
              data-testid="tw-direction-open-count"
              className="shrink-0 text-submeta text-ink-3 tabular-nums"
            >
              {dir.openCount}
            </span>
          </button>

          {dir.doneCount > 0 && (
            <button
              type="button"
              data-testid="tw-direction-done-count"
              data-direction-id={dir.id}
            aria-label={t("task-workspace.direction_review_done_label", {
                count: dir.doneCount,
                direction: dir.label,
              })}
              title={t("task-workspace.direction_review_done_label", {
                count: dir.doneCount,
                direction: dir.label,
              })}
              onClick={(e) => {
                e.stopPropagation();
                openDoneHistoryForDirection(dir.id);
              }}
              className="tw-dir-done-btn touch-hit"
            >
              <Icon name="check" size={10} stroke={2.2} className="shrink-0" />
              <span>{t("task-workspace.direction_done_count", { count: dir.doneCount })}</span>
            </button>
          )}
        </div>

        {dir.roots.length > 0 && (
          <DisclosureBody open={!isFolded} lazy>
            <div className="tw-tree-group" role="list">
              {dir.roots.map((node) =>
                renderTreeNode(node, { hideDirectionTag: true, depth: 0 }),
              )}
            </div>
          </DisclosureBody>
        )}
      </section>
    );
  }

  const rightPaneElement = selectedId ? (
    <WorkspaceScopeContext.Provider value={scopeContextValue}>
      {detailPane}
    </WorkspaceScopeContext.Provider>
  ) : unavailable ? (
    detailPane
  ) : (
    <WorkspaceScopeContext.Provider value={scopeContextValue}>
      <TaskWorkspaceCanvas
        manager={manager}
        owner={owner}
        canWrite={canWrite}
        loading={isColdLoading}
        board={canvasBoard}
        directionHistory={directionDoneCount > 0 && (
          <section className="flex flex-col gap-2" data-testid="tw-direction-history">
            <DisclosureHeader
              ref={directionDoneRef}
              open={directionDoneOpen}
              onToggle={() => setDirectionDoneExpanded(!directionDoneOpen)}
              className="tw-overview-heading flex min-h-7 items-center gap-2"
            >
              {t("task-workspace.done_fold_label", { count: directionDoneCount })}
            </DisclosureHeader>
            <DisclosureBody open={directionDoneOpen} lazy className="tw-overview-list">
              {renderHistoryFeed({
                status: "done",
                feed: directionFeed,
                items: directionFeed.fallback404
                  ? (doneDirectionBuckets.find((bucket) => bucket.id === activeDirectionId)?.tasks ?? [])
                      .map((task) => sidebarTaskToHistoryItem(task, "done"))
                  : directionFeed.items,
                hideDirection: true,
              })}
            </DisclosureBody>
          </section>
        )}
        onShowDirectionHistory={() => {
          setDirectionDoneExpanded(true);
          directionDoneRef.current?.focus({ preventScroll: true });
          directionDoneRef.current?.scrollIntoView?.({ block: "start" });
        }}
        focused={focused}
        activeTab={canvasTab}
        onSelectTab={setCanvasTab}
        directionFilter={activeDirectionId}
        directionLabel={activeDirectionLabel}
        onSelectDirection={(dirId) => openWorkspaceScope(dirId)}
        scopedTaskIds={scopedTaskIds}
        scopedConflicts={scopedConflicts}
        conflictsLoading={conflictsLoading}
        conflictsError={conflictsError}
        pendingDecisionCount={pendingDecisionCount}
        mergeTrainCount={liveMergeTrainCount}
        refreshTick={refreshTick + localRefresh}
        openTaskById={openTaskById}
        taskById={taskById}
        hydratedTitles={hydratedTitles}
        directionByTask={directionByTask}
        directionLabelById={directionLabelById}
        directionOptions={directionOptions}
        workspaceTaskOptions={workspaceTaskOptions}
        resolveTitle={resolveBoardTaskTitle}
        onSelectTask={onSelectTask}
        onRefresh={handleRefresh}
        onRefreshConflicts={() => setConflictsReload((n) => n + 1)}
        onDecisionCountChange={setLiveDecisionCount}
        onMergeTrainCountChange={setLiveMergeTrainCount}
        onBack={narrow ? () => setNarrowCanvasOpen(false) : undefined}
        onNewTask={canWrite ? onNewTask : undefined}
        railCollapsed={isRailCollapsed}
        onToggleRail={!narrow ? rail.toggle : undefined}
      />
    </WorkspaceScopeContext.Provider>
  );

  return (
    <div
      className={cx("tw-shell", !hostRendersDetail && "@container")}
      data-testid="task-workspace-board"
      data-host-detail={hostRendersDetail ? "true" : "false"}
    >
      <div ref={setBodyNode} className="tw-body">
        {showBoardPane && (
          <section
            id={splitPaneId}
            className="tw-board-pane"
            data-split-pane={!narrow ? "true" : "false"}
            data-collapsed={isRailCollapsed ? "true" : "false"}
            data-rail-animating={rail.animating ? "true" : "false"}
            style={!narrow ? ({ "--tasks-split-w": `${splitPane.width}px` } as CSSProperties) : undefined}
            aria-hidden={isRailCollapsed || undefined}
            inert={isRailCollapsed || undefined}
            aria-label={t("task-workspace.title")}
          >
            <header className="tw-header">
              <div className="flex min-w-0 items-center gap-1.5">
                {onToggleSidebar && (
                  <IconButton icon="sidebar" label={t("app.sidebar")} onClick={onToggleSidebar} className="lg:hidden" />
                )}
                <h1 className="truncate text-card-title font-semibold tracking-[-0.01em] text-ink">
                  {t("task-workspace.title")}
                </h1>
              </div>
              <div className="flex shrink-0 items-center gap-1">
                <TasksViewSwitcher
                  mode="workspace"
                  onChange={(next) => {
                    if (next === "basic") onSwitchToBasic();
                  }}
                />
                <IconButton icon="retry" size={26} iconSize={14} label={t("task-workspace.refresh")} onClick={handleRefresh} />
                {canWrite && onNewTask && !unavailable && (
                  <Button
                    tone="primary"
                    size="sm"
                    icon="plus"
                    className="tasks-header-new-btn"
                    aria-label={t("task-workspace.new_task")}
                    title={t("task-workspace.new_task")}
                    testId="tw-new-btn"
                    onClick={onNewTask}
                  >
                    <span className="tasks-header-new-label">{t("task-workspace.new_task_short")}</span>
                  </Button>
                )}
              </div>
            </header>

            <div className="tw-pane-enter tw-pane-body">
              {composerSlot}

            {/* Clean single-row toolbar: Search + Grouping switch + Compact Filter popover */}
            {!unavailable && (
              <div className="tw-toolbar" data-testid="tw-toolbar">
                <div className="relative flex items-center gap-1.5">
                  <SearchField
                    tone="inset"
                    size="sm"
                    value={searchQuery}
                    onChange={setSearchQuery}
                    placeholder={t("task-workspace.search_placeholder")}
                    className="min-w-0 flex-1"
                  />

                  <span
                    data-testid="tw-grouping-menu"
                    data-grouping={grouping}
                    className="relative inline-flex shrink-0"
                  >
                    <button
                      type="button"
                      data-testid="tw-grouping-trigger"
                      aria-label={`${t("task-workspace.grouping_label")}: ${groupingLabel(grouping)}`}
                      aria-haspopup="menu"
                      aria-expanded={Boolean(groupingMenu.anchor)}
                      onClick={groupingMenu.open}
                      className="tw-grouping-btn touch-hit"
                    >
                      <Icon name={groupingIcon(grouping)} size={12} stroke={2} className="shrink-0 text-ink-3" />
                      <span data-testid="tw-grouping-label">{groupingLabel(grouping)}</span>
                      <Icon name="chevron" size={10} stroke={2.4} className="shrink-0 opacity-60" />
                    </button>
                  </span>
                  {groupingMenu.anchor && (
                    <Menu
                      anchor={groupingMenu.anchor}
                      onClose={groupingMenu.close}
                      align="right"
                      width={176}
                      items={groupingMenuItems}
                    />
                  )}

                  <div ref={filterWrapRef} className="relative inline-flex shrink-0">
                    <button
                      type="button"
                      data-testid="tw-filter-trigger"
                      data-active={hasServerFilters ? "true" : "false"}
                      aria-label={filterTriggerLabel}
                      title={filterTriggerLabel}
                      aria-haspopup="dialog"
                      aria-expanded={filterOpen}
                      onClick={() => setFilterOpen((v) => !v)}
                      className="tw-filter-trigger touch-hit"
                    >
                      <Icon name="filter" size={14} />
                    </button>
                    {hasServerFilters && (
                      <CountBadge
                        count={activeServerFilterCount}
                        tone="accent"
                        dense
                        label={false}
                        data-testid="tw-filter-active-count"
                        className="tw-filter-badge"
                      />
                    )}
                  </div>
                  {/* under the toolbar row, as wide as the row allows: the list pane clips what overflows it */}
                  {filterOpen && (
                    <div
                      ref={filterPopoverRef}
                      role="dialog"
                      aria-label={t("task-workspace.filters_label")}
                      data-testid="tw-filter-popover"
                      className="tw-filter-popover"
                    >
                      <div className="flex flex-col gap-2">
                        <div className="tw-filter-section-head">
                          <div className="flex min-w-0 items-center gap-1.5">
                            <span className="tw-filter-section-title">
                              {t("task-workspace.filter_repository")}
                            </span>
                            {repositoryFilters.length > 0 && (
                              <span
                                data-testid="tw-filter-repo-count"
                                className="tw-filter-selected-count"
                              >
                                {t("task-workspace.filter_repository_selected", {
                                  count: repositoryFilters.length,
                                })}
                              </span>
                            )}
                          </div>
                          {repositoryFilters.length > 0 && (
                            <Button tone="quiet" size="sm" testId="tw-filter-repo-clear" onClick={clearRepositoryFilters}>
                              {t("task-workspace.clear_selection")}
                            </Button>
                          )}
                        </div>

                        {showRepoSearch && (
                          <SearchField
                            tone="inset"
                            size="sm"
                            value={repoSearchQuery}
                            onChange={setRepoSearchQuery}
                            placeholder={t("task-workspace.filter_repository_search")}
                          />
                        )}

                        {repositoryOptions.length === 0 ? (
                          <p className="tw-repo-empty" data-testid="tw-filter-repo-empty">
                            {t("task-workspace.filter_repository_empty")}
                          </p>
                        ) : filteredRepositoryOptions.length === 0 ? (
                          <p className="tw-repo-empty" data-testid="tw-filter-repo-no-match">
                            {t("task-workspace.filter_repository_no_match")}
                          </p>
                        ) : (
                          <div
                            role="group"
                            aria-label={t("task-workspace.filter_repository")}
                            data-testid="tw-filter-repository-list"
                            className="tw-repo-checklist"
                          >
                            {filteredRepositoryOptions.map((opt) => {
                              const checked = selectedRepositorySet.has(opt.id);
                              return (
                                <label
                                  key={opt.id}
                                  data-testid="tw-filter-repo-option"
                                  data-repo-id={opt.id}
                                  data-checked={checked ? "true" : "false"}
                                  className="tw-repo-option"
                                >
                                  <input
                                    type="checkbox"
                                    checked={checked}
                                    onChange={() => toggleRepositoryFilter(opt.id)}
                                    className="tw-repo-checkbox-input"
                                  />
                                  <CheckMark on={checked} />
                                  <span className="tw-repo-option-label" title={opt.label}>
                                    {opt.label}
                                  </span>
                                  {opt.count !== undefined && (
                                    <span
                                      className="tw-repo-option-count"
                                      data-testid="tw-filter-repo-option-count"
                                    >
                                      {opt.count}
                                    </span>
                                  )}
                                </label>
                              );
                            })}
                          </div>
                        )}
                      </div>

                      <div className="tw-filter-stale-section">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <button
                            type="button"
                            aria-pressed={staleOnly}
                            data-testid="tw-filter-stale"
                            onClick={() => setStaleOnly((v) => !v)}
                            className="tw-stale-pill"
                          >
                            <Icon name="clock" size={12} />
                            <span>{t("task-workspace.filter_stale")}</span>
                          </button>

                          {staleOnly && (
                            <label className="flex items-center gap-1.5 text-submeta text-ink-2">
                              <input
                                type="number"
                                min="1"
                                step="any"
                                inputMode="decimal"
                                aria-label={t("task-workspace.filter_stale_hours_label")}
                                aria-invalid={staleHoursInvalid || undefined}
                                data-testid="tw-stale-hours"
                                value={staleHoursDraft}
                                onChange={(e) => handleStaleHoursChange(e.target.value)}
                                className={`${settingsFieldClass} tw-hours-input w-16 tabular-nums`}
                              />
                              <span>{t("task-workspace.filter_stale_hours")}</span>
                            </label>
                          )}
                        </div>

                        {staleOnly && staleHoursInvalid && (
                          <p role="alert" className="mt-1.5 text-submeta text-red">
                            {t("task-workspace.filter_stale_invalid")}
                          </p>
                        )}
                      </div>

                      {hasAnyFilters && (
                        <div className="flex justify-end border-t border-line pt-2">
                          <Button
                            tone="quiet"
                            size="sm"
                            testId="tw-filter-reset"
                            onClick={() => {
                              handleResetFilters();
                              setFilterOpen(false);
                            }}
                          >
                            {t("task-workspace.filter_reset_all")}
                          </Button>
                        </div>
                      )}
                    </div>
                  )}
                </div>

                {/* Active filter chips appear ONLY when repository or stale filter is active */}
                {hasServerFilters && (
                  <div className="tw-active-filters" data-testid="tw-active-filters">
                    {selectedRepositoryItems.map((repo) => (
                      <button
                        key={repo.id}
                        type="button"
                        data-testid="tw-active-repo-chip"
                        data-repo-id={repo.id}
                        title={repo.label}
                        aria-label={t("task-workspace.clear_filter", { label: repo.label })}
                        onClick={() => removeRepositoryFilter(repo.id)}
                        className="tw-active-filter-chip touch-hit"
                      >
                        <Icon name="git" size={11} className="shrink-0 opacity-80" />
                        <span className="tw-active-filter-chip-label">{repo.label}</span>
                        <Icon name="x" size={10} stroke={2.4} className="shrink-0 opacity-75" />
                      </button>
                    ))}
                    {staleOnly && (
                      <button
                        type="button"
                        data-testid="tw-active-stale-chip"
                        aria-label={t("task-workspace.clear_filter", { label: t("task-workspace.filter_stale") })}
                        onClick={() => setStaleOnly(false)}
                        className="tw-active-filter-chip touch-hit"
                        data-tone="orange"
                      >
                        <Icon name="clock" size={10} className="shrink-0" />
                        <span className="tw-active-filter-chip-label">
                          {`${t("task-workspace.filter_stale")} ≥ ${staleHours}${t("task-workspace.filter_stale_hours")}`}
                        </span>
                        <Icon name="x" size={10} stroke={2.4} className="shrink-0 opacity-75" />
                      </button>
                    )}
                    {activeServerFilterCount >= 2 && (
                      <Button tone="quiet" size="sm" testId="tw-active-filters-clear-all" onClick={handleResetFilters} className="touch-hit">
                        {t("task-workspace.filter_clear_all")}
                      </Button>
                    )}
                  </div>
                )}
              </div>
            )}

            {/* Lightweight "All workspace" destination row — zero noise unless decisions or conflicts > 0 */}
            {!unavailable && (
              <div
                className="tw-all-entry-wrap"
                role="navigation"
                aria-label={t("task-workspace.scope_nav_label")}
                data-testid="tw-scope-bar"
              >
                <div
                  className="tw-all-entry"
                  data-active={!selectedId && !activeDirectionId ? "true" : "false"}
                >
                  <button
                    type="button"
                    data-testid="tw-scope-all"
                    data-active={!selectedId && !activeDirectionId ? "true" : "false"}
                    aria-current={!selectedId && !activeDirectionId ? "page" : undefined}
                    onClick={() => openWorkspaceScope("", "overview")}
                    className="tw-all-entry-main"
                  >
                    <Icon name="layers" size={14} stroke={2} className="shrink-0 text-ink-3" />
                    <span className="min-w-0 flex-1 truncate text-meta font-medium">
                      {t("task-workspace.scope_all")}
                    </span>
                    {board && globalDecisionBadgeCount === 0 && globalConflictBadgeCount === 0 && (
                      <span className="shrink-0 text-submeta text-ink-3 tabular-nums">
                        {board.counts.open_total}
                      </span>
                    )}
                  </button>

                  {globalDecisionBadgeCount > 0 && (
                    <button
                      type="button"
                      data-testid="tw-all-decisions-badge"
                      data-tone="attention"
                      aria-label={t("task-workspace.all_decisions_hint", { count: globalDecisionBadgeCount })}
                      title={t("task-workspace.all_decisions_hint", { count: globalDecisionBadgeCount })}
                      onClick={() => openWorkspaceScope("", "decisions")}
                      className="tw-entry-alert-badge touch-hit"
                    >
                      <Icon name="checklist" size={11} stroke={2.1} className="shrink-0" />
                      <span>{globalDecisionBadgeCount}</span>
                    </button>
                  )}

                  {globalConflictBadgeCount > 0 && (
                    <button
                      type="button"
                      data-testid="tw-all-conflicts-badge"
                      data-tone="orange"
                      aria-label={t("task-workspace.all_conflicts_hint", { count: globalConflictBadgeCount })}
                      title={t("task-workspace.all_conflicts_hint", { count: globalConflictBadgeCount })}
                      onClick={() => openWorkspaceScope("", "conflicts")}
                      className="tw-entry-alert-badge touch-hit"
                    >
                      <Icon name="warning" size={11} stroke={2.1} className="shrink-0" />
                      <span>{globalConflictBadgeCount}</span>
                    </button>
                  )}
                </div>
              </div>
            )}

            <div className="tw-scroll">
              {isColdLoading ? (
                <div data-testid="tw-loading">
                  <PageLoading className="h-48" />
                </div>
              ) : unavailable ? (
                <div data-testid="tw-unavailable">
                  <Empty
                    icon="layers"
                    title={t("task-workspace.unavailable_title")}
                    detail={t("task-workspace.unavailable_body")}
                    action={
                      <div className="flex flex-wrap items-center justify-center gap-2">
                        <Button tone="primary" size="sm" onClick={onSwitchToBasic}>
                          {t("task-workspace.switch_to_basic")}
                        </Button>
                        <Button tone="secondary" size="sm" icon="retry" onClick={handleRefresh}>
                          {t("task-workspace.retry")}
                        </Button>
                      </div>
                    }
                  />
                </div>
              ) : activeError && !board ? (
                <div role="alert" data-testid="tw-error">
                  <Empty
                    icon="alertCircle"
                    title={offline ? t("task-workspace.offline_title") : t("task-workspace.load_error_title")}
                    detail={offline ? t("task-workspace.offline_body") : t("task-workspace.load_error_body")}
                    action={
                      <div className="flex flex-col items-center gap-2">
                        <div className="flex flex-wrap items-center justify-center gap-2">
                          <Button tone="secondary" size="sm" icon="retry" onClick={handleRefresh}>
                            {t("task-workspace.retry")}
                          </Button>
                          <Button tone="quiet" size="sm" onClick={onSwitchToBasic}>
                            {t("task-workspace.switch_to_basic")}
                          </Button>
                          {!offline && (
                            <DisclosureButton kind="raw" open={errorOriginalOpen} onToggle={() => setErrorOriginalOpen((o) => !o)} />
                          )}
                        </div>
                        {!offline && (
                          // the error as it came (an HTTP status, the hub's words) is the second layer (3.10.1)
                          <DisclosurePanel open={errorOriginalOpen} className="w-56 text-left">
                            <ErrorDetailsText text={errorText(activeError)} />
                          </DisclosurePanel>
                        )}
                      </div>
                    }
                  />
                </div>
              ) : !hasMainContent ? (
                <div data-testid="tw-empty">
                  <Empty
                    icon="layers"
                    title={hasAnyFilters ? t("task-workspace.empty_filtered_title") : t("task-workspace.empty_title")}
                    detail={hasAnyFilters ? t("task-workspace.empty_filtered_body") : t("task-workspace.empty_body")}
                    action={
                      hasAnyFilters ? (
                        <Button tone="secondary" size="sm" onClick={handleResetFilters}>
                          {t("task-workspace.filter_reset")}
                        </Button>
                      ) : canWrite && onNewTask ? (
                        <Button tone="primary" size="sm" icon="plus" onClick={onNewTask}>
                          {t("task-workspace.new_task")}
                        </Button>
                      ) : undefined
                    }
                  />
                </div>
              ) : (
                <div className="flex flex-col gap-1.5" data-testid="tw-buckets" data-grouping={grouping}>
                  {Boolean(activeError) && (
                    // the board read before is still shown: the shared quiet failure, the error as it came folded
                    <ErrorNotice
                      role="status"
                      className="mb-1"
                      message={offline ? t("task-workspace.offline_body") : t("task-workspace.refresh_error")}
                      actions={
                        <Button tone="quiet" size="sm" icon="retry" onClick={handleRefresh}>
                          {t("task-workspace.retry")}
                        </Button>
                      }
                      details={offline ? undefined : <ErrorDetailsText text={errorText(activeError)} />}
                      detailsKind="raw"
                    />
                  )}

                  {railGroups && railGroups.active.length > 0 && (
                    <div className="mb-1 flex justify-between px-2 text-submeta font-medium text-ink-3">
                      <span>{t("task-workspace.active_directions")}</span>
                      <span className="tabular-nums">{railGroups.active.length}</span>
                    </div>
                  )}
                  {grouping === "direction" && (railGroups?.active ?? directionSections).map(renderDirection)}
                  {railGroups?.loose && renderDirection(railGroups.loose)}

                  {grouping === "status" &&
                    openStatusSections.map((group) => {
                      const key = group.key;
                      const label = bucketLabel(key);
                      const isFolded = !normalizedQuery && Boolean(foldedStatuses[key]);

                      return (
                        <section
                          key={key}
                          className="tw-dir-section"
                          data-tw-bucket={key}
                          aria-label={label}
                        >
                          <DisclosureHeader
                            className="tw-section-header"
                            open={!isFolded}
                            chevronSize={11}
                            chevronClassName="text-ink-3"
                            onToggle={() =>
                              setFoldedStatuses((prev) => ({ ...prev, [key]: !isFolded }))
                            }
                          >
                            <TaskStatusIndicator bucket={key} />
                            <span className="min-w-0 flex-1 truncate text-meta font-semibold text-ink">
                              {label}
                            </span>
                            <span className="shrink-0 text-submeta text-ink-3 tabular-nums">
                              {group.totalCount}
                            </span>
                          </DisclosureHeader>

                          <DisclosureBody open={!isFolded} lazy>
                            <div className="tw-tree-group" role="list">
                              {group.tasks.map((task) => renderTaskRow(task, { hideDirectionTag: false }))}
                            </div>
                          </DisclosureBody>
                        </section>
                      );
                    })}

                  {grouping === "project" &&
                    projectSections.map((proj) => {
                      const isFolded = !normalizedQuery && Boolean(foldedProjects[proj.key]);

                      return (
                        <section
                          key={proj.key}
                          className="tw-dir-section"
                          data-testid="tw-project-section"
                          data-project-key={proj.key}
                          aria-label={proj.label}
                        >
                          <DisclosureHeader
                            className="tw-section-header"
                            open={!isFolded}
                            chevronSize={11}
                            chevronClassName="text-ink-3"
                            onToggle={() =>
                              setFoldedProjects((prev) => ({ ...prev, [proj.key]: !isFolded }))
                            }
                          >
                            <Icon
                              name={proj.uncategorized ? "inbox" : "folder"}
                              size={12}
                              stroke={2}
                              className="shrink-0 text-ink-3"
                            />
                            <span className="min-w-0 flex-1 truncate text-meta font-semibold text-ink">
                              {proj.label}
                            </span>
                            {isFolded && proj.needsYouCount > 0 && (
                              <span className="shrink-0 text-submeta font-medium text-attention tabular-nums">
                                {t("task-workspace.direction_needs_you_compact", { count: proj.needsYouCount })}
                              </span>
                            )}
                            <span className="shrink-0 text-submeta text-ink-3 tabular-nums">
                              {proj.openCount}
                            </span>
                          </DisclosureHeader>

                          <DisclosureBody open={!isFolded} lazy>
                            <div className="tw-tree-group" role="list">
                              {proj.roots.map((node) =>
                                renderTreeNode(node, { hideDirectionTag: false, depth: 0 }),
                              )}
                            </div>
                          </DisclosureBody>
                        </section>
                      );
                    })}

                  {(Boolean(railGroups?.history.length) || showDoneFold || showCancelledFold) && (
                    <div className="tw-history-root" data-testid="tw-history-section" data-focused={railGroups ? "true" : undefined}>
                      {railGroups && railGroups.history.length > 0 && (
                        <div className="tw-history-fold">
                          <DisclosureHeader
                            testId="tw-history-directions"
                            open={pastDirectionsOpen}
                            onToggle={() => setPastDirectionsOpen((v) => !v)}
                            className="tw-history-toggle"
                            chevronSize={11}
                            chevronClassName="text-ink-3"
                          >
                            <Icon name="archive" size={12} stroke={2.2} className="shrink-0 text-ink-3" />
                            <span className="truncate">
                              {t("task-workspace.past_directions", { count: railGroups.history.length })}
                            </span>
                          </DisclosureHeader>

                          <DisclosureBody open={pastDirectionsOpen} lazy>
                            {railGroups.history.map(renderDirection)}
                          </DisclosureBody>
                        </div>
                      )}
                      {showDoneFold && (
                        <div ref={doneFoldRef} className="tw-history-fold">
                          <DisclosureHeader
                            testId="tw-done-fold"
                            open={doneOpen}
                            onToggle={() => setDoneOpen((v) => !v)}
                            className="tw-history-toggle"
                            chevronSize={11}
                            chevronClassName="text-ink-3"
                          >
                            <Icon name="check" size={12} stroke={2.2} className="shrink-0 text-ink-3" />
                            <span className="truncate">
                              {t("task-workspace.done_fold_label", { count: totalDoneCount })}
                            </span>
                          </DisclosureHeader>

                          <DisclosureBody open={doneOpen} lazy>
                            <div className="tw-history-panel" data-testid="tw-done-fold-list">
                              {(doneDirectionBuckets.length > 1 || doneDirectionFilter !== null) && (
                                <div
                                  className="tw-history-filter-bar"
                                  data-testid="tw-done-direction-filter-bar"
                                >
                                  <button
                                    type="button"
                                    data-testid="tw-done-direction-trigger"
                                    data-direction-id={doneDirectionFilter ?? "all"}
                                    data-filtered={doneDirectionFilter ? "true" : "false"}
                                    aria-label={`${t("task-workspace.done_direction_filter_label")}: ${selectedDoneDirectionLabel}`}
                                    aria-haspopup="menu"
                                    aria-expanded={Boolean(doneDirectionMenu.anchor)}
                                    title={selectedDoneDirectionLabel}
                                    onClick={doneDirectionMenu.open}
                                    className="tw-history-dir-trigger touch-hit"
                                  >
                                    <Icon
                                      name={selectedDoneDirectionUncategorized ? "inbox" : "target"}
                                      size={12}
                                      stroke={2}
                                      className="shrink-0 text-ink-3"
                                    />
                                    <span
                                      className="min-w-0 flex-1 truncate text-left"
                                      data-testid="tw-done-direction-label"
                                    >
                                      {selectedDoneDirectionLabel}
                                    </span>
                                    {selectedDoneDirectionCount !== null && (
                                      <span
                                        className="shrink-0 text-submeta text-ink-3 tabular-nums"
                                        data-testid="tw-done-direction-count"
                                      >
                                        {`· ${selectedDoneDirectionCount}`}
                                      </span>
                                    )}
                                    <Icon
                                      name="chevron"
                                      size={11}
                                      stroke={2.2}
                                      className="shrink-0 opacity-60"
                                    />
                                  </button>
                                  {doneDirectionMenu.anchor && (
                                    <Menu
                                      anchor={doneDirectionMenu.anchor}
                                      onClose={doneDirectionMenu.close}
                                      align="left"
                                      width={Math.max(264, doneDirectionMenu.anchor.offsetWidth || 264)}
                                      items={doneDirectionMenuItems}
                                    />
                                  )}
                                </div>
                              )}

                              {renderHistoryFeed({
                                status: "done",
                                feed: doneFeed,
                                items: doneDisplayItems,
                                hideDirection: Boolean(doneDirectionFilter),
                              })}
                            </div>
                          </DisclosureBody>
                        </div>
                      )}

                      {showCancelledFold && (
                        <div className="tw-history-fold">
                          <DisclosureHeader
                            testId="tw-cancelled-fold"
                            open={cancelledOpen}
                            onToggle={() => setCancelledOpen((v) => !v)}
                            className="tw-history-toggle"
                            chevronSize={11}
                            chevronClassName="text-ink-3"
                          >
                            <Icon name="x" size={12} stroke={2.2} className="shrink-0 text-ink-3" />
                            <span className="truncate">
                              {t("task-workspace.cancelled_fold_label", { count: totalCancelledCount })}
                            </span>
                          </DisclosureHeader>

                          <DisclosureBody open={cancelledOpen} lazy>
                            <div className="tw-history-panel" data-testid="tw-cancelled-fold-list">
                              {renderHistoryFeed({
                                status: "cancelled",
                                feed: cancelledFeed,
                                items: cancelledDisplayItems,
                                hideDirection: false,
                              })}
                            </div>
                          </DisclosureBody>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )}
            </div>
            </div>
          </section>
        )}

        {showDesktopSplitter && (
          <TreePaneSplitter
            value={splitPane.width}
            min={splitPane.min}
            max={splitPane.max}
            onResize={splitPane.setWidth}
            onCommit={splitPane.commitWidth}
            onReset={splitPane.resetWidth}
            label={t("task-workspace.resize_label")}
            title={t("task-workspace.resize_title")}
            controls={splitPaneId}
            className="tasks-split-splitter"
          />
        )}

        {showRightPane && rightPaneElement}
      </div>
    </div>
  );
}
