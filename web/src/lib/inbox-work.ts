import { useSyncExternalStore } from "react";
import { moduleOn, useModuleStates } from "../core/module-host";
import { resolveTasksCapability, supportsTasksInbox } from "../features/tasks/api";
import { api } from "./api";
import type { InboxItem } from "./inbox";
import { itemHeaders, sameManager, useKnownDefault } from "./manager-choice";
import { currentRoster, onRoster } from "./managers";
import type { Route } from "./router";
import { useStore } from "./store";
import { explicitTodoItemType, type Todo } from "./todos";

const PERSONAL_TODOS = "personal-todos";
const TASK_WORKSPACE = "task-workspace";
const PERSONAL_SECTIONS_STORAGE_PREFIX = "persona.personal-todos.sections.";
export const PERSONAL_TODO_SECTION_MAX = 64;

export type InboxWorkKind = "task" | "personal";

export interface InboxWorkScope {
  manager?: string;
  tasksKernel: boolean;
  tasksInbox: boolean;
  personalTodos: boolean;
  taskWorkspace?: boolean;
}

/** An Inbox item without a manager stamp belongs to the default assistant. */
export function useInboxWorkScope(): (manager?: string) => InboxWorkScope {
  useModuleStates();
  const roster = useSyncExternalStore(onRoster, currentRoster, currentRoster);
  const defaultManager = useKnownDefault();
  const { features, assistantManager, tasks_kernel } = useStore((s) => ({
    features: s.features, assistantManager: s.assistant?.manager, tasks_kernel: s.assistant?.tasks_kernel,
  }));
  return (manager) => {
    const owner = manager || roster?.default || defaultManager || undefined;
    const options = {
      features,
      roster,
      targetManager: owner,
      assistant: (assistantManager || roster?.default || defaultManager) === owner ? { tasks_kernel } : undefined,
    };
    const tasksKernel = resolveTasksCapability(options).canRead;
    return {
      manager: owner,
      tasksKernel,
      tasksInbox: tasksKernel && supportsTasksInbox(options),
      personalTodos: tasksKernel && moduleOn(PERSONAL_TODOS, undefined, owner),
      taskWorkspace: tasksKernel && moduleOn(TASK_WORKSPACE, undefined, owner),
    };
  };
}

export function canAddInboxTodo(scope: InboxWorkScope): boolean {
  return !scope.tasksKernel || scope.personalTodos;
}

export function canLinkInboxTask(scope: InboxWorkScope): boolean {
  return scope.tasksKernel && scope.tasksInbox;
}

/** Whether a non-empty batch of Inbox items all belong to one assistant. */
export function singleManagerOf(items: readonly InboxItem[]): { ok: boolean; manager?: string } {
  if (!items.length) return { ok: false };
  const first = items[0]!.manager;
  for (let i = 1; i < items.length; i++) {
    if (!sameManager(items[i]!.manager, first)) return { ok: false };
  }
  return { ok: true, manager: first };
}

function runeLength(text: string): number {
  return Array.from(text).length;
}

function dedupeSectionList(sections: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of sections) {
    const trimmed = raw.trim();
    if (!trimmed || runeLength(trimmed) > PERSONAL_TODO_SECTION_MAX || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

/** Saved custom section names for Personal To-dos stored by the owning assistant. */
export function readSavedPersonalTodoSections(manager?: string): string[] {
  try {
    if (typeof localStorage === "undefined") return [];
    const raw = localStorage.getItem(`${PERSONAL_SECTIONS_STORAGE_PREFIX}${manager || "default"}`);
    if (!raw) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return dedupeSectionList(parsed.filter((entry): entry is string => typeof entry === "string"));
  } catch {
    return [];
  }
}

const fetchedSectionsCache = new Map<string, string[]>();
const sectionListeners = new Set<() => void>();
const notifySections = () => sectionListeners.forEach((l) => l());

export function subscribePersonalTodoSections(listener: () => void): () => void {
  sectionListeners.add(listener);
  return () => { sectionListeners.delete(listener); };
}

/** Synchronous best-known section list (saved + last fetched from the manager). */
export function knownPersonalTodoSections(manager?: string): string[] {
  const key = manager || "default";
  const saved = readSavedPersonalTodoSections(manager);
  const fetched = fetchedSectionsCache.get(key) ?? [];
  return dedupeSectionList([...saved, ...fetched]);
}

/** Fetches the manager's Personal To-dos items to discover all active custom sections. */
export async function readPersonalTodoSections(manager?: string, signal?: AbortSignal): Promise<string[]> {
  const key = manager || "default";
  const saved = readSavedPersonalTodoSections(manager);
  try {
    const res = await api<{ items?: { section?: string }[] }>("/modules/personal-todos/items", {
      headers: itemHeaders(manager),
      signal,
    });
    const discovered: string[] = [];
    const seen = new Set<string>(saved);
    for (const item of Array.isArray(res?.items) ? res.items : []) {
      const sec = typeof item?.section === "string" ? item.section.trim() : "";
      if (sec && runeLength(sec) <= PERSONAL_TODO_SECTION_MAX && !seen.has(sec)) {
        seen.add(sec);
        discovered.push(sec);
      }
    }
    discovered.sort((a, b) => a.localeCompare(b));
    const merged = dedupeSectionList([...saved, ...discovered]);
    const prev = fetchedSectionsCache.get(key);
    if (!prev || prev.length !== merged.length || prev.some((v, i) => v !== merged[i])) {
      fetchedSectionsCache.set(key, merged);
      notifySections();
    }
    return merged;
  } catch {
    return knownPersonalTodoSections(manager);
  }
}

export function resetPersonalTodoSectionCacheForTests(): void {
  fetchedSectionsCache.clear();
}

/** The hub omits empty arrays. A manager with Inbox task commands also serves the projection. */
export function hasInboxWorkProjection(item: InboxItem, scope: InboxWorkScope): boolean {
  return scope.tasksInbox || item.linked_tasks !== undefined || item.linked_personal_todos !== undefined || item.external_entities !== undefined;
}

export function inboxWorkRoute(id: string, scope?: InboxWorkScope, kind: InboxWorkKind = "task"): Route | undefined {
  if (!scope?.tasksKernel) return { name: "todos", id };
  if (kind === "task") return { name: "tasks", id, manager: scope.manager };
  return scope.personalTodos ? {
    name: "module", module: PERSONAL_TODOS, base: PERSONAL_TODOS, path: ["items", id], manager: scope.manager,
  } : undefined;
}

/** The old parent and history links call both kinds "todo". Match the projection by ID before using older evidence. */
export function inboxWorkReference(id: string, item: InboxItem | undefined, legacy?: Todo, filedAsPersonal = false): {
  kind: InboxWorkKind;
  title?: string;
} {
  const task = item?.linked_tasks?.find((link) => link.id === id);
  if (task) return { kind: "task", title: task.title };
  const personal = item?.linked_personal_todos?.find((link) => link.id === id);
  if (personal) return { kind: "personal", title: personal.title };
  return { kind: explicitTodoItemType(legacy?.item_type) ?? (filedAsPersonal ? "personal" : "task"), title: legacy?.title };
}
