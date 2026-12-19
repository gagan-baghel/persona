// Links to a port of the computer an agent runs on (docs/operations/ports.md "Recognizing links in replies"; the
// same rules as iOS's PortLinks): what an agent prints for the dev server it started (http://localhost:5173/,
// http://127.0.0.1:8000/docs, http://0.0.0.0:3000, http://[::1]:4173, the computer's own name, or a bare
// localhost:3000/x), which the web shows in the preview panel (docs/web/preview.md), never on this computer's localhost.

import { portLink, type PortLink } from "./port-link";

export { portLink, type PortLink };

/** The most chips one answer gets: a reply listing more ports is a table, not a server it just started. */
export const MAX_PORT_LINKS = 8;

/** Start of an HTTP(S) URL; its whole envelope owns any addresses in its path, query or fragment. */
const SCHEME_START = /\bhttps?:\/\//gi;
/** Hard prose boundaries. Balanced ASCII parentheses/brackets belong to the URL instead. */
// i18n-ignore: CJK punctuation that ends a URL in an agent's reply
const URL_BOUNDARY = /[\s<>"'`{}，。；！？、（）「」]/;
/** Bare `localhost:3000/x`, as servers often print it; not part of a longer name (`mylocalhost:3000`) or path. */
const BARE = /(^|[^A-Za-z0-9_./:@-])((?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\]):\d{1,5}(?:\/[A-Za-z0-9_.~!$&'()*+,;=:@%/?#-]*)?)/g;
/** Bare links can include the closing parenthesis of the surrounding sentence. */
const BARE_TRAILING = /[.,;:!?)]+$/;

const same = (a: PortLink, b: PortLink) => a.port === b.port && a.path === b.path && a.secure === b.secure;

/** The port links in `text`, in order, one per port and path, at most MAX_PORT_LINKS. */
export function portLinks(text: string, hostnames: readonly string[] = []): PortLink[] {
  if (!text.includes(":")) return [];
  const out: PortLink[] = [];
  const add = (l: PortLink | null) => {
    if (l && out.length < MAX_PORT_LINKS && !out.some((x) => same(x, l))) out.push(l);
  };
  const found: { at: number; end: number; link: PortLink | null }[] = [];
  let urlEnd = 0;
  for (const m of text.matchAll(SCHEME_START)) {
    if (m.index < urlEnd) continue; // a scheme inside another URL is not another link
    const closers: string[] = [];
    for (urlEnd = m.index + m[0].length; urlEnd < text.length; urlEnd++) {
      const ch = text[urlEnd];
      if (URL_BOUNDARY.test(ch)) break;
      if (ch === "(") closers.push(")");
      else if (ch === "[") closers.push("]");
      else if ((ch === ")" || ch === "]") && closers.pop() !== ch) break;
    }
    // Unmatched closing delimiters ended the envelope above; balanced ones are part of its path.
    const s = text.slice(m.index, urlEnd).replace(/[.,;:!?]+$/, "");
    found.push({ at: m.index, end: urlEnd, link: portLink(s, hostnames) });
  }
  for (const m of text.matchAll(BARE)) {
    const at = m.index + m[1].length;
    if (found.some((f) => at < f.end && at >= f.at)) continue;
    found.push({ at, end: at + m[2].length, link: portLink(`http://${m[2].replace(BARE_TRAILING, "")}`) });
  }
  for (const f of found.sort((a, b) => a.at - b.at)) add(f.link);
  return out;
}

/** What a chip says: `:5173`, with the path when the link has one (`:8000/docs`), cut at 24 characters. */
export function portLabel(l: PortLink): string {
  const path = l.path === "/" ? "" : l.path;
  return `:${l.port}${[...path].length > 24 ? [...path].slice(0, 23).join("") + "…" : path}`;
}

/** The address a port link stands for on its computer, for copying. */
export function portURL(l: PortLink): string {
  return `${l.secure ? "https" : "http"}://localhost:${l.port}${l.path}`;
}
