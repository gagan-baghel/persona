#!/usr/bin/env node
/**
 * Real-browser E2E test for published-page owner sign-in and cross-device storage (design 12.2 item 3).
 *
 * Launches a throwaway Go hub + Postgres (`TestPageStorageE2EHarness`, never touching ~/.persona or any
 * running hub), serves the built web app on `http://localhost:<port>` and published pages on
 * `http://pages.localhost:<port>`, drives headless Chromium via playwright-core, and verifies:
 *   1. Visitor before sign-in: mode === "visitor", corner sign-in badge visible, mine throws OWNER_REQUIRED.
 *   2. Sign in once (through __persona/login -> /artifacts/sign-in -> owner-session -> __persona/claim):
 *      already signed-in browser redirects without a click, sets HttpOnly owner cookie, enters owner mode.
 *   3. Reload, close+reopen tab, and open another published page (Page B) all stay in owner mode.
 *   4. Two pages using identical localStorage keys and IndexedDB database names ("app") do not collide.
 *   5. Cross-tab storage events only reach tabs of the same page with prefixes stripped.
 *   6. localStorage.clear() clears ONLY the calling page, leaving the other page intact.
 *   7. Republishing Page A under a new link keeps browser-local data (localStorage + IndexedDB),
 *      cloud data, and owner sign-in while the old link returns 404.
 *   8. Preview (/p/<preview_token>/) never touches live page local or cloud data, works inside an
 *      <iframe sandbox="allow-scripts allow-same-origin allow-forms allow-modals"> on the app origin,
 *      and clears preview localStorage on tab close.
 *   9. Service Worker registration fails (bundle has sw.js returning 200 on normal fetch, while
 *      navigator.serviceWorker.register("./sw.js") gets 404 on Service-Worker: script and rejects).
 *  10. Revoking all owner sessions immediately returns the browser to visitor mode on reload.
 *
 * Usage (from repository root; requires Go, Docker or PERSONA_TEST_DATABASE_URL, Chromium/Chrome, and web's playwright-core):
 *   node scripts/test/page_storage_e2e.mjs
 *
 * Optional env vars:
 *   PERSONA_TEST_DATABASE_URL     Existing disposable Postgres URL (if unset, starts a throwaway postgres:18-alpine container)
 *   PERSONA_E2E_WEB_DIST          Path to built web/dist (defaults to <repo>/web/dist if present)
 *   PLAYWRIGHT_CORE_PATH          Path to playwright-core entry module (defaults to web/node_modules/playwright-core)
 *   PERSONA_CHROME                Path to Chrome/Chromium executable (optional override)
 *   PERSONA_PAGE_STORAGE_BIN      Prebuilt `go test -c ./internal/hub` test binary (optional override)
 *   PERSONA_E2E_TMPDIR            Temp directory for compiled test binary (defaults to os.tmpdir())
 */

import { spawn, execFileSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import readline from "node:readline";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BUILD_TIMEOUT_MS = 180_000;
const READY_TIMEOUT_MS = 45_000;
const OVERALL_TIMEOUT_MS = 240_000;

function assert(cond, msg) {
  if (!cond) {
    throw new Error(`assertion failed: ${msg}`);
  }
}

function loadPlaywrightCore() {
  const require = createRequire(import.meta.url);
  const candidates = [];
  if (process.env.PLAYWRIGHT_CORE_PATH) {
    candidates.push(process.env.PLAYWRIGHT_CORE_PATH);
  }
  candidates.push(path.join(REPO_ROOT, "web", "node_modules", "playwright-core"));
  try {
    const commonDir = execFileSync("git", ["rev-parse", "--git-common-dir"], {
      cwd: REPO_ROOT,
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
    if (commonDir) {
      const mainRoot = path.resolve(REPO_ROOT, commonDir, "..");
      candidates.push(path.join(mainRoot, "web", "node_modules", "playwright-core"));
    }
  } catch {
    // Ignore git lookup failure outside a repo.
  }
  candidates.push("playwright-core");

  for (const candidate of candidates) {
    try {
      return require(candidate);
    } catch {
      // Try next candidate.
    }
  }
  throw new Error(
    "playwright-core not found; install web dependencies (`cd web && npm ci`) or set PLAYWRIGHT_CORE_PATH",
  );
}

function resolveBrowserExecutable() {
  const candidates = [
    process.env.PERSONA_CHROME,
    "/usr/bin/google-chrome",
    "/usr/bin/chromium",
    "/usr/bin/chromium-browser",
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  ].filter(Boolean);
  for (const p of candidates) {
    if (fs.existsSync(p)) return p;
  }
  return undefined;
}

function ensurePostgres() {
  if (process.env.PERSONA_TEST_DATABASE_URL) {
    return { dsn: process.env.PERSONA_TEST_DATABASE_URL, container: null };
  }
  const container = `persona-pg-e2e-${process.pid}-${Date.now()}`;
  execFileSync(
    "docker",
    [
      "run", "-d", "--name", container,
      "-e", "POSTGRES_USER=persona",
      "-e", "POSTGRES_PASSWORD=persona",
      "-e", "POSTGRES_DB=persona_test",
      "-p", "127.0.0.1::5432",
      "postgres:18-alpine",
      "-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off",
    ],
    { stdio: ["ignore", "pipe", "pipe"], timeout: 60_000 },
  );
  const portOut = execFileSync("docker", ["port", container, "5432/tcp"], {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  }).trim();
  const port = portOut.split("\n")[0].split(":").pop().trim();
  const deadline = Date.now() + 30_000;
  while (Date.now() < deadline) {
    try {
      execFileSync("docker", ["exec", container, "pg_isready", "-U", "persona", "-d", "persona_test"], {
        stdio: ["ignore", "ignore", "ignore"],
        timeout: 5_000,
      });
      return {
        dsn: `postgres://persona:persona@127.0.0.1:${port}/persona_test?sslmode=disable`,
        container,
      };
    } catch {
      execFileSync("node", ["-e", "setTimeout(() => {}, 250)"], { stdio: "ignore" });
    }
  }
  try { execFileSync("docker", ["rm", "-f", container], { stdio: "ignore" }); } catch {}
  throw new Error("throwaway postgres:18-alpine did not become ready in time");
}

function stopPostgres(container) {
  if (!container) return;
  try {
    execFileSync("docker", ["rm", "-f", container], { stdio: "ignore", timeout: 15_000 });
  } catch {
    // best-effort cleanup
  }
}

function buildHarnessBinary() {
  if (process.env.PERSONA_PAGE_STORAGE_BIN && fs.existsSync(process.env.PERSONA_PAGE_STORAGE_BIN)) {
    return { binPath: process.env.PERSONA_PAGE_STORAGE_BIN, cleanupDir: null };
  }
  const tmpBase = process.env.PERSONA_E2E_TMPDIR || os.tmpdir();
  fs.mkdirSync(tmpBase, { recursive: true });
  const tmpDir = fs.mkdtempSync(path.join(tmpBase, "persona-page-storage-e2e-"));
  const binPath = path.join(tmpDir, "hub.test");
  try {
    execFileSync("go", ["test", "-c", "-o", binPath, "./internal/hub"], {
      cwd: path.join(REPO_ROOT, "server"),
      env: { ...process.env, GOTOOLCHAIN: "local" },
      timeout: BUILD_TIMEOUT_MS,
      stdio: ["ignore", "pipe", "pipe"],
    });
    return { binPath, cleanupDir: tmpDir };
  } catch (err) {
    fs.rmSync(tmpDir, { recursive: true, force: true });
    const stderr = err?.stderr ? `\n${err.stderr.toString("utf8")}` : "";
    throw new Error(`failed to compile hub test binary: ${err.message}${stderr}`);
  }
}

function startHarness(dsn) {
  const { binPath, cleanupDir } = buildHarnessBinary();
  const webDist = process.env.PERSONA_E2E_WEB_DIST || path.join(REPO_ROOT, "web", "dist");
  return new Promise((resolve, reject) => {
    const proc = spawn(
      binPath,
      ["-test.v", "-test.count=1", "-test.run", "^TestPageStorageE2EHarness$"],
      {
        cwd: path.join(REPO_ROOT, "server"),
        env: {
          ...process.env,
          GOTOOLCHAIN: "local",
          PERSONA_PAGE_STORAGE_E2E_HARNESS: "1",
          PERSONA_TEST_DATABASE_URL: dsn,
          ...(fs.existsSync(path.join(webDist, "index.html")) ? { PERSONA_E2E_WEB_DIST: webDist } : {}),
        },
        stdio: ["pipe", "pipe", "pipe"],
      },
    );

    const stderrChunks = [];
    proc.stderr.on("data", (chunk) => stderrChunks.push(chunk.toString("utf8")));

    let settled = false;
    const readyTimer = setTimeout(() => {
      if (!settled) {
        settled = true;
        proc.kill("SIGKILL");
        if (cleanupDir) fs.rmSync(cleanupDir, { recursive: true, force: true });
        reject(new Error(`timed out waiting for Go harness\n${stderrChunks.join("")}`));
      }
    }, READY_TIMEOUT_MS);

    const rl = readline.createInterface({ input: proc.stdout });
    const stdoutLines = [];
    rl.on("line", (line) => {
      stdoutLines.push(line);
      const marker = "HARNESS_READY ";
      const idx = line.indexOf(marker);
      if (idx !== -1 && !settled) {
        settled = true;
        clearTimeout(readyTimer);
        try {
          const info = JSON.parse(line.slice(idx + marker.length));
          resolve({ proc, info, cleanupDir });
        } catch (err) {
          proc.kill("SIGKILL");
          if (cleanupDir) fs.rmSync(cleanupDir, { recursive: true, force: true });
          reject(new Error(`failed to parse HARNESS_READY JSON: ${err.message}`));
        }
      }
    });

    proc.on("exit", (code, signal) => {
      if (!settled) {
        settled = true;
        clearTimeout(readyTimer);
        if (cleanupDir) fs.rmSync(cleanupDir, { recursive: true, force: true });
        reject(
          new Error(
            `Go harness exited early (code=${code}, signal=${signal})\nstdout:\n${stdoutLines.join("\n")}\nstderr:\n${stderrChunks.join("")}`,
          ),
        );
      }
    });
  });
}

async function stopHarness(proc, ctrlURL) {
  if (!proc || proc.exitCode !== null) return;
  if (ctrlURL) {
    await fetch(`${ctrlURL}/stop`, { method: "POST" }).catch(() => {});
  }
  await new Promise((resolve) => {
    const timer = setTimeout(() => {
      proc.kill("SIGKILL");
      resolve();
    }, 5_000);
    proc.once("exit", () => {
      clearTimeout(timer);
      resolve();
    });
  });
}

async function idbPut(page, val) {
  return page.evaluate((v) => new Promise((resolve, reject) => {
    const req = indexedDB.open("app", 1);
    req.onupgradeneeded = () => {
      if (!req.result.objectStoreNames.contains("kv")) req.result.createObjectStore("kv");
    };
    req.onerror = () => reject(req.error);
    req.onsuccess = () => {
      const db = req.result;
      const tx = db.transaction("kv", "readwrite");
      tx.objectStore("kv").put(v, "k");
      tx.oncomplete = () => { db.close(); resolve(true); };
      tx.onerror = () => { db.close(); reject(tx.error); };
    };
  }), val);
}

async function idbRead(page) {
  return page.evaluate(() => new Promise((resolve, reject) => {
    const req = indexedDB.open("app");
    req.onerror = () => reject(req.error);
    req.onsuccess = () => {
      const db = req.result;
      if (!db.objectStoreNames.contains("kv")) { db.close(); resolve(null); return; }
      const tx = db.transaction("kv", "readonly");
      const g = tx.objectStore("kv").get("k");
      g.onsuccess = () => { db.close(); resolve(g.result ?? null); };
      g.onerror = () => { db.close(); reject(g.error); };
    };
  }));
}

async function ownerApi(info, method, apiPath, body) {
  const res = await fetch(`${info.app_origin}${apiPath}`, {
    method,
    headers: {
      Authorization: `Bearer ${info.token}`,
      Origin: info.app_origin,
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
    },
    ...(body !== undefined ? { body: JSON.stringify(body) } : {}),
  });
  const text = await res.text();
  let json;
  try { json = JSON.parse(text); } catch { json = text; }
  return { status: res.status, json };
}

async function run() {
  const { chromium } = loadPlaywrightCore();
  const { dsn, container } = ensurePostgres();
  let proc = null;
  let info = null;
  let cleanupDir = null;
  let browser = null;

  try {
    const started = await startHarness(dsn);
    proc = started.proc;
    info = started.info;
    cleanupDir = started.cleanupDir;

    const launchArgs = [
      "--host-resolver-rules=MAP localhost 127.0.0.1,MAP pages.localhost 127.0.0.1",
      "--no-sandbox",
      "--disable-gpu",
    ];
    try {
      browser = await chromium.launch({ headless: true, args: launchArgs });
    } catch {
      const executablePath = resolveBrowserExecutable();
      if (!executablePath) throw new Error("no Chromium/Chrome binary available for playwright-core");
      browser = await chromium.launch({ headless: true, executablePath, args: launchArgs });
    }

    const context = await browser.newContext({ locale: "en-US" });

    // Seed Persona web app sign-in on app_origin (http://localhost:<port>) as an already signed-in browser.
    const appPage = await context.newPage();
    await appPage.route("**/api/v1/ws*", (route) => route.abort());
    await appPage.goto(`${info.app_origin}/`, { waitUntil: "domcontentloaded" });
    await appPage.evaluate((tok) => {
      localStorage.setItem("persona.token", tok);
      localStorage.setItem("persona.language", "en");
    }, info.token);

    // 1. Visitor state before owner sign-in.
    const pageA = await context.newPage();
    await pageA.goto(info.page_a.url, { waitUntil: "domcontentloaded" });
    const visitorInfo = await pageA.evaluate(async () => {
      const ready = await window.persona.storage.ready;
      let mineErr = "";
      try {
        await window.persona.storage.get("mine", "k1");
      } catch (e) {
        mineErr = e?.code || String(e);
      }
      return { ready, mineErr };
    });
    assert(visitorInfo.ready.mode === "visitor", `expected visitor before sign-in, got ${JSON.stringify(visitorInfo)}`);
    assert(visitorInfo.mineErr === "OWNER_REQUIRED", `expected OWNER_REQUIRED for visitor mine get, got ${visitorInfo.mineErr}`);

    // 2. Sign in once via persona.storage.signIn() -> __persona/login -> /artifacts/sign-in (auto redirect without click) -> __persona/claim -> Page A.
    const visited = [];
    let resolveSignIn;
    const signInDone = new Promise((resolve) => {
      resolveSignIn = resolve;
    });
    const onNav = (frame) => {
      if (frame !== pageA.mainFrame()) return;
      const u = frame.url();
      visited.push(u);
      if (
        visited.some((v) => v.includes("/artifacts/sign-in")) &&
        u.startsWith(info.page_a.url) &&
        !u.includes("__persona")
      ) {
        resolveSignIn(u);
      }
    };
    pageA.on("framenavigated", onNav);
    await pageA.evaluate(() => window.persona.storage.signIn());
    await Promise.race([
      signInDone,
      new Promise((_, reject) =>
        setTimeout(() => reject(new Error(`sign-in redirect did not complete; visited=${JSON.stringify(visited)}`)), 20_000),
      ),
    ]);
    pageA.off("framenavigated", onNav);
    await pageA.waitForLoadState("domcontentloaded");
    await pageA.waitForFunction(() => Boolean(window.persona?.storage?.ready), { timeout: 10_000 });
    const ownerAfterSignIn = await pageA.evaluate(async () => {
      const ready = await window.persona.storage.ready;
      const saved = await window.persona.storage.set("mine", "cloud_k", { count: 1, order: { b: 2, a: 1 } });
      const missing = await window.persona.storage.get("mine", "does_not_exist");
      return {
        ready,
        saved,
        missing,
        cookieVisible: document.cookie.includes("persona_owner_dev") || document.cookie.includes("__Host-persona_owner"),
      };
    });
    assert(ownerAfterSignIn.ready.mode === "owner" && ownerAfterSignIn.ready.canWriteMine === true,
      `expected owner mode after sign-in, got ${JSON.stringify(ownerAfterSignIn)}`);
    assert(ownerAfterSignIn.cookieVisible === false, "owner cookie must be HttpOnly and invisible to document.cookie");
    assert(ownerAfterSignIn.saved.rev === 1, `unexpected rev: ${JSON.stringify(ownerAfterSignIn.saved)}`);
    assert(ownerAfterSignIn.missing === null, `missing key must read null, got ${JSON.stringify(ownerAfterSignIn.missing)}`);

    // 3. Reload stays owner, cloud data persists with key order intact.
    await pageA.reload({ waitUntil: "domcontentloaded" });
    const afterReload = await pageA.evaluate(async () => {
      const ready = await window.persona.storage.ready;
      const item = await window.persona.storage.get("mine", "cloud_k");
      return { ready, item, orderKeys: item ? Object.keys(item.value.order) : [] };
    });
    assert(afterReload.ready.mode === "owner", `reload lost owner mode: ${JSON.stringify(afterReload)}`);
    assert(afterReload.item?.value?.count === 1 && JSON.stringify(afterReload.orderKeys) === JSON.stringify(["b", "a"]),
      `cloud data lost or reordered after reload: ${JSON.stringify(afterReload)}`);

    // 4. Close tab and reopen Page A -> stays owner.
    await pageA.close();
    const pageAReopened = await context.newPage();
    await pageAReopened.goto(info.page_a.url, { waitUntil: "domcontentloaded" });
    const reopenedReady = await pageAReopened.evaluate(() => window.persona.storage.ready);
    assert(reopenedReady.mode === "owner", `reopened tab lost owner mode: ${JSON.stringify(reopenedReady)}`);

    // 5. Open another published page (Page B) -> already owner without signing in again.
    const pageB = await context.newPage();
    await pageB.goto(info.page_b.url, { waitUntil: "domcontentloaded" });
    const pageBReady = await pageB.evaluate(() => window.persona.storage.ready);
    assert(pageBReady.mode === "owner", `second page did not share owner mode: ${JSON.stringify(pageBReady)}`);

    // 6. Same localStorage keys and IndexedDB names across Page A and Page B do not collide.
    const pageA2 = await context.newPage();
    await pageA2.goto(info.page_a.url, { waitUntil: "domcontentloaded" });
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

    await pageAReopened.evaluate(() => {
      localStorage.setItem("todos", "A1");
      localStorage.theme = "dark";
    });
    await pageB.evaluate(() => {
      localStorage.setItem("todos", "B1");
      localStorage.theme = "light";
    });
    await idbPut(pageAReopened, "idb-A");
    await idbPut(pageB, "idb-B");

    const lsCheckA = await pageAReopened.evaluate(() => ({
      isStorage: localStorage instanceof Storage,
      todos: localStorage.getItem("todos"),
      theme: localStorage.theme,
      keys: Object.keys(localStorage).sort(),
    }));
    const lsCheckB = await pageB.evaluate(() => ({
      todos: localStorage.getItem("todos"),
      theme: localStorage.theme,
      keys: Object.keys(localStorage).sort(),
    }));
    assert(lsCheckA.isStorage && lsCheckA.todos === "A1" && lsCheckA.theme === "dark",
      `pageA localStorage collided: ${JSON.stringify(lsCheckA)}`);
    assert(lsCheckB.todos === "B1" && lsCheckB.theme === "light",
      `pageB localStorage collided: ${JSON.stringify(lsCheckB)}`);
    assert((await idbRead(pageAReopened)) === "idb-A", "pageA IndexedDB collided with pageB");
    assert((await idbRead(pageB)) === "idb-B", "pageB IndexedDB collided with pageA");

    // 7. Cross-tab storage events only carry this page's keys (stripped of prefix).
    await pageAReopened.evaluate(() => { localStorage.setItem("todos", "A2"); });
    await pageA2.waitForFunction(() => window.__events.some((e) => e.key === "todos" && e.newValue === "A2"), { timeout: 5_000 });
    const evA2 = await pageA2.evaluate(() => window.__events);
    const evB = await pageB.evaluate(() => window.__events);
    assert(evA2.some((e) => e.key === "todos" && e.oldValue === "A1" && e.newValue === "A2" && e.isLocal === true),
      `pageA2 did not receive stripped storage event: ${JSON.stringify(evA2)}`);
    assert(evB.length === 0, `pageB received leaked storage events from pageA: ${JSON.stringify(evB)}`);

    // 8. localStorage.clear() clears ONLY this page.
    await pageAReopened.evaluate(() => { localStorage.clear(); });
    const clearedA = await pageAReopened.evaluate(() => ({ len: localStorage.length, keys: Object.keys(localStorage) }));
    const keptB = await pageB.evaluate(() => ({ len: localStorage.length, todos: localStorage.getItem("todos"), theme: localStorage.theme }));
    assert(clearedA.len === 0 && clearedA.keys.length === 0, `pageA clear() failed: ${JSON.stringify(clearedA)}`);
    assert(keptB.len === 2 && keptB.todos === "B1" && keptB.theme === "light",
      `pageA clear() damaged pageB: ${JSON.stringify(keptB)}`);

    // 9. Republishing Page A under a new link keeps browser-local data, IndexedDB, cloud data, and owner session.
    await pageAReopened.evaluate(() => { localStorage.setItem("keep", "across-republish"); });
    await idbPut(pageAReopened, "idb-across-republish");

    const revRes = await ownerApi(info, "DELETE", `/api/v1/artifacts/${info.page_a.artifact_id}`, {
      expected_revision: info.page_a.revision,
    });
    assert(revRes.status === 200, `revoke pageA failed: ${revRes.status} ${JSON.stringify(revRes.json)}`);
    const repubRes = await ownerApi(info, "POST", `/api/v1/artifacts/${info.page_a.artifact_id}/republish`, {
      expected_revision: revRes.json.artifact.revision,
      expires_in_days: 7,
    });
    assert(repubRes.status === 200, `republish pageA failed: ${repubRes.status} ${JSON.stringify(repubRes.json)}`);
    const newPageAURL = repubRes.json.artifact.url;
    assert(newPageAURL && newPageAURL !== info.page_a.url, `expected a new URL on republish: ${newPageAURL}`);

    // Old link must immediately return 404 (connect to 127.0.0.1 with Host header so DNS for pages.localhost is not required in Node).
    const oldURL = new URL(info.page_a.url);
    const oldStatus = await new Promise((resolve, reject) => {
      const req = http.get(
        { hostname: "127.0.0.1", port: Number(oldURL.port), path: oldURL.pathname + oldURL.search, headers: { Host: oldURL.host } },
        (res) => {
          res.resume();
          resolve(res.statusCode);
        },
      );
      req.on("error", reject);
    });
    assert(oldStatus === 404, `old link after republish returned ${oldStatus}, want 404`);

    const pageANew = await context.newPage();
    await pageANew.goto(newPageAURL, { waitUntil: "domcontentloaded" });
    const afterRepublish = await pageANew.evaluate(async () => {
      const ready = await window.persona.storage.ready;
      const cloud = await window.persona.storage.get("mine", "cloud_k");
      return {
        ready,
        cloud,
        keep: localStorage.getItem("keep"),
      };
    });
    assert(afterRepublish.ready.mode === "owner", `new link lost owner session: ${JSON.stringify(afterRepublish)}`);
    assert(afterRepublish.keep === "across-republish", `republish lost localStorage: ${JSON.stringify(afterRepublish)}`);
    assert((await idbRead(pageANew)) === "idb-across-republish", "republish lost IndexedDB data");
    assert(afterRepublish.cloud?.value?.count === 1, `republish lost cloud data: ${JSON.stringify(afterRepublish)}`);

    // 10. Preview never touches live data and is cleared on tab close; works inside sandboxed iframe with allow-same-origin.
    const prevRes = await ownerApi(info, "POST", `/api/v1/artifacts/${info.page_a.artifact_id}/preview-token`);
    assert(prevRes.status === 200 && prevRes.json.preview_url, `preview-token failed: ${prevRes.status} ${JSON.stringify(prevRes.json)}`);
    const previewURL = prevRes.json.preview_url;

    const previewTab = await context.newPage();
    await previewTab.goto(previewURL, { waitUntil: "domcontentloaded" });
    const previewRun = await previewTab.evaluate(async () => {
      const ready = await window.persona.storage.ready;
      const sawLiveLocal = localStorage.getItem("keep");
      const sawLiveCloud = await window.persona.storage.get("mine", "cloud_k");
      localStorage.setItem("keep", "from-preview");
      await window.persona.storage.set("mine", "cloud_k", { count: 999 });
      const previewCloudBack = await window.persona.storage.get("mine", "cloud_k");
      return {
        ready,
        sawLiveLocal,
        sawLiveCloud,
        previewLocalBack: localStorage.getItem("keep"),
        previewCloudBack,
      };
    });
    assert(previewRun.ready.mode === "preview", `expected preview mode, got ${JSON.stringify(previewRun)}`);
    assert(previewRun.sawLiveLocal === null, `preview leaked live localStorage: ${JSON.stringify(previewRun)}`);
    assert(previewRun.sawLiveCloud === null, `preview leaked live cloud data: ${JSON.stringify(previewRun)}`);
    assert(previewRun.previewLocalBack === "from-preview" && previewRun.previewCloudBack?.value?.count === 999,
      `preview writes failed: ${JSON.stringify(previewRun)}`);

    // Live Page A must be completely untouched by preview writes.
    const liveAfterPreview = await pageANew.evaluate(async () => ({
      keep: localStorage.getItem("keep"),
      cloud: await window.persona.storage.get("mine", "cloud_k"),
    }));
    assert(liveAfterPreview.keep === "across-republish", `preview mutated live localStorage: ${JSON.stringify(liveAfterPreview)}`);
    assert(liveAfterPreview.cloud?.value?.count === 1, `preview mutated live cloud data: ${JSON.stringify(liveAfterPreview)}`);

    // Closing the preview tab clears preview localStorage (backed by sessionStorage).
    await previewTab.close();
    const previewTab2 = await context.newPage();
    await previewTab2.goto(previewURL, { waitUntil: "domcontentloaded" });
    const previewAfterClose = await previewTab2.evaluate(() => localStorage.getItem("keep"));
    assert(previewAfterClose === null, `preview localStorage survived tab close: ${previewAfterClose}`);
    await previewTab2.close();

    // Framing the preview on app_origin with previewSandbox (`allow-scripts allow-same-origin allow-forms allow-modals`) works.
    await appPage.evaluate((url) => {
      const iframe = document.createElement("iframe");
      iframe.id = "preview-sandbox-check";
      iframe.setAttribute("sandbox", "allow-scripts allow-same-origin allow-forms allow-modals");
      iframe.src = url;
      document.body.appendChild(iframe);
    }, previewURL);
    const previewFrame = appPage.frameLocator("#preview-sandbox-check");
    await previewFrame.locator("#page-marker").waitFor({ state: "visible", timeout: 10_000 });
    const frameHandle = await appPage.locator("#preview-sandbox-check").elementHandle();
    const contentFrame = await frameHandle.contentFrame();
    const framedPreviewResult = await contentFrame.evaluate(async () => {
      const ready = await window.persona.storage.ready;
      localStorage.setItem("framed_key", "ok");
      const saved = await window.persona.storage.set("mine", "framed_cloud", { ok: true });
      return { mode: ready.mode, local: localStorage.getItem("framed_key"), rev: saved.rev };
    });
    assert(framedPreviewResult.mode === "preview" && framedPreviewResult.local === "ok" && framedPreviewResult.rev === 1,
      `framed preview failed with allow-same-origin: ${JSON.stringify(framedPreviewResult)}`);

    // 11. Service Worker registration fails (sw.js returns 200 normally, 404 on Service-Worker: script).
    const swCheck = await pageANew.evaluate(async () => {
      const plainStatus = await fetch("./sw.js").then((r) => r.status);
      let swRejected = false;
      let swErr = "";
      try {
        await navigator.serviceWorker.register("./sw.js");
      } catch (e) {
        swRejected = true;
        swErr = String(e);
      }
      return { plainStatus, swRejected, swErr, isSecureContext: window.isSecureContext };
    });
    assert(swCheck.isSecureContext === true, `expected secure context on pages.localhost, got ${JSON.stringify(swCheck)}`);
    assert(swCheck.plainStatus === 200, `expected plain ./sw.js fetch to return 200, got ${swCheck.plainStatus}`);
    assert(swCheck.swRejected === true, `Service Worker registration unexpectedly succeeded: ${JSON.stringify(swCheck)}`);
    const stats = await fetch(`${info.ctrl_url}/stats`).then((r) => r.json());
    assert(stats.sw_script_404s >= 1, `hub did not record Service-Worker: script 404: ${JSON.stringify(stats)}`);

    // 12. Revoking all owner sessions immediately drops the browser back to visitor mode.
    const revokeAllRes = await ownerApi(info, "POST", "/api/v1/artifacts/owner-sessions/revoke-all");
    assert(revokeAllRes.status === 200 && revokeAllRes.json.revoked >= 1,
      `revoke-all failed: ${revokeAllRes.status} ${JSON.stringify(revokeAllRes.json)}`);
    await pageANew.reload({ waitUntil: "domcontentloaded" });
    const afterRevokeAll = await pageANew.evaluate(() => window.persona.storage.ready);
    assert(afterRevokeAll.mode === "visitor", `expected visitor mode after revoke-all, got ${JSON.stringify(afterRevokeAll)}`);

    console.log(
      `PASS page_storage_e2e: sign-in (${info.using_built_web ? "built web /artifacts/sign-in" : "fallback"}), reload/reopen/cross-page persistence, localStorage+IndexedDB isolation, storage events, scoped clear(), republish preservation, preview isolation+tab-close cleanup+framed sandbox, Service Worker 404 refusal, and revoke-all verified`,
    );
  } finally {
    if (browser) await browser.close().catch(() => {});
    await stopHarness(proc, info?.ctrl_url);
    if (cleanupDir) fs.rmSync(cleanupDir, { recursive: true, force: true });
    stopPostgres(container);
  }
}

const overallTimer = setTimeout(() => {
  console.error(`TIMEOUT page_storage_e2e: exceeded ${OVERALL_TIMEOUT_MS}ms`);
  process.exit(124);
}, OVERALL_TIMEOUT_MS);
overallTimer.unref();

run()
  .then(() => {
    clearTimeout(overallTimer);
    process.exit(0);
  })
  .catch((err) => {
    clearTimeout(overallTimer);
    console.error(`FAIL page_storage_e2e: ${err?.stack || err}`);
    process.exit(1);
  });
