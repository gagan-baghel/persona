import { linkRoute } from "../../lib/links";
import { splitCode, trimURL } from "../../ui/Markdown";

// The same bare-URL boundary as the chat Markdown's linkify: a link ends at whitespace or any non-ASCII character.
const BARE = /(^|[^\x21-\x7e]|[\s(])(https?:\/\/[\x21-\x7e]+)/g;
const LAST_SEGMENT = 24;

/** A long web address as a short label: its host (with a port other than the scheme's own, which names another site
 *  on that host) and last path segment ("example.com/…/report", "example.com:8080/…/report"). */
export function shortLinkLabel(url: string): string {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return url;
  }
  const host = parsed.host.replace(/^www\./, "");
  const parts = parsed.pathname.split("/").filter(Boolean);
  let last = parts.at(-1) ?? "";
  try {
    last = decodeURIComponent(last);
  } catch {
    // keep the escaped form
  }
  if (last.length > LAST_SEGMENT) last = last.slice(0, LAST_SEGMENT - 1) + "…";
  if (!last) return host;
  return parts.length === 1 && !parsed.search ? `${host}/${last}` : `${host}/…/${last}`;
}

/** A plain text (not Markdown) in order, each bare web address a part of its own with its `url`, found as the chat's
 *  linkify finds one: trailing punctuation and an unbalanced closing bracket stay text (trimURL). */
export function bareLinkParts(text: string): { text: string; url?: string }[] {
  const parts: { text: string; url?: string }[] = [];
  let at = 0;
  for (const m of text.matchAll(BARE)) {
    const start = (m.index ?? 0) + m[1].length;
    const url = trimURL(m[2]);
    if (start > at) parts.push({ text: text.slice(at, start) });
    parts.push({ text: url, url });
    at = start + url.length;
  }
  if (at < text.length) parts.push({ text: text.slice(at) });
  return parts;
}

/** Writes bare web addresses outside code as Markdown links with short labels. Links to a Persona page stay bare:
 *  the chat Markdown already names them (a task by its title, a conversation by its name). */
export function shortenBareLinks(md: string): string {
  return splitCode(md)
    .map((part, i) => i % 2 ? part : part.replace(BARE, (match, pre: string, url: string, offset: number, all: string) => {
      if (pre === "(" && all.slice(Math.max(0, offset - 1), offset + 1) === "](") return match;
      const href = trimURL(url);
      if (/[<>]/.test(href) || linkRoute(href).kind !== "web") return match;
      const label = shortLinkLabel(href).replace(/[[\]\\]/g, "\\$&");
      return `${pre}[${label}](<${href}>)${url.slice(href.length)}`;
    }))
    .join("");
}
