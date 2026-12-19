/**
 * Pure TypeScript Domain Spaces & SPACE.md helpers aligned with
 * `apple/Shared/Tracks.swift`, `apple/Persona/Views/Spaces/{SpaceModels,SpaceMarkdown,SpaceWords}.swift`,
 * and `server/internal/assistant/{tracks_api,track_space_md}.go`.
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export const INFO_CATEGORIES: readonly string[] = ['health', 'finance', 'relationships', 'emotion', 'legal_id'];

export const SPACE_ICON_TOKENS: readonly string[] = [
  'layers', 'book', 'wallet', 'home', 'leaf', 'car', 'calendar', 'star',
  'flag', 'users', 'music', 'camera', 'chart', 'target', 'smile', 'sun'
];

export const DEFAULT_SPACE_KIND = 'space';
export const HEALTH_SPACE_SLUG = 'health';
export const SPACES_SIDEBAR_GROUP = 'spaces';
export const ORCHESTRATION_KIND = 'orchestration';

const RESERVED_TRACK_SLUGS: readonly string[] = ['main', 'health', 'assistant', 'guest', 'spaces', 'tracks'];
const RESERVED_PAGE_SLUGS: readonly string[] = ['new'];

export interface TrackSidebar {
  readonly group: string;
  readonly order: number;
  readonly icon: string;
}

export interface TrackKindConfig {
  readonly schema: number;
  readonly default_categories: string[];
  readonly sidebar: TrackSidebar;
}

export interface AssistantTrack {
  readonly slug: string;
  readonly kind: string;
  readonly title: string;
  readonly icon: string;
  readonly description: string;
  readonly default_categories: string[];
  readonly template: string;
  readonly config: TrackKindConfig;
  readonly builtin: boolean;
  readonly archived: boolean;
  readonly revision: number;
}

export interface AssistantTrackKind {
  readonly slug: string;
  readonly title: string;
  readonly config: TrackKindConfig;
  readonly builtin: boolean;
  readonly revision: number;
  readonly disabled: string;
  readonly warnings: string[];
}

export interface TracksResponse {
  readonly supported: boolean;
  readonly tracks: AssistantTrack[];
}

export interface SpaceMd {
  readonly content: string;
  readonly digest: string;
  readonly state: string;
}

export type SpaceMdErrorKind = 'stale' | 'managed' | 'missing' | 'offline' | 'other';

export interface SpaceMarkdownPart {
  readonly kind: 'human' | 'managed';
  readonly name: string;
  readonly text: string;
  readonly body: string;
}

export interface SpaceMarkdownShape {
  readonly parts: SpaceMarkdownPart[];
  readonly editable: number[];
}

export interface SpaceConversationsResult {
  readonly machineId: string;
  readonly conversations: Record<string, Object>[];
}

function asRecord(value: Object | undefined | null): Record<string, Object> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return value as Record<string, Object>;
}

function str(rec: Record<string, Object>, key: string, fallback: string = ''): string {
  const v = rec[key];
  return typeof v === 'string' ? v : fallback;
}

function num(rec: Record<string, Object>, key: string, fallback: number = 0): number {
  const v = rec[key];
  return typeof v === 'number' && Number.isFinite(v) ? v : fallback;
}

function bool(rec: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const v = rec[key];
  return typeof v === 'boolean' ? v : fallback;
}

function strArray(rec: Record<string, Object>, key: string): string[] {
  const v = rec[key];
  if (!Array.isArray(v)) return [];
  const out: string[] = [];
  for (const item of v as Object[]) {
    if (typeof item === 'string') out.push(item);
  }
  return out;
}

function parseSidebar(raw: Object | undefined): TrackSidebar {
  const rec = asRecord(raw);
  return {
    group: str(rec, 'group'),
    order: num(rec, 'order', 0),
    icon: str(rec, 'icon')
  };
}

function parseKindConfig(raw: Object | undefined): TrackKindConfig {
  const rec = asRecord(raw);
  return {
    schema: num(rec, 'schema', 0),
    default_categories: strArray(rec, 'default_categories'),
    sidebar: parseSidebar(rec['sidebar'])
  };
}

export function tracksPath(): string {
  return '/api/v1/assistant/tracks';
}

export function trackPath(slug: string): string {
  return '/api/v1/assistant/tracks/' + encodeURIComponent((slug || '').trim());
}

export function trackKindsPath(): string {
  return '/api/v1/assistant/track-kinds';
}

export function spaceMdPath(slug: string): string {
  return '/api/v1/assistant/tracks/' + encodeURIComponent((slug || '').trim()) + '/space-md';
}

export function spaceConversationsPath(slug: string): string {
  return '/api/v1/assistant?space=' + encodeURIComponent((slug || '').trim());
}

export function parseTrack(raw: Object | undefined): AssistantTrack | null {
  const rec = asRecord(raw);
  const slug = str(rec, 'slug');
  if (!slug) return null;
  return {
    slug,
    kind: str(rec, 'kind'),
    title: str(rec, 'title'),
    icon: str(rec, 'icon'),
    description: str(rec, 'description'),
    default_categories: strArray(rec, 'default_categories'),
    template: str(rec, 'template'),
    config: parseKindConfig(rec['config']),
    builtin: bool(rec, 'builtin', false),
    archived: bool(rec, 'archived', false),
    revision: num(rec, 'revision', 0)
  };
}

export function parseTracksResponse(raw: Record<string, Object>): TracksResponse {
  const list = raw['tracks'];
  if (!Array.isArray(list)) {
    return { supported: false, tracks: [] };
  }
  const tracks: AssistantTrack[] = [];
  for (const item of list as Object[]) {
    const parsed = parseTrack(item);
    if (parsed) tracks.push(parsed);
  }
  return { supported: true, tracks };
}

export function parseTrackKindsResponse(raw: Record<string, Object>): AssistantTrackKind[] {
  const list = raw['kinds'];
  if (!Array.isArray(list)) return [];
  const kinds: AssistantTrackKind[] = [];
  for (const item of list as Object[]) {
    const rec = asRecord(item);
    const slug = str(rec, 'slug');
    if (!slug) continue;
    kinds.push({
      slug,
      title: str(rec, 'title'),
      config: parseKindConfig(rec['config']),
      builtin: bool(rec, 'builtin', false),
      revision: num(rec, 'revision', 0),
      disabled: str(rec, 'disabled'),
      warnings: strArray(rec, 'warnings')
    });
  }
  return kinds;
}

export function parseSpaceMdResponse(raw: Record<string, Object>): SpaceMd {
  return {
    content: str(raw, 'content'),
    digest: str(raw, 'digest'),
    state: str(raw, 'state')
  };
}

export function parseSpaceConversationsResponse(raw: Record<string, Object>, slug: string): SpaceConversationsResult {
  const machineId = str(raw, 'machine_id');
  const rows = Array.isArray(raw['conversations']) ? (raw['conversations'] as Object[]) : [];
  const list: Record<string, Object>[] = [];
  for (const item of rows) {
    const rec = asRecord(item);
    const id = str(rec, 'session_id') || str(rec, 'id');
    if (!id || bool(rec, 'archived', false)) continue;
    if (!str(rec, 'machine_id') && machineId) rec['machine_id'] = machineId;
    if (!str(rec, 'space')) rec['space'] = slug;
    list.push(rec);
  }
  list.sort((a: Record<string, Object>, b: Record<string, Object>) => {
    const ta = Date.parse(str(a, 'updated_at'));
    const tb = Date.parse(str(b, 'updated_at'));
    const na = Number.isFinite(ta) ? ta : 0;
    const nb = Number.isFinite(tb) ? tb : 0;
    return nb - na;
  });
  return { machineId, conversations: list };
}

export function trackDisplayName(track: AssistantTrack | undefined | null): string {
  if (!track) return '';
  return track.title || track.slug;
}

export function trackIconToken(track: AssistantTrack | undefined | null): string {
  if (!track) return 'layers';
  const own = track.icon || track.config.sidebar.icon;
  return SPACE_ICON_TOKENS.includes(own) ? own : 'layers';
}

export function sidebarSpaces(tracks: readonly AssistantTrack[]): AssistantTrack[] {
  const out = tracks.filter((t: AssistantTrack) =>
    !t.archived && t.slug !== HEALTH_SPACE_SLUG && t.config.sidebar.group === SPACES_SIDEBAR_GROUP
  );
  out.sort((a: AssistantTrack, b: AssistantTrack) => {
    if (a.config.sidebar.order !== b.config.sidebar.order) {
      return a.config.sidebar.order - b.config.sidebar.order;
    }
    const byTitle = a.title.localeCompare(b.title);
    if (byTitle !== 0) return byTitle;
    return a.slug < b.slug ? -1 : a.slug > b.slug ? 1 : 0;
  });
  return out;
}

export function spaceKinds(kinds: readonly AssistantTrackKind[]): AssistantTrackKind[] {
  return kinds.filter((k: AssistantTrackKind) => !k.disabled && k.slug !== ORCHESTRATION_KIND);
}

export function reconciledSpaceKind(current: string, kinds: readonly AssistantTrackKind[]): string {
  if (kinds.length === 0 || kinds.some((k: AssistantTrackKind) => k.slug === current)) return current;
  return kinds[0].slug;
}

export function validSpaceSlug(slug: string): boolean {
  if (slug.length < 2 || slug.length > 32) return false;
  if (!/^[a-z][a-z0-9-]{1,31}$/.test(slug)) return false;
  return !RESERVED_TRACK_SLUGS.includes(slug);
}

export function formSpaceSlug(slug: string): boolean {
  return validSpaceSlug(slug) && !RESERVED_PAGE_SLUGS.includes(slug);
}

export function suggestSpaceSlug(title: string, taken: readonly string[] = []): string {
  const takenSet = new Set<string>(taken);
  const folded = title.normalize('NFKD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
  let out = '';
  let dash = false;
  for (let i = 0; i < folded.length; i++) {
    const code = folded.charCodeAt(i);
    const isLower = code >= 97 && code <= 122;
    const isDigit = code >= 48 && code <= 57;
    if (isLower || isDigit) {
      if (dash && out.length > 0) out += '-';
      dash = false;
      if (out.length === 0 && isDigit) continue;
      out += folded.charAt(i);
    } else {
      dash = true;
    }
  }
  let base = out.slice(0, 28);
  while (base.endsWith('-')) base = base.slice(0, base.length - 1);
  if (base.length < 2) base = 'space';
  if (formSpaceSlug(base) && !takenSet.has(base)) return base;
  for (let n = 2; n < 1000; n++) {
    const candidate = base + '-' + String(n);
    if (formSpaceSlug(candidate) && !takenSet.has(candidate)) return candidate;
  }
  return base;
}

export function infoCategoryLabelKey(category: string): string {
  switch (category) {
    case 'health': return 'space_category_health';
    case 'finance': return 'space_category_finance';
    case 'relationships': return 'space_category_relationships';
    case 'emotion': return 'space_category_emotion';
    case 'legal_id': return 'space_category_legal_id';
    default: return '';
  }
}

export function spaceIconLabelKey(token: string): string {
  if (SPACE_ICON_TOKENS.includes(token)) return 'space_icon_' + token;
  return 'space_icon_layers';
}

const BEGIN_HEAD = '<!-- persona:managed:';
const BEGIN_TAIL = ':begin -->';

function isNameChar(ch: string): boolean {
  if (!ch) return false;
  const c = ch.charCodeAt(0);
  return (c >= 97 && c <= 122) || (c >= 48 && c <= 57) || c === 95 || c === 45;
}

export function splitSpaceMarkdown(content: string): SpaceMarkdownPart[] {
  const parts: SpaceMarkdownPart[] = [];
  let at = 0;
  let search = 0;
  while (true) {
    const begin = content.indexOf(BEGIN_HEAD, search);
    if (begin < 0) break;
    let i = begin + BEGIN_HEAD.length;
    while (i < content.length && isNameChar(content.charAt(i))) i++;
    const nameEnd = i;
    if (nameEnd <= begin + BEGIN_HEAD.length || !content.startsWith(BEGIN_TAIL, nameEnd)) {
      search = begin + 1;
      continue;
    }
    const name = content.slice(begin + BEGIN_HEAD.length, nameEnd);
    const bodyStart = nameEnd + BEGIN_TAIL.length;
    const endMarker = '<!-- persona:managed:' + name + ':end -->';
    const endAt = content.indexOf(endMarker, bodyStart);
    const stop = endAt >= 0 ? endAt + endMarker.length : content.length;
    if (begin > at) {
      parts.push({ kind: 'human', name: '', text: content.slice(at, begin), body: '' });
    }
    parts.push({
      kind: 'managed',
      name,
      text: content.slice(begin, stop),
      body: content.slice(bodyStart, endAt >= 0 ? endAt : content.length)
    });
    at = stop;
    search = stop;
  }
  if (at < content.length) {
    parts.push({ kind: 'human', name: '', text: content.slice(at), body: '' });
  }
  return parts;
}

export function editableSpaceParts(parts: readonly SpaceMarkdownPart[]): SpaceMarkdownShape {
  const editable: number[] = [];
  for (let i = 0; i < parts.length; i++) {
    if (parts[i].kind === 'human' && parts[i].text.trim().length > 0) {
      editable.push(i);
    }
  }
  if (editable.length > 0) {
    return { parts: parts.slice(), editable };
  }
  if (parts.length > 0 && parts[0].kind === 'human') {
    return { parts: parts.slice(), editable: [0] };
  }
  const emptyPart: SpaceMarkdownPart = { kind: 'human', name: '', text: '', body: '' };
  return {
    parts: [emptyPart].concat(parts.slice()),
    editable: [0]
  };
}

export function assembleSpaceMarkdown(parts: readonly SpaceMarkdownPart[], edits: Record<number, string>): string {
  let out = '';
  for (let i = 0; i < parts.length; i++) {
    const part = parts[i];
    const edited = edits[i];
    if (part.kind !== 'human' || edited === undefined) {
      out += part.text;
      continue;
    }
    const beforeBlock = i + 1 < parts.length && parts[i + 1].kind === 'managed';
    if (beforeBlock && edited.length > 0 && !edited.endsWith('\n')) {
      out += edited + '\n\n';
    } else {
      out += edited;
    }
  }
  return out;
}

export function sameManagedBlocks(before: string, after: string): boolean {
  const bBlocks = splitSpaceMarkdown(before).filter((p: SpaceMarkdownPart) => p.kind === 'managed');
  const aBlocks = splitSpaceMarkdown(after).filter((p: SpaceMarkdownPart) => p.kind === 'managed');
  if (bBlocks.length !== aBlocks.length) return false;
  for (let i = 0; i < bBlocks.length; i++) {
    if (bBlocks[i].text !== aBlocks[i].text) return false;
  }
  return true;
}

export function spaceMarkdownHuman(content: string): string {
  const segments: string[] = [];
  for (const part of splitSpaceMarkdown(content)) {
    if (part.kind !== 'human') continue;
    const trimmed = part.text.trim();
    if (trimmed) segments.push(trimmed);
  }
  return segments.join('\n\n');
}

export function spaceMarkdownBody(content: string, title: string): string {
  const text = spaceMarkdownHuman(content);
  if (!text.startsWith('#')) return text;
  const lineEnd = text.indexOf('\n');
  const rawLine = lineEnd < 0 ? text.slice(1) : text.slice(1, lineEnd);
  if (!rawLine || (rawLine.charAt(0) !== ' ' && rawLine.charAt(0) !== '\t') || rawLine.includes('\r')) {
    return text;
  }
  let heading = rawLine.replace(/[ \t]+$/, '');
  while (heading.endsWith('#')) heading = heading.slice(0, heading.length - 1);
  heading = heading.trim();
  if (!heading || heading.toLowerCase() !== (title || '').trim().toLowerCase()) {
    return text;
  }
  const rest = lineEnd < 0 ? '' : text.slice(lineEnd + 1);
  return rest.replace(/^\s+/, '');
}

export function classifySpaceMdError(status: number): SpaceMdErrorKind {
  if (status === 409) return 'stale';
  if (status === 400) return 'managed';
  if (status === 404) return 'missing';
  if (status === 503) return 'offline';
  return 'other';
}

export function spaceMdErrorKey(kind: SpaceMdErrorKind): string {
  switch (kind) {
    case 'stale': return 'space_md_error_stale';
    case 'managed': return 'space_md_error_managed';
    case 'missing': return 'space_md_error_missing';
    case 'offline': return 'space_md_error_offline';
    default: return 'space_md_error_other';
  }
}

export function buildCreateTrackPayload(
  slug: string,
  kind: string,
  title: string,
  icon: string,
  description: string,
  defaultCategories: readonly string[]
): Record<string, Object> {
  const cats = INFO_CATEGORIES.filter((c: string) => defaultCategories.includes(c));
  const payload: Record<string, Object> = {};
  payload['slug'] = slug;
  payload['kind'] = kind;
  payload['title'] = title.trim();
  payload['icon'] = icon;
  payload['description'] = description.trim();
  payload['default_categories'] = cats;
  return payload;
}

export function buildArchiveTrackPayload(revision: number, archived: boolean): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['revision'] = revision;
  payload['archived'] = archived;
  return payload;
}

export function buildSaveSpaceMdPayload(content: string, baseDigest: string): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['content'] = content;
  payload['base_digest'] = baseDigest;
  return payload;
}

// ---------------------------------------------------------------------------
// Conversation Information Categories & ExtensionTrust (#13500, Wave 27D)
// ---------------------------------------------------------------------------

export interface ConversationCategories {
  readonly categories: string[];
  readonly floor: string[];
  readonly removed: string[];
}

export type ExtensionTrustLevel = 'owner' | 'third_party';
export type ExtensionGrantAction = 'grant' | 'revoke';

export interface ExtensionTrust {
  readonly extension: string;
  readonly trust: ExtensionTrustLevel;
  readonly categories: string[];
  readonly revision: string;
}

export interface ExtensionTrustListResponse {
  readonly items: ExtensionTrust[];
  readonly default_revision: string;
  readonly supports_grant_patch: boolean;
}

export function conversationCategoriesPath(sessionId: string): string {
  return '/api/v1/assistant/conversations/' + encodeURIComponent((sessionId || '').trim()) + '/categories';
}

export function parseConversationCategories(raw: Record<string, Object> | undefined | null): ConversationCategories {
  const rec = asRecord(raw);
  return {
    categories: strArray(rec, 'categories'),
    floor: strArray(rec, 'floor'),
    removed: strArray(rec, 'removed')
  };
}

export function isCategoryRemovable(cats: ConversationCategories | null | undefined, category: string): boolean {
  if (!cats) return false;
  return !cats.floor.includes(category);
}

export function buildConversationCategoriesPayload(
  add: readonly string[] = [],
  remove: readonly string[] = []
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  if (add.length > 0) payload['add'] = add.slice() as Object;
  if (remove.length > 0) payload['remove'] = remove.slice() as Object;
  return payload;
}

export function extensionTrustListPath(): string {
  return '/api/v1/assistant/extension-trust';
}

export function extensionTrustPath(extensionId: string): string {
  return '/api/v1/assistant/extension-trust/' + encodeURIComponent((extensionId || '').trim());
}

export function parseExtensionTrust(raw: Object | undefined | null): ExtensionTrust {
  const rec = asRecord(raw);
  const rawTrust = str(rec, 'trust');
  return {
    extension: str(rec, 'extension'),
    trust: rawTrust === 'owner' ? 'owner' : 'third_party',
    categories: strArray(rec, 'categories'),
    revision: str(rec, 'revision')
  };
}

export function parseExtensionTrustList(raw: Record<string, Object> | undefined | null): ExtensionTrustListResponse {
  const rec = asRecord(raw);
  const listRaw = Array.isArray(rec['items']) ? (rec['items'] as Object[]) : [];
  const items: ExtensionTrust[] = [];
  for (const item of listRaw) {
    items.push(parseExtensionTrust(item));
  }
  return {
    items,
    default_revision: str(rec, 'default_revision'),
    supports_grant_patch: bool(rec, 'supports_grant_patch', false)
  };
}

export function trustForExtension(
  items: readonly ExtensionTrust[],
  extensionId: string,
  defaultRevision: string = ''
): ExtensionTrust {
  const found = items.find((item: ExtensionTrust): boolean => item.extension === extensionId);
  if (found) return found;
  return {
    extension: extensionId,
    trust: 'third_party',
    categories: [],
    revision: defaultRevision
  };
}

export function isExtensionTrustEditable(readOnly: boolean, pluginSource: string): boolean {
  if (readOnly) return false;
  return !['dev', 'hub.json', 'manager.json'].includes((pluginSource || '').trim());
}

export function buildExtensionTrustPutPayload(
  trust: ExtensionTrustLevel,
  categories: readonly string[],
  expectedRevision?: string
): Record<string, Object> {
  const cats = INFO_CATEGORIES.filter((c: string): boolean => categories.includes(c));
  const payload: Record<string, Object> = {
    trust,
    categories: cats as Object
  };
  if (expectedRevision !== undefined && expectedRevision !== '') {
    payload['expected_revision'] = expectedRevision;
  }
  return payload;
}

export function buildExtensionTrustPatchPayload(
  category: string,
  action: ExtensionGrantAction
): Record<string, Object> {
  return {
    category,
    action
  };
}

export function isExtensionTrustMovedConflict(status: number, code: string = ''): boolean {
  return status === 409 && (!code || code === 'extension_trust_moved');
}

// ---------------------------------------------------------------------------
// Space Home Starter Composer & Auto-Resume (#13500 / #19500, Wave 29D)
// ---------------------------------------------------------------------------

export const SPACE_AUTO_RESUME_VIEW_KEY: string = 'space-home-auto-resume';

export interface SpaceFailedStart {
  readonly slug: string;
  readonly prompt: string;
  readonly error: string;
  readonly at: number;
}

export interface SpaceEntryDecision {
  readonly kind: 'home' | 'resume';
  readonly sessionId: string;
  readonly machineId: string;
  readonly conversation: Record<string, Object> | null;
}

export function startSpaceConversationPath(): string {
  return '/api/v1/assistant/conversations';
}

export function buildStartSpaceConversationPayload(
  slug: string,
  prompt: string,
  permissionMode: string = ''
): Record<string, Object> {
  const payload: Record<string, Object> = {};
  payload['main'] = false;
  payload['space'] = (slug || '').trim();
  payload['prompt'] = (prompt || '').trim();
  const cleanMode = (permissionMode || '').trim();
  if (cleanMode) payload['permission_mode'] = cleanMode;
  return payload;
}

/**
 * Merges hub-fetched space conversations with live session updates, removing archived
 * entries and sorting newest first (aligned with `SpaceHomeModel.merge`).
 */
export function mergeSpaceConversations(
  fetched: readonly Record<string, Object>[],
  live: readonly Record<string, Object>[],
  slug: string
): Record<string, Object>[] {
  const cleanSlug = (slug || '').trim();
  const byId = new Map<string, Record<string, Object>>();
  const put = (item: Record<string, Object>, requireMatchingSlug: boolean): void => {
    const id = str(item, 'session_id') || str(item, 'id');
    if (!id) return;
    const itemSpace = str(item, 'space');
    if (requireMatchingSlug && itemSpace !== cleanSlug) return;
    byId.set(id, item);
  };
  for (const item of fetched) put(item, false);
  for (const item of live) put(item, true);

  const open: Record<string, Object>[] = [];
  byId.forEach((item: Record<string, Object>) => {
    if (!bool(item, 'archived', false)) open.push(item);
  });
  open.sort((a: Record<string, Object>, b: Record<string, Object>) => {
    const ta = Date.parse(str(a, 'updated_at'));
    const tb = Date.parse(str(b, 'updated_at'));
    const na = Number.isFinite(ta) ? ta : 0;
    const nb = Number.isFinite(tb) ? tb : 0;
    return nb - na;
  });
  return open;
}

/**
 * Resolves where entering a space lands (`SpaceHomeModel.entry`):
 * when `autoResume` is true and an open conversation exists, resume the latest;
 * otherwise open Space Home cleanly.
 */
export function resolveSpaceEntry(
  fetched: readonly Record<string, Object>[],
  live: readonly Record<string, Object>[],
  slug: string,
  autoResume: boolean
): SpaceEntryDecision {
  if (!autoResume) {
    return { kind: 'home', sessionId: '', machineId: '', conversation: null };
  }
  const merged = mergeSpaceConversations(fetched, live, slug);
  if (merged.length === 0) {
    return { kind: 'home', sessionId: '', machineId: '', conversation: null };
  }
  const latest = merged[0];
  const sessionId = str(latest, 'session_id') || str(latest, 'id');
  const machineId = str(latest, 'machine_id');
  if (!sessionId) {
    return { kind: 'home', sessionId: '', machineId: '', conversation: null };
  }
  return { kind: 'resume', sessionId, machineId, conversation: latest };
}

export function parseSpaceAutoResumePref(raw: string): boolean {
  const clean = (raw || '').trim();
  if (!clean) return false;
  try {
    const obj = JSON.parse(clean) as Record<string, Object>;
    return obj && obj['auto_resume'] === true;
  } catch (_) {
    return clean === 'true' || clean === '1';
  }
}

export function serializeSpaceAutoResumePref(enabled: boolean): string {
  return JSON.stringify({ auto_resume: enabled === true });
}


