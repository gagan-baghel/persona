import type { AgentView } from './AgentViewWire';
import { AgentViewCard, agentViews } from './AgentViews';
import { ResourceRow, Wire } from './Wire';

/** Routing and visibility feed the badge. Question evidence is available to the matching Needs You row. */
export class AgentAttentionCard {
  readonly id: string;
  readonly machine: string;
  readonly session: string;
  readonly kind: string;
  readonly held: boolean;
  readonly hidden: boolean;
  readonly contextView?: Record<string, Object>;
  readonly contextQuestion: string;
  readonly contextCreatedAt: number;

  constructor(id: string, machine: string, session: string, kind: string, held: boolean, hidden: boolean,
    contextView?: Record<string, Object>, contextQuestion: string = '', contextCreatedAt: number = 0) {
    this.id = id;
    this.machine = machine;
    this.session = session;
    this.kind = kind;
    this.held = held;
    this.hidden = hidden;
    this.contextView = contextView;
    this.contextQuestion = contextQuestion;
    this.contextCreatedAt = contextCreatedAt;
  }
}

export function agentAttentionCards(input: Record<string, Object>[], manager: string): AgentAttentionCard[] {
  const result: AgentAttentionCard[] = [];
  const seen = new Set<string>();
  for (const envelope of input) {
    const nested = Wire.object(envelope, 'interaction');
    const card = Object.keys(nested).length ? nested : envelope;
    const owner = Wire.text(envelope, 'manager') || Wire.text(envelope, 'manager_id') ||
      Wire.text(card, 'manager') || Wire.text(card, 'manager_id') || manager;
    const id = Wire.text(card, 'id');
    const machine = Wire.text(card, 'machine_id') || Wire.text(envelope, 'machine_id');
    const session = Wire.text(card, 'session_id') || Wire.text(envelope, 'session_id');
    const key = JSON.stringify([machine, session, id]);
    const status = Wire.text(envelope, 'status') || Wire.text(card, 'status');
    if (owner !== manager || !id || !machine || seen.has(key) ||
      ['resolved', 'closed', 'expired', 'dismissed', 'cancelled'].includes(status)) continue;

    seen.add(key);
    const kind = Wire.text(card, 'kind') || Wire.text(envelope, 'kind');
    // Neither a supervised card nor a question the assistant is answering should ring the Agents badge.
    const held = Wire.bool(card, 'delegating') || Wire.bool(envelope, 'delegating');
    const hidden = Wire.bool(card, 'hidden_by_directory') || Wire.bool(envelope, 'hidden_by_directory') ||
      Wire.bool(card, 'muted') || Wire.bool(envelope, 'muted');
    const expires = Date.parse(Wire.text(card, 'expires_at'));
    const context = kind === 'question' && Wire.text(card, 'tool_name') === 'ask_user' && !held && !hidden &&
      !Wire.bool(card, 'private') && !Wire.text(card, 'mirror_of') &&
      (!Number.isFinite(expires) || expires <= 0 || expires > Date.now()) ? Wire.object(card, 'context_view') : undefined;
    const fallback = context ? Wire.text(context, 'fallback') : '';
    if (context && fallback.length <= 4000 && fallback.trim() && Array.from(fallback).length <= 2000) {
      const question = Wire.rows(card, 'questions')[0];
      result.push(new AgentAttentionCard(id, machine, session, kind, held, hidden, context,
        question ? Wire.text(question, 'question') : '', Date.parse(Wire.text(card, 'created_at')) || 0));
    } else result.push(new AgentAttentionCard(id, machine, session, kind, held, hidden));
  }
  return result;
}

function sessionKey(machine: string, session: string): string {
  return machine + '/' + session;
}

export interface AssistantQuestionEvidenceRow {
  card: AgentAttentionCard;
  row: ResourceRow;
}

/** Route evidence through its Assistant chat. The open chat already presents its question in the transcript. */
export function assistantQuestionEvidenceRows(cards: AgentAttentionCard[], conversations: ResourceRow[], current: ResourceRow,
  hub: string, manager: string): AssistantQuestionEvidenceRow[] {
  const currentTarget = current.kind === 'conversation' ? sessionKey(current.machine, current.session || current.id) : '';
  const chats = new Map<string, ResourceRow>();
  for (const row of conversations) {
    if (row.kind !== 'conversation' || !row.machine || !row.id ||
      row.group && row.group !== hub || row.manager && row.manager !== manager) continue;
    const data = row.readData();
    if (Wire.bool(data, 'archived') || Wire.bool(data, 'deleted') || Wire.bool(data, 'muted')) continue;
    const target = sessionKey(row.machine, row.session || row.id);
    if (target !== currentTarget) chats.set(target, row);
  }
  const matches: AssistantQuestionEvidenceRow[] = [];
  for (const card of cards) {
    if (!card.contextView) continue;
    const row = chats.get(sessionKey(card.machine, card.session));
    if (row) matches.push({ row: row, card: card });
  }
  return matches;
}

/**
 * The Agents badge: the Needs you rows of one connected Hub and assistant, independent of active list filters. A
 * session counts when its view says so (`Session.view.counted`, else the core's fallback); a card no session stands
 * for is a row of its own, as AgentsNeedsYou.rows on iPhone (`spec/fixtures/needs-you`).
 */
export function waitingAgentBadge(rows: ResourceRow[], todos: ResourceRow[], cards: AgentAttentionCard[],
  group: string, manager: string, muted: (row: ResourceRow, space: string) => boolean, authoritative: boolean): number {
  const quietTodos = new Set<string>();
  const quiet = new Set<string>();
  for (const todo of todos) {
    if (todo.group && todo.group !== group || todo.manager && todo.manager !== manager) continue;
    const data = todo.data();
    if (!Wire.bool(data, 'quiet')) continue;
    quietTodos.add(todo.id);
    for (const agent of Wire.rows(data, 'agents')) quiet.add(sessionKey(Wire.text(agent, 'machine_id'), Wire.text(agent, 'session_id')));
  }
  const sessions = rows.filter((row: ResourceRow): boolean =>
    row.kind === 'session' && (!row.group || row.group === group) && (!row.manager || row.manager === manager));
  for (const row of sessions) {
    if (quietTodos.has(row.badgeFields().quietTodo)) quiet.add(sessionKey(row.machine, row.session || row.id));
  }
  const known = authoritative ? cards.filter((card: AgentAttentionCard): boolean => !card.hidden && !!card.session)
    .map((card: AgentAttentionCard): AgentViewCard => {
      const view = new AgentViewCard();
      view.machine_id = card.machine; view.session_id = card.session; view.id = card.id; view.kind = card.kind;
      view.delegating = card.held;
      return view;
    }) : undefined;
  const views = agentViews(sessions, known, (row: ResourceRow): boolean => muted(row, row.badgeFields().space), quiet);
  let count = views.filter((view: AgentView): boolean => view.counted === true).length;
  const sessionless = new Set<string>();
  for (const card of cards) {
    if (!card.session && !card.held && !card.hidden) sessionless.add(JSON.stringify([card.machine, card.id]));
  }
  count += sessionless.size;
  return count;
}
