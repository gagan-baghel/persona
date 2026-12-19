// Acceptance for Put in terminal (#24423; docs/web/web.md "Put in terminal"): a reply's shell command typed into a
// terminal of My terminals, never run, against the Python mock hub (scripts/mock/put_in_terminal_mock.py and
// scripts/mock/home_terminal_mock.py).
//
//   MOCK_TERMINAL_STREAM=1 MOCK_TERMINAL_CONTROL=1 MOCK_TERMINAL_PANES=1 MOCK_HOME_TERMINAL=1 MOCK_PUT_IN_TERMINAL=1 \
//     PORT=<hub port> python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:<hub port> npx vite --port <web port> --strictPort &)
//   node web/e2e/put-in-terminal.mjs http://127.0.0.1:<web port> --hub http://127.0.0.1:<hub port> --shots <dir>
//
// At 1280 × 800 and 390 × 844 (touch), light and dark: in an Agent's chat (on the server, in ~/persona) the reply's
// bash, console and zsh blocks offer Put in terminal after Copy, its Python block does not. A request for a terminal that
// fails is said under the block's bar with Retry, Copy and a close button (44 px tall on a phone); Retry opens a new tab of
// My terminals in the Agent's folder (POST {home: true, reuse: false, cwd}), the Terminal page shows it, and the zsh loop
// arrives there as one bracketed paste with no CR after it: nothing ran, and a toast says where it went and to press
// Enter (on a phone: tap ⏎). Persona's own chat then puts its bash command in that same shell without asking the hub for
// another, with no CR at all. Settings › General › Agent preferences has the switch, and with it off no block offers it. Once (1280, light):
// the console block arrives without its prompts or its output; a reply still being written offers nothing until it is written; a device
// without full access (a watch's token) is never offered it. Nothing scrolls sideways.
// --mode old (MOCK_HOME_TERMINAL=old: a hub from before My terminals): no block offers it.
// Prints one line per run and a verdict; exits 1 on a failure. A 300-second watchdog bounds the run.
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
const mode = flag("--mode") ?? "1";
if (!/^http:\/\/(?:127\.0\.0\.1|localhost):\d+$/.test(base) || !/^http:\/\/(?:127\.0\.0\.1|localhost):\d+$/.test(hub) || !shots) {
  console.error("usage: node web/e2e/put-in-terminal.mjs <loopback web URL> --hub <loopback mock hub URL> --shots <dir> [--mode 1|old]");
  process.exit(2);
}
mkdirSync(shots, { recursive: true });
const watchdog = setTimeout(() => { console.error("TIMEOUT put in terminal acceptance (300s)"); process.exit(124); }, 300_000);

const SERVER = "服务器"; // the mock's computer with a terminal host (scripts/mock/mock_hub.py MACHINES)
const AGENT = "/s/server/a1f3c2d4-0000-4000-8000-000000024423"; // put_in_terminal_mock.AGENT_SESSION, in /home/me/persona
const PERSONA = "/persona/b2e4d6f8-0000-4000-8000-000000000001"; // mock_hub.ASK1, Persona's conversation
const SHELL = "/shell/server/pane%3Aw9%3Ap1"; // the first tab of the server's My terminals
const LOOP = 'for f in *.log; do\n  gzip "$f"\ndone';
const PUT = "Put in terminal";
const SWITCH = "Offer Put in terminal on commands in chats";

const mock = async (path) => {
  const res = await fetch(`${hub}${path}`, { signal: AbortSignal.timeout(5000) });
  return res.json();
};
/** How much the mock has recorded as typed (/mock/reset keeps it; each run reads from its own start). */
const inputs = async () => (await mock("/mock/terminal_input")).input.length;
/** What reached the home shell since the `from`th record, as one string (terminal_input messages in order). */
const typedInto = async (sid, from) => (await mock("/mock/terminal_input")).input.slice(from)
  .filter((m) => m.session_id === sid).map((m) => m.text ?? "").join("");
/** How tall a control's tap target is: its box, or the invisible square `touch-hit` puts around it on a touch screen. */
const reach = (locator) => locator.evaluate((e) => Math.max(e.getBoundingClientRect().height, parseFloat(getComputedStyle(e, "::before").height) || 0));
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

async function context(browser, { width, theme, extra = {} }) {
  const phone = width === 390;
  const ctx = await browser.newContext({ viewport: { width, height: phone ? 844 : 800 }, isMobile: phone, hasTouch: phone,
    colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block" });
  await ctx.addInitScript(({ theme, extra }) => {
    if (sessionStorage.getItem("put-in-terminal-seeded")) return; // a reload keeps what the page wrote
    sessionStorage.setItem("put-in-terminal-seeded", "1");
    // This check reads xterm's DOM rows.
    localStorage.setItem("persona.terminal.webgl", "0");
    localStorage.setItem("persona.token", "mock");
    localStorage.setItem("persona.language", "en");
    localStorage.setItem("persona.theme", theme);
    localStorage.setItem("persona.terminal.defaultMode", "pane");
    for (const [k, v] of Object.entries(extra)) localStorage.setItem(k, v);
  }, { theme, extra });
  return ctx;
}

/** The chat's code blocks: whether each offers Put in terminal, its code's first line, and its bar's buttons in order. */
const blocks = (page) => page.evaluate(() => [...document.querySelectorAll("main [data-code-bar]")].map((bar) => ({
  put: Boolean(bar.querySelector("[data-put-in-terminal]")),
  code: bar.parentElement?.querySelector("pre")?.textContent?.split("\n")[0] ?? "",
  buttons: [...bar.querySelectorAll("button")].map((b) => b.textContent?.trim() || b.getAttribute("aria-label") || b.title),
})));
/** The code block (its bar, the element under it, its code) whose code has `text`. */
const block = (page, text) => page.locator("main [data-code-bar]").locator("xpath=..").filter({ has: page.locator("pre", { hasText: text }) }).last();

/** A chat with the reply drawn and the blocks' buttons settled (each shell block offers it, or none does). */
async function chat(page, path, { offered }) {
  await page.goto(`${base}${path}`);
  await page.locator("main pre", { hasText: "npm install" }).last().waitFor({ timeout: 15000 });
  if (offered) await page.locator("main [data-put-in-terminal]").nth(2).waitFor({ timeout: 15000 });
  await settled(page);
}

async function press(page, phone, locator) {
  if (phone) await locator.tap();
  else await locator.click();
}

/** The Terminal page's shell shows `text`. */
const onScreen = (page, text) => page.waitForFunction((text) => [...document.querySelectorAll("[data-shell-page] .xterm-rows")]
  .some((e) => e.textContent.includes(text)), text, { timeout: 15000 });

const results = [];
let current; // the page of the run under way: a failure leaves its picture (failure-<mode>.png)
const browser = await chromium.launch();
try {
  await mock("/mock/reset");
  await mock("/mock/terminal_node?state=back&machine=server");

  if (mode === "old") {
    for (const width of [1280, 390]) {
      const tag = `old-${width}`;
      const ctx = await context(browser, { width, theme: "light" });
      const page = await ctx.newPage();
      current = page;
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await chat(page, AGENT, { offered: false });
      await fontsIn(page);
      const seen = await blocks(page);
      assert.equal(seen.length, 4, "four code blocks");
      assert.deepEqual(seen.map((b) => b.put), [false, false, false, false], "an older hub: no block offers it");
      await block(page, "for f in").scrollIntoViewIfNeeded();
      await shot(page, `${tag}-code-bar`);
      assert.deepEqual(errors, []);
      results.push({ tag });
      console.log(`PASS ${tag}`);
      await ctx.close();
    }
  } else {
    for (const width of [1280, 390]) for (const theme of ["light", "dark"]) {
      const tag = `${width}-${theme}`;
      const phone = width === 390;
      const first = width === 1280 && theme === "light";
      await mock("/mock/reset");
      const mark = await inputs();
      const ctx = await context(browser, { width, theme });
      const page = await ctx.newPage();
      current = page;
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));

      // ── an Agent's chat: the shell blocks offer it after Copy, the Python one does not ──
      await chat(page, AGENT, { offered: true });
      const seen = await blocks(page);
      assert.deepEqual(seen.map((b) => [b.code, b.put]),
        [["npm install", true], ["$ cd docs", true], ["for f in *.log; do", true], ['print(open("site.json").read())', false]]);
      for (const b of seen.filter((b) => b.put)) assert.ok(b.buttons.indexOf(PUT) > 0, `after Copy: ${b.buttons.join(", ")}`);
      const loop = block(page, "for f in");
      await loop.evaluate((e) => e.scrollIntoView({ block: "center" }));
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      await shot(page, `${tag}-code-bar`);

      // ── the hub fails the request: said under the bar, with Retry and Copy ──
      const failing = (route) => route.request().method() === "POST"
        ? route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "the computer did not answer" }) })
        : route.fallback();
      await page.route("**/api/v1/machines/server/panes", failing);
      await press(page, phone, loop.getByRole("button", { name: PUT }));
      const notice = loop.locator("[data-put-notice]");
      await notice.waitFor({ timeout: 15000 });
      assert.equal(await notice.getAttribute("role"), "alert");
      const said = await notice.innerText();
      assert.ok(said.startsWith(`Couldn't open a terminal on ${SERVER}: `) && said.includes("the computer did not answer"), said);
      for (const name of ["Retry", "Copy", "Close"]) {
        const control = notice.getByRole("button", { name, exact: true });
        assert.ok(await control.isVisible(), `${name} in the notice`);
        if (phone) assert.ok(await reach(control) >= 44, `${name} is a 44 px target on a phone (${await reach(control)})`);
      }
      if (phone) assert.ok(await reach(loop.getByRole("button", { name: PUT })) >= 44, "Put in terminal is a 44 px target on a phone");
      assert.ok(!page.url().includes("/shell"), `still in the chat: ${page.url()}`);
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      await shot(page, `${tag}-notice`);
      await page.unroute("**/api/v1/machines/server/panes", failing);

      // ── Retry: a new tab in the Agent's folder, the loop pasted there as one edit, nothing run ──
      await press(page, phone, notice.getByRole("button", { name: "Retry", exact: true }));
      await page.waitForURL(`**${SHELL}`, { timeout: 15000 });
      await onScreen(page, "me@host ~/persona $");
      const toast = page.getByText(new RegExp(`^Pasted into .+ on ${SERVER}\\. ${phone ? "Tap ⏎" : "Press Enter"} to run it\\.$`));
      await toast.first().waitFor({ timeout: 15000 });
      await onScreen(page, "gzip \"$f\"");
      const state = await mock("/mock/home_terminal");
      assert.deepEqual(state.requests, [{ machine: "server", home: true, reuse: false, cwd: "/home/me/persona" }], "one new tab, in the Agent's folder");
      const pasted = await typedInto("pane:w9:p1", mark);
      assert.equal(pasted, `\x1b[200~${LOOP.replaceAll("\n", "\r")}\x1b[201~`, "one bracketed paste, no CR after it");
      assert.deepEqual(state.ran, [], "nothing ran");
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      await shot(page, `${tag}-shell-toast`);

      // ── Persona's chat: the shell used last, no new tab, no CR ──
      await chat(page, PERSONA, { offered: true });
      await press(page, phone, block(page, "npm install").getByRole("button", { name: PUT }));
      await page.waitForURL(`**${SHELL}`, { timeout: 15000 });
      await toast.first().waitFor({ timeout: 15000 });
      await onScreen(page, "me@host ~/persona $ npm install"); // a page loaded afresh draws the shell afresh
      const after = await mock("/mock/home_terminal");
      assert.equal(after.requests.length, 1, "no new tab asked for");
      const typed = (await typedInto("pane:w9:p1", mark)).slice(pasted.length);
      assert.equal(typed, "npm install", "the command as it is, without a CR");
      assert.deepEqual(after.ran, [], "nothing ran");

      if (first) {
        // ── the console block: its prompts and its output are not typed ──
        await chat(page, PERSONA, { offered: true });
        const before = (await typedInto("pane:w9:p1", mark)).length;
        await press(page, phone, block(page, "$ cd docs").getByRole("button", { name: PUT }));
        await page.waitForURL(`**${SHELL}`, { timeout: 15000 });
        await toast.first().waitFor({ timeout: 15000 });
        await onScreen(page, "npm run dev");
        assert.equal((await typedInto("pane:w9:p1", mark)).slice(before), "\x1b[200~cd docs\rnpm run dev\x1b[201~", "without the prompts or the output");
        assert.deepEqual((await mock("/mock/home_terminal")).ran, [], "nothing ran");

        // ── a reply still being written offers nothing until it is written ──
        // (Persona's chat folds the turn's earlier reply under its work line while it writes: only this block is judged)
        await chat(page, PERSONA, { offered: true });
        const streamed = "Here is the command to build it once:\n\n```bash\nnpm run build\n```\n\nIt";
        await mock(`/mock/say?preset=put_in_terminal&stream=1&steps=2&ms=100&upto=${streamed.length}`);
        const building = block(page, "npm run build");
        await building.waitFor({ timeout: 15000 });
        await page.getByText(/^It$/).waitFor({ timeout: 15000 }); // the words after the block: its fence is closed
        await settled(page);
        assert.equal(await building.locator("[data-put-in-terminal]").count(), 0, "nothing offered while it is written");
        await mock("/mock/say?preset=put_in_terminal&stream=1&steps=2&ms=100");
        await block(page, "npm run build").locator("[data-put-in-terminal]").waitFor({ timeout: 15000 });
      }

      // ── Settings › General › Agent preferences: the switch, and off it hides the button ──
      await page.goto(`${base}/settings?tab=general`);
      const toggle = page.getByRole("switch", { name: SWITCH });
      await toggle.waitFor({ timeout: 15000 });
      assert.equal(await toggle.getAttribute("aria-checked"), "true", "on by default");
      await toggle.evaluate((e) => e.scrollIntoView({ block: "center" }));
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      await shot(page, `${tag}-settings`);
      await press(page, phone, toggle);
      assert.equal(await toggle.getAttribute("aria-checked"), "false");
      await chat(page, AGENT, { offered: false });
      await page.locator("main [data-code-bar]").nth(3).waitFor({ timeout: 15000 });
      assert.equal(await page.locator("main [data-put-in-terminal]").count(), 0, "the switch off: no block offers it");

      assert.deepEqual(errors, []);
      results.push({ tag });
      console.log(`PASS ${tag}`);
      await ctx.close();
    }

    // ── a device without full access (a watch's token): never offered ──
    {
      const tag = "answer-device";
      await mock("/mock/reset");
      const ctx = await context(browser, { width: 1280, theme: "light" });
      const page = await ctx.newPage();
      current = page;
      await page.route("**/api/v1/auth/tokens", (route) => route.request().method() === "GET"
        ? route.fulfill({ contentType: "application/json", body: JSON.stringify({ tokens: [{ id: "dev_watch", role: "answer" }], current: "dev_watch" }) })
        : route.fallback());
      const asked = page.waitForResponse((r) => r.url().endsWith("/api/v1/auth/tokens"), { timeout: 15000 });
      await chat(page, AGENT, { offered: false });
      await asked;
      await page.locator("main [data-code-bar]").nth(3).waitFor({ timeout: 15000 });
      await settled(page);
      assert.equal(await page.locator("main [data-put-in-terminal]").count(), 0, "a device without full access: no block offers it");
      results.push({ tag });
      console.log(`PASS ${tag}`);
      await ctx.close();
    }
  }
} catch (e) {
  await current?.screenshot({ path: join(shots, `failure-${mode}.png`) }).catch(() => {});
  throw e;
} finally {
  await browser.close();
  clearTimeout(watchdog);
}
writeFileSync(join(shots, `results-${mode}.json`), JSON.stringify(results, null, 2) + "\n");
console.log(`ok ${results.length} runs`);
