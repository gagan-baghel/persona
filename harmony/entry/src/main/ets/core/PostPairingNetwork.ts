/**
 * Pure TypeScript post-pairing network management: Hub addresses (direct/LAN/relay/Cloudflare),
 * Cloudflare Access service token validation (strictly never leaking secrets), reachability
 * result presentation, and Connect Another Device QR / pairing code protocol helpers.
 *
 * Wire references:
 *   - POST /api/v1/auth/pair-codes ({ web?: string } -> { token, pair_url, web_url, expires_at })
 *   - Apple `CloudflareAccessView.swift`, `HubAddressesView.swift`, `ConnectDeviceView.swift`
 */

export type HubAddressRouteKind = 'direct' | 'lan' | 'relay' | 'cloudflare' | 'via';

export type HubAddressInputStatus =
  | 'empty'
  | 'ready'
  | 'unsupported_scheme'
  | 'invalid'
  | 'duplicate'
  | 'limit_reached';

export const MAX_CANDIDATE_HUB_ADDRESSES: number = 8;

interface ParsedHubUrl {
  readonly scheme: string;
  readonly host: string;
  readonly port: number;
  readonly hasExplicitNonDefaultPort: boolean;
  readonly path: string;
}

export interface HubAddressValidation {
  readonly status: HubAddressInputStatus;
  readonly normalizedUrl: string;
}

export interface HubAddressEntry {
  readonly url: string;
  readonly isPrimary: boolean;
  readonly isInUse: boolean;
  readonly routeKind: HubAddressRouteKind;
  readonly hasAccessToken: boolean;
  readonly isVia?: boolean;
}

export interface HubReachabilityStatus {
  readonly url: string;
  readonly state: 'idle' | 'testing' | 'reachable' | 'unreachable';
  readonly latencyMs: number;
  readonly errorCode: string;
}

export type ConnectDeviceTarget = 'app' | 'web';

export interface ConnectDevicePairCode {
  readonly token: string;
  readonly pairUrl: string;
  readonly webUrl: string;
  readonly expiresAtMs: number;
  readonly via: string[];
}

export const AUTH_PAIR_CODES_PATH: string = '/api/v1/auth/pair-codes';

function extractHostname(rawUrl: string): string {
  const clean = (rawUrl || '').trim();
  const match = /^https?:\/\/([^/?#]+)/i.exec(clean);
  if (!match) return '';
  let authority = match[1];
  const atIdx = authority.lastIndexOf('@');
  if (atIdx >= 0) authority = authority.slice(atIdx + 1);
  if (authority.startsWith('[')) {
    const closeIdx = authority.indexOf(']');
    return closeIdx >= 0 ? authority.slice(0, closeIdx + 1).toLowerCase() : authority.toLowerCase();
  }
  const colonIdx = authority.indexOf(':');
  return (colonIdx >= 0 ? authority.slice(0, colonIdx) : authority).toLowerCase();
}

function isIpv4PrivateOrCgnat(host: string): boolean {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
  if (!m) return false;
  const a = Number(m[1]);
  const b = Number(m[2]);
  if (a === 10 || a === 127) return true;
  if (a === 192 && b === 168) return true;
  if (a === 172 && b >= 16 && b <= 31) return true;
  if (a === 100 && b >= 64 && b <= 127) return true; // Tailscale / CGNAT
  return false;
}

export function isLoopbackHubUrl(rawUrl: string): boolean {
  const host = extractHostname(rawUrl);
  if (!host) return false;
  return host === 'localhost' || host.endsWith('.localhost') ||
    host === '::1' || host === '[::1]' || host.startsWith('127.');
}

export function classifyHubAddressKind(rawUrl: string, hasAccessToken: boolean = false): HubAddressRouteKind {
  const host = extractHostname(rawUrl);
  if (hasAccessToken || host.endsWith('.cfargotunnel.com') || host.endsWith('.trycloudflare.com')) {
    return 'cloudflare';
  }
  if (!host) return 'direct';
  if (isLoopbackHubUrl(rawUrl) || host.endsWith('.local') || host.endsWith('.lan') || isIpv4PrivateOrCgnat(host)) {
    return 'lan';
  }
  if (host.includes('relay') || host.endsWith('.ts.net') || host.endsWith('.ngrok-free.app') || host.endsWith('.ngrok.io')) {
    return 'relay';
  }
  return 'direct';
}

function parseHubUrlParts(raw: string): ParsedHubUrl | null {
  const trimmed = (raw || '').trim();
  if (!trimmed || trimmed.length > 2048 || /[\s\r\n\\\u0000-\u001f\u007f]/.test(trimmed)) {
    return null;
  }
  const m = /^(https?):\/\/([^/?#]+)(\/[^?#]*)?$/i.exec(trimmed);
  if (!m) return null;
  const scheme = m[1].toLowerCase();
  const authority = m[2];
  const rawPath = m[3] || '';
  // Reject credentials (user:pass@host)
  if (authority.includes('@')) return null;

  let host = '';
  let portText = '';
  if (authority.startsWith('[')) {
    const closeIdx = authority.indexOf(']');
    if (closeIdx <= 1) return null;
    host = authority.slice(0, closeIdx + 1).toLowerCase();
    const rest = authority.slice(closeIdx + 1);
    if (rest.length > 0) {
      if (!rest.startsWith(':')) return null;
      portText = rest.slice(1);
    }
    if (!/^\[[0-9a-f:.]+\]$/.test(host)) return null;
  } else {
    const firstColon = authority.indexOf(':');
    const lastColon = authority.lastIndexOf(':');
    if (firstColon !== lastColon) return null;
    host = (firstColon >= 0 ? authority.slice(0, firstColon) : authority).toLowerCase();
    portText = firstColon >= 0 ? authority.slice(firstColon + 1) : '';
    if (!host || host.includes('..') || host.startsWith('.') || host.endsWith('.') ||
        host.startsWith('-') || host.endsWith('-') || !/^[a-z0-9.-]+$/.test(host)) {
      return null;
    }
    if (!host.includes('.') && host !== 'localhost') {
      return null;
    }
  }

  const defaultPort = scheme === 'https' ? 443 : 80;
  let port = defaultPort;
  if (portText.length > 0) {
    if (!/^\d{1,5}$/.test(portText)) return null;
    port = Number(portText);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
  }

  if (rawPath.length > 0) {
    for (const part of rawPath.split('/')) {
      let decoded = '';
      try {
        decoded = decodeURIComponent(part);
      } catch (_) {
        return null;
      }
      if (decoded === '.' || decoded === '..' || decoded.includes('/') || decoded.includes('\\')) {
        return null;
      }
    }
  }

  const strippedPath = rawPath.replace(/\/+$/, '');
  const normalizedPath = strippedPath === '' || strippedPath === '/' ? '' : strippedPath;
  return {
    scheme,
    host,
    port,
    hasExplicitNonDefaultPort: port !== defaultPort,
    path: normalizedPath
  };
}

export function normalizeHubAddressUrl(raw: string): string {
  const trimmed = (raw || '').trim();
  if (!trimmed) return '';
  let candidate = trimmed;
  if (!/^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(candidate)) {
    candidate = 'https://' + candidate;
  }
  const parsed = parseHubUrlParts(candidate);
  if (parsed) {
    const portSuffix = parsed.hasExplicitNonDefaultPort ? ':' + String(parsed.port) : '';
    return parsed.scheme + '://' + parsed.host + portSuffix + parsed.path;
  }
  while (candidate.endsWith('/') && candidate.length > 9) {
    candidate = candidate.slice(0, candidate.length - 1);
  }
  return candidate;
}

/** Canonical comparison key: lowercased scheme+host, default ports normalized, trailing slashes stripped. */
export function canonicalHubAddressKey(raw: string): string {
  return normalizeHubAddressUrl(raw).toLowerCase();
}

/**
 * Formats `<scheme>://<lowercase-host>:<explicit-or-default-port>` matching
 * `HubTransport.hubCredentialOrigin()` and `Pairing.ets`.
 */
export function formatHubCredentialOrigin(rawUrl: string): string {
  const trimmed = (rawUrl || '').trim();
  if (!trimmed) return '';
  const candidate = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//.test(trimmed) ? trimmed : ('https://' + trimmed);
  const parsed = parseHubUrlParts(candidate);
  if (!parsed) return '';
  return parsed.scheme + '://' + parsed.host + ':' + String(parsed.port);
}

/**
 * Validates a candidate alternate Hub URL matching `HubTransport.EndpointConfig` & `Pairing.addresses()`:
 * strictly `https://`-only, no credentials/query/hash/traversal, max 8 alternates, deduplicated canonically.
 */
export function validateHubAddressInput(
  raw: string,
  existingUrls: readonly string[],
  existingAlternateCount: number = 0
): HubAddressValidation {
  const trimmed = (raw || '').trim();
  if (!trimmed) {
    return { status: 'empty', normalizedUrl: '' };
  }
  const hasScheme = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\//.exec(trimmed);
  if (hasScheme) {
    const scheme = hasScheme[1].toLowerCase();
    if (scheme !== 'https') {
      return { status: 'unsupported_scheme', normalizedUrl: '' };
    }
  }
  const candidate = hasScheme ? trimmed : ('https://' + trimmed);
  const parsed = parseHubUrlParts(candidate);
  if (!parsed || parsed.scheme !== 'https') {
    return { status: 'invalid', normalizedUrl: '' };
  }
  const portSuffix = parsed.hasExplicitNonDefaultPort ? ':' + String(parsed.port) : '';
  const normalized = 'https://' + parsed.host + portSuffix + parsed.path;
  const canonicalExisting = new Set<string>(
    existingUrls.map((u: string) => canonicalHubAddressKey(u))
  );
  if (canonicalExisting.has(canonicalHubAddressKey(normalized))) {
    return { status: 'duplicate', normalizedUrl: normalized };
  }
  if (existingAlternateCount >= MAX_CANDIDATE_HUB_ADDRESSES) {
    return { status: 'limit_reached', normalizedUrl: '' };
  }
  return { status: 'ready', normalizedUrl: normalized };
}

/** Finds the index of `targetUrl` in `addresses` matching canonically (ignoring trailing `/` and default port). */
export function findAddressIndex(addresses: readonly string[], targetUrl: string): number {
  const targetKey = canonicalHubAddressKey(targetUrl);
  if (!targetKey) return -1;
  for (let i = 0; i < addresses.length; i++) {
    if (canonicalHubAddressKey(addresses[i]) === targetKey) {
      return i;
    }
  }
  return -1;
}

/** Removes all addresses matching `targetUrl` canonically (ignoring trailing `/` and default port). */
export function removeAddressMatching(addresses: readonly string[], targetUrl: string): string[] {
  const targetKey = canonicalHubAddressKey(targetUrl);
  if (!targetKey) return addresses.slice();
  return addresses.filter((item: string) => canonicalHubAddressKey(item) !== targetKey);
}

export function reorderAddressList(addresses: readonly string[], index: number, delta: number): string[] {
  const next = addresses.slice();
  const target = index + delta;
  if (index < 0 || index >= next.length || target < 0 || target >= next.length || index === target) {
    return next;
  }
  const moved = next[index];
  next[index] = next[target];
  next[target] = moved;
  return next;
}

export function buildHubAddressEntries(
  primaryUrl: string,
  candidateUrls: readonly string[],
  activeUrl: string,
  accessOrigin: string
): HubAddressEntry[] {
  const out: HubAddressEntry[] = [];
  const seen = new Set<string>();
  const activeKey = activeUrl ? canonicalHubAddressKey(activeUrl) : '';
  const targetAccessOrigin = accessOrigin ? formatHubCredentialOrigin(accessOrigin) : '';
  const addEntry = (raw: string, isPrimary: boolean): void => {
    const clean = normalizeHubAddressUrl(raw);
    if (!clean) return;
    const key = canonicalHubAddressKey(clean);
    if (seen.has(key)) return;
    seen.add(key);
    const entryOrigin = formatHubCredentialOrigin(clean);
    const hasAccess = !!targetAccessOrigin && !!entryOrigin && entryOrigin === targetAccessOrigin;
    out.push({
      url: clean,
      isPrimary,
      isInUse: !!activeKey && activeKey === key,
      routeKind: classifyHubAddressKind(clean, hasAccess),
      hasAccessToken: hasAccess
    });
  };
  if (primaryUrl) addEntry(primaryUrl, true);
  for (const addr of candidateUrls) {
    addEntry(addr, false);
  }
  return out;
}

/** Builds normalized, deduplicated `Mesh Member (via)` entries (`https://`-only, never inheriting primary CF Access/pin). */
export function buildMeshViaAddressEntries(
  viaUrls: readonly string[],
  activeUrl: string
): HubAddressEntry[] {
  const out: HubAddressEntry[] = [];
  const seen = new Set<string>();
  const activeKey = activeUrl ? canonicalHubAddressKey(activeUrl) : '';
  for (const raw of viaUrls) {
    if (out.length >= MAX_CANDIDATE_HUB_ADDRESSES) break;
    const trimmed = (raw || '').trim();
    if (!trimmed) continue;
    const parsed = parseHubUrlParts(trimmed);
    if (!parsed || parsed.scheme !== 'https') continue;
    const portSuffix = parsed.hasExplicitNonDefaultPort ? ':' + String(parsed.port) : '';
    const clean = 'https://' + parsed.host + portSuffix + parsed.path;
    const key = canonicalHubAddressKey(clean);
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({
      url: clean,
      isPrimary: false,
      isInUse: !!activeKey && activeKey === key,
      routeKind: 'via',
      hasAccessToken: false,
      isVia: true
    });
  }
  return out;
}

/** Merges direct/alt Hub address entries with `via` member routes, preserving active `isInUse` accuracy. */
export function mergeHubAddressEntries(
  directEntries: readonly HubAddressEntry[],
  viaEntries: readonly HubAddressEntry[],
  activeUrl: string = ''
): HubAddressEntry[] {
  const activeKey = activeUrl ? canonicalHubAddressKey(activeUrl) : '';
  const seen = new Set<string>();
  const out: HubAddressEntry[] = [];
  const pushWithActive = (entry: HubAddressEntry): void => {
    const key = canonicalHubAddressKey(entry.url);
    if (seen.has(key)) return;
    seen.add(key);
    const inUse = activeKey ? key === activeKey : entry.isInUse;
    if (inUse === entry.isInUse) {
      out.push(entry);
    } else {
      out.push({
        url: entry.url,
        isPrimary: entry.isPrimary,
        isInUse: inUse,
        routeKind: entry.routeKind,
        hasAccessToken: entry.hasAccessToken,
        isVia: entry.isVia
      });
    }
  };
  for (const entry of directEntries) pushWithActive(entry);
  for (const entry of viaEntries) pushWithActive(entry);
  return out;
}

/** Extracts canonical credential origin (`scheme://host:port`, including default `:443`/`:80`). */
export function extractSafeOrigin(rawUrl: string): string {
  return formatHubCredentialOrigin(rawUrl);
}

/** Builds the web sign-in base URL sent to `POST /api/v1/auth/pair-codes` (`{ web }`). */
export function buildWebSignInBase(hubUrl: string): string {
  const clean = (hubUrl || '').trim();
  const m = /^(https?:\/\/)([^/?#]+)(\/[^?#]*)?/i.exec(clean);
  if (!m) return '';
  let authority = m[2];
  const atIdx = authority.lastIndexOf('@');
  if (atIdx >= 0) authority = authority.slice(atIdx + 1);
  let path = m[3] || '/';
  if (!path.endsWith('/')) path += '/';
  return m[1].toLowerCase() + authority + path;
}

export function buildPairCodeRequestBody(hubUrl: string): Record<string, Object> {
  const web = buildWebSignInBase(hubUrl);
  const body: Record<string, Object> = {};
  if (web) body['web'] = web;
  return body;
}

export function parsePairCodeResponse(raw: Record<string, Object> | null | undefined, nowMs: number = Date.now()): ConnectDevicePairCode | null {
  if (!raw || typeof raw !== 'object') return null;
  const token = typeof raw['token'] === 'string' ? (raw['token'] as string).trim() : '';
  if (!token) return null;
  const pairUrl = typeof raw['pair_url'] === 'string' ? (raw['pair_url'] as string).trim() : '';
  const webUrl = typeof raw['web_url'] === 'string' ? (raw['web_url'] as string).trim() : '';
  const expiresRaw = typeof raw['expires_at'] === 'string' ? (raw['expires_at'] as string).trim() : '';
  const parsedExp = expiresRaw ? Date.parse(expiresRaw) : Number.NaN;
  const expiresAtMs = Number.isFinite(parsedExp) ? parsedExp : nowMs + 10 * 60 * 1000;
  const viaRaw = Array.isArray(raw['via']) ? (raw['via'] as Object[]) : [];
  const via: string[] = [];
  const viaSeen = new Set<string>();
  for (const item of viaRaw) {
    if (via.length >= MAX_CANDIDATE_HUB_ADDRESSES) break;
    if (typeof item !== 'string') continue;
    const parsed = parseHubUrlParts(item);
    if (!parsed || parsed.scheme !== 'https') continue;
    const portSuffix = parsed.hasExplicitNonDefaultPort ? ':' + String(parsed.port) : '';
    const clean = 'https://' + parsed.host + portSuffix + parsed.path;
    const key = canonicalHubAddressKey(clean);
    if (viaSeen.has(key)) continue;
    viaSeen.add(key);
    via.push(clean);
  }
  return { token, pairUrl, webUrl, expiresAtMs, via };
}

export function pairCodeSecondsLeft(expiresAtMs: number, nowMs: number): number {
  if (!Number.isFinite(expiresAtMs) || !Number.isFinite(nowMs)) return 0;
  return Math.max(0, Math.ceil((expiresAtMs - nowMs) / 1000));
}

export function formatPairCodeCountdown(seconds: number): string {
  const clamped = Math.max(0, Math.trunc(seconds));
  const m = Math.floor(clamped / 60);
  const s = clamped % 60;
  return String(m) + ':' + String(s).padStart(2, '0');
}

/**
 * Selects the QR payload string for HarmonyOS `QRCode(value)` for either another Persona App
 * or a web browser, falling back cleanly when `pair_url` or `web_url` is absent.
 */
export function selectConnectDeviceQrPayload(code: ConnectDevicePairCode, target: ConnectDeviceTarget): string {
  if (target === 'web') {
    return code.webUrl || code.pairUrl || code.token;
  }
  return code.pairUrl || code.token;
}

/** Validates Cloudflare Access fields without ever returning raw secret values in diagnostics. */
export function validateCloudflareAccessDraft(
  origin: string,
  clientId: string,
  clientSecret: string
): { readonly valid: boolean; readonly clearing: boolean; readonly errorCode: string } {
  const id = (clientId || '').trim();
  const secret = (clientSecret || '').trim();
  if (!id && !secret) {
    return { valid: true, clearing: true, errorCode: '' };
  }
  if (!id || !secret) {
    return { valid: false, clearing: false, errorCode: 'cloudflare_access_incomplete' };
  }
  if (!origin.toLowerCase().startsWith('https://')) {
    return { valid: false, clearing: false, errorCode: 'credentials_require_https' };
  }
  if (id.length > 1024 || secret.length > 4096 || /[\u0000-\u001f\u007f]/.test(id) || /[\u0000-\u001f\u007f]/.test(secret)) {
    return { valid: false, clearing: false, errorCode: 'cloudflare_access_invalid' };
  }
  return { valid: true, clearing: false, errorCode: '' };
}

/** Masks a CF Access Client ID for safe display; never accepts or prints secrets. */
export function maskAccessClientId(clientId: string): string {
  const clean = (clientId || '').trim();
  if (!clean) return '';
  if (clean.length <= 8) return '••••' + clean.slice(-2);
  return clean.slice(0, 4) + '••••' + clean.slice(-4);
}
