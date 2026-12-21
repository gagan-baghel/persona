/**
 * Pure TypeScript contract and helpers for multi-provider meeting joining and
 * ahead-of-time booking (`schema/wire/meetings.schema.json`, `#33039`, `#33134`).
 * Zero ArkUI / `@kit.*` imports and ArkTS-strict compliant.
 */

export const MEETINGS_JOIN_FEATURE: string = 'meetings_join';
export const MEETINGS_UPCOMING_PATH: string = '/api/v1/meetings/upcoming';
export const MEETINGS_CALENDAR_GRANT_PATH: string = '/api/v1/meetings/calendar-grant';
export const MEETINGS_JOIN_PATH: string = '/api/v1/meetings/join';
export const MEETINGS_JOINS_PREFIX: string = '/api/v1/meetings/joins/';
export const MEETINGS_BOOKINGS_PATH: string = '/api/v1/meetings/bookings';
export const MEETINGS_PASSCODE_MAX_LENGTH: number = 64;
export const MEETINGS_POLL_INTERVAL_MS: number = 15000;
export const MEETINGS_BOOKING_MAX_DAYS_AHEAD: number = 366;
export const MEETINGS_TYPED_BOOKING_GRACE_MS: number = 60 * 60 * 1000;
export const MEETINGS_UPCOMING_MIN_DAYS: number = 1;
export const MEETINGS_UPCOMING_MAX_DAYS: number = 38;

export type MeetingCalendarAccessValue = 'ready' | 'needs_grant' | 'unavailable' | 'unknown';
export type MeetingJoinStateValue = 'joined' | 'waiting' | 'failed' | 'cancelled' | 'unknown';
export type MeetingJoinActionValue = 'none' | 'passcode' | 'provider_settings';
export type MeetingBookingRepeatValue = 'once' | 'series';
export type MeetingBookingSourceValue = 'owner' | 'chat' | 'rule';
export type MeetingSkipIntent = 'rule' | 'rule_occurrence' | 'next' | 'occurrence';

export interface MeetingUpcomingActionDescriptor {
  readonly kind: 'none' | 'skip' | 'cancel' | 'reconcile';
  readonly matched: MeetingBookingView | null;
  readonly repeat: MeetingBookingRepeatValue;
  readonly source: MeetingBookingSourceValue;
}
export type MeetingsErrorCodeValue =
  | 'invalid_request'
  | 'forbidden'
  | 'meetings_off'
  | 'not_found'
  | 'calendar_failed'
  | 'calendar_grant_unavailable'
  | 'unavailable'
  | 'booking_changed'
  | 'booking_rebooked'
  | 'booking_unconfirmed'
  | 'join_unconfirmed'
  | 'limit_reached'
  | 'skip_limit_reached'
  | 'unknown';

export interface MeetingProviderView {
  readonly provider: string;
  readonly calendar: MeetingCalendarAccessValue;
  readonly grantPending: boolean;
  readonly grantLink: string;
}

export interface MeetingOccurrenceView {
  readonly provider: string;
  readonly eventId: string;
  readonly title: string;
  readonly start: string;
  readonly end: string;
  readonly meetingDisplay: string;
  readonly isOrganizer: boolean;
  readonly organizerName: string;
  readonly inProgress: boolean;
  readonly isPrivate: boolean;
  readonly repeating: boolean;
  readonly bookingId: string;
  readonly bookingRepeat: MeetingBookingRepeatValue | '';
  readonly overlaps: readonly string[];
  readonly overlapFirst: boolean;
  readonly joinState: MeetingJoinStateValue | '';
}

export interface MeetingsUpcomingView {
  readonly providers: readonly MeetingProviderView[];
  readonly events: readonly MeetingOccurrenceView[];
  readonly until: string;
}

export interface MeetingJoinView {
  readonly provider: string;
  readonly joinId: string;
  readonly state: MeetingJoinStateValue;
  readonly recordingId: string;
  readonly reason: string;
  readonly message: string;
  readonly giveUpAt: string;
  readonly retryable: boolean;
  readonly action: MeetingJoinActionValue;
}

export interface MeetingBookingOccurrenceView {
  readonly eventId: string;
  readonly start: string;
  readonly end: string;
  readonly joinId: string;
  readonly joinState: MeetingJoinStateValue | '';
}

export interface MeetingBookingView {
  readonly id: string;
  readonly provider: string;
  readonly repeat: MeetingBookingRepeatValue;
  readonly source: MeetingBookingSourceValue;
  readonly rule: string;
  readonly title: string;
  readonly isPrivate: boolean;
  readonly meetingDisplay: string;
  readonly createdAt: string;
  readonly next: MeetingBookingOccurrenceView | null;
  readonly overlaps: readonly string[];
  readonly overlapFirst: boolean;
  readonly passcodeUnreadable: boolean;
}

export interface MeetingBookingsView {
  readonly bookings: readonly MeetingBookingView[];
}

const KNOWN_CALENDAR: readonly MeetingCalendarAccessValue[] = ['ready', 'needs_grant', 'unavailable'];
const KNOWN_JOIN_STATES: readonly MeetingJoinStateValue[] = ['joined', 'waiting', 'failed', 'cancelled'];
const KNOWN_ERROR_CODES: readonly MeetingsErrorCodeValue[] = [
  'invalid_request',
  'forbidden',
  'meetings_off',
  'not_found',
  'calendar_failed',
  'calendar_grant_unavailable',
  'unavailable',
  'booking_changed',
  'limit_reached'
];

function asRecord(raw: Object | undefined | null): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function readText(rec: Record<string, Object> | null, key: string): string {
  if (!rec) return '';
  const value = rec[key];
  return typeof value === 'string' ? value.trim() : '';
}

function readBool(rec: Record<string, Object> | null, key: string): boolean {
  if (!rec) return false;
  return rec[key] === true;
}

function readStringArray(rec: Record<string, Object> | null, key: string): string[] {
  if (!rec || !Array.isArray(rec[key])) return [];
  const rawList = rec[key] as Object[];
  const out: string[] = [];
  for (let i = 0; i < rawList.length; i += 1) {
    if (typeof rawList[i] === 'string') {
      const clean = (rawList[i] as string).trim();
      if (clean) out.push(clean);
    }
  }
  return out;
}

function decodeCalendarAccess(raw: string): MeetingCalendarAccessValue {
  for (let i = 0; i < KNOWN_CALENDAR.length; i += 1) {
    if (KNOWN_CALENDAR[i] === raw) return KNOWN_CALENDAR[i];
  }
  return 'unknown';
}

function decodeJoinState(raw: string): MeetingJoinStateValue {
  for (let i = 0; i < KNOWN_JOIN_STATES.length; i += 1) {
    if (KNOWN_JOIN_STATES[i] === raw) return KNOWN_JOIN_STATES[i];
  }
  return 'unknown';
}

function decodeJoinAction(raw: string): MeetingJoinActionValue {
  if (raw === 'passcode' || raw === 'provider_settings') return raw;
  return 'none';
}

function decodeBookingRepeat(raw: string): MeetingBookingRepeatValue {
  return raw === 'series' ? 'series' : 'once';
}

function decodeBookingSource(raw: string): MeetingBookingSourceValue {
  if (raw === 'chat' || raw === 'rule') return raw;
  // Unknown booking sources render as owner per schema contract.
  return 'owner';
}

/** Checks if the connected hub exposes unified meetings joining & booking. */
export function isMeetingsJoinSupported(features: readonly string[] | undefined | null): boolean {
  return Array.isArray(features) && features.includes(MEETINGS_JOIN_FEATURE);
}

/** Builds `GET /api/v1/meetings/upcoming` URL with optional `days` (1..38) and `from`. */
export function meetingsUpcomingPath(days?: number, fromIso?: string): string {
  const params: string[] = [];
  if (days !== undefined && Number.isFinite(days)) {
    const clamped = Math.max(MEETINGS_UPCOMING_MIN_DAYS, Math.min(MEETINGS_UPCOMING_MAX_DAYS, Math.round(days)));
    params.push('days=' + String(clamped));
  }
  const cleanFrom = (fromIso || '').trim();
  if (cleanFrom) {
    params.push('from=' + encodeURIComponent(cleanFrom));
  }
  return params.length > 0 ? MEETINGS_UPCOMING_PATH + '?' + params.join('&') : MEETINGS_UPCOMING_PATH;
}

/** Builds `GET /api/v1/meetings/joins/{id}` / `DELETE /api/v1/meetings/joins/{id}` path. */
export function meetingsJoinPollPath(joinId: string): string {
  const clean = (joinId || '').trim();
  return clean ? MEETINGS_JOINS_PREFIX + encodeURIComponent(clean) : '';
}

/** Builds `DELETE /api/v1/meetings/bookings/{id}?repeat=once|series`. */
export function meetingsBookingCancelPath(bookingId: string, repeat: MeetingBookingRepeatValue): string {
  const clean = (bookingId || '').trim();
  if (!clean) return '';
  const safeRepeat = repeat === 'series' ? 'series' : 'once';
  return MEETINGS_BOOKINGS_PATH + '/' + encodeURIComponent(clean) + '?repeat=' + safeRepeat;
}

/** Builds `POST /api/v1/meetings/bookings/{id}/skip`. */
export function meetingsBookingSkipPath(bookingId: string): string {
  const clean = (bookingId || '').trim();
  return clean ? MEETINGS_BOOKINGS_PATH + '/' + encodeURIComponent(clean) + '/skip' : '';
}

function daysInGregorianMonth(year: number, month: number): number {
  if (month === 2) {
    const leap = (year % 4 === 0 && year % 100 !== 0) || year % 400 === 0;
    return leap ? 29 : 28;
  }
  if (month === 4 || month === 6 || month === 9 || month === 11) return 30;
  return 31;
}

const STRICT_RFC3339_RE = /^(\d{4})-(\d{2})-(\d{2})[Tt](\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(?:[Zz]|([+-])(\d{2}):(\d{2}))$/;
const PICKER_LOCAL_DATETIME_RE = /^(\d{4})-(\d{2})-(\d{2})[Tt ](\d{2}):(\d{2})(?::(\d{2}))?$/;

function padTwoDigits(n: number): string {
  return n < 10 ? '0' + String(n) : String(n);
}

/** Parses a strict RFC 3339 timestamp with `setUTCFullYear` (supporting years 0000..9999 and 9-digit Go `RFC3339Nano` across JS runtimes). */
export function parseStrictRfc3339Ms(raw: string): number {
  const clean = (raw || '').trim();
  const match = STRICT_RFC3339_RE.exec(clean);
  if (!match) return NaN;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = Number(match[6]);
  if (month < 1 || month > 12) return NaN;
  if (day < 1 || day > daysInGregorianMonth(year, month)) return NaN;
  if (hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59) return NaN;
  const fracRaw = match[7] || '';
  const millis = fracRaw ? Number((fracRaw + '000').slice(0, 3)) : 0;
  let offsetMs = 0;
  if (match[8]) {
    const sign = match[8] === '+' ? 1 : -1;
    const tzHour = Number(match[9]);
    const tzMin = Number(match[10]);
    if (tzHour < 0 || tzHour > 23 || tzMin < 0 || tzMin > 59) return NaN;
    offsetMs = sign * (tzHour * 60 + tzMin) * 60000;
  }
  const d = new Date(0);
  d.setUTCFullYear(year, month - 1, day);
  d.setUTCHours(hour, minute, second, millis);
  const ms = d.getTime() - offsetMs;
  return Number.isFinite(ms) ? ms : NaN;
}

/** Reports whether `raw` is a syntactically and calendrically valid RFC 3339 timestamp. */
export function isStrictRfc3339Timestamp(raw: string): boolean {
  return Number.isFinite(parseStrictRfc3339Ms(raw));
}

/**
 * Normalizes a strict RFC 3339 timestamp into an instant-identity key preserving full nanosecond precision
 * (`"<utcMs>.<subMs6Digits>"`, `''` if invalid) so different offsets equate while nanosecond differences remain distinct.
 */
export function rfc3339ExactInstantKey(raw: string): string {
  const clean = (raw || '').trim();
  const ms = parseStrictRfc3339Ms(clean);
  if (!Number.isFinite(ms)) return '';
  const match = STRICT_RFC3339_RE.exec(clean);
  const fracRaw = match && match[7] ? match[7] : '';
  const paddedNano = (fracRaw + '000000000').slice(0, 9);
  return String(ms) + '.' + paddedNano.slice(3, 9);
}

function matchesLocalWallClock(
  d: Date,
  year: number,
  month: number,
  day: number,
  hour: number,
  minute: number,
  second: number
): boolean {
  return d.getFullYear() === year &&
    d.getMonth() === month - 1 &&
    d.getDate() === day &&
    d.getHours() === hour &&
    d.getMinutes() === minute &&
    d.getSeconds() === second;
}

/** Formats a wire timestamp through `parseStrictRfc3339Ms` rather than runtime-dependent `Date.parse`. */
export function formatMeetingTimestampWith(
  iso: string,
  nowMs: number,
  locale: string,
  formatter: (ms: number, now: number, loc: string, includeTime: boolean) => string
): string {
  const clean = (iso || '').trim();
  if (!clean) return '';
  const ms = parseStrictRfc3339Ms(clean);
  if (!Number.isFinite(ms)) return clean;
  return formatter(ms, nowMs, locale, true) || clean;
}

/** Canonicalizes RFC 3339 separator `'t'` -> `'T'` and UTC suffix `'z'` -> `'Z'` for Go's strict `time.Time` JSON decoder. */
export function canonicalizeRfc3339(raw: string): string {
  let out = (raw || '').trim();
  if (out.length >= 20 && out.charAt(10) === 't') {
    out = out.slice(0, 10) + 'T' + out.slice(11);
  }
  if (out.endsWith('z')) {
    out = out.slice(0, out.length - 1) + 'Z';
  }
  return out;
}

/**
 * Normalizes either an RFC 3339 timestamp (canonicalizing lowercase `t`/`z`) or a local
 * minute/second picker string (`YYYY-MM-DDTHH:mm`) using the target wall-clock date's timezone
 * offset (rejecting DST spring-forward gaps and ambiguous fall-back times).
 * Callers passing an explicit `tzOffsetMinutes` own DST gap/ambiguity validation.
 */
export function normalizeBookingStartInput(raw: string, tzOffsetMinutes?: number): string {
  const clean = (raw || '').trim();
  if (!clean) return '';
  if (isStrictRfc3339Timestamp(clean)) return canonicalizeRfc3339(clean);
  const match = PICKER_LOCAL_DATETIME_RE.exec(clean);
  if (!match) return '';
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = Number(match[6] || '0');
  if (month < 1 || month > 12 || day < 1 || day > daysInGregorianMonth(year, month)) return '';
  if (hour < 0 || hour > 23 || minute < 0 || minute > 59 || second < 0 || second > 59) return '';

  let offsetMin: number;
  if (tzOffsetMinutes !== undefined) {
    if (!Number.isFinite(tzOffsetMinutes)) return '';
    offsetMin = Math.trunc(tzOffsetMinutes);
  } else {
    const local = new Date(year, month - 1, day, hour, minute, second, 0);
    if (year < 100) {
      local.setFullYear(year, month - 1, day);
    }
    const localMs = local.getTime();
    if (!Number.isFinite(localMs) || !matchesLocalWallClock(local, year, month, day, hour, minute, second)) {
      return '';
    }
    offsetMin = -local.getTimezoneOffset();
    const beforeOffset = -new Date(localMs - 3 * 3600000).getTimezoneOffset();
    const afterOffset = -new Date(localMs + 3 * 3600000).getTimezoneOffset();
    if (beforeOffset > afterOffset) {
      const shiftMs = (beforeOffset - afterOffset) * 60000;
      const altCandidates: number[] = [localMs - shiftMs, localMs + shiftMs];
      for (let i = 0; i < altCandidates.length; i += 1) {
        const alt = new Date(altCandidates[i]);
        if (matchesLocalWallClock(alt, year, month, day, hour, minute, second) &&
          -alt.getTimezoneOffset() !== offsetMin) {
          return '';
        }
      }
    }
  }
  const absOffset = Math.abs(offsetMin);
  const offsetHour = Math.floor(absOffset / 60);
  const offsetMinute = absOffset % 60;
  if (offsetHour > 23 || offsetMinute > 59) return '';
  const suffix = offsetMin === 0
    ? 'Z'
    : (offsetMin > 0 ? '+' : '-') + padTwoDigits(offsetHour) + ':' + padTwoDigits(offsetMinute);
  const candidate = match[1] + '-' + match[2] + '-' + match[3] + 'T' +
    match[4] + ':' + match[5] + ':' + (match[6] || '00') + suffix;
  return isStrictRfc3339Timestamp(candidate) ? candidate : '';
}

/**
 * Validates RFC 3339 start timestamps for ahead-of-time booking (`> now - 1h` and `<= now + 366d`).
 * Client-side range comparison intentionally uses millisecond precision (`parseStrictRfc3339Ms`)
 * as an approximation to server `time.Time` nanosecond comparisons.
 */
export function isValidBookingStartIso(startIso: string, nowMs: number = Date.now()): boolean {
  const parsed = parseStrictRfc3339Ms(startIso);
  if (!Number.isFinite(parsed)) return false;
  const minMs = nowMs - MEETINGS_TYPED_BOOKING_GRACE_MS;
  const maxMs = nowMs + MEETINGS_BOOKING_MAX_DAYS_AHEAD * 24 * 60 * 60 * 1000;
  return parsed > minMs && parsed <= maxMs;
}

/** Request payload for `POST /api/v1/meetings/calendar-grant`. */
export function buildMeetingCalendarGrantRequest(provider: string): Record<string, Object> | null {
  const cleanProvider = (provider || '').trim();
  if (!cleanProvider) return null;
  return { provider: cleanProvider };
}

/** Request payload for joining a calendar occurrence via `POST /api/v1/meetings/join`. */
export function buildMeetingJoinEventRequest(
  provider: string,
  eventId: string,
  passcode: string = ''
): Record<string, Object> | null {
  const cleanProvider = (provider || '').trim();
  const cleanEventId = (eventId || '').trim();
  if (!cleanProvider || !cleanEventId) return null;
  if (passcode.length > MEETINGS_PASSCODE_MAX_LENGTH) return null;
  const body: Record<string, Object> = {
    provider: cleanProvider,
    event_id: cleanEventId
  };
  if (passcode.length > 0) {
    body['passcode'] = passcode;
  }
  return body;
}

/** Request payload for joining a pasted link or typed number via `POST /api/v1/meetings/join`. */
export function buildMeetingJoinInputRequest(
  rawInput: string,
  passcode: string = '',
  provider: string = ''
): Record<string, Object> | null {
  const cleanInput = (rawInput || '').trim();
  if (!cleanInput) return null;
  if (passcode.length > MEETINGS_PASSCODE_MAX_LENGTH) return null;
  const body: Record<string, Object> = {
    input: cleanInput
  };
  const cleanProvider = (provider || '').trim();
  if (cleanProvider) {
    body['provider'] = cleanProvider;
  }
  if (passcode.length > 0) {
    body['passcode'] = passcode;
  }
  return body;
}

/** Request payload for booking a calendar occurrence (`once` or `series`). */
export function buildMeetingBookingEventRequest(
  provider: string,
  eventId: string,
  repeat: MeetingBookingRepeatValue,
  passcode: string = ''
): Record<string, Object> | null {
  const cleanProvider = (provider || '').trim();
  const cleanEventId = (eventId || '').trim();
  if (!cleanProvider || !cleanEventId) return null;
  if (passcode.length > MEETINGS_PASSCODE_MAX_LENGTH) return null;
  const body: Record<string, Object> = {
    provider: cleanProvider,
    event_id: cleanEventId,
    repeat: repeat === 'series' ? 'series' : 'once'
  };
  if (passcode.length > 0) {
    body['passcode'] = passcode;
  }
  return body;
}

/** Request payload for booking a pasted link or typed meeting number at `startIso`. */
export function buildMeetingBookingTypedRequest(
  rawInput: string,
  startIso: string,
  passcode: string = '',
  provider: string = '',
  nowMs: number = Date.now()
): Record<string, Object> | null {
  const cleanInput = (rawInput || '').trim();
  const cleanStart = canonicalizeRfc3339(startIso);
  if (!cleanInput || !isValidBookingStartIso(cleanStart, nowMs)) return null;
  if (passcode.length > MEETINGS_PASSCODE_MAX_LENGTH) return null;
  const body: Record<string, Object> = {
    input: cleanInput,
    start: cleanStart
  };
  const cleanProvider = (provider || '').trim();
  if (cleanProvider) {
    body['provider'] = cleanProvider;
  }
  if (passcode.length > 0) {
    body['passcode'] = passcode;
  }
  return body;
}

/** Request payload for `POST /api/v1/meetings/bookings/{id}/skip`. */
export function buildMeetingBookingSkipRequest(eventId: string = ''): Record<string, Object> {
  const cleanEventId = (eventId || '').trim();
  if (!cleanEventId) return {};
  return { event_id: cleanEventId };
}

/** Parses `GET /api/v1/meetings/upcoming`. */
export function parseMeetingsUpcoming(raw: Object | undefined | null): MeetingsUpcomingView {
  const rec = asRecord(raw);
  const providers: MeetingProviderView[] = [];
  if (rec && Array.isArray(rec['providers'])) {
    const items = rec['providers'] as Object[];
    for (let i = 0; i < items.length; i += 1) {
      const p = asRecord(items[i]);
      if (!p) continue;
      const providerId = readText(p, 'provider');
      if (!providerId) continue;
      const calendar = decodeCalendarAccess(readText(p, 'calendar'));
      const grantPending = calendar === 'needs_grant' && readBool(p, 'grant_pending');
      providers.push({
        provider: providerId,
        calendar: calendar,
        grantPending: grantPending,
        grantLink: grantPending ? readText(p, 'grant_link') : ''
      });
    }
  }
  const events: MeetingOccurrenceView[] = [];
  if (rec && Array.isArray(rec['events'])) {
    const items = rec['events'] as Object[];
    for (let i = 0; i < items.length; i += 1) {
      const ev = asRecord(items[i]);
      if (!ev) continue;
      const provider = readText(ev, 'provider');
      const eventId = readText(ev, 'event_id');
      const start = readText(ev, 'start');
      if (!provider || !eventId || !start) continue;
      const bookingId = readText(ev, 'booking_id');
      const rawBookingRepeat = readText(ev, 'booking_repeat');
      const rawJoinState = readText(ev, 'join_state');
      events.push({
        provider: provider,
        eventId: eventId,
        title: readText(ev, 'title'),
        start: start,
        end: readText(ev, 'end'),
        meetingDisplay: readText(ev, 'meeting_display'),
        isOrganizer: readBool(ev, 'is_organizer'),
        organizerName: readText(ev, 'organizer_name'),
        inProgress: readBool(ev, 'in_progress'),
        isPrivate: readBool(ev, 'private'),
        repeating: readBool(ev, 'repeating'),
        bookingId: bookingId,
        bookingRepeat: bookingId && rawBookingRepeat ? decodeBookingRepeat(rawBookingRepeat) : (bookingId ? 'once' : ''),
        overlaps: readStringArray(ev, 'overlaps'),
        overlapFirst: readBool(ev, 'overlap_first'),
        joinState: rawJoinState ? decodeJoinState(rawJoinState) : ''
      });
    }
  }
  return {
    providers: providers,
    events: events,
    until: readText(rec, 'until')
  };
}

/** Collision-free occurrence key for ArkUI ids, ForEach keys, and pagination dedupe. */
export function meetingOccurrenceKey(provider: string, eventId: string): string {
  return encodeURIComponent(provider) + ':' + encodeURIComponent(eventId);
}

function isValidOptionalJoinState(raw: Object | undefined | null): boolean {
  if (raw === undefined || raw === null) return true;
  if (typeof raw !== 'string') return false;
  const clean = (raw as string).trim();
  return clean === '' || clean === 'joined' || clean === 'waiting' || clean === 'failed' || clean === 'cancelled';
}

/** Parses `GET /api/v1/meetings/upcoming` authoritatively, returning `null` if required collections, cursor, or identities are malformed or duplicated. */
export function parseAuthoritativeMeetingsUpcoming(raw: Object | undefined | null): MeetingsUpcomingView | null {
  const rec = asRecord(raw);
  if (!rec || !Array.isArray(rec['providers']) || !Array.isArray(rec['events'])) {
    return null;
  }
  if (typeof rec['until'] !== 'string' || !isStrictRfc3339Timestamp(rec['until'] as string)) {
    return null;
  }
  const providers = rec['providers'] as Object[];
  const seenProviders: Set<string> = new Set<string>();
  for (let i = 0; i < providers.length; i += 1) {
    const p = asRecord(providers[i]);
    const pid = readText(p, 'provider');
    const rawCal = p && typeof p['calendar'] === 'string' ? (p['calendar'] as string).trim() : '';
    const validCal = rawCal === 'ready' || rawCal === 'needs_grant' || rawCal === 'unavailable';
    if (!p || !pid || !validCal || seenProviders.has(pid)) return null;
    seenProviders.add(pid);
  }
  const events = rec['events'] as Object[];
  const seenOccurrences: Set<string> = new Set<string>();
  for (let i = 0; i < events.length; i += 1) {
    const ev = asRecord(events[i]);
    const evProvider = readText(ev, 'provider');
    const evId = readText(ev, 'event_id');
    const hasStringTitle = ev !== null && typeof ev['title'] === 'string';
    const evStart = ev && typeof ev['start'] === 'string' ? (ev['start'] as string).trim() : '';
    const evEnd = ev && typeof ev['end'] === 'string' ? (ev['end'] as string).trim() : '';
    if (!ev || !evProvider || !evId || !hasStringTitle ||
      !isStrictRfc3339Timestamp(evStart) || !isStrictRfc3339Timestamp(evEnd)) {
      return null;
    }
    const occKey = meetingOccurrenceKey(evProvider, evId);
    if (seenOccurrences.has(occKey)) return null;
    seenOccurrences.add(occKey);
    if (ev['booking_id'] !== undefined && ev['booking_id'] !== null && typeof ev['booking_id'] !== 'string') {
      return null;
    }
    const bookingId = readText(ev, 'booking_id');
    if (ev['booking_repeat'] !== undefined && ev['booking_repeat'] !== null) {
      if (typeof ev['booking_repeat'] !== 'string') return null;
      const cleanRepeat = (ev['booking_repeat'] as string).trim();
      if (cleanRepeat !== '') {
        if (cleanRepeat !== 'once' && cleanRepeat !== 'series') return null;
        if (!bookingId) return null;
      }
    }
    if (!isValidOptionalJoinState(ev['join_state'])) {
      return null;
    }
  }
  return parseMeetingsUpcoming(rec);
}

/** Parses `POST /api/v1/meetings/calendar-grant` response (`link`). */
export function parseMeetingCalendarGrantLink(raw: Object | undefined | null): string {
  return readText(asRecord(raw), 'link');
}

/** Parses `MeetingJoin`. */
export function parseMeetingJoin(raw: Object | undefined | null): MeetingJoinView {
  const rec = asRecord(raw);
  return {
    provider: readText(rec, 'provider'),
    joinId: readText(rec, 'join_id'),
    state: decodeJoinState(readText(rec, 'state')),
    recordingId: readText(rec, 'recording_id'),
    reason: readText(rec, 'reason'),
    message: readText(rec, 'message'),
    giveUpAt: readText(rec, 'give_up_at'),
    retryable: readBool(rec, 'retryable'),
    action: decodeJoinAction(readText(rec, 'action'))
  };
}

/**
 * Parses `MeetingJoin` authoritatively for POST/GET/DELETE join lifecycle responses,
 * requiring a valid provider, known state, `join_id` for non-failed states, and matching expectations.
 */
export function parseAuthoritativeMeetingJoin(
  raw: Object | undefined | null,
  expectedJoinId: string = '',
  expectedProvider: string = ''
): MeetingJoinView | null {
  const rec = asRecord(raw);
  if (!rec) return null;
  const provider = readText(rec, 'provider');
  if (!provider) return null;
  if (typeof rec['state'] !== 'string') return null;
  const rawState = (rec['state'] as string).trim();
  if (rawState !== 'joined' && rawState !== 'waiting' && rawState !== 'failed' && rawState !== 'cancelled') {
    return null;
  }
  if (rec['join_id'] !== undefined && rec['join_id'] !== null && typeof rec['join_id'] !== 'string') {
    return null;
  }
  const joinId = readText(rec, 'join_id');
  if (rawState !== 'failed' && !joinId) return null;
  const cleanExpectedId = expectedJoinId.trim();
  if (cleanExpectedId && joinId !== cleanExpectedId) return null;
  const cleanExpectedProvider = expectedProvider.trim();
  if (cleanExpectedProvider && provider !== cleanExpectedProvider) return null;
  return parseMeetingJoin(rec);
}

/** Parses one `MeetingBooking`. */
export function parseMeetingBooking(raw: Object | undefined | null): MeetingBookingView | null {
  const rec = asRecord(raw);
  if (!rec) return null;
  const id = readText(rec, 'id');
  const provider = readText(rec, 'provider');
  if (!id || !provider) return null;
  let next: MeetingBookingOccurrenceView | null = null;
  const nextRec = asRecord(rec['next'] as Object);
  if (nextRec) {
    const start = readText(nextRec, 'start');
    if (start) {
      const rawJoinState = readText(nextRec, 'join_state');
      next = {
        eventId: readText(nextRec, 'event_id'),
        start: start,
        end: readText(nextRec, 'end'),
        joinId: readText(nextRec, 'join_id'),
        joinState: rawJoinState ? decodeJoinState(rawJoinState) : ''
      };
    }
  }
  return {
    id: id,
    provider: provider,
    repeat: decodeBookingRepeat(readText(rec, 'repeat')),
    source: decodeBookingSource(readText(rec, 'source')),
    rule: readText(rec, 'rule'),
    title: readText(rec, 'title'),
    isPrivate: readBool(rec, 'private'),
    meetingDisplay: readText(rec, 'meeting_display'),
    createdAt: readText(rec, 'created_at'),
    next: next,
    overlaps: readStringArray(rec, 'overlaps'),
    overlapFirst: readBool(rec, 'overlap_first'),
    passcodeUnreadable: readBool(rec, 'passcode_unreadable')
  };
}

/** Parses one `MeetingBooking` authoritatively, validating required timestamps, wire enums, `next`, optional `expectedId`, and optional `expectedProvider`. */
export function parseAuthoritativeMeetingBooking(
  raw: Object | undefined | null,
  expectedId: string = '',
  expectedProvider: string = ''
): MeetingBookingView | null {
  const rec = asRecord(raw);
  if (!rec) return null;
  if (typeof rec['repeat'] !== 'string') return null;
  const rawRepeat = (rec['repeat'] as string).trim();
  if (rawRepeat !== 'once' && rawRepeat !== 'series') return null;
  if (typeof rec['source'] !== 'string') return null;
  const rawSource = (rec['source'] as string).trim();
  if (rawSource !== 'owner' && rawSource !== 'chat' && rawSource !== 'rule') return null;
  if (rec['passcode_unreadable'] !== undefined && typeof rec['passcode_unreadable'] !== 'boolean') {
    return null;
  }
  const rawCreatedAt = typeof rec['created_at'] === 'string' ? (rec['created_at'] as string).trim() : '';
  if (!isStrictRfc3339Timestamp(rawCreatedAt)) return null;
  if (rec['next'] !== undefined && rec['next'] !== null) {
    const nextRec = asRecord(rec['next'] as Object);
    const nextStart = nextRec && typeof nextRec['start'] === 'string' ? (nextRec['start'] as string).trim() : '';
    if (!nextRec || !isStrictRfc3339Timestamp(nextStart)) return null;
    if (nextRec['end'] !== undefined && nextRec['end'] !== null) {
      const nextEnd = typeof nextRec['end'] === 'string' ? (nextRec['end'] as string).trim() : '';
      if (!isStrictRfc3339Timestamp(nextEnd)) return null;
    }
    if (nextRec['event_id'] !== undefined && nextRec['event_id'] !== null && typeof nextRec['event_id'] !== 'string') {
      return null;
    }
    if (nextRec['join_id'] !== undefined && nextRec['join_id'] !== null && typeof nextRec['join_id'] !== 'string') {
      return null;
    }
    if (!isValidOptionalJoinState(nextRec['join_state'])) {
      return null;
    }
  }
  const parsed = parseMeetingBooking(rec);
  if (!parsed) return null;
  const cleanId = expectedId.trim();
  const cleanProvider = expectedProvider.trim();
  if (cleanId && parsed.id !== cleanId) return null;
  if (cleanProvider && parsed.provider !== cleanProvider) return null;
  return parsed;
}

/** Parses `MeetingBookings` (`bookings: [...]`) authoritatively, rejecting missing collections, duplicate IDs, or malformed records. */
export function parseAuthoritativeMeetingBookings(raw: Object | undefined | null): MeetingBookingsView | null {
  const rec = asRecord(raw);
  if (!rec || !Array.isArray(rec['bookings'])) return null;
  const items = rec['bookings'] as Object[];
  const bookings: MeetingBookingView[] = [];
  const seen: Set<string> = new Set<string>();
  for (let i = 0; i < items.length; i += 1) {
    const parsed = parseAuthoritativeMeetingBooking(items[i]);
    if (!parsed || seen.has(parsed.id)) return null;
    seen.add(parsed.id);
    bookings.push(parsed);
  }
  return { bookings: bookings };
}

/** Parses `MeetingBookings` (`bookings: [...]`). */
export function parseMeetingBookings(raw: Object | undefined | null): MeetingBookingsView {
  const rec = asRecord(raw);
  const bookings: MeetingBookingView[] = [];
  if (rec && Array.isArray(rec['bookings'])) {
    const items = rec['bookings'] as Object[];
    for (let i = 0; i < items.length; i += 1) {
      const parsed = parseMeetingBooking(items[i]);
      if (parsed) bookings.push(parsed);
    }
  }
  return { bookings: bookings };
}

/** Decodes `MeetingsError.code`. */
export function decodeMeetingsErrorCode(raw: string): MeetingsErrorCodeValue {
  const clean = (raw || '').trim();
  for (let i = 0; i < KNOWN_ERROR_CODES.length; i += 1) {
    if (KNOWN_ERROR_CODES[i] === clean) return KNOWN_ERROR_CODES[i];
  }
  return 'unknown';
}

/** Hides meetings UI when hub reports `forbidden` or `meetings_off`. */
export function shouldHideMeetingsForError(code: MeetingsErrorCodeValue): boolean {
  return code === 'forbidden' || code === 'meetings_off';
}

/** Renders a provider id as a small human label while passing unknown IDs verbatim. */
export function formatProviderLabel(providerId: string): string {
  const clean = (providerId || '').trim();
  if (!clean) return '';
  if (clean === 'feishu') return 'Feishu';
  if (clean === 'lark') return 'Lark';
  if (clean === 'zoom') return 'Zoom';
  if (clean === 'teams') return 'Teams';
  if (clean === 'tencent' || clean === 'wemeet') return 'Tencent Meeting';
  return clean;
}

/** Never leak private calendar event titles to shared surfaces, notifications, or widgets. */
export function sanitizeSharedMeetingTitle(title: string, isPrivate: boolean, fallbackTitle: string): string {
  if (isPrivate) return fallbackTitle;
  const clean = (title || '').trim();
  return clean || fallbackTitle;
}

/** Whether a booked or upcoming overlapping meeting will defer to an earlier booking. */
export function needsBookingOverlapNotice(overlaps: readonly string[], overlapFirst: boolean): boolean {
  return overlaps.length > 0 && !overlapFirst;
}

/** True only when calendar is `needs_grant` and no grant is already pending. */
export function shouldOfferCalendarGrant(status: MeetingProviderView): boolean {
  return status.calendar === 'needs_grant' && !status.grantPending;
}

/** Returns existing authorization link if pending; never issue a new grant request when present. */
export function resolveGrantResumeLink(status: MeetingProviderView): string {
  if (status.calendar !== 'needs_grant' || !status.grantPending) return '';
  return status.grantLink;
}

/** Whether a booking supports `POST /api/v1/meetings/bookings/{id}/skip` (series or auto-join rule booking). */
export function canSkipMeetingBooking(booking: MeetingBookingView): boolean {
  return booking.repeat === 'series' || booking.source === 'rule';
}

/** Whether a bookings-list card should expose Skip Next (one-off rule skip always enabled; series—including rule series—requires a known non-empty next event ID). */
export function canSkipMeetingBookingCard(booking: MeetingBookingView): boolean {
  if (booking.source === 'rule' && booking.repeat === 'once') return true;
  return booking.repeat === 'series' && booking.next !== null && booking.next.eventId.trim() !== '';
}

/** Whether a booking offers `DELETE /api/v1/meetings/bookings/{id}` (rule bookings are skipped only). */
export function canCancelMeetingBooking(booking: MeetingBookingView): boolean {
  return booking.source !== 'rule';
}

/** Indexes committed bookings by booking ID for O(1) upcoming-card resolution. */
export function indexBookingsById(bookings: readonly MeetingBookingView[]): Map<string, MeetingBookingView> {
  const index: Map<string, MeetingBookingView> = new Map<string, MeetingBookingView>();
  for (let i = 0; i < bookings.length; i += 1) {
    index.set(bookings[i].id, bookings[i]);
  }
  return index;
}

/** Builds an occurrence-keyed lookup of cached bookings whose `next.eventId` is populated. */
export function indexBookingsByOccurrence(bookings: readonly MeetingBookingView[]): Map<string, MeetingBookingView[]> {
  const index: Map<string, MeetingBookingView[]> = new Map<string, MeetingBookingView[]>();
  for (let i = 0; i < bookings.length; i += 1) {
    const b = bookings[i];
    if (b.next !== null && b.next.eventId !== '') {
      const key = meetingOccurrenceKey(b.provider, b.next.eventId);
      const list = index.get(key);
      if (list) {
        list.push(b);
      } else {
        index.set(key, [b]);
      }
    }
  }
  return index;
}

/** Returns whether a cached booking agrees with an upcoming occurrence's provider, repeat, and one-off event identity. */
export function isCompatibleOccurrenceBooking(ev: MeetingOccurrenceView, matched: MeetingBookingView): boolean {
  if (matched.provider !== ev.provider) return false;
  if (ev.bookingRepeat !== '' && matched.repeat !== ev.bookingRepeat) return false;
  if (matched.repeat === 'once' && matched.next !== null &&
    matched.next.eventId !== '' && matched.next.eventId !== ev.eventId) {
    return false;
  }
  return true;
}

/** Resolves an upcoming occurrence's `bookingId` only when provider, scope (if present), and one-off occurrence association agree. */
export function resolveUpcomingBookingForEvent(
  ev: MeetingOccurrenceView,
  bookings: readonly MeetingBookingView[]
): MeetingBookingView | null {
  if (!ev.bookingId) return null;
  for (let i = 0; i < bookings.length; i += 1) {
    const matched = bookings[i];
    if (matched.id === ev.bookingId) {
      return isCompatibleOccurrenceBooking(ev, matched) ? matched : null;
    }
  }
  return null;
}

function classifyUpcomingOccurrenceAction(
  ev: MeetingOccurrenceView,
  matched: MeetingBookingView | null,
  bookingsSnapshotCurrent: boolean,
  ruleBookingsCurrent: boolean,
  rulesReconcileRequired: boolean,
  conflictingBooking: MeetingBookingView | null = null
): MeetingUpcomingActionDescriptor {
  const fallbackRepeat: MeetingBookingRepeatValue = ev.bookingRepeat === 'series' ? 'series' : 'once';
  if (!ev.bookingId) {
    if (conflictingBooking !== null) {
      return {
        kind: 'reconcile',
        matched: conflictingBooking,
        repeat: conflictingBooking.repeat,
        source: conflictingBooking.source
      };
    }
    return { kind: 'none', matched: null, repeat: fallbackRepeat, source: 'owner' };
  }
  if (!bookingsSnapshotCurrent || !matched) {
    return {
      kind: 'reconcile',
      matched: matched,
      repeat: matched ? matched.repeat : fallbackRepeat,
      source: matched ? matched.source : 'owner'
    };
  }
  if (matched.source === 'rule' && (!ruleBookingsCurrent || rulesReconcileRequired)) {
    return { kind: 'reconcile', matched: matched, repeat: matched.repeat, source: matched.source };
  }
  return {
    kind: canCancelMeetingBooking(matched) ? 'cancel' : 'skip',
    matched: matched,
    repeat: matched.repeat,
    source: matched.source
  };
}

/** Single-pass O(1) upcoming occurrence resolver returning matched booking, action classification, repeat, and source. */
export function resolveUpcomingOccurrenceAction(
  ev: MeetingOccurrenceView,
  bookingsById: Map<string, MeetingBookingView>,
  bookingsSnapshotCurrent: boolean,
  ruleBookingsCurrent: boolean = true,
  rulesReconcileRequired: boolean = false,
  bookingsByOcc?: Map<string, MeetingBookingView[]>
): MeetingUpcomingActionDescriptor {
  const rawMatched = ev.bookingId ? bookingsById.get(ev.bookingId) : undefined;
  const matched = rawMatched && isCompatibleOccurrenceBooking(ev, rawMatched) ? rawMatched : null;
  let conflictingBooking: MeetingBookingView | null = null;
  if (!ev.bookingId && bookingsByOcc) {
    const candidates = bookingsByOcc.get(meetingOccurrenceKey(ev.provider, ev.eventId));
    if (candidates && candidates.length > 0) {
      conflictingBooking = candidates[0];
    }
  }
  return classifyUpcomingOccurrenceAction(ev, matched, bookingsSnapshotCurrent, ruleBookingsCurrent, rulesReconcileRequired, conflictingBooking);
}

/** Classifies upcoming occurrence booking action, routing missing or cross-provider associations to `'reconcile'`. */
export function resolveUpcomingBookingActionKind(
  ev: MeetingOccurrenceView,
  bookings: readonly MeetingBookingView[],
  bookingsSnapshotCurrent: boolean,
  ruleBookingsCurrent: boolean = true,
  rulesReconcileRequired: boolean = false
): 'none' | 'skip' | 'cancel' | 'reconcile' {
  const matched = ev.bookingId ? resolveUpcomingBookingForEvent(ev, bookings) : null;
  let conflictingBooking: MeetingBookingView | null = null;
  if (!ev.bookingId) {
    for (let i = 0; i < bookings.length; i += 1) {
      const b = bookings[i];
      if (b.provider === ev.provider && b.next !== null && b.next.eventId === ev.eventId) {
        conflictingBooking = b;
        break;
      }
    }
  }
  return classifyUpcomingOccurrenceAction(ev, matched, bookingsSnapshotCurrent, ruleBookingsCurrent, rulesReconcileRequired, conflictingBooking).kind;
}

/** Returns whether a port string is an integer in 1..65535 without leading zeros. */
function isValidGrantPort(port: string): boolean {
  if (port.length === 0 || port.length > 5 || port.startsWith('0')) return false;
  for (let i = 0; i < port.length; i += 1) {
    const code = port.charCodeAt(i);
    if (code < 0x30 || code > 0x39) return false;
  }
  const n = Number(port);
  return Number.isInteger(n) && n >= 1 && n <= 65535;
}

function isAsciiHexDigit(code: number): boolean {
  return (code >= 0x30 && code <= 0x39) ||
    (code >= 0x41 && code <= 0x46) ||
    (code >= 0x61 && code <= 0x66);
}

function isValidIpv4Quad(part: string): boolean {
  const segs = part.split('.');
  if (segs.length !== 4) return false;
  for (let i = 0; i < segs.length; i += 1) {
    const seg = segs[i];
    if (seg.length === 0 || seg.length > 3) return false;
    if (seg.length > 1 && seg.startsWith('0')) return false;
    for (let j = 0; j < seg.length; j += 1) {
      const code = seg.charCodeAt(j);
      if (code < 0x30 || code > 0x39) return false;
    }
    if (Number(seg) > 255) return false;
  }
  return true;
}

function countIpv6Groups(half: string, allowTrailingIpv4: boolean): number {
  if (half === '') return 0;
  const parts = half.split(':');
  let count = 0;
  for (let i = 0; i < parts.length; i += 1) {
    const part = parts[i];
    if (!part) return -1;
    if (i === parts.length - 1 && allowTrailingIpv4 && part.includes('.')) {
      if (!isValidIpv4Quad(part)) return -1;
      count += 2;
    } else {
      if (part.length > 4) return -1;
      for (let j = 0; j < part.length; j += 1) {
        if (!isAsciiHexDigit(part.charCodeAt(j))) return -1;
      }
      count += 1;
    }
  }
  return count;
}

function isValidIpv6Literal(addr: string): boolean {
  if (!addr || addr.includes(':::')) return false;
  const chunks = addr.split('::');
  if (chunks.length > 2) return false;
  if (chunks.length === 1) {
    return countIpv6Groups(chunks[0], true) === 8;
  }
  const left = countIpv6Groups(chunks[0], false);
  const right = countIpv6Groups(chunks[1], true);
  return left >= 0 && right >= 0 && left + right <= 7;
}

function isValidHostname(host: string): boolean {
  if (!host || host.length > 253 || host.startsWith('.') || host.endsWith('.') || host.includes('..')) {
    return false;
  }
  const labels = host.split('.');
  for (let i = 0; i < labels.length; i += 1) {
    const label = labels[i];
    if (label.length === 0 || label.length > 63 || label.startsWith('-') || label.endsWith('-')) {
      return false;
    }
    for (let j = 0; j < label.length; j += 1) {
      const code = label.charCodeAt(j);
      const isAlphaNum = (code >= 0x30 && code <= 0x39) ||
        (code >= 0x41 && code <= 0x5a) ||
        (code >= 0x61 && code <= 0x7a);
      if (!isAlphaNum && code !== 0x2d) return false;
    }
  }
  return true;
}

/** Validates HTTPS external grant URLs (with IPv6/hostname/port verification) before handing to OS browser launch. */
export function isSafeExternalGrantUrl(rawUrl: string): boolean {
  const trimmed = (rawUrl || '').trim();
  if (!trimmed || trimmed.length > 2048) return false;
  for (let i = 0; i < trimmed.length; i += 1) {
    const code = trimmed.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f) return false;
  }
  if (!trimmed.toLowerCase().startsWith('https://')) return false;
  const rest = trimmed.slice(8);
  let authorityEnd = rest.length;
  const seps = ['/', '?', '#'];
  for (let i = 0; i < seps.length; i += 1) {
    const idx = rest.indexOf(seps[i]);
    if (idx >= 0 && idx < authorityEnd) authorityEnd = idx;
  }
  const authority = rest.slice(0, authorityEnd);
  if (!authority || authority.includes('@') || authority.includes('\\')) return false;
  if (authority.startsWith('[')) {
    const closeIdx = authority.indexOf(']');
    if (closeIdx <= 1) return false;
    const after = authority.slice(closeIdx + 1);
    if (after.includes(']')) return false;
    if (after !== '') {
      if (!after.startsWith(':') || !isValidGrantPort(after.slice(1))) return false;
    }
    return isValidIpv6Literal(authority.slice(1, closeIdx));
  }
  if (authority.includes('[') || authority.includes(']')) return false;
  const firstColon = authority.indexOf(':');
  const lastColon = authority.lastIndexOf(':');
  if (firstColon !== lastColon) return false;
  const host = firstColon >= 0 ? authority.slice(0, firstColon) : authority;
  if (firstColon >= 0 && !isValidGrantPort(authority.slice(firstColon + 1))) return false;
  return isValidHostname(host);
}

/** Trims and validates an external grant URL, returning '' if unsafe. */
export function normalizeSafeExternalGrantUrl(rawUrl: string): string {
  return isSafeExternalGrantUrl(rawUrl) ? rawUrl.trim() : '';
}

/**
 * Deterministic total-order comparator for upcoming occurrences.
 * Upstream `meetings/service.go:514-519` sorts by `(start, event_id)`; `provider` is a client-side tie-breaker.
 * Sub-millisecond ordering relies on `rfc3339ExactInstantKey()` zero-padding fractional seconds to a fixed
 * 6-digit sub-ms string (`"<ms>.<6digits>"`) so lexical comparison is exact when `aMs === bMs`.
 */
export function compareMeetingOccurrences(a: MeetingOccurrenceView, b: MeetingOccurrenceView): number {
  const aMs = parseStrictRfc3339Ms(a.start);
  const bMs = parseStrictRfc3339Ms(b.start);
  const aFinite = Number.isFinite(aMs);
  const bFinite = Number.isFinite(bMs);
  if (aFinite !== bFinite) {
    return aFinite ? -1 : 1;
  }
  if (aFinite && bFinite) {
    if (aMs !== bMs) return aMs - bMs;
    const aExact = rfc3339ExactInstantKey(a.start);
    const bExact = rfc3339ExactInstantKey(b.start);
    if (aExact !== bExact) return aExact < bExact ? -1 : 1;
  } else if (a.start !== b.start) {
    return a.start < b.start ? -1 : 1;
  }
  if (a.eventId !== b.eventId) return a.eventId < b.eventId ? -1 : 1;
  if (a.provider !== b.provider) return a.provider < b.provider ? -1 : 1;
  return 0;
}

/** Maps a decoded meetings error code to a localized resource key. */
export function meetingsErrorStringKey(errorCode: string): string {
  if (errorCode === 'forbidden' || errorCode === 'meetings_off') return '';
  if (errorCode === 'booking_changed') return 'meetings_err_booking_changed';
  if (errorCode === 'booking_rebooked') return 'meetings_err_booking_rebooked';
  if (errorCode === 'booking_unconfirmed') return 'meetings_err_booking_unconfirmed';
  if (errorCode === 'join_unconfirmed') return 'meetings_err_join_unconfirmed';
  if (errorCode === 'limit_reached') return 'meetings_err_limit_reached';
  if (errorCode === 'skip_limit_reached') return 'meetings_err_skip_limit_reached';
  if (errorCode === 'calendar_failed') return 'meetings_err_calendar_failed';
  if (errorCode === 'calendar_grant_unavailable') return 'meetings_err_grant_unavailable';
  if (errorCode === 'invalid_request') return 'meetings_err_invalid_request';
  if (errorCode === 'unavailable') return 'meetings_err_unavailable';
  if (errorCode !== '') return 'meetings_generic_failed';
  return '';
}

export const MEETINGS_UPCOMING_VISIBLE_STEP: number = 40;

/** Filters upcoming occurrences to providers whose calendar access is currently `'ready'`. */
export function filterEventsForReadyProviders(
  events: readonly MeetingOccurrenceView[],
  providers: readonly MeetingProviderView[]
): MeetingOccurrenceView[] {
  const ready: Set<string> = new Set<string>();
  for (let i = 0; i < providers.length; i += 1) {
    if (providers[i].calendar === 'ready') {
      ready.add(providers[i].provider);
    }
  }
  const out: MeetingOccurrenceView[] = [];
  for (let i = 0; i < events.length; i += 1) {
    if (ready.has(events[i].provider)) {
      out.push(events[i]);
    }
  }
  return out;
}

/** Bounds rendered upcoming rows to an incremental client-side window so dense paginated caches do not mount thousands of cards eagerly. */
export function visibleUpcomingWindow(
  events: readonly MeetingOccurrenceView[],
  limit: number
): MeetingOccurrenceView[] {
  const safeLimit = Number.isFinite(limit) && limit > MEETINGS_UPCOMING_VISIBLE_STEP
    ? Math.floor(limit)
    : MEETINGS_UPCOMING_VISIBLE_STEP;
  return events.slice(0, safeLimit);
}

function stableContentDigest(parts: readonly string[]): string {
  const encoded = JSON.stringify(parts);
  let h1 = 0x811c9dc5;
  let h2 = 0x9e3779b1;
  for (let i = 0; i < encoded.length; i += 1) {
    const ch = encoded.charCodeAt(i);
    h1 ^= ch;
    h1 = Math.imul(h1, 0x01000193) >>> 0;
    h2 ^= ch + ((i & 0xff) << 8);
    h2 = Math.imul(h2, 0x85ebca6b) >>> 0;
  }
  return h1.toString(36) + '-' + h2.toString(36);
}

/** Best-effort sanitization returning a safe, non-URL, non-private meeting label (<= 120 code points) for active-join card display. */
export function safeMeetingJoinDisplayLabel(title: string, meetingDisplay: string, isPrivate: boolean): string {
  if (isPrivate) return '';
  const candidates: readonly string[] = [title || '', meetingDisplay || ''];
  for (let i = 0; i < candidates.length; i += 1) {
    const trimmed = candidates[i].trim();
    if (!trimmed) continue;
    const looksLikeUrlOrAddress =
      trimmed.includes('://') ||
      trimmed.startsWith('//') ||
      /(?:^|[\s(\[<:;,'"\u2013\u2014])\/\/[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+/.test(trimmed) ||
      /(?:^|[\s(\[<:;,'"\u2013\u2014])(?:[A-Za-z0-9-]+\.)+[A-Za-z]{2,}(?::\d{1,5})?(?:\/|\?|#)/.test(trimmed) ||
      /(?:^|[\s(\[<:;,'"\u2013\u2014])www\.[A-Za-z0-9-]+\.[A-Za-z]{2,}/i.test(trimmed) ||
      /\?[^=\s]+=/.test(trimmed) ||
      // Intentional fail-safe over-match (e.g., `&shipping=`, `&author=`) for untrusted label sanitization.
      /[&;#][^=\s]*(?:pwd|passw(?:or)?d|passcode|pin|token|auth)[^=\s]*=/i.test(trimmed);
    if (looksLikeUrlOrAddress || trimmed.includes('\r') || trimmed.includes('\n')) {
      continue;
    }
    return Array.from(trimmed).slice(0, 120).join('');
  }
  return '';
}

/** Builds a content-sensitive per-attempt render key for the active-join card that avoids embedding raw display text. */
export function meetingActiveJoinRenderKey(join: MeetingJoinView, attemptId: number, label: string = ''): string {
  return 'join:' + String(attemptId) + ':' + stableContentDigest([
    join.provider,
    join.joinId,
    join.state,
    join.action,
    join.retryable ? '1' : '0',
    join.recordingId,
    join.giveUpAt,
    join.message,
    label,
    String(attemptId)
  ]);
}

/** Builds a content-sensitive row-scoped render key for a calendar provider grant row that avoids embedding authorization URLs. */
export function meetingProviderRowRenderKey(status: MeetingProviderView): string {
  return 'prov:' + status.provider + ':' + stableContentDigest([
    status.provider,
    status.calendar,
    status.grantPending ? '1' : '0',
    status.grantLink
  ]);
}

/** Builds a content-sensitive row-scoped render key for a scheduled booking card that avoids embedding raw display text. */
export function meetingBookingRowRenderKey(b: MeetingBookingView): string {
  return 'bk:' + b.id + ':' + stableContentDigest([
    b.id,
    b.provider,
    b.repeat,
    b.source,
    b.rule,
    b.title,
    b.isPrivate ? '1' : '0',
    b.meetingDisplay,
    b.passcodeUnreadable ? '1' : '0',
    b.overlapFirst ? '1' : '0',
    JSON.stringify(b.overlaps),
    b.next ? JSON.stringify([b.next.eventId, b.next.start, b.next.end, b.next.joinId, b.next.joinState]) : ''
  ]);
}

/** Builds a content-sensitive row-scoped render key for an upcoming occurrence row and action descriptor that avoids embedding raw display text. */
export function meetingUpcomingRowRenderKey(
  ev: MeetingOccurrenceView,
  action: MeetingUpcomingActionDescriptor
): string {
  return 'occ:' + ev.provider + ':' + ev.eventId + ':' + stableContentDigest([
    ev.provider,
    ev.eventId,
    ev.title,
    ev.start,
    ev.end,
    ev.meetingDisplay,
    ev.isOrganizer ? '1' : '0',
    ev.organizerName,
    ev.inProgress ? '1' : '0',
    ev.isPrivate ? '1' : '0',
    ev.repeating ? '1' : '0',
    ev.bookingId,
    ev.bookingRepeat,
    ev.joinState,
    ev.overlapFirst ? '1' : '0',
    JSON.stringify(ev.overlaps),
    action.kind,
    action.repeat,
    action.source
  ]);
}

/** Maps a join state and optional `joinId` (for pending join request) to a localized resource key. */
export function meetingJoinStatusStringKey(joinState: string, joinId: string = ''): string {
  if (joinState === 'waiting') return 'meetings_join_state_waiting';
  if (joinState === 'joined') return 'meetings_join_state_joined';
  if (joinState === 'cancelled') return 'meetings_join_state_cancelled';
  if (joinState === 'failed') return 'meetings_join_state_failed';
  if (joinState === '' && joinId.trim() !== '') return 'meetings_join_state_requested';
  return '';
}
