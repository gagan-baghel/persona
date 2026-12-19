// The To-dos list's filter by due date and its order inside each status section (#3740, docs/assistant/todos.md "List
// filter and sort"): a view in this browser, never sent to the hub. The same rules as iOS `TodoListLogic`
// (apple/Shared/TodoListFilter.swift): a filter narrows the to-dos before the status sections place them, as a search
// does; a sort orders the rows inside each section and never moves a section.

import { addDays, startOfDay, startOfWeek, weekStartDay } from "./todo-calendar";
import { hasActiveAgentWork, lastActivity, triage, type TriageGroup, type TriageSection } from "./todo-triage";
import { isCancelled, isOverdue, todoDueBy, todoDueDay, type SessionLookup, type Todo } from "./todos";

export { explicitTodoItemType, isAgentTask } from "./todos";

export type TodoListFilter = "all" | "no_due" | "today" | "week" | "month" | "stale";
export type TodoListSort = "recent" | "due" | "priority";

export const TODO_LIST_FILTERS: readonly TodoListFilter[] = ["all", "no_due", "today", "week", "month"];
export const TODO_LIST_FILTERS_V2: readonly TodoListFilter[] = ["all", "no_due", "today", "week", "month", "stale"];
export const TODO_LIST_SORTS: readonly TodoListSort[] = ["recent", "due", "priority"];

export const DEFAULT_STALE_HOURS = 72;
export const TODO_STALE_HOURS_KEY = "persona.todos.board.staleHours";
const HOUR_MS = 3_600_000;

export const isTodoListFilter = (v: unknown): v is TodoListFilter => TODO_LIST_FILTERS_V2.includes(v as TodoListFilter);
export const isTodoListSort = (v: unknown): v is TodoListSort => TODO_LIST_SORTS.includes(v as TodoListSort);

export interface StaleContext {
  hours?: number;
  lookup?: SessionLookup;
  restored?: ReadonlyMap<string, number>;
  sectionOf?: ReadonlyMap<string, TriageSection>;
  childrenByParent?: ReadonlyMap<string, readonly Todo[]>;
}

/** Reads a saved stale-hours threshold (falling back to 72 h when absent or invalid). */
export function parseStaleHours(raw: string | null | undefined): number {
  if (!raw?.trim()) return DEFAULT_STALE_HOURS;
  const value = Number(raw);
  return Number.isFinite(value) && value > 0 ? value : DEFAULT_STALE_HOURS;
}

/** Groups direct children by `part_of` parent ID so parent goals consider descendant activity. */
export function buildChildrenByParent(todos: readonly Todo[]): Map<string, Todo[]> {
  const byParent = new Map<string, Todo[]>();
  for (const td of todos) {
    const parentId = td.part_of?.trim();
    if (!parentId || parentId === td.id) continue;
    const list = byParent.get(parentId);
    if (list) list.push(td);
    else byParent.set(parentId, [td]);
  }
  return byParent;
}

function parseMs(value: string | null | undefined): number {
  if (!value) return 0;
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? ms : 0;
}

function todoOwnActivityMs(todo: Todo, lookup?: SessionLookup, restoredAt = 0): number {
  let latest = Math.max(lastActivity(todo, lookup, restoredAt), parseMs(todo.restored_at));
  for (const a of todo.agents ?? []) {
    if (a.released_at) continue;
    const s = lookup?.(a.machine_id, a.session_id);
    if (s) latest = Math.max(latest, parseMs(s.activity_at));
  }
  return latest;
}

function isClosedTodo(todo: Todo, section?: TriageSection): boolean {
  if (isCancelled(todo) || section === "cancelled" || todo.view?.reason === "canceled") return true;
  if ((Boolean(todo.done_at) && !todo.start_error) || section === "done" || todo.view?.section === "done" || todo.view?.phase === "done") return true;
  return false;
}

function isStaleExcluded(todo: Todo, now: number, section?: TriageSection): boolean {
  if (isClosedTodo(todo, section)) return true;
  if (todo.view?.section === "someday" || parseMs(todo.someday_until) > now) return true;
  if (parseMs(todo.created_at) > now) return true;
  if (todo.wait?.kind === "date" && (parseMs(todo.wait.until) > now || parseMs(todo.wait.wake_at) > now)) return true;
  if (parseMs(todo.wait?.wake_at) > now) return true;
  if (todo.supervision?.state === "parked" && parseMs(todo.supervision.parked?.until) > now) return true;
  return false;
}

function hasLiveWork(todo: Todo, lookup?: SessionLookup): boolean {
  if (hasActiveAgentWork(todo, lookup)) return true;
  if (todo.view?.reason === "agent_running") return true;
  return false;
}

/** Whether `todo` is stale at `now` (exceeds `hours`, default 72 h, without activity).
 *  Done, cancelled, deferred (someday), and future-scheduled items are never stale.
 *  Parent goals inherit their descendants' live work and latest activity so an active parent is not misflagged. */
export function isTodoStale(todo: Todo, now: number, context?: StaleContext): boolean {
  const section = context?.sectionOf?.get(todo.id);
  if (isStaleExcluded(todo, now, section)) return false;
  if (hasLiveWork(todo, context?.lookup)) return false;
  if (todo.child_summary && todo.child_summary.working > 0) return false;

  const hours = context?.hours && Number.isFinite(context.hours) && context.hours > 0 ? context.hours : DEFAULT_STALE_HOURS;
  const thresholdMs = hours * HOUR_MS;

  let latest = todoOwnActivityMs(todo, context?.lookup, context?.restored?.get(todo.id) ?? 0);
  const childrenByParent = context?.childrenByParent;
  if (childrenByParent) {
    const visited = new Set<string>([todo.id]);
    const queue: Todo[] = [...(childrenByParent.get(todo.id) ?? [])];
    while (queue.length > 0) {
      const child = queue.shift()!;
      if (visited.has(child.id)) continue;
      visited.add(child.id);
      const childSection = context.sectionOf?.get(child.id);
      if (!isCancelled(child) && childSection !== "cancelled" && child.view?.reason !== "canceled") {
        if (!isClosedTodo(child, childSection)) {
          if (hasLiveWork(child, context.lookup)) return false;
          if (child.child_summary && child.child_summary.working > 0) return false;
        }
        latest = Math.max(latest, todoOwnActivityMs(child, context.lookup, context.restored?.get(child.id) ?? 0));
      }
      const grandChildren = childrenByParent.get(child.id);
      if (grandChildren) queue.push(...grandChildren);
    }
  }

  return latest > 0 && now - latest > thresholdMs;
}

/** When a to-do is due, for the filter: its due moment, or the local midnight starting its due day. */
export function todoDueStart(todo: Todo): number | undefined {
  if (todo.due_at) {
    const at = Date.parse(todo.due_at);
    if (!Number.isNaN(at)) return at;
  }
  return todoDueDay(todo);
}

/** [start, end) of the day, week or month `now` is in; the week starts on `first` (0 Sunday … 6 Saturday), the
 *  calendar's (`weekStartDay`). */
function span(filter: "today" | "week" | "month", now: number, first: number): [number, number] {
  if (filter === "today") {
    const d = startOfDay(now);
    return [d, startOfDay(addDays(d, 1))];
  }
  if (filter === "week") {
    const w = startOfWeek(now, first);
    return [w, startOfDay(addDays(w, 7))];
  }
  const d = new Date(now);
  return [new Date(d.getFullYear(), d.getMonth(), 1).getTime(), new Date(d.getFullYear(), d.getMonth() + 1, 1).getTime()];
}

/** Whether `todo` is in `filter` at `now`. Today, This Week and This Month take what is due in them and also open
 *  to-dos already overdue; a done one counts only by its own due date. */
export function matchesListFilter(todo: Todo, filter: TodoListFilter, now: number, first = weekStartDay(), stale?: StaleContext): boolean {
  if (filter === "all") return true;
  if (filter === "stale") return isTodoStale(todo, now, stale);
  const due = todoDueStart(todo);
  if (filter === "no_due") return due === undefined;
  if (due === undefined) return false;
  if (isOverdue(todo, now)) return true;
  const [from, to] = span(filter, now, first);
  return due >= from && due < to;
}

/** How many to-dos each filter would show (the menu says it beside each). */
export function listFilterCounts(todos: Todo[], now: number, first = weekStartDay(), stale?: StaleContext): Record<TodoListFilter, number> {
  const effectiveStale = stale ?? { childrenByParent: buildChildrenByParent(todos) };
  const out = { all: 0, no_due: 0, today: 0, week: 0, month: 0, stale: 0 } as Record<TodoListFilter, number>;
  for (const f of TODO_LIST_FILTERS_V2) out[f] = todos.filter((td) => matchesListFilter(td, f, now, first, effectiveStale)).length;
  return out;
}

/** high first, then normal, then low. */
/** How many of `searched` wait on the user (SOP section Needs you) but are not `shown`: the line over the list (#3740).
 *  `superseded` is decided on every to-do (`supersededFailedStarts`), so a failed start whose finished work the filter
 *  leaves out is not counted as waiting (#3713). */
export function hiddenWaiting(
  searched: Todo[],
  shown: (todo: Todo) => boolean,
  lookup: SessionLookup | undefined,
  now: number,
  restored: ReadonlyMap<string, number>,
  superseded: ReadonlySet<string>,
): number {
  return searched.filter((td) => !shown(td) && triage(td, lookup, now, restored.get(td.id) ?? 0, superseded.has(td.id)).section === "waiting").length;
}

export function priorityRank(todo: Todo): number {
  return todo.priority === "high" ? 0 : todo.priority === "low" ? 2 : 1;
}

/** A section's rows in `sort`'s order. A merged row sorts by its earliest due and its highest priority member; ties
 *  keep the list's order (most recently active first). `recent` leaves the rows as they are. */
export function sortTriageGroups(groups: TriageGroup[], sort: TodoListSort): TriageGroup[] {
  if (sort === "recent") return groups;
  const keyed = groups.map((group, i) => ({
    group,
    i,
    due: Math.min(...group.members.map((m) => todoDueBy(m) ?? Infinity)),
    rank: Math.min(...group.members.map(priorityRank)),
  }));
  keyed.sort((a, b) => (sort === "priority" && a.rank !== b.rank ? a.rank - b.rank : 0) || (a.due !== b.due ? a.due - b.due : 0) || a.i - b.i);
  return keyed.map((k) => k.group);
}

/** Sorts a flat list of to-dos (used by By-direction and By-project sections) with the same rule as `sortTriageGroups`. */
export function sortTodosForList(todos: readonly Todo[], sort: TodoListSort): Todo[] {
  if (sort === "recent") return [...todos];
  const keyed = todos.map((todo, i) => ({
    todo,
    i,
    due: todoDueBy(todo) ?? Infinity,
    rank: priorityRank(todo),
  }));
  keyed.sort((a, b) => (sort === "priority" && a.rank !== b.rank ? a.rank - b.rank : 0) || (a.due !== b.due ? a.due - b.due : 0) || a.i - b.i);
  return keyed.map((k) => k.todo);
}
