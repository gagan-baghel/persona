// An extension's sandbox notice and its admin link (#21792), in the production build against a synthetic loopback hub.
// In the admin scope the hub's own GET /api/v1/admin/state answers and the notice opens the admin page's network block;
// outside it the app API answers instead (401), so the notice says where to open the admin page rather than linking to
// the web client's "page not found". Build web first, then: node web/e2e/sandbox-admin-link.mjs <absolute-output-directory>
import assert from "node:assert/strict";
import { createServer as httpServer } from "node:http";
import { mkdir, writeFile } from "node:fs/promises";
import { dirname, isAbsolute, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { preview } from "vite";
import { ownedCleanup } from "./extension-mirrors-cleanup.mjs";

const web = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const output = process.argv[2];
assert.ok(output && isAbsolute(output) && !resolve(output).startsWith(resolve(web, "..") + "/"));
const id = "example-sync";
const extension = { id, name: "Example Sync", kind: "process", source: "installed", status: "running", version: "1.0.0", enabled: true,
  description: "A synthetic extension whose sandbox blocked an address.", form: { fields: [] }, config: {}, secrets: [], permissions: [],
  sandbox: { enabled: true, default: true, chosen: false, active: true,
    egress: { allowed: 0, denied: 26, last_denied: "registry.example.org:443", denied_at: new Date(Date.now() - 40 * 60_000).toISOString() } } };
let browser, vite, mock, currentPage, timedOut = false, verdict = "FAIL";
let adminInScope = true;
const cleanup = ownedCleanup(() => ({ browser, vite, mock }));
const screenshots = [];
const deadline = setTimeout(() => {
  timedOut = true;
  console.error("WEB_SANDBOX_ADMIN_LINK TIMEOUT");
  const force = setTimeout(() => process.exit(1), 5_000);
  void cleanup().then(() => { clearTimeout(force); process.exit(1); });
}, 180_000);
try {
  await mkdir(output, { recursive: true });
  mock = httpServer((req, res) => {
    const path = new URL(req.url, "http://127.0.0.1").pathname;
    const json = (data, status = 200) => { res.writeHead(status, { "Content-Type": "application/json" }); res.end(JSON.stringify(data)); };
    // Out of scope the hub hands this path to the app API, which does not know it (docs/operations/admin.md "Access scope").
    if (path === "/api/v1/admin/state") return adminInScope ? json({ password_set: true, logged_in: false, can_setup: false, hub_name: "Fixture hub" })
      : json({ code: "invalid_token", error: "invalid token" }, 401);
    if (path === "/api/v1/managers") return json({ default: "assistant", managers: [{ id: "assistant", name: "Hub manager", online: true, builtin: true }] });
    if (path === `/api/v1/extensions/${id}/-/`) return json(extension);
    if (path.endsWith("/-/upgrades")) return json({ auto: false, upgrades: [] });
    if (path.endsWith("/extensions")) return json({ extensions: [extension], can_install: true, markets: false });
    return json({ machines: [], sessions: [], agents: [], groups: [], items: [], interactions: [], todos: [], workflows: [],
      extensions: [], conversations: [], providers: [], channels: [], personas: [], count: 0, total: 0 });
  });
  await new Promise((done, reject) => { mock.once("error", reject); mock.listen(0, "127.0.0.1", done); });
  const mockURL = `http://127.0.0.1:${mock.address().port}`;
  vite = await preview({ root: web, preview: { host: "127.0.0.1", port: 0, proxy: { "/api": { target: mockURL, changeOrigin: true, ws: true } } } });
  const appURL = `http://127.0.0.1:${vite.httpServer.address().port}`;
  browser = await chromium.launch({ channel: "chrome", headless: true, args: ["--no-sandbox"] });
  for (const scope of ["in", "out"]) for (const language of ["en", "zh-Hans"]) for (const scheme of ["light", "dark"]) {
    adminInScope = scope === "in";
    const context = await browser.newContext({ viewport: { width: 1280, height: 1000 }, locale: language === "en" ? "en-US" : "zh-CN", colorScheme: scheme });
    await context.addInitScript(({ scheme, language }) => {
      localStorage.setItem("persona.token", "synthetic-browser-token");
      localStorage.setItem("persona.language", language); localStorage.setItem("persona.theme", scheme);
    }, { scheme, language });
    await context.route("**/*", (route) => new URL(route.request().url()).origin === appURL ? route.continue() : route.abort());
    await context.routeWebSocket("**/api/v1/ws?*", (ws) => ws.onMessage((raw) => {
      const message = JSON.parse(String(raw));
      if (message.type === "client_hello") {
        ws.send(JSON.stringify({ type: "hello", server_version: "fixture", hub_name: "Fixture hub", features: ["extensions", "managers"], resumed: false }));
        ws.send(JSON.stringify({ type: "machines", machines: [] })); ws.send(JSON.stringify({ type: "sessions", sessions: [] }));
      } else if (message.type === "app_ping") ws.send(JSON.stringify({ type: "pong" }));
    }));
    const page = await context.newPage(), errors = [];
    currentPage = page;
    page.on("pageerror", (error) => errors.push(error.message));
    await page.goto(`${appURL}/settings?tab=extensions&extension=${id}`);
    await page.evaluate((dark) => document.documentElement.classList.toggle("dark", dark), scheme === "dark");
    const notice = page.locator("[data-sandbox-blocked]");
    await notice.waitFor();
    assert.ok((await notice.textContent()).includes("registry.example.org:443"));
    const button = notice.getByRole("button");
    if (adminInScope) {
      await button.waitFor();
      const popup = page.waitForEvent("popup");
      await button.click();
      const opened = await popup;
      const to = new URL(opened.url());
      assert.equal(to.pathname, "/admin/extensions");
      assert.equal(to.searchParams.get("extension"), id);
      assert.equal(to.hash, "#network");
      await opened.close();
    } else {
      await notice.locator("[data-sandbox-admin-elsewhere]").waitFor();
      assert.equal(await button.count(), 0, "Outside the admin scope the notice must not link to a page this browser cannot open");
      assert.ok((await notice.textContent()).includes(language === "en" ? "Extensions › Example Sync › Network and isolation" : "扩展 › Example Sync › 网络与隔离"));
    }
    await page.evaluate(async () => {
      await document.fonts.ready;
      await Promise.all(document.getAnimations().filter((animation) => Number.isFinite(animation.effect?.getComputedTiming().iterations))
        .map((animation) => animation.finished.catch(() => {})));
    });
    const filename = `admin-${scope}-${language}-${scheme}.png`;
    await notice.scrollIntoViewIfNeeded();
    await page.screenshot({ path: join(output, filename) }); screenshots.push(filename);
    assert.deepEqual(errors, []); await context.close();
  }
  verdict = "PASS";
} catch (error) {
  console.error(error);
  if (currentPage && !currentPage.isClosed()) {
    await currentPage.screenshot({ path: join(output, "failure.png"), fullPage: true });
    await writeFile(join(output, "failure.txt"), await currentPage.locator("body").innerText());
  }
  process.exitCode = 1;
} finally {
  const errors = await cleanup();
  clearTimeout(deadline);
  if (errors.length) { console.error(errors); process.exitCode = 1; }
  if (!timedOut) console.log(`WEB_SANDBOX_ADMIN_LINK ${verdict}`, screenshots.join(" "));
}
