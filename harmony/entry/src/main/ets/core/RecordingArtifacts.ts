/**
 * Pure TypeScript parsers, validators, and presentation helpers for Wave 41A:
 * - Shared online-meeting materials (`GET /api/v1/recordings/{id}/artifacts`)
 * - Minutes artifact citations (`artifact` on overview/points/decisions/actions/open)
 *   and end-of-minutes `references` (`MinutesReference`)
 * - `KBRecordingMeta` parser (`meta.device == "lark"` -> Feishu meeting bot, `started_at`, `duration`)
 * - `meeting_live` WS frame filtering for `changed` / `revs.artifacts`
 *
 * Zero ArkUI dependencies so `node --test` suites can import directly.
 */

import { recordingDeviceLabelKey } from './SupervisionFleet';
import { isMeaningfulTime } from './TimeRule.ts';

export type RecordingArtifactKind = 'doc' | 'image' | 'file' | 'link';
export type RecordingArtifactSource = 'magic_share' | 'chat';
export type MinutesFailReason = 'truncated' | 'timeout' | 'refused' | 'unusable' | 'unknown';

export interface RecordingArtifact {
  readonly n: number;
  readonly id: string;
  readonly kind: RecordingArtifactKind;
  readonly source: RecordingArtifactSource;
  readonly at: number;
  readonly sharedAt?: string;
  readonly endedAt?: string;
  readonly sharer?: string;
  readonly shareId?: string;
  readonly title?: string;
  readonly url?: string;
  readonly content?: string;
  readonly caption?: string;
  readonly note?: string;
  readonly unreadableReason?: string;
  readonly hasImage: boolean;
  readonly mime?: string;
  readonly width?: number;
  readonly height?: number;
  readonly cited: boolean;
  readonly addedAt?: string;
}

export interface MinutesReference {
  readonly n: number;
  readonly kind: RecordingArtifactKind;
  readonly title?: string;
  readonly url?: string;
  readonly sharer?: string;
  readonly at: number;
  readonly cited: boolean;
  readonly hasImage: boolean;
  readonly unreadableReason?: string;
}

export interface KBRecordingMeta {
  readonly kind?: string;
  readonly device?: string;
  readonly deviceLabelKey?: string;
  readonly startedAt?: string;
  readonly startedAtMs?: number;
  readonly duration?: number;
  readonly trimmedAt?: string;
  readonly minutesState?: string;
  readonly minutesFailReason?: MinutesFailReason;
  readonly isMeeting: boolean;
  readonly isTrimmed: boolean;
}

export interface MinutesBoldPart {
  readonly text: string;
  readonly bold: boolean;
}

export interface MinutesCitationLine {
  readonly text: string;
  readonly strong: string[];
  readonly at?: number;
  readonly photo?: number;
  readonly artifact?: number;
  readonly who?: string;
  readonly decision: boolean;
}

export interface MinutesTopic {
  readonly title: string;
  readonly icon: string;
  readonly bullets: MinutesCitationLine[];
}

export interface MinutesTopicGroup {
  readonly title: string;
  readonly topics: MinutesTopic[];
}

export interface MinutesOverview {
  readonly headline?: string;
  readonly conclusions: MinutesCitationLine[];
  readonly groups: MinutesTopicGroup[];
}

export interface MinutesStructuredItem {
  readonly text: string;
  readonly at?: number;
  readonly who?: string;
  readonly by?: string;
  readonly dueDate?: string;
  readonly id?: string;
  readonly todoId?: string;
  readonly photo?: number;
  readonly artifact?: number;
}

export interface ParsedMinutesCitations {
  readonly title?: string;
  readonly when?: string;
  readonly where?: string;
  readonly attendees: string[];
  readonly markdown?: string;
  readonly version?: number;
  readonly partial: boolean;
  readonly materialsTruncated: boolean;
  readonly overview?: MinutesOverview;
  readonly points: MinutesStructuredItem[];
  readonly decisions: MinutesStructuredItem[];
  readonly actions: MinutesStructuredItem[];
  readonly open: MinutesStructuredItem[];
  readonly references: MinutesReference[];
}

export interface MeetingLiveArtifactsSignal {
  readonly matched: boolean;
  readonly isHello: boolean;
  readonly hasArtifactsChange: boolean;
  readonly rev?: number;
  readonly shouldRefresh: boolean;
}

function asRecord(value: Object | null | undefined): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function nonBlankString(value: Object | null | undefined): string | undefined {
  if (typeof value !== 'string') return undefined;
  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : undefined;
}

function rawNonBlankString(value: Object | null | undefined): string | undefined {
  if (typeof value !== 'string') return undefined;
  return value.trim().length > 0 ? value : undefined;
}

function positiveWholeInt(value: Object | null | undefined): number | undefined {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 1 || !Number.isInteger(value)) {
    return undefined;
  }
  return value;
}

function nonNegFiniteNumber(value: Object | null | undefined): number | undefined {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) {
    return undefined;
  }
  return value;
}

function nonNegSeconds(value: Object | null | undefined): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0;
  return Math.max(0, value);
}

function normalizeArtifactKind(raw: Object | null | undefined): RecordingArtifactKind {
  const clean = nonBlankString(raw)?.toLowerCase();
  if (clean === 'image' || clean === 'file' || clean === 'link') return clean;
  return 'doc';
}

function normalizeArtifactSource(raw: Object | null | undefined): RecordingArtifactSource {
  const clean = nonBlankString(raw)?.toLowerCase();
  return clean === 'chat' ? 'chat' : 'magic_share';
}

/**
 * Extracts a positive integer artifact number (`>= 1`) from `{ artifact: n }` or a raw number.
 * Returns `undefined` for `0`, negatives, floats, strings, or malformed values.
 */
export function parsePositiveArtifactRef(item: Object | null | undefined): number | undefined {
  if (typeof item === 'number') {
    return positiveWholeInt(item);
  }
  const obj = asRecord(item);
  if (!obj) return undefined;
  return positiveWholeInt(obj['artifact']);
}

function hasControlOrWhitespace(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code <= 0x20 || code === 0x7f) return true;
  }
  return false;
}

function isValidHostAndPort(authority: string): boolean {
  if (!authority || authority.includes('@') || authority.includes('\\')) return false;
  if (authority.startsWith('[')) {
    const closeIdx = authority.indexOf(']');
    if (closeIdx <= 1) return false;
    const inner = authority.slice(1, closeIdx);
    if (!inner.includes(':') || !/^[0-9a-fA-F:.%]+$/.test(inner)) return false;
    const tail = authority.slice(closeIdx + 1);
    if (tail) {
      if (!/^:\d+$/.test(tail)) return false;
      const port = Number(tail.slice(1));
      if (!Number.isInteger(port) || port < 1 || port > 65535) return false;
    }
    return true;
  }
  if (authority.includes('[') || authority.includes(']')) return false;
  const firstColon = authority.indexOf(':');
  let host = authority;
  if (firstColon >= 0) {
    if (authority.indexOf(':', firstColon + 1) >= 0) return false;
    const portStr = authority.slice(firstColon + 1);
    if (!/^\d+$/.test(portStr)) return false;
    const port = Number(portStr);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return false;
    host = authority.slice(0, firstColon);
  }
  if (!host || host.startsWith('.') || host.endsWith('.') || host.includes('..')) return false;
  if (host.includes('%')) return false;
  return /^[A-Za-z0-9.-]+$/.test(host);
}

/**
 * Validates `http:` / `https:` URLs strictly (never `javascript:`, `data:`, `file:`, `persona://`,
 * credentials, control chars, whitespace, backslashes, or malformed hosts).
 */
export function safeArtifactHttpUrl(raw: string | null | undefined): string | undefined {
  if (typeof raw !== 'string') return undefined;
  const trimmed = raw.trim();
  if (!trimmed || hasControlOrWhitespace(trimmed)) return undefined;
  const lower = trimmed.toLowerCase();
  let scheme: string;
  let prefixLength: number;
  if (lower.startsWith('https://')) {
    scheme = 'https://';
    prefixLength = 8;
  } else if (lower.startsWith('http://')) {
    scheme = 'http://';
    prefixLength = 7;
  } else {
    return undefined;
  }
  const afterScheme = trimmed.slice(prefixLength);
  if (!afterScheme) return undefined;
  let authEnd = afterScheme.length;
  for (let i = 0; i < afterScheme.length; i++) {
    const ch = afterScheme[i];
    if (ch === '/' || ch === '?' || ch === '#') {
      authEnd = i;
      break;
    }
  }
  const authority = afterScheme.slice(0, authEnd);
  if (!isValidHostAndPort(authority)) return undefined;
  return scheme + afterScheme;
}

export function recordingArtifactSourceKey(source: string | null | undefined): string {
  const clean = typeof source === 'string' ? source.trim().toLowerCase() : '';
  return clean === 'chat' ? 'recording_artifact_source_chat' : 'recording_artifact_source_magic_share';
}

export function recordingArtifactIconSymbol(kind: string | null | undefined): string {
  const clean = typeof kind === 'string' ? kind.trim().toLowerCase() : '';
  if (clean === 'image') return 'picture';
  if (clean === 'file') return 'paperclip';
  if (clean === 'link') return 'link';
  return 'doc_plaintext';
}

export function recordingArtifactDisplayTitle(
  n: number,
  title?: string | null,
  url?: string | null,
  template: string = 'Material {n}'
): string {
  const cleanTitle = nonBlankString(title);
  if (cleanTitle) return cleanTitle;
  const cleanUrl = safeArtifactHttpUrl(url);
  if (cleanUrl) return cleanUrl;
  const safeN = Number.isFinite(n) && n >= 1 ? Math.trunc(n) : 1;
  return template.replace('{n}', String(safeN));
}

export function artifactAnchorId(n: number): string {
  const safeN = Number.isFinite(n) && n >= 1 ? Math.trunc(n) : 1;
  return 'recording-artifact-' + String(safeN);
}

export function hasArtifactsRevisionChanged(
  prev: number | undefined,
  next: number | undefined
): boolean {
  if (typeof next !== 'number' || !Number.isFinite(next) || next < 0) return false;
  if (typeof prev !== 'number' || !Number.isFinite(prev)) return true;
  return next > prev;
}

function cleanRecordingArtifact(raw: Object | null | undefined): RecordingArtifact | undefined {
  const o = asRecord(raw);
  if (!o) return undefined;
  const n = positiveWholeInt(o['n']);
  const id = nonBlankString(o['id']);
  if (n === undefined || !id) return undefined;

  const sharedAt = nonBlankString(o['shared_at']) ?? nonBlankString(o['sharedAt']);
  const endedAt = nonBlankString(o['ended_at']) ?? nonBlankString(o['endedAt']);
  const sharer = nonBlankString(o['sharer']);
  const shareId = nonBlankString(o['share_id']) ?? nonBlankString(o['shareId']);
  const title = nonBlankString(o['title']);
  const url = nonBlankString(o['url']);
  const content = nonBlankString(o['content']);
  const caption = nonBlankString(o['caption']);
  const note = nonBlankString(o['note']);
  const unreadableReason = nonBlankString(o['unreadable_reason']) ?? nonBlankString(o['unreadableReason']);
  const hasImage = o['has_image'] === true || (o['has_image'] === undefined && o['hasImage'] === true);
  const mime = nonBlankString(o['mime']);
  const width = positiveWholeInt(o['width']);
  const height = positiveWholeInt(o['height']);
  const cited = o['cited'] === true;
  const addedAt = nonBlankString(o['added_at']) ?? nonBlankString(o['addedAt']);

  return {
    n,
    id,
    kind: normalizeArtifactKind(o['kind']),
    source: normalizeArtifactSource(o['source']),
    at: nonNegSeconds(o['at']),
    sharedAt,
    endedAt,
    sharer,
    shareId,
    title,
    url,
    content,
    caption,
    note,
    unreadableReason,
    hasImage,
    mime,
    width,
    height,
    cited,
    addedAt
  };
}

/**
 * Parses `GET /api/v1/recordings/{id}/artifacts` (`{"artifacts": [...]}`) defensively,
 * skipping malformed entries and sorting oldest-first by `n`.
 */
export function parseRecordingArtifacts(raw: Object | null | undefined): RecordingArtifact[] {
  const root = asRecord(raw);
  if (!root) return [];
  const entries = root['artifacts'];
  if (!Array.isArray(entries)) return [];
  const out: RecordingArtifact[] = [];
  for (const item of entries as Object[]) {
    const cleaned = cleanRecordingArtifact(item);
    if (cleaned) out.push(cleaned);
  }
  out.sort((a: RecordingArtifact, b: RecordingArtifact) => a.n - b.n);
  return out;
}

function cleanMinutesReference(raw: Object | null | undefined): MinutesReference | undefined {
  const o = asRecord(raw);
  if (!o) return undefined;
  const n = positiveWholeInt(o['n']);
  if (n === undefined) return undefined;
  const hasImage = o['has_image'] === true || (o['has_image'] === undefined && o['hasImage'] === true);
  return {
    n,
    kind: normalizeArtifactKind(o['kind']),
    title: nonBlankString(o['title']),
    url: nonBlankString(o['url']),
    sharer: nonBlankString(o['sharer']),
    at: nonNegSeconds(o['at']),
    cited: o['cited'] === true,
    hasImage,
    unreadableReason: nonBlankString(o['unreadable_reason']) ?? nonBlankString(o['unreadableReason'])
  };
}

/**
 * Parses `minutes.references` (from either `minutes` object or a direct references array)
 * defensively, dropping malformed items and sorting ascending by `n`.
 */
export function parseMinutesReferences(minutes: Object | null | undefined): MinutesReference[] {
  let entries: Object[] | undefined;
  if (Array.isArray(minutes)) {
    entries = minutes as Object[];
  } else {
    const obj = asRecord(minutes);
    if (!obj || !Array.isArray(obj['references'])) return [];
    entries = obj['references'] as Object[];
  }
  const seen = new Set<number>();
  const out: MinutesReference[] = [];
  for (const item of entries) {
    const cleaned = cleanMinutesReference(item);
    if (cleaned && !seen.has(cleaned.n)) {
      seen.add(cleaned.n);
      out.push(cleaned);
    }
  }
  out.sort((a: MinutesReference, b: MinutesReference) => a.n - b.n);
  return out;
}

export function parseMinutesFailReason(raw: Object | null | undefined): MinutesFailReason | undefined {
  if (typeof raw !== 'string') return undefined;
  const trimmed = raw.trim().toLowerCase();
  if (!trimmed) return undefined;
  if (trimmed === 'truncated' || trimmed === 'timeout' || trimmed === 'refused' || trimmed === 'unusable') {
    return trimmed;
  }
  return 'unknown';
}

export function minutesFailureKey(reason: MinutesFailReason | undefined): string {
  switch (reason) {
    case 'truncated':
      return 'recording_minutes_failed_truncated';
    case 'timeout':
      return 'recording_minutes_failed_timeout';
    case 'refused':
      return 'recording_minutes_failed_refused';
    case 'unusable':
      return 'recording_minutes_failed_unusable';
    default:
      return 'recording_minutes_failed';
  }
}

export function resolveMinutesFailureMessage(
  rawReason: Object | null | undefined,
  hasEarlierMinutes: boolean,
  translate: (key: string) => string
): string {
  const reason = parseMinutesFailReason(rawReason);
  const message = translate(minutesFailureKey(reason));
  if (!hasEarlierMinutes) return message;
  return translate('recording_minutes_earlier_failed').replace('{reason}', message);
}

/**
 * Extracts `KBRecordingMeta` from `detail.meta` (or a `KBDetail` object containing `meta`).
 */
export function parseKBRecordingMeta(metaOrDetail: Object | null | undefined): KBRecordingMeta | undefined {
  const root = asRecord(metaOrDetail);
  if (!root) return undefined;
  const maybeNested = asRecord(root['meta']);
  const meta = maybeNested && (root['kind'] === 'recordings' || root['device'] === undefined) ? maybeNested : root;

  const kind = nonBlankString(meta['kind']);
  const device = nonBlankString(meta['device']);
  const deviceLabelKey = device ? recordingDeviceLabelKey(device) : undefined;
  const rawStartedAt = nonBlankString(meta['started_at']) ?? nonBlankString(meta['startedAt']);
  const parsedStartMs = rawStartedAt ? Date.parse(rawStartedAt) : Number.NaN;
  const validStart = Number.isFinite(parsedStartMs) && isMeaningfulTime(parsedStartMs);
  const startedAt = validStart ? rawStartedAt : undefined;
  const startedAtMs = validStart ? parsedStartMs : undefined;

  const durationSec = nonNegFiniteNumber(meta['duration_sec']);
  const durationFallback = nonNegFiniteNumber(meta['duration']);
  const duration = durationSec !== undefined ? durationSec : durationFallback;

  const trimmedAt = nonBlankString(meta['trimmed_at']) ?? nonBlankString(meta['trimmedAt']);
  const minutesState = nonBlankString(meta['minutes_state']);
  const minutesFailReason = parseMinutesFailReason(meta['minutes_fail_reason']);

  return {
    kind,
    device,
    deviceLabelKey,
    startedAt,
    startedAtMs,
    duration,
    trimmedAt,
    minutesState,
    minutesFailReason,
    isMeeting: kind === 'meeting',
    isTrimmed: !!trimmedAt
  };
}

/**
 * Splits `text` according to `strong` bold spans sequentially without interpreting Markdown.
 */
export function splitMinutesBoldParts(text: string, strong: readonly string[]): MinutesBoldPart[] {
  if (!text) return [{ text: '', bold: false }];
  if (!strong.length) return [{ text, bold: false }];
  const parts: MinutesBoldPart[] = [];
  let cursor = 0;
  for (const entry of strong) {
    if (!entry) continue;
    const idx = text.indexOf(entry, cursor);
    if (idx < 0) continue;
    if (idx > cursor) {
      parts.push({ text: text.slice(cursor, idx), bold: false });
    }
    parts.push({ text: entry, bold: true });
    cursor = idx + entry.length;
  }
  if (cursor < text.length || parts.length === 0) {
    parts.push({ text: text.slice(cursor), bold: false });
  }
  return parts;
}

function cleanOverviewLine(raw: Object | null | undefined, bullet: boolean): MinutesCitationLine | undefined {
  const o = asRecord(raw);
  if (!o) return undefined;
  const text = rawNonBlankString(o['text']);
  if (!text) return undefined;
  const strong: string[] = [];
  if (Array.isArray(o['strong'])) {
    for (const s of o['strong'] as Object[]) {
      if (typeof s === 'string' && s.length > 0) strong.push(s);
    }
  }
  const at = nonNegFiniteNumber(o['at']);
  const photo = positiveWholeInt(o['photo']);
  const artifact = parsePositiveArtifactRef(o);
  const who = bullet ? rawNonBlankString(o['who']) : undefined;
  const decision = bullet && o['decision'] === true;
  return { text, strong, at, photo, artifact, who, decision };
}

export function parseRecordingMinutesOverview(raw: Object | null | undefined): MinutesOverview | undefined {
  const o = asRecord(raw);
  if (!o || !Array.isArray(o['groups'])) return undefined;

  const groups: MinutesTopicGroup[] = [];
  for (const gItem of o['groups'] as Object[]) {
    const g = asRecord(gItem);
    if (!g || !Array.isArray(g['topics'])) continue;
    const gTitle = typeof g['title'] === 'string' ? g['title'] : '';
    const topics: MinutesTopic[] = [];
    for (const tItem of g['topics'] as Object[]) {
      const t = asRecord(tItem);
      if (!t || !Array.isArray(t['bullets'])) continue;
      const tTitle = rawNonBlankString(t['title']);
      if (!tTitle) continue;
      const icon = nonBlankString(t['icon']) ?? 'general';
      const bullets: MinutesCitationLine[] = [];
      for (const bItem of t['bullets'] as Object[]) {
        const cleaned = cleanOverviewLine(bItem, true);
        if (cleaned) bullets.push(cleaned);
      }
      if (bullets.length > 0) {
        topics.push({ title: tTitle, icon, bullets });
      }
    }
    if (topics.length > 0) {
      groups.push({ title: gTitle, topics });
    }
  }

  if (groups.length === 0) return undefined;

  const conclusions: MinutesCitationLine[] = [];
  if (Array.isArray(o['conclusions'])) {
    for (const cItem of o['conclusions'] as Object[]) {
      const cleaned = cleanOverviewLine(cItem, false);
      if (cleaned) conclusions.push(cleaned);
    }
  }

  return {
    headline: rawNonBlankString(o['headline']),
    conclusions,
    groups
  };
}

function cleanStructuredItem(raw: Object | null | undefined, actionMode: boolean): MinutesStructuredItem | undefined {
  const o = asRecord(raw);
  if (!o) return undefined;
  const text = rawNonBlankString(o['text']) ?? rawNonBlankString(o['what']);
  if (!text) return undefined;
  return {
    text,
    at: nonNegFiniteNumber(o['at']),
    who: nonBlankString(o['who']),
    by: nonBlankString(o['by']),
    dueDate: actionMode ? nonBlankString(o['due_date']) ?? nonBlankString(o['dueDate']) : undefined,
    id: actionMode ? nonBlankString(o['id']) : undefined,
    todoId: actionMode ? nonBlankString(o['todo_id']) ?? nonBlankString(o['todoId']) : undefined,
    photo: positiveWholeInt(o['photo']),
    artifact: parsePositiveArtifactRef(o)
  };
}

function cleanStructuredItemList(raw: Object | null | undefined, actionMode: boolean): MinutesStructuredItem[] {
  if (!Array.isArray(raw)) return [];
  const out: MinutesStructuredItem[] = [];
  for (const item of raw as Object[]) {
    const cleaned = cleanStructuredItem(item, actionMode);
    if (cleaned) out.push(cleaned);
  }
  return out;
}

export function parseRecordingMinutesCitations(minutesRaw: Object | null | undefined): ParsedMinutesCitations {
  const m = asRecord(minutesRaw);
  if (!m) {
    return {
      attendees: [],
      partial: false,
      materialsTruncated: false,
      points: [],
      decisions: [],
      actions: [],
      open: [],
      references: []
    };
  }
  const attendees: string[] = [];
  if (Array.isArray(m['attendees'])) {
    for (const a of m['attendees'] as Object[]) {
      const clean = nonBlankString(a);
      if (clean) attendees.push(clean);
    }
  }
  return {
    title: nonBlankString(m['title']),
    when: nonBlankString(m['when']),
    where: nonBlankString(m['where']),
    attendees,
    markdown: rawNonBlankString(m['markdown']),
    version: positiveWholeInt(m['version']),
    partial: m['partial'] === true,
    materialsTruncated: m['materials_truncated'] === true,
    overview: parseRecordingMinutesOverview(m['overview']),
    points: cleanStructuredItemList(m['points'], false),
    decisions: cleanStructuredItemList(m['decisions'], false),
    actions: cleanStructuredItemList(m['actions'], true),
    open: cleanStructuredItemList(m['open'], false),
    references: parseMinutesReferences(m)
  };
}

/**
 * Evaluates a WebSocket frame (`hello` or `meeting_live`) for whether the active recording's
 * `/artifacts` endpoint should be refreshed. Never uses `GET .../live?parts=artifacts`.
 */
export function evaluateMeetingLiveArtifactsEvent(
  eventRaw: Object | string | null | undefined,
  activeRecordingId: string,
  knownRev?: number
): MeetingLiveArtifactsSignal {
  const cleanActive = activeRecordingId.trim().toLowerCase();
  if (!cleanActive) {
    return { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false };
  }
  let obj: Record<string, Object> | undefined;
  if (typeof eventRaw === 'string') {
    if (!eventRaw.trim() || eventRaw.length > 2 * 1024 * 1024) {
      return { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false };
    }
    try {
      const parsed = JSON.parse(eventRaw) as Object;
      obj = asRecord(parsed);
    } catch (_) {
      return { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false };
    }
  } else {
    obj = asRecord(eventRaw);
  }
  if (!obj) {
    return { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false };
  }

  const eventType = nonBlankString(obj['type']);
  if (eventType === 'hello') {
    return { matched: true, isHello: true, hasArtifactsChange: false, shouldRefresh: true };
  }
  if (eventType !== 'meeting_live') {
    return { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false };
  }

  const recId = (nonBlankString(obj['recording_id']) ?? '').toLowerCase();
  if (!recId || recId !== cleanActive) {
    return { matched: false, isHello: false, hasArtifactsChange: false, shouldRefresh: false };
  }

  const changed = Array.isArray(obj['changed']) ? (obj['changed'] as Object[]) : [];
  const changedHasArtifacts = changed.some((part: Object) => part === 'artifacts');
  const revs = asRecord(obj['revs']);
  const rev = revs ? nonNegFiniteNumber(revs['artifacts']) : undefined;
  const revAdvanced = hasArtifactsRevisionChanged(knownRev, rev);

  if (!changedHasArtifacts && !revAdvanced) {
    return { matched: true, isHello: false, hasArtifactsChange: false, rev, shouldRefresh: false };
  }
  if (rev !== undefined && !revAdvanced) {
    return { matched: true, isHello: false, hasArtifactsChange: true, rev, shouldRefresh: false };
  }
  return { matched: true, isHello: false, hasArtifactsChange: true, rev, shouldRefresh: true };
}

/**
 * Returns artifact numbers (`n`) whose cached image should be evicted after a list update.
 */
export function evictMissingArtifactImageKeys(
  prev: readonly RecordingArtifact[],
  next: readonly RecordingArtifact[]
): number[] {
  const kept = new Set<number>();
  for (const item of next) {
    if (item.hasImage) kept.add(item.n);
  }
  const evicted: number[] = [];
  for (const item of prev) {
    if (item.hasImage && !kept.has(item.n)) evicted.push(item.n);
  }
  return evicted;
}

/**
 * Demo-mode sample shared materials for `demo-recording-notes` using `example.com` URLs only.
 */
export function demoSampleArtifactsForRecording(recordingId: string): RecordingArtifact[] {
  if (recordingId.trim() !== 'demo-recording-notes') return [];
  return [
    {
      n: 1,
      id: 'demo-share-checklist',
      kind: 'doc',
      source: 'magic_share',
      at: 35,
      sharer: 'Mina',
      title: 'Release Desk checklist',
      url: 'https://example.com/docs/release-checklist',
      content: '1. Confirm verification gates on HarmonyOS.\n2. Bundle Token Usage and Workspace parity together.',
      hasImage: false,
      cited: true
    },
    {
      n: 2,
      id: 'demo-chat-heatmap-link',
      kind: 'link',
      source: 'chat',
      at: 315,
      sharer: 'Alex',
      title: 'Compact phone heatmap spec',
      url: 'https://example.com/specs/heatmap-compact',
      note: 'Referenced during compact phone layout check.',
      hasImage: false,
      cited: false
    }
  ];
}
