/**
 * Extension Automatic Runs (`schedules`) and Client Platform Support (`clients`)
 * (`#13402`, `#23239`, `#23656`) matching `schema/wire/extension-schedules.schema.json`,
 * `web/src/views/settings/IntegrationDetail.tsx`, and `apple/Persona/Views/Settings/ExtensionClientSupport.swift`.
 *
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */
import { supportedInterfaceLocale } from './ClientLocale.ts';

export interface ExtensionScheduleLastRun {
  readonly status?: string;
  readonly status_text?: string;
  readonly ran_at?: string;
}

export interface HarmonyExtensionScheduleItem {
  readonly id: string;
  readonly title: string;
  readonly rule_text: string;
  readonly state: string;
  readonly next_run?: string;
  readonly next_text?: string;
  readonly last_run?: ExtensionScheduleLastRun;
}

export const EXTENSION_PLATFORMS: readonly string[] = ['ios', 'mac', 'android', 'web'];
export const DEFAULT_HARMONY_EXTENSION_PLATFORM = 'harmony';

export interface ExtensionClientSupportPresentation {
  readonly platforms: readonly string[];
  readonly isSupported: boolean;
  readonly badgeText: string;
  readonly unsupportedNotice: string;
  readonly hasContent: boolean;
}

function asRecord(value: Object | undefined | null): Record<string, Object> | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  return value as Record<string, Object>;
}

function readText(obj: Record<string, Object> | undefined, key: string): string {
  if (!obj) return '';
  const val = obj[key];
  return typeof val === 'string' ? val.trim() : '';
}

export function parseExtensionSchedules(detail: Record<string, Object> | undefined | null): HarmonyExtensionScheduleItem[] {
  const root = asRecord(detail);
  if (!root || !Array.isArray(root['schedules'])) return [];
  const out: HarmonyExtensionScheduleItem[] = [];
  for (const item of root['schedules'] as Object[]) {
    const rec = asRecord(item);
    if (!rec) continue;
    const id = readText(rec, 'id');
    const title = readText(rec, 'title');
    if (!id && !title) continue;
    const ruleText = readText(rec, 'rule_text');
    const rawState = readText(rec, 'state');
    const state = rawState === 'off' || rawState === 'held' ? rawState : 'on';
    const nextRun = readText(rec, 'next_run') || undefined;
    const nextText = readText(rec, 'next_text') || undefined;
    const lastRec = asRecord(rec['last_run']);
    const lastStatus = readText(lastRec, 'status') || undefined;
    const lastStatusText = readText(lastRec, 'status_text') || undefined;
    const lastRanAt = readText(lastRec, 'ran_at') || undefined;
    const lastRun: ExtensionScheduleLastRun | undefined = (lastStatus || lastStatusText || lastRanAt)
      ? {
          ...(lastStatus ? { status: lastStatus } : {}),
          ...(lastStatusText ? { status_text: lastStatusText } : {}),
          ...(lastRanAt ? { ran_at: lastRanAt } : {})
        }
      : undefined;
    out.push({
      id: id || title,
      title: title || id,
      rule_text: ruleText,
      state,
      ...(nextRun ? { next_run: nextRun } : {}),
      ...(nextText ? { next_text: nextText } : {}),
      ...(lastRun ? { last_run: lastRun } : {})
    });
  }
  return out;
}

/**
 * Formats GMT offset minutes East of UTC identically to `scheduleGmtLabel` / `deviceGmtLabel`:
 * `0 -> "GMT+0"`, `480 -> "GMT+8"`, `330 -> "GMT+5:30"`, `-240 -> "GMT-4"`.
 */
export function formatScheduleGmtLabel(offsetMinutesEast: number): string {
  if (!Number.isFinite(offsetMinutesEast) || offsetMinutesEast === 0) return 'GMT+0';
  const sign = offsetMinutesEast > 0 ? '+' : '-';
  const absMinutes = Math.abs(Math.round(offsetMinutesEast));
  const hours = Math.floor(absMinutes / 60);
  const mins = absMinutes % 60;
  return mins === 0
    ? 'GMT' + sign + String(hours)
    : 'GMT' + sign + String(hours) + ':' + String(mins).padStart(2, '0');
}

function deviceGmtLabel(at: Date): string {
  return formatScheduleGmtLabel(-at.getTimezoneOffset());
}

function formatDeviceLocalShortDateTime(at: Date, localeTag: string): string {
  try {
    return new Intl.DateTimeFormat(localeTag || 'en', {
      month: 'short',
      day: 'numeric',
      hour: '2-digit',
      minute: '2-digit'
    }).format(at);
  } catch (_) {
    const m = String(at.getMonth() + 1).padStart(2, '0');
    const d = String(at.getDate()).padStart(2, '0');
    const hh = String(at.getHours()).padStart(2, '0');
    const mm = String(at.getMinutes()).padStart(2, '0');
    return `${m}-${d} ${hh}:${mm}`;
  }
}

/**
 * Resolves the next-run text segment for an automatic run:
 * - Always displays `schedule.next_text` verbatim in owner's timezone when provided by the hub.
 * - Never derives or guesses the owner's timezone on the client; only falls back to formatting
 *   `next_run` in the device timezone with an explicit GMT offset label for pre-`next_text` hubs.
 */
export function formatExtensionScheduleNextSegment(
  schedule: HarmonyExtensionScheduleItem,
  trFn: (key: string) => string,
  localeTag: string = 'en'
): string {
  const serverText = (schedule.next_text || '').trim();
  if (serverText) return serverText;
  const rawNextRun = (schedule.next_run || '').trim();
  if (!rawNextRun) return '';
  const at = new Date(rawNextRun);
  if (Number.isNaN(at.getTime())) return '';
  const formatted = formatDeviceLocalShortDateTime(at, localeTag);
  const timedLabel = formatted + ' ' + deviceGmtLabel(at);
  return trFn('extension_schedule_next').replace('{time}', timedLabel);
}

/** Formats the secondary summary line for one automatic run row in `extensionDetailPage`. */
export function formatExtensionScheduleHint(
  schedule: HarmonyExtensionScheduleItem,
  trFn: (key: string) => string,
  localeTag: string = 'en'
): string {
  const parts: string[] = [];
  if (schedule.rule_text) parts.push(schedule.rule_text);
  if (schedule.state === 'off') parts.push(trFn('extension_schedule_off'));
  else if (schedule.state === 'held') parts.push(trFn('extension_schedule_held'));
  const next = formatExtensionScheduleNextSegment(schedule, trFn, localeTag);
  if (next) parts.push(next);
  const lastStatus = (schedule.last_run?.status_text || '').trim();
  if (lastStatus) {
    parts.push(trFn('extension_schedule_last').replace('{status}', lastStatus));
  }
  return parts.join(' · ');
}

/** Normalizes raw `clients` strings to lowercase unique non-empty values. */
export function normalizeExtensionClients(clients: readonly string[] | undefined | null): string[] {
  if (!clients || !Array.isArray(clients)) return [];
  const out: string[] = [];
  const seen = new Set<string>();
  for (const raw of clients) {
    if (typeof raw !== 'string') continue;
    const clean = raw.trim().toLowerCase();
    if (!clean || seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
  }
  return out;
}

/** Extracts `clients` string array from a raw extension manifest, catalog row, preview, or detail record. */
export function readExtensionClientsField(record: Object | undefined | null): string[] {
  const rec = asRecord(record);
  if (!rec) return [];
  const direct = rec['clients'];
  if (Array.isArray(direct)) {
    const out: string[] = [];
    for (const item of direct as Object[]) {
      if (typeof item === 'string') out.push(item);
    }
    return out;
  }
  const manifest = asRecord(rec['manifest']);
  if (manifest && Array.isArray(manifest['clients'])) {
    const out: string[] = [];
    for (const item of manifest['clients'] as Object[]) {
      if (typeof item === 'string') out.push(item);
    }
    return out;
  }
  return [];
}

/** Returns known platform IDs in canonical order (`ios`, `mac`, `android`, `web`, plus `harmony` if declared). */
export function canonicalExtensionPlatforms(clients: readonly string[] | undefined | null): string[] {
  const declared = new Set<string>(normalizeExtensionClients(clients));
  if (declared.size === 0) return [];
  const order = EXTENSION_PLATFORMS.concat(['harmony']);
  return order.filter((p: string) => declared.has(p));
}

export function extensionPlatformLabelKey(platform: string): string {
  switch (platform) {
    case 'ios': return 'extension_client_ios';
    case 'mac': return 'extension_client_mac';
    case 'android': return 'extension_client_android';
    case 'web': return 'extension_client_web';
    case 'harmony': return 'extension_client_harmony';
    default: return '';
  }
}

function formatPlatformNamesList(names: readonly string[], localeTag: string): string {
  if (names.length === 0) return '';
  if (names.length === 1) return names[0];
  const locale = supportedInterfaceLocale(localeTag || 'en');
  if (locale === 'zh-Hans') return names.join('、');
  if (locale === 'ja') return names.join('・');
  return names.join(', ');
}

/**
 * Computes client platform badge text and unsupported-device notice matching
 * `ExtensionClientSupport.swift` and `ExtensionClientSupport.tsx`.
 * Undeclared or empty `clients` supports all devices and returns empty presentation.
 */
export function presentExtensionClientSupport(
  clients: readonly string[] | undefined | null,
  trFn: (key: string) => string,
  currentPlatform: string = DEFAULT_HARMONY_EXTENSION_PLATFORM,
  localeTag: string = 'en'
): ExtensionClientSupportPresentation {
  const declared = normalizeExtensionClients(clients);
  if (declared.length === 0) {
    return {
      platforms: [],
      isSupported: true,
      badgeText: '',
      unsupportedNotice: '',
      hasContent: false
    };
  }

  const canonical = canonicalExtensionPlatforms(declared);
  const names: string[] = [];
  for (const platform of canonical) {
    const key = extensionPlatformLabelKey(platform);
    if (key) names.push(trFn(key));
  }

  const normalizedCurrent = (currentPlatform || '').trim().toLowerCase();
  const isSupported = declared.includes(normalizedCurrent);

  let badgeText = '';
  if (names.length === 1 && declared.length === 1) {
    badgeText = trFn('extension_client_only').replace('{platform}', names[0]);
  } else if (names.length > 0) {
    badgeText = formatPlatformNamesList(names, localeTag);
  }

  const unsupportedNotice = isSupported ? '' : trFn('extension_client_unavailable');
  return {
    platforms: canonical,
    isSupported,
    badgeText,
    unsupportedNotice,
    hasContent: !!badgeText || !!unsupportedNotice
  };
}

const UNSUPPORTED_CLIENT_CODE_REGEX: RegExp = /(^|[^a-z0-9_])unsupported_client([^a-z0-9_]|$)/;
const UNSUPPORTED_CLIENT_MSG_REGEX: RegExp = /(^|[^a-z])unsupported client([^a-z]|$)/;

/** Classifies Hub HTTP 404 `unsupported_client` page-open responses for dedicated guidance. */
export function isUnsupportedExtensionClientError(status: number, codeOrMessage: string): boolean {
  if (status !== 404) return false;
  const lower = (codeOrMessage || '').trim().toLowerCase();
  if (!lower) return false;
  return lower === 'unsupported_client' ||
    UNSUPPORTED_CLIENT_CODE_REGEX.test(lower) ||
    UNSUPPORTED_CLIENT_MSG_REGEX.test(lower);
}
