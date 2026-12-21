/**
 * Pure TypeScript Personal Agents parsing, entry gating (`0eba2caef`, #16793),
 * and list presentation aligned with iOS `PersonalAgentModels.swift` & `PersonalAgentListModel.swift`.
 */

export interface PersonalAgentProvider {
  readonly provider: string;
  readonly connection: string;
  readonly available: boolean;
}

export interface PersonalAgentAccount {
  readonly accountId: string;
  readonly provider: string;
  readonly displayName: string;
  readonly status: string;
  readonly lastError: string;
  readonly sessionCount: number;
}

export interface PersonalAgentSourceStatus {
  readonly source: string;
  readonly enabled: boolean;
  readonly error: string;
  readonly setup: string;
  readonly extension: string;
  readonly providers: PersonalAgentProvider[];
  readonly accounts: PersonalAgentAccount[];
}

export interface PersonalAgentSession {
  readonly id: string;
  readonly source: string;
  readonly sessionKey: string;
  readonly accountId: string;
  readonly provider: string;
  readonly model: string;
  readonly title: string;
  readonly kind: string;
  readonly canSend: boolean;
  readonly unreadCount: number;
  readonly rankTimeMs: number;
  readonly parentSessionKey: string;
  readonly previewText: string;
  readonly previewIsMine: boolean;
  readonly onTopRankTimeMs: number;
}

export interface PersonalAgentSessionsPage {
  readonly sessions: PersonalAgentSession[];
  readonly total?: number;
  readonly hasMore: boolean;
}

export interface PersonalAgentEntrySummary {
  readonly available: boolean;
  readonly count: number;
}

export interface PersonalAgentMessageBlock {
  readonly type: string;
  readonly text: string;
  readonly name: string;
  readonly status: string;
  readonly summary: string;
}

/**
 * An attachment block (#31778, the web's `blockView` and Apple's `PersonalAgentAttachment`): `url` only when it is a
 * safe https:// address, `name` only the file's base name (a source may send a whole path on its computer).
 */
export interface PersonalAgentAttachment {
  readonly name: string;
  readonly image: boolean;
  readonly url: string;
}

export interface PersonalAgentMessage {
  readonly externalId: string;
  readonly role: string;
  readonly model: string;
  readonly plainText: string;
  readonly createTimeMs: number;
  readonly attachments: PersonalAgentAttachment[];
}

// An absolute https:// address whose authority is a host (and port) only: no user or password, no spaces or control
// characters anywhere. javascript:, data:, file:, http: and relative addresses never match.
const SAFE_ATTACHMENT_URL = /^https:\/\/([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?([/?#][^\s]*)?$/;

/** `raw` trimmed when it is a safe https:// address, else ''. */
export function safePersonalAgentAttachmentUrl(raw: string): string {
  const value = (raw || '').trim();
  if (!value || /[\u0000-\u001f\u007f]/.test(value)) return '';
  if (value.slice(0, 8).toLowerCase() !== 'https://') return '';
  const candidate = 'https://' + value.slice(8);
  return SAFE_ATTACHMENT_URL.test(candidate) ? candidate : '';
}

/** Whether an attachment's kind names an image: "image" or a MIME type under image/. */
export function isPersonalAgentImageKind(kind: string): boolean {
  const k = (kind || '').trim().toLowerCase();
  return k === 'image' || k.startsWith('image/');
}

function lastPathPart(value: string): string {
  const parts = value.split(/[\\/]/).filter((part: string) => part.length > 0);
  return parts.length > 0 ? parts[parts.length - 1] : '';
}

function cleanName(value: string): string {
  return value.replace(/[\u0000-\u001f\u007f]/g, '').trim().slice(0, 200);
}

/** The base name an attachment shows: its own name's last part, else its safe address's, else ''. */
export function personalAgentAttachmentName(name: string, url: string): string {
  const own = cleanName(lastPathPart(name || ''));
  if (own || !url) return own;
  const path = url.replace(/^https:\/\/[^/?#]*/i, '').split(/[?#]/)[0];
  let decoded = path;
  try {
    decoded = decodeURIComponent(path);
  } catch (_) {
    decoded = path;
  }
  return cleanName(lastPathPart(decoded));
}

/** The provider's product mark (`agentBrand`), only where the provider is that product's own agent; '' otherwise. */
export function personalAgentProviderMark(provider: string): string {
  switch (provider) {
    case 'claude_duet': return 'claude';
    case 'gemini_tasks':
    case 'gemini_app': return 'gemini';
    default: return '';
  }
}

function asObj(raw: Object | null | undefined): Record<string, Object> | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as Record<string, Object>;
}

function textVal(obj: Record<string, Object> | null, key: string, altKey?: string): string {
  if (!obj) return '';
  const direct = obj[key];
  if (typeof direct === 'string') return direct;
  if (altKey) {
    const alt = obj[altKey];
    if (typeof alt === 'string') return alt;
  }
  return '';
}

function numVal(obj: Record<string, Object> | null, key: string, altKey?: string): number {
  if (!obj) return 0;
  const direct = obj[key];
  if (typeof direct === 'number' && Number.isFinite(direct)) return direct;
  if (altKey) {
    const alt = obj[altKey];
    if (typeof alt === 'number' && Number.isFinite(alt)) return alt;
  }
  return 0;
}

function boolVal(obj: Record<string, Object> | null, key: string, altKey?: string): boolean {
  if (!obj) return false;
  const direct = obj[key];
  if (typeof direct === 'boolean') return direct;
  if (altKey) {
    const alt = obj[altKey];
    if (typeof alt === 'boolean') return alt;
  }
  return false;
}

export function parsePersonalAgentSources(raw: Object | null | undefined): PersonalAgentSourceStatus[] {
  const root = asObj(raw);
  const rawSources = Array.isArray(root?.['sources']) ? (root?.['sources'] as Object[]) : [];
  const out: PersonalAgentSourceStatus[] = [];
  for (const entry of rawSources) {
    const obj = asObj(entry);
    if (!obj) continue;
    const source = textVal(obj, 'source');
    if (!source) continue;
    const providers: PersonalAgentProvider[] = [];
    if (Array.isArray(obj['providers'])) {
      for (const p of obj['providers'] as Object[]) {
        const po = asObj(p);
        if (!po) continue;
        providers.push({
          provider: textVal(po, 'provider'),
          connection: textVal(po, 'connection'),
          available: po['available'] === true
        });
      }
    }
    const accounts: PersonalAgentAccount[] = [];
    if (Array.isArray(obj['accounts'])) {
      for (const a of obj['accounts'] as Object[]) {
        const ao = asObj(a);
        if (!ao) continue;
        accounts.push({
          accountId: textVal(ao, 'accountId', 'account_id'),
          provider: textVal(ao, 'provider'),
          displayName: textVal(ao, 'displayName', 'display_name'),
          status: textVal(ao, 'status'),
          lastError: textVal(ao, 'lastError', 'last_error'),
          sessionCount: numVal(ao, 'sessionCount', 'session_count')
        });
      }
    }
    out.push({
      source,
      enabled: obj['enabled'] === true,
      error: textVal(obj, 'error'),
      setup: textVal(obj, 'setup'),
      extension: textVal(obj, 'extension'),
      providers,
      accounts
    });
  }
  return out;
}

export function parsePersonalAgentSession(entry: Object | null | undefined): PersonalAgentSession | null {
  const obj = asObj(entry);
  if (!obj) return null;
  const id = textVal(obj, 'id');
  const sessionKey = textVal(obj, 'sessionKey', 'session_key');
  if (!id && !sessionKey) return null;
  return {
    id: id || `${textVal(obj, 'source')}:${sessionKey}`,
    source: textVal(obj, 'source'),
    sessionKey,
    accountId: textVal(obj, 'accountId', 'account_id'),
    provider: textVal(obj, 'provider'),
    model: textVal(obj, 'model'),
    title: textVal(obj, 'title'),
    kind: textVal(obj, 'kind'),
    canSend: boolVal(obj, 'canSend', 'can_send'),
    unreadCount: numVal(obj, 'unreadCount', 'unread_count'),
    rankTimeMs: numVal(obj, 'rankTimeMs', 'rank_time_ms'),
    parentSessionKey: textVal(obj, 'parentSessionKey', 'parent_session_key'),
    previewText: textVal(obj, 'previewText', 'preview_text'),
    previewIsMine: boolVal(obj, 'previewIsMine', 'preview_is_mine'),
    onTopRankTimeMs: numVal(obj, 'onTopRankTimeMs', 'on_top_rank_time_ms')
  };
}

export function parsePersonalAgentSessionsPage(raw: Object | null | undefined): PersonalAgentSessionsPage {
  const root = asObj(raw);
  const rawSessions = Array.isArray(root?.['sessions']) ? (root?.['sessions'] as Object[]) : [];
  const sessions: PersonalAgentSession[] = [];
  for (const entry of rawSessions) {
    const parsed = parsePersonalAgentSession(entry);
    if (parsed) sessions.push(parsed);
  }
  const hasMore = root?.['hasMore'] === true || root?.['has_more'] === true;
  const totalRaw = root?.['total'];
  const total = typeof totalRaw === 'number' && Number.isFinite(totalRaw) ? Math.max(0, Math.trunc(totalRaw)) : undefined;
  return { sessions, total, hasMore };
}

export function parsePersonalAgentMessages(raw: Object | null | undefined): PersonalAgentMessage[] {
  const root = asObj(raw);
  const rawMessages = Array.isArray(root?.['messages']) ? (root?.['messages'] as Object[]) : [];
  const out: PersonalAgentMessage[] = [];
  for (const entry of rawMessages) {
    const obj = asObj(entry);
    if (!obj) continue;
    const blocks = Array.isArray(obj['blocks']) ? (obj['blocks'] as Object[]) : [];
    const lines: string[] = [];
    const attachments: PersonalAgentAttachment[] = [];
    for (const block of blocks) {
      const bo = asObj(block);
      if (!bo) continue;
      if (textVal(bo, 'type') === 'attachment') {
        // Drawn on its own, never as text: its name may be a whole path on the source's computer.
        const url = safePersonalAgentAttachmentUrl(textVal(bo, 'url'));
        attachments.push({ name: personalAgentAttachmentName(textVal(bo, 'name'), url), image: isPersonalAgentImageKind(textVal(bo, 'kind')), url });
        continue;
      }
      const text = textVal(bo, 'text') || textVal(bo, 'summary') || textVal(bo, 'name');
      if (text) lines.push(text);
    }
    out.push({
      externalId: textVal(obj, 'externalId', 'external_id'),
      role: textVal(obj, 'role'),
      model: textVal(obj, 'model'),
      plainText: lines.join('\n'),
      createTimeMs: numVal(obj, 'createTimeMs', 'create_time_ms'),
      attachments
    });
  }
  return out;
}

/**
 * Computes whether the Personal Agents group heading should be offered and its count,
 * matching `PersonalAgentEntryModel.swift` (`#16793` / `0eba2caef`).
 */
export function computePersonalAgentEntry(
  sources: readonly PersonalAgentSourceStatus[],
  page: PersonalAgentSessionsPage
): PersonalAgentEntrySummary {
  const configured = new Set<string>();
  for (const s of sources) {
    if (
      s.enabled &&
      !['missing', 'disabled', 'no_accounts'].includes(s.setup) &&
      s.accounts.length > 0
    ) {
      configured.add(s.source);
    }
  }
  if (configured.size === 0) {
    return { available: false, count: 0 };
  }
  const shown = page.sessions.filter((session: PersonalAgentSession) => configured.has(session.source)).length;
  if (shown <= 0) {
    return { available: false, count: 0 };
  }
  const count = page.hasMore && page.total !== undefined ? Math.max(page.total, shown) : shown;
  return { available: true, count };
}

/**
 * Group heading visibility gating (`0eba2caef`): ONLY when active filter is `all`,
 * search query is empty, AND configured personal agents count > 0.
 */
export function shouldShowPersonalAgentsHeading(
  quickFilter: string,
  searchQuery: string,
  personalAgentCount: number
): boolean {
  return quickFilter === 'all' && !searchQuery.trim() && personalAgentCount > 0;
}

export function personalAgentSessionPath(id: string): string {
  return '/api/v1/agents/sessions/' + encodeURIComponent(id);
}

export function filterPersonalAgentSessions(
  sessions: readonly PersonalAgentSession[],
  query: string
): PersonalAgentSession[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return sessions.slice();
  return sessions.filter((s: PersonalAgentSession) => {
    const title = (s.title || s.sessionKey).toLowerCase();
    const provider = s.provider.toLowerCase();
    const preview = s.previewText.toLowerCase();
    return title.includes(needle) || provider.includes(needle) || preview.includes(needle);
  });
}


export const PERSONAL_AGENT_PREFS_PATH = '/api/v1/agents/prefs';
export const PERSONAL_AGENT_ACCOUNTS_UI = 'accounts';

export interface PersonalAgentPrefsState {
  readonly pins: string[];
  readonly raw: Record<string, Object>;
}

export interface PersonalAgentExtensionUIPage {
  readonly extensionId: string;
  readonly uiId: string;
  readonly title: string;
}

export function escapePersonalAgentId(id: string): string {
  return encodeURIComponent(id).replace(/[!'()*]/g, (ch: string): string => {
    return '%' + ch.charCodeAt(0).toString(16).toUpperCase();
  });
}

export function personalAgentForwardLink(id: string): string {
  return 'persona://agents/' + escapePersonalAgentId(id);
}

export function personalAgentWebURL(hubBaseUrl: string, id: string): string {
  const trimmed = (hubBaseUrl || '').trim();
  if (!/^https?:\/\//i.test(trimmed)) return '';
  const withoutQuery = trimmed.split('#')[0].split('?')[0];
  const base = withoutQuery.endsWith('/') ? withoutQuery : withoutQuery + '/';
  return base + 'a/' + escapePersonalAgentId(id);
}

export function personalAgentAccountState(accountId: string): string {
  return JSON.stringify({ 'a': accountId, 'p': 'account' });
}

export function personalAgentProviderLabel(provider: string, fallbackOther: string = 'Other'): string {
  switch (provider) {
    case 'grok_bot': return 'Grok Bot';
    case 'muse': return 'Muse';
    case 'cue': return 'Cue';
    case 'dots': return 'Dots';
    case 'muse2api': return 'Muse';
    case 'claude_duet': return 'Claude Duet';
    case 'gemini_tasks': return 'Gemini';
    case 'gemini_app': return 'Gemini for Mac';
    case 'groq': return 'Groq';
    default: return provider || fallbackOther;
  }
}

export function personalAgentAccountOf(
  session: PersonalAgentSession,
  sources: readonly PersonalAgentSourceStatus[]
): PersonalAgentAccount | undefined {
  if (!session.accountId) return undefined;
  const source = sources.find((entry: PersonalAgentSourceStatus) => entry.source === session.source);
  return source?.accounts.find((acc: PersonalAgentAccount) => acc.accountId === session.accountId);
}

export function personalAgentExtensionIdOf(
  session: PersonalAgentSession,
  sources: readonly PersonalAgentSourceStatus[]
): string {
  const source = sources.find((entry: PersonalAgentSourceStatus) => entry.source === session.source);
  return source?.extension || '';
}

export function parsePersonalAgentPrefs(raw: Object | null | undefined): PersonalAgentPrefsState {
  const obj = asObj(raw);
  const copy: Record<string, Object> = {};
  if (obj) {
    const keys = Object.keys(obj);
    for (const k of keys) copy[k] = obj[k];
  }
  const pins: string[] = [];
  const seen = new Set<string>();
  const rawPins = obj && Array.isArray(obj['pins']) ? (obj['pins'] as Object[]) : [];
  for (const item of rawPins) {
    if (typeof item !== 'string') continue;
    const trimmed = item.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    pins.push(trimmed);
  }
  return { pins, raw: copy };
}

export function isPersonalAgentPinned(prefs: PersonalAgentPrefsState, id: string): boolean {
  return prefs.pins.includes(id);
}

export function isPersonalAgentPrefsUnsupportedStatus(status: number): boolean {
  return status === 404 || status === 405;
}

export function personalAgentPrefsLocalKey(hubId: string): string {
  const id = (hubId || '').trim();
  return id ? 'personal-agents-prefs:' + id : 'personal-agents-prefs';
}

export function sortPersonalAgentSessionsByPin(
  sessions: readonly PersonalAgentSession[],
  prefs: PersonalAgentPrefsState
): PersonalAgentSession[] {
  if (!prefs.pins.length || sessions.length <= 1) return sessions.slice();
  const pinned: PersonalAgentSession[] = [];
  const rest: PersonalAgentSession[] = [];
  for (const session of sessions) {
    if (isPersonalAgentPinned(prefs, session.id)) pinned.push(session);
    else rest.push(session);
  }
  return pinned.concat(rest);
}

export function togglePersonalAgentPin(prefs: PersonalAgentPrefsState, id: string): PersonalAgentPrefsState {
  const nextPins = prefs.pins.includes(id)
    ? prefs.pins.filter((entry: string) => entry !== id)
    : prefs.pins.concat([id]);
  const nextRaw: Record<string, Object> = {};
  const keys = Object.keys(prefs.raw);
  for (const k of keys) nextRaw[k] = prefs.raw[k];
  nextRaw['pins'] = nextPins;
  return { pins: nextPins, raw: nextRaw };
}

export function findPersonalAgentAccountsUIPage(
  contributions: Object | null | undefined,
  extensionId: string
): PersonalAgentExtensionUIPage | undefined {
  if (!extensionId) return undefined;
  let items: Object[] = [];
  if (Array.isArray(contributions)) {
    items = contributions as Object[];
  } else {
    const obj = asObj(contributions);
    if (obj && Array.isArray(obj['contributions'])) items = obj['contributions'] as Object[];
    else if (obj && Array.isArray(obj['items'])) items = obj['items'] as Object[];
    else if (obj && Array.isArray(obj['pages'])) items = obj['pages'] as Object[];
  }
  for (const rawItem of items) {
    const rec = asObj(rawItem);
    if (!rec) continue;
    const owner = textVal(rec, 'extension', 'plugin');
    const id = textVal(rec, 'id');
    const placement = textVal(rec, 'placement');
    const isPage = !placement || placement === 'plugin_page' || placement === 'extension_page';
    if (owner === extensionId && id === PERSONAL_AGENT_ACCOUNTS_UI && isPage) {
      return {
        extensionId,
        uiId: id,
        title: textVal(rec, 'title') || extensionId
      };
    }
  }
  return undefined;
}
