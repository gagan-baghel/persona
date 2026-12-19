// Claude Code's session-only ultracode switch on a running Agent (docs/protocol/protocol.md "Claude Code ultracode";
// web/src/lib/ultracode.ts): offered where the web offers it, shown where the node saw it, changed with its own
// POST …/modes {"ultracode": true|false}.

export const ULTRACODE_FEATURE: string = 'ultracode';

function text(data: Record<string, Object>, key: string): string {
  const v = data[key];
  return typeof v === 'string' ? v : '';
}

/** The hub has it, the Agent is Claude Code in one of Persona's terminals whose modes can change now (`modesOn`, the
 *  composer chip's rule), and it is not a Persona conversation (web ultracodeOffered). */
export function ultracodeOffered(data: Record<string, Object>, features: readonly string[], modesOn: boolean): boolean {
  if (data['assistant'] === true || text(data, 'source_kind') || !features.includes(ULTRACODE_FEATURE)) return false;
  const agent = text(data, 'agent');
  return (!agent || agent === 'claude') && modesOn && text(data, 'status') !== 'offline';
}

/** What this device asked, while its request is out. */
export interface UltracodeAsk {
  readonly on: boolean;
}

export interface UltracodeSwitch {
  readonly on: boolean;
  readonly pending: boolean;
  /** The string key of the line under it, or '' when `note` says it. */
  readonly lineKey: string;
  /** The node's reason (`ultracode_note`), said in place of the line. */
  readonly note: string;
}

/** The switch as drawn (web ultracodeSwitch): what this device asked while that is out, otherwise what the node saw
 *  (absent is unknown, drawn off). A queued change says it applies next turn; the node's reason replaces the line. */
export function ultracodeSwitch(data: Record<string, Object>, ask?: UltracodeAsk): UltracodeSwitch {
  const pending = data['ultracode_pending'] === true;
  const on = ask ? ask.on : data['ultracode'] === true;
  const note = text(data, 'ultracode_note').trim();
  if (pending) return { on, pending, lineKey: ask ? 'ultracode_pending' : 'ultracode_pending_other', note };
  return { on, pending, lineKey: note ? '' : 'ultracode_subtitle', note };
}

/** A refusal's words when the hub brought none (web refusal). */
export function ultracodeRefusalKey(code: string): string {
  if (code === 'node_outdated') return 'ultracode_node_outdated';
  if (code === 'ultracode_unsupported') return 'ultracode_unsupported';
  return '';
}
