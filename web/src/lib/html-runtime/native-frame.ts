// Native sandbox `srcdoc` document builder for Desktop Tier 1 & pure-Web Lane 2B,
// plus Lane 2C cross-origin proxy URL builder (RFC 3.3, 3.4, 5.1, 5.2).
//
// Security invariants:
// - Prepends strict `default-src 'none'` CSP blocking fetch/XHR/WS/img/font/frame/base/form.
// - Injects all 25 `--p-*` semantic theme variables and hot-updates them via postMessage without reload.
// - Exposes frozen `window.persona` with `reply`, `open`, `resize`, and `host` v1.1 capability metadata.
// - Supports SEP-1865 JSON-RPC 2.0 `ui/*` postMessage communication and 50–100 ms throttled `morphdom` streaming.
import { CONTENT_MOST } from "./height";
import { serializeThemeVarsCss } from "./theme-tokens";
import type { ExecutionLane } from "./tier-router";

/** Display modes supported by the detached Electron Desktop Tier 1 WebContentsView host (PR #23456). */
export type DesktopHtmlSandboxDisplayMode = "side_panel" | "fullscreen";

export interface DesktopHtmlSandboxBounds {
  readonly x: number;
  readonly y: number;
  readonly width: number;
  readonly height: number;
}

export interface DesktopHtmlSandboxOpenOptions {
  readonly id: string;
  readonly displayMode: DesktopHtmlSandboxDisplayMode;
  readonly html: string;
  readonly nonce: string;
  readonly bounds: DesktopHtmlSandboxBounds;
  readonly dark?: boolean;
}

export interface DesktopHtmlSandboxUpdateOptions {
  readonly id: string;
  readonly html?: string;
  readonly bounds?: DesktopHtmlSandboxBounds;
  readonly displayMode?: DesktopHtmlSandboxDisplayMode;
  readonly dark?: boolean;
  readonly visible?: boolean;
}

export interface DesktopHtmlSandboxResult {
  readonly ok: boolean;
  readonly error?: string;
}

export type DesktopHtmlSandboxEvent =
  | { readonly id: string; readonly nonce: string; readonly kind: "reply"; readonly text: string }
  | { readonly id: string; readonly nonce: string; readonly kind: "open"; readonly url: string }
  | { readonly id: string; readonly nonce: string; readonly kind: "resize"; readonly height: number }
  | { readonly id: string; readonly nonce: string; readonly kind: "crashed"; readonly reason: string }
  | { readonly id: string; readonly nonce: string; readonly kind: "closed" };

export interface DesktopHtmlSandboxStatus {
  readonly mode: "electron-webrequest";
  readonly verified: boolean;
  readonly frameMarker: string;
  readonly partition: "persona-assistant-html";
}

export interface DesktopHtmlSandbox extends DesktopHtmlSandboxStatus {
  openDetached(options: DesktopHtmlSandboxOpenOptions): Promise<DesktopHtmlSandboxResult>;
  updateDetached(options: DesktopHtmlSandboxUpdateOptions): Promise<DesktopHtmlSandboxResult>;
  closeDetached(id?: string): Promise<void>;
  onEvent(callback: (event: DesktopHtmlSandboxEvent) => void): () => void;
}

/**
 * Safely narrows the optional `window.personaDesktop?.htmlSandbox` bridge without requiring
 * `spec/desktop-bridge.d.ts` changes on stacked branches.
 */
export function getDesktopHtmlSandbox(): Partial<DesktopHtmlSandbox> | undefined {
  if (typeof window === "undefined") return undefined;
  const desktop = window.personaDesktop as { readonly htmlSandbox?: Partial<DesktopHtmlSandbox> } | undefined;
  return desktop?.htmlSandbox;
}

/** Strict CSP for Tier 1 / Lane 2B opaque-origin `srcdoc` frames: zero external network or subresources. */
export function nativeSandboxCsp(allowSealedBlobs: boolean): string {
  const blob = allowSealedBlobs ? " blob:" : "";
  return [
    "default-src 'none'",
    `script-src 'unsafe-inline'${blob}`,
    `style-src 'unsafe-inline'${blob}`,
    "img-src data: blob:",
    `font-src data:${blob}`,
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

export const NATIVE_SANDBOX_CSP = nativeSandboxCsp(false);

export interface NativeSandboxDocumentOptions {
  /** User/assistant HTML payload (static or interactive, or empty when streaming via morphdom). */
  html: string;
  /** Per-instance nonce echoed on every bridge & lifecycle message. */
  nonce: string;
  /** Execution lane ("tier1" | "lane2b" | "lane2c"). */
  tier: ExecutionLane;
  /** Active dark/light flag. */
  dark: boolean;
  /** Computed `--p-*` semantic theme tokens. */
  themeVars?: Readonly<Record<string, string>>;
  /** When true, renders an empty morph root waiting for streaming `{ __personaHost: "morph" }` patches. */
  streaming?: boolean;
  /** Optional Desktop Electron detached bridge mode (uses `window.__personaDesktopSandbox` preload when present). */
  detachedDesktop?: boolean;
}

export function escapeInlineJson(value: unknown): string {
  return JSON.stringify(value).replace(/</g, "\\u003c").replace(/>/g, "\\u003e").replace(/&/g, "\\u0026");
}

/**
 * Builds the in-frame bootstrap script for Tier 1 / Lane 2B documents:
 * - Freezes `window.persona` (`reply`, `open`, `resize`, `host` v1.1)
 * - Listens for `--p-*` theme hot-updates without reloading
 * - Listens for streaming `morphdom` DOM patches (deferring `<script>` until `commit: true`)
 * - Relays `ResizeObserver` heights (clamped `[0..CONTENT_MOST]`, rAF throttled)
 */
function buildNativeBootstrapScript(nonce: string, tier: ExecutionLane, detachedDesktop: boolean): string {
  const cfg = escapeInlineJson({
    nonce,
    tier,
    contentMost: CONTENT_MOST,
    detachedDesktop,
  });
  return `(function(){
"use strict";
var CFG=${cfg};
var P=window.parent;
var D=document;
var create=Object.create;
var keysOf=Object.keys;
var NativePromise=Promise;
var desktopPost=CFG.detachedDesktop&&window.__personaDesktopSandbox&&typeof window.__personaDesktopSandbox.post==="function"?window.__personaDesktopSandbox.post.bind(window.__personaDesktopSandbox):null;
var parentPost=P&&P!==window&&typeof P.postMessage==="function"?P.postMessage.bind(P):null;
var pending=create(null);
var seq=0;
var committed=false;
function postHost(msg){
  var env=create(null);
  var ks=keysOf(msg);
  for(var i=0;i<ks.length;i++)env[ks[i]]=msg[ks[i]];
  env.n=CFG.nonce;
  if(desktopPost){
    desktopPost(env);
    return;
  }
  if(parentPost)parentPost(env,"*");
}
function callBridge(kind,value){
  return new NativePromise(function(resolve){
    var id=++seq;
    pending[id]=resolve;
    postHost({__personaBridge:true,id:id,kind:kind,value:value});
  });
}
var hostCap=Object.freeze({
  bridgeVersion:"1.1",
  displayModes:Object.freeze(["inline","side_panel","fullscreen"]),
  tier:CFG.tier,
  mcpAppsReady:true
});
var personaApi=Object.freeze({
  host:hostCap,
  reply:function(text){
    if(typeof text!=="string")return NativePromise.reject(new TypeError("persona.reply: text must be a string"));
    return callBridge("reply",text);
  },
  open:function(url){
    if(typeof url!=="string")return NativePromise.reject(new TypeError("persona.open: url must be a string"));
    return callBridge("open",url);
  },
  resize:function(h){
    var n=Number(h);
    if(Number.isFinite(n)&&n>=0&&n<=CFG.contentMost)postHost({__personaBridge:true,kind:"resize",height:Math.ceil(n)});
  }
});
try{Object.defineProperty(window,"persona",{get:function(){return personaApi;},set:undefined,configurable:false,enumerable:true});}catch(e){}

function applyTheme(dark,vars){
  if(typeof dark==="boolean")D.documentElement.style.colorScheme=dark?"dark":"light";
  if(vars&&typeof vars==="object"){
    var keys=keysOf(vars);
    for(var i=0;i<keys.length;i++){
      var k=keys[i];
      if(/^--p-[a-z0-9-]+$/.test(k)){
        var v=String(vars[k]);
        if(v.length<=256&&!/[;{}<>\\\\]|url\\s*\\(|@import|expression\\s*\\(|javascript:/i.test(v)){
          D.documentElement.style.setProperty(k,v);
        }
      }
    }
  }
}

function syncAttrs(a,b){
  var fa=a.attributes;
  for(var i=fa.length-1;i>=0;i--)if(!b.hasAttribute(fa[i].name))a.removeAttribute(fa[i].name);
  var ta=b.attributes;
  for(var j=0;j<ta.length;j++){
    var k=ta[j].name,v=ta[j].value;
    if(a.getAttribute(k)!==v)a.setAttribute(k,v);
  }
}
function morphEl(a,b){
  if(a.nodeType!==b.nodeType||(a.nodeType===1&&(a.tagName!==b.tagName||a.namespaceURI!==b.namespaceURI))){
    var c=b.cloneNode(true);
    if(a.parentNode)a.parentNode.replaceChild(c,a);
    return;
  }
  if(a.nodeType===3||a.nodeType===8){
    if(a.nodeValue!==b.nodeValue)a.nodeValue=b.nodeValue;
    return;
  }
  if(a.nodeType===1){
    syncAttrs(a,b);
    var active=D.activeElement;
    var focused=active===a||(a.tagName==="OPTION"&&typeof a.closest==="function"&&a.closest("select")===active);
    if(a.tagName==="INPUT"&&!focused){
      if(a.type!=="file"&&a.value!==b.value)a.value=b.value;
      if(a.checked!==b.checked)a.checked=b.checked;
    }else if(a.tagName==="TEXTAREA"&&!focused){
      if(a.value!==b.value)a.value=b.value;
    }else if(a.tagName==="OPTION"&&!focused){
      if(a.selected!==b.selected)a.selected=b.selected;
    }
    if(!(a.tagName==="TEXTAREA"&&focused))morphKids(a,b);
  }
}
function morphKids(fromP,toP){
  var toList=Array.prototype.slice.call(toP.childNodes);
  var targetKeys=create(null);
  for(var i=0;i<toList.length;i++){
    var t0=toList[i];
    if(t0.nodeType===1){
      var tk0=t0.getAttribute("id")||t0.getAttribute("data-key");
      if(tk0)targetKeys[tk0]=true;
    }
  }
  var keyed=create(null);
  for(var r=0;r<fromP.childNodes.length;r++){
    var ch=fromP.childNodes[r];
    if(ch.nodeType===1){
      var dk=ch.getAttribute("id")||ch.getAttribute("data-key");
      if(dk&&targetKeys[dk]&&!keyed[dk])keyed[dk]=ch;
    }
  }
  var cur=fromP.firstChild;
  for(var j=0;j<toList.length;j++){
    var t=toList[j];
    var tk=t.nodeType===1?(t.getAttribute("id")||t.getAttribute("data-key")):null;
    if(tk&&keyed[tk]){
      var m=keyed[tk];
      delete keyed[tk];
      if(m!==cur)fromP.insertBefore(m,cur);
      else cur=cur.nextSibling;
      morphEl(m,t);
      continue;
    }
    if(!cur){fromP.appendChild(t.cloneNode(true));continue;}
    var ck=cur.nodeType===1?(cur.getAttribute("id")||cur.getAttribute("data-key")):null;
    if(ck&&keyed[ck]===cur){
      fromP.insertBefore(t.cloneNode(true),cur);
      continue;
    }
    var next=cur.nextSibling;
    if(!ck&&!tk)morphEl(cur,t);
    else fromP.replaceChild(t.cloneNode(true),cur);
    cur=next;
  }
  while(cur){
    var rem=cur.nextSibling;
    fromP.removeChild(cur);
    cur=rem;
  }
}

window.addEventListener("message",function(e){
  if(P&&P!==window&&e.source!==P)return;
  var m=e.data;
  if(!m||typeof m!=="object"||m.n!==CFG.nonce)return;
  if(m.__personaSettle&&typeof pending[m.id]==="function"){
    var fn=pending[m.id];
    delete pending[m.id];
    fn(Boolean(m.ok));
    return;
  }
  if(m.__personaHost==="theme"){
    applyTheme(m.dark,m.vars);
    return;
  }
  if(m.__personaHost==="morph"){
    var root=D.getElementById("__persona_morph_root");
    var styleEl=D.getElementById("__persona_morph_style");
    if(styleEl&&typeof m.css==="string"&&styleEl.textContent!==m.css)styleEl.textContent=m.css;
    if(root&&typeof m.html==="string"){
      var tpl=D.createElement("template");
      tpl.innerHTML=m.html;
      var box=D.createElement("div");
      box.appendChild(tpl.content);
      morphKids(root,box);
    }
    if(m.commit===true&&!committed){
      committed=true;
      if(Array.isArray(m.scripts)){
        for(var i=0;i<m.scripts.length;i++){
          var sc=D.createElement("script");
          sc.textContent=String(m.scripts[i]);
          D.body.appendChild(sc);
        }
      }
    }
    reportHeight();
    return;
  }
  if(m.jsonrpc==="2.0"&&m.method==="ui/notifications/host-context-changed"&&m.params){
    applyTheme(m.params.theme==="dark",m.params.themeVars);
  }
});

var lastH=-1,asked=false;
function reportHeight(){
  asked=false;
  if(!D.body)return;
  var h=Math.ceil(D.body.getBoundingClientRect().height);
  if(h!==lastH&&h>=0&&h<=CFG.contentMost){
    lastH=h;
    postHost({__personaBridge:true,kind:"resize",height:h});
  }
}
D.addEventListener("DOMContentLoaded",function(){
  if(typeof ResizeObserver==="function"&&D.body){
    new ResizeObserver(function(){if(!asked){asked=true;requestAnimationFrame(reportHeight);}}).observe(D.body);
  }
  reportHeight();
  postHost({__personaBridge:true,kind:"ready"});
});
})();`;
}

/**
 * Builds the complete `srcdoc` HTML document for verified Electron Desktop Tier 1
 * and pure-Web Lane 2B opaque-origin sandbox frames.
 */
export function buildNativeSandboxDocument(opts: NativeSandboxDocumentOptions): string {
  const rootCss = serializeThemeVarsCss(opts.dark, opts.themeVars);
  const bootstrap = buildNativeBootstrapScript(opts.nonce, opts.tier, Boolean(opts.detachedDesktop));
  const baseStyle =
    `${rootCss}html,body{background:transparent}` +
    `body{display:flow-root;margin:0;padding:12px;font:13px/1.5 var(--p-font-sans,system-ui,-apple-system,"Segoe UI",sans-serif);color:var(--p-ink);overflow:auto;-webkit-text-size-adjust:100%}` +
    `a{color:var(--p-accent-ink);text-decoration:underline;cursor:pointer}`;
  const bodyContent = opts.streaming
    ? `<style id="__persona_morph_style"></style><div id="__persona_morph_root"></div>`
    : opts.html;

  return (
    `<!doctype html><html><head>` +
    `<meta charset="utf-8">` +
    `<meta http-equiv="Content-Security-Policy" content="${NATIVE_SANDBOX_CSP}">` +
    `<meta name="color-scheme" content="${opts.dark ? "dark" : "light"}">` +
    `<style id="__persona_theme">${baseStyle}</style>` +
    `<script>${bootstrap}</script>` +
    `</head><body>${bodyContent}</body></html>`
  );
}

/**
 * Builds the outer SEP-1865 Lane 2C proxy iframe URL on the administrator-configured `sandbox_origin`.
 * Only called after `isValidCrossOriginSandbox` has verified the origin is distinct from the Hub origin.
 */
export function buildLane2CProxyUrl(sandboxOrigin: string, nonce: string): string {
  const url = new URL("/mcp-app-proxy.html", sandboxOrigin);
  url.searchParams.set("nonce", nonce);
  url.searchParams.set("protocol", "2026-01-26");
  return url.toString();
}
