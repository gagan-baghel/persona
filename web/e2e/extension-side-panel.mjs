// An extension's side panel page (placement side_panel, #29519) in a real browser against the mock hub: the extension's
// own page opens it beside the page, it turns its pages, it stays open and mounted (same DOM node, same page) while the
// app moves to other pages, and closing it and opening it again from ⌘K brings back the page it was on. Light and dark
// shots at a wide window, one at a phone's width. Synthetic data only; it writes nothing to the hub.
//
// Start the mock with MOCK_EXTENSIONS=1 MOCK_EXTENSION_SIDE_PANEL=1 and Vite (or `vite preview`) pointing at it
// (PERSONA_HUB_URL).
// node web/e2e/extension-side-panel.mjs <loopback web URL> <artifact directory> [Chromium executable]
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const [base, shots, executable] = process.argv.slice(2);
if (!base || !shots || !/^https?:\/\/(127\.0\.0\.1|localhost)(:\d+)?\/?$/.test(base)) {
  console.error("usage: node web/e2e/extension-side-panel.mjs <loopback web URL> <artifact directory> [Chromium executable]");
  process.exit(2);
}
mkdirSync(shots, { recursive: true });
const watchdog = setTimeout(() => {
  console.error("RESULT: extension-side-panel timed out (240s)");
  process.exit(124);
}, 240_000);
const root = base.replace(/\/$/, "");
const LIBRARY = "/extension/example-reader/library";
const PANEL = '[data-extension-side-panel="example-reader/reading"]';
const results = [];
const check = (name, ok, detail) => {
  results.push({ name, ok: Boolean(ok), detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail === undefined ? "" : ` ${JSON.stringify(detail)}`}`);
};

const browser = await chromium.launch(executable ? { executablePath: executable } : { channel: "chrome" });
async function open({ width, height, theme }) {
  const context = await browser.newContext({ viewport: { width, height }, colorScheme: theme, deviceScaleFactor: 1, serviceWorkers: "block" });
  await context.addInitScript((theme) => {
    localStorage.setItem("persona.theme", theme);
    localStorage.setItem("persona.language", "en");
  }, theme);
  // nothing leaves the loopback origin
  await context.route("**/*", (route) => (new URL(route.request().url()).origin === new URL(root).origin ? route.continue() : route.abort()));
  const p = await context.newPage();
  await p.goto(`${root}/?token=mock`);
  await p.waitForFunction(() => localStorage.getItem("persona.token"));
  await p.goto(root + LIBRARY);
  await p.getByText("Reading now").first().waitFor({ timeout: 30_000 });
  return p;
}

const panel = (p) => p.locator(PANEL);
const pageLine = (p) => panel(p).getByText(/page \d of 4/).first().textContent({ timeout: 15_000 });
// moves the app to another page the way a link in it does (no reload): the router's own navigation
const goInApp = (p, path) =>
  p.evaluate((path) => {
    history.pushState(null, "", path);
    dispatchEvent(new PopStateEvent("popstate", { state: null }));
  }, path);

async function scenario(theme) {
  const p = await open({ width: 1280, height: 800, theme });
  const openButton = p.getByRole("button", { name: "Open in side panel" });
  check(`${theme}: the extension's page offers its side panel`, await openButton.count() === 1);
  await openButton.click();
  await panel(p).waitFor({ timeout: 15_000 });
  check(`${theme}: the panel draws the extension's page`, (await pageLine(p)) === "Chapter 1 · page 1 of 4");
  check(`${theme}: the header toggle reads as pressed`, (await p.getByRole("button", { name: "Close side panel" }).getAttribute("aria-pressed")) === "true");
  await panel(p).getByRole("button", { name: "Next" }).click();
  await panel(p).getByText("page 2 of 4").waitFor();
  await panel(p).getByRole("button", { name: "Next" }).click();
  await panel(p).getByText("page 3 of 4").waitFor();
  check(`${theme}: its buttons turn its pages`, (await pageLine(p)) === "Chapter 1 · page 3 of 4");
  // the same element across pages: the panel stays mounted, not drawn again
  await panel(p).evaluate((e) => { e.dataset.e2eMark = "kept"; });
  await p.screenshot({ path: join(shots, `side-panel-library-${theme}.png`) });
  for (const path of ["/overview", "/inbox", "/"]) {
    await goInApp(p, path);
    await p.waitForFunction((path) => location.pathname === path, path);
    await p.waitForTimeout(800);
    const kept = await panel(p).evaluate((e) => e.dataset.e2eMark).catch(() => undefined);
    check(`${theme}: on ${path} the panel is still open, the same element`, kept === "kept");
    check(`${theme}: on ${path} it is still at the page it turned to`, (await pageLine(p)) === "Chapter 1 · page 3 of 4");
  }
  await p.screenshot({ path: join(shots, `side-panel-main-chat-${theme}.png`) });
  // closing it and opening it again from ⌘K: the page it was on comes back
  await panel(p).getByRole("button", { name: "Close panel", exact: true }).click();
  await panel(p).waitFor({ state: "detached", timeout: 10_000 });
  check(`${theme}: × closes it`, (await panel(p).count()) === 0);
  await p.keyboard.press(process.platform === "darwin" ? "Meta+K" : "Control+K");
  const field = p.getByRole("combobox");
  await field.waitFor({ timeout: 15_000 });
  await field.fill("Reading");
  const row = p.getByRole("option", { name: /Reading in side panel/ });
  await row.waitFor({ timeout: 15_000 });
  check(`${theme}: ⌘K lists it under Go to`, (await row.count()) === 1);
  await row.click();
  await panel(p).waitFor({ timeout: 15_000 });
  check(`${theme}: ⌘K opens it beside the page, the page unchanged`, new URL(p.url()).pathname === "/");
  check(`${theme}: it opens at the page it was on`, (await pageLine(p)) === "Chapter 1 · page 3 of 4");
  await p.screenshot({ path: join(shots, `side-panel-reopened-${theme}.png`) });
  await p.context().close();
}

try {
  await scenario("light");
  await scenario("dark");
  // a phone's width: the panel over the page
  const p = await open({ width: 390, height: 844, theme: "light" });
  await p.getByRole("button", { name: "Open in side panel" }).click();
  await panel(p).waitFor({ timeout: 15_000 });
  const box = await panel(p).boundingBox();
  check("phone: the panel covers the page's width", box && box.width >= 380, box);
  await p.screenshot({ path: join(shots, "side-panel-phone-light.png") });
  await p.context().close();
} catch (e) {
  check("the run finished", false, String(e?.stack ?? e));
} finally {
  await browser.close();
  clearTimeout(watchdog);
}
writeFileSync(join(shots, "results.json"), JSON.stringify(results, null, 2));
const failed = results.filter((r) => !r.ok);
console.log(`RESULT: ${failed.length ? `${failed.length} failed` : "all passed"} (${results.length} checks)`);
process.exit(failed.length ? 1 : 0);
