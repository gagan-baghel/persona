// An HTML file previewed in the file viewer (docs/web/web.md "HTML preview", #1413; iOS / Mac: #1297): the page goes into a
// opaque-origin srcdoc frame with scripts and the network off until the user turns them on for this file.
// Pure; html-preview.test.ts.

import { decodeURIComponentSafe } from "./uri";

export interface PreviewPolicy {
  scripts: boolean;
  network: boolean;
}

/** The frame's sandbox: popups for links always (they open a new tab, outside the sandbox), scripts only when asked. */
export function sandboxFor(p: PreviewPolicy): string {
  const flags = ["allow-popups", "allow-popups-to-escape-sandbox"];
  if (p.scripts) flags.push("allow-scripts", "allow-forms", "allow-modals");
  return flags.join(" ");
}

/** The Content-Security-Policy put in front of the page: without the network only what the file itself holds loads. */
export function cspFor(p: PreviewPolicy): string {
  if (p.network) return "";
  const script = p.scripts ? "'unsafe-inline' 'unsafe-eval'" : "'none'";
  return `default-src 'none'; img-src data: blob:; media-src data: blob:; font-src data:; style-src 'unsafe-inline' data:; script-src ${script}; form-action 'none'`;
}

/**
 * The page with the policy and `<base target="_blank">` put first, after the doctype (before it would put the page in
 * quirks mode; the parser moves a leading <meta> into <head> anyway, ahead of anything the page loads).
 */
export function previewDocument(html: string, p: PreviewPolicy): string {
  const csp = cspFor(p);
  const inject = `${csp ? `<meta http-equiv="Content-Security-Policy" content="${csp}">` : ""}<base target="_blank">`;
  const m = /^\s*(?:<\?xml[^>]*>\s*)?(<!doctype[^>]*>)?/i.exec(html)!;
  return html.slice(0, m[0].length) + inject + html.slice(m[0].length);
}

const CSS_URL = /url\(\s*(?:"([^"]*)"|'([^']*)'|([^'")\s]+))\s*\)/gi;

function relativeCssUrls(css: string): number {
  let n = 0;
  for (const m of css.matchAll(CSS_URL)) {
    if (isRelativeRef(m[1] ?? m[2] ?? m[3] ?? "")) n++;
  }
  return n;
}

/** How many references the page makes to files beside it (they cannot load in the frame, which has no address). */
export function relativeRefs(html: string): number {
  let n = 0;
  for (const m of html.matchAll(/\s(?:src|href|poster)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^"'\s>]+))/gi)) {
    if (isRelativeRef(m[1] ?? m[2] ?? m[3] ?? "")) n++;
  }
  for (const m of html.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style>/gi)) {
    const css = m[1];
    n += cssImports(css).filter(isRelativeRef).length;
    n += relativeCssUrls(css.replace(/@import\b[^;]*;?/gi, ""));
  }
  for (const m of html.matchAll(/\sstyle\s*=\s*(?:"([^"]*)"|'([^']*)')/gi)) {
    n += relativeCssUrls(m[1] ?? m[2] ?? "");
  }
  return n;
}

/** A reference to a file beside the page (not a URL, an anchor or a protocol-relative address). */
export function isRelativeRef(url: string): boolean {
  const u = url.trim();
  return u !== "" && !/^(?:[a-z][a-z0-9+.-]*:|#|\/)/i.test(u);
}

/** Where a relative reference points, from the folder of the file that makes it ("a/b/../c.png?v=1" → "dir/a/c.png"). */
export function resolveRelative(dir: string, ref: string): string {
  const clean = decodeURIComponentSafe(ref.trim().replace(/[?#].*$/, ""));
  const parts = dir.replace(/\/+$/, "").split("/");
  for (const seg of clean.split("/")) {
    if (seg === "..") {
      if (parts.length > 1) parts.pop();
    } else if (seg !== "." && seg !== "") parts.push(seg);
  }
  return parts.join("/") || "/";
}

/** Every url(...) in a style sheet, rewritten by `to` (which returns the replacement, or null to leave it). */
export async function rewriteCssUrls(css: string, to: (url: string) => Promise<string | null> | string | null): Promise<string> {
  let result = "";
  let cursor = 0;
  for (const match of css.matchAll(CSS_URL)) {
    const url = await to(match[1] ?? match[2] ?? match[3]);
    result += css.slice(cursor, match.index) + (url === null ? match[0] : `url("${url}")`);
    cursor = match.index + match[0].length;
  }
  return result + css.slice(cursor);
}

/** `@import "x.css"` / `@import url(x.css)` targets in a style sheet. */
export function cssImports(css: string): string[] {
  return [...css.matchAll(/@import\s+(?:url\(\s*)?['"]?([^'")\s;]+)/gi)].map((m) => m[1]);
}

const SCRIPT_TAG_RE = /<script\b/i;
const DATA_ONLY_SCRIPT_TYPES = new Set(["application/json", "application/ld+json", "importmap"]);

/** Reports whether the HTML document contains executable script tags (ignoring JSON/importmap data blocks). */
export function hasScripts(html: string): boolean {
  if (!SCRIPT_TAG_RE.test(html)) return false;
  if (typeof DOMParser === "undefined") return true;
  const doc = new DOMParser().parseFromString(html, "text/html");
  for (const script of doc.querySelectorAll("script")) {
    const type = script.getAttribute("type")?.trim().toLowerCase() ?? "";
    if (type && DATA_ONLY_SCRIPT_TYPES.has(type)) continue;
    return true;
  }
  return false;
}
