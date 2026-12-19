// End-to-end check of the leader conversations in the sidebar (#3623, #4331, #4873, #6214, docs/web/web.md "Persona chats"): with
// the hub's `assistant.leaders` set, a fresh browser shows the leaders under Pinned in the hub's order
// under each one's name from GET /api/v1/assistant/leaders with what waits on you (待处理 N; what runs under it is the row's
// arc, never 在做 N, #6626), then 最近, the newest
// 5 other chats (a fresh browser's default, #5146 / #6228) whoever opened them except the scheduled tasks' own chats, the hub's
// own with their origin's mark (#5195); every other chat is under 全部对话; the 最近 heading folds its rows away (#7440) and
// keeps that (#6228); New chat is the compose icon on the section's title; a lead's menu has 取消常驻, which asks a second time
// (确认取消常驻, saying the chat returns to 最近 and its open tasks go back to the main chat), then ends it on the hub and takes it
// out of 常驻; 全部对话's menu has 设为常驻, which asks once (确认设为常驻) and brings it back.
//
// Needs the web page against the fake hub with leaders, and Chrome (or any Chromium through --executable):
//
//   MOCK_LEADERS=1 MOCK_ORIGINS=1 MOCK_RECENT=1 PORT=18986 python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18986 npx vite --port 5986 --strictPort &)
//   node web/e2e/leader-pins.mjs http://127.0.0.1:5986 [--shots <dir>] [--executable <chromium>]
//
// Runs wide (1280) and phone width (390, the drawer), light and dark, in Chinese; --shots saves each. Prints one line per
// check and a verdict; exits 1 on a failure and after three minutes.
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const args = process.argv.slice(2);
const flag = (name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : undefined;
};
const base = (args[0] ?? "").replace(/\/$/, "");
const shots = flag("--shots");
const executable = flag("--executable");
if (!base) {
  console.error("usage: node web/e2e/leader-pins.mjs <web URL> [--shots <dir>] [--executable <chromium>]");
  process.exit(2);
}
if (shots) mkdirSync(shots, { recursive: true });
setTimeout(() => {
  console.log("FAIL timed out after 3 minutes");
  process.exit(1);
}, 180_000).unref();

const ok = (msg) => console.log(`ok  ${msg}`);
function fail(msg) {
  console.log(`FAIL ${msg}`);
  process.exit(1);
}

const hub = (path) => fetch(`${base}/api/v1${path}`, { headers: { Authorization: "Bearer mock" }, signal: AbortSignal.timeout(5000) }).then((r) => r.json());
const assistant = await hub("/assistant");
const leaders = assistant.leaders ?? [];
if (leaders.length < 2) fail(`the fake hub has no leaders (start it with MOCK_LEADERS=1): ${JSON.stringify(leaders)}`);
const names = new Map(((await hub("/assistant/leaders")).leaders ?? []).map((l) => [l.id, l.name]));
// 常驻 then 最近 as lib/conversation-origins.ts `recentConversations` picks them: the newest 5 of the others whoever opened
// them, never the background supervisor or a scheduled task's own chat (#5195, #6228)
const ms = (t) => (t ? Date.parse(t) || 0 : 0);
const own = (c) => !c.origin || c.origin === "user" || c.origin === "channel";
const listed = (a, c) => c.session_id !== a.background_supervisor && c.origin !== "task";
const leadsOf = (a) => (a.leaders ?? []).filter((id) => id !== a.main);
const recentOf = (a) => a.conversations
  .filter((c) => c.session_id !== a.main && !leadsOf(a).includes(c.session_id) && !c.archived && listed(a, c))
  .sort((x, y) => ms(y.updated_at) - ms(x.updated_at) || (x.session_id < y.session_id ? -1 : 1))
  .slice(0, 5)
  .map((c) => c.session_id);
const expectedRows = (a) => [...leadsOf(a).filter((id) => a.conversations.some((c) => c.session_id === id)), ...recentOf(a)];
const recent = recentOf(assistant);
if (!recent.length) fail("the fake hub lists no chat besides the leaders (start it with MOCK_RECENT=1)");
// the hub's own among them carry their origin's mark, the user's own none (MOCK_ORIGINS=1)
const markedIds = assistant.conversations.filter((c) => recent.includes(c.session_id) && !own(c)).map((c) => c.session_id);

// the Persona chats' rows in the order shown, without New chat
const rowIds = (page) => page.$$eval('aside a[href^="/persona/"]', (as) => as.map((a) => a.getAttribute("href").slice("/persona/".length).split("?")[0]).filter((id) => id !== "new"));
// the group titles inside Persona chats
const headings = (page) => page.$$eval('aside [role="heading"]', (hs) => hs.map((h) => h.textContent.trim()));

async function open(browser, theme, width, pins) {
  const ctx = await browser.newContext({ viewport: { width, height: width > 600 ? 820 : 844 }, deviceScaleFactor: 2, colorScheme: theme, locale: "zh-CN", hasTouch: width <= 600 });
  const page = await ctx.newPage();
  await page.goto(`${base}/?token=mock`);
  await page.waitForFunction(() => localStorage.getItem("persona.token"), null, { timeout: 15000 });
  await page.evaluate(([t, p]) => {
    localStorage.setItem("persona.theme", t);
    localStorage.setItem("persona.language", "zh-Hans");
    if (p) localStorage.setItem("assistant.pinned", JSON.stringify(p));
    else localStorage.removeItem("assistant.pinned");
  }, [theme, pins]);
  await page.goto(`${base}/overview`);
  await page.waitForSelector("main", { timeout: 15000 });
  if (width <= 600) {
    await page.locator("main").getByRole("button", { name: "侧边栏" }).first().click();
    await page.waitForTimeout(500); // the drawer slides in
  }
  await page.locator(`aside a[href^="/persona/${leaders[0]}"]`).first().waitFor({ state: "visible", timeout: 10000 }).catch(() => fail(`${theme} ${width}: no row for the first leader`));
  return { ctx, page };
}

// waits until the Persona chats' rows are `want`; rejects with the rows it last saw
async function rowsBecome(page, want, ms = 5000) {
  const until = Date.now() + ms;
  let ids = [];
  while (Date.now() < until) {
    ids = await rowIds(page);
    if (JSON.stringify(ids) === JSON.stringify(want)) return;
    await page.waitForTimeout(150);
  }
  throw ids.join(",");
}

const browser = await chromium.launch(executable ? { executablePath: executable } : { channel: "chrome" });
const counted = new Map(((await hub("/assistant/directions/tree")).directions ?? []).filter((d) => !d.secretary).map((d) => [d.id, d.counts]));
const label = (c) => (c?.needs_you ? `待处理 ${c.needs_you}` : "");
try {
  for (const theme of ["light", "dark"]) {
    for (const width of [1280, 390]) {
      const where = `${theme} ${width}px`;
      const { ctx, page } = await open(browser, theme, width, null);
      const ids = await rowIds(page);
      if (JSON.stringify(ids) !== JSON.stringify(expectedRows(assistant))) fail(`${where}: Persona chats are not the leaders in the hub's order then the newest 5 of the rest: ${ids.join(",")}`);
      for (const id of leaders) {
        const text = await page.locator(`aside a[href^="/persona/${id}"]`).first().textContent();
        if (!names.get(id) || !text.includes(names.get(id))) fail(`${where}: leader ${id} does not show its name ${names.get(id)}: ${text}`);
        if ((label(counted.get(id)) && !text.includes(label(counted.get(id)))) || text.includes("在做")) fail(`${where}: leader ${id} does not say just ${label(counted.get(id)) || "its name"}: ${text}`);
      }
      const hs = await headings(page);
      if (JSON.stringify(hs) !== JSON.stringify(["置顶", "最近"])) fail(`${where}: group titles are ${hs.join(" | ")}`);
      const footer = page.locator('aside a[href="/history"]', { hasText: "查看全部对话" });
      if (!(await footer.count())) fail(`${where}: no View all chats footer`);
      const compose = page.locator('aside .group\\/sec a[href="/persona/new"][aria-label="新对话"]');
      if (!(await compose.count()) || (await compose.first().textContent()) !== "") fail(`${where}: New chat is not the icon on the Persona chats title`);
      const marks = await page.$$eval('aside a[href^="/persona/"]', (as) => as.map((a) => [a.getAttribute("href").slice("/persona/".length).split("?")[0], a.querySelector("[data-origin-mark]")?.getAttribute("data-origin-mark") ?? ""]));
      const marked = marks.filter(([id, m]) => m && recent.includes(id)).map(([id]) => id);
      if (JSON.stringify(marked) !== JSON.stringify(recent.filter((id) => markedIds.includes(id)))) fail(`${where}: the rows with an origin mark are ${marked.join(",")}, not the hub's own in 最近`);
      ok(`${where}: Persona chats are 置顶 (${leaders.map((id) => `${names.get(id)}${label(counted.get(id)) ? " " + label(counted.get(id)) : ""}`).join(" / ")}), 最近 (${recent.length}, ${marked.length} with their origin's mark) and its 查看全部对话 footer. New chat is the title's icon`);
      // #6228: the 最近 heading folds its rows, keeps the state in this browser, and opens again
      const fold = page.locator('aside [role="heading"] button[aria-expanded]', { hasText: "最近" }).first();
      if (!(await fold.count())) fail(`${where}: no foldable 最近 heading`);
      if ((await fold.getAttribute("aria-expanded")) !== "true") fail(`${where}: 最近 is not open by default`);
      await fold.click();
      await page.waitForFunction(() => localStorage.getItem("fold:recent-chats") === "1", null, { timeout: 3000 });
      if ((await fold.getAttribute("aria-expanded")) !== "false") fail(`${where}: 最近 did not fold`);
      // once the fold has closed its rows are gone: a folded sidebar group holds no rows (#7440)
      const gone = await page.waitForFunction((id) => !document.querySelector(`aside a[href^="/persona/${id}"]`), recent[0], { timeout: 3000 }).then(() => true, () => false);
      if (!gone) fail(`${where}: folding 最近 left its rows in the page`);
      if (await footer.count()) fail(`${where}: folding Recent left its history footer in the page`);
      await fold.click();
      if ((await fold.getAttribute("aria-expanded")) !== "true") fail(`${where}: 最近 did not open again`);
      await page.waitForFunction((id) => {
        const a = document.querySelector(`aside a[href^="/persona/${id}"]`);
        return a && a.closest(".grid").getBoundingClientRect().height > 0;
      }, recent[0], { timeout: 3000 });
      ok(`${where}: 最近 folds and opens again, kept in this browser`);
      if (shots) await page.screenshot({ path: join(shots, `web-leader-pins-${width > 600 ? "wide" : "narrow"}-${theme}.png`) });
      await ctx.close();
    }
  }

  const { ctx, page } = await open(browser, "light", 1280, null);
  const first = leaders[0];
  await page.locator(`aside a[href^="/persona/${first}"]`).first().click({ button: "right" });
  const menu = page.locator('[role="menu"]').last();
  await menu.waitFor({ state: "visible", timeout: 5000 });
  const items = await menu.locator('[role="menuitem"]').allTextContents();
  if (items.some((x) => x.includes("置顶"))) fail(`a lead's menu still says 置顶: ${items.join(" | ")}`);
  if (shots) await page.screenshot({ path: join(shots, "web-lead-menu.png") });
  // 取消常驻 asks a second time before the hub call (#6214): the first tap arms the row, the second runs it.
  await menu.locator('[role="menuitem"]', { hasText: "取消常驻" }).first().click();
  const confirmUnpin = menu.locator('[role="menuitem"]', { hasText: "确认取消常驻" }).first();
  await confirmUnpin.waitFor({ state: "visible", timeout: 5000 });
  const asking = (await menu.allTextContents()).join(" | ");
  if (!asking.includes("最近") || !asking.includes("主对话")) fail(`the unpin confirm does not say what moves: ${asking}`);
  if (shots) await page.screenshot({ path: join(shots, "web-lead-unpin-confirm.png") });
  await confirmUnpin.click();
  const ended = await hub("/assistant");
  if (ended.leaders?.includes(first)) fail("the hub still lists the ended lead");
  await rowsBecome(page, expectedRows(ended)).catch((ids) => fail(`取消常驻 left the sidebar at ${ids}, not 常驻 without it then 最近`));
  ok(`取消常驻 asks again, then ends the lead on the hub and takes it out of 常驻${recentOf(ended).includes(first) ? " (into 最近)" : ""}`);
  // back from 全部对话: its menu has 设为常驻, which also asks a second time
  await page.goto(`${base}/history`);
  // the page's row, not the sidebar's: the ended lead can be under 最近 there now
  const histRow = page.locator("main").locator(`a[href^="/persona/${first}"]`).first();
  await histRow.waitFor({ timeout: 10000 });
  await histRow.locator("xpath=..").getByRole("button").last().click();
  const hmenu = page.locator('[role="menu"]').last();
  await hmenu.waitFor({ state: "visible", timeout: 5000 });
  await hmenu.locator('[role="menuitem"]', { hasText: "设为常驻" }).first().click();
  const confirmPin = hmenu.locator('[role="menuitem"]', { hasText: "确认设为常驻" }).first();
  await confirmPin.waitFor({ state: "visible", timeout: 5000 });
  if (shots) await page.screenshot({ path: join(shots, "web-lead-make-confirm.png") });
  await confirmPin.click();
  await rowsBecome(page, expectedRows(await hub("/assistant")), 8000).catch((ids) => fail(`设为常驻 in 全部对话 did not bring it back to 常驻: ${ids}`));
  ok("设为常驻 in 全部对话 asks again, then makes it a lead again");
  await ctx.close();
} finally {
  await browser.close();
}
console.log("PASS web leader pins e2e");
process.exit(0);
