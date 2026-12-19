#!/usr/bin/env node
/**
 * Real headless-browser E2E verification for server/internal/pageruntime.
 *
 * Starts the throwaway Go HTTP harness (`TestPageRuntimeE2EHarness`) serving
 * multiple published pages and a preview page on ONE origin (http://127.0.0.1:<port>)
 * with the real Go `pageruntime.InlineScript` injected, launches headless Chromium
 * via playwright-core, and verifies:
 *   1. Two pages on one origin using identical localStorage & sessionStorage keys
 *      do not overwrite each other; instanceof Storage, length/key/Object.keys/in/
 *      property access all scope to the current page; clear() clears ONLY this page.
 *   2. Cross-tab storage events only reach tabs of the same page, with prefix stripped
 *      and e.storageArea === window.localStorage.
 *   3. Two pages on one origin using the same IndexedDB database name ("app") do not
 *      overwrite each other; databases() filters & strips prefixes; deleteDatabase()
 *      deletes ONLY the calling page's database.
 *   4. Two pages on one origin using the same Cache API name ("v1") do not collide.
 *   5. Preview page routes localStorage onto sessionStorage (never touches published
 *      localStorage, does not persist to a newly opened tab).
 *   6. window.persona.storage works end-to-end: plain page makes zero _session calls
 *      and mounts no badge; visitor sees a neutral Shadow DOM corner sign-in icon
 *      (localized, zero product name) unless opted out by meta tag; visitor mine/write
 *      throws OWNER_REQUIRED locally; owner first public-read write shows a 4-second
 *      Shadow DOM notice; signOut() reverts to visitor mode and mounts the icon.
 *
 * Usage:
 *   node scripts/test/page_runtime_e2e.mjs [--shots-dir /tmp/dir]
 */

import { spawn, execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import readline from "node:readline";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BUILD_TIMEOUT_MS = 180_000;
const READY_TIMEOUT_MS = 30_000;
const OVERALL_TIMEOUT_MS = 180_000;

function assert(cond, msg) {
  if (!cond) throw new Error(`assertion failed: ${msg}`);
}

function getShotsDir() {
  const idx = process.argv.indexOf("--shots-dir");
  return idx !== -1 && process.argv[idx + 1] ? process.argv[idx + 1] : null;
}

function loadPlaywrightCore() {
  const require = createRequire(import.meta.url);
  const candidates = [];
  if (process.env.PLAYWRIGHT_CORE_PATH) candidates.push(process.env.PLAYWRIGHT_CORE_PATH);
  candidates.push(path.join(REPO_ROOT, "web", "node_modules", "playwright-core"));
  try {
    const commonDir = execFileSync("git", ["rev-parse", "--git-common-dir"], {
      cwd: REPO_ROOT,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
    if (commonDir) {
      candidates.push(path.join(path.resolve(REPO_ROOT, commonDir, ".."), "web", "node_modules", "playwright-core"));
    }
  } catch {}
  candidates.push("playwright-core");
  for (const candidate of candidates) {
    try { return require(candidate); } catch {}
  }
  throw new Error("playwright-core not found; install web dependencies (`cd web && npm ci`)");
}

function resolveBrowserExecutable() {
  for (const p of [
    process.env.PERSONA_CHROME,
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  ].filter(Boolean)) {
    if (fs.existsSync(p)) return p;
  }
  return undefined;
}

function startHarness() {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), "persona-pageruntime-e2e-"));
  const binPath = path.join(tmpDir, "pageruntime.test");
  try {
    execFileSync("go", ["test", "-c", "-o", binPath, "./internal/pageruntime"], {
      cwd: path.join(REPO_ROOT, "server"),
      env: { ...process.env, GOTOOLCHAIN: "local" },
      timeout: BUILD_TIMEOUT_MS,
      stdio: ["ignore", "pipe", "pipe"],
    });
  } catch (err) {
    fs.rmSync(tmpDir, { recursive: true, force: true });
    throw new Error(`failed to compile pageruntime test binary: ${err.message}\n${err?.stderr?.toString("utf8") || ""}`);
  }

  return new Promise((resolve, reject) => {
    const proc = spawn(
      binPath,
      ["-test.v", "-test.count=1", "-test.run", "^TestPageRuntimeE2EHarness$"],
      {
        cwd: path.join(REPO_ROOT, "server"),
        env: { ...process.env, PERSONA_PAGERUNTIME_E2E_HARNESS: "1", GOTOOLCHAIN: "local" },
        stdio: ["pipe", "pipe", "pipe"],
      },
    );
    const stderr = [];
    proc.stderr.on("data", (c) => stderr.push(c.toString("utf8")));
    let settled = false;
    const timer = setTimeout(() => {
      if (!settled) {
        settled = true;
        proc.kill("SIGKILL");
        fs.rmSync(tmpDir, { recursive: true, force: true });
        reject(new Error(`timed out waiting for Go harness\n${stderr.join("")}`));
      }
    }, READY_TIMEOUT_MS);

    const rl = readline.createInterface({ input: proc.stdout });
    const stdout = [];
    rl.on("line", (line) => {
      stdout.push(line);
      const marker = "HARNESS_READY ";
      const idx = line.indexOf(marker);
      if (idx !== -1 && !settled) {
        settled = true;
        clearTimeout(timer);
        resolve({ proc, info: JSON.parse(line.slice(idx + marker.length)), cleanupDir: tmpDir });
      }
    });
    proc.on("exit", (code, sig) => {
      if (!settled) {
        settled = true;
        clearTimeout(timer);
        fs.rmSync(tmpDir, { recursive: true, force: true });
        reject(new Error(`Go harness exited early (${code}/${sig})\n${stdout.join("\n")}\n${stderr.join("")}`));
      }
    });
  });
}

async function stopHarness(proc, ctrlURL) {
  if (!proc || proc.exitCode !== null) return;
  if (ctrlURL) await fetch(`${ctrlURL}/stop`, { method: "POST" }).catch(() => {});
  await new Promise((resolve) => {
    const t = setTimeout(() => { proc.kill("SIGKILL"); resolve(); }, 5_000);
    proc.once("exit", () => { clearTimeout(t); resolve(); });
  });
}

async function run() {
  const shotsDir = getShotsDir();
  if (shotsDir) fs.mkdirSync(shotsDir, { recursive: true });

  const { chromium } = loadPlaywrightCore();
  const { proc, info, cleanupDir } = await startHarness();
  let browser;
  try {
    const launchArgs = ["--no-sandbox", "--disable-gpu"];
    try {
      browser = await chromium.launch({ headless: true, args: launchArgs });
    } catch {
      const executablePath = resolveBrowserExecutable();
      if (!executablePath) throw new Error("no Chromium/Chrome binary available");
      browser = await chromium.launch({ headless: true, executablePath, args: launchArgs });
    }

    const context = await browser.newContext({ locale: "en-US", viewport: { width: 960, height: 640 } });
    const pageA = await context.newPage();
    const pageB = await context.newPage();
    const pageA2 = await context.newPage();

    await pageA.goto(`${info.origin}/s/page-a/`, { waitUntil: "domcontentloaded" });
    await pageB.goto(`${info.origin}/s/page-b/`, { waitUntil: "domcontentloaded" });
    await pageA2.goto(`${info.origin}/s/page-a/`, { waitUntil: "domcontentloaded" });

    // 1. Same-origin localStorage & sessionStorage isolation + cross-tab storage event filtering + clear()
    await pageA2.evaluate(() => {
      window.__events = [];
      window.addEventListener("storage", (e) => {
        window.__events.push({
          key: e.key,
          oldValue: e.oldValue,
          newValue: e.newValue,
          isLocal: e.storageArea === window.localStorage,
        });
      });
    });
    await pageB.evaluate(() => {
      window.__events = [];
      window.addEventListener("storage", (e) => {
        window.__events.push({ key: e.key, newValue: e.newValue });
      });
    });

    const lsA = await pageA.evaluate(() => {
      localStorage.setItem("todos", "A1");
      localStorage.theme = "dark";
      sessionStorage.setItem("draft", "sA");
      return {
        isStorage: localStorage instanceof Storage,
        todos: localStorage.getItem("todos"),
        theme: localStorage.theme,
        len: localStorage.length,
        keys: Object.keys(localStorage).sort(),
        hasTodos: "todos" in localStorage,
      };
    });
    assert(lsA.isStorage === true, "localStorage instanceof Storage failed in Chromium");
    assert(lsA.todos === "A1" && lsA.theme === "dark" && lsA.len === 2, `unexpected pageA ls: ${JSON.stringify(lsA)}`);
    assert(JSON.stringify(lsA.keys) === JSON.stringify(["theme", "todos"]), `pageA keys: ${JSON.stringify(lsA.keys)}`);
    assert(lsA.hasTodos === true, "'todos' in localStorage failed");

    const lsB = await pageB.evaluate(() => {
      localStorage.setItem("todos", "B1");
      localStorage.theme = "light";
      sessionStorage.setItem("draft", "sB");
      return {
        todos: localStorage.getItem("todos"),
        theme: localStorage.theme,
        len: localStorage.length,
        keys: Object.keys(localStorage).sort(),
      };
    });
    assert(lsB.todos === "B1" && lsB.theme === "light" && lsB.len === 2, `unexpected pageB ls: ${JSON.stringify(lsB)}`);

    // Verify Page A was not overwritten by Page B:
    const lsAAfterB = await pageA.evaluate(() => ({
      todos: localStorage.getItem("todos"),
      theme: localStorage.theme,
      draft: sessionStorage.getItem("draft"),
    }));
    assert(lsAAfterB.todos === "A1" && lsAAfterB.theme === "dark" && lsAAfterB.draft === "sA",
      `pageA overwritten by pageB: ${JSON.stringify(lsAAfterB)}`);

    // Trigger cross-tab update on Page A and check storage events on Page A2 vs Page B:
    await pageA.evaluate(() => { localStorage.setItem("todos", "A2"); });
    await pageA2.waitForFunction(() => window.__events.some((e) => e.key === "todos" && e.newValue === "A2"), { timeout: 5_000 });
    const eventsA2 = await pageA2.evaluate(() => window.__events);
    const eventsB = await pageB.evaluate(() => window.__events);
    assert(eventsA2.some((e) => e.key === "todos" && e.oldValue === "A1" && e.newValue === "A2" && e.isLocal === true),
      `pageA2 did not get stripped localStorage event: ${JSON.stringify(eventsA2)}`);
    assert(eventsB.length === 0, `pageB leaked storage events from pageA: ${JSON.stringify(eventsB)}`);

    // clear() on Page A must clear ONLY Page A:
    await pageA.evaluate(() => { localStorage.clear(); });
    const afterClearA = await pageA.evaluate(() => ({ len: localStorage.length, keys: Object.keys(localStorage) }));
    const afterClearB = await pageB.evaluate(() => ({
      len: localStorage.length,
      todos: localStorage.getItem("todos"),
      theme: localStorage.theme,
    }));
    assert(afterClearA.len === 0 && afterClearA.keys.length === 0, `pageA not cleared: ${JSON.stringify(afterClearA)}`);
    assert(afterClearB.len === 2 && afterClearB.todos === "B1" && afterClearB.theme === "light",
      `pageB damaged by pageA.clear(): ${JSON.stringify(afterClearB)}`);

    // 2. Same-origin IndexedDB isolation ("app" database on both pages)
    const idbPut = async (page, val) => page.evaluate((v) => new Promise((resolve, reject) => {
      const req = indexedDB.open("app", 1);
      req.onupgradeneeded = () => { req.result.createObjectStore("kv"); };
      req.onerror = () => reject(req.error);
      req.onsuccess = () => {
        const db = req.result;
        const tx = db.transaction("kv", "readwrite");
        tx.objectStore("kv").put(v, "k");
        tx.oncomplete = () => { db.close(); resolve(true); };
        tx.onerror = () => { db.close(); reject(tx.error); };
      };
    }), val);
    const idbRead = async (page) => page.evaluate(() => new Promise((resolve, reject) => {
      const req = indexedDB.open("app");
      req.onerror = () => reject(req.error);
      req.onsuccess = () => {
        const db = req.result;
        if (!db.objectStoreNames.contains("kv")) { db.close(); resolve(null); return; }
        const tx = db.transaction("kv", "readonly");
        const g = tx.objectStore("kv").get("k");
        g.onsuccess = () => { db.close(); resolve(g.result); };
        g.onerror = () => { db.close(); reject(g.error); };
      };
    }));

    await idbPut(pageA, "idb-from-A");
    await idbPut(pageB, "idb-from-B");
    assert((await idbRead(pageA)) === "idb-from-A", "pageA IndexedDB overwritten by pageB");
    assert((await idbRead(pageB)) === "idb-from-B", "pageB IndexedDB overwritten by pageA");

    const dbsA = await pageA.evaluate(async () => (await indexedDB.databases()).map((d) => d.name));
    const dbsB = await pageB.evaluate(async () => (await indexedDB.databases()).map((d) => d.name));
    assert(JSON.stringify(dbsA) === JSON.stringify(["app"]), `pageA databases(): ${JSON.stringify(dbsA)}`);
    assert(JSON.stringify(dbsB) === JSON.stringify(["app"]), `pageB databases(): ${JSON.stringify(dbsB)}`);

    await pageA.evaluate(() => new Promise((resolve, reject) => {
      const req = indexedDB.deleteDatabase("app");
      req.onsuccess = () => resolve();
      req.onerror = () => reject(req.error);
    }));
    const dbsAAfterDel = await pageA.evaluate(async () => (await indexedDB.databases()).map((d) => d.name));
    assert(dbsAAfterDel.length === 0, `pageA deleteDatabase left DB: ${JSON.stringify(dbsAAfterDel)}`);
    assert((await idbRead(pageB)) === "idb-from-B", "pageA deleteDatabase damaged pageB's IndexedDB");

    // 3. Same-origin Cache API isolation ("v1" cache on both pages)
    const cacheRes = await Promise.all([
      pageA.evaluate(async () => {
        const c = await caches.open("v1");
        await c.put("/item", new Response("cache-A"));
        return { keys: await caches.keys(), hit: await (await caches.match("/item")).text() };
      }),
      pageB.evaluate(async () => {
        const c = await caches.open("v1");
        await c.put("/item", new Response("cache-B"));
        return { keys: await caches.keys(), hit: await (await caches.match("/item")).text() };
      }),
    ]);
    assert(cacheRes[0].hit === "cache-A" && JSON.stringify(cacheRes[0].keys) === '["v1"]', `pageA cache: ${JSON.stringify(cacheRes[0])}`);
    assert(cacheRes[1].hit === "cache-B" && JSON.stringify(cacheRes[1].keys) === '["v1"]', `pageB cache: ${JSON.stringify(cacheRes[1])}`);
    await pageA.evaluate(() => caches.delete("v1"));
    const cacheBAfterDel = await pageB.evaluate(async () => await (await caches.match("/item")).text());
    assert(cacheBAfterDel === "cache-B", "pageA caches.delete damaged pageB's cache");

    // 4. Preview page falls back localStorage to sessionStorage
    const prevTab1 = await context.newPage();
    await prevTab1.goto(`${info.origin}/p/prev-a/`, { waitUntil: "domcontentloaded" });
    const prevCheck1 = await prevTab1.evaluate(() => {
      localStorage.setItem("todos", "prev-ls");
      sessionStorage.setItem("todos", "prev-ss");
      return { ls: localStorage.getItem("todos"), ss: sessionStorage.getItem("todos") };
    });
    assert(prevCheck1.ls === "prev-ls" && prevCheck1.ss === "prev-ss", `preview ls/ss collided: ${JSON.stringify(prevCheck1)}`);
    await prevTab1.close();
    const prevTab2 = await context.newPage();
    await prevTab2.goto(`${info.origin}/p/prev-a/`, { waitUntil: "domcontentloaded" });
    const prevCheck2 = await prevTab2.evaluate(() => localStorage.getItem("todos"));
    assert(prevCheck2 === null, `preview localStorage persisted across new tab: ${prevCheck2}`);
    assert((await pageB.evaluate(() => localStorage.getItem("todos"))) === "B1", "preview touched published localStorage");
    await prevTab2.close();

    // 5. Plain page makes zero _session fetches and shows no badge
    const plainPage = await context.newPage();
    await plainPage.goto(`${info.origin}/s/page-plain/`, { waitUntil: "networkidle" });
    const plainChildren = await plainPage.evaluate(() => document.body.children.length);
    assert(plainChildren === 1, `plain page mounted extra DOM nodes: ${plainChildren}`); // only <h1>
    const statsAfterPlain = await (await fetch(`${info.ctrl_url}/stats`)).json();
    assert(!statsAfterPlain.session_hits["page-plain"], `plain page fetched _session: ${JSON.stringify(statsAfterPlain)}`);
    await plainPage.close();

    // 6. Visitor persona.storage: public read works, mine/write throw OWNER_REQUIRED, neutral corner badge renders (no product name)
    const visitorCheck = await pageA.evaluate(async () => {
      const st = window.persona.storage;
      const ready = await st.ready;
      const pub = await st.get("public-read", "greeting");
      let mineErr = null;
      try { await st.get("mine", "x"); } catch (e) { mineErr = e.code; }
      let writeErr = null;
      try { await st.set("public-read", "greeting", { text: "hack" }); } catch (e) { writeErr = e.code; }
      const hosts = [...document.body.children].filter((el) => el.shadowRoot);
      const badgeBtn = hosts[0]?.shadowRoot?.querySelector("button");
      return {
        ready,
        pub,
        mineErr,
        writeErr,
        badgeCount: hosts.length,
        badgeTitle: badgeBtn?.title ?? null,
        badgeAria: badgeBtn?.getAttribute("aria-label") ?? null,
        badgeText: badgeBtn?.textContent?.trim() ?? null,
        badgeHTML: hosts[0]?.shadowRoot?.innerHTML ?? "",
      };
    });
    assert(visitorCheck.ready.mode === "visitor", `unexpected visitor ready: ${JSON.stringify(visitorCheck.ready)}`);
    assert(visitorCheck.pub?.value?.text === "hello visitors", `visitor public read failed: ${JSON.stringify(visitorCheck.pub)}`);
    assert(visitorCheck.mineErr === "OWNER_REQUIRED" && visitorCheck.writeErr === "OWNER_REQUIRED",
      `visitor guard failed: ${JSON.stringify(visitorCheck)}`);
    assert(visitorCheck.badgeCount === 1 && visitorCheck.badgeTitle === "Owner sign-in" && visitorCheck.badgeAria === "Owner sign-in",
      `visitor badge mismatch: ${JSON.stringify(visitorCheck)}`);
    assert(visitorCheck.badgeText === "" && !visitorCheck.badgeHTML.toLowerCase().includes("persona"),
      `visitor badge must not show product name: ${JSON.stringify(visitorCheck)}`);

    if (shotsDir) {
      await pageA.emulateMedia({ colorScheme: "light" });
      await pageA.screenshot({ path: path.join(shotsDir, "visitor-badge-light.png") });
      await pageA.emulateMedia({ colorScheme: "dark" });
      await pageA.evaluate(() => { document.documentElement.style.background = "#111113"; document.body.style.color = "#f5f5f7"; });
      await pageA.screenshot({ path: path.join(shotsDir, "visitor-badge-dark.png") });
    }

    // Opt-out meta tag suppresses the badge in Chromium:
    const optoutPage = await context.newPage();
    await optoutPage.goto(`${info.origin}/s/page-optout/`, { waitUntil: "domcontentloaded" });
    const optoutBadges = await optoutPage.evaluate(async () => {
      await window.persona.storage.ready;
      return [...document.body.children].filter((el) => el.shadowRoot).length;
    });
    assert(optoutBadges === 0, `meta opt-out page still rendered badge: ${optoutBadges}`);
    await optoutPage.close();

    // 7. Owner persona.storage: first public write shows 4s notice, second does not, signOut reverts to visitor + badge
    const ownerNotice = await pageB.evaluate(async () => {
      const st = window.persona.storage;
      await st.ready;
      await st.set("mine", "priv", { ok: true });
      const shadowsAfterMine = [...document.body.children].filter((el) => el.shadowRoot).length;
      await st.set("public-read", "pub1", { hello: 1 });
      const shadowsAfterPub1 = [...document.body.children].filter((el) => el.shadowRoot);
      const noticeText = shadowsAfterPub1[0]?.shadowRoot?.querySelector('[role="status"]')?.textContent ?? null;
      return { shadowsAfterMine, shadowCount: shadowsAfterPub1.length, noticeText };
    });
    assert(ownerNotice.shadowsAfterMine === 0, "mine write unexpectedly showed notice");
    assert(ownerNotice.shadowCount === 1 && ownerNotice.noticeText === "Saved to public data — anyone with the link can view it.",
      `unexpected public-write notice: ${JSON.stringify(ownerNotice)}`);

    if (shotsDir) {
      await pageB.emulateMedia({ colorScheme: "light" });
      await pageB.screenshot({ path: path.join(shotsDir, "public-notice-light.png") });
      await pageB.emulateMedia({ colorScheme: "dark" });
      await pageB.evaluate(() => { document.documentElement.style.background = "#111113"; document.body.style.color = "#f5f5f7"; });
      await pageB.screenshot({ path: path.join(shotsDir, "public-notice-dark.png") });
    }

    // Notice auto-dismisses after 4 seconds:
    await pageB.waitForFunction(
      () => [...document.body.children].filter((el) => el.shadowRoot).length === 0,
      { timeout: 6_500 },
    );

    // Second public write does not re-show notice; signOut reverts to visitor and mounts badge:
    const afterSignOut = await pageB.evaluate(async () => {
      const st = window.persona.storage;
      await st.set("public-read", "pub2", { hello: 2 });
      const shadowsAfterPub2 = [...document.body.children].filter((el) => el.shadowRoot).length;
      await st.signOut();
      const shadowsAfterOut = [...document.body.children].filter((el) => el.shadowRoot);
      return {
        shadowsAfterPub2,
        mode: st.mode,
        badgeTitle: shadowsAfterOut[0]?.shadowRoot?.querySelector("button")?.title ?? null,
      };
    });
    assert(afterSignOut.shadowsAfterPub2 === 0, "second public write re-showed notice");
    assert(afterSignOut.mode === "visitor" && afterSignOut.badgeTitle === "Owner sign-in",
      `signOut did not transition to visitor + badge: ${JSON.stringify(afterSignOut)}`);

    console.log(`PASS page_runtime_e2e: Chromium verified localStorage/sessionStorage/storage-event/IndexedDB/Cache isolation, preview fallback, persona.storage, neutral Shadow DOM badge + opt-out, and 4s public-write notice (runtime.min.js=${info.min_bytes} B)`);
  } finally {
    if (browser) await browser.close().catch(() => {});
    await stopHarness(proc, info.ctrl_url);
    if (cleanupDir) fs.rmSync(cleanupDir, { recursive: true, force: true });
  }
}

const overallTimer = setTimeout(() => {
  console.error(`TIMEOUT page_runtime_e2e: exceeded ${OVERALL_TIMEOUT_MS}ms`);
  process.exit(124);
}, OVERALL_TIMEOUT_MS);
overallTimer.unref();

run()
  .then(() => { clearTimeout(overallTimer); process.exit(0); })
  .catch((err) => {
    clearTimeout(overallTimer);
    console.error(`FAIL page_runtime_e2e: ${err?.stack || err}`);
    process.exit(1);
  });
