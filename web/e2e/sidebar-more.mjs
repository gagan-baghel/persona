// More's automatic visibility (#18009), with synthetic extension pages and hub navigation, never a live account.
// Start the mock with MOCK_EXTENSIONS=1 MOCK_EXTENSION_COLUMNS=1 and a web origin pointed at it.
// node web/e2e/sidebar-more.mjs <loopback web URL> <artifact directory> [Chromium executable]
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const [base, shots, executable] = process.argv.slice(2);
if (!base || !shots || !/^https?:\/\/(127\.0\.0\.1|localhost)(:\d+)?\/?$/.test(base)) {
  console.error("usage: node web/e2e/sidebar-more.mjs <loopback web URL> <artifact directory> [Chromium executable]");
  process.exit(2);
}
mkdirSync(shots, { recursive: true });
const watchdog = setTimeout(() => {
  console.error("RESULT: sidebar-more timed out (180s)");
  process.exit(124);
}, 180_000);
const root = base.replace(/\/$/, "");
const results = [];
const check = (name, ok, detail) => {
  results.push({ name, ok: Boolean(ok), detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail === undefined ? "" : ` ${JSON.stringify(detail)}`}`);
};
const browser = await chromium.launch(executable ? { executablePath: executable } : { channel: "chrome" });

async function device({ width = 1440, height = 900, theme = "light", size = "standard" } = {}) {
  const context = await browser.newContext({ viewport: { width, height }, colorScheme: theme, deviceScaleFactor: 2, serviceWorkers: "block", hasTouch: width < 640 });
  await context.addInitScript(({ theme, size }) => {
    localStorage.setItem("persona.theme", theme);
    localStorage.setItem("persona.language", "zh-Hans");
    if (size !== "standard") localStorage.setItem("persona.text-size", size);
  }, { theme, size });
  await context.route("**/*", (route) => (new URL(route.request().url()).origin === new URL(root).origin ? route.continue() : route.abort()));
  const p = await context.newPage();
  await p.goto(`${root}/?token=mock`);
  await p.waitForFunction(() => localStorage.getItem("persona.token"));
  await p.locator('[data-sidebar-rows]').waitFor();
  return { context, p };
}

const navigation = (p, method, body) => p.evaluate(async ([method, body]) => {
  const r = await fetch("/api/v1/navigation", { method, headers: { Authorization: `Bearer ${localStorage.getItem("persona.token")}`, "Content-Type": "application/json" }, ...(body ? { body: JSON.stringify(body) } : {}) });
  return r.status === 200 ? r.json() : { status: r.status };
}, [method, body]);
const prefs = (p) => p.evaluate(() => JSON.parse(localStorage.getItem("sidebar.pages") ?? "{}"));
const more = (p) => p.locator('[data-sidebar-rows] button[aria-expanded]').filter({ hasText: "更多" });
async function settingsGroup(p, width) {
  await p.goto(root + (width < 640 ? "/settings?tab=general" : "/settings"));
  const group = p.locator('[data-settings-group="sidebar-pages"]');
  await group.waitFor();
  return group;
}

let failed = false;
try {
  const laptop = await device();
  const { p } = laptop;
  await navigation(p, "PUT", { pages: { order: [], shown: [], hidden: ["kb"] } });
  await p.waitForFunction(() => JSON.parse(localStorage.getItem("sidebar.pages") ?? "{}").hidden?.includes("kb"));
  await p.reload();
  await p.locator('[data-sidebar-rows]').waitFor();
  await p.waitForFunction(() => JSON.parse(localStorage.getItem("sidebar.pages") ?? "{}").hidden?.includes("kb"));
  await more(p).waitFor();
  check("More is visible while it holds a page", await more(p).getAttribute("aria-expanded") === "false" && (await more(p).textContent()).includes("更多"), await more(p).textContent());
  check("Settings stays fixed", await p.locator('[data-sidebar-rows] a').filter({ hasText: "设置" }).count() > 0);

  await navigation(p, "PUT", { pages: { order: [], shown: [], hidden: ["kb"], more: false } });
  await p.reload();
  await p.locator('[data-sidebar-rows]').waitFor();
  await p.waitForFunction(() => JSON.parse(localStorage.getItem("sidebar.pages") ?? "{}").hidden?.includes("kb"));
  const local = await prefs(p);
  check("a legacy More choice stays in the saved layout", local.more === false, local);
  check("a legacy More=false record still leaves More visible", await more(p).count() === 1);
  const saved = await navigation(p, "GET");
  check("the page choice remains in the hub record", saved.pages?.hidden?.includes("kb"), saved.pages);

  await more(p).click();
  await p.locator('[data-sidebar-rows] a[href="/kb"]').waitFor();
  check("More opens its page", await p.locator('[data-sidebar-rows] a[href="/kb"]').textContent() === "知识库");
  await p.goto(`${root}/kb`);
  await p.waitForURL(`${root}/kb`);
  check("a direct link still opens its page", new URL(p.url()).pathname === "/kb");

  const group = await settingsGroup(p, 1440);
  check("Settings has no hide-More control", await group.locator("[data-sidebar-more]").count() === 0);
  check("Settings has no Show More copy", !(await group.textContent()).includes("显示「更多」"));

  const kbSwitch = group.locator('button[role="switch"][aria-label="在侧边栏显示「知识库」"]');
  check("the page can return to the normal list", await kbSwitch.getAttribute("aria-checked") === "false");
  const update = p.waitForResponse((response) => new URL(response.url()).pathname === "/api/v1/navigation" && response.request().method() === "PUT");
  await kbSwitch.click();
  const savedLayout = await update;
  check("the layout write round-trips the legacy More choice", (await savedLayout.json()).pages?.more === false);
  await p.waitForFunction(() => JSON.parse(localStorage.getItem("sidebar.pages") ?? "{}").hidden?.length === 0);
  check("the page returns to the normal list", await p.locator('[data-sidebar-rows] a[href="/kb"]').count() === 1);
  check("extension pages remain in the normal list", await p.locator('[data-sidebar-rows] a[href^="/extension/"]').count() > 0);
  check("More hides when it holds no page", await more(p).count() === 0);
  await laptop.context.close();

  for (const theme of ["light", "dark"]) {
    for (const width of [1440, 390]) {
      const d = await device({ width, height: width === 1440 ? 900 : 844, theme, size: width === 1440 && theme === "dark" ? "large" : "standard" });
      await navigation(d.p, "PUT", { pages: { order: [], shown: [], hidden: ["kb"], more: false } });
      await d.p.reload();
      await d.p.locator('[data-sidebar-rows]').waitFor();
      await d.p.waitForFunction(() => JSON.parse(localStorage.getItem("sidebar.pages") ?? "{}").hidden?.includes("kb"));
      if (width === 390) {
        await d.p.getByRole("button", { name: /侧边栏/ }).first().click();
        await d.p.locator('nav[aria-label="页面"]').waitFor();
        check(`${theme} phone: More's grid button is present`, await d.p.locator('nav[aria-label="页面"] button[aria-haspopup="menu"]').count() > 0);
      } else {
        check(`${theme} wide: More's row is present`, await more(d.p).count() === 1);
      }
      await d.p.screenshot({ path: join(shots, `sidebar-${theme}-${width}.png`) });
      const panel = await settingsGroup(d.p, width);
      await panel.scrollIntoViewIfNeeded();
      await d.p.screenshot({ path: join(shots, `setting-${theme}-${width}.png`) });
      await d.context.close();
    }
  }
} catch (e) {
  failed = true;
  console.error(e);
}
clearTimeout(watchdog);
await browser.close();
writeFileSync(join(shots, "results.json"), JSON.stringify(results, null, 2));
const ok = !failed && results.length > 0 && results.every((r) => r.ok);
console.log(`RESULT: sidebar-more ${ok ? "passed" : "failed"} (${results.filter((r) => r.ok).length}/${results.length})`);
process.exit(ok ? 0 : 1);
