// Whether one address is a port link (lib/port-links.ts), as the preview panel's link check (lib/preview-link.ts) asks on
// every first screen. Finding the links in a reply and drawing their chips (port-links.ts) load with the chips.

export interface PortLink {
  port: number;
  /** Path, query and fragment ("/" at least). */
  path: string;
  secure: boolean;
}

/** Hosts that always mean "that computer" (URL.hostname keeps the brackets of an IPv6 address). */
const LOOPBACK = new Set(["localhost", "127.0.0.1", "0.0.0.0", "[::1]", "[::]"]);

/** The computer's name with and without .local, lowercased (iOS PortLinks.names). */
function names(hostnames: readonly string[]): Set<string> {
  const out = new Set<string>();
  for (const h of hostnames) {
    const n = h.trim().toLowerCase();
    if (!n) continue;
    out.add(n);
    if (n.endsWith(".local")) out.add(n.slice(0, -".local".length));
    else if (!n.includes(".")) out.add(`${n}.local`);
  }
  return out;
}

function parse(url: string): URL | null {
  try {
    return new URL(url);
  } catch {
    return null;
  }
}

/** The port link `url` is: http(s) to a loopback host, *.localhost, or one of `hostnames` (the computer's name),
 *  with an explicit port. Null for anything else: another host, a LAN address, no port. */
export function portLink(url: string, hostnames: readonly string[] = []): PortLink | null {
  const u = parse(url);
  if (!u || (u.protocol !== "http:" && u.protocol !== "https:")) return null;
  const host = u.hostname.toLowerCase();
  if (!(LOOPBACK.has(host) || host.endsWith(".localhost") || names(hostnames).has(host))) return null;
  // URL.port erases an explicit :80/:443 for its scheme. Read only the original authority's trailing port,
  // never a scheme default or a colon in credentials, path, query or fragment. URL still validates the address.
  const authority = /^https?:\/\/([^/?#\\]*)/i.exec(url.trim())?.[1] ?? "";
  const port = Number(u.port || /:(\d+)$/.exec(authority)?.[1]);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return null;
  return { port, path: u.pathname + u.search + u.hash || "/", secure: u.protocol === "https:" };
}
