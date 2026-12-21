/**
 * Pure TypeScript contract, validation, and draft-diff helpers for
 * `assistant.inbox_automation` (command sources & `run-script` automation,
 * `#32859` / `#34446`), mirroring `web/src/views/settings/inbox-automation/{types,validation,diff}.ts`.
 */

export const INBOX_AUTOMATION_PATH: string = '/api/v1/assistant/inbox-automation';
export const INBOX_AUTOMATION_CONFIG_KEY: string = 'assistant.inbox_automation';
export const INBOX_AUTOMATION_AUDIT_KEY: string = 'assistant.inbox_automation_audit';

export const INBOX_AUTOMATION_MIN_INTERVAL_SECONDS: number = 60;
export const INBOX_AUTOMATION_MAX_INTERVAL_SECONDS: number = 86400;
export const INBOX_AUTOMATION_DEFAULT_INTERVAL_SECONDS: number = 300;
export const INBOX_AUTOMATION_MIN_TIMEOUT_SECONDS: number = 1;
export const INBOX_AUTOMATION_MAX_TIMEOUT_SECONDS: number = 300;
export const INBOX_AUTOMATION_DEFAULT_TIMEOUT_SECONDS: number = 30;
export const INBOX_AUTOMATION_MAX_COMMAND_ARGS: number = 32;
export const INBOX_AUTOMATION_MAX_ARG_LENGTH: number = 4096;
export const INBOX_AUTOMATION_MAX_PATH_LENGTH: number = 1024;
export const INBOX_AUTOMATION_MAX_OUTPUT_BYTES: number = 256 * 1024;
export const INBOX_AUTOMATION_MAX_AUDIT_ENTRIES: number = 200;
export const INBOX_AUTOMATION_MAX_SOURCES: number = 32;
export const INBOX_AUTOMATION_MAX_SCRIPTS: number = 32;
export const INBOX_AUTOMATION_MAX_RULES: number = 128;

export const INBOX_AUTOMATION_TAG_KEYS: readonly string[] = ['repo', 'chat', 'sender'];
export const INBOX_AUTOMATION_FORMATS: readonly string[] = ['jsonl', 'lines'];
export const INBOX_AUTOMATION_TIERS: readonly string[] = ['action', 'fyi', 'noise'];
export const INBOX_AUTOMATION_RULE_SOURCES: readonly string[] = ['command', 'github', 'lark', 'mail'];

const SHELL_META_REGEX: RegExp = /[;&|`$<>\\\n\r]/;
const CONTROL_CHAR_REGEX: RegExp = /[\u0000-\u001F\u007F]/;
// SHELL_META_REGEX already rejects backslash separators.
const DOT_DOT_SEGMENT_REGEX: RegExp = /(^|\/)\.\.(\/|$)/;
const ID_PATTERN_REGEX: RegExp = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$/;

export interface InboxAutomationTag {
  key: string;
  value: string;
  name?: string;
}

export interface InboxCommandSource {
  id: string;
  name: string;
  enabled: boolean;
  command: string;
  args: string[];
  interval_seconds: number;
  timeout_seconds: number;
  format: string;
  tier: string;
  tags: InboxAutomationTag[];
}

export interface InboxWhitelistedScript {
  id: string;
  name: string;
  enabled: boolean;
  path: string;
  args: string[];
  timeout_seconds: number;
}

export interface InboxAutomationRule {
  id: string;
  name: string;
  source: string;
  tag: string;
  value: string;
  script_id: string;
}

export interface InboxAutomationConfig {
  enabled: boolean;
  sources: InboxCommandSource[];
  scripts: InboxWhitelistedScript[];
  rules: InboxAutomationRule[];
}

export interface InboxAutomationAuditEntry {
  id: string;
  at: string;
  kind: string;
  ref_id: string;
  ref_name: string;
  item_id: string;
  rule_id: string;
  rule_name: string;
  item_title: string;
  ok: boolean;
  exit_code?: number;
  verdict: string;
  truncated: boolean;
  timed_out: boolean;
  duration_ms?: number;
  detail: string;
}

export interface InboxAutomationDiff {
  kind: 'add' | 'remove' | 'modify';
  entity: 'enabled' | 'source' | 'script' | 'rule';
  id: string;
  label: string;
}

export interface InboxAutomationValidationProblem {
  readonly key: string;
  readonly entity: 'config' | 'source' | 'script' | 'rule';
  readonly id: string;
}

export interface InboxAutomationParseResult {
  readonly ok: boolean;
  readonly config: InboxAutomationConfig;
  readonly error: string;
}

export type InboxAutomationReceiptKind = 'pending' | 'approved' | 'applied' | 'unchanged' | 'declined' | 'failed' | 'invalid';

export interface InboxAutomationReceipt {
  readonly kind: InboxAutomationReceiptKind;
  readonly approvalId: string;
}

export function emptyInboxAutomationConfig(): InboxAutomationConfig {
  return {
    enabled: false,
    sources: [],
    scripts: [],
    rules: []
  };
}

function asStringArray(raw: Object | undefined): string[] {
  if (!Array.isArray(raw)) return [];
  const out: string[] = [];
  const list = raw as Object[];
  for (let i = 0; i < list.length; i++) {
    if (typeof list[i] === 'string') out.push(list[i] as string);
  }
  return out;
}

function parseTag(raw: Object | undefined): InboxAutomationTag | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  const key = typeof rec['key'] === 'string' ? (rec['key'] as string) : '';
  const value = typeof rec['value'] === 'string' ? (rec['value'] as string) : '';
  const name = typeof rec['name'] === 'string' ? (rec['name'] as string) : undefined;
  if (name !== undefined) {
    return { key, value, name };
  }
  return { key, value };
}

function parseSource(raw: Object | undefined): InboxCommandSource | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  const tags: InboxAutomationTag[] = [];
  if (Array.isArray(rec['tags'])) {
    const rawTags = rec['tags'] as Object[];
    for (let i = 0; i < rawTags.length; i++) {
      const parsed = parseTag(rawTags[i]);
      if (parsed) tags.push(parsed);
    }
  }
  return {
    id: typeof rec['id'] === 'string' ? (rec['id'] as string) : '',
    name: typeof rec['name'] === 'string' ? (rec['name'] as string) : '',
    enabled: rec['enabled'] === true,
    command: typeof rec['command'] === 'string' ? (rec['command'] as string) : '',
    args: asStringArray(rec['args']),
    interval_seconds: typeof rec['interval_seconds'] === 'number'
      ? (rec['interval_seconds'] as number)
      : INBOX_AUTOMATION_DEFAULT_INTERVAL_SECONDS,
    timeout_seconds: typeof rec['timeout_seconds'] === 'number'
      ? (rec['timeout_seconds'] as number)
      : INBOX_AUTOMATION_DEFAULT_TIMEOUT_SECONDS,
    format: typeof rec['format'] === 'string' ? (rec['format'] as string) : 'jsonl',
    tier: typeof rec['tier'] === 'string' ? (rec['tier'] as string) : 'fyi',
    tags
  };
}

function parseScript(raw: Object | undefined): InboxWhitelistedScript | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  return {
    id: typeof rec['id'] === 'string' ? (rec['id'] as string) : '',
    name: typeof rec['name'] === 'string' ? (rec['name'] as string) : '',
    enabled: rec['enabled'] === true,
    path: typeof rec['path'] === 'string' ? (rec['path'] as string) : '',
    args: asStringArray(rec['args']),
    timeout_seconds: typeof rec['timeout_seconds'] === 'number'
      ? (rec['timeout_seconds'] as number)
      : INBOX_AUTOMATION_DEFAULT_TIMEOUT_SECONDS
  };
}

function parseRule(raw: Object | undefined): InboxAutomationRule | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  return {
    id: typeof rec['id'] === 'string' ? (rec['id'] as string) : '',
    name: typeof rec['name'] === 'string' ? (rec['name'] as string) : '',
    source: typeof rec['source'] === 'string' ? (rec['source'] as string) : 'command',
    tag: typeof rec['tag'] === 'string' ? (rec['tag'] as string) : 'repo',
    value: typeof rec['value'] === 'string' ? (rec['value'] as string) : '',
    script_id: typeof rec['script_id'] === 'string' ? (rec['script_id'] as string) : ''
  };
}

export function cloneInboxAutomationConfig(config: InboxAutomationConfig): InboxAutomationConfig {
  const sources: InboxCommandSource[] = [];
  for (let i = 0; i < config.sources.length; i++) {
    const s = config.sources[i];
    const tags: InboxAutomationTag[] = [];
    for (let j = 0; j < s.tags.length; j++) {
      const t = s.tags[j];
      tags.push(t.name !== undefined ? { key: t.key, value: t.value, name: t.name } : { key: t.key, value: t.value });
    }
    sources.push({
      id: s.id,
      name: s.name,
      enabled: s.enabled,
      command: s.command,
      args: s.args.slice(),
      interval_seconds: s.interval_seconds,
      timeout_seconds: s.timeout_seconds,
      format: s.format,
      tier: s.tier,
      tags
    });
  }
  const scripts: InboxWhitelistedScript[] = [];
  for (let i = 0; i < config.scripts.length; i++) {
    const sc = config.scripts[i];
    scripts.push({
      id: sc.id,
      name: sc.name,
      enabled: sc.enabled,
      path: sc.path,
      args: sc.args.slice(),
      timeout_seconds: sc.timeout_seconds
    });
  }
  const rules: InboxAutomationRule[] = [];
  for (let i = 0; i < config.rules.length; i++) {
    const r = config.rules[i];
    rules.push({
      id: r.id,
      name: r.name,
      source: r.source,
      tag: r.tag,
      value: r.value,
      script_id: r.script_id
    });
  }
  return {
    enabled: config.enabled,
    sources,
    scripts,
    rules
  };
}

function unwrapJson(raw: Object | undefined): Object | undefined {
  if (raw === undefined || raw === null) return undefined;
  if (typeof raw === 'string') {
    const trimmed = raw.trim();
    if (!trimmed) return undefined;
    try {
      return JSON.parse(trimmed) as Object;
    } catch (_) {
      return undefined;
    }
  }
  return raw;
}

export function normalizeInboxAutomationConfig(config: InboxAutomationConfig): InboxAutomationConfig {
  const sources: InboxCommandSource[] = [];
  for (let i = 0; i < config.sources.length; i++) {
    const s = config.sources[i];
    const tags: InboxAutomationTag[] = [];
    for (let j = 0; j < s.tags.length; j++) {
      const t = s.tags[j];
      const key = t.key;
      const value = t.value;
      const trimmedName = t.name !== undefined ? t.name.trim() : '';
      if (trimmedName) {
        tags.push({ key, value, name: trimmedName });
      } else {
        tags.push({ key, value });
      }
    }
    // Preserve executable paths, IDs, and positional argument vectors verbatim.
    sources.push({
      id: s.id,
      name: (s.name || '').trim(),
      enabled: s.enabled === true,
      command: s.command,
      args: s.args.slice(),
      interval_seconds: s.interval_seconds,
      timeout_seconds: s.timeout_seconds,
      format: s.format,
      tier: s.tier,
      tags
    });
  }
  const scripts: InboxWhitelistedScript[] = [];
  for (let i = 0; i < config.scripts.length; i++) {
    const sc = config.scripts[i];
    scripts.push({
      id: sc.id,
      name: (sc.name || '').trim(),
      enabled: sc.enabled === true,
      path: sc.path,
      args: sc.args.slice(),
      timeout_seconds: sc.timeout_seconds
    });
  }
  const rules: InboxAutomationRule[] = [];
  for (let i = 0; i < config.rules.length; i++) {
    const r = config.rules[i];
    rules.push({
      id: r.id,
      name: (r.name || '').trim(),
      source: r.source,
      tag: r.tag,
      value: r.value,
      script_id: r.script_id
    });
  }
  return {
    enabled: config.enabled === true,
    sources,
    scripts,
    rules
  };
}

export type InboxAutomationReceiptMode = 'post' | 'poll';

export function parseInboxAutomationReceipt(
  raw: Record<string, Object> | undefined,
  mode: InboxAutomationReceiptMode = 'post'
): InboxAutomationReceipt {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
    return { kind: 'invalid', approvalId: '' };
  }
  const status = typeof raw['status'] === 'string' ? (raw['status'] as string).trim() : '';
  const approvalId = typeof raw['approval_id'] === 'string' ? (raw['approval_id'] as string).trim() : '';
  if (mode === 'post') {
    if (status === 'unchanged') return { kind: 'unchanged', approvalId: '' };
    if (status === 'pending') {
      return approvalId ? { kind: 'pending', approvalId } : { kind: 'invalid', approvalId: '' };
    }
    if (status === 'declined') return { kind: 'declined', approvalId };
    if (status === 'failed') return { kind: 'failed', approvalId };
    return { kind: 'invalid', approvalId: '' };
  }
  // mode === 'poll': GET /assistant/inbox-automation?approval=<id> returns pending | approved | declined | failed.
  if (status === 'pending') return { kind: 'pending', approvalId };
  if (status === 'approved') return { kind: 'approved', approvalId };
  if (status === 'declined') return { kind: 'declined', approvalId };
  if (status === 'failed') return { kind: 'failed', approvalId };
  return { kind: 'invalid', approvalId: '' };
}

function isStrictInt(value: Object | undefined): boolean {
  return typeof value === 'number' && Number.isFinite(value as number) && Number.isInteger(value as number);
}

function parseStrictStringArray(raw: Object | undefined): string[] | null {
  if (raw === undefined || raw === null) return [];
  if (!Array.isArray(raw)) return null;
  const list = raw as Object[];
  if (list.length > INBOX_AUTOMATION_MAX_COMMAND_ARGS) return null;
  const out: string[] = [];
  for (let i = 0; i < list.length; i++) {
    if (typeof list[i] !== 'string') return null;
    const item = list[i] as string;
    if (item.length > INBOX_AUTOMATION_MAX_ARG_LENGTH || item.indexOf('\u0000') >= 0) return null;
    out.push(item);
  }
  return out;
}

function parseStrictTag(raw: Object | undefined): InboxAutomationTag | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  if (typeof rec['key'] !== 'string' || typeof rec['value'] !== 'string') return null;
  if (rec['name'] !== undefined && typeof rec['name'] !== 'string') return null;
  const key = rec['key'] as string;
  const value = rec['value'] as string;
  if (!INBOX_AUTOMATION_TAG_KEYS.includes(key) || !value.trim()) return null;
  if (typeof rec['name'] === 'string') {
    return { key, value, name: rec['name'] as string };
  }
  return { key, value };
}

function parseStrictSource(raw: Object | undefined): InboxCommandSource | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  if (typeof rec['id'] !== 'string' || validateId(rec['id'] as string) !== '' ||
    INBOX_AUTOMATION_RULE_SOURCES.includes(rec['id'] as string)) return null;
  if (typeof rec['command'] !== 'string' || validateAbsPath(rec['command'] as string) !== '') return null;
  if (rec['name'] !== undefined && typeof rec['name'] !== 'string') return null;
  if (rec['enabled'] !== undefined && typeof rec['enabled'] !== 'boolean') return null;
  if (rec['format'] !== undefined && (typeof rec['format'] !== 'string' || !INBOX_AUTOMATION_FORMATS.includes(rec['format'] as string))) return null;
  if (rec['tier'] !== undefined && (typeof rec['tier'] !== 'string' || !INBOX_AUTOMATION_TIERS.includes(rec['tier'] as string))) return null;
  if (!isStrictInt(rec['interval_seconds'])) return null;
  const interval = rec['interval_seconds'] as number;
  if (interval < INBOX_AUTOMATION_MIN_INTERVAL_SECONDS || interval > INBOX_AUTOMATION_MAX_INTERVAL_SECONDS) return null;
  if (rec['timeout_seconds'] !== undefined) {
    if (!isStrictInt(rec['timeout_seconds'])) return null;
    const timeout = rec['timeout_seconds'] as number;
    if (timeout < INBOX_AUTOMATION_MIN_TIMEOUT_SECONDS || timeout > INBOX_AUTOMATION_MAX_TIMEOUT_SECONDS) return null;
  }
  const args = parseStrictStringArray(rec['args']);
  if (!args) return null;
  const tags: InboxAutomationTag[] = [];
  if (rec['tags'] !== undefined && rec['tags'] !== null) {
    if (!Array.isArray(rec['tags'])) return null;
    const rawTags = rec['tags'] as Object[];
    for (let i = 0; i < rawTags.length; i++) {
      const tag = parseStrictTag(rawTags[i]);
      if (!tag) return null;
      tags.push(tag);
    }
  }
  return {
    id: rec['id'] as string,
    name: typeof rec['name'] === 'string' ? (rec['name'] as string) : '',
    enabled: rec['enabled'] === true,
    command: rec['command'] as string,
    args,
    interval_seconds: interval,
    timeout_seconds: rec['timeout_seconds'] !== undefined
      ? (rec['timeout_seconds'] as number)
      : INBOX_AUTOMATION_DEFAULT_TIMEOUT_SECONDS,
    format: typeof rec['format'] === 'string' ? (rec['format'] as string) : 'lines',
    tier: typeof rec['tier'] === 'string' ? (rec['tier'] as string) : 'action',
    tags
  };
}

function parseStrictScript(raw: Object | undefined): InboxWhitelistedScript | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  if (typeof rec['id'] !== 'string' || validateId(rec['id'] as string) !== '') return null;
  if (typeof rec['path'] !== 'string' || validateAbsPath(rec['path'] as string) !== '') return null;
  if (rec['name'] !== undefined && typeof rec['name'] !== 'string') return null;
  if (rec['enabled'] !== undefined && typeof rec['enabled'] !== 'boolean') return null;
  if (rec['timeout_seconds'] !== undefined) {
    if (!isStrictInt(rec['timeout_seconds'])) return null;
    const timeout = rec['timeout_seconds'] as number;
    if (timeout < INBOX_AUTOMATION_MIN_TIMEOUT_SECONDS || timeout > INBOX_AUTOMATION_MAX_TIMEOUT_SECONDS) return null;
  }
  const args = parseStrictStringArray(rec['args']);
  if (!args) return null;
  return {
    id: rec['id'] as string,
    name: typeof rec['name'] === 'string' ? (rec['name'] as string) : '',
    enabled: rec['enabled'] === true,
    path: rec['path'] as string,
    args,
    timeout_seconds: rec['timeout_seconds'] !== undefined
      ? (rec['timeout_seconds'] as number)
      : INBOX_AUTOMATION_DEFAULT_TIMEOUT_SECONDS
  };
}

function parseStrictRule(raw: Object | undefined): InboxAutomationRule | null {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  const rec = raw as Record<string, Object>;
  if (typeof rec['id'] !== 'string' || validateId(rec['id'] as string) !== '') return null;
  // Match Hub config.go:200 verbatim: persisted rule sources only require non-empty trimmed text.
  if (typeof rec['source'] !== 'string' || !(rec['source'] as string).trim()) return null;
  if (typeof rec['tag'] !== 'string' || !INBOX_AUTOMATION_TAG_KEYS.includes(rec['tag'] as string)) return null;
  if (typeof rec['value'] !== 'string' || !(rec['value'] as string).trim()) return null;
  if (typeof rec['script_id'] !== 'string' || !(rec['script_id'] as string).trim()) return null;
  if (rec['name'] !== undefined && typeof rec['name'] !== 'string') return null;
  return {
    id: rec['id'] as string,
    name: typeof rec['name'] === 'string' ? (rec['name'] as string) : '',
    source: rec['source'] as string,
    tag: rec['tag'] as string,
    value: rec['value'] as string,
    script_id: rec['script_id'] as string
  };
}

export function parseInboxAutomationConfigStrict(raw: Object | undefined): InboxAutomationParseResult {
  const value = unwrapJson(raw);
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
  }
  const rec = value as Record<string, Object>;
  if (typeof rec['enabled'] !== 'boolean') {
    return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
  }
  const rawSources = rec['sources'];
  if (rawSources !== undefined && rawSources !== null && !Array.isArray(rawSources)) {
    return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
  }
  const rawScripts = rec['scripts'];
  if (rawScripts !== undefined && rawScripts !== null && !Array.isArray(rawScripts)) {
    return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
  }
  const rawRules = rec['rules'];
  if (rawRules !== undefined && rawRules !== null && !Array.isArray(rawRules)) {
    return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
  }
  const sources: InboxCommandSource[] = [];
  const sourceIds = new Set<string>();
  if (Array.isArray(rawSources)) {
    const list = rawSources as Object[];
    if (list.length > INBOX_AUTOMATION_MAX_SOURCES) return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
    for (let i = 0; i < list.length; i++) {
      const parsed = parseStrictSource(list[i]);
      if (!parsed || sourceIds.has(parsed.id)) return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
      sourceIds.add(parsed.id);
      sources.push(parsed);
    }
  }
  const scripts: InboxWhitelistedScript[] = [];
  const scriptIds = new Set<string>();
  if (Array.isArray(rawScripts)) {
    const list = rawScripts as Object[];
    if (list.length > INBOX_AUTOMATION_MAX_SCRIPTS) return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
    for (let i = 0; i < list.length; i++) {
      const parsed = parseStrictScript(list[i]);
      if (!parsed || scriptIds.has(parsed.id)) return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
      scriptIds.add(parsed.id);
      scripts.push(parsed);
    }
  }
  const rules: InboxAutomationRule[] = [];
  const ruleIds = new Set<string>();
  if (Array.isArray(rawRules)) {
    const list = rawRules as Object[];
    if (list.length > INBOX_AUTOMATION_MAX_RULES) return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
    for (let i = 0; i < list.length; i++) {
      const parsed = parseStrictRule(list[i]);
      if (!parsed || ruleIds.has(parsed.id) || !scriptIds.has(parsed.script_id)) {
        return { ok: false, config: emptyInboxAutomationConfig(), error: 'config_invalid' };
      }
      ruleIds.add(parsed.id);
      rules.push(parsed);
    }
  }
  return {
    ok: true,
    config: {
      enabled: rec['enabled'] === true,
      sources,
      scripts,
      rules
    },
    error: ''
  };
}

export function parseInboxAutomationConfig(raw: Object | undefined): InboxAutomationConfig {
  const strict = parseInboxAutomationConfigStrict(raw);
  if (strict.ok) return strict.config;
  const value = unwrapJson(raw);
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return emptyInboxAutomationConfig();
  }
  const rec = value as Record<string, Object>;
  const sources: InboxCommandSource[] = [];
  if (Array.isArray(rec['sources'])) {
    const rawSources = rec['sources'] as Object[];
    for (let i = 0; i < rawSources.length; i++) {
      const item = rawSources[i];
      if (!item || typeof item !== 'object' || Array.isArray(item)) continue;
      const parsed = parseSource(item);
      if (parsed) sources.push(parsed);
    }
  }
  const scripts: InboxWhitelistedScript[] = [];
  if (Array.isArray(rec['scripts'])) {
    const rawScripts = rec['scripts'] as Object[];
    for (let i = 0; i < rawScripts.length; i++) {
      const item = rawScripts[i];
      if (!item || typeof item !== 'object' || Array.isArray(item)) continue;
      const parsed = parseScript(item);
      if (parsed) scripts.push(parsed);
    }
  }
  const rules: InboxAutomationRule[] = [];
  if (Array.isArray(rec['rules'])) {
    const rawRules = rec['rules'] as Object[];
    for (let i = 0; i < rawRules.length; i++) {
      const item = rawRules[i];
      if (!item || typeof item !== 'object' || Array.isArray(item)) continue;
      const parsed = parseRule(item);
      if (parsed) rules.push(parsed);
    }
  }
  return {
    enabled: rec['enabled'] === true,
    sources,
    scripts,
    rules
  };
}

export function parseInboxAutomationAudit(raw: Object | undefined): InboxAutomationAuditEntry[] {
  const value = unwrapJson(raw);
  if (!value || typeof value !== 'object') return [];
  let list: Object[] = [];
  if (Array.isArray(value)) {
    list = value as Object[];
  } else {
    const rec = value as Record<string, Object>;
    if (Array.isArray(rec['entries'])) {
      list = rec['entries'] as Object[];
    }
  }
  const out: InboxAutomationAuditEntry[] = [];
  const seenIds = new Set<string>();
  for (let i = 0; i < list.length && out.length < INBOX_AUTOMATION_MAX_AUDIT_ENTRIES; i++) {
    const item = list[i];
    if (!item || typeof item !== 'object' || Array.isArray(item)) continue;
    const rec = item as Record<string, Object>;
    const rawId = typeof rec['id'] === 'string' && (rec['id'] as string).trim()
      ? (rec['id'] as string).trim()
      : '__idx_' + String(i);
    let id = rawId;
    let n = i;
    while (seenIds.has(id)) {
      id = rawId + ':' + String(n++);
    }
    seenIds.add(id);
    out.push({
      id,
      at: typeof rec['at'] === 'string' ? (rec['at'] as string) : '',
      kind: typeof rec['kind'] === 'string' ? (rec['kind'] as string) : '',
      ref_id: typeof rec['ref_id'] === 'string' ? (rec['ref_id'] as string) : '',
      ref_name: typeof rec['ref_name'] === 'string' ? (rec['ref_name'] as string) : '',
      item_id: typeof rec['item_id'] === 'string' ? (rec['item_id'] as string) : '',
      rule_id: typeof rec['rule_id'] === 'string' ? (rec['rule_id'] as string) : '',
      rule_name: typeof rec['rule_name'] === 'string' ? (rec['rule_name'] as string) : '',
      item_title: typeof rec['item_title'] === 'string' ? (rec['item_title'] as string) : '',
      ok: rec['ok'] === true,
      exit_code: typeof rec['exit_code'] === 'number' ? (rec['exit_code'] as number) : undefined,
      verdict: typeof rec['verdict'] === 'string' ? (rec['verdict'] as string) : '',
      truncated: rec['truncated'] === true,
      timed_out: rec['timed_out'] === true,
      duration_ms: typeof rec['duration_ms'] === 'number' ? (rec['duration_ms'] as number) : undefined,
      detail: typeof rec['detail'] === 'string' ? (rec['detail'] as string) : ''
    });
  }
  return out;
}

export function validateAbsPath(value: string): string {
  const raw = value || '';
  if (CONTROL_CHAR_REGEX.test(raw)) return 'path_invalid_char';
  const p = raw.trim();
  if (!p) return 'path_required';
  if (p !== raw) return 'path_invalid_char';
  if (p.length > INBOX_AUTOMATION_MAX_PATH_LENGTH) return 'path_too_long';
  if (!p.startsWith('/')) return 'path_must_be_absolute';
  if (DOT_DOT_SEGMENT_REGEX.test(p)) return 'path_invalid_char';
  if (SHELL_META_REGEX.test(p)) return 'path_shell_meta';
  return '';
}

export function validateInterval(value: number): string {
  if (!Number.isInteger(value) || value < INBOX_AUTOMATION_MIN_INTERVAL_SECONDS || value > INBOX_AUTOMATION_MAX_INTERVAL_SECONDS) {
    return 'interval_range';
  }
  return '';
}

export function validateTimeout(value: number): string {
  if (!Number.isInteger(value) || value < INBOX_AUTOMATION_MIN_TIMEOUT_SECONDS || value > INBOX_AUTOMATION_MAX_TIMEOUT_SECONDS) {
    return 'timeout_range';
  }
  return '';
}

export function validateArgs(args: readonly string[]): string {
  if (args.length > INBOX_AUTOMATION_MAX_COMMAND_ARGS) return 'args_max';
  for (let i = 0; i < args.length; i++) {
    const a = args[i];
    if (a.length > INBOX_AUTOMATION_MAX_ARG_LENGTH || a.includes('\u0000')) return 'arg_invalid';
  }
  return '';
}

export function validateId(id: string): string {
  const raw = id || '';
  if (CONTROL_CHAR_REGEX.test(raw)) return 'id_pattern';
  const v = raw.trim();
  if (!v) return 'id_required';
  if (v !== raw) return 'id_pattern';
  if (!ID_PATTERN_REGEX.test(v)) return 'id_pattern';
  return '';
}

export function validateCommandSource(source: InboxCommandSource): string {
  const idErr = validateId(source.id);
  if (idErr) return idErr;
  const pathErr = validateAbsPath(source.command);
  if (pathErr) return pathErr;
  const intervalErr = validateInterval(source.interval_seconds);
  if (intervalErr) return intervalErr;
  const timeoutErr = validateTimeout(source.timeout_seconds);
  if (timeoutErr) return timeoutErr;
  if (!INBOX_AUTOMATION_FORMATS.includes(source.format)) return 'format_invalid';
  if (!INBOX_AUTOMATION_TIERS.includes(source.tier)) return 'tier_invalid';
  const argsErr = validateArgs(source.args);
  if (argsErr) return argsErr;
  for (let i = 0; i < source.tags.length; i++) {
    const tag = source.tags[i];
    if (!INBOX_AUTOMATION_TAG_KEYS.includes(tag.key) || !tag.value.trim()) {
      return 'tag_invalid';
    }
  }
  return '';
}

export function validateWhitelistedScript(script: InboxWhitelistedScript): string {
  const idErr = validateId(script.id);
  if (idErr) return idErr;
  const pathErr = validateAbsPath(script.path);
  if (pathErr) return pathErr;
  const timeoutErr = validateTimeout(script.timeout_seconds);
  if (timeoutErr) return timeoutErr;
  return validateArgs(script.args);
}

export function validateAutomationRule(
  rule: InboxAutomationRule,
  scriptIds: Set<string>,
  sourceIds?: Set<string>,
  restrictRuleSource: boolean = false
): string {
  const idErr = validateId(rule.id);
  if (idErr) return idErr;
  if (!rule.source.trim()) return 'source_required';
  if (restrictRuleSource) {
    if (rule.source !== rule.source.trim() || CONTROL_CHAR_REGEX.test(rule.source)) {
      return 'source_invalid';
    }
    if (!INBOX_AUTOMATION_RULE_SOURCES.includes(rule.source) && (!sourceIds || !sourceIds.has(rule.source))) {
      return 'source_invalid';
    }
  }
  if (!INBOX_AUTOMATION_TAG_KEYS.includes(rule.tag)) return 'tag_invalid';
  if (!rule.value.trim()) return 'value_required';
  if (!scriptIds.has(rule.script_id)) return 'script_unknown';
  return '';
}

export function validateInboxAutomationConfigDetailed(config: InboxAutomationConfig): InboxAutomationValidationProblem[] {
  const problems: InboxAutomationValidationProblem[] = [];
  if (config.sources.length > INBOX_AUTOMATION_MAX_SOURCES) {
    problems.push({ key: 'too_many_sources', entity: 'config', id: '' });
  }
  if (config.scripts.length > INBOX_AUTOMATION_MAX_SCRIPTS) {
    problems.push({ key: 'too_many_scripts', entity: 'config', id: '' });
  }
  if (config.rules.length > INBOX_AUTOMATION_MAX_RULES) {
    problems.push({ key: 'too_many_rules', entity: 'config', id: '' });
  }

  const sourceIds = new Set<string>();
  for (let i = 0; i < config.sources.length; i++) {
    const s = config.sources[i];
    const sid = s.id || '';
    if (!sid.trim()) {
      problems.push({ key: 'id_required', entity: 'source', id: '?' });
      continue;
    }
    if (INBOX_AUTOMATION_RULE_SOURCES.includes(sid)) {
      problems.push({ key: 'id_reserved', entity: 'source', id: sid });
      continue;
    }
    if (sourceIds.has(sid)) {
      problems.push({ key: 'duplicate_id', entity: 'source', id: sid });
      continue;
    }
    sourceIds.add(sid);
    const err = validateCommandSource(s);
    if (err) problems.push({ key: err, entity: 'source', id: sid });
  }

  const scriptIds = new Set<string>();
  for (let i = 0; i < config.scripts.length; i++) {
    const sc = config.scripts[i];
    const scid = sc.id || '';
    if (!scid.trim()) {
      problems.push({ key: 'id_required', entity: 'script', id: '?' });
      continue;
    }
    if (scriptIds.has(scid)) {
      problems.push({ key: 'duplicate_id', entity: 'script', id: scid });
      continue;
    }
    scriptIds.add(scid);
    const err = validateWhitelistedScript(sc);
    if (err) problems.push({ key: err, entity: 'script', id: scid });
  }

  const ruleIds = new Set<string>();
  for (let i = 0; i < config.rules.length; i++) {
    const r = config.rules[i];
    const rid = r.id || '';
    if (!rid.trim()) {
      problems.push({ key: 'id_required', entity: 'rule', id: '?' });
      continue;
    }
    if (ruleIds.has(rid)) {
      problems.push({ key: 'duplicate_id', entity: 'rule', id: rid });
      continue;
    }
    ruleIds.add(rid);
    const err = validateAutomationRule(r, scriptIds, sourceIds);
    if (err) problems.push({ key: err, entity: 'rule', id: rid });
  }
  return problems;
}

export function validateInboxAutomationConfig(config: InboxAutomationConfig): string[] {
  const detailed = validateInboxAutomationConfigDetailed(config);
  const out: string[] = [];
  for (let i = 0; i < detailed.length; i++) {
    const p = detailed[i];
    if (p.entity === 'config') {
      out.push(p.key);
    } else if (p.key === 'duplicate_id') {
      out.push(p.entity + '_duplicate:' + p.id);
    } else {
      out.push(p.entity + ':' + p.id + ':' + p.key);
    }
  }
  return out;
}

export function referencedScriptIds(rules: readonly InboxAutomationRule[]): Map<string, number> {
  const counts = new Map<string, number>();
  for (let i = 0; i < rules.length; i++) {
    const id = rules[i].script_id;
    counts.set(id, (counts.get(id) ?? 0) + 1);
  }
  return counts;
}

function stableJson(value: Object | undefined): string {
  if (value === null || value === undefined) return 'null';
  if (Array.isArray(value)) {
    const items: string[] = [];
    const list = value as Object[];
    for (let i = 0; i < list.length; i++) items.push(stableJson(list[i]));
    return '[' + items.join(',') + ']';
  }
  if (typeof value === 'object') {
    const rec = value as Record<string, Object>;
    const keys = Object.keys(rec).sort();
    const pairs: string[] = [];
    for (let i = 0; i < keys.length; i++) {
      const k = keys[i];
      if (rec[k] === undefined) continue;
      pairs.push(JSON.stringify(k) + ':' + stableJson(rec[k]));
    }
    return '{' + pairs.join(',') + '}';
  }
  return JSON.stringify(value);
}

function hasRelativeOrderChanged(oldIds: string[], newIds: string[], oldSet: Set<string>, newSet: Set<string>): boolean {
  const sharedOld = oldIds.filter((id: string) => newSet.has(id)).join('\u0000');
  const sharedNew = newIds.filter((id: string) => oldSet.has(id)).join('\u0000');
  return sharedOld !== sharedNew;
}

export function computeInboxAutomationDiffs(
  committedRaw: InboxAutomationConfig,
  draftRaw: InboxAutomationConfig
): InboxAutomationDiff[] {
  const committed = normalizeInboxAutomationConfig(committedRaw);
  const draft = normalizeInboxAutomationConfig(draftRaw);
  const diffs: InboxAutomationDiff[] = [];
  if (committed.enabled !== draft.enabled) {
    diffs.push({
      kind: 'modify',
      entity: 'enabled',
      id: 'enabled',
      label: draft.enabled ? 'enabled_on' : 'enabled_off'
    });
  }
  const oldSources = new Map<string, InboxCommandSource>();
  const newSources = new Map<string, InboxCommandSource>();
  const oldSourceIds: string[] = [];
  const newSourceIds: string[] = [];
  for (let i = 0; i < committed.sources.length; i++) {
    oldSources.set(committed.sources[i].id, committed.sources[i]);
    oldSourceIds.push(committed.sources[i].id);
  }
  for (let i = 0; i < draft.sources.length; i++) {
    const s = draft.sources[i];
    newSources.set(s.id, s);
    newSourceIds.push(s.id);
    const before = oldSources.get(s.id);
    if (!before) diffs.push({ kind: 'add', entity: 'source', id: s.id, label: s.name || s.id });
    else if (stableJson(before as Object) !== stableJson(s as Object)) diffs.push({ kind: 'modify', entity: 'source', id: s.id, label: s.name || s.id });
  }
  for (let i = 0; i < committed.sources.length; i++) {
    const s = committed.sources[i];
    if (!newSources.has(s.id)) diffs.push({ kind: 'remove', entity: 'source', id: s.id, label: s.name || s.id });
  }
  if (hasRelativeOrderChanged(oldSourceIds, newSourceIds, new Set<string>(oldSourceIds), new Set<string>(newSourceIds))) {
    diffs.push({ kind: 'modify', entity: 'source', id: '__order__', label: 'reordered' });
  }

  const oldScripts = new Map<string, InboxWhitelistedScript>();
  const newScripts = new Map<string, InboxWhitelistedScript>();
  const oldScriptIds: string[] = [];
  const newScriptIds: string[] = [];
  for (let i = 0; i < committed.scripts.length; i++) {
    oldScripts.set(committed.scripts[i].id, committed.scripts[i]);
    oldScriptIds.push(committed.scripts[i].id);
  }
  for (let i = 0; i < draft.scripts.length; i++) {
    const sc = draft.scripts[i];
    newScripts.set(sc.id, sc);
    newScriptIds.push(sc.id);
    const before = oldScripts.get(sc.id);
    if (!before) diffs.push({ kind: 'add', entity: 'script', id: sc.id, label: sc.name || sc.id });
    else if (stableJson(before as Object) !== stableJson(sc as Object)) diffs.push({ kind: 'modify', entity: 'script', id: sc.id, label: sc.name || sc.id });
  }
  for (let i = 0; i < committed.scripts.length; i++) {
    const sc = committed.scripts[i];
    if (!newScripts.has(sc.id)) diffs.push({ kind: 'remove', entity: 'script', id: sc.id, label: sc.name || sc.id });
  }
  if (hasRelativeOrderChanged(oldScriptIds, newScriptIds, new Set<string>(oldScriptIds), new Set<string>(newScriptIds))) {
    diffs.push({ kind: 'modify', entity: 'script', id: '__order__', label: 'reordered' });
  }

  const oldRules = new Map<string, InboxAutomationRule>();
  const newRules = new Map<string, InboxAutomationRule>();
  const oldRuleIds: string[] = [];
  const newRuleIds: string[] = [];
  for (let i = 0; i < committed.rules.length; i++) {
    oldRules.set(committed.rules[i].id, committed.rules[i]);
    oldRuleIds.push(committed.rules[i].id);
  }
  for (let i = 0; i < draft.rules.length; i++) {
    const r = draft.rules[i];
    newRules.set(r.id, r);
    newRuleIds.push(r.id);
    const before = oldRules.get(r.id);
    if (!before) diffs.push({ kind: 'add', entity: 'rule', id: r.id, label: r.name || r.id });
    else if (stableJson(before as Object) !== stableJson(r as Object)) diffs.push({ kind: 'modify', entity: 'rule', id: r.id, label: r.name || r.id });
  }
  for (let i = 0; i < committed.rules.length; i++) {
    const r = committed.rules[i];
    if (!newRules.has(r.id)) diffs.push({ kind: 'remove', entity: 'rule', id: r.id, label: r.name || r.id });
  }
  if (hasRelativeOrderChanged(oldRuleIds, newRuleIds, new Set<string>(oldRuleIds), new Set<string>(newRuleIds))) {
    diffs.push({ kind: 'modify', entity: 'rule', id: '__order__', label: 'reordered' });
  }

  return diffs;
}

export function hasInboxAutomationChanges(
  committed: InboxAutomationConfig,
  draft: InboxAutomationConfig
): boolean {
  return computeInboxAutomationDiffs(committed, draft).length > 0;
}

export function inboxAutomationCardSummary(cfg: InboxAutomationConfig): string {
  return String(cfg.sources.length) + ' / ' + String(cfg.scripts.length) + ' / ' + String(cfg.rules.length);
}

export function slugifyAutomationId(value: string, prefix: string, existingIds?: ReadonlySet<string>): string {
  const cleanPrefix = (prefix || 'item').toLowerCase().replace(/[^a-z0-9]+/g, '') || 'item';
  const rawSlug = (value || '')
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48)
    .replace(/-+$/g, '');
  const randomPart = Math.floor(Math.random() * 1296).toString(36);
  const fallback = Date.now().toString(36).slice(-5) + '-' + randomPart;
  const base = (cleanPrefix + '-' + (rawSlug || fallback)).slice(0, 64).replace(/-+$/g, '');
  if (!existingIds || !existingIds.has(base)) {
    return base;
  }
  for (let n = 2; n <= 9999; n++) {
    const suffix = '-' + String(n);
    const candidate = base.slice(0, 64 - suffix.length).replace(/-+$/g, '') + suffix;
    if (!existingIds.has(candidate)) {
      return candidate;
    }
  }
  let attempt = base.slice(0, 48).replace(/-+$/g, '') + '-' + Date.now().toString(36).slice(-6) + '-' + randomPart;
  let extra = 1;
  while (existingIds.has(attempt)) {
    attempt = base.slice(0, 48).replace(/-+$/g, '') + '-' + String(extra++);
  }
  return attempt;
}
