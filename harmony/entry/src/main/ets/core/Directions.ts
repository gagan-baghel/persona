/**
 * Pure TypeScript Directions Tree & Direction Page helpers aligned with
 * `apple/Shared/DirectionTree.swift`, `apple/Shared/DirectionSessions.swift`,
 * and `apple/Persona/Views/Assistant/DirectionPage.swift`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export type DirectionTaskState = 'needs_you' | 'review' | 'stuck' | 'working' | 'planned';

export interface DirectionCounts {
  readonly working: number;
  readonly needs_you: number;
  readonly stuck: number;
  readonly review: number;
  readonly user_check: number;
  readonly planned: number;
  readonly done: number;
}

export interface DirectionAgentNode {
  readonly machine_id: string;
  readonly session_id: string;
  readonly title: string;
  readonly agent: string;
  readonly state: string;
  readonly children: DirectionAgentNode[];
}

export interface DirectionAgentLine {
  readonly node: DirectionAgentNode;
  readonly depth: number;
  readonly hasChildren: boolean;
}

export interface DirectionTaskNode {
  readonly id: string;
  readonly title: string;
  readonly state: DirectionTaskState;
  readonly agents: DirectionAgentNode[];
}

export type FiledSessionStandingKind =
  | 'needs_you'
  | 'working'
  | 'unread'
  | 'offline'
  | 'computer_offline'
  | 'list_unknown'
  | 'not_listed'
  | 'computer_removed'
  | 'unknown';

export interface DirectionFiledSession {
  readonly machine_id: string;
  readonly session_id: string;
  readonly title: string;
  readonly source: string;
  readonly at: string;
  readonly state: string;
  readonly assistant: boolean;
}

export interface DirectionNode {
  readonly id: string;
  readonly name: string;
  readonly secretary: boolean;
  readonly counts: DirectionCounts;
  readonly running: boolean;
  readonly tasks: DirectionTaskNode[];
  readonly external: boolean;
  readonly machine_id: string;
  readonly session_id: string;
  readonly sessions: DirectionFiledSession[];
}

export interface DirectionTreeData {
  readonly directions: DirectionNode[];
  readonly conversations: DirectionNode[];
}

export type DirectionTreeStatus = 'idle' | 'loading' | 'ready' | 'unsupported' | 'error';
export type DirectionHome = 'main' | 'pinned' | 'conversation';

export interface DirectionDetailRead {
  readonly id: string;
  readonly name: string;
  readonly ended_at: string;
  readonly sessions: DirectionFiledSession[];
  readonly sessions_unavailable: boolean;
}

export interface DirectionStandingInfo {
  readonly kind: FiledSessionStandingKind;
  readonly tone: 'needs' | 'working' | 'unread' | 'neutral';
  readonly labelKey: string;
  readonly at: string;
}

export const DIRECTION_FIRST_COUNT = 5;
const KNOWN_TASK_STATES: readonly string[] = ['needs_you', 'review', 'stuck', 'working', 'planned'];
const DIRECTION_NOT_FOUND_CODES: readonly string[] = ['session_not_found', 'machine_not_found', 'direction_not_found'];

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const v = rec[key];
  return typeof v === 'string' ? v : fallback;
}

function num(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const v = rec[key];
  return typeof v === 'number' && Number.isFinite(v) ? Math.max(0, Math.floor(v)) : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const v = rec[key];
  return typeof v === 'boolean' ? v : fallback;
}

export function directionTreePath(conversationHomes: boolean = false): string {
  const path = '/api/v1/assistant/directions/tree';
  return conversationHomes ? path + '?conversation_homes=1' : path;
}

export function directionDetailPath(id: string): string {
  return '/api/v1/assistant/directions/' + encodeURIComponent((id || '').trim());
}

export function isDirectionsRouteMissing(status: number, code: string): boolean {
  if (status !== 404 && status !== 405) return false;
  return !DIRECTION_NOT_FOUND_CODES.includes((code || '').trim());
}

function parseCounts(raw: Object | undefined): DirectionCounts {
  const rec = asRecord(raw);
  return {
    working: num(rec, 'working'),
    needs_you: num(rec, 'needs_you'),
    stuck: num(rec, 'stuck'),
    review: num(rec, 'review'),
    user_check: num(rec, 'user_check'),
    planned: num(rec, 'planned'),
    done: num(rec, 'done')
  };
}

function parseAgentNode(raw: Object | undefined): DirectionAgentNode | null {
  const rec = asRecord(raw);
  const machineId = str(rec, 'machine_id');
  const sessionId = str(rec, 'session_id');
  if (!sessionId) return null;
  const rawChildren = Array.isArray(rec['children']) ? (rec['children'] as Object[]) : [];
  const children: DirectionAgentNode[] = [];
  for (const child of rawChildren) {
    const parsed = parseAgentNode(child);
    if (parsed) children.push(parsed);
  }
  return {
    machine_id: machineId,
    session_id: sessionId,
    title: str(rec, 'title'),
    agent: str(rec, 'agent'),
    state: str(rec, 'state'),
    children
  };
}

function parseTaskNode(raw: Object | undefined): DirectionTaskNode | null {
  const rec = asRecord(raw);
  const id = str(rec, 'id');
  if (!id) return null;
  const rawState = str(rec, 'state', 'working');
  const state = (KNOWN_TASK_STATES.includes(rawState) ? rawState : 'working') as DirectionTaskState;
  const rawAgents = Array.isArray(rec['agents']) ? (rec['agents'] as Object[]) : [];
  const agents: DirectionAgentNode[] = [];
  for (const item of rawAgents) {
    const parsed = parseAgentNode(item);
    if (parsed) agents.push(parsed);
  }
  return {
    id,
    title: str(rec, 'title'),
    state,
    agents
  };
}

export function parseFiledSession(raw: Object | undefined): DirectionFiledSession | null {
  const rec = asRecord(raw);
  const machineId = str(rec, 'machine_id');
  const sessionId = str(rec, 'session_id');
  if (!sessionId) return null;
  return {
    machine_id: machineId,
    session_id: sessionId,
    title: str(rec, 'title'),
    source: str(rec, 'source'),
    at: str(rec, 'at'),
    state: str(rec, 'state'),
    assistant: bool(rec, 'assistant')
  };
}

export function emptyDirectionTree(): DirectionTreeData {
  return { directions: [], conversations: [] };
}

function parseDirectionNodes(raw: Object | undefined): DirectionNode[] {
  const rows = Array.isArray(raw) ? raw as Object[] : [];
  const nodes: DirectionNode[] = [];
  for (const item of rows) {
    const rec = asRecord(item);
    const id = str(rec, 'id');
    const secretary = bool(rec, 'secretary', false);
    if (!id && !secretary) continue;
    const counts = parseCounts(rec['counts']);
    const running = rec['running'] !== undefined ? bool(rec, 'running', false) : counts.working > 0;
    const rawTasks = Array.isArray(rec['tasks']) ? (rec['tasks'] as Object[]) : [];
    const tasks: DirectionTaskNode[] = [];
    for (const taskItem of rawTasks) {
      const parsedTask = parseTaskNode(taskItem);
      if (parsedTask) tasks.push(parsedTask);
    }
    const rawSessions = Array.isArray(rec['sessions']) ? (rec['sessions'] as Object[]) : [];
    const sessions: DirectionFiledSession[] = [];
    for (const sessionItem of rawSessions) {
      const parsedSession = parseFiledSession(sessionItem);
      if (parsedSession) sessions.push(parsedSession);
    }
    nodes.push({
      id,
      name: str(rec, 'name'),
      secretary,
      counts,
      running,
      tasks,
      external: bool(rec, 'external', false),
      machine_id: str(rec, 'machine_id'),
      session_id: str(rec, 'session_id'),
      sessions
    });
  }
  return nodes;
}

export function parseDirectionTreeResponse(raw: Record<string, Object>): DirectionTreeData {
  const directions = parseDirectionNodes(raw['directions']);
  const claimedIds = new Set<string>(directions.map((node: DirectionNode) => node.id));
  const conversations = parseDirectionNodes(raw['conversations']).filter((node: DirectionNode) => {
    if (node.secretary || node.external || claimedIds.has(node.id)) return false;
    claimedIds.add(node.id);
    return true;
  });
  return { directions, conversations };
}

export function directionNodeForHome(tree: DirectionTreeData, home: DirectionHome, id: string = ''): DirectionNode | undefined {
  if (home === 'main') {
    return tree.directions.find((node: DirectionNode) => node.secretary && (!id || id === node.id));
  }
  if (home === 'pinned') {
    return tree.directions.find((node: DirectionNode) => !node.secretary && !node.external && node.id === id);
  }
  return tree.conversations.find((node: DirectionNode) => node.id === id);
}

export function directionHasChildren(node: DirectionNode | undefined): boolean {
  return node !== undefined && (node.tasks.length > 0 || node.sessions.length > 0);
}

export function directionAttentionCount(node: DirectionNode): number {
  return node.counts.needs_you;
}

export function parseDirectionDetailResponse(raw: Record<string, Object>): DirectionDetailRead {
  const rawSessions = Array.isArray(raw['sessions']) ? (raw['sessions'] as Object[]) : [];
  const sessions: DirectionFiledSession[] = [];
  for (const item of rawSessions) {
    const parsed = parseFiledSession(item);
    if (parsed) sessions.push(parsed);
  }
  return {
    id: str(raw, 'id'),
    name: str(raw, 'name'),
    ended_at: str(raw, 'ended_at'),
    sessions: sortFiledSessions(sessions),
    sessions_unavailable: bool(raw, 'sessions_unavailable', false)
  };
}

export function directionActiveCount(direction: DirectionNode): number {
  const c = direction.counts;
  const fromCounts = c.working + c.needs_you + c.stuck + c.review + c.planned;
  return fromCounts > 0 ? fromCounts : direction.tasks.length;
}

export function directionDoneCount(direction: DirectionNode): number {
  return direction.counts.done > 0 ? direction.counts.done : direction.counts.review;
}

export function flattenTaskAgents(task: DirectionTaskNode, openedIds?: readonly string[]): DirectionAgentLine[] {
  const out: DirectionAgentLine[] = [];
  const seen = new Set<string>();
  const walk = (nodes: readonly DirectionAgentNode[], depth: number): void => {
    for (const n of nodes) {
      const key = n.machine_id + '/' + n.session_id;
      if (seen.has(key)) continue;
      seen.add(key);
      out.push({ node: n, depth, hasChildren: n.children.length > 0 });
      if (!openedIds || openedIds.includes(key)) {
        walk(n.children, depth + 1);
      }
    }
  };
  walk(task.agents, 0);
  return out;
}

export function directionTaskAgents(task: DirectionTaskNode, placed: Set<string> = new Set<string>()): DirectionAgentLine[] {
  const out: DirectionAgentLine[] = [];
  const walk = (nodes: readonly DirectionAgentNode[], depth: number): void => {
    for (const node of nodes) {
      const at = node.session_id.indexOf('@');
      if (at > 0 && at < node.session_id.length - 1) continue;
      const key = JSON.stringify([node.machine_id, node.session_id]);
      if (placed.has(key)) {
        walk(node.children, depth);
        continue;
      }
      placed.add(key);
      out.push({ node, depth, hasChildren: node.children.length > 0 });
      walk(node.children, depth + 1);
    }
  };
  walk(task.agents, 0);
  return out;
}

export function directionTaskSingleAgent(lines: readonly DirectionAgentLine[]): DirectionAgentNode | undefined {
  return lines.length === 1 ? lines[0].node : undefined;
}

function filedSessionOrderRank(state: string): number {
  if (state === 'needs_you' || state === 'blocked') return 0;
  if (state === 'working' || state === 'running') return 1;
  return 2;
}

export function sortFiledSessions(sessions: readonly DirectionFiledSession[]): DirectionFiledSession[] {
  const out = sessions.slice();
  out.sort((a: DirectionFiledSession, b: DirectionFiledSession) => {
    const ra = filedSessionOrderRank(a.state);
    const rb = filedSessionOrderRank(b.state);
    if (ra !== rb) return ra - rb;
    const ta = Date.parse(a.at);
    const tb = Date.parse(b.at);
    const na = Number.isFinite(ta) ? ta : 0;
    const nb = Number.isFinite(tb) ? tb : 0;
    if (na !== nb) return nb - na;
    return a.session_id.localeCompare(b.session_id);
  });
  return out;
}

export function shownFiledSessions(
  sessions: readonly DirectionFiledSession[],
  showAll: boolean,
  folded: boolean = false
): DirectionFiledSession[] {
  if (folded) return [];
  if (showAll) return sessions.slice();
  return sessions.slice(0, DIRECTION_FIRST_COUNT);
}

export function resolveFiledSessionStanding(
  session: DirectionFiledSession,
  liveState: string = ''
): DirectionStandingInfo {
  const s = (session.state || '').trim();
  if (s === 'computer_offline') {
    return { kind: 'computer_offline', tone: 'neutral', labelKey: 'offline', at: '' };
  }
  if (s === 'list_unknown') {
    return { kind: 'list_unknown', tone: 'neutral', labelKey: 'directions_standing_not_known', at: '' };
  }
  if (s === 'not_listed') {
    return { kind: 'not_listed', tone: 'neutral', labelKey: 'directions_standing_added', at: session.at };
  }
  if (s === 'computer_removed') {
    return { kind: 'computer_removed', tone: 'neutral', labelKey: 'directions_standing_computer_removed', at: '' };
  }
  const effective = (liveState || s).trim().toLowerCase();
  if (effective === 'needs_you' || effective === 'blocked') {
    return { kind: 'needs_you', tone: 'needs', labelKey: 'needs_you', at: '' };
  }
  if (effective === 'working' || effective === 'running') {
    return { kind: 'working', tone: 'working', labelKey: 'working', at: '' };
  }
  if (effective === 'unread' || effective === 'done') {
    return { kind: 'unread', tone: 'unread', labelKey: 'agent_group_unread', at: '' };
  }
  if (effective === 'offline' || effective === 'idle') {
    return { kind: 'offline', tone: 'neutral', labelKey: 'idle', at: '' };
  }
  return { kind: 'unknown', tone: 'neutral', labelKey: '', at: '' };
}

export function directionTaskStateLabelKey(state: DirectionTaskState): string {
  switch (state) {
    case 'needs_you': return 'needs_you';
    case 'review': return 'directions_task_review';
    case 'stuck': return 'directions_task_stuck';
    case 'working': return 'working';
    case 'planned': return 'directions_task_planned';
  }
}

export function directionTaskStateTone(state: DirectionTaskState): 'needs' | 'working' | 'danger' | 'neutral' {
  switch (state) {
    case 'needs_you': return 'needs';
    case 'review': return 'working';
    case 'stuck': return 'danger';
    case 'working': return 'working';
    case 'planned': return 'neutral';
  }
}
