/**
 * Pure TypeScript Starred Messages helpers aligned with `apple/Shared/StarredMessages.swift`,
 * `apple/Persona/Views/Assistant/StarredMessagesPage.swift`, and `server/internal/assistant/saved/starred.go`.
 * Zero ArkUI dependencies so host Node test suites can import directly.
 */

export const STARRED_MESSAGES_FEATURE = 'starred_messages';
export const STARRED_TEXT_MAX_SCALARS = 4000;

export type StarredConversationKind = 'assistant' | 'agent';

export interface StarredSource {
  readonly machine_id: string;
  readonly session_id: string;
  readonly item_id: string;
  readonly conversation: StarredConversationKind;
  readonly source_fingerprint?: string;
  readonly seq?: number;
}

export interface StarredReference extends StarredSource {
  readonly id: string;
}

export interface StarredSnapshot extends StarredSource {
  readonly id: string;
  readonly role: string;
  readonly title: string;
  readonly speaker: string;
  readonly source_manager?: string;
  readonly written_at?: string;
  readonly starred_at?: string;
  readonly text: string;
  readonly omitted_chars?: number;
}

export interface StarredIndexResult {
  readonly refs: StarredReference[];
  readonly canWrite: boolean;
}

export interface StarredListResult {
  readonly stars: StarredSnapshot[];
  readonly canWrite: boolean;
}

const POSITIONAL_ITEM_PATTERN = /^line\d+#\d+$/;
const FINGERPRINT_HEX_PATTERN = /^[0-9a-fA-F]{32}$/;

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function cleanString(value: Object | undefined): string {
  return typeof value === 'string' ? value.trim() : '';
}

function rawString(value: Object | undefined): string {
  return typeof value === 'string' ? value : '';
}

function normalizeConversationKind(value: string): StarredConversationKind | undefined {
  if (value === 'assistant' || value === 'agent') return value;
  return undefined;
}

/**
 * Positional IDs (`line<n>#<part>`) can be reused by a rewritten transcript and require a 32-hex fingerprint.
 */
export function isPositionalItemId(itemId: string): boolean {
  return POSITIONAL_ITEM_PATTERN.test(itemId);
}

export function isVerifiedStarSource(source: StarredSource): boolean {
  if (!source.machine_id || !source.session_id || !source.item_id) return false;
  if (!isPositionalItemId(source.item_id)) return true;
  const fp = (source.source_fingerprint || '').trim();
  return FINGERPRINT_HEX_PATTERN.test(fp);
}

export function starSourceKey(source: StarredSource): string {
  const fp = isPositionalItemId(source.item_id) ? (source.source_fingerprint || '').trim().toLowerCase() : '';
  return JSON.stringify([source.machine_id, source.session_id, source.item_id, source.conversation, fp]);
}

export function parseStarredReference(raw: Object | undefined | null): StarredReference | undefined {
  const rec = asRecord(raw);
  const id = cleanString(rec['id']);
  const machine = cleanString(rec['machine_id']);
  const session = cleanString(rec['session_id']);
  const item = cleanString(rec['item_id']);
  const conversation = normalizeConversationKind(cleanString(rec['conversation']));
  if (!id || !machine || !session || !item || !conversation) return undefined;
  const fpRaw = cleanString(rec['source_fingerprint']).toLowerCase();
  const seqRaw = rec['seq'];
  const seq = typeof seqRaw === 'number' && Number.isSafeInteger(seqRaw) && seqRaw > 0 ? seqRaw : undefined;
  const ref: StarredReference = {
    id: id,
    machine_id: machine,
    session_id: session,
    item_id: item,
    conversation: conversation,
    source_fingerprint: fpRaw || undefined,
    seq: seq
  };
  return ref;
}

export function parseStarredSnapshot(raw: Object | undefined | null): StarredSnapshot | undefined {
  const rec = asRecord(raw);
  const id = cleanString(rec['id']);
  const machine = cleanString(rec['machine_id']);
  const session = cleanString(rec['session_id']);
  const item = cleanString(rec['item_id']);
  const conversation = normalizeConversationKind(cleanString(rec['conversation']));
  const text = rawString(rec['text']);
  if (!machine || !session || !item || !conversation || !text.trim()) return undefined;
  const roleRaw = cleanString(rec['role']);
  const role = roleRaw === 'user' || roleRaw === 'assistant' ? roleRaw : 'assistant';
  const fpRaw = cleanString(rec['source_fingerprint']).toLowerCase();
  const sourceManager = cleanString(rec['source_manager']);
  const writtenAt = cleanString(rec['written_at']);
  const starredAt = cleanString(rec['starred_at']);
  const omittedRaw = rec['omitted_chars'];
  const omitted = typeof omittedRaw === 'number' && Number.isFinite(omittedRaw) && omittedRaw > 0
    ? Math.floor(omittedRaw)
    : undefined;
  const seqRaw = rec['seq'];
  const seq = typeof seqRaw === 'number' && Number.isSafeInteger(seqRaw) && seqRaw > 0 ? seqRaw : undefined;

  return {
    id: id,
    machine_id: machine,
    session_id: session,
    item_id: item,
    conversation: conversation,
    source_fingerprint: fpRaw || undefined,
    seq: seq,
    role: role,
    title: rawString(rec['title']).trim(),
    speaker: rawString(rec['speaker']).trim(),
    source_manager: sourceManager || undefined,
    written_at: writtenAt || undefined,
    starred_at: starredAt || undefined,
    text: text,
    omitted_chars: omitted
  };
}

export function parseStarredIndexResponse(raw: Record<string, Object> | undefined | null): StarredIndexResult {
  const rec = asRecord(raw);
  const canWrite = rec['can_write'] === true;
  const rawRefs = Array.isArray(rec['refs']) ? (rec['refs'] as Object[]) : [];
  const refs: StarredReference[] = [];
  for (const entry of rawRefs) {
    const parsed = parseStarredReference(entry);
    if (parsed) refs.push(parsed);
  }
  return { refs: refs, canWrite: canWrite };
}

export function parseStarredListResponse(raw: Record<string, Object> | undefined | null): StarredListResult {
  const rec = asRecord(raw);
  const canWrite = rec['can_write'] === true;
  const rawStars = Array.isArray(rec['stars']) ? (rec['stars'] as Object[]) : [];
  const stars: StarredSnapshot[] = [];
  for (const entry of rawStars) {
    const parsed = parseStarredSnapshot(entry);
    if (parsed && parsed.id) stars.push(parsed);
  }
  return { stars: stars, canWrite: canWrite };
}

export function buildStarredIndexMap(refs: readonly StarredReference[]): Map<string, string> {
  const map = new Map<string, string>();
  for (const ref of refs) {
    if (!isVerifiedStarSource(ref)) continue;
    map.set(starSourceKey(ref), ref.id);
  }
  return map;
}

export function isMessageStarred(indexMap: ReadonlyMap<string, string>, source: StarredSource): boolean {
  if (!isVerifiedStarSource(source)) return false;
  return indexMap.has(starSourceKey(source));
}

export function starredRefId(indexMap: ReadonlyMap<string, string>, source: StarredSource): string | undefined {
  if (!isVerifiedStarSource(source)) return undefined;
  return indexMap.get(starSourceKey(source));
}

/**
 * Bounds a snapshot payload before `POST /api/v1/assistant/starred`, matching iOS `StarredSnapshot.bounded()`.
 */
export function boundStarredInput(input: StarredSnapshot): Record<string, Object> {
  const trimmed = input.text.trim();
  const scalars = Array.from(trimmed);
  const kept = scalars.length > STARRED_TEXT_MAX_SCALARS
    ? scalars.slice(0, STARRED_TEXT_MAX_SCALARS).join('')
    : trimmed;
  const extraOmitted = Math.max(0, scalars.length - STARRED_TEXT_MAX_SCALARS);
  const omitted = (input.omitted_chars || 0) + extraOmitted;

  const payload: Record<string, Object> = {
    machine_id: input.machine_id,
    session_id: input.session_id,
    item_id: input.item_id,
    conversation: input.conversation,
    role: input.role,
    title: input.title,
    speaker: input.speaker,
    text: kept
  };
  if (input.source_fingerprint) payload['source_fingerprint'] = input.source_fingerprint.toLowerCase();
  if (input.source_manager) payload['source_manager'] = input.source_manager;
  if (input.written_at) payload['written_at'] = input.written_at;
  if (omitted > 0) payload['omitted_chars'] = omitted;
  if (typeof input.seq === 'number' && Number.isSafeInteger(input.seq) && input.seq > 0) payload['seq'] = input.seq;
  return payload;
}

export function starSpeakerLabel(
  star: StarredSnapshot,
  defaultUserLabel: string = 'Me',
  defaultAssistantLabel: string = 'Assistant'
): string {
  if (star.speaker) return star.speaker;
  return star.role === 'user' ? defaultUserLabel : defaultAssistantLabel;
}

/**
 * Multi-term case-insensitive search across `text`, `title`, and displayed `speaker`,
 * matching `StarredMessagesPage.swift`.
 */
export function filterStarredSnapshots(
  stars: readonly StarredSnapshot[],
  query: string,
  defaultUserLabel: string = 'Me',
  defaultAssistantLabel: string = 'Assistant'
): StarredSnapshot[] {
  const clean = (query || '').trim().toLowerCase();
  if (!clean) return stars.slice();
  const terms = clean.split(/\s+/).filter((t: string) => !!t);
  if (!terms.length) return stars.slice();

  return stars.filter((star: StarredSnapshot) => {
    const fields = [
      star.text.toLowerCase(),
      star.title.toLowerCase(),
      starSpeakerLabel(star, defaultUserLabel, defaultAssistantLabel).toLowerCase()
    ];
    return terms.every((term: string) => fields.some((field: string) => field.includes(term)));
  });
}

export interface StarredPreviewClip {
  readonly preview: string;
  readonly truncated: boolean;
}

function isMarkdownTableLine(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed) return false;
  return trimmed.startsWith('|') && trimmed.indexOf('|', 1) >= 0;
}

function isMarkdownTableSeparator(line: string): boolean {
  const trimmed = line.trim();
  if (!trimmed || !trimmed.includes('-')) return false;
  const body = trimmed.replace(/^\|/, '').replace(/\|$/, '');
  const cells = body.split('|').map((c: string) => c.trim());
  return cells.length >= 1 && cells.every((c: string) => /^:?-{1,}:?$/.test(c));
}

function findTableBlockAt(lines: readonly string[], index: number): { start: number; end: number } | undefined {
  if (index < 0 || index >= lines.length || !isMarkdownTableLine(lines[index])) {
    return undefined;
  }
  let start = index;
  while (start > 0 && isMarkdownTableLine(lines[start - 1])) {
    start--;
  }
  let end = index;
  while (end + 1 < lines.length && isMarkdownTableLine(lines[end + 1])) {
    end++;
  }
  if (end - start < 1 || !isMarkdownTableSeparator(lines[start + 1])) {
    return undefined;
  }
  return { start, end };
}

function unclosedFenceMarker(lines: readonly string[]): string {
  let openChar = '';
  let openLen = 0;
  for (const line of lines) {
    const match = /^\s*(`{3,}|~{3,})(.*)$/.exec(line);
    if (!match) continue;
    const marker = match[1];
    const ch = marker[0];
    const rest = (match[2] || '').trim();
    if (!openChar) {
      if (ch === '`' && rest.includes('`')) continue;
      openChar = ch;
      openLen = marker.length;
    } else if (ch === openChar && marker.length >= openLen && !rest) {
      openChar = '';
      openLen = 0;
    }
  }
  return openChar ? openChar.repeat(openLen) : '';
}

/**
 * Block-aware Markdown preview clipper for StarredMessagesSheet.
 * Avoids splitting mid-Markdown-table (finishing short 1-3 row tails within budget or
 * stopping cleanly before incomplete tables) and closes any unclosed triple-backtick fence.
 */
export function clipMarkdownPreview(
  text: string,
  maxLines: number = 6,
  maxChars: number = 420
): StarredPreviewClip {
  if (!text) {
    return { preview: '', truncated: false };
  }
  const normalized = text.replace(/\r\n?/g, '\n');
  const lines = normalized.split('\n');
  if (lines.length <= maxLines && normalized.length <= maxChars) {
    return { preview: text, truncated: false };
  }

  let cutLine = 0;
  let keptChars = 0;
  while (cutLine < lines.length && cutLine < maxLines) {
    const nextChars = keptChars + (cutLine > 0 ? 1 : 0) + lines[cutLine].length;
    if (nextChars > maxChars) {
      break;
    }
    keptChars = nextChars;
    cutLine++;
  }

  if (cutLine === 0) {
    const first = lines[0].slice(0, maxChars);
    const fence = unclosedFenceMarker([first]);
    return {
      preview: fence ? first + '\n' + fence + '\n…' : first + '…',
      truncated: true
    };
  }

  // If the cut lands inside a Markdown table block, either finish the short tail (1-3 rows)
  // within a reasonable budget or stop cleanly before an incomplete/header-only table.
  if (cutLine < lines.length) {
    const table = findTableBlockAt(lines, cutLine);
    if (table && table.start < cutLine) {
      const remainingRows = table.end - cutLine + 1;
      const tailChars = lines.slice(cutLine, table.end + 1).reduce((sum: number, l: string) => sum + 1 + l.length, 0);
      if (remainingRows <= 3 && keptChars + tailChars <= maxChars + 240) {
        cutLine = table.end + 1;
      } else if (cutLine - table.start <= 2 && table.start > 0) {
        cutLine = table.start;
      }
    }
  }

  if (cutLine >= lines.length) {
    return { preview: text, truncated: false };
  }

  let keptLines = lines.slice(0, cutLine);
  while (keptLines.length > 1 && !keptLines[keptLines.length - 1].trim()) {
    keptLines.pop();
  }

  // Avoid leaving a bare opening fence line with zero code content inside.
  if (keptLines.length > 1 && unclosedFenceMarker(keptLines) && /^\s*(`{3,}|~{3,})/.test(keptLines[keptLines.length - 1])) {
    keptLines.pop();
    while (keptLines.length > 1 && !keptLines[keptLines.length - 1].trim()) {
      keptLines.pop();
    }
  }

  const fenceToClose = unclosedFenceMarker(keptLines);
  const lastLine = keptLines[keptLines.length - 1] || '';
  const body = keptLines.join('\n');
  if (fenceToClose) {
    return {
      preview: body + '\n' + fenceToClose + '\n…',
      truncated: true
    };
  }
  if (isMarkdownTableLine(lastLine)) {
    return {
      preview: body + '\n…',
      truncated: true
    };
  }
  return {
    preview: body + '…',
    truncated: true
  };
}
