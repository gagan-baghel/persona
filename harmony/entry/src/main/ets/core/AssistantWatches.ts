/**
 * Pure TypeScript decoder, sticky routing helpers, and plain-language formatters
 * for Watching for You (`/api/v1/assistant/watches*`, #21594 / #22696).
 * Zero ArkUI dependencies so host Node test suites can import directly.
 */

import { phoneWhenText } from './PhoneDate.ts';

export type HarmonyWatchStatus = 'active' | 'paused' | 'completed' | string;
export type HarmonyWatchAction = 'notify' | 'wake' | string;
export type HarmonyWatchesFailureKind = 'forbidden' | 'unsupported' | 'unavailable';

export interface HarmonyAssistantWatch {
  readonly id: string;
  readonly title: string;
  readonly source: string;
  readonly source_label: string;
  readonly source_detail: string;
  readonly kinds: string[];
  readonly senders: string[];
  readonly keywords: string[];
  readonly mentions: string[];
  readonly match_summary: string;
  readonly on_match: HarmonyWatchAction;
  readonly on_match_label: string;
  readonly instruction: string;
  readonly one_shot: boolean;
  readonly lifecycle_label: string;
  readonly status: HarmonyWatchStatus;
  readonly status_label: string;
  readonly trigger_count: number;
  readonly last_triggered_at: string;
  readonly created_at: string;
  readonly updated_at: string;
  readonly space: string;
  readonly space_label: string;
}

export interface HarmonyWatchCounts {
  readonly active: number;
  readonly paused: number;
  readonly completed: number;
  readonly total: number;
}

export interface HarmonyWatchesSnapshot {
  readonly watches: HarmonyAssistantWatch[];
  readonly counts: HarmonyWatchCounts;
}

export interface HarmonyWatchesFilter {
  readonly status?: string;
  readonly space?: string;
}

export type HarmonyWatchTranslate = (key: string) => string;

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function cleanText(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function cleanStringList(value: Object | undefined): string[] {
  if (!Array.isArray(value)) return [];
  const out: string[] = [];
  for (const item of value as Object[]) {
    if (typeof item === 'string') {
      const clean = item.trim();
      if (clean) out.push(clean);
    }
  }
  return out;
}

function cleanNonNegativeInt(value: Object | undefined): number {
  if (typeof value !== 'number' || !Number.isFinite(value)) return 0;
  return Math.max(0, Math.floor(value));
}

export function isMeaningfulWatchTimestamp(raw: string): boolean {
  const clean = (raw || '').trim();
  if (!clean) return false;
  const ms = Date.parse(clean);
  return Number.isFinite(ms) && ms > 946684800000;
}

export function assistantWatchesPath(filter?: HarmonyWatchesFilter): string {
  const base = '/api/v1/assistant/watches';
  if (!filter) return base;
  const params: string[] = [];
  if (typeof filter.status === 'string' && filter.status.trim()) {
    params.push('status=' + encodeURIComponent(filter.status.trim()));
  }
  if (filter.space !== undefined) {
    params.push('space=' + encodeURIComponent(filter.space.trim()));
  }
  return params.length > 0 ? base + '?' + params.join('&') : base;
}

export function assistantWatchPausePath(id: string): string {
  return '/api/v1/assistant/watches/' + encodeURIComponent((id || '').trim()) + '/pause';
}

export function assistantWatchResumePath(id: string): string {
  return '/api/v1/assistant/watches/' + encodeURIComponent((id || '').trim()) + '/resume';
}

export function assistantWatchDeletePath(id: string): string {
  return '/api/v1/assistant/watches/' + encodeURIComponent((id || '').trim());
}

export function assistantWatchesManagerHeaders(boundManager: string): Record<string, string> | undefined {
  const clean = (boundManager || '').trim();
  if (!clean) return undefined;
  const headers: Record<string, string> = {};
  headers['X-Persona-Manager'] = clean;
  return headers;
}

export function parseAssistantWatch(raw: Object | undefined | null): HarmonyAssistantWatch | null {
  const rec = asRecord(raw);
  const id = cleanText(rec['id']);
  if (!id) return null;
  const lastRaw = cleanText(rec['last_triggered_at']);
  const statusRaw = cleanText(rec['status']);
  const onMatchRaw = cleanText(rec['on_match']);
  return {
    id,
    title: cleanText(rec['title']),
    source: cleanText(rec['source']),
    source_label: cleanText(rec['source_label']),
    source_detail: cleanText(rec['source_detail']),
    kinds: cleanStringList(rec['kinds']),
    senders: cleanStringList(rec['senders']),
    keywords: cleanStringList(rec['keywords']),
    mentions: cleanStringList(rec['mentions']),
    match_summary: cleanText(rec['match_summary']),
    on_match: onMatchRaw || 'notify',
    on_match_label: cleanText(rec['on_match_label']),
    instruction: cleanText(rec['instruction']),
    one_shot: rec['one_shot'] === true,
    lifecycle_label: cleanText(rec['lifecycle_label']),
    status: statusRaw || 'active',
    status_label: cleanText(rec['status_label']),
    trigger_count: cleanNonNegativeInt(rec['trigger_count']),
    last_triggered_at: isMeaningfulWatchTimestamp(lastRaw) ? lastRaw : '',
    created_at: cleanText(rec['created_at']),
    updated_at: cleanText(rec['updated_at']),
    space: cleanText(rec['space']),
    space_label: cleanText(rec['space_label'])
  };
}

export function computeWatchCounts(
  watches: readonly HarmonyAssistantWatch[],
  serverCounts?: Object | null
): HarmonyWatchCounts {
  const rec = asRecord(serverCounts);
  if (
    typeof rec['total'] === 'number' &&
    Number.isFinite(rec['total']) &&
    typeof rec['active'] === 'number' &&
    Number.isFinite(rec['active'])
  ) {
    const active = cleanNonNegativeInt(rec['active']);
    const paused = cleanNonNegativeInt(rec['paused']);
    const completed = cleanNonNegativeInt(rec['completed']);
    const total = cleanNonNegativeInt(rec['total']);
    return { active, paused, completed, total };
  }
  let active = 0;
  let paused = 0;
  let completed = 0;
  for (const w of watches) {
    if (w.status === 'paused') paused++;
    else if (w.status === 'completed') completed++;
    else active++;
  }
  return { active, paused, completed, total: watches.length };
}

export function parseAssistantWatchesListResponse(raw: Record<string, Object>): HarmonyWatchesSnapshot {
  const rows = Array.isArray(raw['watches']) ? (raw['watches'] as Object[]) : [];
  const watches: HarmonyAssistantWatch[] = [];
  const seen = new Set<string>();
  for (const item of rows) {
    const parsed = parseAssistantWatch(item);
    if (!parsed || seen.has(parsed.id)) continue;
    seen.add(parsed.id);
    watches.push(parsed);
  }
  const counts = computeWatchCounts(watches, raw['counts']);
  return { watches, counts };
}

export function parseAssistantWatchMutationResponse(raw: Record<string, Object>): HarmonyAssistantWatch | null {
  if (!raw || typeof raw !== 'object') return null;
  const watchObj = raw['watch'];
  if (!watchObj || typeof watchObj !== 'object' || Array.isArray(watchObj)) return null;
  return parseAssistantWatch(watchObj);
}

export function withWatchStatus(
  watch: HarmonyAssistantWatch,
  status: HarmonyWatchStatus,
  statusLabel: string = ''
): HarmonyAssistantWatch {
  return {
    id: watch.id,
    title: watch.title,
    source: watch.source,
    source_label: watch.source_label,
    source_detail: watch.source_detail,
    kinds: watch.kinds.slice(),
    senders: watch.senders.slice(),
    keywords: watch.keywords.slice(),
    mentions: watch.mentions.slice(),
    match_summary: watch.match_summary,
    on_match: watch.on_match,
    on_match_label: watch.on_match_label,
    instruction: watch.instruction,
    one_shot: watch.one_shot,
    lifecycle_label: watch.lifecycle_label,
    status,
    status_label: statusLabel,
    trigger_count: watch.trigger_count,
    last_triggered_at: watch.last_triggered_at,
    created_at: watch.created_at,
    updated_at: watch.updated_at,
    space: watch.space,
    space_label: watch.space_label
  };
}

export function reconcileWatchesWithPending(
  incoming: readonly HarmonyAssistantWatch[],
  pendingById: ReadonlyMap<string, HarmonyAssistantWatch>,
  deletedIds: ReadonlySet<string>
): HarmonyAssistantWatch[] {
  const out: HarmonyAssistantWatch[] = [];
  for (const w of incoming) {
    if (deletedIds.has(w.id)) continue;
    const pending = pendingById.get(w.id);
    out.push(pending ?? w);
  }
  return out;
}

export function extractAssistantWatchesEventManager(payload: string | Record<string, Object>): string {
  if (typeof payload === 'string') {
    const trimmed = payload.trim();
    if (!trimmed) return '';
    try {
      const parsed = JSON.parse(trimmed) as Object;
      const rec = asRecord(parsed);
      return cleanText(rec['manager']);
    } catch (_) {
      return '';
    }
  }
  return cleanText(asRecord(payload)['manager']);
}

/**
 * Matches an `assistant_watches` WS event against the screen's bound manager.
 * When `defaultManager` is unknown/omitted, falls back to `(!msgManager || msgManager === boundManager)`.
 * When `defaultManager` is known, an absent `manager` in the event resolves to `defaultManager`.
 */
export function assistantWatchesEventMatchesManager(
  msgManager: string | undefined,
  boundManager: string | undefined,
  defaultManager: string = ''
): boolean {
  const cleanMsg = (msgManager || '').trim();
  const cleanBound = (boundManager || '').trim();
  const cleanDefault = (defaultManager || '').trim();
  if (!cleanDefault) {
    return !cleanMsg || cleanMsg === cleanBound;
  }
  const effectiveMsg = cleanMsg || cleanDefault;
  const effectiveBound = cleanBound || cleanDefault;
  return effectiveMsg === effectiveBound;
}

export function formatWatchSourceLabel(watch: HarmonyAssistantWatch, translate: HarmonyWatchTranslate): string {
  if (watch.source_label) return watch.source_label;
  switch (watch.source) {
    case 'mail':
      return translate('assistant_watches_source_mail');
    case 'lark':
      return translate('assistant_watches_source_lark');
    case 'github':
      return translate('assistant_watches_source_github');
    case 'subscription':
      return translate('assistant_watches_source_subscription');
    default:
      return '';
  }
}

export function formatWatchMatchLine(watch: HarmonyAssistantWatch, translate: HarmonyWatchTranslate): string {
  if (watch.match_summary) return watch.match_summary;
  const parts: string[] = [];
  const source = formatWatchSourceLabel(watch, translate);
  if (source) parts.push(source);
  if (watch.kinds.length > 0) {
    parts.push(translate('assistant_watches_match_kinds').replace('{value}', watch.kinds.join(', ')));
  }
  if (watch.senders.length > 0) {
    parts.push(translate('assistant_watches_match_from').replace('{value}', watch.senders.join(', ')));
  }
  if (watch.keywords.length > 0) {
    parts.push(translate('assistant_watches_match_keywords').replace('{value}', watch.keywords.join(', ')));
  }
  if (watch.mentions.length > 0) {
    const names = watch.mentions.map((m: string) => (m.startsWith('@') ? m : '@' + m)).join(', ');
    parts.push(translate('assistant_watches_match_mentions').replace('{value}', names));
  }
  if (parts.length <= 1) {
    parts.push(translate('assistant_watches_match_any'));
  }
  return parts.join(' · ');
}

export function formatWatchActionLabel(watch: HarmonyAssistantWatch, translate: HarmonyWatchTranslate): string {
  if (watch.on_match_label) return watch.on_match_label;
  return watch.on_match === 'wake'
    ? translate('assistant_watches_action_wake')
    : translate('assistant_watches_action_notify');
}

export function formatWatchLifecycleLabel(watch: HarmonyAssistantWatch, translate: HarmonyWatchTranslate): string {
  if (watch.lifecycle_label) return watch.lifecycle_label;
  return watch.one_shot
    ? translate('assistant_watches_lifecycle_once')
    : translate('assistant_watches_lifecycle_standing');
}

export function formatWatchStatusLabel(watch: HarmonyAssistantWatch, translate: HarmonyWatchTranslate): string {
  if (watch.status_label) return watch.status_label;
  if (watch.status === 'paused') return translate('assistant_watches_status_paused');
  if (watch.status === 'completed') return translate('assistant_watches_status_completed');
  return translate('assistant_watches_status_active');
}

export function formatWatchLastMatchedLine(
  watch: HarmonyAssistantWatch,
  translate: HarmonyWatchTranslate,
  nowMs: number = Date.now(),
  locale: string = 'en'
): string {
  if (!watch.last_triggered_at) {
    return translate('assistant_watches_never_matched');
  }
  const atMs = Date.parse(watch.last_triggered_at);
  if (!Number.isFinite(atMs) || atMs <= 946684800000) {
    return translate('assistant_watches_never_matched');
  }
  const when = phoneWhenText(atMs, nowMs, locale);
  if (!when) {
    return translate('assistant_watches_never_matched');
  }
  const matched = translate('assistant_watches_last_matched').replace('{when}', when);
  if (watch.trigger_count > 1) {
    return matched + ' · ' + translate('assistant_watches_match_count').replace('{count}', String(watch.trigger_count));
  }
  return matched;
}

export function formatWatchCountsLabel(
  counts: HarmonyWatchCounts | undefined,
  translate: HarmonyWatchTranslate
): string {
  if (!counts) return '';
  const parts: string[] = [];
  if (counts.active > 0) {
    parts.push(translate('assistant_watches_active_count').replace('{count}', String(counts.active)));
  }
  if (counts.paused > 0) {
    parts.push(translate('assistant_watches_paused_count').replace('{count}', String(counts.paused)));
  }
  return parts.join(' · ');
}

export function watchSwitchActionText(watch: HarmonyAssistantWatch, translate: HarmonyWatchTranslate): string {
  if (watch.status === 'active') return translate('assistant_watches_pause');
  if (watch.status === 'completed') return translate('assistant_watches_watch_again');
  return translate('assistant_watches_resume');
}
