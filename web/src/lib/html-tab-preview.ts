import { dirName, resolveRef } from "./files";
import { previewDocument, sandboxFor, type PreviewPolicy } from "./html-preview";
import { htmlFileViewPath, isHtmlFilePath } from "./machine-route";

const DEFAULT_TAB_POLICY: PreviewPolicy = { scripts: false, network: false };
const XLINK_NS = "http://www.w3.org/1999/xlink";
const EXTERNAL_URL_RE = /^(?:https?:)?\/\//i;
const TOP_TARGETS = new Set(["_top", "_parent"]);

/** Trims leading/trailing C0 controls and ASCII space and strips tabs/newlines per WHATWG URL parsing; null if other control chars remain. */
function cleanNavUrl(raw: string): string | null {
  let start = 0;
  let end = raw.length;
  while (start < end && raw.charCodeAt(start) <= 0x20) start++;
  while (end > start && raw.charCodeAt(end - 1) <= 0x20) end--;
  let out = "";
  for (let i = start; i < end; i++) {
    const code = raw.charCodeAt(i);
    if (code === 0x09 || code === 0x0a || code === 0x0d) continue;
    if (code < 0x20 || code === 0x7f) return null;
    out += raw[i];
  }
  return out;
}

/** Returns the sandbox flags for the dedicated machine HTML tab viewer under the active policy. */
export function sandboxForTab(policy: PreviewPolicy): string {
  // Keep the same opaque-origin isolation as HtmlPreview while letting top-level report links navigate the tab.
  return `${sandboxFor(policy)} allow-top-navigation-by-user-activation`;
}

export const htmlTabSandbox = sandboxForTab(DEFAULT_TAB_POLICY);

/** Resolves a report link on the same machine and keeps its fragment for navigation. */
export function resolveRelativeMachinePath(filePath: string, href: string): { path: string; hash: string } | null {
  const path = resolveRef(dirName(filePath), href);
  if (!path) return null;
  const hash = href.indexOf("#");
  return { path, hash: hash < 0 ? "" : href.slice(hash) };
}

/** Sanitizes redirects/schemes and rewrites links inside a machine HTML file without baking in CSP/policy headers yet. */
export function rewriteHtmlTabLinks(
  rawHtml: string,
  mid: string,
  filePath: string,
  downloadUrlOf: (path: string) => string,
): { html: string; title: string } {
  const doc = new DOMParser().parseFromString(rawHtml, "text/html");
  for (const node of doc.querySelectorAll("base")) node.remove();
  for (const node of doc.querySelectorAll("meta[http-equiv]")) {
    if ((node.getAttribute("http-equiv") ?? "").trim().toLowerCase() === "refresh") node.remove();
  }

  for (const link of doc.querySelectorAll("a, area")) {
    const hasHref = link.hasAttribute("href");
    const hasXlinkNs = link.hasAttributeNS(XLINK_NS, "href");
    const hasXlinkAttr = link.hasAttribute("xlink:href");
    if (!hasHref && !hasXlinkNs && !hasXlinkAttr) continue;
    const rawHref = hasHref
      ? (link.getAttribute("href") ?? "")
      : hasXlinkNs
        ? (link.getAttributeNS(XLINK_NS, "href") ?? "")
        : (link.getAttribute("xlink:href") ?? "");
    link.removeAttributeNS(XLINK_NS, "href");
    link.removeAttribute("xlink:href");
    const href = cleanNavUrl(rawHref);
    if (href === null) {
      link.removeAttribute("href");
      link.removeAttribute("target");
      continue;
    }
    if (href.startsWith("#")) {
      link.setAttribute("href", `about:srcdoc${href}`);
      link.setAttribute("target", "_self");
      continue;
    }
    const target = resolveRelativeMachinePath(filePath, href);
    if (target) {
      const html = isHtmlFilePath(target.path);
      link.setAttribute("href", (html ? htmlFileViewPath(mid, target.path) : downloadUrlOf(target.path)) + target.hash);
      link.setAttribute("target", html ? "_top" : "_blank");
    } else if (EXTERNAL_URL_RE.test(href)) {
      link.setAttribute("href", href);
      link.setAttribute("target", "_blank");
    } else {
      link.removeAttribute("href");
      link.removeAttribute("target");
      continue;
    }
    link.setAttribute("rel", "noopener noreferrer");
  }

  for (const form of doc.querySelectorAll("form")) {
    const rawTarget = (form.getAttribute("target") ?? "").trim().toLowerCase();
    if (TOP_TARGETS.has(rawTarget)) form.setAttribute("target", "_blank");
    if (form.hasAttribute("action")) {
      const action = cleanNavUrl(form.getAttribute("action") ?? "");
      if (action && EXTERNAL_URL_RE.test(action)) {
        form.setAttribute("action", action);
        form.setAttribute("target", "_blank");
        form.setAttribute("rel", "noopener noreferrer");
      } else {
        form.removeAttribute("action");
      }
    }
  }

  for (const control of doc.querySelectorAll("[formaction], [formtarget]")) {
    const rawTarget = (control.getAttribute("formtarget") ?? "").trim().toLowerCase();
    if (TOP_TARGETS.has(rawTarget)) control.setAttribute("formtarget", "_blank");
    if (control.hasAttribute("formaction")) {
      const action = cleanNavUrl(control.getAttribute("formaction") ?? "");
      if (action && EXTERNAL_URL_RE.test(action)) {
        control.setAttribute("formaction", action);
        control.setAttribute("formtarget", "_blank");
      } else {
        control.removeAttribute("formaction");
      }
    }
  }

  return { html: `<!doctype html>\n${doc.documentElement.outerHTML}`, title: doc.title.trim() };
}

/** Prepares report HTML for the sandboxed tab under the requested script/network policy, including links to companion files. */
export function rewriteHtmlForSandboxedTab(
  rawHtml: string,
  mid: string,
  filePath: string,
  downloadUrlOf: (path: string) => string,
  policy: PreviewPolicy = DEFAULT_TAB_POLICY,
): { html: string; title: string } {
  const rewritten = rewriteHtmlTabLinks(rawHtml, mid, filePath, downloadUrlOf);
  return { html: previewDocument(rewritten.html, policy), title: rewritten.title };
}
