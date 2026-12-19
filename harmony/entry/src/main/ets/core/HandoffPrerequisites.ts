export interface TodoPrerequisiteEntry {
  readonly todoId: string;
  readonly title: string;
  readonly done: boolean;
}

export interface TodoPrerequisiteBlocker {
  readonly kind: string;
  readonly state: string;
  readonly targetRef: string;
  readonly targetTitle: string;
}

export interface PrerequisiteTodoInput {
  readonly id?: string;
  readonly title?: string;
  readonly doneAt?: string;
  readonly cancelledAt?: string;
  readonly startError?: string;
  readonly prerequisites?: readonly TodoPrerequisiteEntry[];
  readonly prerequisiteBlockers?: readonly string[];
  readonly hasPrerequisiteBlockers?: boolean;
  readonly activeBlockers?: readonly TodoPrerequisiteBlocker[];
  readonly after?: readonly string[];
}

export interface PrerequisitePlanTaskInput {
  readonly todoId?: string;
  readonly reuseTodo?: string;
  readonly title?: string;
  readonly skipped?: boolean;
  readonly covered?: boolean;
  readonly prerequisites?: readonly TodoPrerequisiteEntry[];
  readonly after?: readonly string[];
  readonly queueKey?: string;
  readonly queueClaimed?: boolean;
  readonly queueBlockers?: readonly string[];
}

export interface HandoffPrerequisiteCopy {
  readonly waitingStatus: string;
  readonly waitingForTemplate: string;
  readonly waitingForMoreTemplate: string;
  readonly listSeparator: string;
}

export interface HandoffPrerequisiteResult {
  readonly hadPrerequisites: boolean;
  readonly waiting: boolean;
  readonly titles: readonly string[];
  readonly statusText: string;
  readonly detailLine: string;
}

const HANDOFF_PREREQ_INLINE_LIMIT = 3;

function readString(obj: Record<string, Object> | undefined, key: string): string {
  if (!obj) return '';
  const value = obj[key];
  return typeof value === 'string' ? value.trim() : '';
}

function readStringArray(obj: Record<string, Object> | undefined, key: string): string[] {
  if (!obj) return [];
  const raw = obj[key];
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  for (const item of raw as Object[]) {
    if (typeof item === 'string') {
      const cleaned = (item as string).trim();
      if (cleaned) out.push(cleaned);
    }
  }
  return out;
}

function readObject(obj: Record<string, Object> | undefined, key: string): Record<string, Object> | undefined {
  if (!obj) return undefined;
  const value = obj[key];
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

/** Parse server-resolved `prerequisites` entries (`{ todo_id, title, done }`). */
export function parsePrerequisiteEntries(raw: Object | undefined): TodoPrerequisiteEntry[] {
  if (!Array.isArray(raw)) return [];
  const out: TodoPrerequisiteEntry[] = [];
  for (const entry of raw as Object[]) {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
    const rec = entry as Record<string, Object>;
    const todoId = readString(rec, 'todo_id');
    if (!todoId) continue;
    out.push({
      todoId,
      title: readString(rec, 'title'),
      done: rec['done'] === true
    });
  }
  return out;
}

/** Parse `active_blockers` entries on a to-do row (`{ kind, state, target_ref, target_title }`). */
export function parseActiveTodoBlockers(raw: Object | undefined): TodoPrerequisiteBlocker[] {
  if (!Array.isArray(raw)) return [];
  const out: TodoPrerequisiteBlocker[] = [];
  for (const entry of raw as Object[]) {
    if (!entry || typeof entry !== 'object' || Array.isArray(entry)) continue;
    const rec = entry as Record<string, Object>;
    const kind = readString(rec, 'kind');
    const state = readString(rec, 'state');
    const targetRef = readString(rec, 'target_ref');
    if (!kind || !targetRef) continue;
    out.push({
      kind,
      state,
      targetRef,
      targetTitle: readString(rec, 'target_title')
    });
  }
  return out;
}

/** Decode raw wire to-do data into a `PrerequisiteTodoInput`. */
export function parsePrerequisiteTodoRaw(raw: Record<string, Object> | undefined): PrerequisiteTodoInput | undefined {
  if (!raw || Object.keys(raw).length === 0) return undefined;
  const hasPrerequisiteBlockers = Array.isArray(raw['prerequisite_blockers']);
  return {
    id: readString(raw, 'id'),
    title: readString(raw, 'title'),
    doneAt: readString(raw, 'done_at'),
    cancelledAt: readString(raw, 'cancelled_at'),
    startError: readString(raw, 'start_error'),
    prerequisites: parsePrerequisiteEntries(raw['prerequisites']),
    prerequisiteBlockers: readStringArray(raw, 'prerequisite_blockers'),
    hasPrerequisiteBlockers,
    activeBlockers: parseActiveTodoBlockers(raw['active_blockers']),
    after: readStringArray(raw, 'after')
  };
}

/** Decode raw wire plan-task data into a `PrerequisitePlanTaskInput`. */
export function parsePrerequisitePlanTaskRaw(raw: Record<string, Object> | undefined): PrerequisitePlanTaskInput | undefined {
  if (!raw || Object.keys(raw).length === 0) return undefined;
  const coveredObj = readObject(raw, 'covered_by');
  const queueObj = readObject(raw, 'queue');
  return {
    todoId: readString(raw, 'todo_id'),
    reuseTodo: readString(raw, 'reuse_todo'),
    title: readString(raw, 'title'),
    skipped: raw['skipped'] === true,
    covered: coveredObj !== undefined && Object.keys(coveredObj).length > 0,
    prerequisites: parsePrerequisiteEntries(raw['prerequisites']),
    after: readStringArray(raw, 'after'),
    queueKey: readString(queueObj, 'key'),
    queueClaimed: queueObj?.['claimed'] === true,
    queueBlockers: readStringArray(queueObj, 'blockers')
  };
}

function cleanPrerequisiteTitle(raw: string | undefined, id?: string): string {
  const text = (raw || '').replace(/\s+/g, ' ').trim();
  if (!text) return '';
  if (id && text === id) return '';
  return text;
}

function isTodoCompletedForPrerequisite(dep: PrerequisiteTodoInput | undefined): boolean {
  if (!dep) return false;
  return Boolean(dep.doneAt) && !dep.cancelledAt && !dep.startError;
}

function findLoadedTodo(todos: readonly (PrerequisiteTodoInput | undefined)[], id: string): PrerequisiteTodoInput | undefined {
  if (!id) return undefined;
  for (const todo of todos) {
    if (todo && todo.id === id) return todo;
  }
  return undefined;
}

function findPlanSiblingTitle(tasks: readonly (PrerequisitePlanTaskInput | undefined)[], id: string): string {
  if (!id) return '';
  for (const task of tasks) {
    if (task && (task.todoId === id || task.reuseTodo === id)) {
      return cleanPrerequisiteTitle(task.title, id);
    }
  }
  return '';
}

function formatPrerequisiteDetail(titles: readonly string[], copy: HandoffPrerequisiteCopy): string {
  if (titles.length === 0) return '';
  const sep = copy.listSeparator || ', ';
  if (titles.length <= HANDOFF_PREREQ_INLINE_LIMIT) {
    return copy.waitingForTemplate.replace('{titles}', titles.join(sep));
  }
  const shown = titles.slice(0, HANDOFF_PREREQ_INLINE_LIMIT - 1).join(sep);
  const more = titles.length - (HANDOFF_PREREQ_INLINE_LIMIT - 1);
  return copy.waitingForMoreTemplate
    .replace('{titles}', shown)
    .replace('{count}', String(more));
}

function isSimpleBlockerId(ref: string): boolean {
  return ref.length > 0 && !/[\s/:\\?#]/.test(ref);
}

function buildResult(hadPrerequisites: boolean, unmet: number, titles: readonly string[], copy: HandoffPrerequisiteCopy): HandoffPrerequisiteResult {
  const waiting = unmet > 0;
  return {
    hadPrerequisites,
    waiting,
    titles: waiting ? titles : [],
    statusText: waiting ? copy.waitingStatus : '',
    detailLine: waiting ? formatPrerequisiteDetail(titles, copy) : ''
  };
}

/**
 * Resolve whether a dispatched to-do or started plan task is waiting on unmet `after` prerequisites,
 * preferring server-resolved `prerequisites` (#25039) with older-hub fallback via `active_blockers`,
 * `prerequisite_blockers`, `after`, and plan queue blockers. Never returns raw IDs as titles.
 */
export function resolveHandoffPrerequisites(
  todo: PrerequisiteTodoInput | undefined,
  planTask: PrerequisitePlanTaskInput | undefined,
  planTasks: readonly (PrerequisitePlanTaskInput | undefined)[],
  loadedTodos: readonly (PrerequisiteTodoInput | undefined)[],
  copy: HandoffPrerequisiteCopy
): HandoffPrerequisiteResult {
  const empty: HandoffPrerequisiteResult = {
    hadPrerequisites: false,
    waiting: false,
    titles: [],
    statusText: '',
    detailLine: ''
  };
  if (todo && (todo.doneAt || todo.cancelledAt || todo.startError)) return empty;
  if (planTask && (planTask.skipped || planTask.covered)) return empty;

  const titles: string[] = [];
  const seenTitle = new Set<string>();
  const addTitle = (raw: string | undefined, id?: string): void => {
    const cleaned = cleanPrerequisiteTitle(raw, id);
    if (!cleaned || seenTitle.has(cleaned)) return;
    seenTitle.add(cleaned);
    titles.push(cleaned);
  };

  if (todo && todo.prerequisites && todo.prerequisites.length > 0) {
    let unmet = 0;
    for (const p of todo.prerequisites) {
      if (p.done) continue;
      unmet++;
      const dep = findLoadedTodo(loadedTodos, p.todoId);
      addTitle(p.title || dep?.title || findPlanSiblingTitle(planTasks, p.todoId), p.todoId);
    }
    return buildResult(true, unmet, titles, copy);
  }

  if (todo) {
    const activeTodoBlockers: TodoPrerequisiteBlocker[] = [];
    for (const b of todo.activeBlockers || []) {
      if (b.kind === 'todo_done' && b.state === 'active') activeTodoBlockers.push(b);
    }
    const hasBlockersField = todo.hasPrerequisiteBlockers === true;
    const rawIds = hasBlockersField ? (todo.prerequisiteBlockers || []) : (todo.after || []);
    const hasLegacyPrereqs = activeTodoBlockers.length > 0 ||
      rawIds.length > 0 ||
      hasBlockersField ||
      Boolean(planTask && planTask.prerequisites && planTask.prerequisites.length > 0);
    if (hasLegacyPrereqs) {
      let unmet = 0;
      const counted = new Set<string>();
      for (const b of activeTodoBlockers) {
        counted.add(b.targetRef);
        unmet++;
        const dep = findLoadedTodo(loadedTodos, b.targetRef);
        addTitle(b.targetTitle || dep?.title || findPlanSiblingTitle(planTasks, b.targetRef), b.targetRef);
      }
      if (hasBlockersField) {
        for (const id of todo.prerequisiteBlockers || []) {
          if (counted.has(id)) continue;
          counted.add(id);
          unmet++;
          const dep = findLoadedTodo(loadedTodos, id);
          addTitle(dep?.title || findPlanSiblingTitle(planTasks, id), id);
        }
      } else if (todo.after && todo.after.length > 0) {
        for (const id of todo.after) {
          if (counted.has(id)) continue;
          const dep = findLoadedTodo(loadedTodos, id);
          if (isTodoCompletedForPrerequisite(dep)) continue;
          counted.add(id);
          unmet++;
          addTitle(dep?.title || findPlanSiblingTitle(planTasks, id), id);
        }
      } else if (planTask && planTask.prerequisites && planTask.prerequisites.length > 0) {
        for (const p of planTask.prerequisites) {
          if (p.done || counted.has(p.todoId)) continue;
          const dep = findLoadedTodo(loadedTodos, p.todoId);
          if (isTodoCompletedForPrerequisite(dep)) continue;
          counted.add(p.todoId);
          unmet++;
          addTitle(p.title || dep?.title || findPlanSiblingTitle(planTasks, p.todoId), p.todoId);
        }
      }
      return buildResult(true, unmet, titles, copy);
    }
  }

  if (planTask && planTask.prerequisites && planTask.prerequisites.length > 0) {
    let unmet = 0;
    for (const p of planTask.prerequisites) {
      if (p.done) continue;
      const dep = findLoadedTodo(loadedTodos, p.todoId);
      if (isTodoCompletedForPrerequisite(dep)) continue;
      unmet++;
      addTitle(p.title || dep?.title || findPlanSiblingTitle(planTasks, p.todoId), p.todoId);
    }
    return buildResult(true, unmet, titles, copy);
  }

  if (planTask) {
    const pendingDeps: string[] = [];
    const seenDeps = new Set<string>();
    for (const dep of planTask.after || []) {
      if (dep && !seenDeps.has(dep)) {
        seenDeps.add(dep);
        pendingDeps.push(dep);
      }
    }
    const isPrereqQueue = !planTask.queueClaimed &&
      (planTask.queueKey === 'todo_blockers' || planTask.queueKey === 'request_prerequisites');
    if (isPrereqQueue) {
      for (const blocker of planTask.queueBlockers || []) {
        if (isSimpleBlockerId(blocker) && !seenDeps.has(blocker)) {
          seenDeps.add(blocker);
          pendingDeps.push(blocker);
        }
      }
    }
    if (pendingDeps.length > 0) {
      let unmet = 0;
      for (const depKey of pendingDeps) {
        const dep = findLoadedTodo(loadedTodos, depKey);
        if (isTodoCompletedForPrerequisite(dep)) continue;
        unmet++;
        addTitle(dep?.title || findPlanSiblingTitle(planTasks, depKey), depKey);
      }
      return buildResult(true, unmet, titles, copy);
    }
  }

  return empty;
}
