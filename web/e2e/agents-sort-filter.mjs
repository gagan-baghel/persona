// Agents list filtering and terminal-only closing copy (#18027) in the real production web/dist.
// An owned loopback HTTP + WebSocket fixture serves synthetic data; browser-native fetch and WebSocket are never replaced.
//
//   npm run build
//   node web/e2e/agents-sort-filter.mjs <artifact directory> [--channel chrome]
//
// Light/dark at 1440 × 900 and 390 × 844. Prints one line per check and writes results.json; no live hub is touched.
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { extname, join, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";
import { WebSocketServer } from "ws";

const args = process.argv.slice(2);
const flag = (name, fallback) => { const i = args.indexOf(name); return i >= 0 ? args[i + 1] : fallback; };
const out = args[0];
const channel = flag("--channel", "");
const only = flag("--only", "");
if (!out || out.startsWith("--")) { console.error("usage: node web/e2e/agents-sort-filter.mjs <artifact directory> [--channel chrome]"); process.exit(2); }
mkdirSync(out, { recursive: true });
const watchdog = setTimeout(() => { console.log("VERDICT TIMEOUT agents filter copy"); process.exit(2); }, 240_000);
const results = [];
const screenshots = [];
const check = (ok, what, detail = "") => {
  results.push({ what, ok: Boolean(ok), detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${what}${detail ? `: ${detail}` : ""}`);
};

const machines = [
  { id: "macbook", name: "MacBook", online: true },
  { id: "studio", name: "Mac Studio", online: true },
];
const rows = [
  { machine_id: "macbook", session_id: "build", title: "Build web filters", cwd: "/example/web", status: "working", state: "working", agent: "claude", model: "claude-sonnet", updated_at: "2026-01-01T12:00:00Z" },
  { machine_id: "macbook", session_id: "review", title: "Review the release", cwd: "/example/review", status: "needs_you", state: "needs_you", agent: "codex", model: "gpt", updated_at: "2026-01-01T11:00:00Z" },
  { machine_id: "studio", session_id: "notes", title: "Write release notes", cwd: "/example/notes", status: "idle", state: "idle", agent: "claude", model: "claude-sonnet", updated_at: "2026-01-01T10:00:00Z" },
];
const display = { show_botmux: true, configured: true, use_herdr_tab_name: false, sort_by_activity: false, show_filter: false, botmux_owner_union_id: "" };
const apiReads = [];
const apiWrites = [];
const count = (selected, key) => selected.reduce((counts, row) => ({ ...counts, [key(row)]: (counts[key(row)] ?? 0) + 1 }), {});
function sessionsAnswer(url) {
  const selected = rows.filter((row) => (!url.searchParams.has("machine_id") || row.machine_id === url.searchParams.get("machine_id")) && (!url.searchParams.has("state") || row.state === url.searchParams.get("state")));
  if (url.searchParams.has("counts")) return { total: selected.length, state: count(selected, (r) => r.state), machine: count(selected, (r) => r.machine_id), group: {}, project: count(selected, (r) => r.cwd), todo: {}, pane_source: {}, background_waiting: 0, revision: "fixture-1" };
  return { sessions: url.searchParams.has("since") ? [] : selected, remove: [], added: [], has_more: false, revision: "fixture-1", total: selected.length };
}
const fixtures = {
  "/health": { ok: true, version: "fixture", protocol: 1 },
  "/managers": { default: "assistant", managers: [{ id: "assistant", name: "Persona", online: true, builtin: true, default: true }] },
  "/machines": { machines },
  "/agents/display-settings": display,
  "/agents/sessions": { sessions: rows, has_more: false },
  "/agents": { agents: rows },
  "/assistant": { manager: "assistant", name: "Persona", configured: true, notes: "", conversations: [], agent_tasks: false, close_ended_terminals: false, archive_closed_days: 3 },
  "/assistant/tasks": { tasks: [] },
  "/assistant/memory": { files: [] },
  "/assistant/tracks": { tracks: [] },
  "/assistant/outbound-messages": { messages: [] },
  "/assistant/standing-authorizations": { grants: [] },
  "/assistant/directions/tree": { directions: [] },
  "/assistant/personas": { personas: [] },
  "/todos": { todos: [] },
  "/interactions": { interactions: [] },
  "/mutes": { spaces: [], sessions: [], allowed: [] },
  "/pins": { spaces: [], sessions: [], sections: [] },
  "/workspaces": { workspaces: [] },
  "/extensions": { extensions: [] },
  "/personas": { personas: [] },
  "/inbox": { items: [], total: 0 },
  "/usage/windows": { accounts: [] },
  "/looks": { looks: [] },
  "/settings/web-fonts": { sans: { preset: "default" }, mono: { preset: "default" } },
  "/workspace-board/settings": { enabled: false, can_write: true },
};
function apiFixture(path, url) {
  if (path === "/sessions" || path === "/agents/sessions") return sessionsAnswer(url);
  if (/\/claude-dirs$/.test(path)) return { dirs: [], blocked: [], home: "/example", live: true };
  if (/\/agent-dirs\/hidden$/.test(path)) return { rules: [], home: "/example" };
  if (/\/herdr\/sessions$/.test(path)) return { sessions: [], blocked: [], live: true };
  if (/\/claude-live-replies$/.test(path)) return { on: true };
  if (/\/(claude|codex|agy|omp|grok)-settings$/.test(path)) return { settings: [] };
  if (/\/launchers$/.test(path)) return { launchers: [] };
  if (path === "/skills") return { skills: [] };
  return fixtures[path] ?? {};
}
const root = fileURLToPath(new URL("../dist", import.meta.url));
const mime = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".json": "application/json", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".png": "image/png", ".ico": "image/x-icon", ".wasm": "application/wasm" };
const server = createServer((request, response) => {
  try {
    const url = new URL(request.url, "http://127.0.0.1");
    if (url.pathname.startsWith("/api/v1/")) {
      const path = url.pathname.slice("/api/v1".length);
      if (["GET", "HEAD"].includes(request.method)) apiReads.push(path);
      else apiWrites.push({ path, method: request.method });
      response.setHeader("Content-Type", "application/json");
      response.setHeader("Cache-Control", "no-store");
      return response.end(JSON.stringify(apiFixture(path, url)));
    }
    const file = resolve(root, `.${decodeURIComponent(url.pathname)}`);
    if (file !== root && !file.startsWith(root + sep)) { response.writeHead(403); return response.end(); }
    const asset = extname(file) ? file : join(root, "index.html");
    const data = readFileSync(asset);
    response.writeHead(200, { "Content-Type": mime[extname(asset)] ?? "application/octet-stream" });
    response.end(data);
  } catch {
    response.writeHead(404);
    response.end();
  }
});
const wss = new WebSocketServer({ noServer: true });
let socketConnections = 0;
server.on("upgrade", (request, socket, head) => {
  if (new URL(request.url, "http://127.0.0.1").pathname !== "/api/v1/ws") return socket.destroy();
  wss.handleUpgrade(request, socket, head, (client) => wss.emit("connection", client));
});
wss.on("connection", (socket) => {
  socketConnections++;
  socket.on("message", (raw) => {
    const message = JSON.parse(String(raw));
    if (message.type === "client_hello") socket.send(JSON.stringify({ type: "hello", protocol: 1, server_version: "fixture", hub_name: "Example hub", features: ["sessions_list", "sessions_lookup", "sessions_agents_only", "sessions_quick_filters", "agent_view"], event_stream: "fixture", event_seq: 1, resumed: false }));
    if (message.type === "app_ping" || message.type === "ping") socket.send(JSON.stringify({ type: "pong", id: message.id }));
  });
});
await new Promise((done) => server.listen(0, "127.0.0.1", done));
const base = `http://127.0.0.1:${server.address().port}`;
const browser = await chromium.launch({ ...(channel ? { channel } : {}), ...(process.env.CHROMIUM_PATH ? { executablePath: process.env.CHROMIUM_PATH } : {}), headless: true });
try {
  for (const theme of ["light", "dark"]) for (const width of [1440, 390]) {
    const tag = `${theme}-${width}`;
    if (only && tag !== only) continue;
    const ctx = await browser.newContext({ viewport: { width, height: width > 500 ? 900 : 844 }, deviceScaleFactor: 1, locale: "en-US", colorScheme: theme, reducedMotion: "reduce", hasTouch: width < 500, isMobile: width < 500, serviceWorkers: "block" });
    await ctx.addInitScript((theme) => {
      localStorage.setItem("persona.token", "fixture-token");
      localStorage.setItem("persona.language", "en");
      localStorage.setItem("persona.theme", theme);
      localStorage.setItem("persona.agentGrouping", "machine");
    }, theme);
    const page = await ctx.newPage();
    const errors = [];
    const requests = [];
    const sockets = [];
    page.on("pageerror", (e) => errors.push(`pageerror: ${e}`));
    page.on("console", (m) => { if (m.type() === "error") errors.push(`console.error: ${m.text()}`); });
    page.on("request", (r) => { if (r.url().includes("/sessions")) requests.push(r.url()); });
    page.on("websocket", (ws) => sockets.push(ws.url()));
    const shot = async (name) => {
      const file = `${name}-${tag}.png`;
      await page.screenshot({ path: join(out, file), animations: "disabled" });
      screenshots.push(file);
    };
    try {
      // The setting stays off by default and says exactly which tabs can close; the test does not toggle it.
      await page.goto(`${base}/settings?tab=persona`);
      const closing = page.getByRole("switch", { name: "Close an Agent's terminal when it ends", exact: true });
      await closing.waitFor({ timeout: 15_000 });
      check(await closing.getAttribute("aria-checked") === "false", `${tag}: close_ended_terminals is off by default`);
      const closeHint = page.getByText("When an Agent Persona started is done, cancelled or quits, only its terminal-backed tab closes. Other tabs, busy Agents and terminals you opened yourself stay open; the conversation is kept and can be resumed", { exact: true });
      await closeHint.waitFor();
      check(true, `${tag}: terminal-only closing copy excludes other tabs`);
      await closeHint.scrollIntoViewIfNeeded();
      await shot("settings-terminal-tabs-off");

      await page.goto(`${base}/settings?tab=agents#agents-sort-by-activity`);
      const sortRow = page.locator('[data-settings-row="agents-sort-by-activity"]');
      await sortRow.waitFor({ timeout: 15_000 });
      check(await sortRow.locator('[role="switch"]').getAttribute("aria-checked") === "false", `${tag}: activity sort stays off by default`);
      check(await page.locator('[data-settings-row="agents-show-filter"]').count() === 0, `${tag}: no obsolete Show Filter setting`);
      check(display.show_filter === false, `${tag}: the fixture's legacy flag is off`);

      await page.goto(`${base}/`);
      if (width < 500) await page.getByRole("button", { name: "Sidebar", exact: true }).click();
      await page.locator("aside").first().waitFor();
      await page.locator("[data-paged-sessions='runtime']").first().waitFor({ timeout: 20_000 });
      // the Filter is a row of the Agents title row's ⋯ (2026-12-02), which opens the Filter's menu at the ⋯
      const button = page.locator('aside [data-testid="agents-list-menu"]').first();
      await button.waitFor();
      const openFilter = async () => {
        await button.click();
        await page.locator('[role="menu"] [role="menuitem"]', { hasText: /^Filter/ }).first().click();
        await page.locator('[role="menu"] [role^="menuitem"]', { hasText: "Search in" }).first().waitFor({ timeout: 5_000 });
      };
      check(await page.locator('aside [data-testid="agent-filter-button"]').count() === 0, `${tag}: no Filter button of its own beside the ⋯`);
      check(await page.locator('aside [data-testid="agent-filter-chips"]').count() === 0, `${tag}: no chips or plan bar before filtering`);
      const classes = await button.getAttribute("class");
      check(classes.includes("size-7") && classes.includes("text-ink-3") && (await button.innerText()).trim() === "", `${tag}: the ⋯ keeps its size, unlit and uncounted before filtering`);
      const native = await page.evaluate(() => ({ fetch: String(window.fetch), websocket: String(window.WebSocket) }));
      check(native.fetch.includes("[native code]") && native.websocket.includes("[native code]"), `${tag}: browser fetch and WebSocket are native`);
      check(sockets.length > 0 && socketConnections > 0, `${tag}: the app opened a real loopback WebSocket`, sockets.join(" | "));
      await shot("sidebar-compact-default");

      // by keyboard: Enter opens the ⋯, whose first row is Filter; Enter on it opens the Filter's menu
      await button.focus();
      await page.keyboard.press("Enter");
      await page.locator('[role="menu"] [role="menuitem"]', { hasText: /^Filter/ }).first().waitFor({ timeout: 5_000 });
      check(((await page.locator('[role="menu"] [role="menuitem"]').first().innerText()) ?? "").trim() === "Filter", `${tag}: Filter is the ⋯'s first row`);
      await page.keyboard.press("Home");
      await page.keyboard.press("Enter");
      let menu = page.locator('[role="menu"]').first();
      await menu.locator('[role^="menuitem"]', { hasText: "Search in" }).first().waitFor({ timeout: 5_000 });
      const items = (await menu.locator('[role^="menuitem"]').evaluateAll((els) => els.map((el) => el.textContent ?? ""))).map((s) => s.replace(/\s+/g, " ").trim());
      const wanted = ["Search in", "Pinned", "Agent tool", "Project", "Model", "Machine", "Chat list"];
      check(wanted.every((w) => items.some((i) => i.includes(w))), `${tag}: root Filter menu offers the core controls`, items.join(" / "));
      check(!items.some((i) => /Harness|Search as Code|Show filter/i.test(i)), `${tag}: root controls have no Harness, Search as Code or Show filter`);
      await shot("filter-root-menu");

      // Search as Code remains keyboard accessible one level down: Home/Enter open Search in, End/Enter enable it.
      await page.keyboard.press("Home");
      await page.keyboard.press("Enter");
      const codeRow = page.locator('[role="menu"] [role^="menuitem"]', { hasText: "Search as Code" }).first();
      await codeRow.waitFor();
      await shot("filter-search-in-submenu");
      await page.keyboard.press("End");
      await page.keyboard.press("Enter");
      await page.locator('aside [data-testid="search-as-code-plan"]').waitFor({ timeout: 10_000 });
      check(true, `${tag}: Search as Code opens by keyboard from its secondary menu`);
      await page.locator('aside [data-testid="search-as-code-off"]').click();
      await page.locator('aside [data-testid="search-as-code-plan"]').waitFor({ state: "detached" });
      await page.locator("[data-paged-sessions='runtime']").first().waitFor({ timeout: 20_000 });

      // A computer choice must immediately change the real HTTP read while its legacy display flag remains false.
      await openFilter();
      menu = page.locator('[role="menu"]').first();
      await menu.locator('[role^="menuitem"]', { hasText: "Machine" }).first().click();
      const option = page.locator('[role="menu"] [role^="menuitem"]').nth(2);
      const optionName = ((await option.innerText()) ?? "").split("\n")[0].trim();
      await option.click();
      if (width < 500) await page.mouse.click(150, 700);
      else await page.keyboard.press("Escape");
      await page.locator('aside [data-testid="agent-filter-chips"]').waitFor();
      check(requests.some((u) => u.includes("machine_id=")), `${tag}: the computer choice immediately reaches the hub`, requests.filter((u) => u.includes("machine_id=")).at(-1) ?? "");
      check((await page.locator('aside [data-testid="agent-filter-chips"]').textContent()).includes(optionName), `${tag}: the active filter chip is visible (${optionName})`);
      check(await page.locator("[data-paged-sessions='runtime']").count() > 0, `${tag}: a hub-supported filter keeps the paged list`);
      check((await button.innerText()).trim() === "1" && (await button.getAttribute("class")).includes("text-accent"), `${tag}: the ⋯ is lit with the filters' count`);
      check(display.show_filter === false && !apiWrites.some((w) => w.path === "/agents/display-settings"), `${tag}: filtering never turns on or writes show_filter`);
      await shot("sidebar-filter-active");

      // A filter the paged hub cannot express still falls back to the complete list; Reset restores the paged list.
      await openFilter();
      menu = page.locator('[role="menu"]').first();
      await menu.locator('[role^="menuitem"]', { hasText: "Pinned" }).first().click();
      await page.locator("[data-paged-sessions='runtime']").waitFor({ state: "detached" });
      check(await page.locator('aside [data-chip="pinned"]').count() === 1, `${tag}: Pinned keeps the complete-list fallback`);
      await shot("sidebar-complete-fallback");

      // Reset restores the same compact, unfiltered default without changing the grouping choice.
      await page.locator('aside [data-testid="scoped-filter-reset"]').first().click();
      await page.locator('aside [data-testid="agent-filter-chips"]').waitFor({ state: "detached" });
      await page.locator("[data-paged-sessions='runtime']").first().waitFor({ timeout: 20_000 });
      check(await button.count() === 1 && (await button.innerText()).trim() === "", `${tag}: Reset keeps the ⋯, uncounted again`);
      const grouping = await page.evaluate(() => localStorage.getItem("persona.agentGrouping"));
      check(grouping === "machine", `${tag}: filtering leaves the chosen grouping unchanged`, String(grouping));
      check(errors.length === 0, `${tag}: zero console.error and pageerror`, errors.join(" | "));
    } catch (error) {
      await shot("failure").catch(() => {});
      writeFileSync(join(out, `failure-${tag}.txt`), await page.locator("body").innerText().catch(() => ""));
      check(false, `${tag}: scenario completed`, String(error?.stack ?? error));
    } finally {
      await ctx.close();
    }
  }
} finally {
  await browser.close();
  for (const client of wss.clients) client.terminate();
  await new Promise((done) => wss.close(done));
  await new Promise((done) => server.close(done));
  clearTimeout(watchdog);
}
const failed = results.filter((r) => !r.ok);
writeFileSync(join(out, "results.json"), JSON.stringify({ base, apiReads, apiWrites, results, screenshots }, null, 2) + "\n");
console.log(failed.length ? `VERDICT FAIL ${failed.length} check(s): ${failed.map((r) => r.what).join("; ")}` : `VERDICT PASS agents filter copy (${results.length} checks, ${screenshots.length} screenshots)`);
process.exit(failed.length ? 1 : 0);
