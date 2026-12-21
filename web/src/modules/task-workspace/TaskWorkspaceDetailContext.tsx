// Native Task Workspace detail integration (`tasks.detail` slot, #19908 P4-6 / P4-14b / P4-19c).
// Mounted at Tier 5 (bottom of TaskDetailView, right before audit/timeline):
// - Contributes clickable Direction › Parent breadcrumb + subtask progress to TaskDetailView's sticky header.
// - Contributes bound repositories to TaskDetailView's Tier-2 External Sources section (zero duplicate rows).
// - Consumes P4-14a `hierarchy.parent` and `hierarchy.child_items` directly (zero N+1 requests).
// - Renders a single unified bottom "Relations & orchestration" module with SegmentedTrack tabs:
//   Hierarchy (default active: Direction -> Parent -> Current -> Subtasks + quick-add) | Split | Merge | Causal trace.
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import type { TaskDetailSlotProps } from "../../core/module-host";
import {
  createTask,
  getCachedTaskDetail,
  getCachedTaskList,
  isTerminalTaskPhase,
  parseCoreTaskPhase,
  taskManagerID,
  taskPhaseTone,
  type TaskCreateRetry,
  type TaskSummary,
} from "../../features/tasks";
import { t } from "../../i18n";
import { credentialOwner, errorText, subscribeCredentialOwner } from "../../lib/api";
import { composing } from "../../lib/send-history";
import type { TodoBoardProjection } from "../../lib/todo-board-wire";
import { safeWebURL } from "../../lib/format";
import { sameManager } from "../../lib/manager-choice";
import { useStore } from "../../lib/store";
import { cx, Dialog, IconButton, Spinner, toast } from "../../ui/atoms";
import { DisclosureBody, DisclosureHeader } from "../../ui/DisclosureSection";
import { Icon } from "../../ui/icons";
import { When } from "../../ui/When";
import {
  useTaskDetailHeaderBridge,
  type TaskDetailBreadcrumbData,
  type TaskDetailTool,
} from "../../views/tasks/TaskDetailHeaderContext";
import {
  fetchWorkspaceBoard,
  fetchWorkspaceDirections,
  fetchWorkspaceHierarchy,
  fetchWorkspaceRepositories,
  getCachedWorkspaceSnapshot,
  isWorkspaceModuleUnavailableError,
  resolveTaskWorkspaceContext,
  setWorkspaceTaskParent,
  type WorkspaceDirectionItem,
  type WorkspaceHierarchy,
  type WorkspaceRepositoryItem,
} from "./api";
import { TaskWorkspaceOrchestration, type OrchestrationTool, type CandidateTaskOption } from "./TaskWorkspaceOrchestration";
import { useTaskTitleHydration } from "./useTaskTitleHydration";
import { useWorkspaceScope } from "./WorkspaceScopeContext";

interface SubtaskRowData {
  id: string;
  manager?: string;
  title: string;
  phase?: string;
  updatedAt?: string;
  terminal: boolean;
}

function subtaskPhaseLabel(phase?: string): string {
  if (!phase) return "";
  const parsed = parseCoreTaskPhase(phase);
  if (typeof parsed === "string") return t(`tasks-core.phase_${parsed}`);
  return "";
}

export function TaskWorkspaceDetailContext({
  taskId,
  manager,
  detail,
  canWrite,
  onOpenTask,
  onMutated,
}: TaskDetailSlotProps) {
  const owner = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const headerBridge = useTaskDetailHeaderBridge();
  const setTools = headerBridge?.setTools;
  const [tool, setTool] = useState<OrchestrationTool | null>(null);
  const workspaceScope = useWorkspaceScope();
  const initialSnap = getCachedWorkspaceSnapshot(owner, manager);

  const [board, setBoard] = useState<TodoBoardProjection | null>(() => initialSnap?.board ?? null);
  const [directions, setDirections] = useState<WorkspaceDirectionItem[]>(() => initialSnap?.directions ?? []);
  const [repositories, setRepositories] = useState<WorkspaceRepositoryItem[]>(() => initialSnap?.repositories ?? []);
  const [hierarchy, setHierarchy] = useState<WorkspaceHierarchy | null>(null);
  const [moduleUnavailable, setModuleUnavailable] = useState(false);
  const [doneOverride, setDoneOverride] = useState<{ taskId: string; open: boolean } | null>(null);
  const [quickAddOpen, setQuickAddOpen] = useState(false);
  const [quickAddTitle, setQuickAddTitle] = useState("");
  const [quickAddBusy, setQuickAddBusy] = useState(false);
  const quickAddInputRef = useRef<HTMLInputElement>(null);
  const quickAddRetry = useRef<TaskCreateRetry>({});

  useEffect(() => {
    const ac = new AbortController();
    const snap = getCachedWorkspaceSnapshot(owner, manager);
    setBoard(snap?.board ?? null);
    setDirections(snap?.directions ?? []);
    setRepositories(snap?.repositories ?? []);
    setHierarchy(null);
    setModuleUnavailable(false);
    setTool(null);
    setQuickAddOpen(false);
    setQuickAddTitle("");

    if (!snap?.board) {
      fetchWorkspaceBoard({ manager, signal: ac.signal, owner })
        .then((next) => {
          if (!ac.signal.aborted && credentialOwner() === owner) setBoard(next);
        })
        .catch((err) => {
          if (!ac.signal.aborted && credentialOwner() === owner && isWorkspaceModuleUnavailableError(err)) {
            setModuleUnavailable(true);
          }
        });
    }
    if (!snap?.directions) {
      fetchWorkspaceDirections({ manager, signal: ac.signal, owner })
        .then((list) => {
          if (!ac.signal.aborted && credentialOwner() === owner) setDirections(list);
        })
        .catch(() => {});
    }
    if (!snap?.repositories) {
      fetchWorkspaceRepositories({ manager, signal: ac.signal, owner })
        .then((list) => {
          if (!ac.signal.aborted && credentialOwner() === owner) setRepositories(list);
        })
        .catch(() => {});
    }
    fetchWorkspaceHierarchy(taskId, { manager, signal: ac.signal, owner })
      .then((h) => {
        if (!ac.signal.aborted && credentialOwner() === owner) setHierarchy(h);
      })
      .catch((err) => {
        if (!ac.signal.aborted && credentialOwner() === owner && isWorkspaceModuleUnavailableError(err)) {
          setModuleUnavailable(true);
        }
      });

    return () => ac.abort();
  }, [taskId, manager, owner]);

  const context = useMemo(
    () => resolveTaskWorkspaceContext(taskId, board, directions, repositories),
    [taskId, board, directions, repositories],
  );

  const parentId = hierarchy?.part_of?.trim() || hierarchy?.parent?.id?.trim() || "";
  const hasRichChildItems = Array.isArray(hierarchy?.child_items);
  const childIds = useMemo(() => hierarchy?.children ?? [], [hierarchy]);

  // Index P4-14a summaries directly so we resolve titles in O(1) with ZERO N+1 HTTP calls.
  const summaryById = useMemo(() => {
    const map = new Map<string, TaskSummary>();
    if (hierarchy?.parent?.id) {
      map.set(hierarchy.parent.id, hierarchy.parent);
    }
    for (const item of hierarchy?.child_items ?? []) {
      if (item.id) map.set(item.id, item);
    }
    return map;
  }, [hierarchy]);

  // Graceful fallback hydration ONLY when an older Hub omits `parent` or `child_items`.
  const fallbackHydrateIds = useMemo(() => {
    const ids: string[] = [];
    if (parentId && !hierarchy?.parent?.title?.trim() && !context?.parentTitle?.trim()) {
      ids.push(parentId);
    }
    if (!hasRichChildItems && childIds.length > 0) {
      for (const cid of childIds) ids.push(cid);
    }
    return ids;
  }, [parentId, hierarchy?.parent?.title, context?.parentTitle, hasRichChildItems, childIds]);

  const { resolveTaskTitle: hydrateFallbackTitle } = useTaskTitleHydration({
    taskIds: fallbackHydrateIds,
    manager,
    owner,
    knownTasks: summaryById,
  });

  const resolveTaskTitle = useCallback(
    (id: string, fallback?: string): string => {
      const fromSummary = summaryById.get(id)?.title?.trim();
      if (fromSummary) return fromSummary;
      return hydrateFallbackTitle(id, fallback);
    },
    [summaryById, hydrateFallbackTitle],
  );

  // Partition subtasks into active (open) vs terminal (done/cancelled) using P4-14a child_items
  // or gracefully falling back to legacy children IDs when connected to an older Hub.
  const { openChildren, doneChildren, needsYouChildren } = useMemo(() => {
    const openList: SubtaskRowData[] = [];
    const doneList: SubtaskRowData[] = [];
    let needsYou = 0;

    if (hasRichChildItems) {
      for (const item of hierarchy?.child_items ?? []) {
        const terminal = isTerminalTaskPhase(item.phase);
        if (!terminal && parseCoreTaskPhase(item.phase) === "needs_you") needsYou++;
        const row: SubtaskRowData = {
          id: item.id,
          manager: item.manager || manager,
          title: item.title?.trim() || item.id,
          phase: item.phase,
          updatedAt: item.updated_at,
          terminal,
        };
        if (terminal) doneList.push(row);
        else openList.push(row);
      }
    } else if (childIds.length > 0) {
      const scopedCached = new Map<string, TaskSummary>(
        (getCachedTaskList(manager)?.tasks ?? []).map((item) => [item.id, item] as const),
      );
      for (const cid of childIds) {
        const cachedSummary = scopedCached.get(cid);
        const cachedDetail = getCachedTaskDetail(manager, cid)?.detail.task;
        const phase = cachedSummary?.phase ?? cachedDetail?.phase;
        const terminal = Boolean(phase && isTerminalTaskPhase(phase));
        if (!terminal && phase && parseCoreTaskPhase(phase) === "needs_you") needsYou++;
        const row: SubtaskRowData = {
          id: cid,
          manager: cachedSummary?.manager || cachedDetail?.manager || manager,
          title: resolveTaskTitle(cid),
          phase,
          updatedAt: cachedSummary?.updated_at ?? cachedDetail?.updated_at,
          terminal,
        };
        if (terminal) doneList.push(row);
        else openList.push(row);
      }
    }
    return { openChildren: openList, doneChildren: doneList, needsYouChildren: needsYou };
  }, [hasRichChildItems, hierarchy?.child_items, childIds, manager, resolveTaskTitle]);

  const totalChildren = openChildren.length + doneChildren.length;
  // Exact todos_v2 collapse rule (TodoDetailHierarchy.tsx): expand completed subtasks by default
  // ONLY when there are no open children and at most 3 completed children; otherwise fold them.
  const defaultDoneOpen = openChildren.length === 0 && doneChildren.length <= 3;
  const doneOpen = doneOverride?.taskId === taskId ? doneOverride.open : defaultDoneOpen;

  const parentLabel =
    hierarchy?.parent?.title?.trim() ||
    context?.parentTitle?.trim() ||
    (parentId ? resolveTaskTitle(parentId) : "");

  const onOpenTaskRef = useRef(onOpenTask);
  onOpenTaskRef.current = onOpenTask;
  const openScopeRef = useRef(workspaceScope?.openWorkspaceScope);
  openScopeRef.current = workspaceScope?.openWorkspaceScope;
  const hasWorkspaceScope = Boolean(workspaceScope);
  const directionId = context?.direction?.id;
  const directionLabel = context?.direction?.label;
  const parentMgr = hierarchy?.parent?.manager || manager;
  const summaryDone = totalChildren > 0 ? doneChildren.length : (context?.childSummary?.done ?? 0);
  const summaryTotal = totalChildren > 0 ? totalChildren : (context?.childSummary?.total ?? 0);
  const summaryNeedsYou = totalChildren > 0 ? needsYouChildren : (context?.childSummary?.needs_you ?? 0);

  // Sync Direction › Parent › Subtask progress into TaskDetailView's sticky top bar breadcrumb.
  useEffect(() => {
    if (!headerBridge) return;
    const data: TaskDetailBreadcrumbData = {};
    if (directionId && directionLabel) {
      data.direction = {
        id: directionId,
        label: directionLabel,
        ...(hasWorkspaceScope ? { onOpen: () => openScopeRef.current?.(directionId) } : {}),
      };
    }
    if (parentId) {
      data.parent = {
        id: parentId,
        title: parentLabel || parentId,
        onOpen: () => onOpenTaskRef.current(parentId, parentMgr),
      };
    }
    if (summaryTotal > 0) {
      data.childProgress = {
        done: summaryDone,
        total: summaryTotal,
        ...(summaryNeedsYou > 0 ? { needsYou: summaryNeedsYou } : {}),
      };
    }

    if (data.direction || data.parent || data.childProgress) {
      headerBridge.setBreadcrumb(data);
    } else {
      headerBridge.setBreadcrumb(null);
    }
    return () => headerBridge.setBreadcrumb(null);
  }, [
    headerBridge,
    directionId,
    directionLabel,
    hasWorkspaceScope,
    parentId,
    parentLabel,
    parentMgr,
    summaryDone,
    summaryTotal,
    summaryNeedsYou,
  ]);

  // Sync workspace-bound repositories into Tier 2 External Sources so they merge into repo cards
  // without rendering a redundant isolated "Repositories" row.
  const boundRepos = context?.repositories;
  useEffect(() => {
    if (!headerBridge?.setRepositories) return;
    headerBridge.setRepositories(boundRepos ?? []);
    return () => headerBridge.setRepositories?.([]);
  }, [headerBridge, boundRepos]);

  const candidateTasks = useMemo<CandidateTaskOption[]>(() => {
    const map = new Map<string, CandidateTaskOption>();
    for (const item of getCachedTaskList(manager)?.tasks ?? []) {
      map.set(item.id, { id: item.id, title: item.title });
    }
    for (const item of getCachedTaskList(undefined)?.tasks ?? []) {
      if (!map.has(item.id)) map.set(item.id, { id: item.id, title: item.title });
    }
    for (const [id, summary] of summaryById) {
      if (!map.has(id)) map.set(id, { id, title: summary.title });
    }
    for (const group of board?.status_groups ?? []) {
      for (const entry of group.entries) {
        if (!map.has(entry.todo_id)) {
          map.set(entry.todo_id, { id: entry.todo_id, title: resolveTaskTitle(entry.todo_id) });
        }
      }
    }
    return [...map.values()];
  }, [manager, board, summaryById, resolveTaskTitle]);

  const hasContext = Boolean(
    context?.direction ||
      context?.projectLabel ||
      (context?.repositories.length ?? 0) > 0 ||
      parentId ||
      totalChildren > 0 ||
      context?.parentTitle ||
      context?.childSummary,
  );

  const openQuickAddSubtask = () => {
    setQuickAddOpen(true);
    setQuickAddTitle("");
    requestAnimationFrame(() => quickAddInputRef.current?.focus());
  };

  const closeQuickAddSubtask = () => {
    setQuickAddOpen(false);
    setQuickAddTitle("");
  };

  const submitQuickAddSubtask = async () => {
    const title = quickAddTitle.trim();
    if (!title || quickAddBusy || !canWrite) return;
    setQuickAddBusy(true);
    try {
      const created = await createTask({ title }, manager, undefined, quickAddRetry.current);
      const childId = created.task.id;
      const childMgr = created.task.manager || manager;

      try {
        await setWorkspaceTaskParent(childId, taskId, { manager: childMgr, owner });
      } catch (err) {
        toast(t("task-workspace.subtask_quick_link_failed", { error: errorText(err) }), "error");
        onMutated();
        return;
      }

      const newSummary: TaskSummary = {
        id: childId,
        manager: childMgr ? taskManagerID(childMgr) : detail.task.manager,
        title: created.task.title || title,
        phase: "idle",
        updated_at: created.task.updated_at || new Date().toISOString(),
      };

      setHierarchy((prev) => {
        const base: WorkspaceHierarchy = prev ?? {
          task_id: taskId,
          part_of: "",
          children: [],
          child_items: [],
        };
        const nextChildren = base.children.includes(childId)
          ? base.children
          : [...base.children, childId];
        const existingItems = Array.isArray(base.child_items) ? base.child_items : undefined;
        const nextChildItems = existingItems
          ? existingItems.some((item) => item.id === childId)
            ? existingItems
            : [...existingItems, newSummary]
          : undefined;
        return {
          ...base,
          children: nextChildren,
          ...(nextChildItems ? { child_items: nextChildItems } : {}),
        };
      });

      setQuickAddTitle("");
      toast(t("task-workspace.subtask_quick_created"), "ok");
      onMutated();

      // Re-fetch authoritative hierarchy in the background.
      fetchWorkspaceHierarchy(taskId, { manager, owner })
        .then((fresh) => {
          if (credentialOwner() === owner) setHierarchy(fresh);
        })
        .catch(() => {});

      requestAnimationFrame(() => quickAddInputRef.current?.focus());
    } catch (err) {
      toast(t("task-workspace.subtask_quick_create_failed", { error: errorText(err) }), "error");
    } finally {
      setQuickAddBusy(false);
    }
  };

  // Only show a subtle KB project tag when explicitly bound to a distinct KB project
  // whose label differs from the direction label (ignoring case & whitespace).
  const explicitProjectLabel = useMemo(() => {
    const raw = context?.projectLabel?.trim();
    if (!raw) return undefined;
    const dirLabel = context?.direction?.label?.trim();
    if (dirLabel && raw.toLowerCase() === dirLabel.toLowerCase()) return undefined;
    const matchedGroup = (board?.project_groups ?? []).find((pg) =>
      pg.todo_ids.includes(taskId as never),
    );
    if (matchedGroup && !matchedGroup.project?.trim()) return undefined;
    return raw;
  }, [context?.projectLabel, context?.direction?.label, board?.project_groups, taskId]);

  const available = !moduleUnavailable && !!(hierarchy || board || hasContext);
  const labels = {
    split: t("task-workspace.detail_split"), merge: t("task-workspace.detail_merge"),
    hierarchy: t("task-workspace.detail_reparent"), trace: t("task-workspace.orch_trace"),
  };
  useEffect(() => {
    if (!setTools || !available) return;
    const items: TaskDetailTool[] = [];
    if (canWrite) {
      items.push(
        { placementId: "core/tasks.split", label: labels.split, icon: "branch", onSelect: () => setTool("split") },
        { placementId: "core/tasks.merge", label: labels.merge, icon: "merge", onSelect: () => setTool("merge") },
        { placementId: "core/tasks.parent", label: labels.hierarchy, icon: "layers", onSelect: () => setTool("hierarchy") },
      );
      if (!totalChildren) items.push({ placementId: "core/tasks.subtask", label: t("task-workspace.subtask_quick_add"), icon: "plus", onSelect: openQuickAddSubtask });
    }
    items.push({ placementId: "core/tasks.trace", label: labels.trace, icon: "git", onSelect: () => setTool("trace") });
    setTools(items);
    return () => setTools([]);
  }, [setTools, available, canWrite, totalChildren, taskId, manager]);

  // Stay completely absent when this Manager does not serve task-workspace routes (404).
  if (moduleUnavailable && !hasContext) return null;
  if (!hasContext && !hierarchy && !board) return null;

  const renderSubtaskRow = (child: SubtaskRowData) => {
    const parsed = child.phase ? parseCoreTaskPhase(child.phase) : undefined;
    const tone = child.phase ? taskPhaseTone(child.phase) : "muted";
    const statusText = !child.terminal ? subtaskPhaseLabel(child.phase) : "";
    return (
      <button
        key={child.id}
        type="button"
        data-testid="tw-detail-subtask-row"
        data-subtask-id={child.id}
        data-terminal={child.terminal ? "true" : "false"}
        onClick={() => onOpenTask(child.id, child.manager || manager)}
        className="tw-subtask-row"
      >
        {child.terminal ? (
          <Icon
            name={parsed === "cancelled" ? "x" : "check"}
            size={12}
            stroke={2.4}
            className={cx("shrink-0", parsed === "cancelled" ? "text-ink-3" : "text-green")}
          />
        ) : (
          <span
            className="tasks-core-status-dot"
            data-tone={tone}
            data-phase={typeof parsed === "string" ? parsed : "unknown"}
            aria-hidden="true"
          />
        )}
        <span
          className={cx(
            "min-w-0 flex-1 truncate text-meta",
            child.terminal ? "text-ink-3 line-through" : "font-medium text-ink",
          )}
          title={child.title}
        >
          {child.title}
        </span>
        {statusText && (
          <span className="shrink-0 text-submeta whitespace-nowrap text-ink-3">{statusText}</span>
        )}
        {child.updatedAt && <When at={child.updatedAt} className="shrink-0 text-submeta whitespace-nowrap text-ink-3" />}
        <Icon name="chevronRight" size={12} stroke={2} className="shrink-0 text-ink-3" />
      </button>
    );
  };

  const quickAdd = canWrite && !moduleUnavailable && (
        quickAddOpen ? (
          <div className="tw-subtask-quick-box" data-testid="tw-subtask-quick-add-box">
            <Icon name="plus" size={13} stroke={2.1} className="shrink-0 text-ink-3" />
            <input
              ref={quickAddInputRef}
              type="text"
              value={quickAddTitle}
              disabled={quickAddBusy}
              data-testid="tw-subtask-quick-add-input"
              aria-label={t("task-workspace.subtask_quick_add")}
              placeholder={t("task-workspace.subtask_quick_add_placeholder")}
              onChange={(e) => setQuickAddTitle(e.target.value)}
              onKeyDown={(e) => {
                if (composing(e.nativeEvent)) return;
                if (e.key === "Enter") {
                  e.preventDefault();
                  void submitQuickAddSubtask();
                } else if (e.key === "Escape") {
                  e.preventDefault();
                  e.stopPropagation();
                  closeQuickAddSubtask();
                }
              }}
              className="tw-subtask-quick-input"
            />
            {quickAddBusy ? (
              <Spinner size={12} />
            ) : (
              <div className="flex shrink-0 items-center gap-0.5">
                <IconButton
                  icon="enter"
                  size={24}
                  iconSize={12}
                  label={t("task-workspace.subtask_quick_add")}
                  disabled={!quickAddTitle.trim()}
                  onClick={() => void submitQuickAddSubtask()}
                />
                <IconButton
                  icon="x"
                  size={24}
                  iconSize={12}
                  label={t("task-workspace.cancel")}
                  onClick={closeQuickAddSubtask}
                />
              </div>
            )}
          </div>
        ) : (
          <button
            type="button"
            data-testid="tw-subtask-quick-add-trigger"
            onClick={openQuickAddSubtask}
            className="tw-subtask-quick-trigger"
          >
            <Icon name="plus" size={13} stroke={2.1} className="shrink-0" />
            <span>{t("task-workspace.subtask_quick_add")}</span>
          </button>
        )
      );

  const subtasksBranch = (
    <div className="tw-hierarchy-subtasks" data-testid="tw-detail-children">
      {openChildren.length > 0 && (
        <div className="flex flex-col gap-1.5" data-testid="tw-detail-children-open-list">
          {openChildren.map(renderSubtaskRow)}
        </div>
      )}

      {doneChildren.length > 0 && (
        <div className={cx(openChildren.length > 0 && "pt-0.5")}>
          <DisclosureHeader
            testId="tw-detail-children-done-toggle"
            open={doneOpen}
            onToggle={() => setDoneOverride({ taskId, open: !doneOpen })}
            className="tw-subtask-done-toggle"
            chevronSize={11}
          >
            <span className="truncate tabular-nums">
              {t("task-workspace.detail_subtasks_done_toggle", { count: doneChildren.length })}
            </span>
          </DisclosureHeader>
          <DisclosureBody open={doneOpen} lazy>
            <div data-testid="tw-detail-children-done-list" className="mt-1.5 flex flex-col gap-1.5">
              {doneChildren.map(renderSubtaskRow)}
            </div>
          </DisclosureBody>
        </div>
      )}

      {quickAdd}
    </div>
  );

  const orchestration = (
      <TaskWorkspaceOrchestration
        standalone={setTools ? tool ?? undefined : undefined}
        taskId={taskId}
        manager={manager}
        owner={owner}
        detail={detail}
        canWrite={canWrite}
        hierarchy={hierarchy}
        candidateTasks={candidateTasks}
        direction={
          context?.direction
            ? {
                id: context.direction.id,
                label: context.direction.label,
                ...(hasWorkspaceScope ? { onOpen: () => openScopeRef.current?.(context.direction!.id) } : {}),
              }
            : undefined
        }
        explicitProjectLabel={explicitProjectLabel}
        parentFallbackTitle={context?.parentTitle}
        subtaskSummary={
          summaryTotal > 0 ? { done: summaryDone, total: summaryTotal } : undefined
        }
        subtasksBranch={subtasksBranch}
        resolveTitle={resolveTaskTitle}
        onOpenTask={onOpenTask}
        onHierarchyChanged={setHierarchy}
        onMutated={onMutated}
      />
  );

  if (setTools) return <>
    {totalChildren > 0 ? (
      <section className="task-overview-panel task-children" data-testid="tw-detail-children">
        <div className="tasks-core-section-heading flex-wrap">
          <span>{t("task-workspace.detail_children")}</span>
          <span className="text-meta font-normal text-ink-2 tabular-nums">{t("task-workspace.detail_completed", { done: summaryDone, total: summaryTotal })}</span>
          {quickAdd}
        </div>
        <div className="task-child-progress" aria-hidden>
          {[...doneChildren, ...openChildren].map(child => <span key={child.id} data-done={child.terminal} />)}
        </div>
        {[...doneChildren, ...openChildren].map(child => (
          <Subtask key={child.id} child={child} manager={child.manager || manager} onOpen={onOpenTask} />
        ))}
      </section>
    ) : quickAddOpen && <Dialog open title={t("task-workspace.subtask_quick_add")} onClose={closeQuickAddSubtask}>{quickAdd}</Dialog>}
    {tool && <Dialog open title={labels[tool]} width={620} onClose={() => setTool(null)}>{orchestration}</Dialog>}
  </>;
  return (
    <section className="tasks-core-section tw-detail-native" data-testid="task-workspace-detail-context" data-workspace-detail-anchor="p4-7">
      {orchestration}
    </section>
  );
}

// Hierarchy summaries have no links. Use the manager's existing task and to-do projections,
// including closed work, without fetching a separate detail page for every child.
function Subtask({ child, manager, onOpen }: {
  child: SubtaskRowData; manager: string; onOpen: TaskDetailSlotProps["onOpenTask"];
}) {
  const todo = useStore(({ todos, olderClosedTodos }) => {
    const matches = (row: { id: string; manager?: string }) => row.id === child.id && sameManager(row.manager, manager);
    return todos.find(matches) ?? olderClosedTodos.find(matches);
  });
  const link = getCachedTaskDetail(manager, child.id)?.detail.links?.find(item => item.role === "delivery");
  const url = safeWebURL(todo?.pr_url || link?.url || "");
  const number = url?.match(/\/(?:pull|merge_requests)\/(\d+)/)?.[1];
  const state = todo?.pr_status?.state ?? link?.delivery_state;
  const status = state === "merged" ? t("tasks-core.link_state_merged") : state === "open" ? t("tasks-core.link_state_open")
    : state === "closed" ? t("tasks-core.link_state_closed") : "";
  return (
    <div className="task-child" data-testid="tw-detail-subtask-row" data-subtask-id={child.id}>
      <button type="button" onClick={() => onOpen(child.id, manager)} className="task-child-open">
        <Icon name={child.terminal ? (child.phase === "cancelled" ? "x" : "check") : "clock"} size={16}
          className={child.phase === "done" ? "text-green" : "text-accent-ink"} />
        <span>{child.title}</span>
        <span className="text-meta text-ink-2">{subtaskPhaseLabel(child.phase)}</span>
      </button>
      {(url || link) && <div className="task-child-link">
        {url ? <a href={url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-1 text-accent-ink hover:underline">
          {number ? `${url.includes("/merge_requests/") ? t("tasks-core.link_kind_mr") : t("tasks-core.link_kind_pr")} #${number}` : link?.label || url}
          <Icon name="external" size={12} />
        </a> : link?.label || link?.external_ref}
        {status}
      </div>}
    </div>
  );
}
