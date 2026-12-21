// A long picture picked into the main chat's composer is cut into slices (#35106, docs/web/web.md "Composer"): a made-up
// 1080 × 8400 capture (lines of fictional text drawn in the page, a gray-to-red strip down its left edge that tells
// each slice's place) shows as one tile labelled "Split into 6", keeps its slices across a reload, and its removal
// takes them all; sent, the message carries six 1080-wide pictures no taller than 1600, top to bottom, and a line saying
// so after the words. A made-up 4:3 photo beside it still goes as one picture with its long side at most 1600.
//
// Needs the web page against the fake hub, and Chromium (Playwright's, or --executable <chromium>):
//
//   PORT=18977 python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18977 npx vite --host 127.0.0.1 --port 5977 --strictPort &)
//   node web/e2e/long-image-slices.mjs http://127.0.0.1:5977 --shots <dir outside the repository> [--executable <chromium>]
//
// Runs en at 1440 × 900, light and dark; a close-up of the tile in each theme goes to --shots, with results.json.
// Prints one line per check and a verdict; exits 1 on a failure and after four minutes. Every request outside the
// loopback server is refused.
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "playwright-core";

const args = process.argv.slice(2);
const flag = (name) => {
  const i = args.indexOf(name);
  return i >= 0 ? args[i + 1] : undefined;
};
const base = (args[0] ?? "").replace(/\/$/, "");
const shots = flag("--shots");
const executable = flag("--executable");
if (!base || !shots) {
  console.error("usage: node web/e2e/long-image-slices.mjs <web URL> --shots <dir> [--executable <chromium>]");
  process.exit(2);
}
if (!["127.0.0.1", "localhost"].includes(new URL(base).hostname)) {
  console.error(`only a loopback server is allowed: ${base}`);
  process.exit(2);
}
mkdirSync(shots, { recursive: true });
const results = { runs: [] };
setTimeout(() => {
  console.log("FAIL timed out after 4 minutes");
  process.exit(1);
}, 240_000).unref();

const ok = (msg) => console.log(`ok  ${msg}`);
function fail(msg) {
  console.log(`FAIL ${msg}`);
  writeFileSync(join(shots, "results.json"), JSON.stringify({ ...results, failure: msg }, null, 2));
  process.exit(1);
}

const locales = join(dirname(fileURLToPath(import.meta.url)), "../src/i18n/locales");
const strings = (file) => JSON.parse(readFileSync(join(locales, "en", `${file}.json`), "utf8"));
const fill = (text, vars) => text.replace(/\{(\w+)\}/g, (m, k) => (k in vars ? String(vars[k]) : m));
const tray = strings("ui-attachmenttray");
const composer = strings("chat-composer");

const LONG = { width: 1080, height: 8400 };
const PHOTO = { width: 2400, height: 1800 };
const MAX_SIDE = 1600;
// The slices' first source rows at 1080 wide (lib/image-slices.ts): Ls = 1600, overlap 48, the last against the bottom.
const STARTS = [0, 1552, 3104, 4656, 6208, 6800];

/** The made-up capture, drawn in the page: a white page of numbered lines of fictional text, a strip down the left
 *  whose red grows with the row (row y: red = 255 · y / (height − 1)), so a slice's top row says where it came from. */
async function longPicture(page) {
  const url = await page.evaluate(({ width, height }) => {
    const c = document.createElement("canvas");
    c.width = width;
    c.height = height;
    const g = c.getContext("2d");
    g.fillStyle = "#ffffff";
    g.fillRect(0, 0, width, height);
    for (let y = 0; y < height; y++) {
      g.fillStyle = `rgb(${Math.round((255 * y) / (height - 1))}, 40, 40)`;
      g.fillRect(0, y, 60, 1);
    }
    g.fillStyle = "#1e293b";
    g.font = "32px sans-serif";
    for (let i = 0, y = 70; y < height - 20; i++, y += 56) {
      if (i % 12 === 0) {
        g.font = "bold 40px sans-serif";
        g.fillText(`Section ${i / 12 + 1}: a made-up release checklist`, 90, y);
        g.font = "32px sans-serif";
      } else {
        g.fillText(`Line ${String(i).padStart(3, "0")}  The quick brown fox checks step ${i} of the sample build.`, 90, y);
      }
    }
    return c.toDataURL("image/png");
  }, LONG);
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

/** A made-up 4:3 photo: a sky, a sun and a hill. */
async function photo(page) {
  const url = await page.evaluate(({ width, height }) => {
    const c = document.createElement("canvas");
    c.width = width;
    c.height = height;
    const g = c.getContext("2d");
    const sky = g.createLinearGradient(0, 0, 0, height);
    sky.addColorStop(0, "#5aa9e6");
    sky.addColorStop(1, "#cfe8ff");
    g.fillStyle = sky;
    g.fillRect(0, 0, width, height);
    g.fillStyle = "#ffd166";
    g.beginPath();
    g.arc(width * 0.75, height * 0.25, height * 0.1, 0, Math.PI * 2);
    g.fill();
    g.fillStyle = "#7fb069";
    g.beginPath();
    g.moveTo(0, height * 0.7);
    g.quadraticCurveTo(width * 0.5, height * 0.5, width, height * 0.72);
    g.lineTo(width, height);
    g.lineTo(0, height);
    g.fill();
    return c.toDataURL("image/jpeg", 0.92);
  }, PHOTO);
  return Buffer.from(url.slice(url.indexOf(",") + 1), "base64");
}

async function open(browser, theme) {
  const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2, colorScheme: theme, locale: "en-US", reducedMotion: "reduce", serviceWorkers: "block" });
  await ctx.route("**/*", (route) => (new URL(route.request().url()).origin === new URL(base).origin ? route.continue() : route.abort()));
  await ctx.addInitScript((theme) => {
    localStorage.setItem("persona.language", "en");
    localStorage.setItem("persona.theme", theme);
  }, theme);
  const page = await ctx.newPage();
  page.setDefaultTimeout(20_000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(`${base}/?token=mock`);
  await page.waitForFunction(() => localStorage.getItem("persona.token"), null, { timeout: 20_000 });
  return { ctx, page, errors };
}

const isSend = (request) => request.method() === "POST" && /\/api\/v1\/sessions\/[^/]+\/[^/]+\/messages$/.test(new URL(request.url()).pathname);

/** Each sent picture decoded in the page: its size and the mean red of the left strip's first rows. */
function decode(page, images) {
  return page.evaluate(async (images) => {
    const out = [];
    for (const { mime, data } of images) {
      const img = new Image();
      img.src = `data:${mime};base64,${data}`;
      await img.decode();
      const c = document.createElement("canvas");
      c.width = img.naturalWidth;
      c.height = img.naturalHeight;
      const g = c.getContext("2d");
      g.drawImage(img, 0, 0);
      const px = g.getImageData(8, 1, 40, 4).data;
      let red = 0;
      for (let i = 0; i < px.length; i += 4) red += px[i];
      out.push({ mime, width: img.naturalWidth, height: img.naturalHeight, topRed: Math.round(red / (px.length / 4)) });
    }
    return out;
  }, images);
}

/** A close-up of the composer's attachment row, padded, at the page's pixels. */
async function tileShot(page, name) {
  const box = await page.locator("[data-composer-attachments]").first().boundingBox();
  if (!box) fail(`${name}: no attachment row to shoot`);
  const pad = 16;
  const path = join(shots, `${name}.png`);
  await page.waitForTimeout(300);
  await page.screenshot({ path, clip: { x: Math.max(0, box.x - pad), y: Math.max(0, box.y - pad), width: Math.min(560, box.width + pad * 2), height: box.height + pad * 2 } });
  return path;
}

async function attach(page, name, mimeType, buffer) {
  const input = page.locator('main input[type="file"]').first();
  await input.waitFor({ state: "attached" });
  await input.setInputFiles({ name, mimeType, buffer });
}

async function run(browser, theme) {
  const tag = `en-${theme}-1440`;
  const record = { tag };
  results.runs.push(record);
  const { ctx, page, errors } = await open(browser, theme);
  const tiles = page.locator("main [data-attachment-id]");
  const label = fill(tray.split_into, { count: 6 });

  // Picked: one tile, labelled with its slices
  await attach(page, "capture.png", "image/png", await longPicture(page));
  const parts = page.locator("main [data-attachment-parts]");
  await parts.waitFor({ state: "visible" });
  if ((await tiles.count()) !== 1) fail(`${tag}: ${await tiles.count()} tiles for one long picture`);
  if ((await parts.getAttribute("data-attachment-parts")) !== "6") fail(`${tag}: the tile says ${await parts.getAttribute("data-attachment-parts")} slices, not 6`);
  const shown = (await parts.locator("[data-attachment-parts-label]").innerText()).trim();
  if (shown !== label) fail(`${tag}: the label reads "${shown}", not "${label}"`);
  ok(`${tag}: one tile labelled "${shown}"`);
  record.tileShot = await tileShot(page, `long-image-tile-${theme}`);
  const labelBox = await parts.locator("[data-attachment-parts-label]").boundingBox();
  const tileBox = await parts.boundingBox();
  if (!labelBox || !tileBox || labelBox.x + labelBox.width > tileBox.x + tileBox.width || labelBox.y < tileBox.y || labelBox.y + labelBox.height > tileBox.y + tileBox.height) {
    fail(`${tag}: the label is not inside its tile (${JSON.stringify({ labelBox, tileBox })})`);
  }
  ok(`${tag}: the label sits inside its tile`);

  // Saved with the draft: back after a reload with its slices
  await page.waitForFunction(() => Object.keys(localStorage).some((k) => k.startsWith("persona.imageDraft:")));
  await page.reload();
  await parts.waitFor({ state: "visible" });
  if ((await parts.getAttribute("data-attachment-parts")) !== "6") fail(`${tag}: after a reload the tile has ${await parts.getAttribute("data-attachment-parts")} slices`);
  ok(`${tag}: the tile and its slices are back after a reload`);

  // Removed: every slice with it
  await parts.hover();
  await page.getByRole("button", { name: fill(tray.remove, { name: "capture.png" }), exact: true }).click();
  await parts.waitFor({ state: "detached" });
  if (await tiles.count()) fail(`${tag}: a tile is left after removing the long picture`);
  ok(`${tag}: removing the tile removes the long picture`);

  // Sent: six slices in order, and a line after the words
  await attach(page, "capture.png", "image/png", await longPicture(page));
  await parts.waitFor({ state: "visible" });
  const input = page.locator("main textarea").first();
  await input.fill("Please read this capture.");
  const [request] = await Promise.all([page.waitForRequest(isSend), input.press("Control+Enter")]);
  const body = request.postDataJSON();
  const slices = await decode(page, body.images ?? []);
  record.long = { text: body.text, slices };
  if (slices.length !== 6) fail(`${tag}: ${slices.length} pictures sent for the long one, not 6`);
  for (const [i, s] of slices.entries()) {
    if (s.width !== 1080 || s.height > MAX_SIDE) fail(`${tag}: slice ${i + 1} is ${s.width} × ${s.height}`);
    const expected = Math.round((255 * STARTS[i]) / (LONG.height - 1));
    if (Math.abs(s.topRed - expected) > 10) fail(`${tag}: slice ${i + 1} starts at red ${s.topRed}, expected about ${expected} (out of order?)`);
  }
  if (!slices.every((s, i) => i === 0 || s.topRed > slices[i - 1].topRed)) fail(`${tag}: slices are not top to bottom: ${slices.map((s) => s.topRed)}`);
  ok(`${tag}: six slices ${slices.map((s) => `${s.width}×${s.height}`).join(", ")}, top reds ${slices.map((s) => s.topRed).join(" < ")}`);
  const note = fill(composer.long_image_split, { count: 6 });
  if (!body.text.includes(`Please read this capture.\n\n${note}`)) fail(`${tag}: the text does not carry the note after the words: ${JSON.stringify(body.text)}`);
  ok(`${tag}: the text carries "${note}" after the words`);
  await page.waitForTimeout(800);
  record.sentShot = join(shots, `long-image-sent-${theme}.png`);
  await page.screenshot({ path: record.sentShot });

  // A 4:3 photo: one picture, its long side at most 1600
  await attach(page, "trail.jpg", "image/jpeg", await photo(page));
  // ready, not still preparing: Send waits for a picture being read
  await page.locator("main [data-attachment-id]:not([data-preparing]) img").first().waitFor({ state: "visible" });
  if ((await tiles.count()) !== 1) fail(`${tag}: ${await tiles.count()} tiles for one photo`);
  if (await parts.count()) fail(`${tag}: a 4:3 photo was labelled as cut`);
  await input.fill("And this photo.");
  const [second] = await Promise.all([page.waitForRequest(isSend), input.press("Control+Enter")]);
  const plain = await decode(page, second.postDataJSON().images ?? []);
  record.photo = { text: second.postDataJSON().text, images: plain };
  if (plain.length !== 1 || Math.max(plain[0].width, plain[0].height) > MAX_SIDE) fail(`${tag}: the photo went as ${JSON.stringify(plain)}`);
  if (second.postDataJSON().text.includes(note)) fail(`${tag}: the photo's message carries the slice note`);
  ok(`${tag}: the photo went as one ${plain[0].width} × ${plain[0].height} picture`);

  if (errors.length) fail(`${tag}: page errors ${errors.join(" | ")}`);
  await ctx.close();
}

const browser = await chromium.launch(executable ? { executablePath: executable } : {});
try {
  for (const theme of ["light", "dark"]) await run(browser, theme);
  writeFileSync(join(shots, "results.json"), JSON.stringify(results, null, 2));
  console.log("PASS long image slices");
} finally {
  await browser.close();
}
