// Real optimized Persona Web with synthetic HTTP/WebSocket data; loopback only, no user's hub or external requests.
// node web/e2e/parked-watch.mjs <loopback-web-url> --shots <directory> [--chromium <executable>]
import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const args = process.argv.slice(2);
const flag = (n) => { const i = args.indexOf(n); return i < 0 ? undefined : args[i + 1]; };
const base = args[0]?.replace(/\/$/, "");
const shots = flag("--shots");
assert(base && shots, "usage: node web/e2e/parked-watch.mjs <loopback-web-url> --shots <directory> [--chromium <executable>]");
const origin = new URL(base);
assert(origin.protocol === "http:" && ["127.0.0.1", "localhost", "[::1]"].includes(origin.hostname), "only a loopback web server is allowed");
assert(!origin.username && !origin.password && !origin.search && !origin.hash);
mkdirSync(shots, { recursive: true });
const timeout = setTimeout(() => { console.error("TIMEOUT parked-watch browser checks (180s)"); process.exit(124); }, 180_000);
const now = Date.now();
const iso = ms => new Date(now + ms).toISOString();
const since = iso(-3600000);
const watch = { park_at: since, machine: "Example computer", command: "check-release --status", interval_s: 60, timeout_s: 10, trigger: "exit_code", exit_code: 0, risk: "low", observation: { checked_at: iso(-60000), failure: { code: "unavailable", message: "Waiting for the test computer" }, result: { exit_code: 1, summary: "Release is still building" } } };
const task = { id: "watch-task", title: "Wait for the release", origin: "demo-main", created_at: since, updated_at: since, agents: [],
  wait: { kind: "external_event", waiting_on: "Release", wake_condition: "The release is ready", since, until: iso(3600000), watch },
  supervision: { supervisor: "demo-main", state: "parked", parked: { reason: "Waiting for the release", until: iso(3600000), waiting_on: "external_event", count: 1 } } };
const tasks = [task];
const reads = [], writes = [], forbidden = [], cases = [];
const sid = "demo-main";
const api = async (route) => {
  const req = route.request(), path = new URL(req.url()).pathname.replace(/^\/api\/v1/, "");
  if (req.method() !== "GET") {
    writes.push({ method: req.method(), path });
    if (/^\/todos\/watch-task\/watch\/(check|stop)$/.test(path)) {
      assert.deepEqual(req.postDataJSON(), { park_at: since });
      if (path.endsWith("/stop")) watch.stopped = true;
      await route.fulfill({ status: path.endsWith("/stop") ? 204 : 202 }); return;
    }
    // The pre-existing Today-card refresh is mocked too; no model or real hub is contacted.
    if (!/\/(?:read|seen)$/.test(path) && path !== "/assistant/conversations/demo-main/today") {
      forbidden.push({ method: req.method(), path });
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "unexpected write in isolated fixture" }) }); return;
    }
    await route.fulfill({ contentType: "application/json", body: JSON.stringify({ ok: true }) }); return;
  }
  reads.push(path);
  const session = { machine_id: "demo", session_id: sid, title: "Example conversation", assistant: true, state: "idle", status: "idle", updated_at: since };
  let body = {};
  if (path === "/machines") body = { machines: [{ id: "demo", name: "Example computer", online: true, os: "linux" }] };
  else if (path === "/sessions") body = { sessions: [session] };
  else if (path === "/interactions") body = { interactions: [] };
  else if (path === "/assistant") body = { machine_id: "demo", main: sid, conversations: [session], tasks: [], memory: [] };
  else if (path === "/todos") body = { todos: tasks };
  else if (path === "/assistant/repositories") body = { manager: req.headers()["x-persona-manager"] || "assistant", catalog_revision: 0, repositories: [] };
  else if (/^\/todos\/[^/]+\/repositories$/.test(path)) body = { schema_version: 1, manager: req.headers()["x-persona-manager"] || "assistant", todo_id: path.split("/")[2], revision: 0, repositories: [] };
  else if (path === `/sessions/demo/${sid}`) body = { session };
  else if (path.endsWith("/feed")) body = { items: [] };
  else if (path.endsWith("/items")) body = { items: [], has_more: false };
  else if (path === "/extensions/ui") body = { slots: [] };
  else if (path === "/extensions") body = { extensions: [] };
  else if (path === "/managers") body = { managers: [] };
  await route.fulfill({ contentType: "application/json", body: JSON.stringify(body) });
};
const browser = await chromium.launch({ executablePath: flag("--chromium") || "/usr/bin/chromium", headless: true });
try {
  for (const theme of ["light", "dark"]) for (const size of ["standard", "large"]) {
    delete watch.stopped;
    const context = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block" });
    await context.addInitScript(({ theme, size }) => {
      localStorage.setItem("persona.token", "synthetic-demo-token");
      localStorage.setItem("persona.language", "en"); localStorage.setItem("persona.theme", theme); localStorage.setItem("persona.text-size", size);
    }, { theme, size });
    await context.route("**/*", async route => {
      const url = new URL(route.request().url());
      if (url.origin !== origin.origin) return route.abort();
      if (url.pathname.startsWith("/api/v1/")) return api(route);
      return route.continue();
    });
    await context.routeWebSocket("**/api/v1/ws**", ws => {
      ws.send(JSON.stringify({ type: "hello", server_version: "synthetic", hub_name: "Example hub", features: [] }));
      ws.onMessage(raw => { if (JSON.parse(String(raw)).type === "app_ping") ws.send(JSON.stringify({ type: "pong" })); });
    });
    const page = await context.newPage(); const errors = [];
    const watchRequests = [];
    page.on("request", request => { if (/\/TaskWatchInfo-[^/]+\.js$/.test(new URL(request.url()).pathname)) watchRequests.push(request.url()); });
    page.on("pageerror", error => errors.push(String(error)));
    page.setDefaultTimeout(15000);
    const openCard = async () => {
      const before = watchRequests.length;
      await page.goto(base);
      await page.locator('[data-tray-entry="parked"]').waitFor();
      await page.waitForLoadState("networkidle");
      assert.equal(watchRequests.length, before, "watch controls must not load at startup or idle");
      await page.locator('[data-tray-entry="parked"]').click();
      await page.locator('[data-task-wait-info="watch-task"] [data-watch-summary]').waitFor();
    };
    await openCard();
    const card = page.locator('[data-task-wait-info="watch-task"]');
    assert((await card.innerText()).includes("The release is ready"));
    assert((await card.locator("[data-watch-result]").innerText()).includes("Waiting for the test computer"));
    await card.locator('[data-wait-toggle]').click();
    const details = card.locator('[data-watch-details]');
    assert.equal(await details.getAttribute("open"), null);
    await details.locator("summary").click();
    assert((await details.innerText()).includes(watch.command));
    for (const id of ["watch-check", "watch-stop"]) {
      const box = await card.locator(`[data-testid="${id}"]`).boundingBox();
      assert(box && box.height >= 44 && box.width >= 44);
    }
    await page.screenshot({ path: join(shots, `watch-${theme}-${size}-active.png`) });
    await card.screenshot({ path: join(shots, `card-${theme}-${size}-active.png`) });
    await card.locator('[data-testid="watch-check"]').click();
    await card.getByRole("status").filter({ hasText: "Check requested" }).waitFor();
    await card.locator('[data-testid="watch-stop"]').click();
    await card.getByRole("status").filter({ hasText: "Watch stopped" }).waitFor();
    assert.equal(await card.locator('[data-testid="watch-check"]').count(), 0);
    await openCard();
    await card.getByRole("status").filter({ hasText: "Watch stopped" }).waitFor();
    assert.equal(await card.locator('[data-testid="watch-stop"]').count(), 0);
    await page.screenshot({ path: join(shots, `watch-${theme}-${size}-stopped-reload.png`) });
    await card.screenshot({ path: join(shots, `card-${theme}-${size}-stopped-reload.png`) });
    assert.deepEqual(errors, []);
    cases.push({ theme, size, stoppedAfterReload: true, controlsHidden: true });
    await context.close();
  }
  assert.deepEqual(forbidden, []);
  writeFileSync(join(shots, "results.json"), JSON.stringify({ cases, writes, forbidden }, null, 2));
  console.log(JSON.stringify({ cases, screenshots: cases.length * 4, forbidden }, null, 2));
} finally { clearTimeout(timeout); await browser.close(); }
