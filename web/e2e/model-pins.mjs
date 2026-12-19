// Acceptance shots of pinned models (#30362, docs/assistant/model-config.md "Pinning a conversation's model"):
// on the Everyday models card, the pinned count on the Switch all models entry, the direction leads with Pin / Edit /
// Follow the defaults and their toasts, "will skip" before a switch, and pinned skips listed apart in the preview; in a
// Persona conversation's model panel, the pin switch. The model-config routes come from spec/fixtures; the rest is the
// mock hub with MOCK_MODEL_PICK=picked (its second chat keeps a pick of its own).
//
//   MOCK_MODEL_PICK=picked PORT=18797 python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18797 npx vite --port 5197 --strictPort &)
//   node web/e2e/model-pins.mjs http://127.0.0.1:5197 <out directory> [mock hub URL, default http://127.0.0.1:18797]
//
// MOCK_MODEL_PICK advertises `assistant_model_pick_pin` and keeps the pin a `{"pinned"}` PUT sends. Shoots light and dark at 1280 and 390 wide, in English and Simplified Chinese, and
// Japanese at 390 wide. Prints one line per check; exits 1 on a failure.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { crop, launch, open, outDir } from "./capture/browser.mjs";

const [origin, out, hub = "http://127.0.0.1:18797"] = process.argv.slice(2);
if (!origin || !out) {
  console.error("usage: node web/e2e/model-pins.mjs <web URL> <out directory> [mock hub URL]");
  process.exit(2);
}
outDir(out);
const fixture = (p) => JSON.parse(readFileSync(new URL(`../../spec/fixtures/${p}`, import.meta.url), "utf8"));
const catalog = { ...fixture("model-inheritance/catalogs.json").inheritance, override_writes: true, switch_all: true };
const sw = fixture("model-switch-all/commands.json");
const ASK2 = "b2e4d6f8-0000-4000-8000-000000000002";

let pins;
let lastPut;
async function routes(ctx) {
  pins = structuredClone(sw.ModelDirectionPins[0]);
  // A former lead keeps its pin, but the hub skips only current leads: the counts leave it out.
  pins.pins.push({ direction_id: "s-former-lead", provider: "launcher.claude", model: "claude-default" });
  const picks = structuredClone(sw.ModelConversationPicks[0]);
  picks.conversations = picks.conversations.map((c, i) => (i === 0 ? { ...c, pinned: true } : c));
  const pinnedChat = picks.conversations[0];
  await ctx.route(/\/api\/v1\/model-config(\?.*)?$/, (r) => r.fulfill({ json: catalog }));
  await ctx.route(/\/api\/v1\/model-config\/switch-sources/, (r) => r.fulfill({ json: sw.ModelSwitchSources[0] }));
  await ctx.route(/\/api\/v1\/model-config\/conversation-picks/, (r) => r.fulfill({ json: picks }));
  await ctx.route(/\/api\/v1\/model-config\/direction-pins$/, (r) => r.fulfill({ json: { ...pins, leads: pins.leads.map((l) => ({ ...l, pinned: pins.pins.some((p) => p.direction_id === l.direction_id) })) } }));
  await ctx.route(/\/api\/v1\/model-config\/direction-pins\/[^/]+$/, (r) => {
    const id = decodeURIComponent(r.request().url().split("/").at(-1));
    if (r.request().method() === "DELETE") {
      pins.pins = pins.pins.filter((p) => p.direction_id !== id);
      return r.fulfill({ json: { removed: true } });
    }
    lastPut = r.request().postDataJSON();
    const pin = { direction_id: id, ...lastPut };
    pins.pins = [...pins.pins.filter((p) => p.direction_id !== id), pin];
    return r.fulfill({ json: pin });
  });
  await ctx.route(/\/api\/v1\/model-config\/switch-all/, (r) => {
    const sent = r.request().postDataJSON();
    const result = structuredClone(sw.ModelSwitchAllResult[0]);
    const lead = pins.leads.find((l) => pins.pins.some((p) => p.direction_id === l.direction_id));
    result.skipped = [
      ...result.skipped.filter((s) => s.code !== "pinned_direction"),
      ...(lead ? [{ kind: "conversation", id: lead.direction_id, name: lead.title, code: "pinned_direction", reason: "Pinned direction" }] : []),
      ...(sent.follow_defaults ? [{ kind: "conversation", id: pinnedChat.session_id, name: pinnedChat.title, code: "pinned_conversation", reason: "Pinned conversation" }] : []),
    ];
    if (!sent.follow_defaults) result.conversations = [];
    return r.fulfill({ json: { ...result, dry_run: true, applied: false, undo_receipt: undefined } });
  });
}

let failed = false;
const check = (ok, what) => { console.log(`${ok ? "ok  " : "FAIL"} ${what}`); failed ||= !ok; };
const text = async (page, id) => ((await page.getByTestId(id).count()) ? (await page.getByTestId(id).first().textContent()) ?? "" : "");

const runs = [
  ["light", "en", 1280], ["dark", "en", 1280], ["light", "zh-Hans", 1280], ["dark", "zh-Hans", 1280],
  ["light", "en", 390], ["dark", "zh-Hans", 390], ["light", "zh-Hans", 390], ["light", "ja", 390],
];
for (const [theme, lang, w] of runs) {
  const tag = `${lang}-${theme}-${w}`;
  const browser = await launch();
  try {
    const { page } = await open(browser, origin, "/settings?tab=models#settings-model-config", theme, { w, h: w < 600 ? 2400 : 1500, lang, setup: routes, dsf: 2 });
    const entry = page.getByTestId("switch-all-open");
    await entry.waitFor({ timeout: 15000 });
    const card = page.getByTestId("model-effective-overview");
    await page.getByTestId("switch-all-pinned-count").waitFor({ timeout: 8000 });
    check((await text(page, "switch-all-pinned-count")).length > 0, `${tag}: the entry says how many are pinned`);
    if (lang === "en") check((await text(page, "switch-all-pinned-count")) === "Pinned directions: 1 · Pinned conversations: 1", `${tag}: a former lead's pin is not counted`);
    await crop(page, card, join(out, `web-pins-1-entry-${tag}.png`));
    await entry.click();
    await page.getByTestId("direction-pins-section").waitFor({ timeout: 8000 });
    check((await text(page, "switch-all-will-skip")).length > 0, `${tag}: says before a switch how many pinned ones it skips`);
    await page.waitForTimeout(200);
    await crop(page, card, join(out, `web-pins-2-panel-${tag}.png`));

    const unpinned = pins.leads.find((l) => !pins.pins.some((p) => p.direction_id === l.direction_id));
    await page.getByTestId(`direction-pin-${unpinned.direction_id}`).click();
    await page.getByTestId("direction-pin-save").waitFor({ timeout: 8000 });
    await crop(page, card, join(out, `web-pins-3-editor-${tag}.png`));
    await page.getByTestId("direction-pin-save").click();
    await page.waitForFunction((id) => document.querySelector(`[data-testid="direction-unpin-${id}"]`), unpinned.direction_id, { timeout: 8000 });
    check(pins.pins.some((p) => p.direction_id === unpinned.direction_id), `${tag}: Save pins the lead`);
    await page.waitForTimeout(250);
    await page.screenshot({ path: join(out, `web-pins-4-saved-toast-${tag}.png`) });

    await page.getByTestId(`direction-unpin-${unpinned.direction_id}`).click();
    await page.waitForFunction((id) => !document.querySelector(`[data-testid="direction-unpin-${id}"]`), unpinned.direction_id, { timeout: 8000 });
    check(!pins.pins.some((p) => p.direction_id === unpinned.direction_id), `${tag}: Follow the defaults removes the pin`);

    // Editing a pin keeps its effort: the hub replaces the whole pin on PUT.
    const pinned = pins.pins.find((p) => p.effort && pins.leads.some((l) => l.direction_id === p.direction_id));
    await page.getByTestId(`direction-pin-${pinned.direction_id}`).click();
    await page.getByTestId("direction-pin-save").click();
    await page.waitForFunction(() => !document.querySelector('[data-testid="direction-pin-save"]'), null, { timeout: 8000 });
    check(lastPut?.effort === pinned.effort, `${tag}: editing a pin keeps its effort`);
    await page.waitForTimeout(250);
    await page.screenshot({ path: join(out, `web-pins-5-cleared-toast-${tag}.png`) });

    await page.getByTestId("switch-all-followDefaults").check();
    await page.getByTestId("switch-all-source").selectOption({ index: 1 });
    await page.getByTestId("switch-all-preview").click();
    await page.getByTestId("switch-all-pinned-skipped").waitFor({ timeout: 8000 });
    check((await page.locator('[data-testid^="switch-all-pinned-skip-"]').count()) === 2, `${tag}: the preview lists the pinned lead and the pinned conversation apart`);
    await page.waitForTimeout(250);
    await crop(page, card, join(out, `web-pins-6-preview-${tag}.png`));

    // The conversation's pin, in its model panel.
    await fetch(`${hub}/mock/model_pick?reset=1`);
    await page.goto(`${origin}/persona/${ASK2}`);
    // A phone's composer starts folded; its model pill shows once the box is tapped.
    await page.locator("[data-model-pill]").first().waitFor({ state: "attached", timeout: 15000 });
    if (w < 600) await page.locator('[data-composer-collapsed="true"]').first().click();
    const pill = page.locator("button[data-model-pill]:visible").first();
    const panel = page.locator("[data-model-panel]");
    const toggle = panel.getByTestId("panel-pin-toggle");
    // The panel closes when the catalog scope settles after it opened (ModelPill's close on scope change): open it
    // again until its pin switch stays.
    const openPanel = async () => {
      for (let i = 0; i < 3; i++) {
        if (await toggle.isVisible()) return;
        if (w < 600 && (await page.locator('[data-composer-collapsed="true"]').count())) await page.locator('[data-composer-collapsed="true"]').first().click();
        await pill.waitFor({ timeout: 15000 });
        await pill.click();
        if (await toggle.waitFor({ timeout: 4000 }).then(() => true, () => false)) await page.waitForTimeout(800);
      }
      await toggle.waitFor({ timeout: 4000 });
    };
    await openPanel();
    check(!(await toggle.isChecked()), `${tag}: a pick starts unpinned`);
    await toggle.check();
    await page.waitForTimeout(400);
    const sent = (await (await fetch(`${hub}/mock/model_pick`)).json()).requests.at(-1);
    check(sent?.pinned === true && !sent.launcher, `${tag}: the pin PUT sends only the pin`);
    await page.screenshot({ path: join(out, `web-pins-7-panel-pinned-${tag}.png`) });
    await openPanel();
    await toggle.uncheck();
    await page.waitForTimeout(400);
    check((await (await fetch(`${hub}/mock/model_pick`)).json()).requests.at(-1)?.pinned === false, `${tag}: unpinning sends pinned false`);
    await page.screenshot({ path: join(out, `web-pins-8-panel-unpinned-${tag}.png`) });
  } catch (e) {
    check(false, `${tag}: ${String(e.message).split("\n")[0]}`);
  } finally {
    await browser.close();
  }
}
console.log(failed ? "verdict: FAIL" : "verdict: ok");
process.exit(failed ? 1 : 0);
