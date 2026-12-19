/**
 * Pure TypeScript parser and warning/consequence model for HTTP 409 occupied-terminal
 * close refusals (`agent_busy` / `terminal_changed`, #22965, #23036).
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export type TerminalOccupantKind = 'agent' | 'command' | 'shell' | '';

export interface OccupiedTerminalRefusal {
  readonly status: number;
  readonly code: string;
  readonly reason: string;
  readonly message: string;
  readonly occupant: TerminalOccupantKind;
  readonly program: string;
  readonly title: string;
  readonly occupantSessionId: string;
  readonly working: boolean;
  readonly closeToken: string;
  readonly canForceCloseWithToken: boolean;
  readonly consequenceKey: string;
}

export interface OccupiedTerminalOffer {
  readonly message: string;
  readonly closeToken: string;
  readonly occupant: 'agent' | 'command' | 'shell';
  readonly program: string;
  readonly title: string;
  readonly occupantSessionId: string;
  readonly working: boolean;
  readonly canForceCloseWithToken: true;
  readonly consequenceKey: string;
}

export interface OccupiedConsequenceTemplates {
  readonly agentNote: string;
  readonly commandWithProgramTemplate: string;
  readonly commandUnnamedNote: string;
  readonly shellNote: string;
}

function asRecord(value: Object | null | undefined): Record<string, Object> | null {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null;
  return value as Record<string, Object>;
}

function readString(rec: Record<string, Object> | null, key: string): string {
  if (!rec) return '';
  const v = rec[key];
  return typeof v === 'string' ? v : '';
}

function readBool(rec: Record<string, Object> | null, key: string): boolean {
  if (!rec) return false;
  return rec[key] === true;
}

function readNumber(rec: Record<string, Object> | null, key: string): number | undefined {
  if (!rec) return undefined;
  const v = rec[key];
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined;
}

function parseJsonBody(rawBody: string): Record<string, Object> | null {
  const trimmed = rawBody.trim();
  if (!trimmed || !trimmed.startsWith('{') || trimmed.length > 65536) return null;
  try {
    return asRecord(JSON.parse(trimmed) as Object);
  } catch (_) {
    return null;
  }
}

export function normalizeTerminalOccupant(raw: string): TerminalOccupantKind {
  const trimmed = raw.trim();
  if (trimmed === 'agent') return 'agent';
  if (trimmed === 'command') return 'command';
  if (trimmed === 'shell') return 'shell';
  return '';
}

export function isRecognizedTerminalOccupant(occupant: TerminalOccupantKind): boolean {
  return occupant === 'agent' || occupant === 'command' || occupant === 'shell';
}

function pickFirstText(...candidates: string[]): string {
  for (const candidate of candidates) {
    const trimmed = candidate.trim();
    if (trimmed) return trimmed;
  }
  return '';
}

/**
 * Extracts flat HTTP 409 conflict fields from either a JSON body string or an Error/HttpFailure object.
 * Preserves `code`, `message`, `occupant`, `program`, `title`, `occupant_session_id`, `working`, `close_token`.
 */
export function extractFlatConflictFields(input: Object | string | null | undefined): Record<string, Object> {
  if (typeof input === 'string') {
    const parsed = parseJsonBody(input);
    if (parsed) return parsed;
    const empty: Record<string, Object> = {};
    return empty;
  }
  const errRec = asRecord(input);
  if (!errRec) {
    const empty: Record<string, Object> = {};
    return empty;
  }

  const rawBody = readString(errRec, 'rawBody');
  const bodyRec = rawBody ? parseJsonBody(rawBody) : null;
  const nestedFields = asRecord(errRec['fields']);

  const code = pickFirstText(
    readString(errRec, 'code'),
    readString(nestedFields, 'code'),
    readString(bodyRec, 'code')
  );
  const reason = pickFirstText(
    readString(errRec, 'reason'),
    readString(nestedFields, 'reason'),
    readString(bodyRec, 'reason')
  );
  const userMsg = pickFirstText(
    readString(errRec, 'userMessage'),
    readString(bodyRec, 'user_message'),
    readString(nestedFields, 'user_message'),
    readString(bodyRec, 'error'),
    readString(nestedFields, 'error'),
    readString(bodyRec, 'message'),
    readString(nestedFields, 'message'),
    readString(errRec, 'message')
  );
  const occupant = pickFirstText(
    readString(errRec, 'occupant'),
    readString(nestedFields, 'occupant'),
    readString(bodyRec, 'occupant')
  );
  const program = pickFirstText(
    readString(errRec, 'program'),
    readString(nestedFields, 'program'),
    readString(bodyRec, 'program')
  );
  const title = pickFirstText(
    readString(errRec, 'title'),
    readString(nestedFields, 'title'),
    readString(bodyRec, 'title')
  );
  const occupantSessionId = pickFirstText(
    readString(errRec, 'occupant_session_id'),
    readString(errRec, 'occupantSessionId'),
    readString(nestedFields, 'occupant_session_id'),
    readString(bodyRec, 'occupant_session_id')
  );
  const working =
    readBool(errRec, 'working') ||
    readBool(nestedFields, 'working') ||
    readBool(bodyRec, 'working');
  const closeToken = pickFirstText(
    readString(errRec, 'close_token'),
    readString(errRec, 'closeToken'),
    readString(nestedFields, 'close_token'),
    readString(bodyRec, 'close_token')
  );

  const out: Record<string, Object> = {};
  if (code) out['code'] = code;
  if (reason) out['reason'] = reason;
  if (userMsg) out['message'] = userMsg;
  if (occupant) out['occupant'] = occupant;
  if (program) out['program'] = program;
  if (title) out['title'] = title;
  if (occupantSessionId) out['occupant_session_id'] = occupantSessionId;
  out['working'] = working;
  if (closeToken) out['close_token'] = closeToken;
  return out;
}

export function occupiedTerminalConsequenceKey(occupant: TerminalOccupantKind, program: string): string {
  if (occupant === 'agent') return 'occupied_close_consequence_agent';
  if (occupant === 'command') {
    return program.trim() ? 'occupied_close_consequence_command' : 'occupied_close_consequence_command_unnamed';
  }
  if (occupant === 'shell') return 'occupied_close_consequence_shell';
  return '';
}

export function formatOccupiedTerminalConsequence(
  offer: OccupiedTerminalOffer,
  templates: OccupiedConsequenceTemplates
): string {
  if (offer.occupant === 'agent') return templates.agentNote;
  if (offer.occupant === 'command') {
    return offer.program.trim()
      ? templates.commandWithProgramTemplate.split('{program}').join(offer.program.trim())
      : templates.commandUnnamedNote;
  }
  return templates.shellNote;
}

/**
 * Parses an HTTP 409 occupied-terminal refusal (`agent_busy` / `terminal_changed`).
 * Returns `null` when the input does not represent an occupied-terminal 409 refusal.
 * When `close_token` is absent or `occupant` is uncertain/unrecognized, `canForceCloseWithToken`
 * stays `false` so UI keeps a plain refusal with NO override button.
 */
export function parseOccupiedTerminalClose(input: Object | string | null | undefined): OccupiedTerminalRefusal | null {
  const errRec = typeof input === 'string' ? null : asRecord(input);
  const rawStatus = readNumber(errRec, 'status');
  if (rawStatus !== undefined && rawStatus !== 409) return null;

  const fields = extractFlatConflictFields(input);
  const code = readString(fields, 'code');
  const reason = readString(fields, 'reason');
  const isOccupiedCode = code === 'agent_busy' || code === 'terminal_changed';
  if (!isOccupiedCode) return null;

  const occupant = normalizeTerminalOccupant(readString(fields, 'occupant'));
  const program = readString(fields, 'program');
  const title = readString(fields, 'title');
  const occupantSessionId = readString(fields, 'occupant_session_id');
  const working = readBool(fields, 'working');
  const closeToken = readString(fields, 'close_token');
  const rawMessage = readString(fields, 'message');
  const message = rawMessage === code ? '' : rawMessage;

  const canForceCloseWithToken = closeToken.length > 0 && isRecognizedTerminalOccupant(occupant);
  const consequenceKey = canForceCloseWithToken ? occupiedTerminalConsequenceKey(occupant, program) : '';

  return {
    status: rawStatus ?? 409,
    code,
    reason,
    message,
    occupant,
    program,
    title,
    occupantSessionId,
    working,
    closeToken,
    canForceCloseWithToken,
    consequenceKey
  };
}

/**
 * Returns an actionable `OccupiedTerminalOffer` ONLY when an HTTP 409 `agent_busy` / `terminal_changed`
 * refusal carries BOTH a non-empty `close_token` AND a recognized `occupant` (`agent`, `command`, or `shell`).
 */
export function parseOccupiedTerminalOffer(input: Object | string | null | undefined): OccupiedTerminalOffer | null {
  const parsed = parseOccupiedTerminalClose(input);
  if (!parsed || !parsed.canForceCloseWithToken) return null;
  let occupant: 'agent' | 'command' | 'shell';
  if (parsed.occupant === 'agent') occupant = 'agent';
  else if (parsed.occupant === 'command') occupant = 'command';
  else if (parsed.occupant === 'shell') occupant = 'shell';
  else return null;
  return {
    message: parsed.message,
    closeToken: parsed.closeToken,
    occupant,
    program: parsed.program,
    title: parsed.title,
    occupantSessionId: parsed.occupantSessionId,
    working: parsed.working,
    canForceCloseWithToken: true,
    consequenceKey: parsed.consequenceKey
  };
}

export function buildSessionCloseBody(terminalToken?: string): Record<string, Object> {
  const clean = (terminalToken || '').trim();
  if (!clean) {
    const empty: Record<string, Object> = {};
    return empty;
  }
  const body: Record<string, Object> = { terminal_token: clean };
  return body;
}
