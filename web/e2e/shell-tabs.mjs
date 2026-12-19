// Acceptance for the Terminal page's tabs and saved commands (/shell, #24422; docs/web/web.md "Terminal" › Tabs and Saved
// commands) against the Python mock hub (scripts/mock/home_terminal_mock.py, seeded: the server's My terminals has a
// "shell" tab at its prompt, a "build" tab running npm and an Agent's tab, which the strip leaves out).
//
//   MOCK_TERMINAL_STREAM=1 MOCK_TERMINAL_CONTROL=1 MOCK_TERMINAL_PANES=1 MOCK_HOME_TERMINAL=seeded PORT=<hub port> \
//     python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:<hub port> npx vite --port <web port> --strictPort &)
//   node web/e2e/shell-tabs.mjs http://127.0.0.1:<web port> --hub http://127.0.0.1:<hub port> --shots <dir>
//
// At 1280 × 800 (a mouse) and 390 × 844 (touch: every press a tap, a long press by touch events), light and dark,
// default and large text:
// - Saved commands: the header's button (desktop) or the key bar's (phone) opens the list with a shell's defaults (no
//   Claude Code commands); picking "git status" puts it on the prompt and no Return ("\r") reaches the terminal; the
//   user's own Return (Enter, or the key bar's ↵) then runs it.
// - Rename: the open tab's menu (a right click on a desktop, a tap on the open tab on a phone) › Rename tab… opens the
//   rename dialog; the strip shows the new name at once and after a reload (the computer keeps it); a name the hub
//   refuses (from the header's ⋯) goes back to the one it had, with the hub's words.
// - Close: "+" opens a fourth tab; another tab at its prompt (its ⋯ on hover; a long press on a phone) closes without a
//   question; the open tab closes from the header's ⋯ and the page moves to the next tab without asking the hub for a
//   shell; the "build" tab, where npm runs, asks first (Cancel keeps it), and once closed the page says the terminal was
//   closed, again without asking the hub for one.
// Then a 360 × 740 window with a mouse (no key bar: the header's button): the list stays inside the window.
// Nothing scrolls sideways and no page error. Prints one line per run; exits 1 on a failure. A 480-second watchdog.
import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const args = process.argv.slice(2);
const flag = (name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : undefined;
};
const base = (args[0] ?? "").replace(/\/$/, "");
const hub = (flag("--hub") ?? "").replace(/\/$/, "");
const shots = flag("--shots");
const only = flag("--only"); // runs whose tag starts with this ("390-dark"), all without it
if (!/^http:\/\/(?:127\.0\.0\.1|localhost):\d+$/.test(base) || !/^http:\/\/(?:127\.0\.0\.1|localhost):\d+$/.test(hub) || !shots) {
  console.error("usage: node web/e2e/shell-tabs.mjs <loopback web URL> --hub <loopback mock hub URL> --shots <dir> [--only <run tag prefix>]");
  process.exit(2);
}
mkdirSync(shots, { recursive: true });
const watchdog = setTimeout(() => { console.error("TIMEOUT shell tabs acceptance (480s)"); process.exit(124); }, 480_000);

const pathOf = (n) => `/shell/server/pane%3Aw9%3Ap${n}`;
const SHELL_DEFAULTS = ["ls -la", "cd ~", "git status", "git pull", "df -h"]; // web/src/lib/terminal.ts SHELL_SHORTCUTS

const mock = async (path) => {
  const res = await fetch(`${hub}${path}`, { signal: AbortSignal.timeout(5000) });
  return res.json();
};
const homeRequests = async () => (await mock("/mock/home_terminal")).requests ?? [];
const nodeActions = async () => (await mock("/mock/node_actions")).actions ?? [];
const inputs = async () => (await mock("/mock/terminal_input")).input ?? [];
const sideways = (page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
const settled = (page) => page.evaluate(() => Promise.all(document.getAnimations()
  .filter((a) => Number.isFinite(a.effect?.getComputedTiming().endTime ?? Infinity))
  .map((a) => a.finished.catch(() => {}))));
const fontsIn = (page) => page.waitForFunction(() => document.fonts.status === "loaded"
  && [...document.fonts].some((f) => f.family.replace(/["']/g, "") === "Inter" && f.status === "loaded"), undefined, { timeout: 15000 });

async function shot(page, name) {
  await fontsIn(page);
  await settled(page);
  await page.screenshot({ path: join(shots, `${name}.png`) });
}

/** The home prompt is on screen, with `typed` after it when given. */
async function prompt(page, typed) {
  await page.waitForFunction((typed) => [...document.querySelectorAll("[data-shell-page] .xterm-rows")].some((e) => {
    const text = e.textContent ?? "";
    return typed === undefined ? text.includes("me@host ~ $") : new RegExp(`~ \\$ ${typed}\\s*$`, "m").test(text);
  }), typed, { timeout: 15000 });
}

async function context(browser, { width, theme, large }) {
  const phone = width === 390;
  const ctx = await browser.newContext({ viewport: { width, height: phone ? 844 : 800 }, isMobile: phone, hasTouch: phone,
    colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block" });
  await ctx.addInitScript(({ theme, large }) => {
    if (sessionStorage.getItem("shell-tabs-seeded")) return; // a reload keeps what the page wrote
    sessionStorage.setItem("shell-tabs-seeded", "1");
    // This check reads xterm's DOM rows.
    localStorage.setItem("persona.terminal.webgl", "0");
    localStorage.setItem("persona.token", "mock");
    localStorage.setItem("persona.language", "en");
    localStorage.setItem("persona.theme", theme);
    if (large) localStorage.setItem("persona.text-size", "large");
  }, { theme, large });
  return ctx;
}

const results = [];
const browser = await chromium.launch();
try {
  const runs = [];
  for (const width of [1280, 390]) for (const theme of ["light", "dark"]) for (const large of [false, true]) runs.push({ width, theme, large });
  for (const run of runs) {
    const { width, theme, large } = run;
    const touch = width === 390;
    const tag = `${width}-${theme}-${large ? "large" : "default"}`;
    if (only && !tag.startsWith(only)) continue;
    await mock("/mock/reset");
    const ctx = await context(browser, run);
    const page = await ctx.newPage();
    const cdp = touch ? await ctx.newCDPSession(page) : null;
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    // a finger taps, a mouse clicks (a click on a phone would make the page take it for a mouse)
    const press = (loc) => (touch ? loc.tap() : loc.click());
    const menu = page.getByRole("menu");
    /** A finger held on `loc` until its menu opens, then lifted. */
    const longPress = async (loc) => {
      const box = await loc.boundingBox();
      const point = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
      await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [point] });
      await menu.waitFor({ timeout: 5000 });
      await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    };
    const strip = page.locator(touch ? "[data-shell-bar]" : "[data-shell-header]").getByRole("navigation", { name: "My terminals" });
    const tab = (n) => strip.locator(`[data-shell-tab="w9:t${n}"]`);
    const tabTexts = () => strip.getByRole("link").evaluateAll((els) => els.map((e) => e.textContent));
    const waitTabs = (want) => page.waitForFunction(({ want, sel }) => {
      const nav = document.querySelector(sel);
      return JSON.stringify([...(nav?.querySelectorAll("a") ?? [])].map((e) => e.textContent)) === JSON.stringify(want);
    }, { want, sel: `${touch ? "[data-shell-bar]" : "[data-shell-header]"} nav` }, { timeout: 15000 });
    const overflow = () => press(page.locator("[data-shell-header]").getByRole("button", { name: "Terminal actions" }));
    /** The open tab's menu: a right click (desktop) or a tap on the open tab (phone). */
    const openTabMenu = async (n) => {
      if (touch) await press(tab(n).getByRole("link"));
      else await tab(n).click({ button: "right" });
      await menu.waitFor();
    };
    const asked = await homeRequests();
    const acted = (await nodeActions()).length;
    try {
      await page.goto(`${base}${pathOf(1)}`);
      await prompt(page);
      await waitTabs(["1shell", "2build"]);

      // ── saved commands: a shell's defaults, a pick fills the prompt without Return ──
      const typedBefore = (await inputs()).length;
      const commands = touch
        ? page.getByRole("toolbar", { name: "Key bar" }).getByRole("button", { name: "Shortcuts" })
        : page.locator("[data-shell-header]").getByRole("button", { name: "Shortcuts" });
      await commands.waitFor({ timeout: 15000 });
      await page.waitForFunction((touch) => {
        const b = touch ? document.querySelector('[role="toolbar"] button[aria-label="Shortcuts"]') : document.querySelector('[data-shell-header] button[aria-label="Shortcuts"]');
        return b && !b.disabled;
      }, touch, { timeout: 15000 });
      await press(commands);
      const popover = page.getByRole("dialog", { name: "Shortcuts" });
      await popover.waitFor();
      const rows = await popover.locator("button[title]:not([aria-label])").evaluateAll((els) => els.map((e) => e.textContent));
      assert.deepEqual(rows, SHELL_DEFAULTS, "a list nobody edited is a shell's");
      await popover.getByText("Shortcuts · Pick to type, ↵ to run").waitFor(); // words for any pointer
      if (touch) {
        // a finger's 44 px: the rows and Edit, the phone's one way to the editor
        const heights = await popover.locator("button").evaluateAll((els) => els.filter((e) => !e.getAttribute("aria-label")).map((e) => e.offsetHeight)); // its own size, not the pop-in's scale
        assert.ok(heights.length === SHELL_DEFAULTS.length + 1 && heights.every((h) => h >= 44), `touch heights ${JSON.stringify(heights)}`);
      }
      await shot(page, `${tag}-saved-commands`);
      await press(popover.getByRole("button", { name: "git status", exact: true }));
      await prompt(page, "git status");
      const filled = (await inputs()).slice(typedBefore).filter((m) => m.session_id === "pane:w9:p1" && typeof m.text === "string");
      assert.ok(filled.map((m) => m.text).join("").endsWith("git status"), `typed ${JSON.stringify(filled)}`);
      assert.ok(filled.every((m) => !m.text.includes("\r")), "no Return reached the terminal with the pick");
      await shot(page, `${tag}-command-filled`);
      // the user's own Return runs it
      if (touch) await press(page.getByRole("toolbar", { name: "Key bar" }).getByRole("button", { name: "Return" }));
      else await page.keyboard.press("Enter");
      await prompt(page, ""); // the mock's shell ran it: an empty prompt again
      assert.ok((await inputs()).slice(typedBefore).some((m) => m.session_id === "pane:w9:p1" && m.text === "\r"), "the user's Return reached the terminal");

      // ── rename the open tab: its menu, the rename dialog, the name at once and after a reload ──
      await openTabMenu(1);
      // the tab's menu, once its opening settled: Rename tab… and Close tab, nothing else
      await page.waitForFunction(() => {
        const rows = [...document.querySelectorAll('[role="menu"] [role="menuitem"]')].map((e) => e.textContent ?? "");
        return rows.length === 2 && rows[0].includes("Rename tab…") && rows[1].includes("Close tab");
      }, null, { timeout: 5000 });
      await shot(page, `${tag}-tab-menu`);
      await press(menu.getByRole("menuitem", { name: /Rename tab/ }));
      const dialog = page.getByRole("dialog", { name: "Rename tab" });
      await dialog.waitFor();
      await dialog.locator("input").fill("logs");
      await shot(page, `${tag}-rename-dialog`);
      await press(dialog.getByRole("button", { name: "Save" }));
      await waitTabs(["1logs", "2build"]);
      assert.deepEqual((await nodeActions()).slice(acted).map((a) => [a.route, a.tab_id, a.label]), [["tabs/rename", "w9:t1", "logs"]]);
      // a reload the page starts itself at the same moment (a new build seen at a calm moment) aborts this one: either way
      // the page loads again
      await page.reload().catch((e) => { if (!/ERR_ABORTED|frame was detached/.test(String(e))) throw e; });
      await page.waitForLoadState("load");
      await prompt(page);
      await waitTabs(["1logs", "2build"]); // the computer keeps the name
      await shot(page, `${tag}-renamed`);

      // a name the hub refuses: back to the one it has, with its words (from the header's ⋯, for any pointer)
      await overflow();
      await press(menu.getByRole("menuitem", { name: /Rename tab/ }));
      await dialog.waitFor();
      await dialog.locator("input").fill("unsupported");
      await press(dialog.getByRole("button", { name: "Save" }));
      await page.getByText(/Couldn't rename/).first().waitFor();
      await waitTabs(["1logs", "2build"]);
      await shot(page, `${tag}-rename-refused`);
      const refused = page.getByText(/Couldn't rename/).first();
      await press(refused.locator("xpath=ancestor::*[.//button[@aria-label='Close']][1]").getByRole("button", { name: "Close" }));
      await refused.waitFor({ state: "detached" }); // out of the later pictures

      // ── "+" and close: another tab at once, the open one moves to the next, a busy one asks ──
      await press(page.locator(touch ? "[data-shell-bar]" : "[data-shell-header]").getByRole("button", { name: "New terminal" }));
      await page.waitForURL(`**${pathOf(4)}`);
      await prompt(page);
      await waitTabs(["1logs", "2build", "4shell"]);
      const opened = (await homeRequests()).length;
      assert.equal(opened, asked.length + 1, "one new tab asked for");

      // another tab, a shell at its prompt: closed without a question
      if (touch) await longPress(tab(1));
      else {
        await tab(1).hover();
        await tab(1).getByRole("button", { name: "Actions for logs" }).click();
        await menu.waitFor();
      }
      await shot(page, `${tag}-other-tab-menu`);
      await press(menu.getByRole("menuitem", { name: "Close tab" }));
      await waitTabs(["2build", "4shell"]);
      assert.equal(await page.getByRole("dialog", { name: /Close/ }).count(), 0, "a shell at its prompt closes without asking");
      assert.ok(page.url().endsWith(pathOf(4)), "the open tab stays");

      // the open tab, from the header's ⋯: the page moves to the next one, asking the hub for no shell
      await overflow();
      await press(menu.getByRole("menuitem", { name: "Close tab" }));
      await page.waitForURL(`**${pathOf(2)}`);
      await prompt(page);
      await waitTabs(["2build"]);

      // the tab where npm runs asks first; Cancel keeps it
      const closeOpen = async () => {
        if (touch) await openTabMenu(2);
        else {
          await tab(2).getByRole("button", { name: "Actions for build" }).click();
          await menu.waitFor();
        }
        await press(menu.getByRole("menuitem", { name: "Close tab" }));
      };
      await closeOpen();
      const confirm = page.getByRole("dialog", { name: "Close “build”?" });
      await confirm.waitFor();
      await confirm.getByText("npm is still running in this tab. Closing the tab stops it.").waitFor();
      await shot(page, `${tag}-close-confirm`);
      await press(confirm.getByRole("button", { name: "Cancel" }));
      await confirm.waitFor({ state: "detached" });
      await waitTabs(["2build"]);
      await closeOpen();
      await confirm.waitFor();
      await press(confirm.getByRole("button", { name: "Close tab" }));
      // none left: said, and nothing asked of the hub
      await page.getByText("This terminal was closed").waitFor({ timeout: 15000 });
      await waitTabs([]);
      await shot(page, `${tag}-all-closed`);
      assert.equal((await homeRequests()).length, opened, "closing never asks the hub for a shell");
      assert.deepEqual((await nodeActions()).slice(acted).filter((a) => a.route === "tabs/close").map((a) => a.tab_id), ["w9:t1", "w9:t4", "w9:t2"]);
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      assert.deepEqual(errors, []);
    } catch (e) {
      await page.screenshot({ path: join(shots, `${tag}-FAILED.png`) }).catch(() => {});
      throw e;
    }
    results.push({ tag });
    console.log(`PASS ${tag}`);
    await ctx.close();
  }

  // ── a narrow window with a mouse: the header's list stays inside it ──
  const narrow = "360-light-mouse";
  if (!only || narrow.startsWith(only)) {
    await mock("/mock/reset");
    const ctx = await browser.newContext({ viewport: { width: 360, height: 740 }, colorScheme: "light", reducedMotion: "reduce", serviceWorkers: "block" });
    await ctx.addInitScript(() => {
      // This check reads xterm's DOM rows.
      localStorage.setItem("persona.terminal.webgl", "0");
      localStorage.setItem("persona.token", "mock");
      localStorage.setItem("persona.language", "en");
      localStorage.setItem("persona.theme", "light");
    });
    const page = await ctx.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    try {
      await page.goto(`${base}${pathOf(1)}`);
      await prompt(page);
      const commands = page.locator("[data-shell-header]").getByRole("button", { name: "Shortcuts" });
      await page.waitForFunction(() => {
        const b = document.querySelector('[data-shell-header] button[aria-label="Shortcuts"]');
        return b && !b.disabled;
      }, null, { timeout: 15000 });
      await commands.click();
      const popover = page.getByRole("dialog", { name: "Shortcuts" });
      await popover.waitFor();
      await settled(page);
      const box = await popover.boundingBox();
      assert.ok(box.x >= 11.5 && box.x + box.width <= 360 - 11.5, `inside the window: ${JSON.stringify(box)}`);
      await shot(page, `${narrow}-saved-commands`);
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      assert.deepEqual(errors, []);
    } catch (e) {
      await page.screenshot({ path: join(shots, `${narrow}-FAILED.png`) }).catch(() => {});
      throw e;
    }
    results.push({ tag: narrow });
    console.log(`PASS ${narrow}`);
    await ctx.close();
  }
} finally {
  await browser.close();
  clearTimeout(watchdog);
}
writeFileSync(join(shots, "results-shell-tabs.json"), JSON.stringify(results, null, 2) + "\n");
console.log(`ok ${results.length} runs`);
