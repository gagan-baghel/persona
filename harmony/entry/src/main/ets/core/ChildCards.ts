// A child session (a Codex subagent, an Agent a Paseo Agent created) as a card in its parent's chat, ported from web
// lib/child-sessions.ts `foldedChildren`, lib/child-cards.ts `placeChildren` and views/chat/ChildSessionCard.tsx
// `childStatus`. The parent's transcript names no call for such a child, so the card is built from the child's own row
// and placed by when the child started: under the last work (else reply) of the exchange that was going on then.
// A tab team's workers and the side sessions have panels of their own and are no cards; Claude Code's own subagents
// ("<parent>@<agent>") are cards by their Agent call (SubagentCard) and are left out here.

type Raw = Record<string, Object>;

function text(raw: Raw, key: string): string {
  const value = raw[key];
  return typeof value === 'string' ? value : '';
}

function flag(raw: Raw, key: string): boolean {
  return raw[key] === true;
}

/** A session row as the chat has it: its machine, its id, its normalized state and its wire record. */
export interface ChildRowInput {
  readonly machine: string;
  readonly session: string;
  readonly title: string;
  readonly state: string;
  readonly data: Raw;
}

export type ChildCardStatus = 'running' | 'failed' | 'stopped' | 'completed';

export interface ChildCard {
  readonly machine: string;
  readonly session: string;
  readonly title: string;
  readonly status: ChildCardStatus;
  /** The harness that runs it (its agent label), its model, and its last words, as the card's second line. */
  readonly agent: string;
  readonly model: string;
  readonly lastText: string;
  /** When it started, else when it was last updated (ms; NaN when neither is known): what places the card. */
  readonly at: number;
}

/** A child's status as its card shows it (web childStatus): working or waiting on the user is still running. */
export function childCardStatus(state: string, data: Raw): ChildCardStatus {
  if (state === 'working' || state === 'needs_you' || state === 'blocked' || flag(data, 'background_working')) return 'running';
  if (text(data, 'turn_error').trim()) return 'failed';
  if (text(data, 'status') === 'interrupted') return 'stopped';
  return 'completed';
}

function stamp(value: string): number {
  return value ? Date.parse(value) : NaN;
}

/**
 * The child sessions drawn as cards in mid/sid's chat, oldest first: rows folded under it (on its machine, or naming
 * it through `folded_under_machine_id`), and orphan subagent rows naming it as their parent. Workers, side sessions and
 * rows belonging to a side's chat, Claude Code's embedded subagents and rows `skip` names (by session id, e.g. those a
 * SubagentCard already shows) are left out.
 */
export function childCardsOf(rows: readonly ChildRowInput[], mid: string, sid: string, skip: ReadonlySet<string> = new Set<string>()): ChildCard[] {
  const out: ChildCard[] = [];
  const seen = new Set<string>();
  for (const row of rows) {
    const data = row.data;
    if (!row.session || row.session === sid || row.session.includes('@') || skip.has(row.session)) continue;
    if (flag(data, 'deleted') || flag(data, 'hidden_by_directory')) continue;
    const under = text(data, 'folded_under'), as = text(data, 'folded_as');
    let mine: boolean;
    if (under) {
      if (as === 'worker' || as === 'side' || text(data, 'folded_side')) continue;
      mine = under === sid && (text(data, 'folded_under_machine_id') || row.machine) === mid;
    } else {
      mine = flag(data, 'is_subagent') && (text(data, 'parent_machine_id') || row.machine) === mid &&
        (text(data, 'parent_session_id') === sid || text(data, 'root_session_id') === sid);
    }
    const key = row.machine + '\u0000' + row.session;
    if (!mine || seen.has(key)) continue;
    seen.add(key);
    const started = stamp(text(data, 'started_at'));
    out.push({
      machine: row.machine, session: row.session,
      title: (row.title || text(data, 'title')).replace(/\s+/g, ' ').trim(),
      status: childCardStatus(row.state || text(data, 'state'), data),
      agent: text(data, 'agent_label') || text(data, 'launcher') || text(data, 'agent'),
      model: text(data, 'model'),
      lastText: text(data, 'last_text').replace(/\s+/g, ' ').trim(),
      at: Number.isFinite(started) ? started : stamp(text(data, 'updated_at'))
    });
  }
  return out.sort((a: ChildCard, b: ChildCard): number =>
    (Number.isFinite(a.at) ? a.at : Infinity) - (Number.isFinite(b.at) ? b.at : Infinity) ||
    (a.session < b.session ? -1 : a.session > b.session ? 1 : 0));
}

/** A chat message as placement needs it: its id, its role and when it was written (ms, 0 when unknown). */
export interface PlacementMessage {
  readonly id: string;
  readonly role: string;
  readonly at: number;
}

/**
 * Each card's message: the exchanges are the user's messages and what follows each; a child is in the last exchange
 * that started at or before it, under that exchange's last work message, else its last reply (until it has one of
 * those, the card waits: it never sits under the user's own message).
 * One that started before the first exchange loaded is placed only once the history is `complete` (then in the first
 * exchange), since its own is still to be loaded. One without a time goes to the latest exchange.
 * Returns message id → its cards, in the order given.
 */
export function placeChildCards(messages: readonly PlacementMessage[], cards: readonly ChildCard[], complete: boolean): Map<string, ChildCard[]> {
  interface Exchange { start: number; work: string; reply: string; }
  const exchanges: Exchange[] = [];
  for (const m of messages) {
    if (m.role === 'user' || exchanges.length === 0) {
      exchanges.push({ start: m.role === 'user' && m.at > 0 ? m.at : NaN, work: '', reply: '' });
      if (m.role === 'user') continue;
    }
    const current = exchanges[exchanges.length - 1];
    if (m.role === 'work') current.work = m.id;
    else if (m.role === 'assistant') current.reply = m.id;
  }
  const out = new Map<string, ChildCard[]>();
  if (!exchanges.length) return out;
  for (const card of cards) {
    let home: Exchange | undefined;
    if (!Number.isFinite(card.at)) home = exchanges[exchanges.length - 1];
    else {
      for (const e of exchanges) if (Number.isFinite(e.start) && e.start <= card.at) home = e;
      if (!home && complete) home = exchanges[0];
    }
    const id = home ? home.work || home.reply : '';
    if (!id) continue;
    const list = out.get(id);
    if (list) list.push(card); else out.set(id, [card]);
  }
  return out;
}
