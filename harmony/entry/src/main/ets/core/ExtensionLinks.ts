/**
 * Pure TypeScript parsers for extension internal navigation targets (`CheckExtensionOpen` /
 * `ExtensionOpenTarget`) and prompt composer handoffs (`persona://compose?prompt=...&text=...`).
 * All legacy scheme normalization delegates to `WireCompatibility.ts`.
 */

import { canonicalPersonaLink } from './WireCompatibility.ts';

export type ExtensionOpenTarget =
  | {
      readonly kind: 'session';
      readonly machine: string;
      readonly session: string;
    }
  | {
      readonly kind: 'task';
      readonly id: string;
    };

export interface ExtensionComposeLink {
  readonly promptId: string;
  readonly text: string;
}

/**
 * Exact internal deep-link allowed for routing extension actions/links to Phone connector settings
 * (`#25492` / `extension-hosted-connectors`). Must match verbatim before URL normalization.
 */
export const PHONE_CONNECTOR_SETTINGS_URL = 'persona://settings/connectors/phone';

export function isPhoneConnectorSettingsLink(raw: string): boolean {
  return raw === PHONE_CONNECTOR_SETTINGS_URL;
}

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

function runeLength(value: string): number {
  return Array.from(value).length;
}

function hasLoneSurrogate(value: string): boolean {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code >= 0xd800 && code <= 0xdbff) {
      const next = i + 1 < value.length ? value.charCodeAt(i + 1) : 0;
      if (next < 0xdc00 || next > 0xdfff) return true;
      i++;
    } else if (code >= 0xdc00 && code <= 0xdfff) {
      return true;
    }
  }
  return false;
}

/**
 * Parse `persona://session/<machine>/<session>` or `persona://task/<id>` (and the legacy
 * compatibility scheme alias normalized by `canonicalPersonaLink`) with strict structural checks
 * matching `sdk/go/wire/assistantview.go:CheckExtensionOpen`.
 */
export function parseExtensionOpenTarget(raw: string): ExtensionOpenTarget | undefined {
  if (!raw || raw.length > 4096 || hasControlChar(raw) || raw.includes('\\') || raw.includes('?') || raw.includes('#')) {
    return undefined;
  }
  const canonical = canonicalPersonaLink(raw);
  if (!canonical.startsWith('persona://')) return undefined;
  const rest = canonical.slice('persona://'.length);
  const slash = rest.indexOf('/');
  if (slash <= 0) return undefined;
  const authority = rest.slice(0, slash);
  // No credentials (userinfo) or port allowed, and host must match case-sensitively.
  if (authority.includes('@') || authority.includes(':')) return undefined;
  if (authority !== 'session' && authority !== 'task') return undefined;

  const rawPath = rest.slice(slash + 1);
  if (!rawPath) return undefined;
  const rawParts = rawPath.split('/');
  const decoded: string[] = [];
  for (const part of rawParts) {
    if (!part) return undefined;
    let value: string;
    try {
      value = decodeURIComponent(part);
    } catch (_) {
      return undefined;
    }
    if (!value || hasControlChar(value) || value.includes('\\') || hasLoneSurrogate(value)) {
      return undefined;
    }
    if (value === '.' || value === '..' || value.includes('/')) {
      return undefined;
    }
    decoded.push(value);
  }
  if (authority === 'session') {
    if (decoded.length !== 2) return undefined;
    return { kind: 'session', machine: decoded[0], session: decoded[1] };
  }
  if (decoded.length !== 1) return undefined;
  return { kind: 'task', id: decoded[0] };
}

function decodeQueryComponent(raw: string): string | undefined {
  try {
    return decodeURIComponent(raw.replace(/\+/g, ' '));
  } catch (_) {
    return undefined;
  }
}

/**
 * Validate `persona://compose?prompt=<id>&text=<encoded>` (and compatibility scheme alias).
 * Matching `server/internal/extmgr/compose_link.go` and `web/src/lib/extension-ui.ts:composeText`:
 * - case-insensitive `compose` host
 * - empty or `/` path, no userinfo/port, no `#` fragment
 * - exact 2 query parameters: `prompt` and `text`
 * - `prompt`: non-empty, `<= 64` Unicode code points, no whitespace
 * - `text`: non-empty trimmed, `<= 8000` Unicode code points
 */
export function parseExtensionComposeLink(raw: string): ExtensionComposeLink | undefined {
  if (!raw || raw.length > 32768 || raw.includes('#') || hasControlChar(raw) || raw.includes('\\')) {
    return undefined;
  }
  const canonical = canonicalPersonaLink(raw);
  if (!canonical.startsWith('persona://')) return undefined;
  const afterScheme = canonical.slice('persona://'.length);
  const queryIdx = afterScheme.indexOf('?');
  if (queryIdx < 0) return undefined;
  const authorityAndPath = afterScheme.slice(0, queryIdx);
  const slashIdx = authorityAndPath.indexOf('/');
  const authority = slashIdx >= 0 ? authorityAndPath.slice(0, slashIdx) : authorityAndPath;
  const path = slashIdx >= 0 ? authorityAndPath.slice(slashIdx) : '';

  if (!authority || authority.includes('@') || authority.includes(':')) return undefined;
  if (authority.toLowerCase() !== 'compose') return undefined;
  if (path !== '' && path !== '/') return undefined;

  const queryRaw = afterScheme.slice(queryIdx + 1);
  if (!queryRaw) return undefined;
  const pairs = queryRaw.split('&');
  if (pairs.length !== 2) return undefined;

  let promptId: string | undefined = undefined;
  let text: string | undefined = undefined;
  const seen = new Set<string>();
  for (const pair of pairs) {
    const eq = pair.indexOf('=');
    if (eq <= 0) return undefined;
    const rawKey = pair.slice(0, eq);
    const key = decodeQueryComponent(rawKey);
    if (key !== 'prompt' && key !== 'text') return undefined;
    if (seen.has(key)) return undefined;
    seen.add(key);
    const value = decodeQueryComponent(pair.slice(eq + 1));
    if (value === undefined || hasLoneSurrogate(value)) return undefined;
    if (key === 'prompt') promptId = value;
    else text = value;
  }

  if (promptId === undefined || text === undefined) return undefined;
  if (!promptId || runeLength(promptId) > 64 || /\s/.test(promptId)) return undefined;
  if (!text.trim() || runeLength(text) > 8000) return undefined;
  return { promptId, text };
}
