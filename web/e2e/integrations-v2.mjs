// Start a fresh mock_hub.py with PORT=0 and these fixture settings:
// MOCK_INTEGRATIONS_MATRIX=1 MOCK_CHANNELS=1 MOCK_EXTENSIONS=1 MOCK_EXTENSION_MANAGEMENT=1 MOCK_MANAGERS=1 MOCK_SENT=1
// MOCK_SUBSCRIPTION_INBOX=1 MOCK_SPACES=1 MOCK_TASKS=1 MOCK_HUB_UPDATE=available MOCK_LARK_ACCOUNTS=1 MOCK_WEEKLY_REVIEW=1
// Build web and run vite preview --host 127.0.0.1 with PERSONA_HUB_URL set to that mock.
// Set CHROME_BIN when using Chromium or a nonstandard Chrome installation.
// node web/e2e/integrations-v2.mjs <loopback-preview-origin> [screenshot-directory]
import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { expect } from "@playwright/test";
import { chromium } from "playwright-core";

const [address, shots] = process.argv.slice(2);
const base = new URL(address);
assert.ok(base.protocol === "http:" && ["127.0.0.1", "[::1]"].includes(base.hostname));
const health = await fetch(new URL("/api/v1/health", base), { signal: AbortSignal.timeout(5000), redirect: "error" });
assert.equal((await health.json()).version, "mock");
if (shots) await mkdir(shots, { recursive: true });
const integrationsField = '[data-configuration-field="integrations_v2"]';
const channelPath = "/api/v1/channels/wechat";
const projectionPath = "/api/v1/assistant/integrations";
const capabilityPath = "/api/v1/assistant/capabilities";
const modulesPath = "/api/v1/assistant/modules";
const mixed = [
  { owner: "m-3fa21c", projection: true, enabled: false },
  { owner: "m-9b1001", projection: false, enabled: true },
  { owner: "m-9b1002", projection: false, enabled: false },
];
// The wide Settings layout also mounts Overview cards whose optional reads this mock does not serve.
const optionalReads = new Set([
  "/api/v1/assistant/outbound-messages", "/api/v1/assistant/standing-authorizations",
  "/api/v1/execution/catalog", "/api/v1/execution/channels", "/api/v1/execution/health", "/api/v1/execution/pools",
  "/api/v1/extensions/-/market-settings", "/api/v1/extensions/-/web-shells",
  "/api/v1/machines/server/grok-settings", "/api/v1/machines/server/herdr/sessions", "/api/v1/machines/server/omp-settings",
  "/api/v1/modules/task-workspace/attention-prefs", "/api/v1/modules/task-workspace/workspace-profiles",
  "/api/v1/connectors/sent/chat-rules", "/api/v1/settings/account-language", "/api/v1/weekly-review/settings",
  "/api/v1/weekly-reviews",
]);

async function noOverflow(page) {
  assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth),
    `Horizontal document overflow at ${page.url()}`);
}

async function routingScreenshot(page, routing, path) {
  await routing.evaluate(el => el.scrollIntoView({ block: "start" }));
  await page.screenshot({ path });
}

async function legacyPages(page, viewport) {
  for (const [old, query, content, capture] of [
    ["/settings?tab=connectors", "?tab=integrations&filter=data", "[data-integrations-list]"],
    ["/settings?tab=channels", "?tab=integrations&filter=channels", "[data-integrations-list]"],
    ["/settings/extensions", "?tab=integrations", "[data-integrations-list]"],
    ["/settings/sources#inbox-todo-forward", "?tab=integrations&integration=-sources&flow=rules#inbox-todo-forward", '[data-flow-panel="rules"] [data-settings-group="inbox-todo-forward"]', "rules"],
    ["/settings?tab=connectors#lark", "?tab=integrations&integration=builtin%3Alark#lark", '[data-integration-detail="lark"] [data-settings-group="lark-display"]', "lark"],
  ]) {
    await page.goto(old);
    await page.waitForURL(`/settings${query}`);
    await page.locator(content).first().waitFor();
    await noOverflow(page);
    if (shots && capture) await page.screenshot({ path: join(shots, `${capture}-${viewport}.png`) });
  }
}

async function larkReturn(page, viewport) {
  const owner = "m-9b1001";
  const api = "/api/v1/bots/feishu/sync/oauth";
  await page.evaluate(manager => {
    sessionStorage.setItem("persona.larkSyncReturn", JSON.stringify({
      back: `/settings/connectors/feishu-bot@${manager}#lark-sync`, manager,
    }));
  }, owner);
  await page.route(`**${api}`, route => route.fulfill({ json: { bots: [], bindings: [] } }));
  const exchanged = page.waitForRequest(r => new URL(r.url()).pathname === api && r.method() === "POST");
  await page.goto("/lark-oauth?code=mock-code&state=mock-state");
  const request = await exchanged;
  assert.equal(request.headers()["x-persona-manager"], owner);
  assert.deepEqual(request.postDataJSON(), { code: "mock-code", state: "mock-state" });
  await expect(page.getByText("Account connected", { exact: true })).toBeVisible();
  await page.waitForURL("/lark-oauth");
  if (shots) await page.screenshot({ path: join(shots, `lark-return-${viewport}.png`) });
  await page.getByRole("button", { name: "Back to settings" }).click();
  await page.waitForURL(u => u.searchParams.get("tab") === "integrations"
    && u.searchParams.get("integration") === `builtin:feishu-bot@${owner}` && u.hash === "#lark-sync");
}

async function save(page, path, action) {
  const [response] = await Promise.all([
    page.waitForResponse(r => new URL(r.url()).pathname === "/api/v1/" + path && r.request().method() === "PUT"),
    action(),
  ]);
  assert.equal(response.status(), 200, path);
  return response;
}

async function scopedRouting(page, context, requests, test, shot) {
  const { owner, projection, enabled, missing } = test;
  const headers = { "X-Persona-Manager": owner };
  // The old write can echo a saved value while its effective delivery stays on the default conversation.
  const seeded = await context.request.put(channelPath, { headers, data: { thread_mode: "per_group_and_topic", thread_idle_hours: 2 } });
  assert.equal(seeded.status(), 200);
  await page.goto(`/settings?tab=integrations&manager=${owner}`);
  await page.locator('[data-integration-id="wechat"]').waitFor();
  await page.goto(`/settings/channels/wechat@${owner}`);
  await page.waitForURL(u => u.searchParams.get("tab") === "integrations" && u.searchParams.get("integration") === `channel:wechat@${owner}`);
  const detail = page.locator(`[data-integrations-cross-assistant-detail="${owner}"] [data-integration-detail="wechat"]`);
  const routing = detail.locator("[data-channel-routing]");
  const topic = routing.getByRole("radio", { name: /^Per topic only/ });
  const hours = routing.locator('[data-configuration-field="thread_idle_hours"] input');
  await expect(topic).toBeVisible();
  await expect(hours).toHaveValue("2");
  assert.equal(await page.locator("[data-integrations-split]").count(), 0);
  assert.equal(await page.locator("[data-integrations-list]").count(), 0);
  const match = (path, method = "GET") => requests.some(r => r.owner === owner && r.path === path && r.method === method);
  assert.equal(match(projectionPath), projection);
  assert.equal(match(`${projectionPath}/channel/wechat`), projection);
  assert.ok(match("/api/v1/assistant"));
  if (enabled) {
    await expect(hours).toBeEnabled();
    const receipt = await save(page, "channels/wechat", () => topic.click());
    assert.equal(receipt.request().headers()["x-persona-manager"], owner);
    assert.equal((await receipt.json()).thread_mode, "per_topic");
    await expect(detail.locator('[data-target-override="topics"]')).toBeVisible();
  } else {
    await expect(topic).toBeDisabled();
    await expect(hours).toBeDisabled();
    await expect(routing.getByText(missing ? /hasn’t confirmed conversation routing/ : /Update this assistant to configure group\/topic routing/).first()).toBeVisible();
    await expect(detail.getByRole("button", { name: /^Send to/ })).toBeEnabled();
    assert.equal(match(channelPath, "PUT"), false);
    await expect(detail.locator("[data-channel-saved-target]")).toHaveAttribute("data-channel-saved-target", "main");
    assert.equal(await detail.locator("[data-target-override]").count(), 0);
  }
  const saved = await (await context.request.get(channelPath, { headers })).json();
  assert.equal(saved.thread_mode, enabled ? "per_topic" : "per_group_and_topic");
  assert.deepEqual(saved.target_override, enabled ? { mode: "topics" } : undefined);
  await noOverflow(page);
  if (shot) await routingScreenshot(page, routing, shot);
}

async function layout(page, width) {
  await noOverflow(page);
  assert.equal(await page.locator("[data-integrations-split]").count(), width === 1440 ? 1 : 0);
  if (width !== 1440) {
    assert.equal(await page.locator("[data-integrations-list]").count(), 0);
    return;
  }
  const list = page.locator("[data-integrations-list-scroll]");
  const detail = page.locator("[data-integrations-detail-scroll]");
  const top = pane => pane.evaluate(el => el.scrollTop);
  const viewport = page.viewportSize();
  // Ensure both panes overflow even with the small mock catalog.
  await page.setViewportSize({ width, height: 440 });
  try {
    for (const [pane, other] of [[list, detail], [detail, list]]) {
      const before = await top(pane);
      const otherBefore = await top(other);
      assert.ok(await pane.evaluate(el => el.scrollHeight > el.clientHeight), "The pane must have content to scroll");
      await pane.hover();
      await page.mouse.wheel(0, before > 0 ? -180 : 180);
      const selector = pane === list ? "[data-integrations-list-scroll]" : "[data-integrations-detail-scroll]";
      await page.waitForFunction(([selector, old]) => document.querySelector(selector)?.scrollTop !== old, [selector, before]);
      assert.equal(await top(other), otherBefore, "Scrolling one pane moved the other");
    }
  } finally {
    await page.setViewportSize(viewport);
  }
}

async function unifiedModuleNavigation(page, context, requests, tag, phone) {
  await page.goto("/settings");
  const nav = page.locator(phone ? "[data-settings-v2-mobile-list] [data-settings-group] button" : "[data-settings-v2-tab]");
  await expect(nav).toHaveCount(17);
  const system = page.locator(phone ? '[data-settings-group="nav-system"]' : '[data-settings-nav-group="system"]');
  await expect(system.getByRole("button")).toHaveCount(3);
  for (const label of ["Devices", "Persona server", "Labs"]) await expect(system.getByText(label, { exact: true })).toBeVisible();
  await noOverflow(page);
  const settings = page.locator("[data-settings-v2]");
  if (shots) {
    await settings.screenshot({ path: join(shots, `settings-nav-${tag}.png`) });
    if (phone) {
      await system.scrollIntoViewIfNeeded();
      await settings.screenshot({ path: join(shots, `settings-system-${tag}.png`) });
    }
  }

  const search = page.locator("[data-settings-search-input]");
  const pick = async (label, id) => {
    if (!await search.isVisible()) await page.goto("/settings");
    await search.fill(label);
    await page.locator(".sv2-search-result").filter({ has: page.getByText(label, { exact: true }) }).first().click();
    await page.waitForURL(url => url.searchParams.get("tab") === "integrations"
      && url.searchParams.get("integration") === `builtin_module:${id}`);
    const detail = page.locator(`[data-integration-detail="${id}"]`);
    await expect(detail).toBeVisible();
    await noOverflow(page);
    return detail;
  };

  const recording = await pick("Persona in meetings", "recording");
  const attendance = recording.getByRole("combobox", { name: "Persona in meetings" });
  const nextRole = await attendance.inputValue() === "listener" ? "participant" : "listener";
  const recordingReceipt = await save(page, "assistant", () => attendance.selectOption(nextRole));
  assert.equal(recordingReceipt.request().headers()["x-persona-manager"], "assistant");
  assert.equal((await recordingReceipt.json()).meeting_attendance_default, nextRole);
  await expect(recording.locator('[data-settings-group="recordings"]')).toBeVisible();
  assert.equal(await recording.locator('[data-settings-group="voice-dictation"]').count(), 0);
  if (shots) await settings.screenshot({ path: join(shots, `settings-search-detail-${tag}.png`) });
  if (phone) {
    await page.getByRole("button", { name: "Back to Settings", exact: true }).click();
    await page.waitForURL(url => url.searchParams.get("tab") === "integrations" && !url.searchParams.has("integration"));
    await expect(page.locator("[data-integrations-list]")).toBeVisible();
  }

  const voice = await pick("Transcription engine", "voice");
  await expect(voice.locator('[data-settings-group="voice-dictation"]')).toBeVisible();
  assert.ok(requests.some(r => r.owner === "assistant" && r.path === `${capabilityPath}/extension/voice`));
  assert.ok(!requests.some(r => r.path === `${capabilityPath}/builtin_module/voice`));

  await page.goto("/settings?tab=automation");
  const workspaceLink = page.locator('[data-settings-row="task-workspace-moved"], [data-settings-row="task-workspace-enable"]');
  await workspaceLink.click();
  await page.waitForURL(url => url.searchParams.get("manager") === "assistant"
    && url.searchParams.get("integration") === "builtin_module:task-workspace@assistant");
  await expect(page.locator('[data-integration-detail="task-workspace"]')).toBeVisible();

  // The same detail and switch remain available on a Manager with the older projection.
  const old = mixed[0].owner;
  const firstOldRequest = requests.length;
  await page.goto(`/settings?tab=integrations&manager=${old}`);
  await page.locator('[data-integration-id="engines-extra"]').click();
  const oldDetail = page.locator(`[data-integrations-cross-assistant-detail="${old}"] [data-integration-detail="engines-extra"]`);
  const oldSwitch = oldDetail.locator('[data-integration-hero-control] [role="switch"]');
  await expect(oldSwitch).toHaveAttribute("aria-checked", "false");
  const oldReceipt = await save(page, "assistant/modules", () => oldSwitch.click());
  assert.equal(oldReceipt.request().headers()["x-persona-manager"], old);
  assert.deepEqual(oldReceipt.request().postDataJSON(), { module: "engines-extra", state: "enabled" });
  await expect(oldDetail.locator("[data-module-restart-banner]")).toHaveAttribute("data-restart-required", "true");
  await save(page, "assistant/modules", () => oldSwitch.click());
  assert.ok(requests.slice(firstOldRequest).some(r => r.path === modulesPath && r.method === "GET" && r.owner === old));
  assert.ok(!requests.slice(firstOldRequest).some(r => r.path.startsWith(capabilityPath) && r.owner === old));

  await page.goto("/settings");
  const weekly = await pick("Weekly review", "weekly-review");
  const weeklySwitch = weekly.locator('[data-integration-hero-control] [role="switch"]');
  const disabled = await save(page, "assistant/modules", () => weeklySwitch.click());
  assert.ok(!(await disabled.json()).loaded.includes("weekly-review"));
  await expect(weekly.locator("[data-module-off-notice]")).toBeVisible();
  await expect(weekly.getByRole("button", { name: "Review my week" })).toHaveCount(0);
  const { reviews: [kept] } = await (await context.request.get("/api/v1/weekly-reviews")).json();
  await weekly.getByRole("button").filter({ has: page.getByText(kept.title, { exact: true }) }).click();
  await page.waitForURL(url => url.pathname === `/reviews/${kept.id}` && url.searchParams.get("manager") === "assistant");
  await expect(page.locator('[data-testid="weekly-review-presenter"]')).toBeVisible();
  await page.goto(`/reviews/${encodeURIComponent(kept.id)}`);
  await expect(page.getByRole("heading", { name: kept.title })).toBeVisible();
  await expect(page.locator('[data-testid="weekly-review-presenter"]')).toBeVisible();
  await expect(page.getByRole("button", { name: "Call Me Now" })).toHaveCount(0);
  await page.getByRole("button", { name: "Weekly review settings" }).click();
  await page.waitForURL(url => url.searchParams.get("integration") === "builtin_module:weekly-review");
  await save(page, "assistant/modules", () => weeklySwitch.click());
  await expect(weeklySwitch).toHaveAttribute("aria-checked", "true");
  await expect(weekly.locator("[data-module-restart-banner]")).toHaveCount(0);
}

async function scenario(browser, width, theme) {
  const context = await browser.newContext({ baseURL: base.origin, viewport: { width, height: 800 },
    hasTouch: width === 390, colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block" });
  const errors = [], requests = [];
  try {
    await context.addInitScript(theme => {
      localStorage.setItem("persona.token", "mock");
      localStorage.setItem("persona.language", "en");
      localStorage.setItem("persona.theme", theme);
    }, theme);
    // Keep ancillary settings on their default or empty states.
    await context.route("**/*", async route => {
      const url = new URL(route.request().url());
      if (url.origin !== base.origin) return route.abort();
      if (route.request().method() === "GET") {
        if (url.pathname === "/api/v1/assistant") {
          const response = await route.fetch();
          return route.fulfill({ response, json: { ...await response.json(), inbox_todo_forward: false, tasks_kernel: true } });
        }
        if (url.pathname === "/api/v1/settings/web-fonts") return route.fulfill({ json: { sans: { preset: "default" }, mono: { preset: "default" } } });
        if (url.pathname === "/api/v1/settings/inbox-twin") return route.fulfill({ json: { enabled: false, writable: true } });
        if (url.pathname === "/api/v1/assistant/memory/dreams") return route.fulfill({ json: { current: { state: "idle" }, history: [] } });
        if (url.pathname === "/api/v1/assistant/memory/dreams/proposals") return route.fulfill({ json: { proposals: [], regression_count: 0 } });
        if (url.pathname === "/api/v1/bots/feishu/sync") return route.fulfill({ json: { available: false } });
        if (url.pathname === "/api/v1/workspace-board/settings") return route.fulfill({ json: { enabled: false } });
        if (url.pathname === "/api/v1/assistant/external-source-bindings/summary") return route.fulfill({ json: { bindings: [] } });
        if (url.pathname === "/api/v1/assistant/external-source-policies") {
          return route.fulfill({ json: { external_ref: JSON.parse(url.searchParams.get("external_ref")), policy: {} } });
        }
        if (url.pathname === "/api/v1/artifacts/config") return route.fulfill({ json: { enabled: false } });
        if (url.pathname === "/api/v1/review-shares") return route.fulfill({ json: { shares: [] } });
        if (url.pathname === "/api/v1/admin/state") {
          return route.fulfill({ json: {} });
        }
      }
      return route.continue();
    });
    const page = await context.newPage();
    page.setDefaultTimeout(12000);
    page.on("request", request => {
      const path = new URL(request.url()).pathname;
      if (path.startsWith("/api/v1/")) requests.push({
        path, method: request.method(), owner: request.headers()["x-persona-manager"], body: request.postData(),
      });
    });
    page.on("pageerror", e => errors.push(e.message));
    page.on("console", m => {
      if (m.type() === "error" && !m.text().startsWith("Failed to load resource:")) errors.push(m.text() + " " + m.location().url);
    });
    page.on("response", response => {
      const { origin, pathname } = new URL(response.url());
      if (origin !== base.origin || response.status() < 400) return;
      const method = response.request().method();
      const expected = response.status() === 404 && method === "GET" &&
        (optionalReads.has(pathname) || pathname.startsWith("/api/v1/push/web/"));
      if (!expected) errors.push(`${response.status()} ${method} ${pathname}`);
    });
    page.on("requestfailed", request => {
      const { origin, pathname } = new URL(request.url());
      const failure = request.failure()?.errorText;
      if (origin === base.origin && failure !== "net::ERR_ABORTED") errors.push(`${failure} ${pathname}`);
    });
    const profile = await context.request.get("/api/v1/assistant");
    assert.equal((await profile.json()).integrations_v2, true);
    await page.goto("/settings?tab=labs");
    await page.getByRole("switch").first().waitFor();
    assert.equal(await page.locator(integrationsField).count(), 0);
    assert.equal(await page.evaluate(() => document.documentElement.classList.contains("dark")), theme === "dark");
    if (shots) await page.screenshot({ path: join(shots, `labs-${width}-${theme}.png`) });
    const openNav = async () => {
      if (width === 390) await page.getByRole("button", { name: "Back to Settings", exact: true }).click();
    };
    await openNav();
    await (width === 390
      ? page.locator('[data-settings-v2-mobile-list]').getByText("Integrations", { exact: true })
      : page.locator('[data-settings-v2-tab="integrations"]')).click();
    const wechat = page.locator('[data-integration-id="wechat"]');
    await wechat.waitFor();
    if (shots) await page.screenshot({ path: join(shots, `integrations-${width}-${theme}.png`) });
    await wechat.click();
    const detail = page.locator('[data-integration-detail="wechat"]');
    const routing = detail.locator("[data-channel-routing]");
    const group = routing.getByRole("radio", { name: /^Per group and topic/ });
    const topic = routing.getByRole("radio", { name: /^Per topic only/ });
    await group.waitFor();
    const [mode, radio] = (await group.getAttribute("aria-checked")) === "true"
      ? ["per_topic", topic] : ["per_group_and_topic", group];
    const updatedMode = await save(page, "channels/wechat", async () => {
      await expect(radio).toBeEnabled();
      await radio.click();
    });
    assert.equal((await updatedMode.json()).thread_mode, mode);
    assert.ok(requests.some(r => r.path === capabilityPath && r.owner === "assistant"));
    assert.ok(requests.some(r => r.path === `${capabilityPath}/channel/wechat` && r.owner === "assistant"));
    await expect(detail.locator(`[data-target-override="${mode === "per_topic" ? "topics" : "groups_and_topics"}"]`)).toBeVisible();
    const hours = routing.locator('[data-configuration-field="thread_idle_hours"] input');
    await hours.waitFor();
    const idle = (await hours.inputValue()) === "48" ? 72 : 48;
    await hours.fill(String(idle));
    const updatedHours = await save(page, "channels/wechat", () => hours.press("Enter"));
    assert.equal((await updatedHours.json()).thread_idle_hours, idle);

    const url = page.url();
    const reloadRoutes = [];
    const record = f => { if (f === page.mainFrame()) reloadRoutes.push(f.url()); };
    page.on("framenavigated", record);
    await page.reload();
    await hours.waitFor();
    page.off("framenavigated", record);
    assert.deepEqual([...new Set(reloadRoutes)], [url], "Reload left the selected detail");
    assert.equal(await hours.inputValue(), String(idle));
    assert.equal(await radio.getAttribute("aria-checked"), "true");
    await layout(page, width);
    if (shots) await routingScreenshot(page, routing, join(shots, `${width}-${theme}.png`));

    await page.goto("/settings?tab=integrations");
    await page.locator('[data-integration-id="feishu-bot"]').click();
    const bot = page.locator('[data-integration-detail="feishu-bot"]');
    await bot.getByRole("button", { name: "Send test", exact: true }).waitFor();
    await page.goto("/settings/connectors/feishu-bot@m-9b1001");
    await bot.getByRole("switch", { name: "Chat with Persona", exact: true }).waitFor();
    await bot.getByText("Send to", { exact: true }).waitFor();
    assert.equal(await bot.locator("[data-channel-routing]").count(), 0);
    assert.equal(await bot.getByRole("button", { name: "Send test message", exact: true }).count(), 0);
    assert.equal(await bot.getByRole("button", { name: "Send test", exact: true }).count(), 1);
    await noOverflow(page);

    await legacyPages(page, `${width}-${theme}`);
    await page.goto("/settings?tab=automation");
    const forwarding = page.locator('[data-settings-row="inbox-todo-forward"]');
    await forwarding.scrollIntoViewIfNeeded();
    if (shots) await page.screenshot({ path: join(shots, `forwarding-${width}-${theme}.png`) });
    await forwarding.click();
    await page.waitForURL(u => u.searchParams.get("tab") === "integrations"
      && u.searchParams.get("manager") === "assistant" && u.searchParams.get("flow") === "rules" && u.hash === "#inbox-todo-forward");
    await expect(page.locator('[data-flow-panel="rules"] [data-settings-group="inbox-todo-forward"]')).toBeVisible();
    await page.goto("/assistant");
    await page.getByRole("tab", { name: "Assistant Settings", exact: true }).click();
    await forwarding.scrollIntoViewIfNeeded();
    if (shots) await page.screenshot({ path: join(shots, `assistant-profile-${width}-${theme}.png`) });
    await page.goto("/subscriptions");
    await expect(page.locator('[data-settings-group="inbox-sources"]')).toBeVisible();
    await larkReturn(page, `${width}-${theme}`);
    for (const test of mixed) {
      await scopedRouting(page, context, requests, test, shots && !test.enabled && test.projection
        ? join(shots, `read-only-${width}-${theme}.png`) : undefined);
    }
    const old = mixed.at(-1);
    await context.route("**/api/v1/assistant", async route => {
      if (route.request().headers()["x-persona-manager"] !== old.owner) return route.fallback();
      const response = await route.fetch();
      const { integrations_v2: _omitted, ...profile } = await response.json();
      await route.fulfill({ response, json: profile });
    });
    await scopedRouting(page, context, requests, { ...old, missing: true });
    await page.goto("/settings/connectors/-sent@m-3fa21c#sent");
    await expect(page.getByRole("heading", { name: "Records sent as you" })).toBeVisible();
    await expect(page.getByText("Assistant: Projection, Labs off", { exact: true })).toBeVisible();
    await page.locator("[data-sent]").first().waitFor();
    assert.ok(requests.some(r => r.path === "/api/v1/connectors/sent" && r.owner === "m-3fa21c"));
    await noOverflow(page);
    if (shots) await page.screenshot({ path: join(shots, `sent-${width}-${theme}.png`) });
    await unifiedModuleNavigation(page, context, requests, `${width}-${theme}`, width === 390);
    assert.ok(!requests.some(r => r.path === "/api/v1/assistant" && r.method === "PUT" && r.body?.includes("integrations_v2")));
    assert.deepEqual(errors, []);
    console.log(`PASS ${width}px ${theme}: routing, legacy Managers, 17 settings destinations, module search, hot toggle and retained review`);
  } catch (error) {
    console.error(`FAIL ${width}px ${theme}`, errors);
    throw error;
  } finally {
    await context.close();
  }
}

const browser = await chromium.launch(process.env.CHROME_BIN ? { executablePath: process.env.CHROME_BIN } : { channel: "chrome" });
try {
  for (const width of [390, 1080, 1440]) for (const theme of ["light", "dark"]) await scenario(browser, width, theme);
} finally {
  await browser.close();
}
