// Acceptance shots of Balanced pool mode (A8) and conversation pick source (A14) in Switch all models.
//
//   PORT=18798 python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18798 npx vite --port 5198 --strictPort &)
//   node web/e2e/switch-all-balance.mjs http://127.0.0.1:5198 <out directory>
//
// Shoots light and dark at 1280 and 390 wide, in English, Simplified Chinese, and Japanese (390 wide).
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { crop, launch, open, outDir } from "./capture/browser.mjs";

const [origin, out] = process.argv.slice(2);
if (!origin || !out) {
  console.error("usage: node web/e2e/switch-all-balance.mjs <web URL> <out directory>");
  process.exit(2);
}
outDir(out);
const fixture = (p) => JSON.parse(readFileSync(new URL(`../../spec/fixtures/${p}`, import.meta.url), "utf8"));
const catalog = { ...fixture("model-inheritance/catalogs.json").inheritance, override_writes: true, switch_all: true };
const sw = fixture("model-switch-all/commands.json");
const twoHoursAgo = new Date(Date.now() - 2 * 3600_000).toISOString();

async function routes(ctx) {
  await ctx.route(/\/api\/v1\/model-config(\?.*)?$/, (r) => r.fulfill({ json: catalog }));
  await ctx.route(/\/api\/v1\/model-config\/switch-sources/, (r) => r.fulfill({ json: sw.ModelSwitchSources[0] }));
  await ctx.route(/\/api\/v1\/model-config\/conversation-picks/, (r) => r.fulfill({ json: { conversations: [], routines: [] } }));
  await ctx.route(/\/api\/v1\/model-config\/direction-pins$/, (r) => r.fulfill({ json: { pins: [], leads: [] } }));
  await ctx.route(/\/api\/v1\/assistant\/segments(\?.*)?$/, (r) => r.fulfill({ json: { enabled: true, feature: "assistant_segments", routing: true } }));
  await ctx.route(/\/api\/v1\/model-config\/switch-all/, (r) => {
    const sent = r.request().postDataJSON();
    const result = structuredClone(sw.ModelSwitchAllResult[0]);
    if (Array.isArray(sent.sources) && sent.sources.length >= 2) {
      result.will_create_profile = true;
      result.active_profile_id = "balanced";
      result.active_profile_name = "Balanced";
    }
    result.conversations = sent.follow_defaults ? [
      { session_id: "s-app", machine_id: "server", title: "Main conversation", current: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-small" }, role: "main", source: "app", picked_at: twoHoursAgo },
      { session_id: "s-tier", machine_id: "server", title: "Release lead", current: { provider: "launcher.codex", provider_name: "Codex", model: "codex-model" }, role: "supervisor", source: "tier", picked_at: twoHoursAgo, other_engine: true },
      { session_id: "s-legacy", machine_id: "server", title: "Older notes", current: { provider: "launcher.claude", provider_name: "Claude Code", model: "claude-small" }, role: "other", picked_at: twoHoursAgo, launcher_change: true },
    ] : [];
    return r.fulfill({ json: { ...result, dry_run: true, applied: false, undo_receipt: undefined } });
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
    const { page } = await open(browser, origin, "/settings?tab=models#settings-model-config", theme, { w, h: w < 600 ? 2400 : 1600, lang, setup: routes, dsf: 2 });
    await page.getByTestId("switch-all-open").waitFor({ timeout: 15000 });
    await page.getByTestId("switch-all-open").click();
    await page.getByTestId("switch-all-mode-balanced").waitFor({ timeout: 8000 });
    await page.getByTestId("switch-all-mode-balanced").click();
    await page.getByTestId("switch-all-balanced-picker").waitFor({ timeout: 8000 });
    await page.getByTestId("switch-all-balanced-source-launcher.claude").check();
    await page.getByTestId("switch-all-balanced-source-launcher.channel").check();
    await page.getByTestId("switch-all-followDefaults").check();
    await page.getByTestId("switch-all-preview").click();
    await page.getByTestId("switch-all-will-create-profile").waitFor({ timeout: 8000 });
    await page.getByTestId("switch-all-balanced-badge-core").waitFor({ timeout: 8000 });
    await page.getByTestId("switch-all-conversations-toggle").click();
    await page.getByTestId("switch-all-conversation-s-app").waitFor({ timeout: 8000 });
    await page.getByTestId("switch-all-conversation-s-legacy").waitFor({ timeout: 8000 });
    check((await page.getByTestId("switch-all-will-create-profile").count()) === 1, `${tag}: shows auto-create profile notice`);
    check((await page.getByTestId("switch-all-balanced-badge-core").count()) === 1, `${tag}: shows balanced pool badge and candidates`);
    check((await page.locator('[data-testid^="switch-all-conversation-"]').count()) === 3, `${tag}: shows conversations with pick sources and legacy fallback`);
    await page.waitForTimeout(200);
    await crop(page, page.getByTestId("switch-all-panel"), join(out, `web-switch-all-balance-${tag}.png`));
  } catch (e) {
    check(false, `${tag}: ${String(e.message).split("\n")[0]}`);
  } finally {
    await browser.close();
  }
}
console.log(failed ? "verdict: FAIL" : "verdict: ok");
process.exit(failed ? 1 : 0);
