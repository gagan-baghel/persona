/**
 * Pure TypeScript helpers for `#21107` Multi-Computer Assistant Launch:
 * - Target `machine_id` selection when creating assistant conversations (`POST /api/v1/assistant/conversations`)
 * - Parsing `machine_id` on conversation-backed & external leaders (`GET /api/v1/assistant/leaders`)
 * - Single-conversation cross-computer switch (`POST /api/v1/assistant/conversations/{id}/switch` with `source_machine_id` & `machine_id`)
 * - Batch conversation switch (`POST /api/v1/assistant/conversation-switches` with `machine_id` & `target_machine_id`)
 *
 * Zero ArkUI imports so Node host tests and ArkTS can import directly.
 */

export interface AssistantLaunchComputer {
  readonly id: string;
  readonly name: string;
  readonly online: boolean;
  readonly os: string;
  readonly isDefault: boolean;
}

export interface AssistantConversationCreateOptions {
  readonly main: boolean;
  readonly prompt?: string;
  readonly machineId?: string;
  readonly space?: string;
  readonly permissionMode?: string;
  readonly launcher?: string;
  readonly model?: string;
  readonly effort?: string;
}

export interface AssistantLeaderInfo {
  readonly id: string;
  readonly title: string;
  readonly name: string;
  readonly project: string;
  readonly ended: boolean;
  readonly external: boolean;
  readonly machine_id: string;
  readonly session_id: string;
  readonly by: string;
  readonly at: string;
  readonly ended_at: string;
}

export interface ConversationSwitchesRequestOptions {
  readonly conversationIds: readonly string[];
  readonly sourceMachineId?: string;
  readonly targetMachineId?: string;
  readonly runtime?: string;
  readonly channel?: string;
  readonly launcher?: string;
  readonly model?: string;
  readonly effort?: string;
  readonly permissionMode?: string;
  readonly freshSegment?: boolean;
  readonly preview?: boolean;
  readonly restoreBatchId?: string;
}

export interface ConversationSwitchReportItem {
  readonly conversation_id: string;
  readonly machine_id: string;
  readonly target_machine_id: string;
  readonly status: string;
  readonly error: string;
}

export interface ConversationSwitchReport {
  readonly batch_id: string;
  readonly preview: boolean;
  readonly restore_of: string;
  readonly settled: boolean;
  readonly note: string;
  readonly items: ConversationSwitchReportItem[];
}

export interface RawMachineRecordLike {
  readonly id: string;
  readonly title: string;
  readonly manager: string;
  readonly online: boolean;
  readonly pending: boolean;
  readonly os: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

export function assistantLeadersPath(): string {
  return '/api/v1/assistant/leaders';
}

export function conversationSwitchesPath(): string {
  return '/api/v1/assistant/conversation-switches';
}

/**
 * Returns connected, trusted computers owned by the active manager, ordered with
 * the assistant's default computer first and the rest sorted alphabetically by name.
 */
export function eligibleAssistantLaunchComputers(
  machines: readonly RawMachineRecordLike[],
  managerId: string,
  defaultMachineId: string = ''
): AssistantLaunchComputer[] {
  const cleanManager = (managerId || '').trim();
  const cleanDefault = (defaultMachineId || '').trim();
  const seen = new Set<string>();
  const out: AssistantLaunchComputer[] = [];
  for (const m of machines) {
    const id = (m.id || '').trim();
    if (!id || seen.has(id)) continue;
    if (cleanManager && m.manager && m.manager !== cleanManager) continue;
    if (!m.online || m.pending) continue;
    seen.add(id);
    out.push({
      id,
      name: (m.title || '').trim() || id,
      online: true,
      os: (m.os || '').trim(),
      isDefault: !!cleanDefault && id === cleanDefault
    });
  }
  out.sort((a: AssistantLaunchComputer, b: AssistantLaunchComputer) => {
    if (a.isDefault !== b.isDefault) return a.isDefault ? -1 : 1;
    return a.name.localeCompare(b.name);
  });
  return out;
}

export function buildAssistantConversationCreatePayload(
  options: AssistantConversationCreateOptions
): Record<string, Object> {
  const body: Record<string, Object> = {};
  body['main'] = options.main;
  body['prompt'] = options.prompt || '';
  const machineId = (options.machineId || '').trim();
  if (machineId) body['machine_id'] = machineId;
  const space = (options.space || '').trim();
  if (space) body['space'] = space;
  const perm = (options.permissionMode || '').trim();
  if (perm) body['permission_mode'] = perm;
  const launcher = (options.launcher || '').trim();
  if (launcher) body['launcher'] = launcher;
  const model = (options.model || '').trim();
  if (model) body['model'] = model;
  const effort = (options.effort || '').trim();
  if (effort) body['effort'] = effort;
  return body;
}

export function parseAssistantLeader(raw: Object | undefined): AssistantLeaderInfo | null {
  const rec = asRecord(raw);
  const id = str(rec, 'id').trim();
  if (!id) return null;
  return {
    id,
    title: str(rec, 'title'),
    name: str(rec, 'name') || str(rec, 'title') || id,
    project: str(rec, 'project'),
    ended: bool(rec, 'ended', false),
    external: bool(rec, 'external', false),
    machine_id: str(rec, 'machine_id').trim(),
    session_id: str(rec, 'session_id').trim(),
    by: str(rec, 'by'),
    at: str(rec, 'at'),
    ended_at: str(rec, 'ended_at')
  };
}

export function parseAssistantLeadersResponse(raw: Record<string, Object>): AssistantLeaderInfo[] {
  const rows = Array.isArray(raw['leaders']) ? (raw['leaders'] as Object[]) : [];
  const out: AssistantLeaderInfo[] = [];
  for (const row of rows) {
    const parsed = parseAssistantLeader(row);
    if (parsed) out.push(parsed);
  }
  return out;
}

/**
 * Resolves a leader's machine ID map (`directionId -> machineId`) from `GET /api/v1/assistant/leaders`,
 * so conversation-backed directions surface their execution computer alongside external leaders.
 */
export function indexLeaderMachines(leaders: readonly AssistantLeaderInfo[]): Record<string, string> {
  const out: Record<string, string> = {};
  for (const leader of leaders) {
    if (leader.id && leader.machine_id) {
      out[leader.id] = leader.machine_id;
    }
  }
  return out;
}

export function buildConversationSwitchesPayload(
  options: ConversationSwitchesRequestOptions
): Record<string, Object> {
  const body: Record<string, Object> = {};
  const restoreId = (options.restoreBatchId || '').trim();
  if (restoreId) {
    body['restore_batch_id'] = restoreId;
    if (options.preview) body['preview'] = true;
    return body;
  }
  const ids: string[] = [];
  for (const rawId of options.conversationIds) {
    const clean = (rawId || '').trim();
    if (clean && !ids.includes(clean)) ids.push(clean);
  }
  body['conversation_ids'] = ids;
  const sourceMachine = (options.sourceMachineId || '').trim();
  if (sourceMachine) body['machine_id'] = sourceMachine;
  const targetMachine = (options.targetMachineId || '').trim();
  if (targetMachine) body['target_machine_id'] = targetMachine;
  const runtime = (options.runtime || '').trim();
  if (runtime) body['runtime'] = runtime;
  const channel = (options.channel || '').trim();
  if (channel) body['channel'] = channel;
  const launcher = (options.launcher || '').trim();
  if (launcher) body['launcher'] = launcher;
  const model = (options.model || '').trim();
  if (model) body['model'] = model;
  const effort = (options.effort || '').trim();
  if (effort) body['effort'] = effort;
  const perm = (options.permissionMode || '').trim();
  if (perm) body['permission_mode'] = perm;
  if (options.freshSegment) body['fresh_segment'] = true;
  if (options.preview) body['preview'] = true;
  return body;
}

export function parseConversationSwitchReport(raw: Record<string, Object>): ConversationSwitchReport {
  const itemsRaw = Array.isArray(raw['items']) ? (raw['items'] as Object[]) : [];
  const items: ConversationSwitchReportItem[] = [];
  for (const entry of itemsRaw) {
    const rec = asRecord(entry);
    const cid = str(rec, 'conversation_id') || str(rec, 'id');
    if (!cid) continue;
    const before = asRecord(rec['before']);
    const target = asRecord(rec['target']);
    items.push({
      conversation_id: cid,
      machine_id: str(rec, 'machine') || str(before, 'machine') || str(rec, 'machine_id'),
      target_machine_id: str(target, 'machine') || str(rec, 'target_machine_id'),
      status: str(rec, 'outcome') || str(rec, 'phase') || str(rec, 'status'),
      error: str(rec, 'reason') || str(rec, 'code') || str(rec, 'error')
    });
  }
  return {
    batch_id: str(raw, 'batch_id'),
    preview: bool(raw, 'preview', false),
    restore_of: str(raw, 'restore_of'),
    settled: bool(raw, 'settled', false),
    note: str(raw, 'note'),
    items
  };
}
