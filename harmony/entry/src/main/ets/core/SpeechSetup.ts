/**
 * Server-driven Volcengine / Speech Setup contract (`#23457`, `#23927`)
 * matching `schema/wire/speech-setup.schema.json` and `server/internal/extmgr/speech_setup.go`.
 *
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */
import { supportedInterfaceLocale } from './ClientLocale.ts';

export const SPEECH_SETUP_PATH = '/api/v1/extensions/-/speech-setup';
export const SPEECH_SETUP_MEETINGS_PATH = '/api/v1/extensions/-/speech-setup/meetings';
export const SPEECH_SETUP_CALLS_PATH = '/api/v1/extensions/-/speech-setup/calls';
/** Server waits up to 30s for the Volcengine plugin to start plus 5s for readiness. */
export const SPEECH_SETUP_TIMEOUT_MS = 45000;

export interface HarmonySpeechSetupStep {
  readonly title: string;
  readonly description?: string;
  readonly url?: string;
  readonly link_label?: string;
}

export interface HarmonySpeechSetupOffer {
  readonly extension: string;
  readonly name: string;
  readonly title: string;
  readonly summary: string;
  readonly steps: readonly HarmonySpeechSetupStep[];
  readonly action: string;
  readonly asks_key?: boolean;
  readonly key_title?: string;
  readonly note?: string;
}

export interface HarmonySpeechSetupNeed {
  readonly ready: boolean;
  readonly offer?: HarmonySpeechSetupOffer;
}

export interface HarmonySpeechSetupState {
  readonly meetings: HarmonySpeechSetupNeed;
  readonly calls: HarmonySpeechSetupNeed;
}

/** Lightweight transport-free failure error retaining HTTP status and server code. */
export class SpeechSetupFailure extends Error {
  readonly status: number;
  readonly code: string;
  constructor(status: number, code: string) {
    super(code || 'failed');
    this.status = status;
    this.code = code;
  }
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

function parseStep(raw: Object | undefined | null): HarmonySpeechSetupStep | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const title = readText(rec, 'title');
  if (!title) return undefined;
  const description = readText(rec, 'description') || undefined;
  const rawUrl = readText(rec, 'url');
  const url = rawUrl || undefined;
  const linkLabel = readText(rec, 'link_label') || undefined;
  return {
    title,
    ...(description ? { description } : {}),
    ...(url ? { url } : {}),
    ...(linkLabel ? { link_label: linkLabel } : {})
  };
}

export function parseSpeechSetupOffer(raw: Object | undefined | null): HarmonySpeechSetupOffer | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  const extension = readText(rec, 'extension');
  const name = readText(rec, 'name');
  const title = readText(rec, 'title');
  const summary = readText(rec, 'summary');
  const action = readText(rec, 'action');
  if (!extension || !name || !title || !summary || !action) return undefined;

  const steps: HarmonySpeechSetupStep[] = [];
  if (Array.isArray(rec['steps'])) {
    for (const item of rec['steps'] as Object[]) {
      const parsed = parseStep(item);
      if (parsed) steps.push(parsed);
    }
  }

  const asksKey = rec['asks_key'] === true ? true : undefined;
  const keyTitle = readText(rec, 'key_title') || undefined;
  const note = readText(rec, 'note') || undefined;

  return {
    extension,
    name,
    title,
    summary,
    steps,
    action,
    ...(asksKey ? { asks_key: true } : {}),
    ...(keyTitle ? { key_title: keyTitle } : {}),
    ...(note ? { note } : {})
  };
}

export function parseSpeechSetupNeed(raw: Object | undefined | null): HarmonySpeechSetupNeed {
  const rec = asRecord(raw);
  if (!rec) return { ready: false };
  const ready = rec['ready'] === true;
  const offer = parseSpeechSetupOffer(rec['offer']);
  return {
    ready,
    ...(offer ? { offer } : {})
  };
}

export function parseSpeechSetup(raw: Object | undefined | null): HarmonySpeechSetupState | undefined {
  const rec = asRecord(raw);
  if (!rec) return undefined;
  return {
    meetings: parseSpeechSetupNeed(rec['meetings']),
    calls: parseSpeechSetupNeed(rec['calls'])
  };
}

/** Returns the offer while `need` is not ready, or `undefined` when already ready or no offer was provided. */
export function speechSetupNeedOffer(need: HarmonySpeechSetupNeed | undefined): HarmonySpeechSetupOffer | undefined {
  if (!need || need.ready) return undefined;
  return need.offer;
}

/** Only open explicit HTTPS console links provided by the hub. */
export function isSecureSpeechSetupUrl(raw: string | undefined | null): boolean {
  if (typeof raw !== 'string') return false;
  const trimmed = raw.trim();
  if (!trimmed || /[\s\u0000-\u001F\u007F]/.test(trimmed)) return false;
  return /^https:\/\/[A-Za-z0-9.-]+(?:[:/?#][^\s]*)?$/i.test(trimmed);
}

export function speechSetupPostPath(kind: 'meetings' | 'calls'): string {
  return kind === 'calls' ? SPEECH_SETUP_CALLS_PATH : SPEECH_SETUP_MEETINGS_PATH;
}

export function buildSpeechSetupPostBody(key?: string | null): Record<string, Object> {
  const trimmed = typeof key === 'string' ? key.trim() : '';
  const body: Record<string, Object> = {};
  if (trimmed) {
    body['key'] = trimmed;
  }
  return body;
}

export function speechSetupAcceptLanguageHeader(
  modelLanguage: string | undefined,
  systemLanguage: string = 'en'
): Record<string, string> {
  const raw = modelLanguage && modelLanguage !== 'default' ? modelLanguage : systemLanguage;
  const locale = supportedInterfaceLocale(raw || 'en');
  return { 'Accept-Language': locale };
}

export interface SpeechSetupErrorView {
  readonly directMessage: string;
  readonly translationKey: string;
}

function extractSpeechSetupRawErrorText(rawBody: Object | undefined | null): string {
  if (typeof rawBody !== 'string') return '';
  const trimmed = rawBody.trim();
  if (!trimmed.startsWith('{')) return '';
  try {
    const parsed = asRecord(JSON.parse(trimmed) as Object);
    if (!parsed) return '';
    for (const key of ['error', 'user_message', 'message']) {
      const value = parsed[key];
      if (typeof value === 'string' && value.trim()) {
        return value.trim().slice(0, 512);
      }
    }
  } catch (_) {}
  return '';
}

function isOpaqueErrorCodeToken(value: string): boolean {
  return !value || value === 'failed' || value === 'request_failed' || value.startsWith('http_') ||
    /^[a-z0-9_.-]+$/i.test(value);
}

/**
 * Formats an error thrown by `POST .../speech-setup/{meetings,calls}`.
 * Prefers the hub's own `userMessage` / JSON `error` wording when present (matching Web `SpeechSetupOffer.tsx`),
 * and maps only documented setup codes to `wave38c` resources (never reusing colliding keys like `invalid_secret`).
 */
export function resolveSpeechSetupError(
  error: Object | undefined | null
): SpeechSetupErrorView {
  if (!error || typeof error !== 'object') {
    return { directMessage: '', translationKey: 'failed' };
  }
  const rec = error as Record<string, Object>;
  const userMessage = typeof rec['userMessage'] === 'string' ? rec['userMessage'].trim() : '';
  if (userMessage) {
    return { directMessage: userMessage, translationKey: '' };
  }
  const bodyError = extractSpeechSetupRawErrorText(rec['rawBody']);
  if (bodyError) {
    return { directMessage: bodyError, translationKey: '' };
  }
  const fields = asRecord(rec['fields']);
  if (fields) {
    for (const key of ['error', 'user_message']) {
      const fieldMsg = typeof fields[key] === 'string' ? (fields[key] as string).trim() : '';
      if (fieldMsg) {
        return { directMessage: fieldMsg.slice(0, 512), translationKey: '' };
      }
    }
  }
  const code = typeof rec['code'] === 'string' ? rec['code'].trim() : '';
  const msg = typeof rec['message'] === 'string' ? rec['message'].trim() : '';
  if (msg && msg !== code && !isOpaqueErrorCodeToken(msg)) {
    return { directMessage: msg.slice(0, 512), translationKey: '' };
  }
  const status = typeof rec['status'] === 'number' ? rec['status'] : 0;

  if (code === 'needs_key') {
    return { directMessage: '', translationKey: 'speech_setup_paste_key' };
  }
  if (code === 'settings_moved') {
    return { directMessage: '', translationKey: 'speech_setup_settings_moved' };
  }
  if (code === 'old_console' || status === 409) {
    return { directMessage: '', translationKey: 'speech_setup_old_console' };
  }
  if (code === 'starting') {
    return { directMessage: '', translationKey: 'speech_setup_starting' };
  }
  if (code === 'check_rate_limited' || status === 429) {
    return { directMessage: '', translationKey: 'speech_setup_rate_limited' };
  }
  if (code === 'invalid_secret' || code === 'check_failed') {
    return { directMessage: '', translationKey: 'speech_setup_check_failed' };
  }
  if (code === 'not_found' || status === 404) {
    return { directMessage: '', translationKey: 'speech_setup_unavailable' };
  }
  if (status === 403 || code === 'forbidden' || code === 'read_only' || code === 'read_only_device') {
    return { directMessage: '', translationKey: 'speech_setup_read_only' };
  }
  return { directMessage: '', translationKey: 'failed' };
}
