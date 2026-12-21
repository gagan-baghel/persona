// Run against Vite on loopback: node web/e2e/work-timeline-order.mjs <origin> <screenshot directory>
import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { join } from "node:path";
import { chromium } from "playwright-core";

const [address, output] = process.argv.slice(2);
const base = new URL(address);
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(base.hostname));
assert.ok(!base.username && !base.password && !base.search && !base.hash && base.pathname === "/");
await mkdir(output, { recursive: true });
const MID = "example-node", SID = "synthetic-timeline";
const machine = { id: MID, name: "Example computer", online: true };
const start = Date.now() - 71000;
const item = (seq, second, role, kind, extra) => ({ id: `item-${seq}#0`, seq, ts: new Date(start + second * 1000).toISOString(), role, kind, ...extra });
const prefix = [
  item(1, 0, "user", "text", { text: "Check this example." }),
  item(2, 2, "assistant", "text", { text: "A: I’ll inspect the file." }),
  item(3, 3, "assistant", "tool_use", { tool_name: "Bash", tool_use_id: "first", tool_input: { command: "echo first-check", description: "Run the first check" } }),
  item(4, 32, "user", "tool_result", { tool_use_id: "first", text: "ok" }),
  item(5, 33, "assistant", "text", { text: "B: I found the file. Now I’ll verify it." }),
  item(6, 34, "assistant", "tool_use", { tool_name: "Read", tool_use_id: "read", tool_input: { file_path: "src/example.ts" } }),
  item(7, 35, "user", "tool_result", { tool_use_id: "read", text: "export const ready = false;" }),
  item(8, 36, "assistant", "tool_use", { tool_name: "Grep", tool_use_id: "search", tool_input: { pattern: "ready", path: "src/example.ts" } }),
  item(9, 37, "user", "tool_result", { tool_use_id: "search", text: "1: export const ready = false;" }),
  item(10, 38, "assistant", "tool_use", { tool_name: "Edit", tool_use_id: "edit", tool_input: { file_path: "src/example.ts", old_string: "export const ready = false;", new_string: "export const ready = true;" } }),
  item(11, 68, "user", "tool_result", { tool_use_id: "edit", text: "updated" }),
  item(12, 69, "assistant", "tool_use", { tool_name: "Bash", tool_use_id: "later", tool_input: { command: "echo later-check", description: "Verify the example" } }),
];
const executablePath = process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE;
const browser = await chromium.launch(executablePath ? { executablePath } : { channel: "chrome" });
try {
  for (const theme of ["light", "dark"]) for (const textSize of ["standard", "large"]) for (const width of [1280, 390]) {
    let items = [...prefix], socket;
    const session = { machine_id: MID, session_id: SID, title: "Synthetic work timeline", agent: "codex", status: "working", state: "working", capabilities: { read: true, send: true } };
    const context = await browser.newContext({ viewport: { width, height: 1250 }, colorScheme: theme, serviceWorkers: "block" });
    await context.addInitScript(({ theme, textSize }) => {
      localStorage.setItem("persona.token", "synthetic-only");
      localStorage.setItem("persona.language", "en");
      localStorage.setItem("persona.theme", theme);
      localStorage.setItem("persona.text-size", textSize);
    }, { theme, textSize });
    await context.route(url => url.origin !== base.origin, route => route.abort("blockedbyclient"));
    await context.route(url => url.origin === base.origin && url.pathname.startsWith("/api/"), async route => {
      const request = route.request(), url = new URL(request.url());
      if (!["GET", "HEAD"].includes(request.method())) return route.fulfill({ json: { ok: true } });
      const path = url.pathname.replace(/^\/api\/v1/, "");
      if (path.endsWith("/items")) return route.fulfill({ json: {
        items: url.searchParams.has("after_seq") ? [] : items, has_more: false, history: "fixture", to_seq: items.at(-1).seq,
      } });
      const json = {
        "/sessions": { sessions: [session], total: 1, has_more: false }, [`/sessions/${MID}/${SID}/info`]: session,
        "/machines": { machines: [machine] }, "/assistant": { machine_id: MID, main: SID, conversations: [session] },
        "/interactions": { interactions: [] }, "/todos": { todos: [] }, "/mutes": { spaces: [], sessions: [], allowed: [] },
        "/pins": { spaces: [], sessions: [], sections: [] }, "/agents/sessions": { sessions: [] }, "/agents/prefs": {},
        "/managers": { managers: [], default_id: "" }, "/personas": { personas: [] }, "/assistant/personas": { personas: [] },
        "/workspaces": { workspaces: [] }, "/extensions": { extensions: [] },
      }[path] ?? {};
      return route.fulfill({ json });
    });
    await context.routeWebSocket("**/*", ws => {
      socket = ws;
      assert.equal(new URL(socket.url()).host, base.host);
      socket.send(JSON.stringify({ type: "hello", server_version: "mock", protocol: 1, features: [] }));
      socket.send(JSON.stringify({ type: "machines", machines: [machine] }));
      socket.send(JSON.stringify({ type: "sessions", machine_id: MID, sessions: [session] }));
      socket.onMessage(raw => { const event = JSON.parse(String(raw)); if (event.type === "app_ping") socket.send(JSON.stringify({ type: "pong", id: event.id })); });
    });
    const page = await context.newPage();
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    page.setDefaultTimeout(12000);
    page.setDefaultNavigationTimeout(60000);
    const url = new URL(`/s/${MID}/${SID}`, base).href;
    await page.goto(url);
    const count = async text => page.locator("[data-segment]").getByText(text, { exact: true }).count();
    const b = "B: I found the file. Now I’ll verify it.";
    const d = "D: The checks are passing.";
    const final = "Final: The example is verified.";
    for (const state of ["live", "streaming", "persisted", "completed", "reloaded", "interrupted"]) {
      if (state === "streaming") {
        socket.send(JSON.stringify({ type: "delta", machine_id: MID, session_id: SID, text: d }));
      } else if (state === "persisted" || state === "completed") {
        const next = state === "persisted" ? item(13, 75, "assistant", "text", { text: d }) : item(14, 80, "assistant", "text", { text: final });
        items.push(next);
        socket.send(JSON.stringify({ type: "items", machine_id: MID, session_id: SID, items: [next] }));
        if (state === "completed") {
          session.status = session.state = "idle";
          socket.send(JSON.stringify({ type: "sessions", machine_id: MID, sessions: [session] }));
        }
      } else if (state === "reloaded" || state === "interrupted") {
        if (state === "interrupted") items = [...prefix, item(13, 75, "assistant", "notice", { text: "Interrupted" })];
        await page.reload();
      }
      const group = page.locator("[data-work-group]").first();
      const turn = page.locator("[data-segment]").filter({ has: group });
      const slot = turn.locator("[data-latest-text]");
      const interleaved = ["live", "interrupted"].includes(state);
      const trailingLive = ["streaming", "persisted"].includes(state);
      const current = interleaved ? b : trailingLive ? d : final;
      if (state === "streaming") await slot.getByText(current, { exact: true }).waitFor();
      else await turn.getByText(current, { exact: true }).waitFor(state === "live" ? { timeout: 60000 } : undefined);
      if (interleaved) {
        await slot.getByText(current, { exact: true }).waitFor();
        assert.equal(await count(current), 1, `${state}: collapsed preview appears once`);
        await turn.screenshot({ path: join(output, `${state}-collapsed-${theme}-${textSize}-${width}.png`) });
      }
      const button = group.locator(":scope > button");
      if (interleaved || ["completed", "reloaded"].includes(state)) assert.equal(await button.getAttribute("aria-expanded"), "false");
      if (await button.getAttribute("aria-expanded") === "false") await button.press("Enter");
      const detail = group.locator("[data-work-detail]").first();
      const runs = detail.locator("[data-work-group] > button");
      assert.equal(await runs.count(), 2);
      assert.equal(await runs.first().innerText(), "Ran 1 command");
      assert.equal(await runs.last().innerText(), "Read 1 file · Searched 1 time · Edited 1 file");
      if (state === "live") {
        assert.equal(await runs.first().getAttribute("aria-expanded"), "false");
        assert.equal(await runs.last().getAttribute("aria-expanded"), "true");
        assert.equal(await detail.locator("[data-diff-line]").count(), 0, "an edit stays folded while its run is current (#32362)");
        assert.equal(await detail.locator('[data-tool-use="edit"] [data-tool-duration]').innerText(), "30s");
        assert.equal(await page.locator(".border-tool-rail").count(), 1, "one rail in the inspected trace");
      }
      for (const run of await runs.all()) if (await run.getAttribute("aria-expanded") === "false") await run.press("Enter");
      const firstAction = detail.locator('[data-tool-use="first"]');
      const laterAction = detail.locator('[data-tool-use="later"]');
      const laterLabel = state === "live" || trailingLive ? "Verify the example" : "echo later-check";
      assert.equal(await firstAction.locator("[data-tool-duration]").count(), 0, "29 second call has no duration");
      assert.equal(await firstAction.locator(":scope > button").getAttribute("title"), "echo first-check");
      await laterAction.locator(":scope > button").getByText(laterLabel, { exact: true }).waitFor();
      for (const [action, command, description] of [
        [firstAction, "echo first-check", "Run the first check"],
        [laterAction, "echo later-check", "Verify the example"],
      ]) {
        const actionButton = action.locator(":scope > button");
        const input = action.locator("[data-inline-detail]");
        assert.equal(await actionButton.getAttribute("aria-expanded"), "false");
        await actionButton.press("Enter");
        await input.waitFor();
        const text = await input.innerText();
        assert.ok(text.includes(command), `${state}: expanded input shows ${command}`);
        assert.ok(text.includes(description), `${state}: expanded input shows ${description}`);
        await actionButton.press("Enter");
        await input.waitFor({ state: "hidden" });
      }
      assert.equal(await count(current), 1, `${state}: latest text appears once`);
      assert.equal(await detail.getByText(current, { exact: true }).count(), Number(interleaved || trailingLive), `${state}: latest text placement`);
      if (trailingLive) {
        const metrics = text => turn.getByText(text, { exact: true }).evaluate(el => ({
          left: el.closest(".prose-j").getBoundingClientRect().left,
          color: getComputedStyle(el).color,
        }));
        assert.deepEqual(await metrics(d), await metrics(b), `${state}: latest narration matches earlier narration`);
        const ink = await detail.evaluate(el => {
          const sample = document.createElement("span");
          sample.style.color = "var(--ink-3)";
          el.append(sample);
          const color = getComputedStyle(sample).color;
          sample.remove();
          return color;
        });
        assert.equal((await metrics(d)).color, ink, `${state}: narration uses the timeline's muted prose ink`);
      }
      const actual = await detail.innerText();
      const expected = ["A: I’ll inspect", "echo first-check", "B: I found", laterLabel];
      let position = -1;
      for (const text of expected) {
        const next = actual.indexOf(text);
        assert.ok(next > position, `${state}: ${text} out of order in ${actual}`);
        position = next;
      }
      assert.match(await button.getAttribute("title"), /start of the exchange/);
      if (["completed", "reloaded"].includes(state)) {
        assert.match(await button.innerText(), /Worked for 1m 20s/);
        assert.equal(await count(b), 1);
        assert.equal(await count(d), 1);
        assert.equal(await detail.locator("[data-diff-line]").count(), 0);
      }
      await page.waitForFunction(() => {
        const detail = document.querySelector("[data-work-detail]");
        return detail && detail.getBoundingClientRect().height > 100 && Number(getComputedStyle(detail.parentElement).opacity) > .99;
      });
      if (!interleaved) await slot.evaluate(el => Promise.all(el.getAnimations({ subtree: true }).filter(a => a.effect?.getTiming().iterations !== Infinity).map(a => a.finished.catch(() => {}))));
      assert.deepEqual(errors, [], "no page errors");
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth > innerWidth), false);
      if (interleaved || state === "persisted" || state === "reloaded") await turn.screenshot({ path: join(output, `${state}-${theme}-${textSize}-${width}.png`) });
      if (state === "interrupted") {
        await button.press("Enter");
        await slot.getByText(current, { exact: true }).waitFor();
        assert.equal(await count(current), 1, "re-collapsing restores the preview once");
      }
    }
    await context.close();
    console.log(`PASS ${theme}/${textSize}: ${width}px: live, streaming, persisted, completed, reloaded, interrupted; unique text and clock boundaries`);
  }
} finally {
  await browser.close();
}
