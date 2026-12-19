import { parsePairingParams } from "./connect-input.js";
import type { ParsedPairingParams } from "./connect-input.js";
import type { HubAddress } from "./urls.js";

export interface AppPairingOptions {
  /** Expected primary hub_id of the currently connected group; rejects links naming a different hub. */
  readonly hubId?: string;
  /** Allow loopback `http://` `via` candidates in non-packaged development builds. */
  readonly allowLoopbackHTTP?: boolean;
}

/** The hub-hosted login exchanges a temporary app-pairing token for a device credential in its own encrypted session. */
export function appPairingURL(hub: HubAddress, raw: string, options?: AppPairingOptions): string | undefined {
  if (!raw || /[\u0000-\u001f\u007f\s]/.test(raw)) return undefined;
  let link: URL;
  try { link = new URL(raw); } catch { return undefined; }
  if (link.protocol !== "persona:" && link.protocol !== "jarvis:") return undefined;
  if (link.host !== "pair" || (link.pathname && link.pathname !== "/") || link.username || link.password || link.port || link.hash) return undefined;
  const address = link.searchParams.get("url");
  const token = link.searchParams.get("token");
  if (!address || !token || address.length > 2048 || token.length > 2048 || /[\u0000- \u007f]/.test(token)) return undefined;
  let resolved: ParsedPairingParams | undefined;
  try {
    resolved = parsePairingParams(link.searchParams, {
      allowLoopbackHTTP: options?.allowLoopbackHTTP ?? false,
    });
  } catch {
    return undefined;
  }
  if (!resolved) return undefined;
  const expectedHubId = options?.hubId?.trim();
  if (expectedHubId && resolved.hubId && expectedHubId !== resolved.hubId) {
    return undefined;
  }
  const matchesPrimary = resolved.hub.url.href === hub.url.href;
  const matchesAlt = resolved.alt.some(candidate => candidate.url.href === hub.url.href);
  const matchesVia = Boolean(resolved.hubId) && resolved.via.some(candidate => candidate.url.href === hub.url.href);
  if (!matchesPrimary && !matchesAlt && !matchesVia) return undefined;
  const target = new URL(hub.url);
  target.searchParams.set("token", token);
  // Never log or expose this temporary token to the main process. The web takes it out of its address bar on startup.
  return target.href;
}
