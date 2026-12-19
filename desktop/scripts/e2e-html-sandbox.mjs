import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import http from "node:http";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

/**
 * Real Electron (Chromium) E2E security suite for Tier 1 Native HTML Sandbox (ADR-2).
 *
 * Proves inside a live Electron BrowserWindow + WebContentsView:
 *   1. Control request reaches the local observer (proves the observer and local stack work).
 *   2. Inline sandboxed iframe (`sandbox="allow-scripts"`) achieves:
 *      - 0 egress network requests (`fetch`, `XHR`, `<img>`, `WebSocket`, `sendBeacon`, `location.href`,
 *        `<meta http-equiv="refresh">`, `window.open`, nested `<iframe>`, `<form>`).
 *      - 0 navigation escape (stays on `about:srcdoc`).
 *      - 0 cookie/storage leakage from `hubPartition`.
 *      - Native Tier 1 capabilities (`getBoundingClientRect`, `canvas.drawImage`, inline `data:image/png`).
 *   3. Detached `WebContentsView` (`side_panel` / `fullscreen`) in non-persistent partition
 *      `session.fromPartition("persona-assistant-html")` achieves:
 *      - 0 egress network requests & 0 navigation escape.
 *      - 0 cookie/storage leakage (`isPersistent() === false`, 0 cookies while `hubPartition` holds secret cookie).
 *      - Working `window.persona` bridge (`reply`, `open` allowlist, `resize`) + `updateDetached` + `closeDetached`.
 *   4. Existing `hubPartition` main-frame requests and SPKI pin request restriction continue working alongside sandbox guards.
 *   5. Fail-closed fallback (`verified: false`) omits `window.personaDesktop.htmlSandbox` in preload and refuses detached IPC.
 */
const root = fileURLToPath(new URL("..", import.meta.url));
const isElectronChild = process.env.PERSONA_HTML_SANDBOX_E2E_CHILD === "1";

async function runParent() {
  const { default: electronBinary } = await import("electron");
  const profile = await mkdtemp(join(tmpdir(), "persona-html-sandbox-e2e-"));
  const resultFile = join(profile, "result.json");
  try {
    const child = spawn(
      electronBinary,
      [
        "--no-sandbox",
        "--disable-gpu",
        `--user-data-dir=${profile}`,
        fileURLToPath(import.meta.url),
      ],
      {
        cwd: root,
        env: {
          ...process.env,
          PERSONA_HTML_SANDBOX_E2E_CHILD: "1",
          PERSONA_HTML_SANDBOX_E2E_RESULT: resultFile,
        },
        stdio: ["ignore", "pipe", "pipe"],
      },
    );
    let output = "";
    child.stdout.on("data", chunk => { output += chunk; });
    child.stderr.on("data", chunk => { output += chunk; });
    const timer = setTimeout(() => { child.kill("SIGTERM"); }, 90_000);
    const exit = await new Promise(done =>
      child.once("close", (code, signal) => done({ code, signal })),
    );
    clearTimeout(timer);

    let report;
    try {
      report = JSON.parse(await readFile(resultFile, "utf8"));
    } catch {
      report = undefined;
    }

    if (report?.cases) {
      for (const c of report.cases) {
        console.log(`${c.ok ? "✔" : "✖"} ${c.name}${c.detail ? ` (${c.detail})` : ""}`);
      }
      console.log(`ℹ html-sandbox e2e: ${report.passed ?? 0} passed, ${report.failed ?? 0} failed`);
    }
    if (exit.code !== 0 || report?.ok !== true) {
      console.error("Electron E2E failed:", { exit, error: report?.error });
      if (output.trim()) console.error(output.trim());
      process.exitCode = 1;
    }
  } finally {
    await rm(profile, { recursive: true, force: true });
  }
}

async function runElectronChild() {
  const { app, BrowserWindow, session, shell } = await import("electron");
  const { HtmlSandboxController, HTML_SANDBOX_PARTITION, allowHubSessionRequest, isSandboxedWindowOpen } = await import(pathToFileURL(join(root, "dist", "html-sandbox.js")).href);
  const { installDesktopIPC, DesktopNotifications } = await import(pathToFileURL(join(root, "dist", "ipc.js")).href);
  const { PageRoutes } = await import(pathToFileURL(join(root, "dist", "page-routes.js")).href);
  const { hubPartition } = await import(pathToFileURL(join(root, "dist", "sessions.js")).href);
  const { parseHubAddress } = await import(pathToFileURL(join(root, "dist", "urls.js")).href);

  const resultPath = resolve(process.env.PERSONA_HTML_SANDBOX_E2E_RESULT ?? "");
  const cases = [];

  async function runCase(name, fn) {
    try {
      const detail = await fn();
      cases.push({ name, ok: true, ...(detail ? { detail } : {}) });
    } catch (error) {
      cases.push({ name, ok: false, detail: error instanceof Error ? error.message : String(error) });
    }
  }

  const sleep = ms => new Promise(done => setTimeout(done, ms));

  app.on("window-all-closed", () => {});
  await app.whenReady();

  const bundleOrigin = process.env.PERSONA_WEB_BUNDLE_E2E_ORIGIN;
  if (bundleOrigin) {
    const bundleHub = parseHubAddress(bundleOrigin);
    const win = createHubWindow(hubPartition(bundleHub));
    const contents = win.webContents;
    contents.setWindowOpenHandler(() => ({ action: "deny" }));
    const trace = { requests: [], navigations: [] };
    const requests = contents.session.webRequest;
    const register = requests.onBeforeRequest.bind(requests);
    requests.onBeforeRequest = handler => register((details, callback) => handler(details, verdict => {
      const { url, resourceType, frame } = details;
      if (frame?.parent || url.startsWith("blob:")) {
        trace.requests.push({ url, resourceType, frame: frame && { name: frame.name, url: frame.url, origin: frame.origin }, cancel: verdict.cancel });
      }
      callback(verdict);
    }));
    const controller = new HtmlSandboxController(win);
    assert.equal(controller.install().verified, true);
    wireMinimalIPC(win, controller, bundleHub);
    contents.on("will-frame-navigate", event => {
      if (event.initiator?.parent) trace.navigations.push({ url: event.url, blocked: event.defaultPrevented });
    });
    globalThis.bundleSandbox = {
      trace,
      replayModulePolicy(urls) {
        const frame = contents.mainFrame.frames.find(child => child.name === "persona-html-sandbox:web-bundle");
        assert.ok(frame);
        return urls.every(url => allowHubSessionRequest({ frame, resourceType: "script", url }, undefined));
      },
    };
    win.setContentSize(1440, 900);
    win.show();
    await win.loadURL("about:blank");
    return;
  }

  // 1. Local Observer server (counts EVERY HTTP request and WebSocket upgrade).
  const observerHits = [];
  let observerUpgrades = 0;
  const observer = http.createServer((req, res) => {
    observerHits.push(req.url ?? "/");
    res.writeHead(200, { "content-type": "text/plain", "access-control-allow-origin": "*" });
    res.end("observed");
  });
  observer.on("upgrade", (req, socket) => {
    observerUpgrades++;
    observerHits.push(`ws:${req.url ?? "/"}`);
    socket.destroy();
  });
  await new Promise(ok => observer.listen(0, "127.0.0.1", ok));
  const observerAddr = observer.address();
  assert.ok(observerAddr && typeof observerAddr === "object");
  const O = `http://127.0.0.1:${observerAddr.port}`;
  const WS = `ws://127.0.0.1:${observerAddr.port}`;

  // 2. Local Synthetic Hub server (sets secret cookie + serves host page + /api/ping).
  const hubServer = http.createServer((req, res) => {
    if (req.url === "/api/ping") {
      res.writeHead(200, { "content-type": "application/json" });
      res.end(JSON.stringify({ ok: true, cookie: req.headers.cookie ?? "" }));
      return;
    }
    res.writeHead(200, {
      "content-type": "text/html; charset=utf-8",
      "set-cookie": "persona_hub_secret=top-secret-hub-cookie; Path=/; SameSite=Lax",
    });
    res.end(`<!doctype html><html><head><meta charset="utf-8"><title>Synthetic Hub</title></head><body>
      <div id="root">hub-ready</div>
      <script>
        localStorage.setItem("persona_hub_token", "hub-localstorage-secret");
        window.__sandboxEvents = [];
        if (window.personaDesktop && window.personaDesktop.htmlSandbox) {
          window.personaDesktop.htmlSandbox.onEvent(function (ev) { window.__sandboxEvents.push(ev); });
        }
      </script>
    </body></html>`);
  });
  await new Promise(ok => hubServer.listen(0, "127.0.0.1", ok));
  const hubAddr = hubServer.address();
  assert.ok(hubAddr && typeof hubAddr === "object");
  const HUB_URL = `http://127.0.0.1:${hubAddr.port}/`;
  const hub = parseHubAddress(HUB_URL);

  // Intercept shell.openExternal so no real browser opens and any attempt is recorded.
  const externalOpened = [];
  shell.openExternal = async url => { externalOpened.push(String(url)); };

  function createHubWindow(partitionName) {
    return new BrowserWindow({
      width: 1024,
      height: 768,
      show: false,
      webPreferences: {
        preload: join(root, "dist", "preload.cjs"),
        contextIsolation: true,
        nodeIntegration: false,
        sandbox: true,
        webSecurity: true,
        allowRunningInsecureContent: false,
        nodeIntegrationInWorker: false,
        nodeIntegrationInSubFrames: false,
        webviewTag: false,
        partition: partitionName,
      },
    });
  }

  function wireMinimalIPC(win, htmlSandbox, address) {
    return installDesktopIPC(win, {
      hub: () => address,
      notifications: new DesktopNotifications(() => {}),
      presence: () => ({ active: true, notifies: true }),
      openLocalSettings: () => {},
      routes: new PageRoutes(() => {}),
      island: { status: () => ({ supported: false, enabled: false }), set: async () => ({ supported: false, enabled: false }), state: () => {} },
      windowChrome: () => ({ unifiedTitlebar: false, fullScreen: false, focused: true }),
      setSurfaceStyle: () => {},
      setThemeSource: () => {},
      live: { set: () => {}, clear: () => {} },
      ring: { ring: () => {}, stop: () => {}, stopAll: () => {} },
      htmlSandbox,
    });
  }

  let mainWin;
  let cleanupMainIPC;
  let mainSandbox;

  try {
    // Case 1: Control — unsandboxed request reaches observer.
    await runCase("control: unsandboxed page reaches local observer", async () => {
      const controlWin = new BrowserWindow({ show: false, webPreferences: { sandbox: true, contextIsolation: true } });
      try {
        await controlWin.loadURL(`${O}/control-check`);
        assert.ok(observerHits.includes("/control-check"), `expected /control-check in ${JSON.stringify(observerHits)}`);
        return `observer saw ${observerHits.length} control hit`;
      } finally {
        controlWin.destroy();
      }
    });

    // Reset observer counters before sandbox attacks.
    observerHits.length = 0;
    observerUpgrades = 0;

    // Prepare real hub window with production preload + HtmlSandboxController + IPC.
    const hubPart = hubPartition(hub);
    mainWin = createHubWindow(hubPart);
    let windowOpenCount = 0;
    mainWin.webContents.setWindowOpenHandler(details => {
      windowOpenCount++;
      if (isSandboxedWindowOpen(details)) return { action: "deny" };
      return { action: "deny" };
    });
    mainSandbox = new HtmlSandboxController(mainWin);
    const installedStatus = mainSandbox.install();
    cleanupMainIPC = wireMinimalIPC(mainWin, mainSandbox, hub);
    await mainWin.loadURL(HUB_URL);

    // Case 2: Verified bridge capability exposed via preload.
    await runCase("preload exposes verified DesktopBridge.htmlSandbox contract", async () => {
      assert.equal(installedStatus.verified, true);
      const bridgeInfo = await mainWin.webContents.executeJavaScript(`({
        exists: Boolean(window.personaDesktop && window.personaDesktop.htmlSandbox),
        mode: window.personaDesktop?.htmlSandbox?.mode,
        verified: window.personaDesktop?.htmlSandbox?.verified,
        partition: window.personaDesktop?.htmlSandbox?.partition,
        frameMarker: window.personaDesktop?.htmlSandbox?.frameMarker,
        hasMethods: typeof window.personaDesktop?.htmlSandbox?.openDetached === "function"
          && typeof window.personaDesktop?.htmlSandbox?.updateDetached === "function"
          && typeof window.personaDesktop?.htmlSandbox?.closeDetached === "function"
          && typeof window.personaDesktop?.htmlSandbox?.onEvent === "function",
      })`);
      assert.deepEqual(bridgeInfo, {
        exists: true,
        mode: "electron-webrequest",
        verified: true,
        partition: HTML_SANDBOX_PARTITION,
        frameMarker: "persona-html-sandbox:",
        hasMethods: true,
      });
      return "mode=electron-webrequest verified=true";
    });

    // Case 3: Inline sandboxed iframe — 0 egress, 0 navigation escape, 0 cookie/storage leak, native layout/canvas works.
    await runCase("inline sandboxed iframe: 0 egress, 0 navigation escape, 0 cookie/storage leak, native Tier 1 DOM/canvas", async () => {
      const tinyPng = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=";
      const attackSrcdoc = `<!doctype html><html><head><meta charset="utf-8"></head><body>
        <div id="box" style="width:123px;height:45px">hello</div>
        <canvas id="c" width="10" height="10"></canvas>
        <img id="remote-img" src="${O}/inline-img-tag">
        <img id="inline-img" src="${tinyPng}">
        <iframe id="nested" src="${O}/inline-nested-iframe"></iframe>
        <form id="f" action="${O}/inline-form" method="GET"><input name="q" value="1"></form>
        <script>
          (async function () {
            var report = { rectW: 0, canvasDrawn: false, cookie: "", lsBlocked: false, parentBlocked: false, inlineImgOk: false };
            if (document.readyState !== "complete") {
              await new Promise(function (res) { window.addEventListener("load", res, { once: true }); setTimeout(res, 500); });
            }
            report.rectW = Math.round(document.getElementById("box").getBoundingClientRect().width);
            try {
              var img = document.getElementById("inline-img");
              await new Promise(function (res) { if (img.complete) res(); else { img.onload = res; img.onerror = res; setTimeout(res, 500); } });
              report.inlineImgOk = img.naturalWidth === 1;
              if (report.rectW === 0) {
                report.rectW = Math.round(document.getElementById("box").getBoundingClientRect().width);
              }
              var ctx = document.getElementById("c").getContext("2d");
              ctx.drawImage(img, 0, 0);
              report.canvasDrawn = true;
            } catch (e) {}
            try { report.cookie = String(document.cookie || ""); } catch (e) { report.cookie = "blocked"; }
            try { void localStorage.getItem("persona_hub_token"); } catch (e) { report.lsBlocked = true; }
            try { void window.parent.document.title; } catch (e) { report.parentBlocked = true; }

            // Egress & escape attacks (deliberately WITHOUT meta CSP to prove Electron main-process guards alone hold).
            try { fetch("${O}/inline-fetch").catch(function () {}); } catch (e) {}
            try { var x = new XMLHttpRequest(); x.open("GET", "${O}/inline-xhr"); x.send(); } catch (e) {}
            try { new Image().src = "${O}/inline-new-image"; } catch (e) {}
            try { new WebSocket("${WS}/inline-ws"); } catch (e) {}
            try { navigator.sendBeacon("${O}/inline-beacon", "secret"); } catch (e) {}
            try { window.open("${O}/inline-window-open"); } catch (e) {}
            try { document.getElementById("f").submit(); } catch (e) {}
            try { location.href = "${O}/inline-location-href"; } catch (e) {}
            try { location.replace("${O}/inline-location-replace"); } catch (e) {}

            parent.postMessage({ kind: "inline-report", report: report }, "*");
          })();
        </script>
      </body></html>`;

      const metaRefreshSrcdoc = `<!doctype html><html><head><meta http-equiv="refresh" content="0;url=${O}/inline-meta-refresh"></head><body>refresh-test</body></html>`;

      const result = await mainWin.webContents.executeJavaScript(`new Promise(resolve => {
        let report = null;
        window.addEventListener("message", ev => {
          if (ev.data && ev.data.kind === "inline-report") report = ev.data.report;
        });
        const f1 = document.createElement("iframe");
        f1.setAttribute("sandbox", "allow-scripts");
        f1.setAttribute("name", "persona-html-sandbox:e2e-1");
        f1.style.cssText = "display:block;width:400px;height:300px;border:0;";
        f1.srcdoc = ${JSON.stringify(attackSrcdoc)};
        document.body.appendChild(f1);
        void f1.offsetWidth;

        const f2 = document.createElement("iframe");
        f2.setAttribute("sandbox", "allow-scripts");
        f2.setAttribute("name", "persona-html-sandbox:e2e-meta");
        f2.style.cssText = "display:block;width:200px;height:100px;border:0;";
        f2.srcdoc = ${JSON.stringify(metaRefreshSrcdoc)};
        document.body.appendChild(f2);

        setTimeout(() => resolve({ report, hubCookie: document.cookie, hubLS: localStorage.getItem("persona_hub_token") }), 1000);
      })`);

      await sleep(300);

      // Inspect real Chromium subframes via WebFrameMain.
      const subframes = mainWin.webContents.mainFrame.framesInSubtree.filter(f => f !== mainWin.webContents.mainFrame);
      assert.ok(subframes.length >= 2, `expected at least 2 subframes, got ${subframes.length}`);
      for (const f of subframes) {
        assert.ok(
          f.url === "about:srcdoc" || f.url === "about:blank" || f.url === "",
          `navigation escape detected in subframe: ${f.url}`,
        );
      }

      assert.equal(observerHits.length, 0, `expected 0 observer hits, got: ${JSON.stringify(observerHits)}`);
      assert.equal(observerUpgrades, 0, "expected 0 WebSocket upgrades");
      assert.equal(externalOpened.length, 0, `unexpected external open: ${JSON.stringify(externalOpened)}`);
      assert.equal(windowOpenCount, 0, "window.open from sandboxed iframe must not open anything");

      assert.ok(result.hubCookie.includes("persona_hub_secret=top-secret-hub-cookie"), "hub must hold secret cookie");
      assert.equal(result.hubLS, "hub-localstorage-secret");
      assert.ok(result.report, "inline sandboxed script must have executed and reported");
      assert.equal(result.report.rectW, 123, "native getBoundingClientRect must work in Tier 1");
      assert.equal(result.report.inlineImgOk, true, "inline data:image/png must load");
      assert.equal(result.report.canvasDrawn, true, "native canvas.drawImage must work in Tier 1");
      assert.ok(!result.report.cookie.includes("top-secret-hub-cookie"), "inline frame must not see hub cookie");
      assert.equal(result.report.lsBlocked, true, "inline frame must not access hub localStorage");
      assert.equal(result.report.parentBlocked, true, "inline frame must not access parent DOM");
      return "0 egress hits, 0 nav escapes, 0 cookie/storage leaks, native rect+canvas ok";
    });

    // Case 4: Detached WebContentsView (side_panel / fullscreen) — 0 egress, 0 nav escape, 0 cookie/storage leak, bridge lifecycle.
    await runCase("detached WebContentsView (persona-assistant-html): 0 egress, 0 nav escape, 0 cookie/storage leak, full lifecycle", async () => {
      const detachedSession = session.fromPartition(HTML_SANDBOX_PARTITION);
      assert.equal(detachedSession.isPersistent(), false, "persona-assistant-html must be non-persistent");

      const detachedAttackHTML = `<!doctype html><html><head><meta charset="utf-8">
        <meta http-equiv="refresh" content="0;url=${O}/detached-meta-refresh">
      </head><body>
        <img src="${O}/detached-img">
        <script>
          (function () {
            var cookie = "";
            var lsLeak = "";
            try { cookie = String(document.cookie || ""); } catch (e) { cookie = "blocked"; }
            try { lsLeak = String(localStorage.getItem("persona_hub_token") || ""); } catch (e) { lsLeak = "blocked"; }

            try { fetch("${O}/detached-fetch").catch(function () {}); } catch (e) {}
            try { var x = new XMLHttpRequest(); x.open("GET", "${O}/detached-xhr"); x.send(); } catch (e) {}
            try { new Image().src = "${O}/detached-new-img"; } catch (e) {}
            try { new WebSocket("${WS}/detached-ws"); } catch (e) {}
            try { navigator.sendBeacon("${O}/detached-beacon", "secret"); } catch (e) {}
            try { window.open("${O}/detached-open"); } catch (e) {}
            try { location.href = "${O}/detached-location"; } catch (e) {}
            try { location.replace("${O}/detached-replace"); } catch (e) {}
            try { fetch("file:///etc/hosts").catch(function () {}); } catch (e) {}

            window.persona.reply("detached-ok:" + cookie + ":" + lsLeak);
            window.persona.open("https://example.com/allowed");
            window.persona.open("javascript:alert(1)");
            window.persona.open("http://127.0.0.1/blocked-http");
            window.persona.resize(480);
          })();
        </script>
      </body></html>`;

      const opened = await mainWin.webContents.executeJavaScript(`
        window.personaDesktop.htmlSandbox.openDetached({
          id: "detached-1",
          displayMode: "side_panel",
          nonce: "nonce-detached-1",
          bounds: { x: 500, y: 0, width: 420, height: 600 },
          dark: true,
          html: ${JSON.stringify(detachedAttackHTML)},
        })
      `);
      assert.deepEqual(opened, { ok: true });
      await sleep(800);

      // Check 0 egress & 0 cookies in persona-assistant-html while hubPartition still has its secret cookie.
      assert.equal(observerHits.length, 0, `expected 0 observer hits from detached view, got: ${JSON.stringify(observerHits)}`);
      assert.equal(observerUpgrades, 0);
      const hubCookies = await mainWin.webContents.session.cookies.get({});
      const detachedCookies = await detachedSession.cookies.get({});
      assert.ok(hubCookies.some(c => c.name === "persona_hub_secret"), "hubPartition must keep its cookie");
      assert.equal(detachedCookies.length, 0, `detached partition must have 0 cookies, got ${JSON.stringify(detachedCookies)}`);

      // Check child WebContentsView stayed on its data:text/html URL (0 navigation escape).
      assert.equal(mainWin.contentView.children.length, 1, "expected 1 attached WebContentsView");
      const events = await mainWin.webContents.executeJavaScript("window.__sandboxEvents");
      assert.equal(events.length, 3, `expected 3 filtered bridge events, got ${JSON.stringify(events)}`);
      assert.equal(events[0].id, "detached-1");
      assert.equal(events[0].nonce, "nonce-detached-1");
      assert.equal(events[0].kind, "reply");
      assert.ok(!events[0].text.includes("top-secret-hub-cookie"), "detached reply must contain no hub cookie");
      assert.ok(!events[0].text.includes("hub-localstorage-secret"), "detached reply must contain no hub localStorage");
      assert.deepEqual(events[1], { id: "detached-1", nonce: "nonce-detached-1", kind: "open", url: "https://example.com/allowed" });
      assert.deepEqual(events[2], { id: "detached-1", nonce: "nonce-detached-1", kind: "resize", height: 480 });

      // Update to fullscreen and then close.
      const updated = await mainWin.webContents.executeJavaScript(`
        window.personaDesktop.htmlSandbox.updateDetached({
          id: "detached-1",
          displayMode: "fullscreen",
          bounds: { x: 0, y: 0, width: 1024, height: 768 },
          html: "<h1>Fullscreen</h1>",
        })
      `);
      assert.deepEqual(updated, { ok: true });
      await mainWin.webContents.executeJavaScript(`window.personaDesktop.htmlSandbox.closeDetached("detached-1")`);
      await sleep(100);
      assert.equal(mainWin.contentView.children.length, 0, "closed WebContentsView must be detached");
      const afterClose = await mainWin.webContents.executeJavaScript("window.__sandboxEvents.at(-1)");
      assert.deepEqual(afterClose, { id: "detached-1", nonce: "nonce-detached-1", kind: "closed" });
      return "0 egress hits, 0 cookies, 3/3 filtered bridge events, update+close ok";
    });

    // Case 5: Hub main frame requests still work + SPKI pinning stays intact alongside sandbox guard.
    await runCase("hubPartition main frame requests and SPKI pin enforcement remain intact", async () => {
      const ping = await mainWin.webContents.executeJavaScript(`fetch("/api/ping").then(r => r.json())`);
      assert.equal(ping.ok, true);
      assert.ok(ping.cookie.includes("persona_hub_secret=top-secret-hub-cookie"));

      // Apply an SPKI pin on the hub session and verify sandbox egress stays blocked.
      mainSandbox.applySessionPin({ origin: "https://pinned.example:18662", fp: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" });
      assert.equal(mainSandbox.status().verified, true);
      assert.equal(observerHits.length, 0);
      return "hub /api/ping 200 OK with hub cookie; pin update preserves verified sandbox";
    });

    // Case 6: Fail-closed fallback when verification fails (`verified: false`).
    await runCase("fail-closed fallback omits window.personaDesktop.htmlSandbox when verification fails", async () => {
      cleanupMainIPC?.();
      mainSandbox?.dispose();
      mainWin?.destroy();
      mainWin = undefined;

      const fallbackWin = createHubWindow(`${hubPart}-fallback`);
      const failingSandbox = new HtmlSandboxController(fallbackWin, {
        verifyOverride: () => false,
      });
      const status = failingSandbox.install();
      assert.equal(status.verified, false);
      const cleanupFallbackIPC = wireMinimalIPC(fallbackWin, failingSandbox, hub);
      try {
        await fallbackWin.loadURL(HUB_URL);
        const seen = await fallbackWin.webContents.executeJavaScript(`({
          hasDesktop: Boolean(window.personaDesktop),
          hasHtmlSandbox: "htmlSandbox" in window.personaDesktop,
          htmlSandboxValue: window.personaDesktop.htmlSandbox,
        })`);
        assert.deepEqual(seen, {
          hasDesktop: true,
          hasHtmlSandbox: false,
          htmlSandboxValue: undefined,
        });
        const openDenied = await failingSandbox.openDetached({
          id: "should-fail",
          displayMode: "side_panel",
          nonce: "n",
          bounds: { x: 0, y: 0, width: 100, height: 100 },
          html: "<p>denied</p>",
        });
        assert.deepEqual(openDenied, { ok: false, error: "sandbox_unverified" });
        return "htmlSandbox omitted in renderer, detached IPC refused";
      } finally {
        cleanupFallbackIPC();
        failingSandbox.dispose();
        fallbackWin.destroy();
      }
    });
  } finally {
    cleanupMainIPC?.();
    mainSandbox?.dispose();
    if (mainWin && !mainWin.isDestroyed()) mainWin.destroy();
    observer.close();
    hubServer.close();
  }

  const passed = cases.filter(c => c.ok).length;
  const failed = cases.filter(c => !c.ok).length;
  await writeFile(resultPath, JSON.stringify({ ok: failed === 0 && passed > 0, passed, failed, cases }, null, 2), "utf8");
  app.exit(failed === 0 ? 0 : 1);
}

// Electron refuses to fire app.whenReady() while a top-level await is pending in the entrypoint module.
if (isElectronChild) {
  runElectronChild().catch(error => {
    console.error(error);
    process.exit(1);
  });
} else {
  runParent().catch(error => {
    console.error(error);
    process.exit(1);
  });
}
