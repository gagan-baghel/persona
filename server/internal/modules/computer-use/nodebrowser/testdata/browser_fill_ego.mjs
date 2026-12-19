// A fake `ego-browser nodejs` for the secret fill tests (browser_fill_test.go): it runs the script on stdin with a
// task space whose pages live in a JSON file (PERSONA_FAKE_EGO_STATE), so the node's processes (the wrapped script, a
// fill, a clearing) see one browser, as with ego. Pages hold flat lists of fields; a field may sit in a frame of
// another origin, or in the open shadow root of a host field (its "shadow" list), and a frame marked oopif runs in a
// renderer of its own (another site), which page.cdp does not reach. page.cdp answers the few methods the node's own
// processes use (fakeCdp). Each process's script is saved in PERSONA_FAKE_EGO_SCRIPTS, for the tests to read what
// went where.
import { appendFileSync, readFileSync, writeFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";

const statePath = process.env.PERSONA_FAKE_EGO_STATE;
const source = readFileSync(0, "utf8");
if (process.env.PERSONA_FAKE_EGO_SCRIPTS) {
  mkdirSync(process.env.PERSONA_FAKE_EGO_SCRIPTS, { recursive: true });
  writeFileSync(join(process.env.PERSONA_FAKE_EGO_SCRIPTS, `${Date.now()}-${process.pid}.js`), source);
}
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
const load = () => JSON.parse(readFileSync(statePath, "utf8"));
const save = (s) => writeFileSync(statePath, JSON.stringify(s, null, 1));
const log = (o) => { if (process.env.PERSONA_FAKE_EGO_LOG) appendFileSync(process.env.PERSONA_FAKE_EGO_LOG, JSON.stringify(o) + "\n"); };
const originOf = (url) => { try { return new URL(url).origin; } catch (e) { return "null"; } };

// ---- a tiny DOM over a page's fields ----

class FakeEvent { constructor(type) { this.type = type; } }
class FakeElement {
  constructor(doc, data, root) {
    this.ownerDocument = doc; this.data = data; this.tagName = (data.tag || "INPUT").toUpperCase(); this.root = root;
    if (data.shadow) this.shadowRoot = new FakeShadowRoot(doc, this, data.shadow);
  }
  getAttribute(n) { if (n === "type") return this.data.type ?? null; if (n === "id") return this.data.id ?? null; if (n === "name") return this.data.name ?? null; return this.data.attrs?.[n] ?? null; }
  setAttribute(n, v) { if (n === "type") this.data.type = String(v); else (this.data.attrs ||= {})[n] = String(v); }
  removeAttribute(n) { if (this.data.attrs) delete this.data.attrs[n]; }
  get disabled() { return !!this.data.disabled; }
  get readOnly() { return !!this.data.readonly; }
  get maxLength() { return this.data.maxlength ?? -1; }
  get type() { return (this.data.type || "text").toLowerCase(); }
  get src() { return this.data.src ?? ""; }
  dispatchEvent(e) { (this.data.events ||= []).push(e.type); return true; }
  focus() { this.ownerDocument.focus(this); }
  select() {}
  get contentDocument() { return this.child && this.child.sameOrigin ? this.child.doc : null; }
}
class FakeInput extends FakeElement {}
Object.defineProperty(FakeInput.prototype, "value", { get() { return this.data.value ?? ""; }, set(v) { this.data.value = String(v); } });
class FakeTextArea extends FakeInput {}
const fakeWindow = { HTMLInputElement: FakeInput, HTMLTextAreaElement: FakeTextArea, Event: FakeEvent };
const makeElement = (doc, f, root) => f.tag === "TEXTAREA" ? new FakeTextArea(doc, f, root) : (f.tag && f.tag !== "INPUT" ? new FakeElement(doc, f, root) : new FakeInput(doc, f, root));

// An open shadow root: its elements' focus shows on the host in the document (activeElement), as in the DOM.
class FakeShadowRoot {
  constructor(doc, host, fields) { this.host = host; this.activeElement = null; this.elements = fields.map((f) => makeElement(doc, f, this)); }
  querySelectorAll(sel) { return this.elements.filter((el) => sel.split(",").some((s) => matches(el, s))); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}
// withShadow is els with the elements of their shadow roots, as ego's CSS targets reach them.
const withShadow = (els) => els.flatMap((el) => el.shadowRoot ? [el, ...withShadow(el.shadowRoot.elements)] : [el]);

function matches(el, sel) {
  if (sel.trim() === "*") return true;
  const m = /^([a-zA-Z]*)(#[\w-]+)?((?:\[[^\]]+\])*)$/.exec(sel.trim());
  if (!m) throw new Error("fake ego: selector " + sel);
  if (m[1] && el.tagName !== m[1].toUpperCase()) return false;
  if (m[2] && el.getAttribute("id") !== m[2].slice(1)) return false;
  for (const a of m[3].match(/\[[^\]]+\]/g) || []) {
    const am = /^\[([\w-]+)(?:="([^"]*)")?\]$/.exec(a);
    const got = el.getAttribute(am[1]);
    if (am[2] === undefined ? got === null : got !== am[2]) return false;
  }
  return true;
}

class FakeDocument {
  constructor(origin, fields, top) {
    this.origin = origin;
    this.defaultView = fakeWindow;
    this.body = new FakeElement(this, { tag: "BODY" });
    this.documentElement = new FakeElement(this, { tag: "HTML" });
    this.activeElement = this.body;
    this.top = top || this;
    this.elements = fields.map((f) => {
      if (f.tag === "IFRAME") {
        const el = new FakeElement(this, f);
        el.child = { sameOrigin: f.origin === origin, doc: new FakeDocument(f.origin, f.fields || [], this.top) };
        return el;
      }
      return makeElement(this, f);
    });
  }
  get location() { return { origin: this.origin, href: this.origin + "/" }; }
  focus(el) {
    for (; el.root; el = el.root.host) el.root.activeElement = el;
    this.activeElement = el;
    let doc = this;
    while (doc !== this.top) { // the frames above take focus on the iframe that holds it
      const holder = this.top.allFrames().find((f) => f.child.doc === doc);
      holder.ownerDocument.activeElement = holder;
      doc = holder.ownerDocument;
    }
  }
  allFrames() {
    const out = [];
    for (const el of this.elements) if (el.tagName === "IFRAME") out.push(el, ...el.child.doc.allFrames());
    return out;
  }
  querySelectorAll(sel) { return this.elements.filter((el) => sel.split(",").some((s) => matches(el, s))); }
  querySelector(sel) { return this.querySelectorAll(sel)[0] || null; }
}

// ---- pages ----

function docOf(state, label) {
  const p = state.pages[label];
  if (!p) throw new Error("fake ego: no page " + label);
  const doc = new FakeDocument(originOf(p.url), p.fields);
  const restore = (d) => { if (p.active) { const [frameIdx, id] = p.active; const target = locate(doc, (el) => el.data.id === id, frameIdx); if (target) target.focus(); } };
  restore(doc);
  return { p, doc };
}

// locate finds an element anywhere: the top document first, then every frame, open shadow roots included (as ego's
// actions search them).
function locate(doc, test) {
  const top = withShadow(doc.elements).find((el) => el.tagName !== "IFRAME" && test(el));
  if (top) return top;
  for (const f of doc.allFrames()) {
    const hit = withShadow(f.child.doc.elements).find((el) => el.tagName !== "IFRAME" && test(el));
    if (hit) return hit;
  }
  return null;
}

function resolve(state, doc, label, target) {
  const ref = /^(?:@|ref=)(\d+)$/.exec(target);
  if (ref) {
    const r = state.refs[ref[1]];
    if (!r || r.page !== label) throw new Error("Stale ref: " + target);
    const el = locate(doc, (el) => el.data.id === r.id);
    if (!el) throw new Error("Stale ref: " + target);
    return el;
  }
  const el = locate(doc, (el) => matches(el, target));
  if (!el) throw new Error("fake ego: no element for " + target);
  return el;
}

function remember(p, el) { p.active = [0, el.data.id]; }

// rememberFocus keeps the focused field, inside open shadow roots and frames too, for the next process.
function rememberFocus(p, doc) {
  let active = doc.activeElement;
  for (;;) {
    if (active && active.shadowRoot && active.shadowRoot.activeElement) active = active.shadowRoot.activeElement;
    else if (active && active.tagName === "IFRAME" && active.child) active = active.child.doc.activeElement;
    else break;
  }
  if (active && active.data && active.data.id) remember(p, active);
}

// ---- the debugging protocol, as page.cdp sends it to the page's own session ----

const worlds = new Map(); // an isolated world's execution context id → its frame's id, for this process
let nextWorld = 100;
const frameIdOf = (el) => "frame-" + el.data.id;
const frameOf = (doc, frameId) => doc.allFrames().find((f) => frameIdOf(f) === frameId) || null;
const inside = (doc, fn) => {
  const saved = [globalThis.document, globalThis.location];
  globalThis.document = doc;
  globalThis.location = doc.location;
  try { return fn(); } finally { [globalThis.document, globalThis.location] = saved; }
};
const byValue = (v) => ({ type: typeof v, value: v === undefined ? undefined : JSON.parse(JSON.stringify(v)) });
function worldDoc(doc, contextId) {
  const f = frameOf(doc, worlds.get(contextId));
  if (!f) throw new Error("Cannot find context with specified id");
  return f.child.doc;
}
function anyElement(doc, id) {
  for (const d of [doc, ...doc.allFrames().map((f) => f.child.doc)]) {
    const el = d.elements.find((x) => x.data.id === id);
    if (el) return el;
  }
  return null;
}

function fakeCdp(s, p, doc, method, params) {
  if (s.failClear && source.includes("let cleared = 0")) throw new Error("fake ego: the page did not answer");
  log({ cdp: method, pid: process.pid });
  switch (method) {
    case "Page.getFrameTree": {
      const tree = (d, id) => ({ frame: { id, securityOrigin: d.origin },
        childFrames: d.elements.filter((el) => el.tagName === "IFRAME" && !el.data.oopif).map((el) => tree(el.child.doc, frameIdOf(el))) });
      return { frameTree: tree(doc, "main") };
    }
    case "Runtime.evaluate": {
      const target = params.contextId === undefined ? doc : worldDoc(doc, params.contextId);
      const out = inside(target, () => (0, eval)(params.expression));
      if (!params.returnByValue && out instanceof FakeElement) return { result: { type: "object", subtype: "node", objectId: "node:" + out.data.id } };
      return { result: byValue(out) };
    }
    case "DOM.describeNode": {
      const el = anyElement(doc, String(params.objectId || "").replace(/^node:/, ""));
      if (!el) throw new Error("Could not find node with given id");
      return { node: { nodeName: el.tagName, ...(el.tagName === "IFRAME" ? { frameId: frameIdOf(el) } : {}) } };
    }
    case "Runtime.releaseObject":
      return {};
    case "Page.createIsolatedWorld": {
      const f = frameOf(doc, params.frameId);
      if (!f || f.data.oopif) throw new Error("No frame for given id found");
      const id = nextWorld++;
      worlds.set(id, params.frameId);
      return { executionContextId: id };
    }
    case "Runtime.callFunctionOn": {
      const target = worldDoc(doc, params.executionContextId);
      const fn = (0, eval)("(" + params.functionDeclaration + ")");
      try {
        const out = inside(target, () => fn(...(params.arguments || []).map((a) => a.value)));
        rememberFocus(p, doc);
        return { result: byValue(out) };
      } catch (e) {
        return { result: { type: "object", subtype: "error" }, exceptionDetails: { text: String(e && e.message || e) } };
      }
    }
  }
  return {};
}

function makePage(label) {
  const act = (fn) => async (...args) => {
    const state = load();
    const { p, doc } = docOf(state, label);
    const out = await fn(state, p, doc, ...args);
    save(state);
    return out;
  };
  const page = {
    label, spaceId: 4, openedBy: "persona",
    url: act((s, p) => p.url),
    title: act((s, p) => p.title || ""),
    goto: act((s, p, doc, url) => {
      const site = s.sites[url];
      if (!site) throw new Error("fake ego: no site " + url);
      p.url = url; p.title = site.title; p.fields = JSON.parse(JSON.stringify(site.fields)); p.active = null;
      return { url };
    }),
    snapshot: act((s, p, doc) => {
      const lines = [`[${label} "${p.title}"]`, "root"];
      const walk = (d, depth) => {
        for (const el of d.elements) {
          if (el.tagName === "IFRAME") { lines.push("  ".repeat(depth) + "iframe"); walk(el.child.doc, depth + 1); continue; }
          const ref = String(s.nextRef++);
          s.refs[ref] = { page: label, id: el.data.id };
          lines.push("  ".repeat(depth) + `textbox [ref=${ref}, loc=css:input[name="${el.data.name || el.data.id}"]]`);
          if (el.type !== "password" && el.value) lines.push("  ".repeat(depth + 1) + `text "${el.value}"`);
        }
      };
      walk(doc, 1);
      return lines.join("\n");
    }),
    focus: act((s, p, doc, target) => { const el = resolve(s, doc, label, target); el.focus(); remember(p, el); }),
    fill: act((s, p, doc, target, value) => {
      if (typeof value !== "string") throw new Error("fill: value must be a string");
      const el = resolve(s, doc, label, target);
      el.value = value; el.focus(); remember(p, el);
      log({ fill: label, id: el.data.id, pid: process.pid });
    }),
    click: act((s, p, doc, target) => {
      const el = resolve(s, doc, label, target);
      if (el.data.reveal) { const t = locate(doc, (x) => x.data.id === el.data.reveal); t.data.type = t.data.type === "password" ? "text" : "password"; }
      if (el.data.navigate) { const site = s.sites[el.data.navigate]; p.url = el.data.navigate; p.title = site.title; p.fields = JSON.parse(JSON.stringify(site.fields)); p.active = null; }
      return { popups: [] };
    }),
    press: act(() => undefined),
    waitForSelector: act(() => undefined),
    waitForTimeout: act(() => undefined),
    waitForLoadState: act(() => undefined),
    waitForURL: act(() => undefined),
    waitForFunction: act(() => true),
    cdp: act((s, p, doc, method, params) => fakeCdp(s, p, doc, method, params || {})),
    fetch: act(() => ({})),
    events: act(() => []),
    screenshot: act((s, p, doc, opts) => {
      // a 1x1 PNG; what the page showed goes into the state, for the tests
      writeFileSync(opts.path, Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==", "base64"));
      s.rendered = doc.elements.filter((el) => el.tagName !== "IFRAME").map((el) => el.type === "password" ? "•".repeat(el.value.length) : el.value);
      return opts.path;
    }),
    evaluate: act(async (s, p, doc, fn, arg) => {
      if (s.failClear && source.includes("let cleared = 0")) throw new Error("fake ego: the page did not answer");
      const saved = [globalThis.document, globalThis.location];
      globalThis.document = doc;
      globalThis.location = doc.location;
      try {
        const out = typeof fn === "function" ? await fn(arg) : null;
        rememberFocus(p, doc);
        return out === undefined ? undefined : JSON.parse(JSON.stringify(out));
      } finally {
        [globalThis.document, globalThis.location] = saved;
      }
    }),
  };
  page.keyboard = {
    press: act(() => undefined),
    type: act((s, p, doc, text) => { if (doc.activeElement.data) doc.activeElement.value += text; }),
    insertText: act((s, p, doc, text) => { if (doc.activeElement.data) doc.activeElement.value += text; }),
    paste: act(() => undefined), down: act(() => undefined), up: act(() => undefined),
  };
  page.mouse = { click: act(() => undefined), move: act(() => undefined), wheel: act(() => undefined), down: act(() => undefined), up: act(() => undefined) };
  return page;
}

const pages = new Map();
const pageOf = (label) => { if (!pages.has(label)) pages.set(label, makePage(label)); return pages.get(label); };
const task = {
  spaceId: 4, name: "fake", ownership: "agent",
  page: (label) => pageOf(label),
  pages: async () => Object.keys(load().pages).map(pageOf),
  tabs: async () => Object.keys(load().pages).map((label) => ({ label, page: pageOf(label), targetId: label, title: "", url: "", active: label === "p1", openedBy: "persona" })),
  newPage: async () => { const s = load(); const label = "p" + (Object.keys(s.pages).length + 1); s.pages[label] = { url: "about:blank", fields: [] }; save(s); return pageOf(label); },
  cdp: async () => ({}),
  finish: async () => ({}),
};
globalThis.taskSpace = async () => task;

try {
  await new AsyncFunction(source)();
} catch (error) {
  console.error(error && error.stack || String(error));
  process.exitCode = 1;
}
setTimeout(() => process.exit(process.exitCode || 0), 20).unref();
