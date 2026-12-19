/**
 * Pure-TS sanitizer & draft merge helpers for SuperHub drag-and-drop (`@kit.ArkData` `unifiedDataChannel`).
 */

export const MAX_DROP_TEXT_CHARS: number = 16000;
export const MAX_DROP_URIS: number = 8;
export const MAX_DROP_URI_CHARS: number = 2048;

export interface RawDropRecord {
  kind: string;
  text?: string;
  uri?: string;
}

export interface SanitizedDropPayload {
  texts: string[];
  uris: string[];
  rejectedCount: number;
}

const ALLOWED_URI_SCHEMES: readonly string[] = ['file://', 'datashare://', 'dataability://'];

export function sanitizeDropText(raw: string | undefined | null, limit: number = MAX_DROP_TEXT_CHARS): string {
  if (typeof raw !== 'string' || !raw) return '';
  const cap = Math.max(0, Math.floor(limit));
  let out = '';
  for (let i = 0; i < raw.length && out.length < cap; i++) {
    const ch = raw.charAt(i);
    const code = raw.charCodeAt(i);
    if (ch === '\r') {
      if (i + 1 < raw.length && raw.charAt(i + 1) === '\n') continue;
      out += '\n';
      continue;
    }
    if (ch === '\n' || ch === '\t' || (code >= 0x20 && code !== 0x7f)) {
      out += ch;
    }
  }
  return out;
}

function hasTraversalSegment(candidate: string): boolean {
  if (/%2e%2e/i.test(candidate)) return true;
  const check = (value: string): boolean => {
    const normalized = value.replace(/\\/g, '/');
    const parts = normalized.split('/');
    for (const part of parts) {
      if (part === '..') return true;
    }
    return false;
  };
  if (check(candidate)) return true;
  try {
    const decoded = decodeURIComponent(candidate);
    if (check(decoded)) return true;
  } catch (_) {
    return true;
  }
  return false;
}

export function isSafeDropUri(rawUri: string | undefined | null): boolean {
  if (typeof rawUri !== 'string') return false;
  const trimmed = rawUri.trim();
  if (!trimmed || trimmed.length > MAX_DROP_URI_CHARS) return false;
  for (let i = 0; i < trimmed.length; i++) {
    const code = trimmed.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f || code === 0x20) return false;
  }
  const lower = trimmed.toLowerCase();
  let schemeMatched = false;
  let schemeLen = 0;
  for (const scheme of ALLOWED_URI_SCHEMES) {
    if (lower.startsWith(scheme)) {
      schemeMatched = true;
      schemeLen = scheme.length;
      break;
    }
  }
  if (!schemeMatched) return false;
  const remainder = trimmed.slice(schemeLen);
  if (!remainder) return false;
  if (hasTraversalSegment(remainder)) return false;
  return true;
}

export function sanitizeDropRecords(records: readonly RawDropRecord[]): SanitizedDropPayload {
  const texts: string[] = [];
  const uris: string[] = [];
  const seenUris: Set<string> = new Set();
  let totalTextLen = 0;
  let rejectedCount = 0;

  for (const record of records) {
    if (!record || typeof record !== 'object') {
      rejectedCount++;
      continue;
    }
    const kind = (record.kind || '').trim().toLowerCase();
    if (record.uri !== undefined || kind === 'uri' || kind === 'image' || kind === 'file') {
      const candidate = (record.uri || '').trim();
      if (!isSafeDropUri(candidate)) {
        rejectedCount++;
        continue;
      }
      if (!seenUris.has(candidate)) {
        if (uris.length < MAX_DROP_URIS) {
          seenUris.add(candidate);
          uris.push(candidate);
        } else {
          rejectedCount++;
        }
      }
      continue;
    }
    if (record.text !== undefined || kind === 'text' || kind === 'plain_text') {
      const remaining = MAX_DROP_TEXT_CHARS - totalTextLen - (texts.length > 0 ? 1 : 0);
      if (remaining <= 0) {
        rejectedCount++;
        continue;
      }
      const cleaned = sanitizeDropText(record.text, remaining);
      if (cleaned.trim().length > 0) {
        texts.push(cleaned);
        totalTextLen += cleaned.length + (texts.length > 1 ? 1 : 0);
      } else {
        rejectedCount++;
      }
      continue;
    }
    rejectedCount++;
  }

  return {
    texts: texts,
    uris: uris,
    rejectedCount: rejectedCount
  };
}

export function mergeDroppedTextIntoDraft(
  currentDraft: string,
  droppedText: string,
  maxLength: number = 100000
): string {
  const cleanDrop = sanitizeDropText(droppedText, MAX_DROP_TEXT_CHARS).trim();
  if (!cleanDrop) return currentDraft;
  if (!currentDraft) {
    return cleanDrop.slice(0, maxLength);
  }
  const needsGap = !/\s$/.test(currentDraft);
  const separator = needsGap ? '\n' : '';
  const combined = currentDraft + separator + cleanDrop;
  return combined.length <= maxLength ? combined : combined.slice(0, maxLength);
}

export const CROSS_PANE_ENVELOPE_PREFIX: string = 'persona-dnd:v1:';
const MAX_CROSS_PANE_TITLE_CHARS: number = 240;
const MAX_CROSS_PANE_PREVIEW_CHARS: number = 600;
const MAX_CROSS_PANE_PATH_CHARS: number = 1024;

export type CrossPaneDropKind = 'inbox_item' | 'todo_item' | 'code_file';

export interface CrossPaneInboxPayload {
  readonly kind: 'inbox_item';
  readonly id: string;
  readonly title: string;
  readonly source?: string;
  readonly preview?: string;
  readonly manager?: string;
}

export interface CrossPaneTodoPayload {
  readonly kind: 'todo_item';
  readonly id: string;
  readonly title: string;
  readonly status?: string;
  readonly dueLabel?: string;
  readonly notes?: string;
  readonly manager?: string;
}

export interface CrossPaneCodeFilePayload {
  readonly kind: 'code_file';
  readonly path: string;
  readonly name: string;
  readonly directory?: boolean;
  readonly cwd?: string;
}

export type CrossPaneDropPayload =
  | CrossPaneInboxPayload
  | CrossPaneTodoPayload
  | CrossPaneCodeFilePayload;

export interface ExtractedCrossPaneDrops {
  readonly structured: CrossPaneDropPayload[];
  readonly remainingRecords: RawDropRecord[];
  readonly rejectedCount: number;
}

function sanitizeInlineField(raw: string | undefined | null, limit: number): string {
  return sanitizeDropText(raw, limit).replace(/[\r\n\t]+/g, ' ').trim();
}

export function isSafeCodeFilePath(rawPath: string | undefined | null): boolean {
  if (typeof rawPath !== 'string') return false;
  const trimmed = rawPath.trim();
  if (!trimmed || trimmed.length > MAX_CROSS_PANE_PATH_CHARS) return false;
  for (let i = 0; i < trimmed.length; i++) {
    const code = trimmed.charCodeAt(i);
    if (code <= 0x1f || code === 0x7f) return false;
  }
  if (hasTraversalSegment(trimmed)) return false;
  return true;
}

/**
 * Serializes a typed cross-pane drag payload into a plain-text envelope carried over
 * `unifiedDataChannel.PlainText` so SuperHub / ArkUI drag-and-drop works across panes.
 */
export function serializeCrossPaneDrop(payload: CrossPaneDropPayload): string {
  if (payload.kind === 'inbox_item') {
    const clean: CrossPaneInboxPayload = {
      kind: 'inbox_item',
      id: sanitizeInlineField(payload.id, 160),
      title: sanitizeInlineField(payload.title, MAX_CROSS_PANE_TITLE_CHARS),
      source: sanitizeInlineField(payload.source, 120) || undefined,
      preview: sanitizeDropText(payload.preview, MAX_CROSS_PANE_PREVIEW_CHARS).trim() || undefined,
      manager: sanitizeInlineField(payload.manager, 120) || undefined
    };
    return CROSS_PANE_ENVELOPE_PREFIX + JSON.stringify(clean);
  }
  if (payload.kind === 'todo_item') {
    const clean: CrossPaneTodoPayload = {
      kind: 'todo_item',
      id: sanitizeInlineField(payload.id, 160),
      title: sanitizeInlineField(payload.title, MAX_CROSS_PANE_TITLE_CHARS),
      status: sanitizeInlineField(payload.status, 64) || undefined,
      dueLabel: sanitizeInlineField(payload.dueLabel, 80) || undefined,
      notes: sanitizeDropText(payload.notes, MAX_CROSS_PANE_PREVIEW_CHARS).trim() || undefined,
      manager: sanitizeInlineField(payload.manager, 120) || undefined
    };
    return CROSS_PANE_ENVELOPE_PREFIX + JSON.stringify(clean);
  }
  const cleanPath = sanitizeInlineField(payload.path, MAX_CROSS_PANE_PATH_CHARS);
  const cleanName = sanitizeInlineField(payload.name, 256) || cleanPath.split('/').pop() || cleanPath;
  const cleanCwd = sanitizeInlineField(payload.cwd, MAX_CROSS_PANE_PATH_CHARS) || undefined;
  const clean: CrossPaneCodeFilePayload = {
    kind: 'code_file',
    path: cleanPath,
    name: cleanName,
    directory: payload.directory === true ? true : undefined,
    cwd: cleanCwd
  };
  return CROSS_PANE_ENVELOPE_PREFIX + JSON.stringify(clean);
}

/**
 * Safely parses a `persona-dnd:v1:` envelope carried in plain-text drop records.
 * Returns `null` for ordinary plain-text drops or malformed/unsafe payloads.
 */
export function parseCrossPaneDrop(rawText: string | undefined | null): CrossPaneDropPayload | null {
  if (typeof rawText !== 'string') return null;
  const trimmed = rawText.trim();
  if (!trimmed.startsWith(CROSS_PANE_ENVELOPE_PREFIX)) return null;
  const jsonPart = trimmed.slice(CROSS_PANE_ENVELOPE_PREFIX.length);
  if (!jsonPart || jsonPart.length > MAX_DROP_TEXT_CHARS) return null;
  try {
    const parsed = JSON.parse(jsonPart) as Record<string, Object>;
    if (!parsed || typeof parsed !== 'object') return null;
    const kind = typeof parsed['kind'] === 'string' ? String(parsed['kind']) : '';
    if (kind === 'inbox_item') {
      const id = sanitizeInlineField(typeof parsed['id'] === 'string' ? String(parsed['id']) : '', 160);
      const title = sanitizeInlineField(typeof parsed['title'] === 'string' ? String(parsed['title']) : '', MAX_CROSS_PANE_TITLE_CHARS);
      if (!id || !title) return null;
      const source = sanitizeInlineField(typeof parsed['source'] === 'string' ? String(parsed['source']) : '', 120);
      const preview = sanitizeDropText(typeof parsed['preview'] === 'string' ? String(parsed['preview']) : '', MAX_CROSS_PANE_PREVIEW_CHARS).trim();
      const manager = sanitizeInlineField(typeof parsed['manager'] === 'string' ? String(parsed['manager']) : '', 120);
      return {
        kind: 'inbox_item',
        id: id,
        title: title,
        source: source || undefined,
        preview: preview || undefined,
        manager: manager || undefined
      };
    }
    if (kind === 'todo_item') {
      const id = sanitizeInlineField(typeof parsed['id'] === 'string' ? String(parsed['id']) : '', 160);
      const title = sanitizeInlineField(typeof parsed['title'] === 'string' ? String(parsed['title']) : '', MAX_CROSS_PANE_TITLE_CHARS);
      if (!id || !title) return null;
      const status = sanitizeInlineField(typeof parsed['status'] === 'string' ? String(parsed['status']) : '', 64);
      const dueLabel = sanitizeInlineField(typeof parsed['dueLabel'] === 'string' ? String(parsed['dueLabel']) : '', 80);
      const notes = sanitizeDropText(typeof parsed['notes'] === 'string' ? String(parsed['notes']) : '', MAX_CROSS_PANE_PREVIEW_CHARS).trim();
      const manager = sanitizeInlineField(typeof parsed['manager'] === 'string' ? String(parsed['manager']) : '', 120);
      return {
        kind: 'todo_item',
        id: id,
        title: title,
        status: status || undefined,
        dueLabel: dueLabel || undefined,
        notes: notes || undefined,
        manager: manager || undefined
      };
    }
    if (kind === 'code_file') {
      const rawPath = typeof parsed['path'] === 'string' ? String(parsed['path']) : '';
      if (!isSafeCodeFilePath(rawPath)) return null;
      const path = sanitizeInlineField(rawPath, MAX_CROSS_PANE_PATH_CHARS);
      const rawName = typeof parsed['name'] === 'string' ? String(parsed['name']) : '';
      const name = sanitizeInlineField(rawName, 256) || path.split('/').pop() || path;
      const rawCwd = typeof parsed['cwd'] === 'string' ? String(parsed['cwd']) : '';
      const cwd = rawCwd && isSafeCodeFilePath(rawCwd) ? sanitizeInlineField(rawCwd, MAX_CROSS_PANE_PATH_CHARS) : '';
      return {
        kind: 'code_file',
        path: path,
        name: name,
        directory: parsed['directory'] === true ? true : undefined,
        cwd: cwd || undefined
      };
    }
    return null;
  } catch (_) {
    return null;
  }
}

/**
 * Formats a clean relative `@path` reference for a dropped workbench file.
 */
export function formatCodeFileMention(path: string, cwd?: string): string {
  const cleanPath = sanitizeInlineField(path, MAX_CROSS_PANE_PATH_CHARS);
  if (!cleanPath) return '';
  let display = cleanPath;
  const cleanCwd = sanitizeInlineField(cwd, MAX_CROSS_PANE_PATH_CHARS).replace(/\/+$/, '');
  if (cleanCwd && display.startsWith(cleanCwd + '/')) {
    display = display.slice(cleanCwd.length + 1);
  }
  return /\s/.test(display) ? '@"' + display + '"' : '@' + display;
}

/**
 * Formats a typed cross-pane drop payload into a structured composer draft snippet.
 */
export function formatCrossPaneComposerSnippet(payload: CrossPaneDropPayload): string {
  if (payload.kind === 'code_file') {
    return formatCodeFileMention(payload.path, payload.cwd);
  }
  if (payload.kind === 'inbox_item') {
    const header = payload.source
      ? '[Inbox · ' + payload.source + '] ' + payload.title
      : '[Inbox] ' + payload.title;
    return payload.preview ? header + '\n> ' + payload.preview : header;
  }
  const meta = [payload.status, payload.dueLabel].filter((part: string | undefined) => !!part).join(' · ');
  const header = meta ? '[To-Do · ' + meta + '] ' + payload.title : '[To-Do] ' + payload.title;
  return payload.notes ? header + '\n> ' + payload.notes : header;
}

/**
 * Returns a concise display label for a visual reference chip in the chat composer.
 */
export function formatCrossPaneDropChipLabel(payload: CrossPaneDropPayload): string {
  if (payload.kind === 'code_file') {
    return formatCodeFileMention(payload.path, payload.cwd);
  }
  return payload.title;
}

/**
 * Separates structured Persona cross-pane payloads from ordinary text/file/image drop records
 * so existing composer drops retain full backward compatibility.
 */
export function extractCrossPanePayloads(records: readonly RawDropRecord[]): ExtractedCrossPaneDrops {
  const structured: CrossPaneDropPayload[] = [];
  const remainingRecords: RawDropRecord[] = [];
  let rejectedCount = 0;
  for (const record of records) {
    if (record && typeof record.text === 'string') {
      const trimmed = record.text.trim();
      if (trimmed.startsWith(CROSS_PANE_ENVELOPE_PREFIX)) {
        const parsed = parseCrossPaneDrop(trimmed);
        if (parsed) {
          structured.push(parsed);
        } else {
          rejectedCount++;
        }
        continue;
      }
    }
    remainingRecords.push(record);
  }
  return {
    structured: structured,
    remainingRecords: remainingRecords,
    rejectedCount: rejectedCount
  };
}
