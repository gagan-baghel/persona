// Files from the user for an extension's page (action.upload, #29546) in a real browser against the mock hub: the made-up
// reader's Library page has an Import button; the picker takes the files, a file of the wrong type is refused before
// anything goes up, and two books go up in the hub's chunks with their progress shown, then appear on the shelf.
// Synthetic data only.
//
// Start the mock with MOCK_EXTENSIONS=1 MOCK_EXTENSION_SIDE_PANEL=1 and Vite pointing at it (PERSONA_HUB_URL).
// node web/e2e/extension-upload.mjs <loopback web URL> <artifact directory> [Chromium executable]
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";

const [base, shots, executable] = process.argv.slice(2);
if (!base || !shots || !/^https?:\/\/(127\.0\.0\.1|localhost)(:\d+)?\/?$/.test(base)) {
  console.error("usage: node web/e2e/extension-upload.mjs <loopback web URL> <artifact directory> [Chromium executable]");
  process.exit(2);
}
mkdirSync(shots, { recursive: true });
const watchdog = setTimeout(() => {
  console.error("RESULT: extension-upload timed out (180s)");
  process.exit(124);
}, 180_000);
const root = base.replace(/\/$/, "");
const results = [];
const check = (name, ok, detail) => {
  results.push({ name, ok: Boolean(ok), detail });
  console.log(`${ok ? "ok  " : "FAIL"} ${name}${detail === undefined ? "" : ` ${JSON.stringify(detail)}`}`);
};

const browser = await chromium.launch(executable ? { executablePath: executable } : { channel: "chrome" });

async function scenario(theme) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, colorScheme: theme, deviceScaleFactor: 1, serviceWorkers: "block" });
  await context.addInitScript((theme) => {
    localStorage.setItem("persona.theme", theme);
    localStorage.setItem("persona.language", "en");
  }, theme);
  await context.route("**/*", (route) => (new URL(route.request().url()).origin === new URL(root).origin ? route.continue() : route.abort()));
  const puts = [];
  // each chunk takes a moment, so the progress can be seen
  await context.route("**/-/uploads/**", async (route) => {
    if (route.request().method() === "PUT") {
      puts.push(new URL(route.request().url()).searchParams.get("offset"));
      await new Promise((r) => setTimeout(r, 350));
    }
    await route.continue();
  });
  const p = await context.newPage();
  await p.goto(`${root}/?token=mock`);
  await p.waitForFunction(() => localStorage.getItem("persona.token"));
  await p.goto(`${root}/extension/example-reader/library`);
  const button = p.getByRole("button", { name: "Import books" });
  await button.waitFor({ timeout: 30_000 });

  // a file of a type the page does not take: refused before anything goes up
  let chooser = p.waitForEvent("filechooser");
  await button.click();
  let fc = await chooser;
  check(`${theme}: the picker offers the page's types, several at once`, fc.isMultiple());
  await fc.setFiles({ name: "scan.pdf", mimeType: "application/pdf", buffer: Buffer.from("%PDF-1.4") });
  await p.getByText("scan.pdf isn't one of the types this page takes (.txt, .epub)").waitFor({ timeout: 10_000 });
  check(`${theme}: a wrong type is refused at once, nothing uploaded`, puts.length === 0);

  // two books: a 150 KB text in three 64 KB chunks, and a small epub
  chooser = p.waitForEvent("filechooser");
  await button.click();
  fc = await chooser;
  await fc.setFiles([
    { name: "long-book.txt", mimeType: "text/plain", buffer: Buffer.alloc(150 << 10, "a") },
    { name: "short.epub", mimeType: "application/epub+zip", buffer: Buffer.from("PK made up") },
  ]);
  const progress = p.locator("[data-upload-progress]");
  await progress.waitFor({ timeout: 10_000 });
  check(`${theme}: progress shows while the books go up`, /Uploading long-book\.txt… \d+%/.test(await progress.textContent()));
  await p.screenshot({ path: join(shots, `upload-progress-${theme}.png`) });
  await p.getByText("Imported 2 book(s)").waitFor({ timeout: 20_000 });
  await progress.waitFor({ state: "detached", timeout: 10_000 });
  check(`${theme}: the long book went in the hub's chunks`, JSON.stringify(puts) === JSON.stringify(["0", "65536", "131072", "0"]), puts);
  // the last two imported (an earlier run against the same mock adds its own before them)
  const rows = (await p.getByText(/Imported · \d+ bytes/).allTextContents()).slice(-2);
  check(`${theme}: both books are on the shelf`, JSON.stringify(rows) === JSON.stringify([`Imported · ${150 << 10} bytes`, "Imported · 10 bytes"]), rows);
  await p.screenshot({ path: join(shots, `upload-done-${theme}.png`) });
  await context.close();
}

try {
  await scenario("light");
  await scenario("dark");
} catch (e) {
  check("the run finished", false, String(e?.stack ?? e));
} finally {
  await browser.close();
  clearTimeout(watchdog);
}
writeFileSync(join(shots, "upload-results.json"), JSON.stringify(results, null, 2));
const failed = results.filter((r) => !r.ok);
console.log(`RESULT: ${failed.length ? `${failed.length} failed` : "all passed"} (${results.length} checks)`);
process.exit(failed.length ? 1 : 0);
