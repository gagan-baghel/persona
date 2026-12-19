/**
 * Waiting time and deadline countdown formatting for Needs You / OwnAsk rows (`#19070` / `#19420`),
 * matching `web/src/lib/needs-you-time.ts` and `spec/fixtures/needs-you/cases.json`.
 * Plus interface-locale `CardTime` formatting for event, alarm, and reminder approval cards (`#25724`).
 */
import { interfaceIntlLocale, supportedInterfaceLocale } from './ClientLocale.ts';

export type NeedsYouTimeTone = 'normal' | 'soon' | 'overdue';

export interface NeedsYouTimeModel {
  readonly since?: string;
  readonly asked: boolean;
  readonly deadline?: string;
  readonly holds: boolean;
}

export interface NeedsYouTimePart {
  readonly text: string;
  readonly tone: NeedsYouTimeTone;
}

export interface NeedsYouTimeStrings {
  readonly justNow: string;
  readonly minutesAgo: string;   // "{n} min ago"
  readonly hoursAgo: string;     // "{n} h ago"
  readonly askedPrefix: string;  // "Asked {when}"
  readonly dueAt: string;        // "due {time}"
  readonly leftUnderMin: string; // "<1 min left"
  readonly leftSpan: string;     // "{span} left"
  readonly justOverdue: string;  // "just past due"
  readonly overdueSpan: string;  // "overdue by {span}"
  readonly stillWaiting: string; // "still waiting"
  readonly unitMinutes: string;  // "{n} min"
  readonly unitHours: string;    // "{n} h"
  readonly unitDays: string;     // "{n} d"
}

export const DEFAULT_NEEDS_YOU_TIME_STRINGS: NeedsYouTimeStrings = {
  justNow: 'just now',
  minutesAgo: '{n} min ago',
  hoursAgo: '{n} h ago',
  askedPrefix: 'Asked {when}',
  dueAt: 'due {time}',
  leftUnderMin: '<1 min left',
  leftSpan: '{span} left',
  justOverdue: 'just past due',
  overdueSpan: 'overdue by {span}',
  stillWaiting: 'still waiting',
  unitMinutes: '{n} min',
  unitHours: '{n} h',
  unitDays: '{n} d'
};

const MINUTE_MS = 60_000;
const HOUR_MS = 3_600_000;
const DAY_MS = 24 * HOUR_MS;

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function asStr(raw: Object | undefined): string {
  return typeof raw === 'string' ? raw : '';
}

export function isValidWaitIso(iso: string | undefined): iso is string {
  if (!iso || typeof iso !== 'string') return false;
  const parsed = Date.parse(iso);
  return Number.isFinite(parsed) && parsed > DAY_MS;
}

function trustedTime(model: NeedsYouTimeModel | undefined): NeedsYouTimeModel | undefined {
  if (!model) return undefined;
  const since = isValidWaitIso(model.since) ? model.since : undefined;
  const deadline = isValidWaitIso(model.deadline) ? model.deadline : undefined;
  if (!since && !deadline) return undefined;
  return {
    since,
    asked: model.asked,
    deadline,
    holds: model.holds
  };
}

export function interactionNeedsYouTime(rawInteraction: Object | null | undefined): NeedsYouTimeModel | undefined {
  const outer = asObj(rawInteraction);
  if (!outer) return undefined;
  const inner = asObj(outer['interaction']) ?? outer;
  const dialog = asObj(inner['dialog']) ?? asObj(outer['dialog']);
  const delegate = asObj(inner['delegate']) ?? asObj(outer['delegate']);
  const deadline =
    asStr(inner['deadline']) ||
    asStr(outer['deadline']) ||
    asStr(dialog?.['deadline_at']) ||
    asStr(delegate?.['deadline']) ||
    undefined;
  const since = asStr(inner['created_at']) || asStr(outer['created_at']) || undefined;
  const kind = asStr(inner['kind']) || asStr(outer['kind']);
  const reversible = inner['reversible'] !== undefined ? inner['reversible'] : outer['reversible'];
  const hasExplicitDeadline = Boolean(asStr(inner['deadline']) || asStr(outer['deadline']));
  return trustedTime({
    since,
    asked: kind === 'question',
    deadline,
    holds: hasExplicitDeadline && reversible === false
  });
}

export function sessionNeedsYouTime(rawSession: Object | null | undefined): NeedsYouTimeModel | undefined {
  const s = asObj(rawSession);
  if (!s) return undefined;
  const since = asStr(s['state_since']) || asStr(s['updated_at']) || undefined;
  const deadline = asStr(s['deadline']) || undefined;
  return trustedTime({
    since,
    asked: false,
    deadline,
    holds: s['reversible'] === false && Boolean(deadline)
  });
}

export function todoAskNeedsYouTime(rawTodo: Object | null | undefined): NeedsYouTimeModel | undefined {
  const todo = asObj(rawTodo);
  if (!todo) return undefined;
  const ask = asObj(todo['ask']);
  const supervision = asObj(todo['supervision']);
  const reviews = Array.isArray(supervision?.['reviews']) ? (supervision?.['reviews'] as Object[]) : [];
  const lastReview = reviews.length > 0 ? asObj(reviews[reviews.length - 1]) : null;
  const reviewState = asStr(supervision?.['state']);
  const askAskedAt = asStr(ask?.['asked_at']);
  const askDelivery = asStr(ask?.['delivery']).trim();
  const askChosen = asStr(ask?.['chosen']).trim();
  const askBlocked = askDelivery === 'blocked' && askChosen.length > 0;
  const askDeadline = askBlocked ? undefined : (asStr(ask?.['deadline']) || undefined);
  const askDefault = asStr(ask?.['default']);
  const askOutcome = asStr(ask?.['outcome']);

  if (reviewState === 'user_check') {
    const since = asStr(lastReview?.['at']) || askAskedAt || asStr(supervision?.['pending_since']) || undefined;
    return trustedTime({
      since,
      asked: false,
      deadline: askDeadline,
      holds: askBlocked || askDefault === 'never'
    });
  }
  if (askAskedAt) {
    return trustedTime({
      since: askAskedAt,
      asked: askOutcome === 'decide',
      deadline: askDeadline,
      holds: askBlocked || askDefault === 'never'
    });
  }
  if (reviewState === 'needs_user') {
    const since = asStr(lastReview?.['at']) || asStr(supervision?.['pending_since']) || undefined;
    return trustedTime({
      since,
      asked: true,
      deadline: askDeadline,
      holds: askBlocked
    });
  }
  return undefined;
}

function formatClock24(ts: number): string {
  const d = new Date(ts);
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  return `${hh}:${mm}`;
}

function formatMonthDayClock(ts: number): string {
  const d = new Date(ts);
  const month = d.getMonth() + 1;
  const day = d.getDate();
  return `${month}/${day} ${formatClock24(ts)}`;
}

function formatAgo(ts: number, now: number, strings: NeedsYouTimeStrings): string {
  const diff = Math.max(0, now - ts);
  if (diff < MINUTE_MS) return strings.justNow;
  if (diff < HOUR_MS) {
    const mins = Math.max(1, Math.floor(diff / MINUTE_MS));
    return strings.minutesAgo.replace('{n}', String(mins));
  }
  if (diff < DAY_MS) {
    const hrs = Math.max(1, Math.floor(diff / HOUR_MS));
    return strings.hoursAgo.replace('{n}', String(hrs));
  }
  return formatMonthDayClock(ts);
}

function formatSpan(ms: number, strings: NeedsYouTimeStrings): string {
  const minutes = Math.max(1, Math.round(ms / MINUTE_MS));
  if (minutes < 60) return strings.unitMinutes.replace('{n}', String(minutes));
  const hours = Math.round(ms / HOUR_MS);
  if (hours < 24) return strings.unitHours.replace('{n}', String(hours));
  const days = Math.max(1, Math.round(ms / DAY_MS));
  return strings.unitDays.replace('{n}', String(days));
}

export function formatNeedsYouTimeParts(
  time: NeedsYouTimeModel | undefined,
  now: number = Date.now(),
  strings: NeedsYouTimeStrings = DEFAULT_NEEDS_YOU_TIME_STRINGS
): NeedsYouTimePart[] {
  if (!time) return [];
  const parts: NeedsYouTimePart[] = [];
  if (time.since && isValidWaitIso(time.since)) {
    const ts = Date.parse(time.since);
    const when = formatAgo(ts, now, strings);
    parts.push({
      text: time.asked ? strings.askedPrefix.replace('{when}', when) : when,
      tone: 'normal'
    });
  }
  if (time.deadline && isValidWaitIso(time.deadline)) {
    const deadlineTs = Date.parse(time.deadline);
    const left = deadlineTs - now;
    if (left <= 0) {
      const overdueText = -left < MINUTE_MS
        ? strings.justOverdue
        : strings.overdueSpan.replace('{span}', formatSpan(-left, strings));
      parts.push({ text: overdueText, tone: 'overdue' });
      if (time.holds) {
        parts.push({ text: strings.stillWaiting, tone: 'overdue' });
      }
    } else if (left < HOUR_MS) {
      const soonText = left < MINUTE_MS
        ? strings.leftUnderMin
        : strings.leftSpan.replace('{span}', formatSpan(left, strings));
      parts.push({ text: soonText, tone: 'soon' });
    } else {
      parts.push({
        text: strings.dueAt.replace('{time}', formatClock24(deadlineTs)),
        tone: 'normal'
      });
    }
  }
  return parts;
}

export function formatNeedsYouTimeLine(
  time: NeedsYouTimeModel | undefined,
  now: number = Date.now(),
  strings: NeedsYouTimeStrings = DEFAULT_NEEDS_YOU_TIME_STRINGS
): { readonly text: string; readonly tone: NeedsYouTimeTone } {
  const parts = formatNeedsYouTimeParts(time, now, strings);
  if (parts.length === 0) return { text: '', tone: 'normal' };
  let tone: NeedsYouTimeTone = 'normal';
  for (const p of parts) {
    if (p.tone === 'overdue') { tone = 'overdue'; break; }
    if (p.tone === 'soon') tone = 'soon';
  }
  return {
    text: parts.map((p) => p.text).join(' · '),
    tone
  };
}

/**
 * Pure row grouping & ordering matching `spec/fixtures/needs-you/cases.json`,
 * exposing each row's waiting time (`created_at` / `state_since` / `deadline`).
 */
export interface NeedsYouProjectedRow {
  readonly id: string;
  readonly cards: string[];
  readonly waitTime?: NeedsYouTimeModel;
}

export interface NeedsYouFixtureProjection {
  readonly rows: NeedsYouProjectedRow[];
  readonly badgeRows: NeedsYouProjectedRow[];
  readonly badge: number;
  readonly header: number;
}

export function projectNeedsYouFixture(input: Object): NeedsYouFixtureProjection {
  const obj = asObj(input) ?? {};
  const sessions = Array.isArray(obj['sessions']) ? (obj['sessions'] as Object[]) : [];
  const interactions = Array.isArray(obj['interactions']) ? (obj['interactions'] as Object[]) : [];
  const mutes = asObj(obj['mutes']) ?? {};
  const mutedSessions = new Set(Array.isArray(mutes['sessions']) ? (mutes['sessions'] as Object[]).map(String) : []);
  const mutedSpaces = new Set(Array.isArray(mutes['spaces']) ? (mutes['spaces'] as Object[]).map(String) : []);
  const allowedMutes = new Set(Array.isArray(mutes['allowed']) ? (mutes['allowed'] as Object[]).map(String) : []);
  const quiet = new Set(Array.isArray(obj['quiet']) ? (obj['quiet'] as Object[]).map(String) : []);

  const sessionMap = new Map<string, Record<string, Object>>();
  const hiddenSessions = new Set<string>();
  for (const rawS of sessions) {
    const s = asObj(rawS);
    if (!s) continue;
    const m = asStr(s['machine_id']);
    const sid = asStr(s['session_id']);
    if (!m || !sid) continue;
    const key = `${m}/${sid}`;
    if (s['assistant'] === true || s['hidden_by_directory'] === true) {
      hiddenSessions.add(key);
      continue;
    }
    sessionMap.set(key, s);
  }

  interface CardEntry {
    id: string;
    rowId: string;
    createdAtMs: number;
    time?: NeedsYouTimeModel;
    delegating: boolean;
    sessionKey: string;
  }

  const cardsByRow = new Map<string, CardEntry[]>();
  const rowSessionMap = new Map<string, string>();
  const visibleSessionHasDirectCard = new Set<string>();

  for (const rawIx of interactions) {
    const ix = asObj(rawIx);
    if (!ix) continue;
    const id = asStr(ix['id']);
    const m = asStr(ix['machine_id']);
    const sid = asStr(ix['session_id']);
    const foldedUnder = asStr(ix['folded_under']);
    const effectiveSid = foldedUnder || sid;
    const sessionKey = effectiveSid ? `${m}/${effectiveSid}` : '';
    if (sessionKey && hiddenSessions.has(sessionKey)) continue;
    const rawKey = sid ? `${m}/${sid}` : '';
    if (rawKey && hiddenSessions.has(rawKey)) continue;

    const kind = asStr(ix['kind']);
    const delegating = ix['delegating'] === true;
    // Routed terminal/permission cards held by supervisor are omitted from user rows unless non-delegating
    if (delegating && (kind === 'screen' || kind === 'permission')) continue;

    const rowId = sessionKey ? `agent:${sessionKey}` : `card:${id}`;
    if (sessionKey) rowSessionMap.set(rowId, sessionKey);
    const createdAtStr = asStr(ix['created_at']);
    const createdAtMs = Date.parse(createdAtStr) || 0;
    const entry: CardEntry = {
      id,
      rowId,
      createdAtMs,
      time: interactionNeedsYouTime(ix),
      delegating,
      sessionKey
    };
    const list = cardsByRow.get(rowId) ?? [];
    list.push(entry);
    cardsByRow.set(rowId, list);
    if (sessionKey && !delegating) {
      visibleSessionHasDirectCard.add(sessionKey);
    }
  }

  for (const [key, s] of sessionMap.entries()) {
    if (asStr(s['folded_under'])) continue;
    const state = asStr(s['state']);
    const children = asObj(s['children']);
    const childrenNeedsYou = typeof children?.['needs_you'] === 'number' ? (children['needs_you'] as number) : 0;
    const rowId = `agent:${key}`;
    const hasCards = (cardsByRow.get(rowId)?.length ?? 0) > 0;
    if (state === 'needs_you' || childrenNeedsYou > 0 || hasCards) {
      // If session has no cards and only had supervisor-routed cards skipped above, check if interactions existed for it
      const hadOnlySuppressedRouted = !hasCards && interactions.some((rawIx) => {
        const ix = asObj(rawIx);
        if (!ix) return false;
        const m = asStr(ix['machine_id']);
        const sid = asStr(ix['folded_under']) || asStr(ix['session_id']);
        return `${m}/${sid}` === key && ix['delegating'] === true && (asStr(ix['kind']) === 'screen' || asStr(ix['kind']) === 'permission');
      });
      if (hadOnlySuppressedRouted) continue;
      rowSessionMap.set(rowId, key);
      if (!cardsByRow.has(rowId)) cardsByRow.set(rowId, []);
    }
  }

  const rowsWithSort: Array<{ row: NeedsYouProjectedRow; sortAt: number; sessionKey: string; badgeEligible: boolean }> = [];
  for (const [rowId, entries] of cardsByRow.entries()) {
    entries.sort((a, b) => a.createdAtMs - b.createdAtMs || a.id.localeCompare(b.id));
    const sessionKey = rowSessionMap.get(rowId) ?? '';
    const s = sessionKey ? sessionMap.get(sessionKey) : undefined;
    const waitTime = entries.length > 0 ? entries[0].time : sessionNeedsYouTime(s);
    const sortAt = entries.length > 0
      ? entries[0].createdAtMs
      : (Date.parse(asStr(s?.['state_since']) || asStr(s?.['updated_at'])) || 0);

    let isMuted = false;
    if (sessionKey) {
      if (mutedSessions.has(sessionKey)) {
        isMuted = true;
      } else {
        const spaceName = asStr(s?.['space_name']);
        const machineId = asStr(s?.['machine_id']);
        if (spaceName && mutedSpaces.has(`${machineId}/${spaceName}`) && !allowedMutes.has(sessionKey)) {
          isMuted = true;
        }
      }
    }
    const isQuiet = sessionKey ? quiet.has(sessionKey) : false;
    const onlyHeldDelegation = entries.length > 0 && entries.every((e) => e.delegating);
    const badgeEligible = !isMuted && !isQuiet && !onlyHeldDelegation;

    rowsWithSort.push({
      row: {
        id: rowId,
        cards: entries.map((e) => e.id),
        waitTime
      },
      sortAt,
      sessionKey,
      badgeEligible
    });
  }

  rowsWithSort.sort((a, b) => a.sortAt - b.sortAt || a.row.id.localeCompare(b.row.id));
  const rows = rowsWithSort.map((item) => item.row);
  const badgeRows = rowsWithSort.filter((item) => item.badgeEligible).map((item) => item.row);
  return {
    rows,
    badgeRows,
    badge: badgeRows.length,
    header: badgeRows.length
  };
}

export interface CardTimeOptions {
  readonly allDay?: boolean;
  readonly timeZone?: string;
  readonly offsetSeconds?: number;
  readonly systemLanguage?: string;
  readonly locale?: string;
}

/** Parses fixed offset strings (`Z`, `+08:00`, `-0500`, `GMT+05:30`, `UTC-04:00`) into seconds from UTC. */
export function parseCardTimeZoneOffsetSeconds(zone: string): number | undefined {
  const clean = (zone || '').trim();
  if (!clean) return undefined;
  if (clean === 'Z' || clean.toUpperCase() === 'UTC' || clean.toUpperCase() === 'GMT') return 0;
  const m = /^(?:UTC|GMT)?([+-])(\d{1,2})(?::?(\d{2}))?$/i.exec(clean);
  if (!m) return undefined;
  const sign = m[1] === '-' ? -1 : 1;
  const hours = Number(m[2]);
  const mins = Number(m[3] || '0');
  if (!Number.isFinite(hours) || !Number.isFinite(mins) || hours > 23 || mins > 59) return undefined;
  return sign * (hours * 3600 + mins * 60);
}

/** Extracts trailing ISO offset seconds (`2027-01-15T18:00:00+08:00` -> 28800, `...Z` -> 0). */
export function extractIsoOffsetSeconds(iso: string): number | undefined {
  const clean = (iso || '').trim();
  const m = /(Z|[+-]\d{2}:?\d{2})$/i.exec(clean);
  if (!m) return undefined;
  return parseCardTimeZoneOffsetSeconds(m[1]);
}

function resolveCardTimeTimestamp(dateInput: Date | string | number): number {
  if (dateInput instanceof Date) return dateInput.getTime();
  if (typeof dateInput === 'number') return dateInput;
  if (typeof dateInput === 'string') {
    const clean = dateInput.trim();
    return clean ? Date.parse(clean) : NaN;
  }
  return NaN;
}

function fallbackCardTime(ms: number, allDay: boolean, locale: string, useUtc: boolean): string {
  const d = new Date(ms);
  const year = useUtc ? d.getUTCFullYear() : d.getFullYear();
  const month = (useUtc ? d.getUTCMonth() : d.getMonth()) + 1;
  const day = useUtc ? d.getUTCDate() : d.getDate();
  const hh = String(useUtc ? d.getUTCHours() : d.getHours()).padStart(2, '0');
  const mm = String(useUtc ? d.getUTCMinutes() : d.getMinutes()).padStart(2, '0');
  const datePart = locale === 'zh-Hans'
    ? `${year}年${month}月${day}日`
    : locale === 'ja'
      ? `${year}/${String(month).padStart(2, '0')}/${String(day).padStart(2, '0')}`
      : `${year}-${String(month).padStart(2, '0')}-${String(day).padStart(2, '0')}`;
  return allDay ? datePart : `${datePart} ${hh}:${mm}`;
}

/**
 * Formats calendar event, alarm, and reminder approval card timestamps using the resolved interface locale
 * (`ClientLocale` parity with `#25724`: abbreviated date + optional shortened time in interface language).
 */
export function formatCardTime(dateInput: Date | string | number, options: CardTimeOptions = {}): string {
  const ms = resolveCardTimeTimestamp(dateInput);
  if (!Number.isFinite(ms)) return '';
  const locale = options.locale
    ? supportedInterfaceLocale(options.locale)
    : interfaceIntlLocale(options.systemLanguage || 'en');
  const allDay = options.allDay === true;

  let offsetSeconds = options.offsetSeconds;
  let ianaZone: string | undefined = undefined;
  if (offsetSeconds === undefined && options.timeZone) {
    const parsedOffset = parseCardTimeZoneOffsetSeconds(options.timeZone);
    if (parsedOffset !== undefined) {
      offsetSeconds = parsedOffset;
    } else {
      ianaZone = options.timeZone.trim();
    }
  }

  const effectiveMs = offsetSeconds !== undefined ? ms + offsetSeconds * 1000 : ms;
  const effectiveZone = offsetSeconds !== undefined ? 'UTC' : ianaZone;

  const formatOpts: Intl.DateTimeFormatOptions = allDay
    ? (effectiveZone ? { dateStyle: 'medium', timeZone: effectiveZone } : { dateStyle: 'medium' })
    : (effectiveZone ? { dateStyle: 'medium', timeStyle: 'short', timeZone: effectiveZone } : { dateStyle: 'medium', timeStyle: 'short' });

  try {
    return new Intl.DateTimeFormat(locale, formatOpts).format(new Date(effectiveMs));
  } catch (_) {
    return fallbackCardTime(effectiveMs, allDay, locale, offsetSeconds !== undefined || effectiveZone === 'UTC');
  }
}

/** Formats an interface-locale time-of-day only (`18:00` / `6:00 PM`) for alarm & calendar cards. */
export function formatCardClockTime(dateInput: Date | string | number, options: CardTimeOptions = {}): string {
  const ms = resolveCardTimeTimestamp(dateInput);
  if (!Number.isFinite(ms)) return '';
  const locale = options.locale
    ? supportedInterfaceLocale(options.locale)
    : interfaceIntlLocale(options.systemLanguage || 'en');
  let offsetSeconds = options.offsetSeconds;
  let ianaZone: string | undefined = undefined;
  if (offsetSeconds === undefined && options.timeZone) {
    const parsedOffset = parseCardTimeZoneOffsetSeconds(options.timeZone);
    if (parsedOffset !== undefined) offsetSeconds = parsedOffset;
    else ianaZone = options.timeZone.trim();
  }
  const effectiveMs = offsetSeconds !== undefined ? ms + offsetSeconds * 1000 : ms;
  const effectiveZone = offsetSeconds !== undefined ? 'UTC' : ianaZone;
  const formatOpts: Intl.DateTimeFormatOptions = effectiveZone
    ? { timeStyle: 'short', timeZone: effectiveZone }
    : { timeStyle: 'short' };
  try {
    return new Intl.DateTimeFormat(locale, formatOpts).format(new Date(effectiveMs));
  } catch (_) {
    const d = new Date(effectiveMs);
    const useUtc = offsetSeconds !== undefined || effectiveZone === 'UTC';
    const hh = String(useUtc ? d.getUTCHours() : d.getHours()).padStart(2, '0');
    const mm = String(useUtc ? d.getUTCMinutes() : d.getMinutes()).padStart(2, '0');
    return `${hh}:${mm}`;
  }
}
