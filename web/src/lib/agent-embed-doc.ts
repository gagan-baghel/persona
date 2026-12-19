// Builds the sandboxed `srcdoc` HTML document for Antigravity `<agent-embed>` widgets:
// - Strict `default-src 'none'` CSP (allowing only inline styles/scripts, data:/blob: images/fonts, and the local Tailwind asset when used)
// - Rewrites the exact gstatic Tailwind script reference to the locally hosted static asset
// - Maps Persona `--p-*` theme tokens to Antigravity semantic CSS variables, base typography, live theme updates (`themechange`), and ResizeObserver height reporting

import { BASE } from "./base";
import pageDefaults from "../styles.css?page-tokens";
import { CHART_TOKENS, P_TOKEN_MAP, sanitizeThemeValue, type PTokenName, type ThemeSnapshot } from "./html-runtime/theme-tokens";

export const GSTATIC_TAILWIND_URL = "https://www.gstatic.com/antigravity/web/dev/tailwindcss.min.js";
export const LOCAL_TAILWIND_PATH = "/agent-embed/tailwindcss.min.js";

export const AGENT_EMBED_NARROW_BREAKPOINT_PX = 640;
export const AGENT_EMBED_MAX_HEIGHT_NARROW = 450;
export const AGENT_EMBED_MAX_HEIGHT_WIDE = 800;
export const AGENT_EMBED_MIN_HEIGHT = 48;

export const ANTIGRAVITY_THEME_VAR_NAMES = [
  "--background",
  "--content",
  "--card",
  "--sidebar",
  "--card-border",
  "--border",
  "--foreground",
  "--muted-foreground",
  "--placeholder",
  "--code-foreground",
  "--primary",
  "--primary-foreground",
  "--secondary",
  "--secondary-foreground",
  "--accent",
  "--link",
  "--success",
  "--warning",
  "--error",
  "--chart-1",
  "--chart-2",
  "--chart-3",
  "--chart-4",
  "--chart-5",
  "--chart-6",
] as const;

const SAFE_SCRIPT_URL_RE = /^https?:\/\/[^\s"'<>`;]+$/i;
const GSTATIC_SCRIPT_TAG_RE = /<script\b([^>]*?)\bsrc\s*=\s*(["'])https:\/\/www\.gstatic\.com\/antigravity\/web\/dev\/tailwindcss\.min\.js\2([^>]*)>/gi;

/** Resolves the absolute URL for the locally hosted Tailwind runtime, respecting reverse-proxy `BASE`. */
export function localTailwindURL(
  origin = typeof window !== "undefined" ? window.location.origin : "",
  base = BASE,
): string {
  const prefix = base ? base.replace(/\/+$/, "") : "";
  const path = `${prefix}${LOCAL_TAILWIND_PATH}`;
  return origin && origin !== "null" ? `${origin.replace(/\/+$/, "")}${path}` : path;
}

/**
 * Maps Persona's live `--p-*` theme snapshot onto Antigravity's semantic CSS variables
 * (plus the underlying `--p-*` variables for compatibility). A base value the snapshot lacks is the token's default in
 * styles.css (light or dark), never a color of its own; the charts take the page's chart colors (CHART_TOKENS).
 */
export function mapPersonaToAntigravityThemeVars(snap: ThemeSnapshot): Record<string, string> {
  const dark = snap.dark;
  const defaults = dark ? pageDefaults.dark : pageDefaults.light;
  const pick = (key: PTokenName): string => sanitizeThemeValue(snap.vars[key] ?? "") || defaults[P_TOKEN_MAP[key].slice(2)] || "";

  const background = pick("--p-page");
  const card = pick("--p-surface");
  const sidebar = pick("--p-canvas");
  const cardBorder = pick("--p-border");
  const border = pick("--p-border-strong");
  const foreground = pick("--p-ink");
  const mutedForeground = pick("--p-ink-2");
  const placeholder = pick("--p-ink-3");
  const primary = pick("--p-accent");
  const primaryForeground = pick("--p-accent-ink");
  const secondary = pick("--p-inset");
  const accent = pick("--p-accent-tint");
  const success = pick("--p-green");
  const warning = pick("--p-orange");
  const error = pick("--p-red");

  const mapped: Record<string, string> = {
    "--background": background,
    "--content": background,
    "--card": card,
    "--sidebar": sidebar,
    "--card-border": cardBorder,
    "--border": border,
    "--foreground": foreground,
    "--muted-foreground": mutedForeground,
    "--placeholder": placeholder,
    "--code-foreground": foreground,
    "--primary": primary,
    "--primary-foreground": primaryForeground,
    "--secondary": secondary,
    "--secondary-foreground": foreground,
    "--accent": accent,
    "--link": primary,
    "--success": success,
    "--warning": warning,
    "--error": error,
  };
  CHART_TOKENS.forEach((token, i) => {
    const value = sanitizeThemeValue(snap.chart?.[token] ?? "");
    if (value) mapped[`--chart-${i + 1}`] = value;
  });

  for (const [k, raw] of Object.entries(snap.vars)) {
    if (!/^--p-[a-z0-9-]+$/.test(k)) continue;
    const clean = sanitizeThemeValue(String(raw ?? ""));
    if (clean) mapped[k] = clean;
  }

  return mapped;
}

/** Rewrites exact `<script src="https://www.gstatic.com/antigravity/web/dev/tailwindcss.min.js">` tags to the local URL. */
export function rewriteTailwindScriptTag(
  html: string,
  localUrl: string,
): { html: string; replaced: boolean } {
  let replaced = false;
  const safeUrl = SAFE_SCRIPT_URL_RE.test(localUrl) ? localUrl : "";
  if (!safeUrl) return { html, replaced: false };
  const next = html.replace(GSTATIC_SCRIPT_TAG_RE, (_match, before: string, quote: string, after: string) => {
    replaced = true;
    return `<script${before}src=${quote}${safeUrl}${quote}${after}>`;
  });
  return { html: next, replaced };
}

/** Builds the strict `default-src 'none'` CSP for `<agent-embed>` srcdoc frames. */
export function buildAgentEmbedCsp(allowedTailwindUrl?: string): string {
  const safeTailwind = allowedTailwindUrl && SAFE_SCRIPT_URL_RE.test(allowedTailwindUrl) ? allowedTailwindUrl : "";
  const scriptSrc = safeTailwind ? `script-src 'unsafe-inline' ${safeTailwind}` : "script-src 'unsafe-inline'";
  return [
    "default-src 'none'",
    scriptSrc,
    "style-src 'unsafe-inline'",
    "img-src data: blob:",
    "font-src data: blob:",
    "media-src 'none'",
    "connect-src 'none'",
    "frame-src 'none'",
    "child-src 'none'",
    "worker-src 'none'",
    "object-src 'none'",
    "manifest-src 'none'",
    "base-uri 'none'",
    "form-action 'none'",
  ].join("; ");
}

function escapeInlineJson(value: unknown): string {
  return JSON.stringify(value)
    .replace(/</g, "\\u003c")
    .replace(/>/g, "\\u003e")
    .replace(/&/g, "\\u0026")
    .replace(/\u2028/g, "\\u2028")
    .replace(/\u2029/g, "\\u2029");
}

function escapeAttr(value: string): string {
  return value.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

function buildThemeStyleBlock(dark: boolean, vars: Readonly<Record<string, string>>): string {
  const decls = [`color-scheme:${dark ? "dark" : "light"}`];
  for (const [k, v] of Object.entries(vars)) {
    if (!/^--[a-z0-9-]+$/.test(k)) continue;
    const clean = sanitizeThemeValue(v);
    if (clean) decls.push(`${k}:${clean}`);
  }
  return [
    `:root{${decls.join(";")}}`,
    `html,body{margin:0;padding:0;background:transparent;color:var(--foreground);font-family:var(--p-font-sans,ui-sans-serif,system-ui,-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif);}`,
    `body{font-size:0.875rem;}`,
  ].join("\n");
}

function buildShimScript(nonce: string, dark: boolean): string {
  const cfg = escapeInlineJson({ nonce, dark });
  return `(function(){
"use strict";
var CFG=${cfg};
var D=document;
var R=D.documentElement;
function syncSchemeClass(isDark){
  R.style.colorScheme=isDark?"dark":"light";
  R.classList.toggle("dark",isDark);
  R.classList.toggle("light",!isDark);
}
syncSchemeClass(!!CFG.dark);
function applyTheme(isDark,vars){
  if(typeof isDark==="boolean")syncSchemeClass(isDark);
  if(vars&&typeof vars==="object"){
    var keys=Object.keys(vars);
    for(var i=0;i<keys.length;i++){
      var k=keys[i];
      if(/^--[a-z0-9-]+$/.test(k)){
        var v=String(vars[k]);
        if(v.length<=256&&!/[;{}<>\\\\]|url\\s*\\(|@import|expression\\s*\\(|javascript:/i.test(v)){
          R.style.setProperty(k,v);
        }
      }
    }
  }
  try{window.dispatchEvent(new Event("themechange"));}catch(e){}
}
window.addEventListener("message",function(e){
  var m=e.data;
  if(!m||m.__personaAgentEmbed!==true||m.nonce!==CFG.nonce)return;
  if(m.kind==="theme")applyTheme(m.dark,m.vars);
});
var lastH=-1;
var rafId=0;
function measure(){
  rafId=0;
  var b=D.body;
  if(!b)return;
  var rect=b.getBoundingClientRect();
  var h=Math.ceil(Math.max(b.scrollHeight||0,rect?rect.height:0));
  if(h>0&&h!==lastH){
    lastH=h;
    if(window.parent&&window.parent!==window){
      window.parent.postMessage({__personaAgentEmbed:true,nonce:CFG.nonce,kind:"resize",height:h},"*");
    }
  }
}
function schedule(){
  if(rafId)return;
  if(typeof requestAnimationFrame==="function")rafId=requestAnimationFrame(measure);
  else measure();
}
function watch(){
  schedule();
  if(typeof ResizeObserver==="function"){
    var ro=new ResizeObserver(schedule);
    if(D.body)ro.observe(D.body);
    ro.observe(R);
  }
  if(typeof MutationObserver==="function"&&D.body){
    var mo=new MutationObserver(schedule);
    mo.observe(D.body,{childList:true,subtree:true,attributes:true});
  }
}
if(D.readyState==="loading")D.addEventListener("DOMContentLoaded",watch,{once:true});
else watch();
window.addEventListener("load",schedule,{once:true});
})();`;
}

export interface AgentEmbedDocumentOptions {
  html: string;
  nonce: string;
  theme: ThemeSnapshot;
  localTailwindUrl?: string;
}

function isAsciiWhitespace(ch: string): boolean {
  return ch === " " || ch === "\t" || ch === "\n" || ch === "\r" || ch === "\f";
}

function skipLeadingTrivia(html: string, start: number): number {
  let pos = start;
  while (pos < html.length) {
    while (pos < html.length && isAsciiWhitespace(html[pos])) pos++;
    if (!html.startsWith("<!--", pos)) break;
    // HTML5 abrupt-closing comments (<!--> and <!--->) and standard/bang endings (--> and --!>).
    if (html.startsWith("<!-->", pos)) {
      pos += 5;
      continue;
    }
    if (html.startsWith("<!--->", pos)) {
      pos += 6;
      continue;
    }
    const endStandard = html.indexOf("-->", pos + 4);
    const endBang = html.indexOf("--!>", pos + 4);
    if (endStandard === -1 && endBang === -1) break;
    if (endStandard !== -1 && (endBang === -1 || endStandard < endBang)) {
      pos = endStandard + 3;
    } else {
      pos = endBang + 4;
    }
  }
  return pos;
}

function matchDoctype(html: string, pos: number): number {
  if (html.slice(pos, pos + 9).toLowerCase() !== "<!doctype") return -1;
  const after = html[pos + 9];
  if (after !== undefined && !isAsciiWhitespace(after) && after !== ">") return -1;
  const close = html.indexOf(">", pos + 9);
  if (close === -1) return -1;
  const nestedOpen = html.indexOf("<", pos + 9);
  if (nestedOpen !== -1 && nestedOpen < close) return -1;
  return close + 1;
}

function matchOpeningTag(html: string, pos: number, tagName: string): number {
  const prefix = `<${tagName}`;
  if (html.slice(pos, pos + prefix.length).toLowerCase() !== prefix) return -1;
  let i = pos + prefix.length;
  if (i >= html.length || (!isAsciiWhitespace(html[i]) && html[i] !== ">")) return -1;
  while (i < html.length) {
    while (i < html.length && isAsciiWhitespace(html[i])) i++;
    if (i >= html.length) return -1;
    if (html[i] === ">") return i + 1;
    if (html[i] === "/" || html[i] === "<" || html[i] === "=" || html[i] === '"' || html[i] === "'") return -1;
    while (
      i < html.length &&
      !isAsciiWhitespace(html[i]) &&
      html[i] !== "=" &&
      html[i] !== ">" &&
      html[i] !== "/" &&
      html[i] !== "<"
    ) {
      i++;
    }
    while (i < html.length && isAsciiWhitespace(html[i])) i++;
    if (html[i] !== "=") continue;
    i++;
    while (i < html.length && isAsciiWhitespace(html[i])) i++;
    if (i >= html.length) return -1;
    const ch = html[i];
    if (ch === '"' || ch === "'") {
      const end = html.indexOf(ch, i + 1);
      if (end === -1) return -1;
      i = end + 1;
    } else {
      if (ch === ">" || ch === "<") return -1;
      while (i < html.length && !isAsciiWhitespace(html[i]) && html[i] !== ">") {
        if (html[i] === '"' || html[i] === "'" || html[i] === "<" || html[i] === "`") return -1;
        i++;
      }
    }
  }
  return -1;
}

function findPrologHeadInsertion(html: string): { mode: "in-head" | "after-html"; index: number } | null {
  let pos = skipLeadingTrivia(html, 0);
  const doctypeEnd = matchDoctype(html, pos);
  if (doctypeEnd !== -1) {
    pos = skipLeadingTrivia(html, doctypeEnd);
  }
  const htmlEnd = matchOpeningTag(html, pos, "html");
  if (htmlEnd !== -1) {
    const afterHtml = skipLeadingTrivia(html, htmlEnd);
    const headEnd = matchOpeningTag(html, afterHtml, "head");
    if (headEnd !== -1) return { mode: "in-head", index: headEnd };
    return { mode: "after-html", index: htmlEnd };
  }
  const headEnd = matchOpeningTag(html, pos, "head");
  if (headEnd !== -1) return { mode: "in-head", index: headEnd };
  return null;
}

/**
 * Produces the final sandboxed `srcdoc` HTML with strict CSP, local Tailwind rewrite,
 * Antigravity semantic theme CSS variables, base typography, live `themechange` sync,
 * and ResizeObserver height reporting injected at the very top of `<head>`.
 */
export function buildAgentEmbedDocument({
  html,
  nonce,
  theme,
  localTailwindUrl = localTailwindURL(),
}: AgentEmbedDocumentOptions): { srcDoc: string; tailwindReplaced: boolean; csp: string } {
  const withoutBom = html.replace(/^\uFEFF+/, "");
  const { html: rewrittenHtml, replaced } = rewriteTailwindScriptTag(withoutBom, localTailwindUrl);
  const csp = buildAgentEmbedCsp(replaced ? localTailwindUrl : undefined);
  const themeVars = mapPersonaToAntigravityThemeVars(theme);
  const headInjection = [
    `<meta http-equiv="Content-Security-Policy" content="${escapeAttr(csp)}">`,
    `<style data-persona-agent-embed-theme>${buildThemeStyleBlock(theme.dark, themeVars)}</style>`,
    `<script data-persona-agent-embed-shim>${buildShimScript(nonce, theme.dark)}</script>`,
  ].join("\n");

  const insertion = findPrologHeadInsertion(rewrittenHtml);
  if (insertion?.mode === "in-head") {
    const srcDoc = `${rewrittenHtml.slice(0, insertion.index)}\n${headInjection}\n${rewrittenHtml.slice(insertion.index)}`;
    return { srcDoc, tailwindReplaced: replaced, csp };
  }

  if (insertion?.mode === "after-html") {
    const srcDoc = `${rewrittenHtml.slice(0, insertion.index)}\n<head>\n${headInjection}\n</head>\n${rewrittenHtml.slice(insertion.index)}`;
    return { srcDoc, tailwindReplaced: replaced, csp };
  }

  const srcDoc = `<!DOCTYPE html>\n<html>\n<head>\n${headInjection}\n</head>\n<body>\n${rewrittenHtml}\n</body>\n</html>`;
  return { srcDoc, tailwindReplaced: replaced, csp };
}

/** Clamps reported embed height to the responsive viewport cap (<= 450px narrow, <= 800px wide). */
export function clampAgentEmbedHeight(measuredHeight: number, narrowViewport: boolean): number {
  const max = narrowViewport ? AGENT_EMBED_MAX_HEIGHT_NARROW : AGENT_EMBED_MAX_HEIGHT_WIDE;
  if (!Number.isFinite(measuredHeight) || measuredHeight <= 0) return AGENT_EMBED_MIN_HEIGHT;
  return Math.max(AGENT_EMBED_MIN_HEIGHT, Math.min(Math.ceil(measuredHeight), max));
}
