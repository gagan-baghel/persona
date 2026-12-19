// Share entry points and the Share dialog (#26515), before and after: acceptance evidence, run once per side by
// e2e/capture/before-after.sh (`node e2e/share-dialog.mjs <origin> <out directory> before|after`).
//
// The mock hub draws the app; every sharing request (/api/v1/agent-shares, /api/v1/assistant-shares, the share
// catalog and preview, /api/v1/sharing/site) is answered here with synthetic data, so a scenario can be what a fresh
// single-owner hub, a hub with two people, or a hub that already shares would say. Nothing is sent anywhere else.
// Shots: desktop 1280 × 860 and phone 390 × 844, light and some dark, English.
import { launch, open, outDir } from "./capture/browser.mjs";

const [origin, out = outDir("/tmp/share-dialog-shots"), side = "after"] = process.argv.slice(2);
if (!origin) {
  console.log("usage: node e2e/share-dialog.mjs <origin> <out directory> before|after");
  process.exit(2);
}
outDir(out);

const ASSISTANT = "/persona/b2e4d6f8-0000-4000-8000-000000000002?machine=server";
const AGENT = "/s/studio/a1f3c2d4-0000-4000-8000-000000000005";
const DESKTOP = { w: 1280, h: 860, lang: "en" };
const PHONE = { w: 390, h: 844, lang: "en" };
const ORIGIN = "https://share.example.com";
const TOKEN = "Q".repeat(40) + "w".repeat(24);
const LINK = `${ORIGIN}/share/${TOKEN}`;

const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();
// Markdown with the characters the old preview lost: underscores, tildes, a table, a heading.
const MESSAGES = [
  { message_id: "m1", role: "user", text: "Check `uptime` on the test machine and list what is in ~/persona-test-hub. Keep names like render_markdown as they are.", selectable: true },
  { message_id: "m2", role: "assistant", text: "### 1. Uptime\n\n| Check | Result |\n|---|---:|\n| uptime | 50 days |\n| disk | 6% used |\n\nThe folder ~/persona-test-hub holds `render_markdown_test.go` and **snake_case_names.md**.", selectable: true },
  { message_id: "m3", role: "user", text: "Summarize it in one line, ~50 words max.", selectable: true },
  { message_id: "m4", role: "assistant", text: "The machine has been up for **50 days**; disk use is 6%, and ~/persona-test-hub has the render_markdown fixtures.", selectable: true },
];
const WORK = [
  { kind: "tool", tool_id: "t1", name: "Bash", arguments: "{\"command\":\"uptime && ls ~/persona-test-hub\"}", results: [{ text: "up 50 days\nrender_markdown_test.go\nsnake_case_names.md" }] },
];

function catalog() {
  return {
    can_share: true, reason: null, can_include_future: true, snapshot_id: "snap-1", snapshot_version: "v1",
    expires_at: iso(now + 600_000), complete: true, total_messages: MESSAGES.length, omitted_messages: 3,
    omissions: ["tool_output"], omission_counts: { tool_output: 3 },
    first_message_at: iso(now - 3_600_000), last_message_at: iso(now - 3_000_000),
    recent_messages: MESSAGES.slice(-3), messages: MESSAGES, next_cursor: null,
  };
}
function share(status = "active") {
  return {
    share_id: "s1", revision: status === "active" ? 1 : 2, content_version: 1, selection: { mode: "all", count: 4 },
    include_future: false, show_tools: false, open_at: "start", created_at: iso(now - 86_400_000), updated_at: iso(now - 86_400_000),
    expires_at: iso(now + 2 * 86_400_000), status, publication_status: "frozen", pause_reason: null,
    ...(status === "active" ? { public_url: LINK } : {}),
  };
}

/** The sharing API as a scenario's hub answers it. */
async function route(ctx, scenario) {
  const state = { site: scenario.site, shares: scenario.shares ?? [] };
  const json = (r, status, body) => r.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
  await ctx.route(/\/api\/v1\/sharing\/site$/, (r) => {
    if (r.request().method() === "PUT") {
      const body = r.request().postDataJSON();
      state.site = { ...state.site, origin: body.origin, source: "settings", ready: true, http: false };
      return json(r, 200, state.site);
    }
    return state.site ? json(r, 200, state.site) : json(r, 404, { code: "not_found" });
  });
  await ctx.route(/\/api\/v1\/(agent|assistant)-shares(\/conversations\/[^/]+\/[^/]+\/share-(catalog|preview)|\/s1(\/messages|\/link)?)?(\?.*)?$/, (r) => {
    const req = r.request();
    const url = new URL(req.url());
    if (scenario.device === "needs_approval") return json(r, 403, { code: "owner_enrollment_required" });
    const path = url.pathname;
    if (path.endsWith("/share-catalog")) return json(r, 200, catalog());
    if (path.endsWith("/share-preview")) {
      if (!state.site?.ready) return json(r, 409, { code: "public_origin_unavailable" });
      return json(r, 200, { preview_id: "p1", expires_at: iso(now + 600_000), policy_version: 1, can_create: true, selected_count: 4, omitted_count: 3, omissions: ["tool_output"], omission_counts: { tool_output: 3 }, messages: MESSAGES.map((m) => m.role === "assistant" && m.message_id === "m4" ? { ...m, execution: WORK } : m), next_cursor: null });
    }
    if (path.endsWith("/messages")) return json(r, 200, { revision: 1, content_version: 1, messages: MESSAGES, next_cursor: null });
    if (/\/s1$/.test(path) && req.method() === "GET") return json(r, 200, { share: state.shares[0] ?? share(), can_widen: true, reason: null });
    if (/\/s1$/.test(path) && req.method() === "DELETE") { state.shares = [share("revoked")]; return json(r, 200, { share_id: "s1", revision: 2, status: "revoked" }); }
    if (/-shares$/.test(path) && req.method() === "POST") {
      if (!state.site?.ready) return json(r, 409, { code: "public_origin_unavailable" });
      state.shares = [share()];
      return json(r, 200, { share: share(), public_url: LINK });
    }
    if (/-shares$/.test(path)) return json(r, 200, { shares: state.shares });
    return json(r, 404, { code: "not_found" });
  });
  // The share catalog of an Agent session (sessions/{mid}/{sid}/share-*).
  await ctx.route(/\/api\/v1\/sessions\/[^/]+\/[^/]+\/share-(catalog|preview)(\?.*)?$/, (r) => {
    if (scenario.device === "needs_approval") return r.fulfill({ status: 403, contentType: "application/json", body: JSON.stringify({ code: "owner_enrollment_required" }) });
    if (r.request().url().includes("share-preview")) return r.fulfill({ status: 409, contentType: "application/json", body: JSON.stringify({ code: "public_origin_unavailable" }) });
    return r.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(catalog()) });
  });
}

const FRESH_SITE = { origin: "", source: "", ready: false, http: false, can_edit: true };
const READY_SITE = { origin: ORIGIN, source: "settings", ready: true, http: false, can_edit: true };
const ADMIN_SITE = { origin: "", source: "", ready: false, http: false, can_edit: false, reason: "needs_admin" };

// SHOTS_ONLY=<substring> takes only the shots whose names contain it.
async function shot(name, { path = ASSISTANT, size = DESKTOP, theme = "light", scenario = {}, act }) {
  if (process.env.SHOTS_ONLY && !name.includes(process.env.SHOTS_ONLY)) return;
  for (let attempt = 1; attempt <= 3; attempt++) {
    let browser;
    try {
      browser = await launch();
      const { page } = await open(browser, origin, path, theme, { ...size, setup: (ctx) => route(ctx, scenario) });
      await page.waitForTimeout(1800);
      if (act) await act(page);
      await page.waitForTimeout(500);
      await page.screenshot({ path: `${out}/${side}-${name}.png` });
      await browser.close();
      console.log(`${side}-${name} ok`);
      return;
    } catch (e) {
      await browser?.close().catch(() => {});
      if (attempt === 3) console.log(`${side}-${name} FAILED ${e.message.split("\n")[0]}`);
    }
  }
}

const more = (page) => page.getByRole("button", { name: "More actions" }).last().click();
const dialog = (page) => page.getByRole("dialog").first();
async function openShare(page) {
  if (side === "after") {
    await page.getByRole("button", { name: "Share", exact: true }).first().click();
  } else {
    await more(page);
    await page.getByRole("menuitem", { name: /Share…/ }).first().click();
  }
  await dialog(page).waitFor();
  await page.waitForTimeout(900);
}
async function openShareFromAgent(page) {
  await more(page);
  await page.getByRole("menuitem", { name: /^More/ }).first().hover();
  await page.waitForTimeout(300);
  await page.getByRole("menuitem", { name: /Share…/ }).first().click();
  await dialog(page).waitFor();
  await page.waitForTimeout(900);
}

// 1. Entry points: the conversation's ⋯ menu, and an Agent's.
await shot("menu-conversation-desktop", { act: async (page) => { await more(page); } });
await shot("menu-conversation-phone", { size: PHONE, act: async (page) => { await more(page); } });
await shot("menu-agent-desktop", { path: AGENT, act: async (page) => {
  await more(page);
  await page.getByRole("menuitem", { name: /^More/ }).first().hover();
} });
if (side === "after") {
  await shot("menu-conversation-developer-desktop", { act: async (page) => {
    await more(page);
    await page.getByRole("menuitem", { name: /^Developer/ }).first().hover();
  } });
}

// 2. A fresh single-owner hub: the old dialog stops at enrollment; the new one has only the sharing address to set.
const fresh = side === "before" ? { device: "needs_approval", site: FRESH_SITE } : { site: FRESH_SITE };
await shot("fresh-hub-desktop", { scenario: fresh, act: openShare });
await shot("fresh-hub-phone", { size: PHONE, scenario: fresh, act: openShare });
if (side === "before") {
  // After an administrator enrolled the device: the form fills in, then Preview finds the missing sharing site.
  await shot("form-desktop", { scenario: { site: FRESH_SITE }, act: async (page) => {
    await openShare(page);
    await dialog(page).getByRole("button", { name: "New link" }).click();
    await page.waitForTimeout(900);
  } });
  await shot("form-preview-error-desktop", { scenario: { site: FRESH_SITE }, act: async (page) => {
    await openShare(page);
    await dialog(page).getByRole("button", { name: "New link" }).click();
    await page.waitForTimeout(900);
    await dialog(page).getByRole("button", { name: "Preview" }).click();
    await page.waitForTimeout(900);
  } });
} else {
  await shot("fresh-hub-site-typed-desktop", { scenario: { site: FRESH_SITE }, act: async (page) => {
    await openShare(page);
    await dialog(page).getByRole("textbox").first().fill("share.example.com");
  } });
  await shot("multi-owner-desktop", { scenario: { device: "needs_approval", site: ADMIN_SITE }, act: openShare });
  await shot("form-desktop", { scenario: { site: READY_SITE }, act: openShare });
  await shot("form-agent-desktop", { path: AGENT, scenario: { site: READY_SITE }, act: openShareFromAgent });
  await shot("form-choose-desktop", { scenario: { site: READY_SITE }, act: async (page) => {
    await openShare(page);
    await dialog(page).getByRole("radio", { name: "Choose", exact: true }).click();
  } });
  await shot("form-settings-desktop", { scenario: { site: READY_SITE }, act: async (page) => {
    await openShare(page);
    await dialog(page).getByRole("button", { name: /Link settings/ }).click();
    await page.waitForTimeout(400);
    await dialog(page).locator("[data-sharing-open-at]").scrollIntoViewIfNeeded();
  } });
}
await shot("form-dark-desktop", { theme: "dark", scenario: { site: READY_SITE }, act: async (page) => {
  await openShare(page);
  if (side === "before") { await dialog(page).getByRole("button", { name: "New link" }).click(); await page.waitForTimeout(900); }
} });
await shot("form-phone", { size: PHONE, scenario: { site: READY_SITE }, act: async (page) => {
  await openShare(page);
  if (side === "before") { await dialog(page).getByRole("button", { name: "New link" }).click(); await page.waitForTimeout(900); }
} });

// 3. A conversation that already has a link: where Stop sharing (Revoke) is.
const shared = { site: READY_SITE, shares: [share()] };
await shot("links-desktop", { scenario: shared, act: openShare });
await shot("links-phone", { size: PHONE, scenario: shared, act: openShare });
await shot("links-dark-phone", { size: PHONE, theme: "dark", scenario: shared, act: openShare });
await shot("edit-desktop", { scenario: shared, act: async (page) => {
  await openShare(page);
  await dialog(page).getByRole("button", { name: "Edit" }).first().click();
  await page.waitForTimeout(900);
  if (side === "before") await page.locator("[data-dialog-body]").first().evaluate((el) => { el.scrollTop = el.scrollHeight; });
} });
if (side === "after") {
  await shot("stop-confirm-desktop", { scenario: shared, act: async (page) => {
    await openShare(page);
    await dialog(page).getByRole("button", { name: "Stop sharing" }).first().click();
  } });
  await shot("stopped-desktop", { scenario: shared, act: async (page) => {
    await openShare(page);
    await dialog(page).getByRole("button", { name: "Stop sharing" }).first().click();
    await page.getByRole("dialog").last().getByRole("button", { name: "Stop sharing" }).click();
  } });
  await shot("settings-sharing-desktop", { path: "/settings?tab=hub", scenario: { site: READY_SITE }, act: async (page) => {
    await page.locator("[data-settings-group=hub-sharing-site]").first().scrollIntoViewIfNeeded();
  } });
  await shot("settings-sharing-phone", { path: "/settings?tab=hub", size: PHONE, scenario: { site: READY_SITE }, act: async (page) => {
    await page.locator("[data-settings-group=hub-sharing-site]").first().scrollIntoViewIfNeeded();
  } });
}
