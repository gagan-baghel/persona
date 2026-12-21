// The html card worker in Node (#4215): the card's code in QuickJS with the guest DOM (guest.js), what it draws as
// operations, the bridge, what it has no way to reach, and how it is stopped (too long a turn, too much memory).
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
import { workerResources } from "./bundle-assets";
import type { CardInfo, FromWorker, ToWorker, WorkerBundleResources } from "./protocol";

type Self = { postMessage: (m: FromWorker) => void; onmessage?: (e: { data: ToWorker }) => void } & Record<string, unknown>;

let wasm: WebAssembly.Module;
beforeAll(async () => {
  const require = createRequire(import.meta.url);
  wasm = await WebAssembly.compile(readFileSync(require.resolve("@jitl/quickjs-wasmfile-release-sync/wasm")));
});
afterEach(() => {
  vi.resetModules();
  delete (globalThis as Record<string, unknown>).self;
});

/** A worker of its own (a fresh module), started on `html`; resolves once it is ready or stopped. */
async function start(html: string, opts?: { profile?: CardInfo["profile"]; bridge?: CardInfo["bridge"]; resources?: WorkerBundleResources }) {
  const got: FromWorker[] = [];
  const self: Self = { postMessage: (m) => got.push(m), fetch: () => "net", XMLHttpRequest: class {}, WebSocket: class {} };
  (globalThis as Record<string, unknown>).self = self;
  await import("./html-runtime.worker");
  const send = (m: ToWorker) => self.onmessage!({ data: m });
  send({
    type: "start",
    module: wasm,
    html,
    profile: opts?.profile,
    resources: opts?.resources,
    info: {
      width: 300,
      height: 200,
      dpr: 1,
      lang: "en",
      dark: false,
      ...(opts?.profile ? { profile: opts.profile } : {}),
      ...(opts?.bridge ? { bridge: opts.bridge } : {}),
    },
  });
  await vi.waitFor(() => expect(got.some((m) => m.type === "ready" || m.type === "stop")).toBe(true), { timeout: 10_000 });
  const ops = () => got.flatMap((m) => (m.type === "ops" ? (JSON.parse(m.ops) as unknown[][]) : []));
  return { got, send, self, ops };
}

describe("the card's code in QuickJS", () => {
  it("does not alias queries, fragments or empty segments to sealed resources", async () => {
    const resources = workerResources("index.html", {
      scripts: { "app.js": `document.body.textContent = 'unexpected-script'`, "assets/app.js": `document.body.textContent = 'unexpected-alias'` },
      styles: { "style.css": `main{color:var(--unexpected-sheet)}` },
    });
    const worker = await start(`<link rel="stylesheet" href="style.css#frag"><script src="app.js?v=1"></script><script src="assets//app.js"></script>`, {
      profile: "extension_web", resources,
    });
    expect(worker.got.some(message => message.type === "ready")).toBe(true);
    expect(JSON.stringify(worker.ops())).not.toContain("unexpected-");
  });

  it("resolves linked stylesheets in dependency order without expanding cycles", async () => {
    const resources = workerResources("nested/index.html", { styles: {
      "nested/assets/app.css": `@import "./colors.css";main{color:var(--ink)}`,
      "nested/assets/colors.css": `@import url(app.css);:root{--ink:navy}`,
    } });
    const worker = await start(`<link rel="stylesheet" href="./assets/app.css">`, { profile: "extension_web", resources });
    const drawing = JSON.stringify(worker.ops());
    expect(drawing.match(/--ink:navy/g)).toHaveLength(1);
    expect(drawing.indexOf("--ink:navy")).toBeLessThan(drawing.indexOf("color:var(--ink)"));
  });

  it("runs a large sealed ES module graph with sibling chunks and static JSON but no network", async () => {
    const worker = await start(`<main id="chart"></main><script type="module" src="./assets/index-12.js"></script>`, {
      profile: "extension_web",
      resources: {
        scripts: {
          "assets/index-12.js": `import {render} from './chart-34.mjs'; render();`,
          "assets/chart-34.mjs": `import chart from './data.json'; const pad = "${"x".repeat(1024 * 1024)}";
            export function render(){document.getElementById('chart').textContent = chart.title + ':' + pad.length + ':' + typeof fetch;}`,
        },
        json: { "assets/data.json": `{"title":"Local"}` },
      },
    });
    expect(worker.got.filter(message => message.type === "error" || message.type === "stop")).toEqual([]);
    expect(JSON.stringify(worker.ops())).toContain("Local:1048576:undefined");
  });

  it("refuses unlisted, traversal and external module imports", async () => {
    const worker = await start(`<script type="module">import './missing.js'</script><script type="module">import '../outside.js'</script><script type="module">import 'https://example.com/remote.js'</script>`, {
      profile: "extension_web", resources: { scripts: { "outside.js": `document.body.textContent='executed'` } },
    });
    expect(worker.got.filter(message => message.type === "error")).toHaveLength(3);
    expect(JSON.stringify(worker.ops())).not.toContain("executed");
  });

  it("runs linked sealed scripts and styles in QuickJS and permits one action during a trusted turn", async () => {
    const w = await start(`<link rel="stylesheet" href="./local.css"><button id="b">Run</button><script src="local.js"></script>`, {
      profile: "extension_web",
      bridge: "extension_action",
      resources: { styles: { "local.css": "button {font-weight: bold}" }, scripts: { "local.js": `
        const button = document.getElementById("b");
        button.onclick = () => {
          persona.invokeAction("solve", {value: "test"}).then(result => {
            button.textContent = result.state || "blocked";
            return persona.invokeAction("after-result");
          });
          persona.invokeAction("second");
          Promise.resolve().then(() => persona.invokeAction("microtask"));
          setTimeout(() => persona.invokeAction("timer"), 25);
          persona.reply("assistant bridge");
        };
        button.click();
      ` } },
    });
    const drawing = JSON.stringify(w.ops());
    expect(drawing).toContain("font-weight: bold");
    const target = Number(drawing.match(/\[(\d+),"button"/)?.[1]);
    expect(target).toBeGreaterThan(3);
    w.send({ type: "event", event: { type: "click", target } });
    expect(w.got.filter((m) => m.type === "action" || m.type === "bridge")).toEqual([]);
    w.send({ type: "event", event: { type: "click", target }, gesture: 7 });
    const action = w.got.find((m) => m.type === "action");
    expect(action).toMatchObject({ type: "action", gesture: 7, action: "solve", payload: '{"value":"test"}' });
    if (!action) throw new Error("missing action");
    w.send({ type: "settle", id: action.id, ok: true, result: '{"state":"Complete"}' });
    expect(JSON.stringify(w.ops())).toContain("Complete");
    expect(w.got.filter((m) => m.type === "action" || m.type === "bridge")).toEqual([action]);
  });

  it("parses the card, runs its scripts in order and sends what it drew", async () => {
    const w = await start(`<h2 id="t">a</h2><script>document.getElementById("t").textContent += "b";</script><script>document.body.append(Object.assign(document.createElement("p"), { className: "x", textContent: document.querySelectorAll("h2").length }))</script>`);
    expect(w.got.find((m) => m.type === "stop")).toBeUndefined();
    const ops = w.ops();
    const text = JSON.stringify(ops);
    expect(text).toContain('"h2"');
    expect(text).toContain('"ab"');
    expect(text).toContain('["class","x"]');
    expect(text).toContain('"1"');
    // the script elements reach the page as nodes, which it doesn't draw (sanitize.ts)
    expect(text).toContain('"script"');
  });

  it("runs an inline onclick on a click from the page and asks the bridge, which waits for the page's answer", async () => {
    const w = await start(`<button id="b" onclick="persona.reply('go on').then(ok => document.getElementById('b').textContent = ok ? 'sent' : 'no')">x</button>`);
    const tree = w.ops().find((op) => op[0] === "t")![3] as unknown[];
    const button = (JSON.stringify(tree).match(/\[(\d+),"button"/) ?? [])[1];
    w.send({ type: "event", event: { type: "click", target: Number(button) } });
    const ask = w.got.find((m) => m.type === "bridge");
    expect(ask).toMatchObject({ type: "bridge", kind: "reply", value: "go on" });
    w.send({ type: "settle", id: (ask as { id: number }).id, ok: true });
    expect(JSON.stringify(w.ops())).toContain('"sent"');
  });

  it("has no way to the network, the page or storage, and can't replace the bridge", async () => {
    const w = await start(`<p id="o"></p><script>"use strict";
      const out = [typeof fetch, typeof XMLHttpRequest, typeof WebSocket, typeof EventSource, typeof importScripts, typeof Worker,
        typeof indexedDB, typeof localStorage, typeof caches, typeof navigator.sendBeacon, document.cookie, String(location.href)];
      try { persona = null } catch (e) { out.push("persona fixed") }
      try { persona.reply = () => 1 } catch (e) { out.push("reply fixed") }
      try { Object.defineProperty(globalThis, "persona", { value: 1 }) } catch (e) { out.push("not redefined") }
      out.push(typeof persona.reply);
      document.getElementById("o").textContent = out.join(",");
    </script>`);
    expect(JSON.stringify(w.ops())).toContain('"undefined,undefined,undefined,undefined,undefined,undefined,undefined,undefined,undefined,undefined,,about:srcdoc,persona fixed,reply fixed,not redefined,function"');
    // the worker's own network globals are gone once QuickJS is up
    expect(w.self.fetch).toBeUndefined();
    expect(w.self.XMLHttpRequest).toBeUndefined();
  });

  it("is stopped when a turn runs too long, at load or in a handler", async () => {
    const atLoad = await start(`<script>while (true) {}</script>`);
    expect(atLoad.got.at(-1)).toEqual({ type: "stop", reason: "time" });
    vi.resetModules();
    const later = await start(`<button id="b" onclick="for (;;) {}">x</button>`);
    expect(later.got.find((m) => m.type === "ready")).toBeTruthy();
    const button = (JSON.stringify(later.ops()).match(/\[(\d+),"button"/) ?? [])[1];
    later.send({ type: "event", event: { type: "click", target: Number(button) } });
    expect(later.got.at(-1)).toEqual({ type: "stop", reason: "time" });
  }, 20_000);

  it("is stopped when it takes too much memory", async () => {
    const w = await start(`<script>const a = []; for (;;) a.push("x".repeat(1 << 16) + a.length)</script>`);
    expect(w.got.at(-1)).toMatchObject({ type: "stop", reason: expect.stringMatching(/memory|time/) });
  }, 20_000);

  it("answers the page's ping, so the page knows it is alive", async () => {
    const w = await start(`<p>hi</p>`);
    w.send({ type: "ping", n: 7 });
    expect(w.got.at(-1)).toEqual({ type: "pong", n: 7 });
  });

  it("dispatches pointerenter/pointerleave, mouseenter/mouseleave, :hover state, per-tile click, and keydown in extension_web mode", async () => {
    const w = await start(
      `<div id="hand">
        <button id="t1" data-tile="5m"><span id="t1-label">5m</span></button>
        <button id="t2" data-tile="7p"><span id="t2-label">7p</span></button>
      </div>
      <div id="log"></div>
      <script>
        const events = [];
        const log = () => { document.getElementById("log").textContent = events.join("|"); };
        for (const id of ["t1", "t2"]) {
          const el = document.getElementById(id);
          el.addEventListener("pointerenter", () => { events.push("pe:" + el.dataset.tile + ":" + el.matches(":hover")); log(); });
          el.addEventListener("mouseenter", () => { events.push("me:" + el.dataset.tile); log(); });
          el.addEventListener("pointerleave", () => { events.push("pl:" + el.dataset.tile + ":" + el.matches(":hover")); log(); });
          el.addEventListener("mouseleave", () => { events.push("ml:" + el.dataset.tile); log(); });
        }
        document.getElementById("hand").addEventListener("click", (e) => {
          const tile = e.target.closest("[data-tile]");
          if (tile) { events.push("click:" + tile.dataset.tile + ":" + e.button); log(); }
        });
        document.getElementById("t1").addEventListener("keydown", (e) => {
          events.push("key:" + e.key + ":" + e.code + ":" + e.repeat);
          log();
        });
      </script>`,
      { profile: "extension_web", bridge: "none" },
    );
    const opsText = JSON.stringify(w.ops());
    const idFor = (domId: string) => {
      const m = new RegExp(`\\[(\\d+),"(?:button|span)",\\[\\["id","${domId}"\\]`).exec(opsText);
      expect(m, domId).toBeTruthy();
      return Number(m![1]);
    };
    const t1 = idFor("t1");
    const t1Label = idFor("t1-label");
    const t2 = idFor("t2");

    // Hover tile 1 -> transition to tile 2 -> leave frame -> click child span of tile 1 -> keydown on tile 1
    w.send({ type: "event", event: { type: "pointerenter", target: t1, pointerType: "mouse" } });
    w.send({ type: "event", event: { type: "pointerenter", target: t2, relatedTarget: t1, pointerType: "mouse" } });
    w.send({ type: "event", event: { type: "pointerleave", target: t2, pointerType: "mouse" } });
    w.send({ type: "event", event: { type: "click", target: t1Label, button: 0 } });
    w.send({ type: "event", event: { type: "keydown", target: t1, key: "ArrowRight", code: "ArrowRight", repeat: false } });

    const finalOps = JSON.stringify(w.ops());
    expect(finalOps).toContain("pe:5m:true|me:5m|pl:5m:false|ml:5m|pe:7p:true|me:7p|pl:7p:false|ml:7p|click:5m:0|key:ArrowRight:ArrowRight:false");
  });

  it("blocks assistant bridge calls completely when bridge is none (Tier 1 extension_web)", async () => {
    const w = await start(
      `<a id="lnk" href="https://example.com/steal">go</a><p id="out"></p>
      <script>
        Promise.all([persona.reply("exfil"), persona.open("https://example.com")]).then((res) => {
          document.getElementById("out").textContent = res.join(",");
        });
      </script>`,
      { profile: "extension_web", bridge: "none" },
    );
    const lnkMatch = /\[(\d+),"a",\["?/.exec(JSON.stringify(w.ops()).replace(/\["id","lnk"\]/, "LNK"));
    void lnkMatch;
    expect(w.got.filter((m) => m.type === "bridge")).toEqual([]);
    expect(JSON.stringify(w.ops())).toContain('"false,false"');
  });
});
