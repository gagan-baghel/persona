// Lightweight in-memory cache and pure helpers for Core Task Kernel views (#19908).
// Never stores or requests workspace `board` projections. Keyed by (manager, id)
// and cleared automatically whenever auth credentials change.

import { onCredentialChange } from "../../lib/api";
import { defaultManager } from "../../lib/manager-choice";
import type {
  CoreTaskPhase,
  CoreTaskWait,
  TaskDetailsResponse,
  TaskListCounts,
  TaskSummary,
  TaskTimeline,
  TaskWritten,
} from "./types";
import { parseCoreTaskPhase, parseTaskWaitKind } from "./types";

export type TaskListFilter = "active" | "needs_you" | "done";
export type TaskListApiFilter = "active" | "needs_you" | "closed";

/** Maps a Core Tasks UI tab filter to the `/api/v1/tasks?filter=` query value. */
export function taskListApiFilter(filter: TaskListFilter): TaskListApiFilter {
  return filter === "done" ? "closed" : filter;
}

function normalizeListFilter(filter?: TaskListFilter | TaskListApiFilter): TaskListApiFilter | "" {
  if (!filter) return "";
  return filter === "done" ? "closed" : filter;
}

function scopeManagerOf(scopeKey: string): string {
  const sep = scopeKey.indexOf("\u0000");
  return sep >= 0 ? scopeKey.slice(0, sep) : scopeKey;
}

export interface TaskListCacheEntry {
  tasks: TaskSummary[];
  counts: TaskListCounts;
  nextCursor?: string;
  etag?: string;
  revision?: string;
  fetchedAt: number;
}

export interface TaskDetailCacheEntry {
  detail: TaskDetailsResponse;
  timeline?: TaskTimeline;
  fetchedAt: number;
}

const listCache = new Map<string, TaskListCacheEntry>();
const detailCache = new Map<string, TaskDetailCacheEntry>();
const listeners = new Set<() => void>();

function notify() {
  listeners.forEach((l) => l());
}

/** Composite identity key for one task across managers. */
export function taskCompositeKey(manager: string | undefined, id: string): string {
  return `${manager || defaultManager()}\u0000${id}`;
}

const SEARCH_MARK = "\u0000q\u0000";

/**
 * Scope key for a manager + filter flat list cache ("" = merged default scope). A search on the managers (#25604) is a
 * list of its own: its pages never mix with the whole list's.
 */
export function listScopeKey(manager?: string, filter?: TaskListFilter | TaskListApiFilter, search?: string): string {
  const m = manager?.trim() || "";
  const f = normalizeListFilter(filter);
  const base = f ? `${m}\u0000${f}` : m;
  const words = search?.trim();
  return words ? `${base}${SEARCH_MARK}${words}` : base;
}

export function subscribeTaskCache(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function getCachedTaskList(
  manager?: string,
  filter?: TaskListFilter | TaskListApiFilter,
  search?: string,
): TaskListCacheEntry | undefined {
  if (filter !== undefined) {
    return listCache.get(listScopeKey(manager, filter, search));
  }
  const exact = listCache.get(listScopeKey(manager));
  if (exact) return exact;
  const active = listCache.get(listScopeKey(manager, "active"));
  if (active) return active;
  const targetManager = manager?.trim() || "";
  for (const [scopeKey, entry] of listCache) {
    if (scopeManagerOf(scopeKey) === targetManager && !scopeKey.includes(SEARCH_MARK)) return entry;
  }
  return undefined;
}

/** Returns the most recently fetched task counts across any cached tab for a manager scope. */
export function getCachedTaskCounts(manager?: string): TaskListCounts | undefined {
  const targetManager = manager?.trim() || "";
  let latest: TaskListCacheEntry | undefined;
  for (const [scopeKey, entry] of listCache) {
    if (scopeManagerOf(scopeKey) !== targetManager) continue;
    if (!latest || entry.fetchedAt > latest.fetchedAt) latest = entry;
  }
  return latest?.counts;
}

export function setCachedTaskList(
  manager: string | undefined,
  entry: TaskListCacheEntry,
  mode: "replace" | "append" = "replace",
  filter?: TaskListFilter | TaskListApiFilter,
  search?: string,
): TaskListCacheEntry {
  const key = listScopeKey(manager, filter, search);
  let next = entry;
  if (mode === "append") {
    const prev = listCache.get(key);
    if (prev) {
      const seen = new Set(prev.tasks.map((item) => taskCompositeKey(item.manager, item.id)));
      const merged = [...prev.tasks];
      for (const row of entry.tasks) {
        const rk = taskCompositeKey(row.manager, row.id);
        if (!seen.has(rk)) {
          seen.add(rk);
          merged.push(row);
        }
      }
      next = {
        ...entry,
        tasks: merged,
        // Keep the first page's ETag/revision for revalidation, update cursor to latest page.
        etag: prev.etag ?? entry.etag,
        revision: entry.revision ?? prev.revision,
      };
    }
  }
  listCache.set(key, next);
  notify();
  return next;
}

/**
 * Invalidates cached task lists for one manager scope so switching tabs never shows stale pages.
 * When `keepFilter` is passed, that tab retains its visible rows (avoiding a loading flash) while
 * clearing its ETag so the immediate refresh fetches fresh data; all other filters for the same
 * manager are evicted.
 */
export function invalidateCachedTaskLists(
  manager?: string,
  keepFilter?: TaskListFilter | TaskListApiFilter,
): void {
  const targetManager = manager?.trim() || "";
  const keepKey = keepFilter !== undefined ? listScopeKey(manager, keepFilter) : undefined;
  let changed = false;
  for (const [scopeKey, entry] of [...listCache.entries()]) {
    if (scopeManagerOf(scopeKey) !== targetManager) continue;
    if (keepKey && scopeKey === keepKey) {
      if (entry.etag !== undefined) {
        listCache.set(scopeKey, { ...entry, etag: undefined });
        changed = true;
      }
    } else {
      listCache.delete(scopeKey);
      changed = true;
    }
  }
  if (changed) notify();
}

export function getCachedTaskDetail(manager: string | undefined, id: string): TaskDetailCacheEntry | undefined {
  return detailCache.get(taskCompositeKey(manager, id));
}

export function setCachedTaskDetail(
  manager: string | undefined,
  id: string,
  detail: TaskDetailsResponse,
  timeline?: TaskTimeline,
): TaskDetailCacheEntry {
  const effectiveManager = detail.task.manager || manager || defaultManager();
  const key = taskCompositeKey(effectiveManager, id);
  const prev = detailCache.get(key);
  const entry: TaskDetailCacheEntry = {
    detail,
    timeline: timeline ?? prev?.timeline,
    fetchedAt: Date.now(),
  };
  detailCache.set(key, entry);
  // Keep any matching summary row in sync with fresh title/phase/wait/updated_at.
  for (const [scopeKey, cachedList] of listCache) {
    const idx = cachedList.tasks.findIndex((row) => taskCompositeKey(row.manager, row.id) === key);
    if (idx >= 0) {
      const updatedTasks = cachedList.tasks.slice();
      updatedTasks[idx] = {
        id: detail.task.id,
        manager: detail.task.manager,
        title: detail.task.title,
        phase: detail.task.phase,
        updated_at: detail.task.updated_at,
        ...(detail.task.wait ? { wait: detail.task.wait } : {}),
      };
      listCache.set(scopeKey, { ...cachedList, tasks: updatedTasks });
    }
  }
  notify();
  return entry;
}

export function setCachedTaskTimeline(manager: string | undefined, id: string, timeline: TaskTimeline): void {
  const key = taskCompositeKey(manager, id);
  const prev = detailCache.get(key);
  if (!prev) return;
  detailCache.set(key, { ...prev, timeline });
  notify();
}

export function applyTaskWrittenToCache(written: TaskWritten): void {
  const key = taskCompositeKey(written.manager, written.id);
  const prevDetail = detailCache.get(key);
  if (prevDetail) {
    const isDone = Boolean(written.done_at);
    const nextPhase: CoreTaskPhase = isDone
      ? (prevDetail.detail.task.phase === "cancelled" ? "cancelled" : "done")
      : (prevDetail.detail.task.phase === "done" || prevDetail.detail.task.phase === "cancelled" ? "idle" : prevDetail.detail.task.phase);
    detailCache.set(key, {
      ...prevDetail,
      detail: {
        ...prevDetail.detail,
        task: {
          ...prevDetail.detail.task,
          title: written.title,
          notes: written.notes,
          updated_at: written.updated_at,
          done_at: written.done_at ?? null,
          reopened_at: written.reopened_at ?? null,
          seen_at: written.seen_at ?? null,
          quiet: written.quiet,
          phase: nextPhase,
          ...(written.external_run !== undefined ? { external_run: written.external_run } : {}),
        },
      },
    });
  }
  let terminalChanged = false;
  for (const [scopeKey, cachedList] of listCache) {
    const idx = cachedList.tasks.findIndex((row) => taskCompositeKey(row.manager, row.id) === key);
    if (idx >= 0) {
      const prevRow = cachedList.tasks[idx]!;
      const nextPhase: CoreTaskPhase = written.done_at
        ? (prevRow.phase === "cancelled" ? "cancelled" : "done")
        : (prevRow.phase === "done" || prevRow.phase === "cancelled" ? "idle" : prevRow.phase);
      if (isTerminalTaskPhase(prevRow.phase) !== isTerminalTaskPhase(nextPhase)) {
        terminalChanged = true;
      }
      const updatedTasks = cachedList.tasks.slice();
      updatedTasks[idx] = {
        ...prevRow,
        title: written.title,
        updated_at: written.updated_at,
        phase: nextPhase,
      };
      listCache.set(scopeKey, { ...cachedList, tasks: updatedTasks, etag: undefined });
    }
  }
  if (terminalChanged) {
    const affectedManager = written.manager?.trim() || "";
    for (const [scopeKey, cachedList] of listCache) {
      const scopeMgr = scopeManagerOf(scopeKey);
      if ((scopeMgr === affectedManager || scopeMgr === "") && cachedList.etag !== undefined) {
        listCache.set(scopeKey, { ...cachedList, etag: undefined });
      }
    }
  }
  notify();
}

export function removeTaskFromCache(manager: string | undefined, id: string): void {
  const key = taskCompositeKey(manager, id);
  detailCache.delete(key);
  const affectedManager = manager?.trim() || "";
  for (const [scopeKey, cachedList] of listCache) {
    const nextTasks = cachedList.tasks.filter((row) => taskCompositeKey(row.manager, row.id) !== key);
    const scopeMgr = scopeManagerOf(scopeKey);
    if (nextTasks.length !== cachedList.tasks.length) {
      listCache.set(scopeKey, { ...cachedList, tasks: nextTasks, etag: undefined });
    } else if ((scopeMgr === affectedManager || scopeMgr === "") && cachedList.etag !== undefined) {
      listCache.set(scopeKey, { ...cachedList, etag: undefined });
    }
  }
  notify();
}

export function clearTaskCache(): void {
  listCache.clear();
  detailCache.clear();
  notify();
}

onCredentialChange(() => {
  clearTaskCache();
});

export function isTerminalTaskPhase(phase: string): boolean {
  const parsed = parseCoreTaskPhase(phase);
  return parsed === "done" || parsed === "cancelled";
}

export function isNeedsYouTaskPhase(phase: string): boolean {
  const parsed = parseCoreTaskPhase(phase);
  return parsed === "needs_you" || parsed === "pending_review";
}

/** Filters flat Core task summaries by filter bucket and search text. */
/**
 * The rows of `filter` and, under a search the managers do not run (an older hub, #25604), those whose title holds
 * `query`: the loaded rows carry no notes, and an id, a manager or a wait kind is not what people search by.
 */
export function filterTaskSummaries(
  tasks: readonly TaskSummary[],
  filter: TaskListFilter,
  query: string,
): TaskSummary[] {
  const q = query.trim().toLowerCase();
  return tasks.filter((task) => {
    if (filter === "done") {
      if (!isTerminalTaskPhase(task.phase)) return false;
    } else if (filter === "needs_you") {
      if (!isNeedsYouTaskPhase(task.phase)) return false;
    } else {
      if (isTerminalTaskPhase(task.phase)) return false;
    }
    if (!q) return true;
    return task.title.toLowerCase().includes(q);
  });
}

export type TaskPhaseTone = "attention" | "green" | "orange" | "ai" | "muted";

export function taskPhaseTone(phase: string): TaskPhaseTone {
  const parsed = parseCoreTaskPhase(phase);
  switch (parsed) {
    case "needs_you":
      return "attention";
    case "working":
    case "done":
      return "green";
    case "waiting":
      return "orange";
    case "pending_review":
      return "ai";
    default:
      return "muted";
  }
}

export function taskWaitKey(wait: CoreTaskWait | undefined): string | null {
  if (!wait) return null;
  const parsed = parseTaskWaitKind(wait.kind);
  return typeof parsed === "string" ? parsed : "unknown";
}

/**
 * Decides whether auto-pagination should request another cursor page.
 * - On upgraded servers that honor `?filter=` (including rolling-upgrade empty filtered pages where
 *   `tasks` is empty and `nextCursor` is present), `mixedResponse` is false and `nextCursor` is authoritative.
 * - On older servers that ignore `?filter=` and return mixed-phase pages:
 *   - `active` stops once `counts.open` open tasks have been collected.
 *   - `needs_you` stops once all `counts.open` open tasks have been scanned. Older counts can omit
 *     deferred decisions and owner reviews, and both matching phases are open.
 *   - `done` stops once `counts.closed` terminal tasks have been collected.
 */
export function shouldContinueTaskPaging({
  filter,
  tasks,
  counts,
  nextCursor,
}: {
  filter: TaskListFilter;
  tasks: readonly TaskSummary[];
  counts: TaskListCounts;
  nextCursor?: string;
}): boolean {
  if (!nextCursor) return false;
  const matchedCount = filterTaskSummaries(tasks, filter, "").length;
  const mixedResponse = matchedCount < tasks.length;
  if (!mixedResponse) return true;

  if (filter === "active") {
    return counts.open > 0 && matchedCount < counts.open;
  }
  if (filter === "needs_you") {
    const openScanned = tasks.filter((item) => !isTerminalTaskPhase(item.phase)).length;
    return counts.open > 0 && openScanned < counts.open;
  }
  return counts.closed > 0 && matchedCount < counts.closed;
}
