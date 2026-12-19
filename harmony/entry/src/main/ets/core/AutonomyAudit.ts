import { formatWhen, formatWhenExact } from './TimeRule.ts';

/**
 * Pure TypeScript Autonomous Cardless Audit & Rollback helpers (`#25676`, `#25771`, `#25868`)
 * plus `autopull_idle_directions` assistant profile helpers.
 * Mirrors `server/internal/assistantwire/autonomous_audit.go` and
 * `server/internal/assistant/autonomy/routes.go` with zero ArkUI / `@kit.*` imports.
 */

export const AUTONOMOUS_ACTION_KINDS: readonly string[] = [
  'task_plan',
  'agent_permission',
  'agent_plan',
  'schedule_followup',
  'schedule_routine',
  'schedule_routine_check',
  'watch_source',
  'park_watch',
  'repository_add',
  'external_sources_write',
  'subscription_save',
  'persona_settings',
  'persona_settings_batch',
  'outbound_message',
  'outbound_mail',
  'extension_write',
  'device_write'
];

export type AutonomousCallerRole =
  | 'main'
  | 'direction_leader'
  | 'background_supervisor'
  | 'supervised_task'
  | 'unknown';

export type AutonomousRollbackState = 'available' | 'rolled_back' | 'unsupported';

export type AutonomyAuditErrorKind =
  | ''
  | 'forbidden'
  | 'not_found'
  | 'not_reversible'
  | 'escalation_forbidden'
  | 'already_rolled_back'
  | 'rollback_conflict'
  | 'bad_request'
  | 'unavailable'
  | 'failed';

export interface AutonomousAuditEntry {
  readonly id: string;
  readonly recordedAt: string;
  readonly tier: string;
  readonly callerRole: AutonomousCallerRole;
  readonly callerMachineId: string;
  readonly callerSessionId: string;
  readonly actionKind: string;
  readonly toolName: string;
  readonly target: string;
  readonly summary: string;
  readonly beforeSummary: string;
  readonly afterSummary: string;
  readonly reversible: boolean;
  readonly rollbackState: AutonomousRollbackState;
  readonly rolledBackAt: string;
  readonly rollbackNote: string;
}

export interface AutonomousAuditFilter {
  readonly limit?: number;
  readonly actionKind?: string;
  readonly callerRole?: string;
  readonly reversible?: 'all' | 'true' | 'false';
}

export interface AutonomousAuditList {
  readonly entries: AutonomousAuditEntry[];
  readonly total: number;
}

export interface AutonomousRollbackResult {
  readonly entry?: AutonomousAuditEntry;
  readonly summary: string;
}

export interface FormattedAuditTimestamps {
  readonly recordedShort: string;
  readonly recordedExact: string;
  readonly rolledBackShort: string;
  readonly rolledBackExact: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function cleanStr(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function normalizeCallerRole(raw: string): AutonomousCallerRole {
  if (
    raw === 'main' ||
    raw === 'direction_leader' ||
    raw === 'background_supervisor' ||
    raw === 'supervised_task'
  ) {
    return raw;
  }
  return 'unknown';
}

function normalizeRollbackState(raw: string, reversible: boolean): AutonomousRollbackState {
  if (raw === 'available' || raw === 'rolled_back' || raw === 'unsupported') {
    return raw;
  }
  return reversible ? 'available' : 'unsupported';
}

export function autonomyAuditListPath(filter?: AutonomousAuditFilter): string {
  const params: string[] = [];
  if (filter) {
    if (filter.limit !== undefined && Number.isFinite(filter.limit) && filter.limit > 0) {
      params.push('limit=' + encodeURIComponent(String(Math.floor(filter.limit))));
    }
    const kind = (filter.actionKind || '').trim();
    if (kind && kind !== 'all') {
      params.push('action_kind=' + encodeURIComponent(kind));
    }
    const role = (filter.callerRole || '').trim();
    if (role && role !== 'all') {
      params.push('caller_role=' + encodeURIComponent(role));
    }
    if (filter.reversible === 'true' || filter.reversible === 'false') {
      params.push('reversible=' + filter.reversible);
    }
  }
  const base = '/api/v1/assistant/autonomy/audit';
  return params.length > 0 ? base + '?' + params.join('&') : base;
}

export function autonomyAuditRollbackPath(id: string): string {
  return '/api/v1/assistant/autonomy/audit/' + encodeURIComponent((id || '').trim()) + '/rollback';
}

export function autonomyAuditHeaders(manager: string): Record<string, string> | undefined {
  const clean = (manager || '').trim();
  if (!clean) return undefined;
  const headers: Record<string, string> = {};
  headers['X-Persona-Manager'] = clean;
  return headers;
}

function parseAutonomyAuditEntry(
  raw: Record<string, Object> | null | undefined
): AutonomousAuditEntry | undefined {
  const rec = asRecord(raw);
  const id = cleanStr(rec['id']);
  if (!id) return undefined;
  const reversible = rec['reversible'] === true;
  const rollbackState = normalizeRollbackState(cleanStr(rec['rollback_state']), reversible);
  return {
    id,
    recordedAt: cleanStr(rec['recorded_at']),
    tier: cleanStr(rec['tier']),
    callerRole: normalizeCallerRole(cleanStr(rec['caller_role'])),
    callerMachineId: cleanStr(rec['caller_machine_id']),
    callerSessionId: cleanStr(rec['caller_session_id']),
    actionKind: cleanStr(rec['action_kind']),
    toolName: cleanStr(rec['tool_name']),
    target: cleanStr(rec['target']),
    summary: cleanStr(rec['summary']),
    beforeSummary: cleanStr(rec['before_summary']),
    afterSummary: cleanStr(rec['after_summary']),
    reversible,
    rollbackState,
    rolledBackAt: cleanStr(rec['rolled_back_at']),
    rollbackNote: cleanStr(rec['rollback_note'])
  };
}

export function parseAutonomyAuditListResponse(
  raw: Record<string, Object> | null | undefined
): AutonomousAuditList {
  const rec = asRecord(raw);
  const rows = Array.isArray(rec['entries']) ? (rec['entries'] as Object[]) : [];
  const entries: AutonomousAuditEntry[] = [];
  const seen = new Set<string>();
  for (const row of rows) {
    const parsed = parseAutonomyAuditEntry(asRecord(row));
    if (parsed && !seen.has(parsed.id)) {
      seen.add(parsed.id);
      entries.push(parsed);
    }
  }
  const totalRaw = rec['total'];
  const total = typeof totalRaw === 'number' && Number.isFinite(totalRaw) && totalRaw >= entries.length
    ? Math.floor(totalRaw)
    : entries.length;
  return { entries, total };
}

export function parseAutonomyRollbackResponse(
  raw: Record<string, Object> | null | undefined
): AutonomousRollbackResult {
  const rec = asRecord(raw);
  const entry = parseAutonomyAuditEntry(asRecord(rec['entry']));
  return {
    entry,
    summary: cleanStr(rec['summary'])
  };
}

export function replaceRolledBackEntry(
  entries: AutonomousAuditEntry[],
  updated?: AutonomousAuditEntry,
  rollbackId?: string,
  rolledBackAt?: string
): AutonomousAuditEntry[] {
  const targetId = (updated?.id || rollbackId || '').trim();
  if (!targetId) return entries.slice();
  return entries.map((item: AutonomousAuditEntry): AutonomousAuditEntry => {
    if (item.id !== targetId) return item;
    if (updated) return updated;
    return {
      id: item.id,
      recordedAt: item.recordedAt,
      tier: item.tier,
      callerRole: item.callerRole,
      callerMachineId: item.callerMachineId,
      callerSessionId: item.callerSessionId,
      actionKind: item.actionKind,
      toolName: item.toolName,
      target: item.target,
      summary: item.summary,
      beforeSummary: item.beforeSummary,
      afterSummary: item.afterSummary,
      reversible: item.reversible,
      rollbackState: 'rolled_back',
      rolledBackAt: rolledBackAt || item.rolledBackAt,
      rollbackNote: item.rollbackNote
    };
  });
}

export function formatAutonomyAuditTimestamps(
  entry: AutonomousAuditEntry,
  nowMs: number,
  locale: string,
  timeZone?: string
): FormattedAuditTimestamps {
  const recordedShort = entry.recordedAt ? formatWhen(entry.recordedAt, nowMs, locale, timeZone) : '';
  const recordedExact = entry.recordedAt ? formatWhenExact(entry.recordedAt, locale, timeZone, nowMs) : '';
  const rolledBackShort = entry.rolledBackAt ? formatWhen(entry.rolledBackAt, nowMs, locale, timeZone) : '';
  const rolledBackExact = entry.rolledBackAt ? formatWhenExact(entry.rolledBackAt, locale, timeZone, nowMs) : '';
  return { recordedShort, recordedExact, rolledBackShort, rolledBackExact };
}

export function actionKindLabelKey(kind: string): string {
  switch ((kind || '').trim()) {
    case 'task_plan': return 'autonomy_kind_task_plan';
    case 'agent_permission': return 'autonomy_kind_agent_permission';
    case 'agent_plan': return 'autonomy_kind_agent_plan';
    case 'schedule_followup': return 'autonomy_kind_schedule_followup';
    case 'schedule_routine': return 'autonomy_kind_schedule_routine';
    case 'schedule_routine_check': return 'autonomy_kind_schedule_routine_check';
    case 'watch_source': return 'autonomy_kind_watch_source';
    case 'park_watch': return 'autonomy_kind_park_watch';
    case 'repository_add': return 'autonomy_kind_repository_add';
    case 'external_sources_write': return 'autonomy_kind_external_sources_write';
    case 'subscription_save': return 'autonomy_kind_subscription_save';
    case 'persona_settings': return 'autonomy_kind_persona_settings';
    case 'persona_settings_batch': return 'autonomy_kind_persona_settings_batch';
    case 'outbound_message': return 'autonomy_kind_outbound_message';
    case 'outbound_mail': return 'autonomy_kind_outbound_mail';
    case 'extension_write': return 'autonomy_kind_extension_write';
    case 'device_write': return 'autonomy_kind_device_write';
    default: return 'autonomy_kind_other';
  }
}

export function callerRoleLabelKey(role: string): string {
  switch ((role || '').trim()) {
    case 'main': return 'autonomy_role_main';
    case 'direction_leader': return 'autonomy_role_direction_leader';
    case 'background_supervisor': return 'autonomy_role_background_supervisor';
    case 'supervised_task': return 'autonomy_role_supervised_task';
    default: return 'autonomy_role_unknown';
  }
}

export function rollbackStateLabelKey(state: AutonomousRollbackState): string {
  switch (state) {
    case 'available': return 'autonomy_state_available';
    case 'rolled_back': return 'autonomy_state_rolled_back';
    default: return 'autonomy_state_unsupported';
  }
}

function auditBodyText(rawBody: string): string {
  const clean = (rawBody || '').trim();
  if (!clean) return '';
  try {
    const parsed = asRecord(JSON.parse(clean) as Object);
    const parts: string[] = [
      cleanStr(parsed['code']),
      cleanStr(parsed['error']),
      cleanStr(parsed['message'])
    ].filter((s: string) => !!s);
    if (parts.length > 0) return parts.join(' ').toLowerCase();
  } catch (_) {}
  return clean.toLowerCase();
}

export function classifyAutonomyAuditError(
  status: number,
  code: string,
  rawBody: string = ''
): AutonomyAuditErrorKind {
  const cleanCode = (code || '').trim().toLowerCase();
  const bodyDetail = auditBodyText(rawBody);
  const text = (cleanCode + ' ' + bodyDetail).trim();
  if (status === 403 || text.includes('forbidden')) return 'forbidden';
  if (status === 404 || text.includes('not_found') || text.includes('not found')) return 'not_found';
  if (text.includes('already_rolled_back') || text.includes('already rolled back')) return 'already_rolled_back';
  if (text.includes('escalation') || text.includes('orchestration_policy')) return 'escalation_forbidden';
  if (
    text.includes('not_reversible') ||
    text.includes('not reversible') ||
    text.includes('unsupported')
  ) {
    return 'not_reversible';
  }
  if (status === 409 || text.includes('conflict')) return 'rollback_conflict';
  if (status === 400) return 'bad_request';
  if (status === 503 || status === 0 || text.includes('unavailable')) return 'unavailable';
  return 'failed';
}

export function autonomyAuditErrorKey(kind: AutonomyAuditErrorKind): string {
  switch (kind) {
    case 'forbidden': return 'autonomy_error_forbidden';
    case 'not_found': return 'autonomy_error_not_found';
    case 'not_reversible': return 'autonomy_error_not_reversible';
    case 'escalation_forbidden': return 'autonomy_error_escalation';
    case 'already_rolled_back': return 'autonomy_error_already_rolled_back';
    case 'rollback_conflict': return 'autonomy_error_conflict';
    case 'bad_request': return 'autonomy_error_bad_request';
    case 'unavailable': return 'autonomy_error_unavailable';
    case 'failed': return 'autonomy_error_failed';
    default: return '';
  }
}

export function isAutopullIdleDirectionsSupported(
  assistantData: Record<string, Object> | null | undefined
): boolean {
  if (!assistantData) return false;
  return typeof assistantData['autopull_idle_directions'] === 'boolean';
}

export function resolveAutopullIdleDirections(
  assistantData: Record<string, Object> | null | undefined,
  fallback: boolean = false
): boolean {
  if (!assistantData) return fallback;
  const val = assistantData['autopull_idle_directions'];
  return typeof val === 'boolean' ? val : fallback;
}

export function buildAutopullIdleDirectionsPayload(enabled: boolean): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['autopull_idle_directions'] = enabled === true;
  return payload;
}
