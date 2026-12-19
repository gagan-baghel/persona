// Shared pieces for a screenshot evidence script (#23922). The scripts in web/e2e open their own browser; what is
// easy to get wrong is not the opening but this Mac's two habits, so they live here once:
//
//  - A headless Chromium with no display session (CVDisplayLink fails, CVReturn -6670) dies with SIGSEGV as soon as a
//    context asks for a backing store over about 1200x1000 device pixels: 600x500@2 is fine, 1280x900@1.5 is not.
//    `dsf` is 1 for that reason; pass 2 only with a small viewport.
//  - The same browser dies on the second context of a run, so a script takes one shot per browser (`shoot` below
//    does) rather than reusing one.
//
// The executable is Playwright's own unless PERSONA_SHOTS_CHROMIUM names another; when its own build is not
// downloaded, the newest one in the same cache is used and the line says so.
import { createRequire } from "node:module";
import { existsSync, mkdirSync, readdirSync } from "node:fs";

// from this file, not the working directory: the runner calls a script from the repository root, and node_modules
// is web/'s
const require = createRequire(import.meta.url);
export const { chromium } = require("playwright-core");

/** The Chromium to run: the one named, else Playwright's own, else the newest one in the same cache. A
 *  playwright-core that was updated without `npx playwright install` points at a build nobody downloaded. */
export function executablePath() {
  const named = process.env.PERSONA_SHOTS_CHROMIUM;
  if (named) return named;
  const own = chromium.executablePath();
  if (existsSync(own)) return own;
  const at = own.lastIndexOf("/chromium-");
  const cache = own.slice(0, at);
  const tail = own.slice(own.indexOf("/", at + 1));
  const builds = readdirSync(cache)
    .filter((d) => /^chromium-\d+$/.test(d))
    .sort((a, b) => Number(b.slice(9)) - Number(a.slice(9)));
  const found = builds.map((d) => `${cache}/${d}${tail}`).find((path) => existsSync(path));
  if (!found) throw new Error(`no Chromium in ${cache}: run \`npx playwright install chromium\` in web/`);
  if (found !== own) console.log(`chromium: ${found.slice(cache.length + 1).split("/")[0]} (playwright-core asks for ${own.slice(cache.length + 1).split("/")[0]}, which is not downloaded)`);
  return found;
}

/** One browser. Close it when the shot is taken: see the note above. */
export async function launch() {
  return chromium.launch({ executablePath: executablePath() });
}

/** A page of the web client, already signed in to the mock hub, in `theme` and `lang`, at `path`.
 *  The token goes into localStorage before the first paint: a `#token=` link would register a device. */
export async function open(browser, origin, path, theme = "light", { w = 1280, h = 900, lang = "zh-Hans", now, setup, dsf = 1 } = {}) {
  const ctx = await browser.newContext({ viewport: { width: w, height: h }, deviceScaleFactor: dsf, colorScheme: theme });
  if (setup) await setup(ctx);
  await ctx.addInitScript(([t, l]) => {
    localStorage.setItem("persona.token", "mock");
    localStorage.setItem("persona.language", l);
    localStorage.setItem("persona.theme", t);
  }, [theme, lang]);
  const page = await ctx.newPage();
  if (now) await page.clock.setFixedTime(new Date(now));
  await page.goto(`${origin}${path}`);
  return { page, ctx };
}

/** Take one shot in its own browser, with `act` doing whatever the moment needs; three tries, then it says so. */
export async function shoot(origin, { name, out, path, theme = "light", size = {}, ready, act }) {
  for (let attempt = 1; attempt <= 3; attempt++) {
    let browser;
    try {
      browser = await launch();
      const { page } = await open(browser, origin, path, theme, size);
      if (ready) await ready(page);
      if (act) await act(page);
      await page.screenshot({ path: `${out}/${name}.png` });
      await browser.close();
      console.log(`${name} ok`);
      return true;
    } catch (e) {
      await browser?.close().catch(() => {});
      if (attempt === 3) {
        console.log(`${name} FAILED ${e.message.split("\n")[0]}`);
        return false;
      }
    }
  }
}

/** A shot of one element with `pad` px around it. */
export async function crop(page, locator, path, pad = 16) {
  await locator.scrollIntoViewIfNeeded();
  const box = await locator.boundingBox();
  const view = page.viewportSize();
  const x = Math.max(0, box.x - pad);
  const y = Math.max(0, box.y - pad);
  await page.screenshot({ path, clip: { x, y, width: Math.min(view.width - x, box.width + 2 * pad), height: Math.min(view.height - y, box.height + 2 * pad) } });
}

/** The directory the shots go in (never inside the repository: CLAUDE.md, "Screenshots go in the PR, never in the repository"). */
export function outDir(dir) {
  mkdirSync(dir, { recursive: true });
  return dir;
}
