// Acceptance shots of what Switch all models shows beyond the switch itself (docs/assistant/model-config.md "Switch all
// models", "Handing off to another kind of agent"): each source's health and remaining quota, the switch for following
// the defaults to another kind of agent (with the note when conversation segments are off), and the preview's folded
// list of the conversations that will follow, next to the pinned ones it skips. The model-config routes come from
// spec/fixtures; /assistant and /assistant/segments are answered here; the rest is the mock hub.
//
//   PORT=18797 python3 scripts/mock/mock_hub.py &
//   (cd web && PERSONA_HUB_URL=http://127.0.0.1:18797 npx vite --port 5197 --strictPort &)
//   node web/e2e/switch-all-gaps.mjs http://127.0.0.1:5197 <out directory>
//
// Shoots light and dark at 1280 and 390 wide, in English and Simplified Chinese, and Japanese at 390 wide. Prints one
// line per check; exits 1 on a failure.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { crop, launch, open, outDir } from "./capture/browser.mjs";

const [origin, out] = process.argv.slice(2);
if (!origin || !out) {
  console.error("usage: node web/e2e/switch-all-gaps.mjs <web URL> <out directory>");
  process.exit(2);
}
outDir(out);
const fixture = (p) => JSON.parse(readFileSync(new URL(`../../spec/fixtures/${p}`, import.meta.url), "utf8"));
const catalog = { ...fixture("model-inheritance/catalogs.json").inheritance, override_writes: true, switch_all: true };
const sw = fixture("model-switch-all/commands.json");
const hourAgo = new Date(Date.now() - 3 * 3600_000).toISOString();

let across;
const saves = [];
async function routes(ctx) {
  across = false;
  await ctx.route(/\/api\/v1\/model-config(\?.*)?$/, (r) => r.fulfill({ json: catalog }));
  await ctx.route(/\/api\/v1\/model-config\/switch-sources/, (r) => r.fulfill({ json: sw.ModelSwitchSources[0] }));
  await ctx.route(/\/api\/v1\/model-config\/conversation-picks/, (r) => r.fulfill({ json: { conversations: [], routines: [] } }));
  await ctx.route(/\/api\/v1\/model-config\/direction-pins$/, (r) => r.fulfill({ json: { pins: [], leads: [] } }));
  await ctx.route(/\/api\/v1\/assistant\/segments(\?.*)?$/, (r) => r.fulfill({ json: { enabled: false, feature: "assistant_segments", routing: true } }));
  await ctx.route(/\/api\/v1\/assistant(\?.*)?$/, async (r) => {
    if (r.request().method() === "PUT") {
      const sent = r.request().postDataJSON();
      if (typeof sent.follow_defaults_across_agents === "boolean") {
        saves.push(sent.follow_defaults_across_agents);
        across = sent.follow_defaults_across_agents;
        return r.fulfill({ json: { follow_defaults_across_agents: across } });
      }
    }
    const res = await r.fetch();
    const body = await res.json().catch(() => ({}));
    return r.fulfill({ response: res, json: { ...body, follow_defaults_across_agents: across } });
  });
  await ctx.route(/\/api\/v1\/model-config\/switch-all/, (r) => {
    const sent = r.request().postDataJSON();
    const result = structuredClone(sw.ModelSwitchAllResult[0]);
    result.skipped = [...result.skipped, { kind: "conversation", id: "s-pinned", name: "Budget review", code: "pinned_conversation", reason: "Pinned conversation" }];
    result.conversations = sent.follow_defaults ? [
      ...result.conversations.map((c) => ({ ...c, picked_at: hourAgo })),
      { session_id: "s-lead", machine_id: "server", title: "Release lead", current: { provider: "launcher.codex", provider_name: "Codex", model: "codex-model" }, role: "supervisor", other_engine: true },
      { session_id: "s-notes", machine_id: "server", title: "Notes", current: { provider_name: "Claude Code (work)", model: "claude-small" }, role: "other", launcher_change: true },
    ] : [];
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
    await entry.click();
    await page.getByTestId("switch-all-source").waitFor({ timeout: 8000 });
    const options = await page.getByTestId("switch-all-source").locator("option").allTextContents();
    check(options.some((o) => o.includes("62")), `${tag}: the source list says the quota left`);
    await page.getByTestId("switch-all-source").selectOption("launcher.channel");
    check((await text(page, "switch-all-source-status")).length > 0, `${tag}: the chosen source's health is said under the pickers`);
    await page.getByTestId("switch-all-across").waitFor({ timeout: 8000 });
    await page.waitForTimeout(200);
    await crop(page, card, join(out, `web-switch-all-1-sources-${tag}.png`));

    const before = saves.length;
    await page.getByTestId("switch-all-across").getByRole("switch").click();
    await page.getByTestId("switch-all-across-needs-segments").waitFor({ timeout: 8000 });
    check(saves.length === before + 1 && saves.at(-1) === true, `${tag}: the switch saves follow_defaults_across_agents at once`);
    await page.waitForTimeout(200);
    await crop(page, page.getByTestId("switch-all-across"), join(out, `web-switch-all-2-across-${tag}.png`));

    await page.getByTestId("switch-all-source").selectOption("launcher.claude");
    await page.getByTestId("switch-all-followDefaults").check();
    await page.getByTestId("switch-all-preview").click();
    await page.getByTestId("switch-all-conversations").waitFor({ timeout: 8000 });
    check((await page.locator('[data-testid^="switch-all-conversation-"]').count()) === 0, `${tag}: the conversations start folded`);
    await page.getByTestId("switch-all-conversations-toggle").click();
    await page.getByTestId("switch-all-conversation-s-lead").waitFor({ timeout: 8000 });
    check((await page.locator('[data-testid^="switch-all-conversation-s"]').count()) === 3, `${tag}: the preview lists each conversation that will follow`);
    check((await page.getByTestId("switch-all-conversation-s-pinned").count()) === 0 && (await page.getByTestId("switch-all-pinned-skip-s-pinned").count()) === 1,
      `${tag}: a pinned conversation is listed once, under the pinned skips`);
    await page.waitForTimeout(250);
    await crop(page, page.getByTestId("switch-all-preview-list"), join(out, `web-switch-all-3-conversations-${tag}.png`));
  } catch (e) {
    check(false, `${tag}: ${String(e.message).split("\n")[0]}`);
  } finally {
    await browser.close();
  }
}
console.log(failed ? "verdict: FAIL" : "verdict: ok");
process.exit(failed ? 1 : 0);
