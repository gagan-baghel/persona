import { formatWhenAhead, formatWhenExact, parseTimeMs } from './TimeRule.ts';

/**
 * Pure TypeScript Agent Communication Grants helpers (`#22499`, `agent-communication-grants`).
 * Zero ArkUI / `@kit.*` imports so host Node test suites can import directly.
 */

export const AGENT_COMM_POLL_INTERVAL_MS: number = 1500;
export const AGENT_COMM_POLL_TIMEOUT_MS: number = 60000;

export type AgentCommunicationIdentity = 'bot' | 'user';
export type OutboundApprovalPollStatus = 'pending' | 'approved' | 'declined' | 'failed' | 'unknown';
export type GrantDeadlineStatus = 'none' | 'active' | 'expired';
export type AgentCommunicationErrorKind =
  | ''
  | 'forbidden'
  | 'conflict'
  | 'bad_request'
  | 'unavailable'
  | 'already_removed'
  | 'failed';

export interface OutboundMessagesState {
  readonly identity: AgentCommunicationIdentity;
  readonly privacy: string;
  readonly agentCommunication: boolean;
  readonly approvalId: string;
}

export interface OutboundTogglePostResult {
  readonly status: 'pending' | 'unchanged' | 'unknown';
  readonly approvalId: string;
}

export interface AgentCommunicationDelegation {
  readonly machineId: string;
  readonly sessionId: string;
  readonly todoId: string;
  readonly recipients: string[];
  readonly topic: string;
  readonly expiresAt: string;
  readonly allowGroups: boolean;
  readonly allowEveryone: boolean;
}

export interface AgentCommunicationGrant {
  readonly id: string;
  readonly grantedAt: string;
  readonly reversible: boolean;
  readonly actions: string[];
  readonly source: string;
  readonly channel: string;
  readonly target: string;
  readonly scenario: string;
  readonly identity: AgentCommunicationIdentity;
  readonly delegation: AgentCommunicationDelegation;
}

export interface AgentCommunicationGrantList {
  readonly revision: number;
  readonly grants: AgentCommunicationGrant[];
}

export interface AgentCommunicationScopeFilter {
  readonly todoId?: string;
  readonly machineId?: string;
  readonly sessionId?: string;
  readonly includeExpired?: boolean;
  readonly nowMs?: number;
}

export interface GrantDeadlineDisplay {
  readonly status: GrantDeadlineStatus;
  readonly exactTime: string;
  readonly aheadText: string;
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function cleanStr(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function cleanBool(value: Object | undefined): boolean {
  return value === true;
}

function cleanStringArray(value: Object | undefined): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const item of value as Object[]) {
    if (typeof item === 'string') {
      const clean = item.trim();
      if (clean && !seen.has(clean)) {
        seen.add(clean);
        out.push(clean);
      }
    }
  }
  return out;
}

function normalizeIdentity(value: Object | undefined): AgentCommunicationIdentity {
  return cleanStr(value) === 'user' ? 'user' : 'bot';
}

export function outboundMessagesPath(approvalId?: string): string {
  const clean = (approvalId || '').trim();
  if (!clean) return '/api/v1/assistant/outbound-messages';
  return '/api/v1/assistant/outbound-messages?approval=' + encodeURIComponent(clean);
}

export function agentCommunicationGrantsPath(): string {
  return '/api/v1/assistant/standing-authorizations';
}

export function revokeAgentCommunicationGrantPath(id: string): string {
  return '/api/v1/assistant/standing-authorizations/' + encodeURIComponent((id || '').trim());
}

export function agentCommunicationHeaders(manager: string): Record<string, string> | undefined {
  const clean = (manager || '').trim();
  if (!clean) return undefined;
  const headers: Record<string, string> = {};
  headers['X-Persona-Manager'] = clean;
  return headers;
}

export function parseOutboundMessagesResponse(
  raw: Record<string, Object> | null | undefined
): OutboundMessagesState {
  const rec = asRecord(raw);
  return {
    identity: normalizeIdentity(rec['identity']),
    privacy: cleanStr(rec['privacy']),
    // Built-in default-off enforcement: only strict boolean `true` enables agent communication.
    agentCommunication: rec['agent_communication'] === true,
    approvalId: cleanStr(rec['approval_id'])
  };
}

export function buildToggleAgentCommunicationPayload(enabled: boolean): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['agent_communication'] = enabled === true;
  return payload;
}

export function parseOutboundTogglePostResponse(
  raw: Record<string, Object> | null | undefined
): OutboundTogglePostResult {
  const rec = asRecord(raw);
  const rawStatus = cleanStr(rec['status']);
  const status: 'pending' | 'unchanged' | 'unknown' =
    rawStatus === 'pending' || rawStatus === 'unchanged' ? rawStatus : 'unknown';
  return {
    status,
    approvalId: cleanStr(rec['approval_id'])
  };
}

export function parseOutboundApprovalPollResponse(
  raw: Record<string, Object> | null | undefined
): OutboundApprovalPollStatus {
  const rec = asRecord(raw);
  const s = cleanStr(rec['status']);
  if (s === 'pending' || s === 'approved' || s === 'declined' || s === 'failed') return s;
  return 'unknown';
}

export function extractAgentCommunicationGrants(
  raw: Record<string, Object> | null | undefined
): AgentCommunicationGrantList {
  const rec = asRecord(raw);
  const revRaw = rec['revision'];
  const revision = typeof revRaw === 'number' && Number.isFinite(revRaw)
    ? Math.max(0, Math.floor(revRaw))
    : 0;
  const rows = Array.isArray(rec['authorizations']) ? (rec['authorizations'] as Object[]) : [];
  const grants: AgentCommunicationGrant[] = [];
  const seen = new Set<string>();
  for (const item of rows) {
    const auth = asRecord(item);
    const id = cleanStr(auth['id']);
    if (!id || seen.has(id)) continue;
    const messages = asRecord(auth['messages']);
    const delegationRec = asRecord(messages['delegation']);
    if (Object.keys(delegationRec).length === 0) continue;

    const recipients = cleanStringArray(delegationRec['recipients']);
    const machineId = cleanStr(delegationRec['machine_id']);
    const sessionId = cleanStr(delegationRec['session_id']);
    const todoId = cleanStr(delegationRec['todo_id']);
    const topic = cleanStr(delegationRec['topic']);
    const expiresAt = cleanStr(delegationRec['expires_at']);
    if (recipients.length === 0 && !topic && !machineId && !sessionId && !expiresAt) {
      continue;
    }

    seen.add(id);
    grants.push({
      id,
      grantedAt: cleanStr(auth['granted_at']),
      reversible: auth['reversible'] !== false,
      actions: cleanStringArray(auth['actions']),
      source: cleanStr(auth['source']),
      channel: cleanStr(messages['channel']),
      target: cleanStr(messages['target']),
      scenario: cleanStr(messages['scenario']),
      identity: normalizeIdentity(messages['identity']),
      delegation: {
        machineId,
        sessionId,
        todoId,
        recipients,
        topic,
        expiresAt,
        allowGroups: cleanBool(delegationRec['allow_groups']),
        allowEveryone: cleanBool(delegationRec['allow_everyone'])
      }
    });
  }
  return { revision, grants };
}

function grantDeadlineStatus(expiresAt: string, nowMs: number = Date.now()): GrantDeadlineStatus {
  const clean = (expiresAt || '').trim();
  if (!clean) return 'none';
  const parsed = parseTimeMs(clean);
  if (parsed === null) return 'none';
  return parsed <= nowMs ? 'expired' : 'active';
}

export function formatGrantDeadlineDisplay(
  expiresAt: string,
  nowMs: number,
  locale: string,
  timeZone?: string
): GrantDeadlineDisplay {
  const clean = (expiresAt || '').trim();
  const status = grantDeadlineStatus(clean, nowMs);
  if (!clean) {
    return { status: 'none', exactTime: '', aheadText: '' };
  }
  const exactTime = formatWhenExact(clean, locale, timeZone, nowMs);
  const aheadText = status === 'active' ? formatWhenAhead(clean, locale, nowMs) : '';
  return { status, exactTime, aheadText };
}

export function filterAgentCommunicationGrants(
  grants: AgentCommunicationGrant[],
  filter?: AgentCommunicationScopeFilter
): AgentCommunicationGrant[] {
  const todoId = (filter?.todoId || '').trim();
  const machineId = (filter?.machineId || '').trim();
  const sessionId = (filter?.sessionId || '').trim();
  const includeExpired = filter?.includeExpired !== false;
  const nowMs = filter?.nowMs !== undefined ? filter.nowMs : Date.now();
  return grants.filter((grant: AgentCommunicationGrant): boolean => {
    const d = grant.delegation;
    if (todoId && d.todoId !== todoId) return false;
    if (machineId && d.machineId !== machineId) return false;
    if (sessionId && d.sessionId !== sessionId) return false;
    if (!includeExpired && grantDeadlineStatus(d.expiresAt, nowMs) === 'expired') return false;
    return true;
  });
}

export function removeRevokedAgentCommunicationGrant(
  grants: AgentCommunicationGrant[],
  revokedId: string
): AgentCommunicationGrant[] {
  const target = (revokedId || '').trim();
  if (!target) return grants.slice();
  return grants.filter((grant: AgentCommunicationGrant): boolean => grant.id !== target);
}

function combinedBodyDetail(rawBody: string): string {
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

export function classifyOutboundError(
  status: number,
  code: string,
  rawBody: string = ''
): AgentCommunicationErrorKind {
  const cleanCode = (code || '').trim().toLowerCase();
  const detail = combinedBodyDetail(rawBody);
  const text = (cleanCode + ' ' + detail).trim();
  if (status === 403 || text.includes('forbidden')) return 'forbidden';
  if (status === 409 || text.includes('conflict')) return 'conflict';
  if (status === 400 || text.includes('invalid') || text.includes('bad_')) return 'bad_request';
  if (status === 503 || status === 0 || text.includes('unavailable')) return 'unavailable';
  return 'failed';
}

export function classifyRevokeAgentCommunicationError(
  status: number,
  code: string,
  rawBody: string = ''
): AgentCommunicationErrorKind {
  const cleanCode = (code || '').trim().toLowerCase();
  const detail = combinedBodyDetail(rawBody);
  const text = (cleanCode + ' ' + detail).trim();
  if (status === 404 || text.includes('not_found') || text.includes('not found')) return 'already_removed';
  return classifyOutboundError(status, code, rawBody);
}
