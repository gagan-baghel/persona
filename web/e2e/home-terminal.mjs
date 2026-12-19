// Acceptance for the Terminal page (/shell, #24421; docs/web/web.md "Terminal"): a shell on your computer in its home
// space (My terminals), back where you left it, against the Python mock hub (scripts/mock/home_terminal_mock.py).
//
//   MOCK_TERMINAL_STREAM=1 MOCK_TERMINAL_CONTROL=1 MOCK_TERMINAL_PANES=1 MOCK_HOME_TERMINAL=1 PORT=<hub port> \
//     python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:<hub port> npx vite --port <web port> --strictPort &)
//   node web/e2e/home-terminal.mjs http://127.0.0.1:<web port> --hub http://127.0.0.1:<hub port> --shots <dir>
//
// With MOCK_HOME_TERMINAL=1, at 1280 × 800 and 390 × 844 (touch), light and dark, default and large text: the sidebar's
// Terminal row (the phone: Terminal in Agents +, its header left as it was) opens a shell on the only computer that can
// keep one, with the prompt in the home folder; what is typed reaches it; "+" opens a second tab and the strip lists
// both; a tab of the strip opens it; /shell after a reload opens the last one again without asking the hub for a shell;
// the computer switcher lists the others with why they cannot be picked; a computer that cannot open terminals and an
// offline one say so instead of moving to another; nothing scrolls sideways. On the desktop also ⌥⌘` / Ctrl+Alt+` and
// ⌘K (the Terminal place, and "Open terminal on <computer>" once something is typed, for no computer that cannot keep
// terminals), and the sidebar's opt-in shell listing with its My terminals group. A phone on its side (844 × 390) has
// the computer, the tabs and "+" in the header. A "+" that fails is said over the shell it was asked from, goes with
// another tab, and its Retry asks for a new tab again; one that fails where a closed terminal was is said there too.
// A computer's page, at 1280 × 800 and 390 × 844, light and dark: its Terminal button opens the Terminal page on a
// computer that keeps My terminals; on one that cannot (no terminal host here, an older node in node_old) it is the
// Shells button as before, opening that computer's shells. The sidebar's shell listing at both sizes, light and dark,
// with an Agent started in the home space: one My terminals group holding the Agent and the shell, herdr's own "~"
// workspace an ordinary one of its own, the node's label for the home space never drawn, and the shell on screen lit
// as the open row.
// --mode old (MOCK_HOME_TERMINAL=old: a hub from before it): no Terminal row, and /shell says to update the hub.
// --mode node_old (older nodes): /shell says to update Persona on the computer, with its page; the computer's page has
// the Shells button.
// --mode paged (MOCK_HOME_TERMINAL=1 with MOCK_SESSIONS_LIST=1 MOCK_SESSIONS_CATALOG=1 MOCK_MANAGERS=1: a current hub's
// paged Agents list, whose By space is the hub's catalog, which names a space by its node's label and marks the home
// space role "home";
// the run clears the mock's pins, which would keep the sidebar on its complete list): at 1280 × 800 and 390 × 844, light
// and dark, the sidebar By space with an Agent in the home space has one My terminals group and herdr's "~" a group of
// its own, the node's label never drawn.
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
  console.error("usage: node web/e2e/home-terminal.mjs <loopback web URL> --hub <loopback mock hub URL> --shots <dir> [--mode 1|old|node_old|paged]");
  process.exit(2);
}
mkdirSync(shots, { recursive: true });
const watchdog = setTimeout(() => { console.error("TIMEOUT home terminal acceptance (300s)"); process.exit(124); }, 300_000);

const SERVER = "服务器"; // the mock's computers (scripts/mock/mock_hub.py MACHINES): the one with a terminal host
const STUDIO = "Mac Studio"; // online, no terminal host
const NAS = "NAS"; // offline
const FIRST = "/shell/server/pane%3Aw9%3Ap1";
const SECOND = "/shell/server/pane%3Aw9%3Ap2";
const THIRD = "/shell/server/pane%3Aw9%3Ap3";
const PANES = "**/api/v1/machines/server/panes";
const LABEL = "Persona ~/"; // the node's label for the home space (scripts/mock/home_terminal_mock.py): never drawn
/** The hub fails every request for a shell (page.route): a "+" or Retry that does not reach the mock. */
const failing = (route) => route.request().method() === "POST"
  ? route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "the computer did not answer" }) })
  : route.fallback();

const mock = async (path) => {
  const res = await fetch(`${hub}${path}`, { signal: AbortSignal.timeout(5000) });
  return res.json();
};
const homeRequests = async () => (await mock("/mock/home_terminal")).requests ?? [];
/** The mock pins a space by default, which keeps the sidebar on its complete list (web/e2e/agents-paged-groupings.mjs). */
const unpin = () => fetch(`${hub}/api/v1/pins`, { method: "PUT", headers: { Authorization: "Bearer mock", "Content-Type": "application/json" },
  body: JSON.stringify({ spaces: [], sessions: [] }), signal: AbortSignal.timeout(5000) });
const terminalText = (page) => page.evaluate(() => [...document.querySelectorAll("[data-shell-page] .xterm-rows")].map((e) => e.textContent).join("\n"));
const sideways = (page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
// the animations that end (a menu opening, a fade); a spinner or a caret's blink runs on
const settled = (page) => page.evaluate(() => Promise.all(document.getAnimations()
  .filter((a) => Number.isFinite(a.effect?.getComputedTiming().endTime ?? Infinity))
  .map((a) => a.finished.catch(() => {}))));
/** The app's own face (Inter) is in: a context's first page draws its words in a fallback face until the app adds it. */
const fontsIn = (page) => page.waitForFunction(() => document.fonts.status === "loaded"
  && [...document.fonts].some((f) => f.family.replace(/["']/g, "") === "Inter" && f.status === "loaded"), undefined, { timeout: 15000 });

async function shot(page, name) {
  await fontsIn(page);
  await settled(page);
  await page.screenshot({ path: join(shots, `${name}.png`) });
}

/** The home prompt is on screen in the Terminal page's shell. */
async function prompt(page) {
  await page.waitForFunction(() => [...document.querySelectorAll("[data-shell-page] .xterm-rows")].some((e) => e.textContent.includes("me@host ~ $")),
    undefined, { timeout: 15000 });
}

async function context(browser, { width, height, theme, large, extra = {} }) {
  const phone = width === 390 || height === 390;
  const ctx = await browser.newContext({ viewport: { width, height: height ?? (phone ? 844 : 800) }, isMobile: phone, hasTouch: phone,
    colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block" });
  await ctx.addInitScript(({ theme, large, extra }) => {
    if (sessionStorage.getItem("home-terminal-seeded")) return; // a reload keeps what the page wrote
    sessionStorage.setItem("home-terminal-seeded", "1");
    // This check reads xterm's DOM rows.
    localStorage.setItem("persona.terminal.webgl", "0");
    localStorage.setItem("persona.token", "mock");
    localStorage.setItem("persona.language", "en");
    localStorage.setItem("persona.theme", theme);
    localStorage.setItem("persona.terminal.defaultMode", "pane");
    if (large) localStorage.setItem("persona.text-size", "large");
    for (const [k, v] of Object.entries(extra)) localStorage.setItem(k, v);
  }, { theme, large, extra });
  return ctx;
}

/** A computer's page: its button for terminals, clicked, goes where it should; at 1280 × 800 and 390 × 844, light and dark. */
async function machinePage(browser, { mid, name, target, label }) {
  for (const width of [1280, 390]) for (const theme of ["light", "dark"]) {
    const tag = `${mode}-${width}-${theme}-machine-${mid}`;
    const ctx = await context(browser, { width, theme, large: false });
    const page = await ctx.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    const read = page.waitForResponse((r) => r.url().endsWith(`/api/v1/machines/${mid}/panes`), { timeout: 15000 });
    await page.goto(`${base}/machines/${mid}`);
    await page.locator("main").getByText(name, { exact: true }).filter({ visible: true }).first().waitFor({ timeout: 15000 });
    // the computer's own buttons, beside New agent (its folders' rows have Shells buttons of their own)
    const own = page.locator("main").getByRole("button", { name: "New agent", exact: true }).filter({ visible: true }).first().locator("xpath=..");
    const button = own.getByRole("button", { name: label, exact: true });
    await button.waitFor({ timeout: 15000 });
    // the other one is never drawn beside it, once the computer's listing is read
    await read;
    await settled(page);
    const other = label === "Terminal" ? "Shells" : "Terminal";
    assert.equal(await own.getByRole("button", { name: other, exact: true }).count(), 0, `no ${other} button on ${name}'s page`);
    assert.equal(await own.getByRole("button", { name: label, exact: true }).count(), 1, `one ${label} button on ${name}'s page`);
    assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
    await button.scrollIntoViewIfNeeded();
    await shot(page, tag);
    await button.click();
    await page.waitForURL(target, { timeout: 15000 });
    assert.deepEqual(errors, []);
    results.push({ tag, url: page.url().slice(base.length) });
    console.log(`PASS ${tag}`);
    await ctx.close();
  }
}

const results = [];
const browser = await chromium.launch();
try {
  await mock("/mock/reset");
  await mock("/mock/terminal_node?state=back&machine=server");

  if (mode === "paged") {
    // ── the paged list's By space: the catalog names the home space by the node's label, with role "home"; the page says
    // My terminals ──
    for (const width of [1280, 390]) for (const theme of ["light", "dark"]) {
      const tag = `paged-${width}-${theme}-sidebar-by-space`;
      await mock("/mock/reset");
      await unpin();
      const ctx = await context(browser, { width, theme, large: false, extra: { "persona.agentGrouping": "space" } });
      const page = await ctx.newPage();
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      // the catalog's mock adds a Windows PC that can keep terminals too: the address names the computer
      await page.goto(`${base}/shell/server`);
      await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      await prompt(page);
      await mock("/mock/home_terminal?agent=server");
      await page.reload();
      await prompt(page);
      if (width === 390) await page.getByRole("button", { name: "Sidebar", exact: true }).click();
      const aside = page.locator("aside");
      // the paged list's sections (the hub's catalog), not the complete list
      await aside.locator('[data-session-groups="group"]').first().waitFor({ state: "attached", timeout: 15000 });
      const heading = aside.getByText("My terminals", { exact: true });
      await heading.first().waitFor({ timeout: 15000 });
      await aside.getByText("~", { exact: true }).first().waitFor({ timeout: 15000 });
      assert.equal(await heading.count(), 1, "one My terminals group");
      assert.equal(await aside.getByText("~", { exact: true }).count(), 1, "herdr's own \"~\" workspace, once");
      assert.equal(await aside.getByText(LABEL).count(), 0, "the node's label for the home space is never drawn");
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      await heading.first().evaluate((e) => e.scrollIntoView({ block: "center" }));
      await shot(page, tag);
      assert.deepEqual(errors, []);
      results.push({ tag });
      console.log(`PASS ${tag}`);
      await ctx.close();
    }
  } else if (mode === "old" || mode === "node_old") {
    for (const width of [1280, 390]) {
      const tag = `${mode}-${width}`;
      const ctx = await context(browser, { width, theme: "light", large: false });
      const page = await ctx.newPage();
      await page.goto(`${base}/shell`);
      if (mode === "old") {
        await page.getByText("Update the Persona server to use Terminal").waitFor();
        assert.equal(await page.locator("[data-shell-bar], [data-shell-switcher]").count(), 0, "no computer to switch to");
        await shot(page, `${tag}-page`);
        await page.goto(`${base}/`);
        await page.getByRole("link", { name: "History", exact: true }).first().waitFor({ state: "attached" });
        assert.equal(await page.locator('a[href="/shell"]').count(), 0, "no Terminal row on a hub from before it");
      } else {
        await page.getByText(`Update Persona on ${SERVER}`).waitFor();
        await page.getByRole("button", { name: `Open ${SERVER}` }).waitFor();
        assert.equal((await homeRequests()).length, 0, "an older node is never asked for a shell");
      }
      await shot(page, `${tag}-state`);
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      results.push({ tag });
      console.log(`PASS ${tag}`);
      await ctx.close();
    }
    // an older node keeps no My terminals: its page has the Shells button, opening its shells as before
    if (mode === "node_old") {
      await machinePage(browser, { mid: "server", name: SERVER, label: "Shells", target: (u) => u.pathname === "/terminal" && u.searchParams.get("view") === "terminals" });
      assert.equal((await homeRequests()).length, 0, "an older node is never asked for a shell");
    }
  } else {
    const runs = [];
    for (const width of [1280, 390]) for (const theme of ["light", "dark"]) for (const large of [false, true]) runs.push({ width, theme, large });
    for (const run of runs) {
      const { width, theme, large } = run;
      const desktop = width === 1280;
      const tag = `${width}-${theme}-${large ? "large" : "default"}`;
      await mock("/mock/reset");
      const ctx = await context(browser, run);
      const page = await ctx.newPage();
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));

      // ── open it: the sidebar's row on a desktop, Terminal in Agents + on a phone ──
      if (desktop) {
        await page.goto(`${base}/`);
        const row = page.locator('a[href="/shell"]').first();
        await row.waitFor();
        await row.click();
      } else {
        await page.goto(`${base}/agents`);
        const add = page.locator("header").getByRole("button", { name: "New agent" });
        await add.waitFor();
        await fontsIn(page);
        await settled(page);
        // the header's switch keeps its words whole at the default text size (large text truncates it without this page too)
        if (!large) {
          const clipped = await page.locator("header [data-switch-label]").evaluateAll((els) => els.filter((e) => e.scrollWidth > e.clientWidth).map((e) => e.textContent));
          assert.deepEqual(clipped, [], "the Assistant | Agents switch reads in full");
        }
        await shot(page, `${tag}-agents-header`);
        await add.click();
        await page.getByRole("menuitem", { name: "Terminal", exact: true }).click();
      }
      await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      await prompt(page);
      assert.deepEqual((await homeRequests()).map((r) => [r.machine, r.home, r.reuse]), [["server", true, true]]);
      await shot(page, `${tag}-opened`);

      // what is typed reaches the shell
      await page.locator("[data-shell-page] textarea.xterm-helper-textarea").first().focus();
      await page.keyboard.type("ls");
      await page.waitForFunction(() => [...document.querySelectorAll("[data-shell-page] .xterm-rows")].some((e) => /~ \$ ls\s*$/m.test(e.textContent)),
        undefined, { timeout: 10000 });
      const typed = (await mock("/mock/terminal_input")).input.filter((m) => m.session_id === "pane:w9:p1" && m.text).map((m) => m.text).join("");
      assert.ok(typed.endsWith("ls"), `typed ${JSON.stringify(typed)}`);

      // ── "+": a second tab, listed in the strip ──
      const strip = page.getByRole("navigation", { name: "My terminals" });
      await page.getByRole("button", { name: "New terminal" }).click();
      await page.waitForURL(`**${SECOND}`);
      await prompt(page);
      await strip.getByRole("link").nth(1).waitFor();
      assert.deepEqual(await strip.getByRole("link").evaluateAll((els) => els.map((e) => e.textContent)), ["1shell", "2shell"]);
      assert.equal(await strip.getByRole("link", { name: /2/ }).getAttribute("aria-current"), "page");
      await shot(page, `${tag}-two-tabs`);

      // a tab of the strip opens it, in place
      await strip.getByRole("link").first().click();
      await page.waitForURL(`**${FIRST}`);
      await prompt(page);

      // ── back where you left it: /shell after a reload opens the last one, without asking the hub ──
      const asked = (await homeRequests()).length;
      await page.goto(`${base}/shell`);
      await page.waitForURL(`**${FIRST}`);
      await prompt(page);
      assert.equal((await homeRequests()).length, asked, "a remembered shell is opened, not asked for");

      // ── the switcher: the others listed, not picked, with why ──
      const switcher = page.locator(desktop ? "[data-shell-header] [data-shell-switcher]" : "[data-shell-bar] [data-shell-switcher]");
      await switcher.click();
      await page.getByRole("menuitemradio", { name: new RegExp(SERVER) }).waitFor();
      const menuText = await page.locator('[role="menu"]:has([role="menuitemradio"])').textContent();
      for (const words of [SERVER, STUDIO, "Can't open terminals", NAS, "Offline"]) assert.ok(menuText.includes(words), `${words} in the switcher`);
      await shot(page, `${tag}-switcher`);
      await page.keyboard.press("Escape");
      // a phone's sheet takes its history entry back off a tick after it closes (lib/back-close.ts): let that land
      // before the next address, or the Back cancels it
      await page.waitForFunction(() => !history.state?.personaOverlay);

      // ── a computer that cannot open terminals, and an offline one: said, never another computer instead ──
      await page.goto(`${base}/shell/studio`);
      await page.getByText(`${STUDIO} can't open terminals`).waitFor();
      await shot(page, `${tag}-no-terminal`);
      await page.goto(`${base}/shell/nas`);
      await page.getByText(`${NAS} is offline`).waitFor();
      await mock("/mock/terminal_node?state=gone&machine=server");
      await page.goto(`${base}/shell`);
      await page.getByText(`${SERVER} is offline`).waitFor();
      assert.ok(!page.url().includes("/shell/"), "an offline last computer is said, not swapped for another");
      await shot(page, `${tag}-offline`);
      await mock("/mock/terminal_node?state=back&machine=server");
      await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      await prompt(page);
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");

      if (desktop) {
        // ── the shortcut: Ctrl+Alt+` here (⌥⌘` on a Mac) ──
        await page.goto(`${base}/`);
        await page.locator('a[href="/shell"]').first().waitFor();
        await page.keyboard.press("Control+Alt+Backquote");
        await page.waitForURL(`**${FIRST}`);
        await prompt(page);

        // ── ⌘K: the Terminal place, and a computer's row once something is typed ──
        await page.goto(`${base}/`);
        await page.locator('a[href="/shell"]').first().waitFor();
        await page.keyboard.press("Control+k");
        const field = page.getByRole("combobox").first();
        await field.waitFor();
        await page.keyboard.type("terminal");
        await page.getByRole("option", { name: /^Terminal\b/ }).first().waitFor();
        await page.getByRole("option", { name: new RegExp(`Open terminal on ${SERVER}`) }).first().waitFor();
        // a computer whose terminals it read and that cannot keep them is not offered (the switcher says why)
        assert.equal(await page.getByRole("option", { name: new RegExp(`Open terminal on ${STUDIO}`) }).count(), 0, `no row for ${STUDIO}`);
        await shot(page, `${tag}-palette`);
        await page.getByRole("option", { name: new RegExp(`Open terminal on ${SERVER}`) }).first().click();
        await page.waitForURL(`**${FIRST}`);
        await prompt(page);
        await page.keyboard.press("Control+k");
        await field.waitFor();
        assert.equal(await page.getByRole("option", { name: /Open terminal on/ }).count(), 0, "a computer's row waits for something typed");
        await page.keyboard.press("Escape");
      }

      assert.deepEqual(errors, []);
      results.push({ tag, requests: await homeRequests() });
      console.log(`PASS ${tag}`);
      await ctx.close();
    }

    // ── a phone on its side: no bottom bar, the computer, the tabs and "+" in the header, and they work ──
    {
      await mock("/mock/reset");
      const ctx = await context(browser, { width: 844, height: 390, theme: "light", large: false });
      const page = await ctx.newPage();
      await page.goto(`${base}/shell`);
      await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      await prompt(page);
      const header = page.locator("[data-shell-header]");
      assert.equal(await page.locator("[data-shell-bar]").count(), 0, "no bottom bar on a phone on its side");
      await header.locator("[data-shell-switcher]").waitFor();
      await header.getByRole("navigation", { name: "My terminals" }).waitFor();
      await header.getByRole("button", { name: "New terminal" }).click();
      await page.waitForURL(`**${SECOND}`);
      await prompt(page);
      assert.equal(await header.getByRole("navigation", { name: "My terminals" }).getByRole("link").count(), 2);
      await header.locator("[data-shell-switcher]").click();
      await page.getByRole("menuitemradio", { name: new RegExp(SERVER) }).waitFor();
      await shot(page, "844x390-landscape-switcher");
      await page.keyboard.press("Escape");
      await page.waitForFunction(() => !history.state?.personaOverlay);
      await shot(page, "844x390-landscape");
      assert.ok(await sideways(page) <= 0, "nothing scrolls sideways");
      results.push({ tag: "landscape-844x390" });
      console.log("PASS landscape-844x390");
      await ctx.close();
    }

    // ── a "+" that fails: said over its shell, gone with another tab, Retry asks for a new tab; and where a closed one was ──
    {
      await mock("/mock/reset");
      const ctx = await context(browser, { width: 1280, theme: "light", large: false });
      const page = await ctx.newPage();
      await page.goto(`${base}/shell`);
      await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      await prompt(page);
      const strip = page.getByRole("navigation", { name: "My terminals" });
      const plus = page.locator("[data-shell-header]").getByRole("button", { name: "New terminal" });
      await plus.click();
      await page.waitForURL(`**${SECOND}`);
      await prompt(page);
      const notice = page.locator("[data-shell-page] > [role=alert]");
      await page.route(PANES, failing);
      await plus.click();
      await notice.getByText(/Couldn't open a shell/).waitFor();
      await shot(page, "1280-plus-failed");
      await strip.getByRole("link").first().click();
      await page.waitForURL(`**${FIRST}`);
      await notice.waitFor({ state: "detached" });
      await plus.click();
      await notice.waitFor();
      await page.unroute(PANES, failing);
      await notice.getByRole("button", { name: "Retry" }).click();
      await page.waitForURL(`**${THIRD}`);
      await prompt(page);
      assert.deepEqual((await homeRequests()).map((r) => r.reuse), [true, false, false], "Retry asked for a new tab again");
      assert.equal(await strip.getByRole("link").count(), 3);
      assert.equal(await notice.count(), 0);

      // where a closed terminal was: the failure is said there, and its Retry opens a new one
      await mock("/mock/reset");
      await page.goto(`${base}/shell/server/pane%3Aw9%3Ap7`);
      await page.getByText("This terminal was closed").waitFor({ timeout: 15000 });
      await page.route(PANES, failing);
      await page.locator("[data-shell-page] > div").getByRole("button", { name: "New terminal" }).click();
      await page.getByText(`Couldn't open a shell on ${SERVER}`).waitFor();
      await shot(page, "1280-closed-failed");
      await page.unroute(PANES, failing);
      await page.getByRole("button", { name: "Retry" }).click();
      await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      await prompt(page);
      assert.deepEqual((await homeRequests()).map((r) => r.reuse), [false], "a new one, asked once it reached the hub");
      results.push({ tag: "plus-failed" });
      console.log("PASS plus-failed");
      await ctx.close();
    }

    // ── a computer's page: the Terminal page where it keeps My terminals, its shells as before where it cannot ──
    await mock("/mock/reset");
    await machinePage(browser, { mid: "server", name: SERVER, label: "Terminal", target: (u) => u.pathname.startsWith("/shell/server") });
    await machinePage(browser, { mid: "studio", name: STUDIO, label: "Shells", target: (u) => u.pathname === "/terminal" && u.searchParams.get("view") === "terminals" });

    // ── the sidebar's opt-in shell listing: My terminals holds the shell and an Agent started there; "~" is ordinary ──
    for (const width of [1280, 390]) for (const theme of ["light", "dark"]) {
      const tag = `${width}-${theme}-sidebar-my-terminals`;
      await mock("/mock/reset");
      const ctx = await context(browser, { width, theme, large: false,
        extra: { "sidebar.terminals": "1", "persona.agentGrouping": "machine" } });
      const page = await ctx.newPage();
      const errors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      await page.goto(`${base}/shell`);
      await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      await prompt(page);
      // an Agent started in a tab of the home space: the hub lists its session with space_role "home"
      await mock("/mock/home_terminal?agent=server");
      await page.reload();
      await prompt(page);
      if (width === 390) await page.getByRole("button", { name: "Sidebar", exact: true }).click();
      const aside = page.locator("aside");
      const row = aside.locator(`a[href="${FIRST}"]`).first();
      await row.waitFor({ timeout: 15000 });
      // both Agents are idle: the one in My terminals folds into its group's "1 more idle" (the group, holding a shell,
      // never folds), the one in herdr's own "~" into Idle spaces, as any idle space does; open both
      await aside.locator("button[aria-expanded]", { hasText: "1 more idle" }).first().click();
      await aside.getByText("Tidy the dotfiles", { exact: true }).first().waitFor({ timeout: 15000 });
      await aside.locator("button[aria-expanded]", { hasText: /^Idle spaces 1/ }).first().click();
      await aside.getByText("Check the backup script", { exact: true }).first().waitFor();
      // one My terminals group, holding the Agent and the shell; herdr's own "~" a group of its own; the label never drawn
      assert.equal(await aside.getByText("My terminals", { exact: true }).count(), 1, "one My terminals group");
      assert.equal(await aside.getByText("~", { exact: true }).count(), 1, "herdr's own \"~\" workspace, once");
      assert.equal(await aside.getByText(LABEL).count(), 0, "the node's label for the home space is never drawn");
      const together = await page.evaluate((first) => {
        const aside = document.querySelector("aside");
        const leaf = (text) => [...aside.querySelectorAll("span")].find((e) => e.children.length === 0 && e.textContent === text);
        const heading = leaf("My terminals"), agent = leaf("Tidy the dotfiles"), tilde = leaf("~"), other = leaf("Check the backup script");
        const shell = aside.querySelector(`a[href="${first}"]`);
        let group = heading.parentElement;
        while (group && !group.contains(shell)) group = group.parentElement;
        return { agent: !!group?.contains(agent), tilde: !!group?.contains(tilde), other: !!group?.contains(other) };
      }, FIRST);
      assert.deepEqual(together, { agent: true, tilde: false, other: false }, "the Agent and the shell in one group, \"~\" apart");
      // the shell on screen is the open row
      assert.equal(await row.getAttribute("aria-current"), "page", "the shell on screen is lit as the open row");
      // the sidebar keeps its active row in view; bring the group out from under the Agents header
      await row.evaluate((e) => e.scrollIntoView({ block: "center" }));
      await shot(page, tag);
      if (width === 1280 && theme === "light") {
        // the old address of a shell of My terminals goes to the Terminal page, in place
        await page.goto(`${base}/terminal/server/pane%3Aw9%3Ap1`);
        await page.waitForURL(`**${FIRST}`, { timeout: 15000 });
      }
      assert.deepEqual(errors, []);
      results.push({ tag });
      console.log(`PASS ${tag}`);
      await ctx.close();
    }
  }
} finally {
  await browser.close();
  clearTimeout(watchdog);
}
writeFileSync(join(shots, `results-${mode}.json`), JSON.stringify(results, null, 2) + "\n");
console.log(`ok ${results.length} runs`);
