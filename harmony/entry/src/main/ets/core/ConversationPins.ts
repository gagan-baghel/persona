/**
 * Pure TypeScript ordinary conversation pins parsing, role mutual-exclusion,
 * local sidebarConfig reconciliation, and endpoint path/error helpers aligned
 * with `server/internal/assistantwire/conversation_pins.go`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export const CONVERSATION_PINS_MAX: number = 50;

export interface ConversationPin {
  readonly conversation_id: string;
  readonly machine_id: string;
}

export interface ConversationPinsSnapshot {
  readonly supported: boolean;
  readonly orthogonal: boolean;
  readonly pins: ConversationPin[];
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function textField(record: Record<string, Object>, key: string): string {
  const value = record[key];
  return typeof value === 'string' ? value.trim() : '';
}

function stringList(record: Record<string, Object>, key: string): string[] {
  const raw = record[key];
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  for (const item of raw as Object[]) {
    if (typeof item === 'string') {
      const clean = item.trim();
      if (clean && !out.includes(clean)) out.push(clean);
    }
  }
  return out;
}

export function conversationPinPath(conversationId: string): string {
  return '/api/v1/assistant/conversations/' + encodeURIComponent(conversationId.trim()) + '/pin';
}

export function directionMakePath(conversationId: string): string {
  return '/api/v1/assistant/directions/' + encodeURIComponent(conversationId.trim()) + '/make';
}

export function directionEndPath(conversationId: string): string {
  return '/api/v1/assistant/directions/' + encodeURIComponent(conversationId.trim()) + '/end';
}

export function directionEndAndPinPath(conversationId: string): string {
  return '/api/v1/assistant/directions/' + encodeURIComponent(conversationId.trim()) + '/end-and-pin';
}

/**
 * Decodes `conversation_pins_supported` and ordered `pinned_conversations` from
 * an Assistant profile or `sidebarConfig` record. Deduplicates by `conversation_id`
 * preserving first appearance and caps at `CONVERSATION_PINS_MAX`.
 */
export function readConversationPins(record: Record<string, Object>): ConversationPinsSnapshot {
  const supported = record['conversation_pins_supported'] === true;
  const orthogonal = record['conversation_pins_orthogonal'] === true;
  const raw = record['pinned_conversations'];
  const pins: ConversationPin[] = [];
  const seen = new Set<string>();
  if (Array.isArray(raw)) {
    for (const item of raw as Object[]) {
      if (pins.length >= CONVERSATION_PINS_MAX) break;
      let conversationId = '';
      let machineId = '';
      if (typeof item === 'string') {
        conversationId = item.trim();
      } else if (item && typeof item === 'object' && !Array.isArray(item)) {
        const entry = asRecord(item);
        conversationId = textField(entry, 'conversation_id');
        machineId = textField(entry, 'machine_id');
      }
      if (!conversationId || seen.has(conversationId)) continue;
      seen.add(conversationId);
      pins.push({ conversation_id: conversationId, machine_id: machineId });
    }
  }
  return { supported, orthogonal, pins };
}

export function serializeConversationPins(pins: readonly ConversationPin[]): Record<string, Object>[] {
  const out: Record<string, Object>[] = [];
  const seen = new Set<string>();
  for (const pin of pins) {
    if (out.length >= CONVERSATION_PINS_MAX) break;
    const conversationId = (pin.conversation_id || '').trim();
    if (!conversationId || seen.has(conversationId)) continue;
    seen.add(conversationId);
    const entry: Record<string, Object> = {};
    entry['conversation_id'] = conversationId;
    entry['machine_id'] = (pin.machine_id || '').trim();
    out.push(entry);
  }
  return out;
}

export function conversationPinsSupported(config: Record<string, Object>): boolean {
  return config['conversation_pins_supported'] === true;
}

export function conversationPinsOrthogonal(config: Record<string, Object>): boolean {
  return config['conversation_pins_orthogonal'] === true;
}

export function isDirectionLeader(config: Record<string, Object>, conversationId: string): boolean {
  const clean = (conversationId || '').trim();
  if (!clean) return false;
  return stringList(config, 'leaders').includes(clean);
}

/**
 * Returns effective pinned entries after excluding `main`, `background_supervisor`,
 * and — on legacy hubs without `conversation_pins_orthogonal` — active `leaders`.
 */
export function effectiveConversationPins(config: Record<string, Object>): ConversationPin[] {
  const mainId = textField(config, 'main');
  const background = textField(config, 'background_supervisor');
  const leaders = conversationPinsOrthogonal(config) ? new Set<string>() : new Set<string>(stringList(config, 'leaders'));
  return readConversationPins(config).pins.filter((pin: ConversationPin): boolean =>
    pin.conversation_id !== mainId &&
    pin.conversation_id !== background &&
    !leaders.has(pin.conversation_id)
  );
}

export function pinnedConversationIds(config: Record<string, Object>): string[] {
  return effectiveConversationPins(config).map((pin: ConversationPin): string => pin.conversation_id);
}

export function isConversationPinned(config: Record<string, Object>, conversationId: string): boolean {
  const clean = (conversationId || '').trim();
  if (!clean) return false;
  return effectiveConversationPins(config).some((pin: ConversationPin): boolean => pin.conversation_id === clean);
}

/**
 * Matches a logical conversation row or filed session against the effective ordinary pins.
 * When both sides carry a machine ID, require them to agree so same-ID sessions on
 * another computer are never hidden or misattributed.
 */
export function matchesConversationPin(
  pins: readonly ConversationPin[],
  sessionId: string,
  machineId: string = ''
): boolean {
  const cleanSession = (sessionId || '').trim();
  if (!cleanSession) return false;
  const cleanMachine = (machineId || '').trim();
  return pins.some((pin: ConversationPin): boolean =>
    pin.conversation_id === cleanSession &&
    (!pin.machine_id || !cleanMachine || pin.machine_id === cleanMachine)
  );
}

export function applyPinChangeToSidebarConfig(
  config: Record<string, Object>,
  conversationId: string,
  machineId: string,
  pinned: boolean
): Record<string, Object> {
  const cleanId = (conversationId || '').trim();
  const cleanMachine = (machineId || '').trim();
  const next: Record<string, Object> = { ...config };
  const existing = readConversationPins(config).pins;
  let updated: ConversationPin[];
  if (pinned) {
    if (existing.some((entry: ConversationPin): boolean => entry.conversation_id === cleanId)) {
      updated = existing.map((entry: ConversationPin): ConversationPin =>
        entry.conversation_id === cleanId && !entry.machine_id && cleanMachine
          ? { conversation_id: cleanId, machine_id: cleanMachine }
          : entry
      );
    } else {
      updated = [{ conversation_id: cleanId, machine_id: cleanMachine }].concat(existing).slice(0, CONVERSATION_PINS_MAX);
    }
  } else {
    updated = existing.filter((entry: ConversationPin): boolean => entry.conversation_id !== cleanId);
  }
  next['pinned_conversations'] = serializeConversationPins(updated);
  return next;
}

export function applyMakeDirectionToSidebarConfig(
  config: Record<string, Object>,
  conversationId: string,
  machineId: string = ''
): Record<string, Object> {
  const cleanId = (conversationId || '').trim();
  const cleanMachine = (machineId || '').trim();
  const next: Record<string, Object> = { ...config };
  const leaders = stringList(config, 'leaders').filter((id: string): boolean => id !== cleanId);
  if (cleanId) leaders.push(cleanId);
  next['leaders'] = leaders;
  const existing = readConversationPins(config).pins;
  if (conversationPinsOrthogonal(config)) {
    if (cleanId && !existing.some((entry: ConversationPin): boolean => entry.conversation_id === cleanId) &&
      existing.length < CONVERSATION_PINS_MAX) {
      next['pinned_conversations'] = serializeConversationPins(
        [{ conversation_id: cleanId, machine_id: cleanMachine }].concat(existing)
      );
    } else if (cleanId && cleanMachine) {
      next['pinned_conversations'] = serializeConversationPins(existing.map((entry: ConversationPin): ConversationPin =>
        entry.conversation_id === cleanId && !entry.machine_id
          ? { conversation_id: cleanId, machine_id: cleanMachine }
          : entry
      ));
    } else {
      next['pinned_conversations'] = serializeConversationPins(existing);
    }
    return next;
  }
  const remaining = existing.filter((entry: ConversationPin): boolean => entry.conversation_id !== cleanId);
  next['pinned_conversations'] = serializeConversationPins(remaining);
  return next;
}

export function applyEndDirectionToSidebarConfig(
  config: Record<string, Object>,
  conversationId: string,
  pinAfter: boolean,
  machineId: string = ''
): Record<string, Object> {
  const cleanId = (conversationId || '').trim();
  const next: Record<string, Object> = { ...config };
  next['leaders'] = stringList(config, 'leaders').filter((id: string): boolean => id !== cleanId);
  if (pinAfter && cleanId) {
    return applyPinChangeToSidebarConfig(next, cleanId, machineId, true);
  }
  return next;
}

export function removeConversationFromSidebarConfig(
  config: Record<string, Object>,
  conversationId: string
): Record<string, Object> {
  const cleanId = (conversationId || '').trim();
  const next: Record<string, Object> = { ...config };
  next['leaders'] = stringList(config, 'leaders').filter((id: string): boolean => id !== cleanId);
  const remaining = readConversationPins(config).pins.filter((entry: ConversationPin): boolean => entry.conversation_id !== cleanId);
  next['pinned_conversations'] = serializeConversationPins(remaining);
  return next;
}

export function mapConversationPinErrorCode(code: string, status: number, pinRoute: boolean = false): string {
  const clean = (code || '').trim();
  if (['full_access_required', 'forbidden'].includes(clean) || status === 403) return 'permission_denied';
  if (clean === 'conversation_pin_limit') return 'phone_chat_pin_limit';
  if (clean === 'conversation_role_conflict') return 'phone_chat_pin_role_conflict';
  if (clean === 'conversation_archived') return 'phone_chat_pin_archived';
  if (clean === 'conversation_deleted' || status === 410) return 'conversation_deleted_notice';
  if (clean === 'not_a_direction') return 'phone_chat_not_a_direction';
  if (clean === 'configuration_conflict') return 'request_updated';
  if (clean === 'direction_full') return 'phone_chat_direction_full';
  if (clean === 'direction_supervised_task') return 'phone_chat_direction_supervised';
  if (pinRoute && (status === 404 || status === 405) &&
    !['session_not_found', 'machine_not_found', 'direction_not_found', 'conversation_not_found'].includes(clean)) {
    return 'phone_chat_pins_unavailable';
  }
  if (['offline', 'pending_action', 'request_updated'].includes(clean)) return clean;
  return 'failed';
}
