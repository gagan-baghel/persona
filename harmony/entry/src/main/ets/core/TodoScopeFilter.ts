/**
 * Pure TypeScript Personal vs Work To-dos scope classifier and filter (#22982, #23118).
 *
 * Aligns with:
 * - `web/src/lib/todos.ts` (`explicitTodoItemType`, `isAgentTask`)
 * - `server/internal/assistant/todo_item_type.go` (`effectiveTodoItemType`, `todoHasTaskWork`)
 * - `apple/Shared/Tasks.swift` (`TodoItem.isAgentTask`, `keepListClassification`)
 *
 * Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

export type TodoScopeChoice = 'all' | 'work' | 'personal';
export type TodoEffectiveItemType = 'personal' | 'task';

export const TODO_SCOPE_OPTIONS: readonly TodoScopeChoice[] = ['all', 'work', 'personal'];

export interface TodoScopeClassifiable {
  readonly item_type?: string;
  readonly audience?: string;
  readonly agents?: readonly Object[];
  readonly supervision?: Object | null;
  readonly hasSupervision?: boolean;
  readonly brief?: Object | null;
  readonly hasBrief?: boolean;
  readonly external_run?: Object | null;
  readonly hasExternalRun?: boolean;
  readonly origin?: string;
  readonly plan_id?: string;
  readonly part_of?: string;
  readonly kind?: string;
  readonly start_error?: string;
  readonly session_id?: string;
  readonly worker?: string;
  readonly agent?: string;
}

function asNonEmptyStr(value: Object | undefined | null): string {
  return typeof value === 'string' ? value.trim() : '';
}

function isNonNullObject(value: Object | undefined | null): boolean {
  return value !== undefined && value !== null && typeof value === 'object' && !Array.isArray(value);
}

export function normalizeTodoScope(raw: string | undefined | null): TodoScopeChoice {
  const clean = typeof raw === 'string' ? raw.trim() : '';
  if (clean === 'work' || clean === 'personal') return clean;
  return 'all';
}

export function todoScopeLabelKey(scope: TodoScopeChoice): string {
  if (scope === 'work') return 'todo_scope_work';
  if (scope === 'personal') return 'todo_scope_personal';
  return 'all';
}

export function todoScopeStorageKey(groupId: string, managerId: string): string {
  return 'todo:scope:' + JSON.stringify([(groupId || '').trim(), (managerId || '').trim()]);
}

export function explicitTodoItemType(raw: string | undefined | null): TodoEffectiveItemType | undefined {
  const clean = typeof raw === 'string' ? raw.trim() : '';
  switch (clean) {
    case 'personal':
    case 'quick':
    case 'concern':
      return 'personal';
    case 'task':
    case 'goal':
      return 'task';
    default:
      return undefined;
  }
}

export function isWorkTodoRecord(
  raw: Record<string, Object> | TodoScopeClassifiable | undefined | null
): boolean {
  if (!raw || typeof raw !== 'object') return false;
  const rec = raw as Record<string, Object>;
  const explicit = explicitTodoItemType(asNonEmptyStr(rec['item_type']));
  if (explicit) return explicit === 'task';

  const audience = asNonEmptyStr(rec['audience']);
  if (audience === 'autonomous') return true;
  if (audience === 'human') return false;

  const agents = rec['agents'];
  if (Array.isArray(agents) && agents.length > 0) return true;

  const hasSupervision = typeof rec['hasSupervision'] === 'boolean'
    ? (rec['hasSupervision'] as boolean)
    : isNonNullObject(rec['supervision']);
  if (hasSupervision) return true;

  const hasBrief = typeof rec['hasBrief'] === 'boolean'
    ? (rec['hasBrief'] as boolean)
    : isNonNullObject(rec['brief']);
  if (hasBrief) return true;

  const hasExternalRun = typeof rec['hasExternalRun'] === 'boolean'
    ? (rec['hasExternalRun'] as boolean)
    : isNonNullObject(rec['external_run']);
  if (hasExternalRun) return true;

  if (asNonEmptyStr(rec['origin'])) return true;
  if (asNonEmptyStr(rec['plan_id'])) return true;
  if (asNonEmptyStr(rec['part_of'])) return true;
  if (asNonEmptyStr(rec['start_error'])) return true;
  if (asNonEmptyStr(rec['session_id'])) return true;
  if (asNonEmptyStr(rec['worker'])) return true;
  if (asNonEmptyStr(rec['agent'])) return true;
  if (asNonEmptyStr(rec['kind']) === 'task') return true;

  return false;
}

export function todoEffectiveItemType(
  raw: Record<string, Object> | TodoScopeClassifiable | undefined | null
): TodoEffectiveItemType {
  return isWorkTodoRecord(raw) ? 'task' : 'personal';
}

export function todoMatchesScope(
  raw: Record<string, Object> | TodoScopeClassifiable | undefined | null,
  scope: TodoScopeChoice
): boolean {
  if (scope === 'all') return true;
  const work = isWorkTodoRecord(raw);
  return scope === 'work' ? work : !work;
}

export function filterTodosByScope<T>(
  items: readonly T[],
  scope: TodoScopeChoice,
  isWork: (item: T) => boolean
): T[] {
  if (scope === 'all') return items.slice();
  return items.filter((item: T) => (scope === 'work' ? isWork(item) : !isWork(item)));
}

/**
 * Optimistic and write acknowledgements from PATCH/PUT/reschedule can omit
 * list-only classification fields (`item_type`, `audience`, `brief`). Preserve
 * the existing classification markers when omitted so scoped items stay visible.
 */
export function preserveTodoClassificationOnWrite(
  previousRaw: Record<string, Object> | undefined | null,
  replyRaw: Record<string, Object>
): Record<string, Object> {
  const merged: Record<string, Object> = {};
  for (const key of Object.keys(replyRaw)) {
    merged[key] = replyRaw[key];
  }
  if (!previousRaw || typeof previousRaw !== 'object') return merged;

  if (!asNonEmptyStr(merged['item_type']) && asNonEmptyStr(previousRaw['item_type'])) {
    merged['item_type'] = previousRaw['item_type'];
  }
  if (!asNonEmptyStr(merged['audience']) && asNonEmptyStr(previousRaw['audience'])) {
    merged['audience'] = previousRaw['audience'];
  }
  if (merged['brief'] === undefined && isNonNullObject(previousRaw['brief'])) {
    merged['brief'] = previousRaw['brief'];
  }
  return merged;
}
