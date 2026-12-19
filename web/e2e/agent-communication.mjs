// Full Persona Web, loopback only. Synthetic grants and API responses; no real messages or hub access.
// BASE_URL=http://127.0.0.1:51864 SHOTS_DIR=/tmp/persona-grants-web-shots node web/e2e/agent-communication.mjs
import assert from "node:assert/strict";
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { chromium } from "playwright-core";
const base = new URL(process.env.BASE_URL || "http://127.0.0.1:51864");
assert(base.protocol === "http:" && ["127.0.0.1", "localhost", "[::1]"].includes(base.hostname) && !base.username && !base.password);
const output = resolve(process.env.SHOTS_DIR || "/tmp/persona-grants-web-shots");
await mkdir(output, { recursive: true });
const words = JSON.parse(await readFile(new URL("../src/i18n/locales/zh-Hans/settings-outbound.json", import.meta.url)));
const standing = JSON.parse(await readFile(new URL("../src/i18n/locales/zh-Hans/settings-standing.json", import.meta.url)));
const chat = JSON.parse(await readFile(new URL("../src/i18n/locales/zh-Hans/chat-chatview.json", import.meta.url)));
const browser = await chromium.launch({ executablePath: process.env.PERSONA_E2E_CHROMIUM || "/usr/bin/chromium", args: ["--no-sandbox", "--disable-dev-shm-usage"] });
const deadline = setTimeout(() => { console.error("TIMEOUT scoped communication browser check"); process.exit(124); }, 240000);
const results = [];
try {
 for (const theme of ["light", "dark"]) for (const width of [1280, 390]) {
  const context = await browser.newContext({ viewport: { width, height: 1000 }, colorScheme: theme, reducedMotion: "reduce", hasTouch: width === 390, serviceWorkers: "block" });
  await context.addInitScript(({ theme }) => {
   localStorage.setItem("persona.token", "synthetic-token"); localStorage.setItem("persona.language", "zh-Hans"); localStorage.setItem("persona.theme", theme);
  }, { theme });
  const now = Date.now(), at = new Date(now - 300000).toISOString();
  const agent = { machine_id: "example-machine", session_id: "example-session", manager: "assistant", title: "Example task Agent", agent: "codex", cwd: "/example/project", status: "idle", state: "idle", created_at: at, updated_at: at };
  const todo = { id: "example-task", manager: "assistant", title: "Example task", notes: "Coordinate example task updates.", origin: "example-main", created_at: at, updated_at: at, agents: [{ machine_id: agent.machine_id, session_id: agent.session_id }], spaces: [], done_at: null };
  const grant = { id: "sa_example", machine_id: "", directory: "", actions: ["send"], conditions: [], reversible: true, source: "settings", quote: "Allow this Agent to discuss example task updates with the listed recipients for one hour.", granted_at: at,
   messages: { channel: "larkcli", target: "agent_communication", scenario: "assistant_message", identity: "user", delegation: { machine_id: agent.machine_id, session_id: agent.session_id, todo_id: todo.id, recipients: ["ou_example_person", "oc_example_chat"], topic: "Example task updates", expires_at: new Date(now + 3600000).toISOString(), allow_groups: false, allow_everyone: false } } };
  let enabled = false, pending, status, grants = [], surface = "settings";
  const writes = [], errors = [], consoleErrors = [], paths = [];
  await context.route("**/*", route => new URL(route.request().url()).origin === base.origin ? route.continue() : route.abort());
  await context.route("**/api/v1/**", async route => {
   const req = route.request(), path = new URL(req.url()).pathname.replace(/^\/api\/v1/, ""); paths.push(path);
   if (path === "/assistant/outbound-messages") {
    assert.equal(req.headers()["x-persona-manager"], "assistant");
    if (req.method() === "POST") { pending = req.postDataJSON(); writes.push({ method: "POST", path, body: pending }); status = "pending"; return route.fulfill({ status: 202, json: { approval_id: "ix_example", status } }); }
    if (new URL(req.url()).searchParams.has("approval")) return route.fulfill({ json: { status } });
    return route.fulfill({ json: { identity: "bot", agent_communication: enabled, approval_id: status === "pending" ? "ix_example" : undefined } });
   }
   if (path.startsWith("/assistant/standing-authorizations")) {
    assert.equal(req.headers()["x-persona-manager"], "assistant");
    if (req.method() === "DELETE") { writes.push({ method: "DELETE", path }); grants = grants.filter(g => !path.endsWith(g.id)); return route.fulfill({ json: { ok: true, revision: 2 } }); }
    return route.fulfill({ json: { revision: 1, authorizations: grants } });
   }
   if (req.method() === "POST" && path.endsWith("/seen")) return route.fulfill({ json: { ok: true } });
   assert(["GET", "HEAD"].includes(req.method()), `unexpected write ${req.method()} ${path}`);
   let body = {};
   if (path === "/machines") body = { machines: surface === "settings" ? [] : [{ id: agent.machine_id, name: "Example computer", online: true, os: "linux" }] };
   else if (path === "/sessions") body = { sessions: surface === "settings" ? [] : [agent], total: 1, has_more: false };
   else if (path === `/sessions/${agent.machine_id}/${agent.session_id}`) body = { session: agent };
   else if (path.endsWith("/info")) body = { session_id: agent.session_id, cwd: agent.cwd };
   else if (path.endsWith("/items") || path.endsWith("/feed")) body = { items: [], has_more: false };
   else if (path === "/assistant") body = { manager: "assistant", machine_id: "example-machine", main: "example-main", conversations: [], tasks: [], memory: [] };
   else if (path === "/todos") body = { todos: surface === "settings" ? [] : [todo] };
   else if (path === `/todos/${todo.id}`) body = { todo };
   else if (path === "/interactions") body = { interactions: [] };
   else if (path === "/managers") body = { managers: [{ id: "assistant", name: "Persona", builtin: true, online: true }], default: "assistant" };
   else if (path === "/mutes") body = { spaces: [], sessions: [], allowed: [] };
   else if (path === "/pins") body = { spaces: [], sessions: [], sections: [] };
   else if (path === "/extensions/ui") body = { slots: [] };
   else if (["/extensions", "/workspaces", "/agents/sessions", "/personas", "/assistant/personas"].includes(path)) body = { extensions: [], workspaces: [], sessions: [], personas: [] };
   return route.fulfill({ json: body });
  });
  await context.routeWebSocket("**/api/v1/ws**", ws => {
   ws.send(JSON.stringify({ type: "hello", server_version: "synthetic", hub_name: "Example hub", features: ["managers", "modules", "module.task-workspace"] }));
   ws.onMessage(raw => { if (JSON.parse(String(raw)).type === "app_ping") ws.send(JSON.stringify({ type: "pong" })); });
  });
  const page = await context.newPage(); page.setDefaultTimeout(15000); page.on("pageerror", e => errors.push(e.message)); page.on("console", e => { if (e.type() === "error") consoleErrors.push(e.text()); });
  const prefix = `${theme}-${width}`;
  const shot = async label => { await page.evaluate(() => document.fonts.ready); await page.screenshot({ path: join(output, `${prefix}-${label}.png`) }); };
  try {
   await page.goto(new URL("/settings?tab=persona#chapter-outbound-auth", base).href);
   const toggle = page.getByRole("switch", { name: words.agent_communication, exact: true });
   await toggle.waitFor(); await toggle.scrollIntoViewIfNeeded();
   assert.equal(await toggle.getAttribute("aria-checked"), "false"); await shot("default-off");
   const feedbackStarted = Date.now(); await toggle.click(); const feedbackMs = Date.now() - feedbackStarted;
   assert.equal(await toggle.isDisabled(), true);
   assert.deepEqual(pending, { agent_communication: true }); assert.equal(await toggle.getAttribute("aria-checked"), "false");
   await shot("pending-owner-approval");
   enabled = pending.agent_communication; status = "approved"; grants = [grant]; const approvedAt = Date.now();
   await page.waitForFunction(label => document.querySelector(`button[role=switch][aria-label="${label}"]`)?.getAttribute("aria-checked") === "true", words.agent_communication);
   const readbackMs = Date.now() - approvedAt;
   const registry = page.locator('[data-settings-group="standing-authorizations"]');
   await registry.locator("article").waitFor(); await registry.scrollIntoViewIfNeeded(); await shot("settings-scope");
   const unrelated = { ...grant, id: "sa_unrelated", messages: { ...grant.messages, delegation: { ...grant.messages.delegation, machine_id: "other-machine", session_id: "other-session", todo_id: "other-task", topic: "Unrelated task" } } };
   grants = [grant, unrelated]; surface = "task";
   await page.goto(new URL(`/todos?id=${todo.id}&manager=assistant`, base).href);
   const summary = page.locator("summary").filter({ hasText: words.agent_communication }); await summary.waitFor(); await summary.click();
   const taskScopes = page.locator('[data-settings-group="standing-authorizations"]');
   await taskScopes.locator("article").waitFor(); assert.equal(await taskScopes.locator("article").count(), 1); assert(!(await taskScopes.innerText()).includes("Unrelated task"));
   await taskScopes.scrollIntoViewIfNeeded(); await shot("task-scope");
   surface = "agent"; await page.goto(new URL(`/s/${agent.machine_id}/${agent.session_id}`, base).href);
   await page.getByRole("button", { name: chat.more_actions, exact: true }).click();
   const info = page.getByRole("menuitem", { name: chat.session_info, exact: true });
   if (!(await info.isVisible())) await page.getByRole("menuitem", { name: "更多", exact: true }).click(); // i18n-ignore: fixture runs in zh-Hans
   await info.click();
   const dialog = page.getByRole("dialog").filter({ has: page.locator("summary").filter({ hasText: words.agent_communication }) });
   await dialog.locator("summary").filter({ hasText: words.agent_communication }).click();
   await dialog.locator("article").waitFor(); assert.equal(await dialog.locator("article").count(), 1);
   const text = await dialog.innerText(); for (const value of [agent.session_id, "ou_example_person", grant.messages.delegation.topic, standing.delegation_expires]) assert(text.includes(value));
   assert(!text.includes("Unrelated task")); await dialog.locator("article").scrollIntoViewIfNeeded(); await shot("agent-scope");
   await dialog.getByRole("button", { name: standing.revoke, exact: true }).click();
   const confirm = page.getByRole("dialog").filter({ has: page.getByRole("button", { name: standing.confirm_revoke, exact: true }) });
   await confirm.waitFor(); await shot("revoke-confirmation");
   await confirm.getByRole("button", { name: standing.confirm_revoke, exact: true }).click();
   await dialog.locator("article").waitFor({ state: "detached" }); await shot("revoked");
   assert(writes.some(w => w.method === "DELETE" && w.path.endsWith("/sa_example")));
   assert.deepEqual(errors, []); assert.deepEqual(consoleErrors, []); assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "no horizontal page overflow");
   results.push({ theme, width, fullApp: true, defaultOff: true, pendingBeforeApproval: true, taskFiltered: true, agentFiltered: true, revoked: true, externalTraffic: false, feedbackMs, readbackMs, writes, errors, consoleErrors });
  } catch (e) { await shot("failure"); await writeFile(join(output, `${prefix}-failure.json`), JSON.stringify({ error: String(e), errors, consoleErrors, paths, url: page.url(), text: await page.locator("body").innerText() }, null, 2)); throw e; }
  finally { await context.close(); }
  await writeFile(join(output, "results.json"), JSON.stringify(results, null, 2));
 }
 console.log(`PASS agent communication: ${results.length} full-app theme/viewport flows; synthetic APIs only`);
} finally { clearTimeout(deadline); await browser.close(); }
