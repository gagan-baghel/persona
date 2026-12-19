// Real terminal panel with synthetic HTTP/WebSocket traffic: no user's hub, node or Orca is contacted (#19343).
// node web/e2e/orca-terminal-typing.mjs <loopback web origin> <artifacts> [Chromium executable]
// An Orca terminal the hub cannot stream. On a phone (390 wide, touch) the panel asks for the fit, shows Control (type)
// with the phone's grid, reads the screen at that size and types through POST …/keys; Watch and leaving the panel give
// the size back; taken back at the computer it says so and Take control fits it again. On a desktop (1440 wide) it never
// asks for the fit and types at the computer's size. Light and dark, and the phone at the largest text size. A
// 180-second watchdog bounds the run.
import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const [web, output, executable] = process.argv.slice(2);
assert(/^http:\/\/(?:127\.0\.0\.1|localhost):\d+$/.test(web ?? "") && output,
  "Provide an owned loopback web origin and an artifact directory");
mkdirSync(output, { recursive: true });
const watchdog = setTimeout(() => { console.error("TIMEOUT Orca terminal typing browser verification (180s)"); process.exit(124); }, 180_000);
const browser = await chromium.launch(executable ? { executablePath: executable } : {});
const results = [];
const E = "\x1b[";

/** Waits for something the synthetic hub saw (its state is here, not in the page). */
async function until(check, what, ms = 5000) {
  const end = Date.now() + ms;
  while (!check()) {
    if (Date.now() > end) throw new Error(`Timed out waiting: ${what}`);
    await new Promise((r) => setTimeout(r, 50));
  }
}

/** A made-up Claude Code screen at `cols` × `rows`, what was typed in its box. */
function screen(cols, rows, typed, said) {
  const box = "─".repeat(Math.max(4, cols - 2));
  const fit = (s) => (s.length > cols ? s.slice(0, cols) : s);
  const top = [
    `${E}38;5;209m✻${E}0m ${E}1mWelcome to Claude Code${E}0m`,
    "",
    fit(`${E}1m> ${E}0mPlan a weekend trip: two days, trains only`),
    "",
    fit("⏺ I'll start with the train times and two places to stay."),
    "",
    ...said.flatMap((line) => [fit(`${E}1m> ${E}0m${line}`), fit(`⏺ ${E}32mNoted:${E}0m ${line}`), ""]),
  ];
  const bottom = [`${E}2m╭${box}╮${E}0m`, `${E}2m│${E}0m > ${fit(typed).padEnd(cols - 5)}${E}2m│${E}0m`, `${E}2m╰${box}╯${E}0m`,
    `  ${E}38;5;141m⏵⏵ accept edits on${E}0m`];
  const body = top.slice(Math.max(0, top.length - (rows - bottom.length)));
  while (body.length + bottom.length < rows) body.push("");
  return [...body, ...bottom].join("\r\n");
}

try {
  const runs = [[390, "light", false], [390, "dark", false], [1440, "light", false], [1440, "dark", false], [390, "light", true]];
  for (const [width, theme, large] of runs) {
    const tag = `${width}-${theme}${large ? "-large" : ""}`;
    const phone = width === 390;
    const context = await browser.newContext({ viewport: { width, height: phone ? 844 : 900 }, isMobile: phone, hasTouch: phone,
      colorScheme: theme, reducedMotion: "reduce", serviceWorkers: "block" });
    await context.addInitScript(({ theme, large }) => {
      // This check reads xterm's DOM rows.
      localStorage.setItem("persona.terminal.webgl", "0");
      localStorage.setItem("persona.token", "synthetic-orca-terminal-token");
      localStorage.setItem("persona.language", "en");
      localStorage.setItem("persona.theme", theme);
      localStorage.setItem("persona.terminal.defaultMode", "pane");
      if (large) localStorage.setItem("persona.text-size", "large");
    }, { theme, large });
    const machine = { id: "example-computer", name: "Example computer", online: true, engine: "orca" };
    const session = { machine_id: machine.id, session_id: "orca-agent", title: "Plan the weekend trip", cwd: "/projects/trip",
      pane_id: "orca:tab-1:leaf-1", host: "orca", space_kind: "orca", state: "idle", status: "idle", agent: "claude" };
    const state = { fit: null, typed: "", said: [], keys: [], screens: [], ws: [], socket: null };
    const errors = [];
    await context.route("**/*", async (route) => {
      const request = route.request(), url = new URL(request.url());
      if (url.origin !== web) return route.abort();
      if (!url.pathname.startsWith("/api/")) return route.continue();
      const path = url.pathname.replace(/^\/api\/v1/, "");
      if (path === `/sessions/${machine.id}/${session.session_id}/screen`) {
        const rows = Number(url.searchParams.get("lines")) || 30;
        const cols = state.fit?.cols ?? 120; // fitted: the phone's width; else the computer's
        state.screens.push({ cols, rows });
        return route.fulfill({ json: { text: screen(cols, state.fit?.rows ?? rows, state.typed, state.said), status: "idle", refresh_ms: 250 } });
      }
      if (path === `/sessions/${machine.id}/${session.session_id}/screen/before`) {
        return route.fulfill({ json: { text: "", has_more: false } }); // nothing above the made-up screen
      }
      if (path === `/sessions/${machine.id}/${session.session_id}/keys` && request.method() === "POST") {
        const body = request.postDataJSON();
        state.keys.push(body);
        state.typed += body.text ?? "";
        for (const k of body.keys ?? []) {
          if (k === "backspace") state.typed = state.typed.slice(0, -1);
          if (k === "enter" && state.typed) { state.said.push(state.typed); state.typed = ""; }
        }
        return route.fulfill({ json: { ok: true } });
      }
      if (request.method() !== "GET") return route.fulfill({ status: 404, json: { error: "not in this check" } });
      const data = {
        "/machines": { machines: [machine] }, "/sessions": { sessions: [session] },
        [`/machines/${machine.id}/panes`]: { hosts: [] }, "/pins": { spaces: [], sessions: [] },
        "/mutes": { spaces: [], sessions: [] }, "/interactions": { interactions: [] },
        "/assistant": { machine_id: machine.id, conversations: [] }, "/todos": { todos: [] },
        "/agents/sessions": { sessions: [] }, "/managers": { managers: [], default_id: "" },
        "/extensions": { extensions: [] }, "/extensions/ui": { slots: [] },
      };
      return route.fulfill({ json: data[path] ?? {} });
    });
    await context.routeWebSocket("**/api/v1/ws**", (socket) => {
      state.socket = socket;
      socket.send(JSON.stringify({ type: "hello", server_version: "synthetic", protocol: 1, hub_name: "Example hub",
        features: ["terminal_stream", "terminal_control", "terminal_fit", "terminal_panes", "terminal_scroll", "terminal_click"] }));
      socket.onMessage((raw) => {
        const m = JSON.parse(String(raw));
        if (m.type === "app_ping") return socket.send(JSON.stringify({ type: "pong", id: m.id }));
        if (!String(m.type).startsWith("terminal")) return;
        state.ws.push(m);
        const ids = { machine_id: m.machine_id, session_id: m.session_id };
        if (m.type === "terminal_subscribe" && m.control && m.fit) {
          state.fit = { cols: m.control.cols, rows: m.control.rows }; // as the node answers: the size it gave
          socket.send(JSON.stringify({ type: "terminal_control", ...ids, state: "fitted", ...state.fit }));
        } else if (m.type === "terminal_subscribe") {
          state.fit = null; // a subscription without control gives the size back; one with control but no fit cannot drive it
          socket.send(JSON.stringify({ type: "terminal", ...ids, error: "unsupported: no terminal stream", unsupported: true }));
        } else if (m.type === "terminal_unsubscribe") state.fit = null;
        assert(m.type !== "terminal_input" || !m.text, "Nothing is typed into a stream that does not exist");
      });
    });
    const page = await context.newPage();
    page.setDefaultTimeout(12_000);
    page.on("pageerror", (error) => errors.push(String(error)));
    await page.goto(`${web}/terminal/${machine.id}/${session.session_id}`);
    assert.equal(await page.evaluate(() => matchMedia("(pointer: coarse)").matches), phone, "The pointer is a finger only on the phone");
    const control = page.getByRole("radio", { name: "Control (type)", exact: true });
    const watch = page.getByRole("radio", { name: "Watch", exact: true });
    const group = page.getByRole("radiogroup", { name: "Control or watch" });
    await control.waitFor();
    await page.waitForFunction(() => [...document.querySelectorAll(".xterm-rows")].some((e) => e.textContent.includes("Welcome to Claude Code")));
    const subscribes = () => state.ws.filter((m) => m.type === "terminal_subscribe");
    if (phone) {
      assert.equal(subscribes()[0]?.fit, true, "A touch device asks for the fit");
      await page.waitForFunction(() => document.querySelector('[role="radiogroup"][data-grid]'));
      const grid = await group.getAttribute("data-grid");
      assert.equal(grid, `${state.fit.cols}x${state.fit.rows}`, "Control (type) carries the phone's grid");
      assert.match(await control.getAttribute("title"), new RegExp(`${state.fit.cols} columns × ${state.fit.rows} rows`));
      await until(() => state.screens.some((s) => s.cols === state.fit.cols), "the screen read at the phone's size");
      // driving it so, no history above the screen (as driving a stream): the panel is the size the terminal was fitted to
      assert.equal(await page.getByText("Scroll up to load earlier output").count(), 0, "No history bar while fitted");
      // fitted at the panel's settled size (the key bar in place): nothing of it hangs below the panel
      const overflow = await page.evaluate(() => {
        const viewport = document.querySelector(".xterm")?.parentElement?.parentElement;
        return viewport ? viewport.scrollHeight - viewport.clientHeight : -1;
      });
      assert(overflow >= 0 && overflow <= 1, `The fitted terminal fits the panel (overflow ${overflow}px)`);
    } else {
      assert(subscribes().every((m) => !m.fit), "A desktop browser never asks for the fit");
      assert.equal(await group.getAttribute("data-grid"), null);
      assert.match(await control.getAttribute("title"), /keeps the computer's size/);
    }
    assert.equal(await control.getAttribute("aria-checked"), "true");
    for (const radio of [control, watch]) {
      const wraps = await radio.evaluate((el) => el.scrollWidth > el.clientWidth + 1 || el.getClientRects().length !== 1);
      assert.equal(wraps, false, "Button text never wraps");
    }
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: join(output, `${tag}-control.png`) });

    // Typing: through /keys, the screen read again at once so the echo shows.
    await page.locator("textarea.xterm-helper-textarea").first().focus();
    await page.keyboard.type("Pick Saturday trains");
    await page.keyboard.press("Enter");
    await page.waitForFunction(() => [...document.querySelectorAll(".xterm-rows")].some((e) => e.textContent.includes("Noted: Pick Saturday")));
    assert(state.keys.length >= 1, "Keys went through /keys");
    assert.equal(state.keys.map((k) => k.text).join(""), "Pick Saturday trains");
    assert.deepEqual(state.keys.flatMap((k) => k.keys), ["enter"]);
    if (phone) {
      const n = state.keys.length;
      await page.getByRole("toolbar", { name: "Key bar" }).getByRole("button", { name: "Esc", exact: true }).click();
      await until(() => state.keys.length > n, "the key bar's Esc through /keys");
      assert.deepEqual(state.keys.at(-1)?.keys, ["esc"], "The key bar goes through /keys too");
    }
    await page.screenshot({ path: join(output, `${tag}-typed.png`) });

    // Watch: nothing is typed, and (fitted) the hub hears a subscription without control, which gives the size back.
    const before = state.ws.length, keysBefore = state.keys.length;
    await watch.click();
    assert.equal(await watch.getAttribute("aria-checked"), "true");
    if (phone) {
      await until(() => state.ws.slice(before).some((m) => m.type === "terminal_subscribe"), "Watch's subscription");
      const sent = state.ws.slice(before).filter((m) => m.type === "terminal_subscribe");
      assert(sent.every((m) => !m.control), "Watch subscribes without control");
      assert.equal(state.fit, null);
    }
    await page.locator("textarea.xterm-helper-textarea").first().focus();
    await page.keyboard.type("x");
    await page.waitForTimeout(300);
    assert.equal(state.keys.length, keysBefore, "Watching types nothing");
    await page.screenshot({ path: join(output, `${tag}-watch.png`) });
    await control.click();

    if (phone) {
      await page.waitForFunction(() => document.querySelector('[role="radiogroup"][data-grid]'));
      assert.equal(subscribes().at(-1)?.fit, true, "Control fits it again");
      // Someone at the computer takes it back (Orca's restore): the hub says so, then reads it as a plain view.
      const ids = { machine_id: machine.id, session_id: session.session_id };
      state.fit = null;
      state.socket.send(JSON.stringify({ type: "terminal_control", ...ids, state: "taken", error: "Someone at the computer took this terminal back" }));
      state.socket.send(JSON.stringify({ type: "terminal", ...ids, error: "unsupported: no terminal stream", unsupported: true }));
      const takeBack = page.getByRole("button", { name: "Take control", exact: true });
      await takeBack.waitFor();
      await page.getByText("Someone at the computer took this terminal back").waitFor();
      const n = subscribes().length;
      await page.waitForTimeout(1500);
      assert.equal(subscribes().length, n, "Nothing fits it again on its own");
      await page.screenshot({ path: join(output, `${tag}-taken-back.png`) });
      await takeBack.click();
      assert.equal(subscribes().at(-1)?.fit, true);
      assert.equal(subscribes().at(-1)?.takeover, true, "Take control takes it over");
      await page.waitForFunction(() => document.querySelector('[role="radiogroup"][data-grid]'));
    }

    // Leaving the panel lets the terminal go.
    const left = state.ws.length;
    await page.evaluate(() => { history.pushState({}, "", "/agents"); dispatchEvent(new PopStateEvent("popstate")); });
    await page.waitForFunction(() => !document.querySelector(".xterm"));
    await until(() => state.ws.slice(left).some((m) => m.type === "terminal_unsubscribe"), "Leaving the panel unsubscribes");
    assert.deepEqual(errors, []);
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false, "No page overflow");
    results.push({ tag, passed: true, keys: state.keys.length, subscribes: subscribes().map((m) => ({ control: Boolean(m.control), fit: Boolean(m.fit), takeover: Boolean(m.takeover) })) });
    await context.close();
    console.log(`PASS Orca terminal typing ${tag}`);
  }
  writeFileSync(join(output, "results.json"), JSON.stringify(results, null, 2));
  console.log("PASS Orca terminal typing browser verification");
} finally {
  await browser.close();
  clearTimeout(watchdog);
}
