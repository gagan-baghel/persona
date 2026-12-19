import { isIP } from "node:net";
import { extractLinkPairURI } from "./link-contract.cjs";
import { isValidPin } from "./tls-pin.js";
import type { HubPin } from "./tls-pin.js";
import { parseHubAddress } from "./urls.js";
import type { HubAddress } from "./urls.js";

export const MAX_ALT_CANDIDATES = 8;
export const MAX_VIA_CANDIDATES = 8;

const MAX_PLAIN_INPUT_LENGTH = 4096;
const MAX_JSON_INPUT_LENGTH = 32_768;

export interface ParseConnectOptions {
  /** Allow `http://` `via` candidates only for loopback hosts (`localhost`, `127.0.0.0/8`, `::1`, `::ffff:127.0.0.0/104`).
   *  Defaults to false, matching Release builds on Apple clients (#19592). */
  readonly allowLoopbackHTTP?: boolean;
}

export type HubConnectInput = {
  readonly kind: "hub";
  readonly hub: HubAddress;
  readonly initialURL: string;
  readonly autoSignIn: boolean;
  readonly pin?: HubPin;
  readonly hubId?: string;
  readonly alt?: readonly HubAddress[];
  readonly via?: readonly HubAddress[];
  /** Optional SPKI pins for direct-TLS `alt` candidates of the center (never for `via` members). */
  readonly altPins?: Readonly<Record<string, string>>;
};

export type ParsedConnectInput =
  | HubConnectInput
  | {
      readonly kind: "link-pair";
      readonly linkURL: string;
      readonly suggestedHub?: HubAddress;
      readonly pin?: HubPin;
    };

export interface ParsedPairingParams {
  readonly hub: HubAddress;
  readonly pin?: HubPin;
  readonly hubId?: string;
  readonly alt: readonly HubAddress[];
  readonly via: readonly HubAddress[];
  readonly altPins?: Readonly<Record<string, string>>;
}

function isIPLiteral(hostname: string): boolean {
  const bare = hostname.startsWith("[") && hostname.endsWith("]") ? hostname.slice(1, -1) : hostname;
  return isIP(bare) !== 0;
}

function parseIPv6Groups(address: string): readonly number[] | undefined {
  const doubleColon = address.indexOf("::");
  if (doubleColon !== -1 && address.indexOf("::", doubleColon + 2) !== -1) return undefined;

  const parsePart = (part: string): number[] | undefined => {
    if (!part) return [];
    const tokens = part.split(":");
    const groups: number[] = [];
    for (let i = 0; i < tokens.length; i++) {
      const token = tokens[i]!;
      if (token.includes(".")) {
        if (i !== tokens.length - 1 || isIP(token) !== 4) return undefined;
        const octets = token.split(".").map(Number);
        if (octets.length !== 4 || octets.some(o => !Number.isInteger(o) || o < 0 || o > 255)) return undefined;
        groups.push((octets[0]! << 8) | octets[1]!, (octets[2]! << 8) | octets[3]!);
      } else {
        if (!/^[0-9a-f]{1,4}$/i.test(token)) return undefined;
        groups.push(parseInt(token, 16));
      }
    }
    return groups;
  };

  if (doubleColon === -1) {
    const groups = parsePart(address);
    return groups && groups.length === 8 ? groups : undefined;
  }
  const left = parsePart(address.slice(0, doubleColon));
  const right = parsePart(address.slice(doubleColon + 2));
  if (!left || !right) return undefined;
  const missing = 8 - (left.length + right.length);
  if (missing < 1) return undefined;
  return [...left, ...Array<number>(missing).fill(0), ...right];
}

/** Whether a hostname names this machine itself: `localhost`, `127.0.0.0/8`, `::1`, or `::ffff:127.0.0.0/104`. */
export function isLoopbackHost(hostname: string): boolean {
  let host = hostname.trim().toLowerCase();
  if (!host) return false;
  if (host.startsWith("[") && host.endsWith("]")) host = host.slice(1, -1);
  const zone = host.indexOf("%");
  if (zone !== -1) host = host.slice(0, zone);
  if (host === "localhost") return true;
  if (isIP(host) === 4) {
    return Number(host.split(".")[0]) === 127;
  }
  if (isIP(host) === 6) {
    const groups = parseIPv6Groups(host);
    if (!groups) return false;
    if (groups.slice(0, 7).every(g => g === 0) && groups[7] === 1) return true;
    if (groups.slice(0, 5).every(g => g === 0) && groups[5] === 0xffff) {
      return (groups[6]! >> 8) === 127;
    }
  }
  return false;
}

function stripOuterQuotes(value: string): string {
  if (value.length >= 2) {
    const first = value[0];
    const last = value[value.length - 1];
    if ((first === "'" && last === "'") || (first === '"' && last === '"')) {
      return value.slice(1, -1).trim();
    }
  }
  return value;
}

function validPort(raw: string | null | undefined): string | undefined {
  const trimmed = raw?.trim() ?? "";
  if (!/^\d{1,5}$/.test(trimmed)) return undefined;
  const n = Number(trimmed);
  return n >= 1 && n <= 65535 ? String(n) : undefined;
}

/** Validate a single `alt` or `via` candidate URL (explicit http(s) scheme, no credentials/query/fragment, valid port). */
export function validateCandidateURL(
  raw: string,
  options: { readonly allowHTTP: boolean; readonly allowLoopbackHTTP?: boolean },
): HubAddress | undefined {
  const trimmed = raw.trim();
  if (!trimmed || trimmed.length > 2048 || /[\u0000-\u0020\u007f]/.test(trimmed)) return undefined;
  if (!/^https?:\/\//i.test(trimmed)) return undefined;
  if (trimmed.includes("?") || trimmed.includes("#")) return undefined;
  let parsed: URL;
  try { parsed = new URL(trimmed); } catch { return undefined; }
  if (!parsed.hostname || parsed.username || parsed.password || parsed.search || parsed.hash) return undefined;
  if (parsed.port !== "" && !validPort(parsed.port)) return undefined;
  if (parsed.protocol === "http:") {
    if (!options.allowHTTP && !(options.allowLoopbackHTTP === true && isLoopbackHost(parsed.hostname))) {
      return undefined;
    }
  } else if (parsed.protocol !== "https:") {
    return undefined;
  }
  try {
    return parseHubAddress(parsed.href);
  } catch {
    return undefined;
  }
}

/** Resolve an SPKI pin for a center HTTPS candidate (`url` or `alt`), never for reverse-proxy hostnames or `via` members. */
export function resolveCandidatePin(
  hub: HubAddress,
  fp: string | null | undefined,
  tls: string | null | undefined,
): HubPin | undefined {
  const cleanFP = fp?.trim() ?? "";
  if (!isValidPin(cleanFP) || hub.url.protocol !== "https:") return undefined;
  const validTls = validPort(tls);
  const port = hub.url.port || "443";
  if (!isIPLiteral(hub.url.hostname) && (!validTls || port !== validTls)) {
    return undefined;
  }
  return { origin: hub.url.origin, fp: cleanFP };
}

export function resolveHubAndPin(params: URLSearchParams): { readonly hub: HubAddress; readonly pin?: HubPin } | undefined {
  const urlParam = params.get("url")?.trim();
  if (!urlParam) return undefined;
  const base = parseHubAddress(urlParam);
  const fp = params.get("fp")?.trim() ?? "";
  const tls = validPort(params.get("tls"));
  const basePort = base.url.port || (base.url.protocol === "https:" ? "443" : "80");

  // Reverse-proxy HTTPS links with a hostname and no matching Hub TLS port use system CA trust (docs/operations/network.md).
  if (base.url.protocol === "https:" && !isIPLiteral(base.url.hostname) && (!tls || basePort !== tls)) {
    return { hub: base };
  }
  if (isValidPin(fp)) {
    if (base.url.protocol === "https:") {
      return { hub: base, pin: { origin: base.url.origin, fp } };
    }
    if (tls) {
      const host = base.url.hostname.includes(":") && !base.url.hostname.startsWith("[")
        ? `[${base.url.hostname}]`
        : base.url.hostname;
      const tlsHub = parseHubAddress(`https://${host}:${tls}${base.url.pathname}`);
      return { hub: tlsHub, pin: { origin: tlsHub.url.origin, fp } };
    }
  }
  return { hub: base };
}

function collectCandidates(
  rawAlt: readonly string[],
  rawVia: readonly string[],
  primary: HubAddress,
  fp: string | undefined,
  tls: string | undefined,
  options?: ParseConnectOptions,
): {
  readonly alt: readonly HubAddress[];
  readonly via: readonly HubAddress[];
  readonly altPins?: Readonly<Record<string, string>>;
} {
  const seen = new Set<string>([primary.url.href]);
  const alt: HubAddress[] = [];
  const altPins: Record<string, string> = {};
  for (const raw of rawAlt) {
    if (alt.length >= MAX_ALT_CANDIDATES) break;
    const candidate = validateCandidateURL(raw, { allowHTTP: true, allowLoopbackHTTP: false });
    if (!candidate || seen.has(candidate.url.href)) continue;
    seen.add(candidate.url.href);
    alt.push(candidate);
    const pin = resolveCandidatePin(candidate, fp, tls);
    if (pin) altPins[pin.origin] = pin.fp;
  }

  const via: HubAddress[] = [];
  for (const raw of rawVia) {
    if (via.length >= MAX_VIA_CANDIDATES) break;
    const candidate = validateCandidateURL(raw, {
      allowHTTP: false,
      allowLoopbackHTTP: options?.allowLoopbackHTTP ?? false,
    });
    if (!candidate || seen.has(candidate.url.href)) continue;
    seen.add(candidate.url.href);
    via.push(candidate);
  }

  return {
    alt,
    via,
    ...(Object.keys(altPins).length > 0 ? { altPins } : {}),
  };
}

/** Parse primary hub, optional pin, hub_id, repeatable `alt`, and repeatable `via` from pairing query parameters. */
export function parsePairingParams(
  params: URLSearchParams,
  options?: ParseConnectOptions,
): ParsedPairingParams | undefined {
  const resolved = resolveHubAndPin(params);
  if (!resolved) return undefined;
  const rawHub = params.get("hub")?.trim() ?? "";
  const hubId = rawHub || undefined;
  const fp = params.get("fp")?.trim() || undefined;
  const tls = validPort(params.get("tls"));
  const { alt, via, altPins } = collectCandidates(
    params.getAll("alt"),
    params.getAll("via"),
    resolved.hub,
    fp,
    tls,
    options,
  );
  return {
    hub: resolved.hub,
    ...(resolved.pin ? { pin: resolved.pin } : {}),
    ...(hubId ? { hubId } : {}),
    alt,
    via,
    ...(altPins ? { altPins } : {}),
  };
}

/** Member routing requires a target `hub` id and at least one validated `via` address (matches iOS PairingLink). */
export function usesViaPairing(
  input: ParsedConnectInput,
): input is HubConnectInput & { readonly hubId: string; readonly via: readonly [HubAddress, ...HubAddress[]] } {
  return input.kind === "hub"
    && typeof input.hubId === "string"
    && input.hubId.length > 0
    && Array.isArray(input.via)
    && input.via.length > 0;
}

/** Apply the `#token=...` sign-in fragment from `initialURL` onto another candidate hub address. */
export function withInitialToken(target: HubAddress, initialURL: string): string {
  try {
    const source = new URL(initialURL);
    if (source.hash) {
      const next = new URL(target.url);
      next.hash = source.hash;
      return next.href;
    }
  } catch { /* fall through */ }
  return target.url.href;
}

/** Extract a clean `persona://link?...` or `jarvis://link?...` URI from raw input or a pasted CLI command. */
export function extractPersonaLinkURL(raw: string): string | undefined {
  return extractLinkPairURI(raw);
}

function parseLinkPairResult(linkURL: string): Extract<ParsedConnectInput, { kind: "link-pair" }> {
  const link = new URL(linkURL);
  let resolved: { readonly hub: HubAddress; readonly pin?: HubPin } | undefined;
  try { resolved = resolveHubAndPin(link.searchParams); } catch { resolved = undefined; }
  return {
    kind: "link-pair",
    linkURL,
    ...(resolved ? { suggestedHub: resolved.hub, ...(resolved.pin ? { pin: resolved.pin } : {}) } : {}),
  };
}

function stringList(value: unknown): string[] {
  if (!Array.isArray(value)) return [];
  return value.filter((item): item is string => typeof item === "string");
}

function parseOptionalPairURLParams(raw: unknown): URLSearchParams | undefined {
  if (typeof raw !== "string") return undefined;
  const trimmed = raw.trim();
  if (!/^(?:persona|jarvis):\/\/pair(?:[/?#]|$)/i.test(trimmed)) return undefined;
  if (/[\u0000-\u001f\u007f\s]/.test(trimmed)) return undefined;
  try {
    const parsed = new URL(trimmed);
    if ((parsed.pathname && parsed.pathname !== "/") || parsed.username || parsed.password || parsed.port || parsed.hash) {
      return undefined;
    }
    return parsed.searchParams;
  } catch {
    return undefined;
  }
}

/**
 * Parse a `POST /api/v1/auth/pair-codes` JSON reply (object or JSON string), including its `via` and `alt` arrays.
 * Replies for computer pairing (`machine` / `persona://link`) return `link-pair` instead of app sign-in.
 */
export function parsePairCodeReply(
  input: string | Record<string, unknown>,
  options?: ParseConnectOptions,
): ParsedConnectInput {
  let obj: Record<string, unknown>;
  if (typeof input === "string") {
    let decoded: unknown;
    try { decoded = JSON.parse(input); } catch {
      throw new Error("Enter a valid pairing link.");
    }
    if (!decoded || typeof decoded !== "object" || Array.isArray(decoded)) {
      throw new Error("Enter a valid pairing link.");
    }
    obj = decoded as Record<string, unknown>;
  } else if (input && typeof input === "object" && !Array.isArray(input)) {
    obj = input;
  } else {
    throw new Error("Enter a valid pairing link.");
  }

  const pairURLString = typeof obj.pair_url === "string" ? obj.pair_url.trim() : "";
  const linkURL = pairURLString ? extractPersonaLinkURL(pairURLString) : undefined;
  if (linkURL) return parseLinkPairResult(linkURL);
  if (typeof obj.machine === "string" && obj.machine.trim() !== "") {
    throw new Error("This is a Persona Link pairing code for running Agents on this computer.");
  }

  const fallbackParams = parseOptionalPairURLParams(pairURLString);
  const rawToken = typeof obj.token === "string" ? obj.token.trim() : (fallbackParams?.get("token")?.trim() ?? "");
  if (!rawToken || rawToken.length > 2048 || /[\u0000-\u0020\u007f]/.test(rawToken)) {
    throw new Error("This pairing link is missing its token.");
  }

  const rawURL = typeof obj.url === "string" ? obj.url.trim() : (fallbackParams?.get("url")?.trim() ?? "");
  if (!rawURL) {
    throw new Error("This pairing link is missing the Hub address.");
  }

  const rawFP = typeof obj.fp === "string" ? obj.fp.trim() : (fallbackParams?.get("fp")?.trim() ?? "");
  let rawTLS = "";
  if (typeof obj.tls_port === "number" && Number.isInteger(obj.tls_port) && obj.tls_port >= 1 && obj.tls_port <= 65535) {
    rawTLS = String(obj.tls_port);
  } else if (typeof obj.tls_port === "string") {
    rawTLS = obj.tls_port.trim();
  } else if (typeof obj.tls === "string") {
    rawTLS = obj.tls.trim();
  } else {
    rawTLS = fallbackParams?.get("tls")?.trim() ?? "";
  }

  const rawHubId = typeof obj.hub_id === "string"
    ? obj.hub_id.trim()
    : (typeof obj.hub === "string" ? obj.hub.trim() : (fallbackParams?.get("hub")?.trim() ?? ""));

  const primaryParams = new URLSearchParams({ url: rawURL });
  if (rawFP) primaryParams.set("fp", rawFP);
  if (rawTLS) primaryParams.set("tls", rawTLS);
  const resolved = resolveHubAndPin(primaryParams);
  if (!resolved) {
    throw new Error("This pairing link is missing the Hub address.");
  }

  const combinedAlt = [...stringList(obj.alt), ...(fallbackParams?.getAll("alt") ?? [])];
  const combinedVia = [...stringList(obj.via), ...(fallbackParams?.getAll("via") ?? [])];
  const { alt, via, altPins } = collectCandidates(
    combinedAlt,
    combinedVia,
    resolved.hub,
    rawFP || undefined,
    validPort(rawTLS),
    options,
  );

  const initial = new URL(resolved.hub.url);
  initial.hash = `token=${encodeURIComponent(rawToken)}`;
  return {
    kind: "hub",
    hub: resolved.hub,
    initialURL: initial.href,
    autoSignIn: true,
    ...(resolved.pin ? { pin: resolved.pin } : {}),
    ...(rawHubId ? { hubId: rawHubId } : {}),
    ...(alt.length > 0 ? { alt } : {}),
    ...(via.length > 0 ? { via } : {}),
    ...(altPins ? { altPins } : {}),
  };
}

/**
 * Parse whatever a user pastes into the desktop connection box:
 * 1. `persona://link?...` (or a CLI command containing it) -> `link-pair` (with optional suggestedHub + pin)
 * 2. JSON reply from `POST /api/v1/auth/pair-codes` -> 1-step `hub` + `#token=...` + optional `hubId`, `alt`, `via`, `pin`
 * 3. `persona://pair?...` -> 1-step `hub` + `#token=...` auto-sign-in + optional SPKI `pin`, `hubId`, `alt`, `via`
 * 4. `https://.../#token=...` or `?token=...` -> 1-step `hub` + `#token=...` auto-sign-in
 * 5. Plain Hub URL / host -> `hub` without token
 */
export function parseConnectInput(raw: string, options?: ParseConnectOptions): ParsedConnectInput {
  const trimmed = raw.trim();
  const isJSON = trimmed.startsWith("{") && trimmed.endsWith("}");
  if (!trimmed || trimmed.length > (isJSON ? MAX_JSON_INPUT_LENGTH : MAX_PLAIN_INPUT_LENGTH)) {
    throw new Error("Enter a Hub address or pairing link.");
  }
  const unquoted = stripOuterQuotes(trimmed);

  if (unquoted.startsWith("{") && unquoted.endsWith("}")) {
    return parsePairCodeReply(unquoted, options);
  }

  const linkURL = extractPersonaLinkURL(unquoted);
  if (linkURL) {
    return parseLinkPairResult(linkURL);
  }

  if (/^(?:persona|jarvis):\/\/pair(?:[/?#]|$)/i.test(unquoted)) {
    if (/[\u0000-\u001f\u007f\s]/.test(unquoted)) {
      throw new Error("Enter a valid pairing link.");
    }
    let pair: URL;
    try { pair = new URL(unquoted); } catch {
      throw new Error("Enter a valid pairing link.");
    }
    if ((pair.pathname && pair.pathname !== "/") || pair.username || pair.password || pair.port || pair.hash) {
      throw new Error("Enter a valid pairing link.");
    }
    const token = pair.searchParams.get("token")?.trim() ?? "";
    if (!token || token.length > 2048 || /[\u0000-\u0020\u007f]/.test(token)) {
      throw new Error("This pairing link is missing its token.");
    }
    const resolved = parsePairingParams(pair.searchParams, options);
    if (!resolved) {
      throw new Error("This pairing link is missing the Hub address.");
    }
    const initial = new URL(resolved.hub.url);
    initial.hash = `token=${encodeURIComponent(token)}`;
    return {
      kind: "hub",
      hub: resolved.hub,
      initialURL: initial.href,
      autoSignIn: true,
      ...(resolved.pin ? { pin: resolved.pin } : {}),
      ...(resolved.hubId ? { hubId: resolved.hubId } : {}),
      ...(resolved.alt.length > 0 ? { alt: resolved.alt } : {}),
      ...(resolved.via.length > 0 ? { via: resolved.via } : {}),
      ...(resolved.altPins ? { altPins: resolved.altPins } : {}),
    };
  }

  if (/^https?:\/\//i.test(unquoted)) {
    if (/[\u0000-\u001f\u007f\s]/.test(unquoted)) {
      throw new Error("Enter a valid HTTP or HTTPS Hub address.");
    }
    let parsedURL: URL;
    try { parsedURL = new URL(unquoted); } catch {
      throw new Error("Enter a valid HTTP or HTTPS Hub address.");
    }
    if (parsedURL.username || parsedURL.password) {
      throw new Error("The Hub address cannot contain credentials.");
    }
    const hashParams = new URLSearchParams(parsedURL.hash.replace(/^#/, ""));
    const token = hashParams.get("token")?.trim() || parsedURL.searchParams.get("token")?.trim() || "";
    if (token && !/[\u0000-\u0020\u007f]/.test(token) && token.length <= 2048) {
      const clean = new URL(parsedURL);
      clean.search = "";
      clean.hash = "";
      const pinParams = new URLSearchParams({ url: clean.href });
      const tls = parsedURL.searchParams.get("tls")?.trim() || hashParams.get("tls")?.trim() || "";
      const fp = parsedURL.searchParams.get("fp")?.trim() || hashParams.get("fp")?.trim() || "";
      if (tls) pinParams.set("tls", tls);
      if (fp) pinParams.set("fp", fp);
      const resolved = resolveHubAndPin(pinParams);
      if (!resolved) {
        throw new Error("Enter a valid HTTP or HTTPS Hub address.");
      }
      const initial = new URL(resolved.hub.url);
      initial.hash = `token=${encodeURIComponent(token)}`;
      return {
        kind: "hub",
        hub: resolved.hub,
        initialURL: initial.href,
        autoSignIn: true,
        ...(resolved.pin ? { pin: resolved.pin } : {}),
      };
    }
  }

  const hub = parseHubAddress(unquoted);
  return {
    kind: "hub",
    hub,
    initialURL: hub.url.href,
    autoSignIn: false,
  };
}
