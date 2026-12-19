// Real app browser check of zero-blackout queued message handoff (#22388), with synthetic loopback HTTP/WS only.
// Usage: BASE_URL=http://127.0.0.1:4173 SHOTS_DIR=/tmp/queued-handoff-shots node web/e2e/queued-handoff.mjs
import assert from "node:assert/strict";
import { existsSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const args = process.argv.slice(2);
const flag = (name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : undefined;
};
const rawBase = args.find((a) => !a.startsWith("--")) ?? process.env.BASE_URL ?? "";
const baseUrl = new URL(rawBase);
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(baseUrl.hostname), "loopback servers only");
const base = baseUrl.toString().replace(/\/$/, "");
const shotsDir = flag("--shots") ?? process.env.SHOTS_DIR ?? "/tmp/queued-handoff-shots";
mkdirSync(shotsDir, { recursive: true });

const chromiumPath = flag("--chromium")
  ?? process.env.PERSONA_E2E_CHROMIUM
  ?? ["/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/usr/bin/google-chrome", "/usr/bin/chromium"].find((p) => existsSync(p));
assert.ok(chromiumPath && existsSync(chromiumPath), "Chromium executable not found (set PERSONA_E2E_CHROMIUM or --chromium)");

const watchdog = setTimeout(() => {
  console.error("TIMEOUT queued-handoff browser verification (120s)");
  process.exit(124);
}, 120_000);

const AT = "2026-12-04T07:00:00Z";
const MID = "demo";
const SID = "demo-main";

function installObserverScript(targetText) {
  const observerState = {
    started: false,
    minCount: Infinity,
    maxCount: 0,
    zeroFrames: 0,
    dupFrames: 0,
    samples: [],
  };
  const sample = () => {
    const bubbles = [...document.querySelectorAll("[data-user-bubble]")].filter((el) =>
      (el.querySelector("[data-bubble-text]")?.textContent ?? el.textContent ?? "").includes(targetText),
    ).length;
    const queued = [...document.querySelectorAll("[data-queue-row]")].filter((el) =>
      (el.querySelector("[data-queue-row-body]")?.textContent ?? el.textContent ?? "").includes(targetText),
    ).length;
    const total = bubbles + queued;
    if (!observerState.started) {
      if (total === 0) return;
      observerState.started = true;
    }
    observerState.minCount = Math.min(observerState.minCount, total);
    observerState.maxCount = Math.max(observerState.maxCount, total);
    if (total === 0) observerState.zeroFrames++;
    if (total > 1) observerState.dupFrames++;
    if (observerState.samples.length < 200) {
      observerState.samples.push({ t: Math.round(performance.now()), bubbles, queued, total });
    }
  };
  const mo = new MutationObserver(sample);
  mo.observe(document.body, { childList: true, subtree: true, characterData: true, attributes: true });
  globalThis.__handoffObserver = { mo, sample, state: observerState };
}

function readObserverScript() {
  const h = globalThis.__handoffObserver;
  h.sample();
  h.mo.disconnect();
  return h.state;
}

async function runTheme(browser, theme) {
  let rev = 10;
  let seq = 2;
  let mode = "background";
  let nextDelayMs = 0;
  let nextReply = { ok: true };
  let lastPost = null;
  let session = {
    machine_id: MID,
    session_id: SID,
    agent: "agy",
    title: "Persona",
    cwd: "/tmp/fictional-project",
    assistant: true,
    started_by_persona: true,
    state: "working",
    status: "working",
    background_working: true,
    updated_at: AT,
    state_since: AT,
    rev,
    capabilities: { send: true, read: true, interrupt: true, queue_edit: true, queue_send_now: true },
  };
  const items = [
    { id: "seed-1#0", seq: 1, ts: AT, role: "user", kind: "text", text: "Plan the release checklist.", client_msg_id: "seed-1" },
    { id: "seed-2#0", seq: 2, ts: AT, role: "assistant", kind: "text", text: "Working on the release checklist in the background." },
  ];

  const sockets = new Set();
  const broadcast = (payload) => {
    const raw = JSON.stringify(payload);
    for (const ws of sockets) ws.send(raw);
  };
  const pushSession = (patch) => {
    rev += 1;
    session = { ...session, ...patch, rev, updated_at: new Date().toISOString() };
    broadcast({ type: "sessions_delta", machine_id: MID, upsert: [session], remove: [] });
  };
  const pushUserEcho = (text, clientMsgId) => {
    const prev = seq;
    seq += 1;
    const item = { id: `u-${seq}#0`, seq, ts: new Date().toISOString(), role: "user", kind: "text", text, client_msg_id: clientMsgId };
    items.push(item);
    broadcast({ type: "items", machine_id: MID, session_id: SID, history: "h1", from_seq: prev, to_seq: seq, items: [item] });
  };

  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block" });
  await context.addInitScript(({ theme }) => {
    localStorage.setItem("persona.token", "synthetic-demo-token");
    localStorage.setItem("persona.language", "en");
    localStorage.setItem("persona.theme", theme);
  }, { theme });

  await context.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname.replace(/^\/api\/v1/, "");
    if (path === `/sessions/${MID}/${SID}/messages` && route.request().method() === "POST") {
      const data = route.request().postDataJSON();
      lastPost = { text: data.text, client_msg_id: data.client_msg_id };
      const delayMs = nextDelayMs;
      const reply = nextReply;
      if (delayMs > 0) await new Promise((r) => setTimeout(r, delayMs));
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(reply) });
      return;
    }
    if (path === `/sessions/${MID}/${SID}/queue` && route.request().method() === "POST") {
      const { keep = [] } = route.request().postDataJSON();
      const prev = [...(session.queued ?? [])];
      const next = keep.map((i) => prev[i]).filter((x) => typeof x === "string");
      pushSession({ queued: next });
      await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify({ queue: prev }) });
      return;
    }
    let body = {};
    if (path === "/machines") body = { machines: [{ id: MID, name: "Example computer", online: true, os: "linux" }] };
    else if (path === "/sessions" || path === "/sessions/list") body = { sessions: [session] };
    else if (path === "/interactions") body = { interactions: [] };
    else if (path === "/assistant") body = { machine_id: MID, main: SID, conversations: [session], tasks: [], memory: [] };
    else if (path === "/todos") body = { todos: [] };
    else if (path === `/sessions/${MID}/${SID}`) body = { session };
    else if (path === `/sessions/${MID}/${SID}/feed`) body = { items: [] };
    else if (path === `/sessions/${MID}/${SID}/items`) body = { items: url.searchParams.has("after_seq") ? [] : items, history: "h1", from_seq: 0, to_seq: seq, has_more: false };
    else if (path === "/extensions/ui") body = { slots: [] };
    else if (path === "/extensions") body = { extensions: [] };
    else if (path === "/managers") body = { managers: [] };
    await route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(body) });
  });

  await context.routeWebSocket("**/api/v1/ws**", (ws) => {
    sockets.add(ws);
    ws.send(JSON.stringify({
      type: "hello",
      server_version: "synthetic",
      hub_name: "Example hub",
      event_stream: "ev1",
      event_seq: 1,
      features: ["sessions_delta", "client_msg_id", "client_ops"],
    }));
    ws.onMessage((raw) => {
      try {
        const msg = JSON.parse(String(raw));
        if (msg.type === "app_ping") ws.send(JSON.stringify({ type: "pong" }));
      } catch {}
    });
    ws.onClose(() => sockets.delete(ws));
  });

  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (err) => errors.push(String(err)));
  page.setDefaultTimeout(12_000);

  await page.goto(`${base}/`);
  await page.locator("[data-chat-scroll]").waitFor();
  const composer = page.locator("[data-chat-dock] textarea").first();
  await composer.waitFor();

  const assertHealthy = () => page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth);

  // 1. Background supervision round: immediate UserBubble (< 100ms) even with 1500ms POST delay.
  mode = "background";
  nextDelayMs = 1500;
  nextReply = { ok: true };
  const bgText = "Background supervision check";
  await composer.fill(bgText);
  const bgStart = Date.now();
  await composer.press("Enter");
  await page.locator("[data-user-bubble]").filter({ hasText: bgText }).waitFor();
  const bgLatency = Date.now() - bgStart;
  assert.ok(bgLatency < 400, `background send should render immediately, took ${bgLatency}ms`);
  assert.equal(await page.locator("[data-queue-row]").count(), 0, "background round send must not enter QueuePanel");
  const deadlineBg = Date.now() + 5000;
  while (!lastPost && Date.now() < deadlineBg) await page.waitForTimeout(25);
  assert.ok(lastPost?.client_msg_id, "background POST should reach mock server");
  await page.waitForTimeout(1600);
  pushUserEcho(bgText, lastPost.client_msg_id);
  await page.locator(`[data-user-bubble]:not([data-send-state])`).filter({ hasText: bgText }).waitFor();

  // 2. Foreground queued -> dequeued -> 3000ms delayed echo: 0 blackout frames, visible count === 1 throughout.
  mode = "foreground";
  pushSession({ state: "working", status: "working", background_working: false, queued: [] });
  await page.waitForTimeout(100);

  const qText = "Check queued handoff continuity";
  await page.evaluate(installObserverScript, qText);
  nextDelayMs = 0;
  nextReply = { ok: true, queued: true };
  lastPost = null;
  await composer.fill(qText);
  await composer.press("Enter");

  await page.waitForFunction(() => globalThis.__handoffObserver?.state?.started === true);
  // Push server queued row and confirm queue display.
  pushSession({ queued: [qText] });
  await page.locator("[data-queue-row]").filter({ hasText: qText }).waitFor();
  assert.equal(await page.locator("[data-user-bubble]").filter({ hasText: qText }).count(), 0, "queued item must not duplicate into chat");
  assert.equal(await assertHealthy(), true, "no horizontal overflow while queued");
  await page.screenshot({ path: join(shotsDir, `${theme}-01-queued.png`) });

  // Server dequeues row while items echo is held back for 3000ms.
  const handoffStart = Date.now();
  pushSession({ queued: [] });
  await page.locator("[data-queue-row]").filter({ hasText: qText }).waitFor({ state: "detached" });
  await page.locator("[data-user-bubble]").filter({ hasText: qText }).waitFor();
  await page.locator('[data-message-feedback="processing"]').waitFor();
  const handoffFeedbackLatency = Date.now() - handoffStart;
  assert.ok(handoffFeedbackLatency < 1000, `Processing feedback took ${handoffFeedbackLatency}ms after dequeue`);
  assert.equal(await assertHealthy(), true, "no horizontal overflow during handoff");
  await page.screenshot({ path: join(shotsDir, `${theme}-02-handoff.png`) });

  // Hold echo well into the 3000ms window to confirm no expiry / flicker.
  await page.waitForTimeout(3000);
  const deadlineFg = Date.now() + 5000;
  while (!lastPost && Date.now() < deadlineFg) await page.waitForTimeout(25);
  assert.ok(lastPost?.client_msg_id, "foreground queued POST should reach mock server");
  pushUserEcho(qText, lastPost.client_msg_id);
  await page.locator(`[data-user-bubble]:not([data-send-state])`).filter({ hasText: qText }).waitFor();
  await page.waitForTimeout(150);

  const stats = await page.evaluate(readObserverScript);
  assert.equal(stats.started, true, "observer saw queued message");
  assert.equal(stats.zeroFrames, 0, `expected 0 blackout mutations, saw ${stats.zeroFrames}: ${JSON.stringify(stats.samples)}`);
  assert.equal(stats.dupFrames, 0, `expected 0 duplicate mutations, saw ${stats.dupFrames}: ${JSON.stringify(stats.samples)}`);
  assert.equal(stats.minCount, 1, `expected min visible count 1, got ${stats.minCount}`);
  assert.equal(stats.maxCount, 1, `expected max visible count 1, got ${stats.maxCount}`);
  await page.screenshot({ path: join(shotsDir, `${theme}-03-echoed.png`) });

  // 3. Explicit Delete on queued row removes permanently and never resurrects on queue clear.
  const delText = "Delete me from queue";
  nextDelayMs = 0;
  nextReply = { ok: true, queued: true };
  await composer.fill(delText);
  await composer.press("Enter");
  pushSession({ queued: [delText] });
  const delRow = page.locator("[data-queue-row]").filter({ hasText: delText });
  await delRow.waitFor();
  await delRow.locator("[data-queue-delete]").click();
  await delRow.waitFor({ state: "detached" });
  await page.waitForTimeout(200);
  assert.equal(await page.locator("[data-queue-row]").filter({ hasText: delText }).count(), 0);
  assert.equal(await page.locator("[data-user-bubble]").filter({ hasText: delText }).count(), 0, "deleted queued row must not resurrect");

  assert.equal(await page.locator("vite-error-overlay").count(), 0, "no Vite overlay");
  assert.deepEqual(errors, [], `unexpected page errors: ${errors.join("; ")}`);
  await context.close();
  console.log(`PASS queued-handoff E2E (${theme}): bgLatency=${bgLatency}ms handoffFeedback=${handoffFeedbackLatency}ms observer=${JSON.stringify({ min: stats.minCount, max: stats.maxCount, zero: stats.zeroFrames, dup: stats.dupFrames })}`);
}

let browser;
try {
  browser = await chromium.launch({ executablePath: chromiumPath, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
  for (const theme of ["light", "dark"]) await runTheme(browser, theme);
  console.log("PASS queued-handoff E2E (light + dark)");
} catch (err) {
  console.error("FAIL queued-handoff E2E", err);
  process.exitCode = 1;
} finally {
  await browser?.close();
  clearTimeout(watchdog);
}
