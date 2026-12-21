import { hasPersonalTodosModule, resolveTasksCapability, TASKS_MANAGER_HEADER } from './TasksKernel.ts';
import type { TasksKernelCapabilityInput, TasksKernelPhase } from './TasksKernel.ts';
import type { DueGroupsWireGroup } from './TodoDueBuckets.ts';

export const PERSONAL_TODOS_PATH: string = '/api/v1/modules/personal-todos';

export type PersonalTodosSource = 'legacy' | 'core_tasks' | 'personal_todos';

export function resolvePersonalTodosSource(input: TasksKernelCapabilityInput): PersonalTodosSource {
  if (!resolveTasksCapability(input).canRead) return 'legacy';
  return hasPersonalTodosModule(input) ? 'personal_todos' : 'core_tasks';
}

export interface PersonalTodoStep {
  readonly id: string;
  readonly title: string;
  readonly done: boolean;
}

export interface PersonalTodoSession {
  readonly machine_id: string;
  readonly session_id: string;
}

export interface PersonalTodoHandoff extends PersonalTodoSession {
  readonly kind: string;
  readonly title?: string;
  readonly at: string;
}

export interface PersonalTodoLinkedTask {
  readonly id: string;
  readonly title: string;
  readonly phase: TasksKernelPhase;
}

/** Date-only values are civil dates and timestamps are RFC 3339 instants. */
export interface PersonalTodoItem {
  readonly id: string;
  readonly title: string;
  readonly notes?: string;
  readonly created_at: string;
  readonly updated_at: string;
  readonly done_at?: string;
  readonly due_at?: string;
  readonly due_date?: string;
  readonly remind_at?: string;
  readonly reminded_at?: string;
  readonly priority?: string;
  readonly someday_until?: string;
  readonly restored_at?: string;
  readonly schedule_only?: boolean;
  readonly section?: string;
  readonly checklist?: PersonalTodoStep[];
  readonly handoffs?: PersonalTodoHandoff[];
  readonly linked_tasks?: PersonalTodoLinkedTask[];
}

export interface PersonalTodoDue {
  readonly groups: DueGroupsWireGroup[];
  readonly next_boundary?: string;
  readonly zone?: string;
}

export interface PersonalTodoPage {
  readonly items: PersonalTodoItem[];
  readonly due?: PersonalTodoDue;
}

export interface PersonalTodoCalendarEntry {
  readonly id: string;
  readonly title: string;
  readonly day: string;
  readonly due_at?: string;
  readonly all_day: boolean;
  readonly done: boolean;
  readonly reminding: boolean;
  readonly schedule_only?: boolean;
}

export interface PersonalTodoCalendar {
  readonly time_zone: string;
  readonly entries: PersonalTodoCalendarEntry[];
}

export interface PersonalTodoHandoffPreset {
  readonly id: string;
  readonly title: string;
  readonly ask: string;
}

export interface PersonalTodoHandoffTarget extends PersonalTodoSession {
  readonly title: string;
  readonly machine?: string;
  readonly active_at: string;
}

export interface PersonalTodoHandoffOffers {
  readonly main: PersonalTodoSession | null;
  readonly presets: PersonalTodoHandoffPreset[];
  readonly targets: PersonalTodoHandoffTarget[];
  readonly more: number;
  readonly conversations?: PersonalTodoHandoffTarget[];
  readonly more_conversations?: number;
}

export interface PersonalTodoSendToMain {
  readonly text: string;
  readonly client_id?: string;
}

export interface PersonalTodoRecordHandoff {
  readonly session: PersonalTodoSession;
  readonly kind: 'conversation' | 'agent';
  readonly title?: string;
  readonly client_id?: string;
}

export interface PersonalTodoHandoffResult {
  readonly item: PersonalTodoItem;
  readonly session: PersonalTodoSession;
  readonly reused: boolean;
}

export interface PersonalTodoDelegation {
  readonly id: string;
  readonly manager: string;
}

export interface PersonalTodoRequest {
  readonly path: string;
  readonly method: string;
  readonly headers: Record<string, string>;
  readonly body?: Record<string, Object>;
}

function request(manager: string, suffix: string, method: string, body?: Record<string, Object>): PersonalTodoRequest {
  const scopedManager = manager.trim();
  if (!scopedManager) throw new Error('personal_todos_manager_required');
  const headers: Record<string, string> = {};
  headers[TASKS_MANAGER_HEADER] = scopedManager;
  return { path: PERSONAL_TODOS_PATH + suffix, method, headers, body };
}

function itemPath(id: string): string {
  if (!id.trim()) throw new Error('personal_todo_id_required');
  return '/items/' + encodeURIComponent(id);
}

export function buildPersonalTodoItemsRequest(
  manager: string, method: 'GET' | 'POST' = 'GET', body?: Record<string, Object>
): PersonalTodoRequest {
  return request(manager, '/items', method, body);
}

export function buildPersonalTodoItemRequest(
  manager: string, id: string, method: 'GET' | 'PATCH' | 'DELETE' = 'GET', body?: Record<string, Object>
): PersonalTodoRequest {
  return request(manager, itemPath(id), method, body);
}

export function buildPersonalTodoSomedayRequest(
  manager: string, id: string, set: boolean, until?: string
): PersonalTodoRequest {
  return request(manager, itemPath(id) + '/someday', set ? 'PUT' : 'DELETE', set && until ? { until } : undefined);
}

export function buildPersonalTodoRestoreRequest(manager: string, id: string): PersonalTodoRequest {
  return request(manager, itemPath(id) + '/restored', 'PUT');
}

export function buildPersonalTodoCalendarRequest(
  manager: string, from: string, to: string, showDone: boolean = false
): PersonalTodoRequest {
  const range = '?from=' + encodeURIComponent(from) + '&to=' + encodeURIComponent(to);
  return request(manager, '/calendar' + range + (showDone ? '&show_done=true' : ''), 'GET');
}

export function buildPersonalTodoDelegateRequest(manager: string, id: string): PersonalTodoRequest {
  return request(manager, itemPath(id) + '/delegate', 'POST');
}

export function buildPersonalTodoHandoffOffersRequest(
  manager: string, id: string, allConversations: boolean = false
): PersonalTodoRequest {
  return request(manager, itemPath(id) + '/handoff' + (allConversations ? '?handoff_conversations=all' : ''), 'GET');
}

export function buildPersonalTodoHandoffRequest(
  manager: string, id: string, input: PersonalTodoSendToMain | PersonalTodoRecordHandoff
): PersonalTodoRequest {
  return request(manager, itemPath(id) + '/handoff', 'POST', input as Object as Record<string, Object>);
}

function invalidResponse(): Error {
  return new Error('invalid_personal_todos_response');
}

function record(raw: Object | undefined | null): Record<string, Object> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) throw invalidResponse();
  return raw as Record<string, Object>;
}

function parseItem(raw: Object | undefined, id: string = ''): PersonalTodoItem {
  const item = record(raw);
  if (typeof item['id'] !== 'string' || !item['id'] || (id && item['id'] !== id) ||
    typeof item['title'] !== 'string' || typeof item['created_at'] !== 'string' || typeof item['updated_at'] !== 'string') {
    throw invalidResponse();
  }
  return item as Object as PersonalTodoItem;
}

export function parsePersonalTodoItemResponse(raw: Record<string, Object>, id: string = ''): PersonalTodoItem {
  return parseItem(raw['item'], id);
}

export function parsePersonalTodoPage(raw: Record<string, Object>): PersonalTodoPage {
  const items = raw['items'];
  if (items !== null && !Array.isArray(items)) throw invalidResponse();
  const due = raw['due'];
  if (due !== undefined && !Array.isArray(record(due)['groups'])) throw invalidResponse();
  return {
    items: items === null ? [] : (items as Object[]).map((item: Object) => parseItem(item)),
    due: due as PersonalTodoDue | undefined
  };
}

export function parsePersonalTodoCalendar(raw: Record<string, Object>): PersonalTodoCalendar {
  if (typeof raw['time_zone'] !== 'string' || !Array.isArray(raw['entries'])) throw invalidResponse();
  for (const value of raw['entries'] as Object[]) {
    const entry = record(value);
    if (typeof entry['id'] !== 'string' || !entry['id'] || typeof entry['title'] !== 'string' ||
      typeof entry['day'] !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(entry['day'] as string) ||
      typeof entry['all_day'] !== 'boolean' || typeof entry['done'] !== 'boolean' || typeof entry['reminding'] !== 'boolean' ||
      (!entry['all_day'] && typeof entry['due_at'] !== 'string')) throw invalidResponse();
  }
  return raw as Object as PersonalTodoCalendar;
}

export function parsePersonalTodoDelegation(raw: Record<string, Object>, manager: string): PersonalTodoDelegation {
  const id = raw['task_id'];
  if (typeof id !== 'string' || !id.trim()) throw invalidResponse();
  return { id, manager };
}

function parseSession(raw: Object | undefined): PersonalTodoSession {
  const session = record(raw);
  if (typeof session['machine_id'] !== 'string' || !session['machine_id'] ||
    typeof session['session_id'] !== 'string' || !session['session_id']) throw invalidResponse();
  return session as Object as PersonalTodoSession;
}

export function parsePersonalTodoHandoffOffers(raw: Record<string, Object>): PersonalTodoHandoffOffers {
  const presets = raw['presets'], targets = raw['targets'];
  if ((presets !== null && !Array.isArray(presets)) || (targets !== null && !Array.isArray(targets)) ||
    typeof raw['more'] !== 'number') throw invalidResponse();
  return {
    main: raw['main'] === null ? null : parseSession(raw['main']),
    presets: (presets || []) as PersonalTodoHandoffPreset[],
    targets: (targets || []) as PersonalTodoHandoffTarget[],
    more: raw['more'] as number,
    conversations: raw['conversations'] as PersonalTodoHandoffTarget[] | undefined,
    more_conversations: raw['more_conversations'] as number | undefined
  };
}

export function parsePersonalTodoHandoffResult(raw: Record<string, Object>, id: string): PersonalTodoHandoffResult {
  if (typeof raw['reused'] !== 'boolean') throw invalidResponse();
  return { item: parsePersonalTodoItemResponse(raw, id), session: parseSession(raw['session']), reused: raw['reused'] as boolean };
}
