/**
 * Pure TypeScript Connector Thread models & helpers aligned with
 * `apple/Persona/Views/Inbox/ConnectorThread/ConnectorThreadModels.swift` and `GitHubThreadModels.swift`.
 * Zero ArkUI dependencies so host Node test suites can import directly.
 */

export interface ThreadLabel {
  readonly name: string;
  readonly color: string;
}

export interface ThreadBranch {
  readonly head: string;
  readonly base: string;
}

export interface ThreadPerson {
  readonly id: string;
  readonly name: string;
  readonly avatar: string;
  readonly avatarUrl: string;
}

export interface ThreadMedia {
  readonly kind: string;
  readonly ref: string;
  readonly thumb: string;
  readonly mime: string;
  readonly name: string;
  readonly size: number;
  readonly duration: number;
  readonly width: number;
  readonly height: number;
  readonly emoji: string;
}

export interface ThreadQuote {
  readonly id: string;
  readonly from: string;
  readonly text: string;
}

export interface ThreadCodeRef {
  readonly path: string;
  readonly line: number;
  readonly hunk: string;
}

export interface ThreadCheck {
  readonly name: string;
  readonly state: string;
  readonly url: string;
  readonly log: string;
}

export interface ThreadMessage {
  readonly id: string;
  readonly at: string;
  readonly atMs: number;
  readonly sender: ThreadPerson;
  readonly mine: boolean;
  readonly event: boolean;
  readonly text: string;
  readonly format: string;
  readonly media: ThreadMedia[];
  readonly replyTo?: ThreadQuote;
  readonly edited: boolean;
  readonly url: string;
  readonly kind: string;
  readonly review: string;
  readonly code?: ThreadCodeRef;
  readonly check?: ThreadCheck;
}

export interface ThreadChat {
  readonly id: string;
  readonly name: string;
  readonly kind: string;
  readonly url: string;
  readonly avatar: string;
  readonly avatarUrl: string;
  readonly members: number;
  readonly reply: string;
  readonly state: string;
  readonly author?: ThreadPerson;
  readonly labels: ThreadLabel[];
  readonly branch?: ThreadBranch;
  readonly body: string;
  readonly bodyFormat: string;
}

export interface ThreadPage {
  readonly chat: ThreadChat;
  readonly messages: ThreadMessage[];
  readonly before: string;
}

export interface ThreadRunLayout {
  readonly separates: boolean;
  readonly continues: boolean;
  readonly endsRun: boolean;
}

export const CONNECTOR_THREAD_DEFAULT_LIMIT = 30;
export const CONNECTOR_THREAD_SEPARATOR_GAP_MS = 5 * 60 * 1000;

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function asArray(value: Object | undefined | null): Object[] {
  return Array.isArray(value) ? value as Object[] : [];
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = rec[key];
  return typeof value === 'string' ? value : fallback;
}

function num(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = rec[key];
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = rec[key];
  return typeof value === 'boolean' ? value : fallback;
}

export function isChatThreadKind(kind: string): boolean {
  return kind === 'dm' || kind === 'group' || kind === 'channel';
}

export function isGitHubThreadKind(kind: string): boolean {
  return kind === 'pr' || kind === 'issue';
}

export function isConnectorConversation(chat: ThreadChat, source: string): boolean {
  return isChatThreadKind(chat.kind) || isGitHubThreadKind(chat.kind) || (source === 'larkcli' && !chat.kind);
}

export function parseThreadPerson(raw: Object | undefined | null): ThreadPerson {
  const rec = asRecord(raw);
  return {
    id: str(rec, 'id'),
    name: str(rec, 'name'),
    avatar: str(rec, 'avatar'),
    avatarUrl: str(rec, 'avatar_url')
  };
}

export function parseThreadMedia(raw: Object | undefined | null): ThreadMedia {
  const rec = asRecord(raw);
  return {
    kind: str(rec, 'kind', 'file'),
    ref: str(rec, 'ref'),
    thumb: str(rec, 'thumb'),
    mime: str(rec, 'mime'),
    name: str(rec, 'name'),
    size: num(rec, 'size'),
    duration: num(rec, 'duration'),
    width: num(rec, 'width'),
    height: num(rec, 'height'),
    emoji: str(rec, 'emoji')
  };
}

export function parseThreadMessage(raw: Object | undefined | null): ThreadMessage {
  const rec = asRecord(raw);
  const at = str(rec, 'at');
  const parsedMs = at ? Date.parse(at) : NaN;
  const replyRaw = asRecord(rec['reply_to']);
  const replyTo: ThreadQuote | undefined = str(replyRaw, 'id')
    ? {
      id: str(replyRaw, 'id'),
      from: str(replyRaw, 'from'),
      text: str(replyRaw, 'text')
    }
    : undefined;
  const codeRaw = asRecord(rec['code']);
  const code: ThreadCodeRef | undefined = str(codeRaw, 'path')
    ? {
      path: str(codeRaw, 'path'),
      line: num(codeRaw, 'line'),
      hunk: str(codeRaw, 'hunk')
    }
    : undefined;
  const checkRaw = asRecord(rec['check']);
  const check: ThreadCheck | undefined = str(checkRaw, 'name')
    ? {
      name: str(checkRaw, 'name'),
      state: str(checkRaw, 'state'),
      url: str(checkRaw, 'url'),
      log: str(checkRaw, 'log')
    }
    : undefined;

  return {
    id: str(rec, 'id'),
    at: at,
    atMs: Number.isFinite(parsedMs) ? parsedMs : 0,
    sender: parseThreadPerson(rec['sender']),
    mine: bool(rec, 'mine'),
    event: bool(rec, 'event'),
    text: str(rec, 'text'),
    format: str(rec, 'format'),
    media: asArray(rec['media']).map((item: Object) => parseThreadMedia(item)),
    replyTo: replyTo,
    edited: bool(rec, 'edited'),
    url: str(rec, 'url'),
    kind: str(rec, 'kind'),
    review: str(rec, 'review'),
    code: code,
    check: check
  };
}

export function parseThreadChat(raw: Object | undefined | null): ThreadChat {
  const rec = asRecord(raw);
  const authorRaw = asRecord(rec['author']);
  const branchRaw = asRecord(rec['branch']);
  const labels = asArray(rec['labels']).map((item: Object): ThreadLabel => {
    const labelRec = asRecord(item);
    return { name: str(labelRec, 'name'), color: str(labelRec, 'color') };
  }).filter((label: ThreadLabel) => !!label.name);

  return {
    id: str(rec, 'id'),
    name: str(rec, 'name'),
    kind: str(rec, 'kind'),
    url: str(rec, 'url'),
    avatar: str(rec, 'avatar'),
    avatarUrl: str(rec, 'avatar_url'),
    members: num(rec, 'members'),
    reply: str(rec, 'reply'),
    state: str(rec, 'state'),
    author: Object.keys(authorRaw).length > 0 ? parseThreadPerson(authorRaw) : undefined,
    labels: labels,
    branch: str(branchRaw, 'head') || str(branchRaw, 'base')
      ? { head: str(branchRaw, 'head'), base: str(branchRaw, 'base') }
      : undefined,
    body: str(rec, 'body'),
    bodyFormat: str(rec, 'body_format')
  };
}

export function parseThreadPage(raw: Object | undefined | null): ThreadPage {
  const rec = asRecord(raw);
  return {
    chat: parseThreadChat(rec['chat']),
    messages: asArray(rec['messages']).map((item: Object) => parseThreadMessage(item)),
    before: str(rec, 'before')
  };
}

export function formatThreadDuration(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  if (s >= 3600) {
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    const sec = s % 60;
    return `${h}:${String(m).padStart(2, '0')}:${String(sec).padStart(2, '0')}`;
  }
  const m = Math.floor(s / 60);
  const sec = s % 60;
  return `${m}:${String(sec).padStart(2, '0')}`;
}

export function describeThreadMedia(media: ThreadMedia): string {
  if (media.kind === 'image') return '[Image]';
  if (media.kind === 'sticker') return media.emoji ? `[Sticker ${media.emoji}]` : '[Sticker]';
  if (media.kind === 'voice') return `[Voice ${formatThreadDuration(media.duration)}]`;
  if (media.kind === 'video') return `[Video ${formatThreadDuration(media.duration)}]`;
  return media.name ? `[File ${media.name}]` : '[File]';
}

export function threadMessageSummary(message: ThreadMessage): string {
  const trimmed = message.text.trim();
  if (trimmed) return trimmed;
  if (message.media.length > 0) return describeThreadMedia(message.media[0]);
  if (message.check) return `${message.check.name} (${message.check.state})`;
  return '';
}

export function formatThreadReference(thread: string): string {
  const hash = thread.lastIndexOf('#');
  if (hash < 0) return thread;
  return `${thread.slice(0, hash)} · ${thread.slice(hash)}`;
}

export function formatGitHubQuoteReply(quoted: ThreadMessage | undefined, replyText: string): string {
  const reply = replyText.trim();
  if (!quoted) return reply;
  const said = quoted.text.trim();
  if (!said) return reply;
  const quotedLines = said.split('\n').slice(0, 6).map((line: string) => `> ${line}`);
  return `${quotedLines.join('\n')}\n\n${reply}`;
}

export function formatThreadClockTime(atMs: number, utc: boolean = false): string {
  if (!Number.isFinite(atMs) || atMs <= 0) return '';
  const d = new Date(atMs);
  const h = utc ? d.getUTCHours() : d.getHours();
  const m = utc ? d.getUTCMinutes() : d.getMinutes();
  return `${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`;
}

function sameCalendarDay(aMs: number, bMs: number): boolean {
  const a = new Date(aMs);
  const b = new Date(bMs);
  return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

export function threadSeparates(message: ThreadMessage, prev: ThreadMessage | undefined): boolean {
  if (!prev) return true;
  if (message.atMs <= 0 || prev.atMs <= 0) return false;
  return !sameCalendarDay(message.atMs, prev.atMs) || (message.atMs - prev.atMs) >= CONNECTOR_THREAD_SEPARATOR_GAP_MS;
}

export function threadContinues(message: ThreadMessage, prev: ThreadMessage | undefined): boolean {
  if (!prev || message.event || prev.event || threadSeparates(message, prev)) return false;
  if (message.mine || prev.mine) return message.mine === prev.mine;
  if (message.sender.id && prev.sender.id) return message.sender.id === prev.sender.id;
  return message.sender.name === prev.sender.name;
}

export function computeThreadRunLayouts(messages: readonly ThreadMessage[]): ThreadRunLayout[] {
  return messages.map((msg: ThreadMessage, idx: number): ThreadRunLayout => {
    const prev = idx > 0 ? messages[idx - 1] : undefined;
    const next = idx + 1 < messages.length ? messages[idx + 1] : undefined;
    return {
      separates: threadSeparates(msg, prev),
      continues: threadContinues(msg, prev),
      endsRun: !next || !threadContinues(next, msg)
    };
  });
}

export function buildConnectorThreadPath(
  connector: string,
  thread: string,
  before: string = '',
  limit: number = CONNECTOR_THREAD_DEFAULT_LIMIT,
  managerId: string = ''
): string {
  const params: string[] = [
    `thread=${encodeURIComponent(thread)}`,
    `limit=${encodeURIComponent(String(limit))}`
  ];
  if (before) params.push(`before=${encodeURIComponent(before)}`);
  if (managerId) params.push(`manager=${encodeURIComponent(managerId)}`);
  return `/api/v1/connectors/${encodeURIComponent(connector)}/thread?${params.join('&')}`;
}

export function buildConnectorThreadReplyPath(connector: string, managerId: string = ''): string {
  const base = `/api/v1/connectors/${encodeURIComponent(connector)}/thread/reply`;
  return managerId ? `${base}?manager=${encodeURIComponent(managerId)}` : base;
}

export function buildConnectorThreadReplyBody(
  thread: string,
  action: string,
  text: string,
  replyTo: string = ''
): Record<string, Object> {
  const body: Record<string, Object> = {
    thread: thread,
    action: action,
    text: text
  };
  const cleanReplyTo = replyTo.trim();
  if (cleanReplyTo) body['reply_to'] = cleanReplyTo;
  return body;
}

export function mergeOlderThreadMessages(
  existing: readonly ThreadMessage[],
  older: readonly ThreadMessage[]
): ThreadMessage[] {
  const seen = new Set<string>(existing.map((m: ThreadMessage) => m.id));
  const prepended = older.filter((m: ThreadMessage) => !!m.id && !seen.has(m.id));
  return prepended.concat(existing);
}

export function mergeRefreshedThreadMessages(
  existing: readonly ThreadMessage[],
  fresh: readonly ThreadMessage[]
): ThreadMessage[] {
  const freshIds = new Set<string>(fresh.map((m: ThreadMessage) => m.id));
  const earliestFreshMs = fresh.length > 0 && fresh[0].atMs > 0 ? fresh[0].atMs : Number.MAX_SAFE_INTEGER;
  const keptOlder = existing.filter((m: ThreadMessage) => !freshIds.has(m.id) && m.atMs < earliestFreshMs);
  return keptOlder.concat(fresh);
}
