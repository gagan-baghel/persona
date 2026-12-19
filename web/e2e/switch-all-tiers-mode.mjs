// Acceptance shots of the "Also replace balanced pools" (tiers_mode) sub-option (audit A4) in Switch all models.
//
//   PORT=18799 python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18799 npx vite --port 5199 --strictPort &)
//   node web/e2e/switch-all-tiers-mode.mjs http://127.0.0.1:5199 <out directory>
//
// Shoots light and dark at 1280 and 390 wide, in English, Simplified Chinese, and Japanese (390 wide).
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { crop, launch, open, outDir } from "./capture/browser.mjs";

const [origin, out] = process.argv.slice(2);
if (!origin || !out) {
  console.error("usage: node web/e2e/switch-all-tiers-mode.mjs <web URL> <out directory>");
  process.exit(2);
}
outDir(out);
const fixture = (p) => JSON.parse(readFileSync(new URL(`../../spec/fixtures/${p}`, import.meta.url), "utf8"));
const catalog = { ...fixture("model-inheritance/catalogs.json").inheritance, override_writes: true, switch_all: true };
const sw = fixture("model-switch-all/commands.json");

async function routes(ctx) {
  await ctx.route(/\/api\/v1\/model-config(\?.*)?$/, (r) => r.fulfill({ json: catalog }));
  await ctx.route(/\/api\/v1\/model-config\/switch-sources/, (r) => r.fulfill({ json: sw.ModelSwitchSources[0] }));
  await ctx.route(/\/api\/v1\/model-config\/conversation-picks/, (r) => r.fulfill({ json: { conversations: [], routines: [] } }));
  await ctx.route(/\/api\/v1\/model-config\/direction-pins$/, (r) => r.fulfill({ json: { pins: [], leads: [] } }));
  await ctx.route(/\/api\/v1\/assistant\/segments(\?.*)?$/, (r) => r.fulfill({ json: { enabled: true, feature: "assistant_segments", routing: true } }));
  await ctx.route(/\/api\/v1\/model-config\/switch-all/, (r) => {
    const sent = r.request().postDataJSON();
    const base = structuredClone(sw.ModelSwitchAllResult[0]);
    const presetChange = {
      kind: "preset",
      id: "economy",
      name: "economy",
      before: { provider: "launcher.codex", provider_name: "Codex", model: "codex-model", effort: "low" },
      after: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-default", effort: "low" },
    };
    const result = {
      ...base,
      will_create_profile: false,
      changes: sent.tiers_mode === "all" ? [base.changes[0], presetChange] : [base.changes[0]],
      skipped: sent.tiers_mode === "all" ? base.skipped.filter((s) => s.code !== "balanced_kept") : base.skipped,
      conversations: [],
      dry_run: true,
      applied: false,
      undo_receipt: undefined,
    };
    return r.fulfill({ json: result });
  });
}

let failed = false;
const check = (ok, what) => { console.log(`${ok ? "ok  " : "FAIL"} ${what}`); failed ||= !ok; };

const runs = [
  ["light", "en", 1280], ["dark", "en", 1280],
  ["light", "zh-Hans", 390], ["dark", "zh-Hans", 390],
  ["light", "ja", 390], ["dark", "ja", 390],
];
for (const [theme, lang, w] of runs) {
  const tag = `${lang}-${theme}-${w}`;
  const browser = await launch();
  try {
    const { page } = await open(browser, origin, "/settings?tab=models#settings-model-config", theme, { w, h: w < 600 ? 2200 : 1600, lang, setup: routes, dsf: 2 });
    await page.getByTestId("switch-all-open").waitFor({ timeout: 15000 });
    await page.getByTestId("switch-all-open").click();
    await page.getByTestId("switch-all-source").waitFor({ timeout: 8000 });
    const sub = page.getByTestId("switch-all-replaceBalancedTiers");
    check(await sub.isDisabled(), `${tag}: sub-option starts disabled`);
    await page.getByTestId("switch-all-source").selectOption("launcher.claude");
    await page.getByTestId("switch-all-includeTiers").check();
    check(!(await sub.isDisabled()) && !(await sub.isChecked()), `${tag}: sub-option enabled and off by default`);
    await sub.check();
    await page.getByTestId("switch-all-preview").click();
    await page.getByTestId("switch-all-replace-balanced-notice").waitFor({ timeout: 8000 });
    check((await page.getByTestId("switch-all-replace-balanced-notice").count()) === 1, `${tag}: shows replace-balanced preview notice`);
    await page.waitForTimeout(200);
    await crop(page, page.getByTestId("switch-all-panel"), join(out, `web-switch-all-tiers-mode-${tag}.png`));
  } catch (e) {
    check(false, `${tag}: ${String(e.message).split("\n")[0]}`);
  } finally {
    await browser.close();
  }
}
console.log(failed ? "verdict: FAIL" : "verdict: ok");
process.exit(failed ? 1 : 0);
