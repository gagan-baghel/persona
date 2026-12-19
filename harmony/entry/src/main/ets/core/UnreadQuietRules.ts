/**
 * Pure TypeScript selective background Unread quiet rules, Promote/Unfold contract,
 * and `observed_at` stale-receipt helpers mirroring Web `agents-display.ts`,
 * `agent-filter.ts`, `agent-actions.ts`, `UnreadQuietSettings.tsx`, and `#35320` / `#35429`.
 */

export const UNREAD_QUIET_ORIGINS: readonly string[] = ['lark_agent', 'extension', 'channel'];
export const UNREAD_SETTLE_PRESETS: readonly number[] = [0, 24, 48, 72, 168];
export const MIN_UNREAD_SETTLE_HOURS: number = 0;
export const MAX_UNREAD_SETTLE_HOURS: number = 720;
export const MAX_UNREAD_QUIET_PREFIXES: number = 20;
export const MAX_UNREAD_QUIET_PREFIX_RUNES: number = 64;

export const CONTROL_CHAR_REGEX: RegExp = /[\u0000-\u001F\u007F-\u009F\u00AD\u061C\u200B-\u200F\u2028-\u202E\u2066-\u2069\uFEFF]/;

export interface UnreadQuietDisplayState {
  readonly hideBackgroundUnreadSupported: boolean;
  readonly hideBackgroundUnread: boolean;
  readonly hideRoutineTaskUnreadSupported: boolean;
  readonly hideRoutineTaskUnread: boolean;
  readonly unreadQuietOriginsSupported: boolean;
  readonly unreadQuietOrigins: string[];
  readonly unreadQuietPrefixesSupported: boolean;
  readonly unreadQuietPrefixes: string[];
  readonly unreadSettleHoursSupported: boolean;
  readonly unreadSettleHours: number;
}

export interface UnreadQuietPrefixValidation {
  readonly ok: boolean;
  readonly normalized: string;
  readonly error: string;
}

export function emptyUnreadQuietDisplayState(): UnreadQuietDisplayState {
  return {
    hideBackgroundUnreadSupported: false,
    hideBackgroundUnread: false,
    hideRoutineTaskUnreadSupported: false,
    hideRoutineTaskUnread: false,
    unreadQuietOriginsSupported: false,
    unreadQuietOrigins: [],
    unreadQuietPrefixesSupported: false,
    unreadQuietPrefixes: [],
    unreadSettleHoursSupported: false,
    unreadSettleHours: 0
  };
}

export function copyUnreadQuietDisplayState(state: UnreadQuietDisplayState): UnreadQuietDisplayState {
  return {
    hideBackgroundUnreadSupported: state.hideBackgroundUnreadSupported,
    hideBackgroundUnread: state.hideBackgroundUnread,
    hideRoutineTaskUnreadSupported: state.hideRoutineTaskUnreadSupported,
    hideRoutineTaskUnread: state.hideRoutineTaskUnread,
    unreadQuietOriginsSupported: state.unreadQuietOriginsSupported,
    unreadQuietOrigins: state.unreadQuietOrigins.slice(),
    unreadQuietPrefixesSupported: state.unreadQuietPrefixesSupported,
    unreadQuietPrefixes: state.unreadQuietPrefixes.slice(),
    unreadSettleHoursSupported: state.unreadSettleHoursSupported,
    unreadSettleHours: state.unreadSettleHours
  };
}

export function hasAckForQuietField(ack: UnreadQuietDisplayState, field: string): boolean {
  switch (field) {
    case 'hide_background_unread': return ack.hideBackgroundUnreadSupported;
    case 'hide_routine_task_unread': return ack.hideRoutineTaskUnreadSupported;
    case 'unread_quiet_origins': return ack.unreadQuietOriginsSupported;
    case 'unread_quiet_prefixes': return ack.unreadQuietPrefixesSupported;
    case 'unread_settle_hours': return ack.unreadSettleHoursSupported;
    default: return false;
  }
}

export function doesAckMatchQuietField(
  ack: UnreadQuietDisplayState,
  field: string,
  submitted: Object
): boolean {
  switch (field) {
    case 'hide_background_unread':
      return ack.hideBackgroundUnreadSupported && ack.hideBackgroundUnread === (submitted === true);
    case 'hide_routine_task_unread':
      return ack.hideRoutineTaskUnreadSupported && ack.hideRoutineTaskUnread === (submitted === true);
    case 'unread_settle_hours':
      return ack.unreadSettleHoursSupported && ack.unreadSettleHours === Number(submitted);
    case 'unread_quiet_origins': {
      if (!ack.unreadQuietOriginsSupported || !Array.isArray(submitted)) return false;
      const expected = UNREAD_QUIET_ORIGINS.filter((o: string) => (submitted as Object[]).includes(o));
      if (ack.unreadQuietOrigins.length !== expected.length) return false;
      for (let i = 0; i < expected.length; i++) {
        if (ack.unreadQuietOrigins[i] !== expected[i]) return false;
      }
      return true;
    }
    case 'unread_quiet_prefixes': {
      if (!ack.unreadQuietPrefixesSupported || !Array.isArray(submitted)) return false;
      const expected = submitted as Object[];
      if (ack.unreadQuietPrefixes.length !== expected.length) return false;
      for (let i = 0; i < expected.length; i++) {
        if (ack.unreadQuietPrefixes[i] !== expected[i]) return false;
      }
      return true;
    }
    default:
      return false;
  }
}

/**
 * Verifies the raw Hub wire acknowledgement BEFORE lossy display normalization
 * (rounding, clamping, deduping, or filtering invalid entries).
 */
export function doesRawAckMatchQuietField(
  raw: Record<string, Object> | undefined,
  field: string,
  submitted: Object
): boolean {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return false;
  if (!Object.keys(raw).includes(field)) return false;
  const val: Object | undefined = raw[field];
  switch (field) {
    case 'hide_background_unread':
    case 'hide_routine_task_unread':
      return typeof val === 'boolean' && val === (submitted === true);
    case 'unread_settle_hours':
      return typeof val === 'number' &&
        Number.isInteger(val as number) &&
        isValidUnreadSettleHours(val as number) &&
        (val as number) === Number(submitted);
    case 'unread_quiet_origins': {
      if (!Array.isArray(val) || !Array.isArray(submitted)) return false;
      const rawOrigins = val as Object[];
      const seen = new Set<string>();
      for (let i = 0; i < rawOrigins.length; i++) {
        const item = rawOrigins[i];
        if (typeof item !== 'string' || !UNREAD_QUIET_ORIGINS.includes(item as string) || seen.has(item as string)) {
          return false;
        }
        seen.add(item as string);
      }
      const expected = UNREAD_QUIET_ORIGINS.filter((o: string) => (submitted as Object[]).includes(o));
      if (seen.size !== expected.length) return false;
      for (let i = 0; i < expected.length; i++) {
        if (!seen.has(expected[i])) return false;
      }
      return true;
    }
    case 'unread_quiet_prefixes': {
      if (!Array.isArray(val) || !Array.isArray(submitted)) return false;
      const rawPrefixes = val as Object[];
      const expected = submitted as Object[];
      if (rawPrefixes.length !== expected.length) return false;
      for (let i = 0; i < rawPrefixes.length; i++) {
        const item = rawPrefixes[i];
        if (typeof item !== 'string') return false;
        const s = item as string;
        if (!s || s !== s.trim() || CONTROL_CHAR_REGEX.test(s) || Array.from(s).length > MAX_UNREAD_QUIET_PREFIX_RUNES) {
          return false;
        }
        if (s !== expected[i]) return false;
      }
      return true;
    }
    default:
      return false;
  }
}

export function isValidUnreadSettleHours(hours: number): boolean {
  return Number.isInteger(hours) && hours >= MIN_UNREAD_SETTLE_HOURS && hours <= MAX_UNREAD_SETTLE_HOURS;
}

export function parseUnreadQuietDisplayState(raw: Object | undefined): UnreadQuietDisplayState {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return emptyUnreadQuietDisplayState();
  }
  const rec = raw as Record<string, Object>;
  const hideBackgroundUnreadSupported = typeof rec['hide_background_unread'] === 'boolean';
  const hideBackgroundUnread = hideBackgroundUnreadSupported && rec['hide_background_unread'] === true;
  const hideRoutineTaskUnreadSupported = typeof rec['hide_routine_task_unread'] === 'boolean';
  const hideRoutineTaskUnread = hideRoutineTaskUnreadSupported && rec['hide_routine_task_unread'] === true;

  let unreadQuietOriginsSupported = false;
  let unreadQuietOrigins: string[] = [];
  if (Array.isArray(rec['unread_quiet_origins'])) {
    unreadQuietOriginsSupported = true;
    const rawOrigins = rec['unread_quiet_origins'] as Object[];
    const seenOrigins = new Set<string>();
    for (let i = 0; i < rawOrigins.length; i++) {
      const item = rawOrigins[i];
      if (typeof item === 'string' && UNREAD_QUIET_ORIGINS.includes(item)) {
        seenOrigins.add(item);
      }
    }
    // Emit in canonical UNREAD_QUIET_ORIGINS order so dirty-checks agree with toggleUnreadQuietOrigin.
    unreadQuietOrigins = UNREAD_QUIET_ORIGINS.filter((item: string) => seenOrigins.has(item));
  }

  let unreadQuietPrefixesSupported = false;
  const unreadQuietPrefixes: string[] = [];
  if (Array.isArray(rec['unread_quiet_prefixes'])) {
    unreadQuietPrefixesSupported = true;
    const rawPrefixes = rec['unread_quiet_prefixes'] as Object[];
    const seenPrefixes = new Set<string>();
    for (let i = 0; i < rawPrefixes.length && unreadQuietPrefixes.length < MAX_UNREAD_QUIET_PREFIXES; i++) {
      const item = rawPrefixes[i];
      if (typeof item !== 'string') continue;
      const trimmed = item.trim();
      if (!trimmed || CONTROL_CHAR_REGEX.test(trimmed)) continue;
      if (Array.from(trimmed).length > MAX_UNREAD_QUIET_PREFIX_RUNES) continue;
      if (!seenPrefixes.has(trimmed)) {
        seenPrefixes.add(trimmed);
        unreadQuietPrefixes.push(trimmed);
      }
    }
  }

  const rawSettle = rec['unread_settle_hours'];
  const unreadSettleHoursSupported = typeof rawSettle === 'number' && Number.isFinite(rawSettle);
  const unreadSettleHours = unreadSettleHoursSupported
    ? Math.max(MIN_UNREAD_SETTLE_HOURS, Math.min(MAX_UNREAD_SETTLE_HOURS, Math.round(rawSettle as number)))
    : 0;

  return {
    hideBackgroundUnreadSupported,
    hideBackgroundUnread,
    hideRoutineTaskUnreadSupported,
    hideRoutineTaskUnread,
    unreadQuietOriginsSupported,
    unreadQuietOrigins,
    unreadQuietPrefixesSupported,
    unreadQuietPrefixes,
    unreadSettleHoursSupported,
    unreadSettleHours
  };
}

export function hasSelectiveUnreadRules(state: UnreadQuietDisplayState): boolean {
  return state.hideBackgroundUnread ||
    state.hideRoutineTaskUnread ||
    state.unreadQuietOrigins.length > 0 ||
    state.unreadQuietPrefixes.length > 0 ||
    state.unreadSettleHours > 0;
}

export function isSelectiveOnlyUnread(
  state: UnreadQuietDisplayState,
  broadHideAgentIntroducedUnread: boolean
): boolean {
  return hasSelectiveUnreadRules(state) && !broadHideAgentIntroducedUnread;
}

export function isAnyQuietUnreadActive(
  state: UnreadQuietDisplayState,
  broadHideAgentIntroducedUnread: boolean
): boolean {
  return hasSelectiveUnreadRules(state) || broadHideAgentIntroducedUnread;
}

export function isAgentOriginData(data: Record<string, Object> | undefined): boolean {
  return Boolean(data && (data['agent_introduced'] === true || data['is_subagent'] === true));
}

export function isQuietUnreadRow(
  data: Record<string, Object> | undefined,
  anyQuietActive: boolean,
  broadHideActive: boolean
): boolean {
  if (!anyQuietActive) return false;
  if (data && typeof data['background_unread'] === 'boolean') {
    return data['background_unread'] === true;
  }
  return broadHideActive && isAgentOriginData(data);
}

/**
 * Value written to the sort-projection copy of `raw['agent_introduced']`.
 * When no quiet rule is active, canonical provenance is preserved so `persona-core`
 * still computes `agent_introduced_unread` for the opt-in discovery hint banner.
 */
export function isProjectedAgentIntroducedRow(
  data: Record<string, Object> | undefined,
  anyQuietActive: boolean,
  broadHideActive: boolean
): boolean {
  if (anyQuietActive) {
    return isQuietUnreadRow(data, true, broadHideActive);
  }
  return isAgentOriginData(data);
}

export function canPromoteUnreadRow(
  state: string,
  muted: boolean,
  data: Record<string, Object> | undefined,
  anyQuietActive: boolean,
  broadHideActive: boolean
): boolean {
  if (muted || state !== 'unread' || !anyQuietActive) return false;
  if (data && data['unread_promoted'] === true) return false;
  if (data && typeof data['background_unread'] === 'boolean') {
    return data['background_unread'] === true;
  }
  return isAgentOriginData(data) && broadHideActive;
}

export function canUnpromoteUnreadRow(
  state: string,
  muted: boolean,
  data: Record<string, Object> | undefined,
  anyQuietActive: boolean,
  broadHideActive: boolean
): boolean {
  if (muted || state !== 'unread' || !anyQuietActive || !data) return false;
  if (typeof data['unread_promoted'] === 'boolean') {
    return data['unread_promoted'] === true;
  }
  return broadHideActive && data['background_unread'] === false && isAgentOriginData(data);
}

export function validateUnreadQuietPrefix(
  draft: string,
  existing: readonly string[]
): UnreadQuietPrefixValidation {
  const normalized = (draft || '').trim();
  if (!normalized) {
    return { ok: false, normalized: '', error: 'empty' };
  }
  if (CONTROL_CHAR_REGEX.test(normalized)) {
    return { ok: false, normalized, error: 'control_char' };
  }
  if (Array.from(normalized).length > MAX_UNREAD_QUIET_PREFIX_RUNES) {
    return { ok: false, normalized, error: 'too_long' };
  }
  if (existing.includes(normalized)) {
    return { ok: false, normalized, error: 'duplicate' };
  }
  if (existing.length >= MAX_UNREAD_QUIET_PREFIXES) {
    return { ok: false, normalized, error: 'limit_reached' };
  }
  return { ok: true, normalized, error: '' };
}

export function toggleUnreadQuietOrigin(current: readonly string[], origin: string): string[] {
  if (!UNREAD_QUIET_ORIGINS.includes(origin)) {
    return current.filter((item: string) => UNREAD_QUIET_ORIGINS.includes(item));
  }
  const nextSet = new Set<string>(current.filter((item: string) => UNREAD_QUIET_ORIGINS.includes(item)));
  if (nextSet.has(origin)) {
    nextSet.delete(origin);
  } else {
    nextSet.add(origin);
  }
  return UNREAD_QUIET_ORIGINS.filter((item: string) => nextSet.has(item));
}

export function buildUnreadPromotePath(machineId: string, sessionId: string): string {
  const m = (machineId || '').trim();
  const s = (sessionId || '').trim();
  if (!m || !s) return '';
  return '/api/v1/sessions/' + encodeURIComponent(m) + '/' + encodeURIComponent(s) + '/unread-promote';
}

export function buildUnreadPromoteBody(promoted: boolean): Record<string, Object> {
  return { 'promoted': promoted };
}

function validObservedTimestamp(observedAt: string): string {
  const trimmed = (observedAt || '').trim();
  if (!trimmed) return '';
  return Number.isFinite(Date.parse(trimmed)) ? trimmed : '';
}

export function buildSeenReceiptPayload(
  machineId: string,
  sessionId: string,
  observedAt: string = '',
  manual: boolean = false
): Record<string, Object> {
  const payload: Record<string, Object> = {
    'type': 'seen',
    'machine_id': machineId,
    'session_id': sessionId
  };
  if (manual) {
    payload['manual'] = true;
  }
  const valid = validObservedTimestamp(observedAt);
  if (valid) {
    payload['observed_at'] = valid;
  }
  return payload;
}

export function buildHttpSeenBody(observedAt: string = '', manual: boolean = false): Record<string, Object> {
  const body: Record<string, Object> = {};
  if (manual) {
    body['manual'] = true;
  }
  const valid = validObservedTimestamp(observedAt);
  if (valid) {
    body['observed_at'] = valid;
  }
  return body;
}
