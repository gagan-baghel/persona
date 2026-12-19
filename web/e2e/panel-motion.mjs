// Panel motion acceptance (ui/panel-motion.ts, docs/web/web.md "Panel motion") with the mock hub's long chat
// (MOCK_LONG_HISTORY=1). Never forward writes or connect to a real hub.
// For each opening and closing it reads, in the page: what was animated (only transform and opacity may be, the
// compositor's), the main thread's frames while things move (the motion's own window, not the panel's first frame
// before it nor the page's one layout after), and that at rest the panel is in the page's flow with nothing left
// drawn moved. With --cpu 4 the same runs on a CPU slowed four times; the frame limit applies at full speed only.
// Usage: node web/e2e/panel-motion.mjs <loopback web origin> [--cpu 1,4] [--runs 3] [--limit 20]
import assert from "node:assert/strict";
import { createRequire } from "node:module";
const { chromium } = createRequire(process.cwd() + "/")("playwright-core");
const args = process.argv.slice(2);
const address = args[0];
const opt = (name, fallback) => { const i = args.indexOf(name); return i > 0 ? args[i + 1] : fallback; };
const rates = opt("--cpu", "1").split(",").map(Number), runs = +opt("--runs", "3"), limit = +opt("--limit", "20");
const base = new URL(address);
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(base.hostname));
const health = await (await fetch(new URL("/api/v1/health", base), { signal: AbortSignal.timeout(5000) })).json();
assert.equal(health.version, "mock", "Refuse production, including through a loopback proxy");
const executablePath = process.env.PERSONA_CHROMIUM || undefined;
const browser = await chromium.launch({ executablePath });
const SESSION = "/s/macbook/a1f3c2d4-0000-4000-8000-000000000001";
const failures = [];
/** The worst frame of each run while it moved, per action at full speed: judged by their median (a loaded machine
 *  can stall one run). */
const worst = new Map();

async function measure(page, act) {
  await page.evaluate(() => {
    const created = (window.__motion = []);
    const animate = Element.prototype.animate;
    window.__restoreAnimate = () => { Element.prototype.animate = animate; };
    Element.prototype.animate = function (frames, options) {
      const a = animate.call(this, frames, options);
      // a busy mark turning for good (a spinner) is not a panel's motion
      if (a.effect.getTiming().iterations === Infinity) return a;
      const entry = { a, start: null, duration: Number(a.effect.getTiming().duration), props: [...new Set((Array.isArray(frames) ? frames : [frames]).flatMap((f) => Object.keys(f).filter((k) => !["offset", "easing", "composite"].includes(k))))] };
      created.push(entry);
      return a;
    };
    window.__frames = [];
    // each frame: when each motion started (after a wait for what the panel shows, if any; one turned back never does)
    const tick = (t) => {
      window.__frames.push(t);
      for (const m of created) if (m.start === null && m.a.startTime !== null && m.a.playState === "running") m.start = m.a.startTime;
      if (window.__frames.length < 240) requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });
  await act();
  await page.waitForTimeout(1600);
  return page.evaluate(() => {
    window.__restoreAnimate();
    const live = window.__motion.filter((m) => m.start !== null);
    const start = Math.min(...live.map((m) => m.start)), end = Math.max(...live.map((m) => m.start + m.duration));
    const frames = window.__frames;
    // frames while it moves; the frame it starts on is apart: the page's last work before moving (a panel's first
    // draw, the browser taking the page's picture for the cross-fade) is a wait before the motion, not a stall in it
    const gaps = [];
    let first = 0;
    for (let i = 1; i < frames.length; i++) {
      if (frames[i] <= start || frames[i - 1] >= end) continue;
      if (frames[i - 1] < start) first = frames[i] - frames[i - 1];
      else gaps.push(frames[i] - frames[i - 1]);
    }
    const aside = document.querySelector("[data-side-panel], [data-session-overview]");
    const column = document.querySelector("[data-sidebar-column]");
    // the sidebar at rest: its column has its own width again, nothing of the motion left on it or the shell
    const sidebarHeld = Boolean(column?.style.width || column?.style.overflow || document.querySelector("[data-app-shell]")?.hasAttribute("data-sidebar-animating"));
    const stillMoved = window.__motion.filter(({ a }) => a.playState === "running" || a.playState === "paused").length;
    return {
      animations: window.__motion.length,
      props: [...new Set(window.__motion.flatMap(({ props }) => props))],
      ms: Math.round(end - start),
      worst: Math.round(Math.max(0, ...gaps)),
      over: gaps.filter((g) => g > 20).length,
      first: Math.round(first),
      floating: aside ? getComputedStyle(aside).position === "absolute" : null,
      stillMoved,
      sidebarHeld,
      started: live.length,
    };
  });
}

for (const rate of rates) {
  for (let run = 1; run <= runs; run++) {
    const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, serviceWorkers: "block" });
    await context.addInitScript(() => { localStorage.setItem("persona.token", "mock"); localStorage.setItem("persona.language", "en"); });
    await context.route("**/*", (route) => {
      const url = new URL(route.request().url());
      assert.equal(url.origin, base.origin, "everything stays on the fixture origin");
      return url.pathname.startsWith("/api/") && !["GET", "HEAD"].includes(route.request().method()) ? route.fulfill({ json: { ok: true } }) : route.continue();
    });
    const page = await context.newPage();
    const cdp = await context.newCDPSession(page);
    await page.goto(new URL(SESSION, base).href);
    await page.locator("[data-chat-scroll]").first().waitFor({ timeout: 20000 });
    await page.waitForTimeout(2000);
    await cdp.send("Emulation.setCPUThrottlingRate", { rate });
    const files = () => page.getByRole("button", { name: "Files", exact: true }).first().click();
    const overview = () => page.getByRole("button", { name: "Session overview", exact: true }).first().click();
    // the pointer comes over the sidebar before it presses the button: that loads the fold's motion
    const fold = async () => {
      await page.hover("[data-sidebar-column]");
      await page.waitForTimeout(400);
      await page.getByRole("button", { name: "Collapse sidebar", exact: true }).first().click();
    };
    const unfold = () => page.getByRole("button", { name: "Expand sidebar", exact: true }).first().click();
    for (const [label, act, open] of [["files open", files, true], ["files close", files, false], ["overview open", overview, true], ["overview close", overview, false], ["sidebar fold", fold, null], ["sidebar unfold", unfold, null]]) {
      const r = await measure(page, act);
      if (!r.started) failures.push(`${label} run ${run}: nothing moved`);
      console.log(`cpu×${rate} run ${run} ${label}: ${r.started}/${r.animations} animations of ${r.props.join("+")} over ${r.ms} ms; main thread meanwhile worst ${r.worst} ms, ${r.over} frames over 20 ms (its first frame ${r.first} ms); at rest ${open === null ? (r.sidebarHeld ? "HELD" : "sidebar laid out") : open ? (r.floating ? "FLOATING" : "in the page") : "gone"}, ${r.stillMoved} still moving`);
      if (r.props.some((p) => !["transform", "opacity"].includes(p))) failures.push(`${label}: animated ${r.props}`);
      if (open && r.floating !== false) failures.push(`${label}: panel not back in the page's flow`);
      if (r.sidebarHeld) failures.push(`${label}: the sidebar column still held at rest`);
      if (r.stillMoved) failures.push(`${label}: ${r.stillMoved} elements still moving at rest`);
      if (rate === 1) worst.set(label, [...(worst.get(label) ?? []), r.worst]);
    }
    await context.close();
  }
}
await browser.close();
for (const [label, runs] of worst) {
  const median = [...runs].sort((a, b) => a - b)[Math.floor(runs.length / 2)];
  console.log(`${label}: worst frame while it moved, median of ${runs.length} runs at full speed: ${median} ms`);
  if (median > limit) failures.push(`${label}: ${median} ms frames while it moved (median), over ${limit} ms`);
}
if (failures.length) {
  console.log("PANEL-MOTION: FAIL\n  " + failures.join("\n  "));
  process.exit(1);
}
console.log("PANEL-MOTION: OK");
