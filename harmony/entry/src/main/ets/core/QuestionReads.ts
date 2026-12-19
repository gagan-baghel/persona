/**
 * Pure TypeScript per-question read synchronization (`GET`/`POST /api/v1/sessions/{mid}/{sid}/question-reads`)
 * matching `server/internal/assistant/question_reads.go` and `web/src/lib/question-reads.ts`.
 * Optimistic local read marks sync in batches up to 200 valid IDs (<= 256 UTF-8 bytes each) and fall back
 * cleanly to session-local in-memory read tracking starting at session open time on older Hubs (404/405).
 */

export const QUESTION_READS_MAX_BATCH: number = 200;
export const QUESTION_READS_MAX_ID_BYTES: number = 256;

export interface QuestionReadsSnapshot {
  readonly scope: string;
  readonly since: number;
  readonly ids: string[];
  readonly localOnly: boolean;
  readonly loaded: boolean;
  readonly pendingCount: number;
}

export type QuestionReadTransport = (
  path: string,
  method: string,
  body?: Record<string, Object>
) => Promise<Record<string, Object>>;

function utf8ByteLength(value: string): number {
  let bytes = 0;
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code < 0x80) {
      bytes += 1;
    } else if (code < 0x800) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < value.length) {
      bytes += 4;
      i++;
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

export function questionReadsScope(machineId: string, sessionId: string): string {
  return machineId + '/' + sessionId;
}

export function questionReadsPath(machineId: string, sessionId: string): string {
  return '/api/v1/sessions/' + encodeURIComponent(machineId) + '/' + encodeURIComponent(sessionId) + '/question-reads';
}

export function questionEntryKey(rawId: string): string {
  const hashIdx = rawId.indexOf('#');
  return hashIdx >= 0 ? rawId.slice(0, hashIdx) : rawId;
}

export function isValidQuestionReadId(raw: string): boolean {
  if (!raw || raw.trim().length === 0) return false;
  return utf8ByteLength(raw) <= QUESTION_READS_MAX_ID_BYTES;
}

export function normalizeQuestionReadIds(keys: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of keys) {
    const id = questionEntryKey(raw);
    if (!isValidQuestionReadId(id) || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

export interface ParsedQuestionReads {
  readonly since: number;
  readonly ids: string[];
}

export function parseQuestionReadsResponse(raw: Record<string, Object>, fallbackSince: number = 0): ParsedQuestionReads {
  const sinceRaw = raw['since'];
  let since = fallbackSince;
  if (typeof sinceRaw === 'string' && sinceRaw.trim()) {
    const ms = Date.parse(sinceRaw);
    if (Number.isFinite(ms) && ms > 0) since = ms;
  } else if (typeof sinceRaw === 'number' && Number.isFinite(sinceRaw) && sinceRaw > 0) {
    since = Math.floor(sinceRaw);
  }
  const rawIds = Array.isArray(raw['ids']) ? (raw['ids'] as Object[]) : [];
  const ids: string[] = [];
  const seen = new Set<string>();
  for (const item of rawIds) {
    if (typeof item !== 'string') continue;
    const key = questionEntryKey(item);
    if (!isValidQuestionReadId(key) || seen.has(key)) continue;
    seen.add(key);
    ids.push(key);
  }
  return { since, ids };
}

export function buildQuestionReadsPostBody(ids: readonly string[]): Record<string, Object> {
  const batch = normalizeQuestionReadIds(ids).slice(0, QUESTION_READS_MAX_BATCH);
  return { ids: batch };
}

export function isQuestionAnswerUnread(
  questionKey: string,
  answerEndedMs: number,
  snapshot: QuestionReadsSnapshot
): boolean {
  const key = questionEntryKey(questionKey);
  if (!key) return false;
  if (snapshot.ids.includes(key)) return false;
  if (answerEndedMs > 0 && answerEndedMs < snapshot.since) return false;
  return true;
}

function isUnsupportedStatusError(err: Object): boolean {
  if (!err || typeof err !== 'object') return false;
  const rec = err as Record<string, Object>;
  const status = rec['status'];
  if (status === 404 || status === 405) return true;
  const code = typeof rec['code'] === 'string' ? (rec['code'] as string) : '';
  const msg = typeof rec['message'] === 'string' ? (rec['message'] as string) : '';
  return code === 'not_found' || code === 'unsupported' || msg === 'HTTP 404' || msg === 'HTTP 405';
}

interface SessionBook {
  scope: string;
  since: number;
  ids: Set<string>;
  unsent: Set<string>;
  localOnly: boolean;
  loaded: boolean;
  loading: boolean;
  flushing: boolean;
}

/**
 * In-memory book per session holding Hub-synced + optimistic per-question read marks.
 */
export class QuestionReadsBook {
  private books: Map<string, SessionBook> = new Map();
  private epoch: number = 0;

  private ensureBook(machineId: string, sessionId: string, nowMs: number = Date.now()): SessionBook {
    const scope = questionReadsScope(machineId, sessionId);
    let book = this.books.get(scope);
    if (!book) {
      book = {
        scope,
        since: nowMs,
        ids: new Set<string>(),
        unsent: new Set<string>(),
        localOnly: false,
        loaded: false,
        loading: false,
        flushing: false
      };
      this.books.set(scope, book);
    }
    return book;
  }

  snapshot(machineId: string, sessionId: string): QuestionReadsSnapshot {
    const book = this.books.get(questionReadsScope(machineId, sessionId));
    if (!book) {
      return {
        scope: questionReadsScope(machineId, sessionId),
        since: Number.MAX_SAFE_INTEGER,
        ids: [],
        localOnly: false,
        loaded: false,
        pendingCount: 0
      };
    }
    return {
      scope: book.scope,
      since: book.since,
      ids: Array.from(book.ids),
      localOnly: book.localOnly,
      loaded: book.loaded,
      pendingCount: book.unsent.size
    };
  }

  reset(): void {
    this.epoch++;
    this.books.clear();
  }

  async load(
    machineId: string,
    sessionId: string,
    request: QuestionReadTransport,
    nowMs: number = Date.now()
  ): Promise<QuestionReadsSnapshot> {
    if (!machineId || !sessionId) return this.snapshot(machineId, sessionId);
    const book = this.ensureBook(machineId, sessionId, nowMs);
    if (book.loaded || book.loading || book.localOnly) return this.snapshot(machineId, sessionId);
    const startEpoch = this.epoch;
    book.loading = true;
    try {
      const raw = await request(questionReadsPath(machineId, sessionId), 'GET');
      if (startEpoch !== this.epoch || this.books.get(book.scope) !== book) {
        return this.snapshot(machineId, sessionId);
      }
      const parsed = parseQuestionReadsResponse(raw, book.since);
      book.since = parsed.since;
      for (const id of parsed.ids) book.ids.add(id);
      book.loaded = true;
    } catch (err) {
      if (startEpoch !== this.epoch || this.books.get(book.scope) !== book) {
        return this.snapshot(machineId, sessionId);
      }
      if (isUnsupportedStatusError(err as Object)) {
        book.localOnly = true;
        book.loaded = true;
        book.unsent.clear();
      } else {
        book.loaded = false;
      }
    } finally {
      if (startEpoch === this.epoch && this.books.get(book.scope) === book) {
        book.loading = false;
      }
    }
    if (!book.localOnly && book.loaded && book.unsent.size > 0) {
      await this.flush(machineId, sessionId, request);
    }
    return this.snapshot(machineId, sessionId);
  }

  async markRead(
    machineId: string,
    sessionId: string,
    keys: readonly string[],
    request?: QuestionReadTransport,
    nowMs: number = Date.now()
  ): Promise<boolean> {
    if (!machineId || !sessionId) return false;
    const book = this.ensureBook(machineId, sessionId, nowMs);
    const normalized = normalizeQuestionReadIds(keys);
    let added = false;
    for (const id of normalized) {
      if (!book.ids.has(id)) {
        book.ids.add(id);
        if (!book.localOnly) book.unsent.add(id);
        added = true;
      }
    }
    if (!added && book.unsent.size === 0) return false;
    if (request && !book.localOnly && book.loaded && book.unsent.size > 0) {
      await this.flush(machineId, sessionId, request);
    }
    return added;
  }

  async flush(machineId: string, sessionId: string, request: QuestionReadTransport): Promise<void> {
    const book = this.books.get(questionReadsScope(machineId, sessionId));
    if (!book || book.localOnly || book.flushing || book.unsent.size === 0) return;
    const startEpoch = this.epoch;
    book.flushing = true;
    try {
      while (book.unsent.size > 0 && !book.localOnly) {
        const batch = Array.from(book.unsent).slice(0, QUESTION_READS_MAX_BATCH);
        if (batch.length === 0) break;
        await request(questionReadsPath(machineId, sessionId), 'POST', buildQuestionReadsPostBody(batch));
        if (startEpoch !== this.epoch || this.books.get(book.scope) !== book) return;
        for (const id of batch) book.unsent.delete(id);
      }
    } catch (err) {
      if (startEpoch === this.epoch && this.books.get(book.scope) === book && isUnsupportedStatusError(err as Object)) {
        book.localOnly = true;
        book.unsent.clear();
      }
    } finally {
      if (startEpoch === this.epoch && this.books.get(book.scope) === book) {
        book.flushing = false;
      }
    }
  }
}
