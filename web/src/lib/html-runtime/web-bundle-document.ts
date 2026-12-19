import { parse } from "es-module-lexer/js";
import type { WebBundlePayload } from "../extension-web-bundle";
import { buildVerifiedBundleAssets, decodeText, normalizeBundleAssetPath, resolveBundlePath } from "./bundle-assets";
import { BUNDLE_PAYLOAD_BYTES_MOST } from "./limits";
import { escapeInlineJson, nativeSandboxCsp } from "./native-frame";
import { FRAME_SANDBOX } from "./sanitize";
import { serializeThemeVarsCss, type ThemeSnapshot } from "./theme-tokens";
import bootstrap from "./web-bundle-guest.js?raw";

export const WEB_BUNDLE_FRAME_NAME = "persona-html-sandbox:web-bundle";

const policy = `<meta http-equiv="Content-Security-Policy" content="${nativeSandboxCsp(true)}"><meta name="referrer" content="no-referrer"><meta http-equiv="x-dns-prefetch-control" content="off">`;

function sealedPath(base: string, reference: string): string {
  const path = resolveBundlePath(base, reference);
  if (!path) throw new Error("Invalid bundle reference");
  return path;
}

function source(files: Record<string, string> | undefined, path: string): string {
  if (!files || !Object.hasOwn(files, path)) throw new Error("Missing bundle resource");
  return files[path];
}

export function buildWebBundleDocument(payload: WebBundlePayload, nonce: string, theme: ThemeSnapshot, desktop: boolean, title = ""): string {
  const { entry, html, resources } = payload;
  if (normalizeBundleAssetPath(entry) !== entry) throw new Error("Invalid bundle entry");
  const assets = buildVerifiedBundleAssets(payload.assets);
  const modules = new Map<string, string>();
  let remaining = BUNDLE_PAYLOAD_BYTES_MOST;
  function inline(text: string) {
    remaining -= text.length;
    if (remaining < 0) throw new Error("Bundle expansion limit");
    return text;
  }
  function asset(base: string, ref: string) {
    const url = assets.get(sealedPath(base, ref));
    if (!url || url.startsWith("data:application/json;")) throw new Error("Invalid bundle asset");
    return inline(url);
  }
  function moduleName(path: string, nativeJson = false): string {
    const key = `${nativeJson ? "json" : "module"}:${path}`;
    if (modules.has(key)) return key;
    const url = assets.get(path);
    if (url?.startsWith("data:application/json;base64,")) {
      const data = decodeText(url.slice(url.indexOf(",") + 1));
      modules.set(key, nativeJson ? data : `export default JSON.parse(${JSON.stringify(data)})`);
    } else {
      modules.set(key, "");
      modules.set(key, rewriteScript(path, source(resources?.scripts, path)));
    }
    return key;
  }
  function rewriteScript(path: string, code: string): string {
    const [imports] = parse(code);
    const parts = [];
    let start = 0;
    for (const spec of imports) {
      if (spec.d === -2) continue;
      if (!spec.n) throw new Error("Bundle imports must name a sealed file");
      const name = moduleName(sealedPath(path, spec.n), spec.a !== -1 && spec.n.endsWith(".json"));
      parts.push(code.slice(start, spec.s), spec.d === -1 ? name : JSON.stringify(name));
      start = spec.e;
    }
    return parts.join("") + code.slice(start);
  }
  const importing = new Set<string>();
  function sheet(path: string): string {
    if (importing.has(path)) throw new Error("Circular stylesheet import");
    importing.add(path);
    const text = inline(source(resources?.styles, path));
    const result = rewriteCss(path, text);
    importing.delete(path);
    return result;
  }
  function rewriteCss(path: string, css: string): string {
    return css.replace(/@import\s+(?:url\(\s*)?(['"]?)([^'"()\s;]+)\1\s*\)?\s*;|url\(\s*(['"]?)([^'"()\s]+)\3\s*\)/gi,
      (original, _quote, file: string, _delimiter, ref: string) => {
        if (file) return sheet(sealedPath(path, file));
        if (ref.startsWith("#")) return original;
        return `url("${asset(path, ref)}")`;
      });
  }

  const doc = document.implementation.createHTMLDocument();
  const root = doc.documentElement;
  root.innerHTML = html;
  root.querySelectorAll("base, meta[http-equiv], iframe, frame, object, embed, script[type=importmap]").forEach(node => node.remove());
  for (const node of root.querySelectorAll("*")) {
    for (const attr of ["ping", "srcset", "action", "formaction", "poster", "background"]) node.removeAttribute(attr);
    if (node.hasAttribute("style")) node.setAttribute("style", rewriteCss(entry, node.getAttribute("style")!));
    if (node.localName === "link") {
      if (node.getAttribute("rel")?.toLowerCase() !== "stylesheet") { node.remove(); continue; }
      const style = doc.createElement("style");
      style.textContent = sheet(sealedPath(entry, node.getAttribute("href") ?? "")).replace(/<\/style/gi, "<\\/style");
      node.replaceWith(style);
    } else if (node.localName === "style") {
      node.textContent = rewriteCss(entry, node.textContent ?? "").replace(/<\/style/gi, "<\\/style");
    } else if (node.localName === "script") {
      const type = node.getAttribute("type")?.toLowerCase();
      if (type === "application/json") continue;
      const file = node.getAttribute("src");
      const path = file === null ? entry : sealedPath(entry, file);
      const code = file !== null && type === "module" ? `import "${moduleName(path)}"` :
        rewriteScript(path, file === null ? node.textContent ?? "" : inline(source(resources?.scripts, path)));
      node.removeAttribute("src");
      node.textContent = code.replace(/<\/script/gi, "<\\/script");
      if (file && type !== "module" && node.hasAttribute("defer")) root.querySelector("body")!.append(node);
    } else {
      for (const attr of ["src", "href", "xlink:href"]) {
        const ref = node.getAttribute(attr);
        if (ref === null || ref.startsWith("#")) continue;
        if (node.localName === "a" || node.localName === "area") node.removeAttribute(attr);
        else node.setAttribute(attr, asset(entry, ref));
      }
    }
  }
  const config = escapeInlineJson({ nonce, desktop, dark: theme.dark, vars: theme.vars, modules: [...modules] });
  const tokens = serializeThemeVarsCss(theme.dark, theme.vars);
  const head = `${policy}<style>${tokens}body{margin:0;color:var(--p-ink);font-family:var(--p-font-sans)}</style><script>${bootstrap}(${config})</script>`;
  root.querySelector("head")!.insertAdjacentHTML("afterbegin", head);
  const guest = `<!doctype html>${root.outerHTML}`;
  if (desktop) return guest;
  const inner = doc.createElement("iframe");
  inner.title = title;
  inner.name = WEB_BUNDLE_FRAME_NAME;
  inner.setAttribute("sandbox", FRAME_SANDBOX);
  inner.setAttribute("referrerpolicy", "no-referrer");
  inner.srcdoc = guest;
  return `<!doctype html>${policy}<style>body{margin:0}iframe{display:block;width:100%;height:100vh;border:0}</style>${inner.outerHTML}`;
}
