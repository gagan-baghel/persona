// Acceptance shots of Switch all models on the Everyday models card (#30020, docs/assistant/model-config.md "Switch all
// models"): the entry, the panel with a preview, and the applied state with Undo. The model-config routes are answered
// from spec/fixtures (the inheritance catalog with switch_all on, the switch fixtures); the rest is the mock hub.
//
//   PORT=18796 python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18796 npx vite --port 5196 --strictPort &)
//   node web/e2e/switch-all-models.mjs http://127.0.0.1:5196 <out directory>
//
// Also shoots the two failures the card answers in place (#30107 review): a preview the hub refuses with 409 (the card
// reloads the catalog and asks for a new preview, which then goes) and an Undo whose receipt expired (410: said on the
// banner, Undo gone). Shoots light and dark in English at 1280 wide, and Japanese at 390 wide. Prints one line per check; exits 1 on a failure.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { crop, launch, open, outDir } from "./capture/browser.mjs";

const [origin, out] = process.argv.slice(2);
if (!origin || !out) {
  console.error("usage: node web/e2e/switch-all-models.mjs <web URL> <out directory>");
  process.exit(2);
}
outDir(out);
const fixture = (p) => JSON.parse(readFileSync(new URL(`../../spec/fixtures/${p}`, import.meta.url), "utf8"));
const catalog = { ...fixture("model-inheritance/catalogs.json").inheritance, override_writes: true, switch_all: true };
const sw = fixture("model-switch-all/commands.json");
const preview = { ...sw.ModelSwitchAllResult[0], dry_run: true, applied: false, undo_receipt: undefined, conversations: [] }; // follow the defaults stays off
const applied = { ...sw.ModelSwitchAllResult[0], dry_run: false, applied: true };

// The first switch request is refused with 409, as if the models changed meanwhile; the catalog answers the new
// revision from then on, and a request with any other revision is refused too.
let catalogLoads = 0;
let loadsAtRefusal = -1;
async function routes(ctx) {
  catalogLoads = 0;
  loadsAtRefusal = -1;
  await ctx.route(/\/api\/v1\/model-config(\?.*)?$/, (r) => {
    catalogLoads++;
    r.fulfill({ json: { ...catalog, overrides_revision: loadsAtRefusal >= 0 ? "rev-2" : catalog.overrides_revision } });
  });
  await ctx.route(/\/api\/v1\/model-config\/switch-sources/, (r) => r.fulfill({ json: sw.ModelSwitchSources[0] }));
  await ctx.route(/\/api\/v1\/model-config\/switch-all/, (r) => {
    const sent = r.request().postDataJSON();
    if (loadsAtRefusal < 0) loadsAtRefusal = catalogLoads;
    if (sent.expected_revision !== "rev-2") return r.fulfill({ status: 409, json: { error: "the models changed" } });
    return r.fulfill({ json: sent.dry_run ? preview : applied });
  });
  await ctx.route(/\/api\/v1\/model-config\/overrides\/restore/, (r) => r.fulfill({ status: 410, json: { error: "expired" } }));
}

let failed = false;
const check = (ok, what) => { console.log(`${ok ? "ok  " : "FAIL"} ${what}`); failed ||= !ok; };

for (const [theme, lang, w, tag] of [["light", "en", 1280, "light-en"], ["dark", "en", 1280, "dark-en"], ["light", "ja", 390, "ja-390"]]) {
  const browser = await launch();
  try {
    const { page } = await open(browser, origin, "/settings?tab=models#settings-model-config", theme, { w, h: w < 600 ? 2200 : 1100, lang, setup: routes, dsf: 2 });
    const entry = page.getByTestId("switch-all-open");
    await entry.waitFor({ timeout: 15000 });
    const card = page.getByTestId("model-effective-overview");
    await card.scrollIntoViewIfNeeded();
    await crop(page, card, join(out, `web-switch-all-entry-${tag}.png`));
    await entry.click();
    await page.getByTestId("switch-all-source").selectOption({ index: 1 });
    await page.getByTestId("switch-all-preview").click();
    await page.getByTestId("switch-all-panel").getByRole("alert").waitFor({ timeout: 8000 });
    check(catalogLoads > loadsAtRefusal, `${tag}: a 409 reloads the catalog`);
    await page.waitForTimeout(300);
    await crop(page, card, join(out, `web-switch-all-conflict-${tag}.png`));
    await page.getByTestId("switch-all-preview").click();
    await page.getByTestId("switch-all-preview-list").waitFor({ timeout: 8000 });
    check(await page.getByTestId("switch-all-apply").isEnabled(), `${tag}: preview enables Apply`);
    check(!(await page.getByTestId("switch-all-followDefaults").isChecked()), `${tag}: follow the defaults is off`);
    await page.waitForTimeout(300);
    await crop(page, card, join(out, `web-switch-all-preview-${tag}.png`));
    await page.getByTestId("switch-all-apply").click();
    await page.getByTestId("switch-all-undo").waitFor({ timeout: 8000 });
    check(true, `${tag}: applied, Undo offered`);
    await crop(page, card, join(out, `web-switch-all-applied-${tag}.png`));
    await page.getByTestId("switch-all-undo").click();
    await page.getByTestId("switch-all-undo-error").waitFor({ timeout: 8000 });
    check((await page.getByTestId("switch-all-undo").count()) === 0, `${tag}: an expired Undo is said on the banner and goes`);
    await page.waitForTimeout(300);
    await crop(page, card, join(out, `web-switch-all-undo-expired-${tag}.png`));
  } catch (e) {
    check(false, `${tag}: ${String(e.message).split("\n")[0]}`);
  } finally {
    await browser.close();
  }
}
console.log(failed ? "verdict: FAIL" : "verdict: ok");
process.exit(failed ? 1 : 0);
