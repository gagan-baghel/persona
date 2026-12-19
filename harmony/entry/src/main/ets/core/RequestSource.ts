// Which chat a request (permission, question, plan) is shown in, and who in that chat asks it: a port of web
// `foldsUnder` / `requestHome` (web/src/lib/side-fold.ts, web/src/lib/child-sessions.ts) and `permissionFrom`
// (web/src/views/chat/Interactions.tsx).
//
// A child session (a Codex subagent, an Agent a Paseo Agent created), a tab team's worker and a side session fold
// under another session (`folded_under`, docs/protocol/protocol.md "Session hierarchy"). Their requests are answered in
// that session's chat, with a line saying who asks. A permission from one of Claude Code's own subagents carries its
// parent's session with `agent_id` / `agent_type` and says which subagent asks too.

type Raw = Record<string, Object>;

function text(raw: Raw, key: string): string {
  const value = raw[key];
  return typeof value === 'string' ? value : '';
}

/** The interaction record of a snapshot row or event: its nested `interaction`, else the row itself. */
export function requestRecord(raw: Raw): Raw {
  const nested = raw['interaction'];
  if (nested && typeof nested === 'object' && !Array.isArray(nested) && Object.keys(nested as Raw).length > 0) {
    return nested as Raw;
  }
  return raw;
}

/** A field of the request, read from its nested record first, then from the row around it. */
function field(raw: Raw, key: string): string {
  return text(requestRecord(raw), key) || text(raw, key);
}

/** The session the request's session folds under, if any. A side folds only while the hub folds sides
 *  (`sessions_side_fold`); without it a row folded through a side folds under that side, as before side folding. */
export function requestFoldsUnder(raw: Raw, sideFold: boolean): string {
  const under = field(raw, 'folded_under'), as = field(raw, 'folded_as'), side = field(raw, 'folded_side');
  if (as === 'side') return sideFold ? under : '';
  if (side && !sideFold) return side;
  return under;
}

export interface RequestHome {
  readonly machine: string;
  readonly session: string;
}

/** The chat a request is shown in: the session it folds under (on `folded_under_machine_id` when that is another
 *  computer), else its own. */
export function requestHome(raw: Raw, sideFold: boolean): RequestHome {
  const machine = field(raw, 'machine_id'), session = field(raw, 'session_id');
  const under = requestFoldsUnder(raw, sideFold);
  if (!under) return { machine, session };
  const underMachine = under === field(raw, 'folded_under') ? field(raw, 'folded_under_machine_id') : '';
  return { machine: underMachine || machine, session: under };
}

/** A request from a session other than the chat's own, folded into it: a child's, a worker's or a side's. */
export function requestIsFolded(raw: Raw, sideFold: boolean): boolean {
  return !!requestFoldsUnder(raw, sideFold);
}

const FROM_MAX = 48;

function oneLine(value: string): string {
  return value.replace(/\s+/g, ' ').trim();
}

/** A conversation's "reply to this" card (web lib/conversation-reply-card.ts): it is the chat's own, never a child's. */
function conversationReplyCard(raw: Raw): boolean {
  const record = requestRecord(raw);
  if (field(raw, 'kind') !== 'question' || field(raw, 'tool_name') !== 'persona_triage' || field(raw, 'tool_use_id') ||
    field(raw, 'folded_as') || field(raw, 'folded_side')) return false;
  const questions = record['questions'];
  if (!Array.isArray(questions) || questions.length === 0) return false;
  const first = questions[0] as Raw | undefined;
  const options = first ? first['options'] : undefined;
  return !Array.isArray(options) || options.length === 0;
}

/**
 * Who asks, as a line under a request card's heading: "From subagent · <type>" for one of Claude Code's subagents;
 * for a request folded in from another session, that session's title the same way, "From worker · <title>" for a
 * tab team's worker and "From side session · <title>" for a side session. Empty for the chat's own requests.
 * `t` is the string table (keys `request_from_subagent`, `request_from_worker`, `request_from_side`,
 * `request_from_untitled`, each with an `{agent}` slot but the last).
 */
export function requestFromLabel(raw: Raw, sideFold: boolean, t: (key: string) => string): string {
  if (conversationReplyCard(raw)) return '';
  const under = field(raw, 'folded_under');
  const name = under
    ? oneLine(field(raw, 'session_title')) || t('request_from_untitled')
    : field(raw, 'agent_id').trim() ? oneLine(field(raw, 'agent_type')) : '';
  if (!name || (!under && name.toLowerCase() === 'main')) return '';
  const agent = name.length > FROM_MAX ? name.slice(0, FROM_MAX - 1) + '…' : name;
  const as = field(raw, 'folded_as');
  const key = under && sideFold && as === 'side' ? 'request_from_side' : under && as === 'worker' ? 'request_from_worker' : 'request_from_subagent';
  return t(key).replace('{agent}', agent);
}

/**
 * The line a card shows: a permission always says which subagent asks; any other kind only when it is folded in from
 * another session (web shows those in the card's header, a permission's in its body). Nothing for a request of the
 * session that is open (`open`), unless one of its own Claude Code subagents asks.
 */
export function requestCardFrom(raw: Raw, sideFold: boolean, open: RequestHome, t: (key: string) => string): string {
  const own = field(raw, 'machine_id') === open.machine && field(raw, 'session_id') === open.session;
  const under = field(raw, 'folded_under');
  if (under && own) {
    // the child's own chat, opened by itself: it is the one asking
    return '';
  }
  if (field(raw, 'kind') !== 'permission' && !under) return '';
  return requestFromLabel(raw, sideFold, t);
}
