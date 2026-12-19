/**
 * Pure domain helpers for Native Mail OAuth / Account Management (`mail/accounts`,
 * `mail/oauth/{google,microsoft}`), Feishu Bot / Group Access (`bots/feishu/group-access`),
 * Lark Sync (`bots/feishu/sync`), and Feishu Doc Reader (`/api/v1/lark/raw/documents/*`).
 *
 * Zero ArkUI dependencies so host `node --test` suites can import directly.
 */

export interface MailAccountSummary {
  readonly id: string;
  readonly name: string;
  readonly email: string;
  readonly provider: string;
  readonly auth: string;
  readonly error: string;
}

export interface MailOAuthConfig {
  readonly configured: boolean;
  readonly client_id: string;
  readonly source: string;
  readonly redirect_uri: string;
}

export interface MailOAuthStart {
  readonly auth_url: string;
  readonly callback_scheme: string;
  readonly state: string;
}

export type FeishuGroupAccessMode = 'owner_only' | 'allowlist' | 'everyone_in_allowed_chats';

export interface FeishuGroupUser {
  readonly open_id: string;
  readonly name: string;
}

export interface FeishuGroupChat {
  readonly chat_id: string;
  readonly name: string;
}

export interface FeishuGuestToolOption {
  readonly name: string;
  readonly connector: string;
}

export interface FeishuGroupRequest {
  readonly open_id: string;
  readonly name: string;
  readonly chat_id: string;
  readonly chat_name: string;
  readonly at: number;
}

export interface FeishuGroupAccessPolicy {
  readonly mode: FeishuGroupAccessMode;
  readonly allowed_users: FeishuGroupUser[];
  readonly allowed_chats: FeishuGroupChat[];
  readonly blocked_users: FeishuGroupUser[];
  readonly blocked_chats: FeishuGroupChat[];
  readonly guest_tools: string[];
  readonly per_chat_hourly: number;
}

export interface FeishuGroupAccessState {
  readonly revision: number;
  readonly paired: boolean;
  readonly policy: FeishuGroupAccessPolicy;
  readonly available_tools: FeishuGuestToolOption[];
  readonly recent_requests: FeishuGroupRequest[];
}

export interface FeishuSyncAccount {
  readonly id: string;
  readonly label: string;
  readonly brand: string;
  readonly name: string;
}

export interface FeishuSyncBot {
  readonly bot_id: string;
  readonly label: string;
  readonly app_id: string;
  readonly domain: string;
  readonly role: string;
  readonly tier: string;
  readonly approval: string;
  readonly primary: boolean;
  readonly has_secret: boolean;
  readonly registering: boolean;
}

export interface FeishuSyncBinding {
  readonly key: string;
  readonly bot_id: string;
  readonly account_id: string;
  readonly label: string;
  readonly tier: string;
  readonly enabled: boolean;
  readonly health: string;
  readonly error: string;
  readonly last_run_at: string;
  readonly next_run_at: string;
  readonly last_messages: number;
  readonly last_docs: number;
  readonly running: boolean;
}

export interface FeishuSyncView {
  readonly available: boolean;
  readonly schedule_hour: number;
  readonly im_poll: boolean;
  readonly accounts: FeishuSyncAccount[];
  readonly bots: FeishuSyncBot[];
  readonly bindings: FeishuSyncBinding[];
}

export interface FeishuDocReadResult {
  readonly title: string;
  readonly markdown: string;
  readonly copyAllowed: boolean;
  readonly exportForbidden: boolean;
  readonly jsonFallbackText: string;
}

function asObj(raw: Object | undefined | null): Record<string, Object> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
  return raw as Record<string, Object>;
}

function asStr(obj: Record<string, Object>, key: string, fallback: string = ''): string {
  const value = obj[key];
  return typeof value === 'string' ? value : fallback;
}

function asBool(obj: Record<string, Object>, key: string, fallback: boolean = false): boolean {
  const value = obj[key];
  return typeof value === 'boolean' ? value : fallback;
}

function asInt(obj: Record<string, Object>, key: string, fallback: number = 0): number {
  const value = obj[key];
  return typeof value === 'number' && Number.isFinite(value) ? Math.trunc(value) : fallback;
}

function asRows(obj: Record<string, Object>, key: string): Record<string, Object>[] {
  const value = obj[key];
  if (!Array.isArray(value)) return [];
  const out: Record<string, Object>[] = [];
  for (const entry of value as Object[]) {
    if (entry && typeof entry === 'object' && !Array.isArray(entry)) out.push(entry as Record<string, Object>);
  }
  return out;
}

function managerQuerySuffix(managerId: string = ''): string {
  return managerId.trim() ? '?manager=' + encodeURIComponent(managerId.trim()) : '';
}

// ---------------------------------------------------------------------------
// 1. Mail Accounts & OAuth
// ---------------------------------------------------------------------------

export function mailAccountsPath(managerId: string = ''): string {
  return '/api/v1/mail/accounts' + managerQuerySuffix(managerId);
}

export function mailAccountPath(accountId: string, managerId: string = ''): string {
  return '/api/v1/mail/accounts/' + encodeURIComponent(accountId) + managerQuerySuffix(managerId);
}

export function mailGoogleOAuthConfigPath(managerId: string = ''): string {
  return '/api/v1/mail/oauth/google/config' + managerQuerySuffix(managerId);
}

export function mailGoogleOAuthStartPath(managerId: string = ''): string {
  return '/api/v1/mail/oauth/google/start' + managerQuerySuffix(managerId);
}

export function mailGoogleOAuthFinishPath(managerId: string = ''): string {
  return '/api/v1/mail/oauth/google/finish' + managerQuerySuffix(managerId);
}

export function mailMicrosoftOAuthConfigPath(managerId: string = ''): string {
  return '/api/v1/mail/oauth/microsoft/config' + managerQuerySuffix(managerId);
}

export function mailMicrosoftOAuthStartPath(managerId: string = ''): string {
  return '/api/v1/mail/oauth/microsoft/start' + managerQuerySuffix(managerId);
}

export function mailMicrosoftOAuthFinishPath(managerId: string = ''): string {
  return '/api/v1/mail/oauth/microsoft/finish' + managerQuerySuffix(managerId);
}

export function parseMailAccounts(raw: Record<string, Object>): MailAccountSummary[] {
  const out: MailAccountSummary[] = [];
  for (const row of asRows(asObj(raw), 'accounts')) {
    const id = asStr(row, 'id');
    if (!id) continue;
    out.push({
      id,
      name: asStr(row, 'name'),
      email: asStr(row, 'email'),
      provider: asStr(row, 'provider'),
      auth: asStr(row, 'auth'),
      error: asStr(row, 'error')
    });
  }
  return out;
}

export function parseMailOAuthConfig(raw: Record<string, Object>): MailOAuthConfig {
  const obj = asObj(raw);
  return {
    configured: asBool(obj, 'configured', false),
    client_id: asStr(obj, 'client_id'),
    source: asStr(obj, 'source'),
    redirect_uri: asStr(obj, 'redirect_uri')
  };
}

export function parseMailOAuthStart(raw: Record<string, Object>): MailOAuthStart {
  const obj = asObj(raw);
  return {
    auth_url: asStr(obj, 'auth_url'),
    callback_scheme: asStr(obj, 'callback_scheme'),
    state: asStr(obj, 'state')
  };
}

export function buildAddPasswordMailAccountBody(
  provider: 'gmail' | 'feishu' | 'imap',
  email: string,
  password: string,
  imapHost: string = '',
  imapPort: number = 993,
  smtpHost: string = '',
  smtpPort: number = 465
): Record<string, Object> {
  const cleanEmail = email.trim();
  const body: Record<string, Object> = {
    name: cleanEmail,
    email: cleanEmail,
    provider,
    auth: 'password',
    password
  };
  if (provider === 'gmail') {
    body['imap_host'] = 'imap.gmail.com';
    body['imap_port'] = 993;
    body['smtp_host'] = 'smtp.gmail.com';
    body['smtp_port'] = 465;
    body['smtp_security'] = 'tls';
  } else if (provider === 'imap') {
    if (imapHost.trim()) {
      body['imap_host'] = imapHost.trim();
      body['imap_port'] = imapPort > 0 ? imapPort : 993;
    }
    if (smtpHost.trim()) {
      body['smtp_host'] = smtpHost.trim();
      const sPort = smtpPort > 0 ? smtpPort : 465;
      body['smtp_port'] = sPort;
      body['smtp_security'] = sPort === 587 ? 'starttls' : 'tls';
    }
  }
  return body;
}

export function mailCodeGuideUrl(domainRaw: string): string {
  const d = domainRaw.trim().toLowerCase();
  if (d === 'qq.com' || d === 'foxmail.com' || d === 'vip.qq.com') return 'https://mail.qq.com';
  if (d === '163.com' || d === '126.com' || d === 'yeah.net') return 'https://mail.' + d;
  if (d === 'vip.163.com' || d === 'vip.126.com') return 'https://' + d;
  if (d === '188.com') return 'https://www.188.com';
  if (d === 'gmail.com' || d === 'googlemail.com') return 'https://myaccount.google.com/apppasswords';
  if (d === 'icloud.com' || d === 'me.com') return 'https://account.apple.com';
  return '';
}

export function parseOAuthCallbackUrl(callbackUrl: string): Record<string, string> {
  const out: Record<string, string> = {};
  const qIdx = callbackUrl.indexOf('?');
  if (qIdx < 0) return out;
  const query = callbackUrl.slice(qIdx + 1).split('#')[0];
  for (const pair of query.split('&')) {
    if (!pair) continue;
    const eq = pair.indexOf('=');
    const keyRaw = eq < 0 ? pair : pair.slice(0, eq);
    const valRaw = eq < 0 ? '' : pair.slice(eq + 1);
    try {
      const k = decodeURIComponent(keyRaw.replace(/\+/g, ' '));
      const v = decodeURIComponent(valRaw.replace(/\+/g, ' '));
      if (k) out[k] = v;
    } catch (_) {
      // skip malformed component
    }
  }
  return out;
}

// ---------------------------------------------------------------------------
// 2. Feishu Bot & Group Access & Lark Docs Reader
// ---------------------------------------------------------------------------

export function feishuGroupAccessPath(managerId: string = ''): string {
  return '/api/v1/bots/feishu/group-access' + managerQuerySuffix(managerId);
}

export function feishuSyncPath(managerId: string = ''): string {
  return '/api/v1/bots/feishu/sync' + managerQuerySuffix(managerId);
}

export function feishuSyncBindingRunPath(bindingKey: string, managerId: string = ''): string {
  return '/api/v1/bots/feishu/sync/bindings/' + encodeURIComponent(bindingKey) + '/run' + managerQuerySuffix(managerId);
}

export function formatFeishuSyncScheduleHour(hour: number): string {
  const clamped = Number.isFinite(hour) ? Math.max(0, Math.min(23, Math.trunc(hour))) : 0;
  return String(clamped).padStart(2, '0') + ':00';
}

export function parseFeishuSyncView(raw: Record<string, Object>): FeishuSyncView {
  const obj = asObj(raw);
  const accounts: FeishuSyncAccount[] = asRows(obj, 'accounts')
    .map((a): FeishuSyncAccount => ({
      id: asStr(a, 'id'),
      label: asStr(a, 'label'),
      brand: asStr(a, 'brand'),
      name: asStr(a, 'name')
    }))
    .filter((a: FeishuSyncAccount): boolean => !!a.id);
  const bots: FeishuSyncBot[] = asRows(obj, 'bots')
    .map((b): FeishuSyncBot => ({
      bot_id: asStr(b, 'bot_id'),
      label: asStr(b, 'label'),
      app_id: asStr(b, 'app_id'),
      domain: asStr(b, 'domain'),
      role: asStr(b, 'role'),
      tier: asStr(b, 'tier'),
      approval: asStr(b, 'approval'),
      primary: asBool(b, 'primary', false),
      has_secret: asBool(b, 'has_secret', false),
      registering: asBool(b, 'registering', false)
    }))
    .filter((b: FeishuSyncBot): boolean => !!b.bot_id);
  const bindings: FeishuSyncBinding[] = asRows(obj, 'bindings')
    .map((b): FeishuSyncBinding => ({
      key: asStr(b, 'key'),
      bot_id: asStr(b, 'bot_id'),
      account_id: asStr(b, 'account_id'),
      label: asStr(b, 'label'),
      tier: asStr(b, 'tier'),
      enabled: asBool(b, 'enabled', false),
      health: asStr(b, 'health'),
      error: asStr(b, 'error'),
      last_run_at: asStr(b, 'last_run_at'),
      next_run_at: asStr(b, 'next_run_at'),
      last_messages: asInt(b, 'last_messages', 0),
      last_docs: asInt(b, 'last_docs', 0),
      running: asBool(b, 'running', false)
    }))
    .filter((b: FeishuSyncBinding): boolean => !!b.key);
  return {
    available: asBool(obj, 'available', false),
    schedule_hour: Math.max(0, Math.min(23, asInt(obj, 'schedule_hour', 0))),
    im_poll: asBool(obj, 'im_poll', false),
    accounts,
    bots,
    bindings
  };
}

export function feishuDocReadPath(docUrl: string, format: 'markdown' | 'json' = 'markdown', managerId: string = ''): string {
  const base = '/api/v1/lark/raw/documents/read?url=' + encodeURIComponent(docUrl) + '&format=' + format;
  return managerId.trim() ? base + '&manager=' + encodeURIComponent(managerId.trim()) : base;
}

export function isFeishuDocUrl(rawUrl: string): boolean {
  const clean = rawUrl.trim();
  return /^https:\/\/[^\s/]*(?:feishu\.cn|larksuite\.com|larkoffice\.com)\/(?:docx|docs|wiki|sheets|base|bitable|file|board)\b/i.test(clean);
}

export function parseFeishuGroupAccess(raw: Record<string, Object>): FeishuGroupAccessState {
  const obj = asObj(raw);
  const pRaw = asObj(obj['policy']);
  const modeStr = asStr(pRaw, 'mode');
  const mode: FeishuGroupAccessMode = modeStr === 'allowlist' || modeStr === 'everyone_in_allowed_chats' ? modeStr : 'owner_only';
  const parseUsers = (key: string): FeishuGroupUser[] =>
    asRows(pRaw, key).map((u): FeishuGroupUser => ({ open_id: asStr(u, 'open_id'), name: asStr(u, 'name') }))
      .filter((u: FeishuGroupUser): boolean => !!u.open_id);
  const parseChats = (key: string): FeishuGroupChat[] =>
    asRows(pRaw, key).map((c): FeishuGroupChat => ({ chat_id: asStr(c, 'chat_id'), name: asStr(c, 'name') }))
      .filter((c: FeishuGroupChat): boolean => !!c.chat_id);
  const guestToolsRaw = pRaw['guest_tools'];
  const guestTools: string[] = Array.isArray(guestToolsRaw)
    ? (guestToolsRaw as Object[]).filter((v): v is string => typeof v === 'string')
    : [];
  return {
    revision: asInt(obj, 'revision', 0),
    paired: asBool(obj, 'paired', false),
    policy: {
      mode,
      allowed_users: parseUsers('allowed_users'),
      allowed_chats: parseChats('allowed_chats'),
      blocked_users: parseUsers('blocked_users'),
      blocked_chats: parseChats('blocked_chats'),
      guest_tools: guestTools,
      per_chat_hourly: Math.max(1, asInt(pRaw, 'per_chat_hourly', 20))
    },
    available_tools: asRows(obj, 'available_tools').map((t): FeishuGuestToolOption => ({
      name: asStr(t, 'name'),
      connector: asStr(t, 'connector')
    })).filter((t: FeishuGuestToolOption): boolean => !!t.name),
    recent_requests: asRows(obj, 'recent_requests').map((r): FeishuGroupRequest => ({
      open_id: asStr(r, 'open_id'),
      name: asStr(r, 'name'),
      chat_id: asStr(r, 'chat_id'),
      chat_name: asStr(r, 'chat_name'),
      at: asInt(r, 'at', 0)
    })).filter((r: FeishuGroupRequest): boolean => !!r.open_id && !!r.chat_id)
  };
}

export function buildFeishuGroupAccessPutBody(revision: number, policy: FeishuGroupAccessPolicy): Record<string, Object> {
  return {
    revision,
    policy: {
      mode: policy.mode,
      allowed_users: policy.allowed_users.map((u): Record<string, Object> =>
        u.name ? { open_id: u.open_id, name: u.name } : { open_id: u.open_id }) as Object,
      allowed_chats: policy.allowed_chats.map((c): Record<string, Object> =>
        c.name ? { chat_id: c.chat_id, name: c.name } : { chat_id: c.chat_id }) as Object,
      blocked_users: policy.blocked_users.map((u): Record<string, Object> =>
        u.name ? { open_id: u.open_id, name: u.name } : { open_id: u.open_id }) as Object,
      blocked_chats: policy.blocked_chats.map((c): Record<string, Object> =>
        c.name ? { chat_id: c.chat_id, name: c.name } : { chat_id: c.chat_id }) as Object,
      guest_tools: policy.guest_tools.slice() as Object,
      per_chat_hourly: policy.per_chat_hourly
    }
  };
}

export function extractFeishuDocPlainText(node: Object | undefined): string {
  if (!node || typeof node !== 'object') return '';
  if (Array.isArray(node)) {
    return (node as Object[]).map((item: Object): string => extractFeishuDocPlainText(item))
      .filter((s: string): boolean => !!s).join('\n');
  }
  const obj = asObj(node);
  const direct = asStr(obj, 'text');
  const children = extractFeishuDocPlainText(obj['children']);
  if (direct && children) return direct + children;
  return direct || children;
}
