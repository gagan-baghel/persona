// Real live-stack Edge demo for the collaboration workspace (v3): bilingual (zh-Hans primary, en parity), the unified
// Labs block with independent switches, the configured capability catalog, the compact plan card and shared composer,
// authorized plan starts (including a pure read-only pipeline with no confirmation card), Direction concurrent strips,
// the Main Chat global tray, the single-line Agent rail with progressive disclosure, and the real checkpoint rewind.
//
// It builds a disposable copy of server/, starts the real Hub, a real assistant.Service on its bus and a real
// node.Node over a temporary Git repository, and serves the compiled Web build. No Playwright route interception of
// /api/v1 is installed. The Go fixture answers only application-shell routes, a node-boundary transcript, and the seed
// of an open plan the model would normally propose; plan authorization/automatic start, plan-to-pipeline creation, role
// catalog, every pipeline transition and checkpoint capture/list/restore are production code.
//
// Usage: node web/e2e/live-stack/collaboration-workspace-live.mjs [port]
//        WEB_LIVE_VARIANTS=1 WEB_LIVE_LANG=zh-Hans ...   (one variant while iterating)
import { chromium } from "playwright-core";
import { mkdirSync, writeFileSync } from "node:fs";
import { cp, copyFile, mkdir, mkdtemp, rm } from "node:fs/promises";
import { execFileSync, spawn } from "node:child_process";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { tmpdir } from "node:os";
import assert from "node:assert/strict";

const web = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const repo = resolve(web, "..");
const OUT = "/tmp/persona-demo-screenshots/multi-role-checkpoint-demo-v2";
const TOKEN = "live-demo-token";
const port = Number(process.argv[2] || process.env.WEB_LIVE_PORT || 18986);
await rm(OUT, { recursive: true, force: true });
mkdirSync(OUT, { recursive: true });
const scratch = await mkdtemp(join(tmpdir(), "persona-live-stack-v3-"));
const logPath = join(scratch, "fixture.log");
const evidence = {
  base: `http://127.0.0.1:${port}`,
  noPlaywrightRouteInterception: true,
  head: execFileSync("git", ["rev-parse", "HEAD"], { cwd: repo, encoding: "utf8" }).trim(),
  webChanges: execFileSync("git", ["status", "--porcelain", "--", "web/src"], { cwd: repo, encoding: "utf8" }).trim().split("\n").filter(Boolean).length,
  languages: [], variants: [], plans: [], autoStarts: [], rewinds: [], checkpoints: [], proofs: [],
  consoleErrors: [], pageErrors: [],
};

await cp(join(repo, "server"), join(scratch, "server"), { recursive: true });
await mkdir(join(scratch, "sdk"), { recursive: true });
await cp(join(repo, "sdk/go"), join(scratch, "sdk/go"), { recursive: true });
await copyFile(join(web, "e2e/live-stack/fixture/hub_fixture_test.go"), join(scratch, "server/internal/hub/web_live_fixture_test.go"));
await copyFile(join(web, "e2e/live-stack/fixture/node_export.go"), join(scratch, "server/internal/node/web_fixture_export.go"));
await copyFile(join(web, "e2e/live-stack/fixture/assistant_export.go"), join(scratch, "server/internal/assistant/web_fixture_export.go"));
const env = { ...process.env, WEB_LIVE_DIST: join(web, "dist"), WEB_LIVE_PORT: String(port), GOTMPDIR: scratch };
delete env.PERSONA_TEST_DATABASE_URL;
delete env.PERSONA_TEST_POSTGRES_BIN;
await run("go", ["test", "-c", "-o", join(scratch, "hub.test"), "./internal/hub"], join(scratch, "server"), 240_000);
const fixture = spawn(join(scratch, "hub.test"), ["-test.run=^TestWebLiveFixture$", "-test.v", "-test.timeout=75m"], { env, cwd: scratch, stdio: ["ignore", "pipe", "pipe"] });
let fixtureLog = "";
const logStream = (await import("node:fs")).createWriteStream(logPath);
fixture.stdout.on("data", (d) => { fixtureLog += d; logStream.write(d); });
fixture.stderr.on("data", (d) => { fixtureLog += d; logStream.write(d); });
await waitReady(fixture, () => fixtureLog, 60_000);
const base = `http://127.0.0.1:${port}`;

function run(program, args, cwd, timeout) {
  return new Promise((done, fail) => {
    const child = spawn(program, args, { cwd, env, stdio: ["ignore", "pipe", "pipe"] });
    let text = "";
    child.stdout.on("data", (d) => { text += d; });
    child.stderr.on("data", (d) => { text += d; });
    const timer = setTimeout(() => child.kill("SIGTERM"), timeout);
    child.on("exit", (code) => { clearTimeout(timer); code === 0 ? done(text) : fail(new Error(`${program} failed (${code}): ${text.slice(-4000)}`)); });
  });
}
async function waitReady(child, log, timeout) {
  const started = Date.now();
  while (!log().includes("WEB_LIVE_READY")) {
    if (child.exitCode !== null) throw new Error(`fixture exited before ready:\n${log().slice(-4000)}`);
    if (Date.now() - started > timeout) throw new Error(`fixture not ready:\n${log().slice(-4000)}`);
    await new Promise((done) => setTimeout(done, 100));
  }
}
async function api(method, path, body, manager = true) {
  const headers = { Authorization: "Bearer " + TOKEN };
  if (manager) headers["X-Persona-Manager"] = "assistant";
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(base + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await res.text();
  let data; try { data = JSON.parse(text); } catch { data = text; }
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text.slice(0, 300)}`);
  return data;
}
async function fixtureGet(path) { return await (await fetch(base + path)).json(); }
async function state() { return await fixtureGet("/__fixture/state"); }
async function proof() { return await fixtureGet("/__fixture/proof"); }
async function setTodo(id, title) { await fetch(base + `/__fixture/todo?id=${encodeURIComponent(id)}&title=${encodeURIComponent(title)}`); }
async function dirty() { await fetch(base + "/__fixture/dirty"); }
async function seedPlan(id, copy) {
  const q = new URLSearchParams({ id, title: copy.planTitle, prompt: copy.planPrompt });
  return await fixtureGet("/__fixture/plan?" + q);
}
async function seedReadonlyPlan(copy) {
  const q = new URLSearchParams({ title: copy.autoTitle, prompt: copy.autoPrompt });
  return await fixtureGet("/__fixture/readonly-plan?" + q);
}
async function settings(collaboration, checkpoint) {
  const cur = await api("GET", "/api/v1/assistant");
  return await api("PUT", "/api/v1/assistant", {
    collaboration_roles: collaboration, workspace_checkpoint_rewind: checkpoint,
    expected_collaboration_roles: cur.collaboration_roles === true,
    expected_workspace_checkpoint_rewind: cur.workspace_checkpoint_rewind === true,
  });
}
async function newTodo(title, direction, notes = "") {
  const t = await api("POST", "/api/v1/todos", {
    title, notes: notes || title, ...(direction ? { direction_id: direction } : {}),
  });
  return t.todo.id;
}
async function linkAgent(id, title) {
  await api("PUT", `/api/v1/todos/${encodeURIComponent(id)}/agents/demo/demo-session`, {});
  await setTodo(id, title);
}
async function startPipeline(id, stages, max = 2) {
  return await api("POST", `/api/v1/todos/${encodeURIComponent(id)}/pipeline`, { max_rework_rounds: max, stages });
}
async function receipt(id, r) {
  return await api("POST", `/api/v1/todos/${encodeURIComponent(id)}/pipeline/receipt`, { receipt: r });
}
async function allTodos() { return (await api("GET", "/api/v1/todos")).todos ?? []; }
async function pipelineOf(id) { return (await api("GET", `/api/v1/todos/${encodeURIComponent(id)}/pipeline`)).pipeline; }
async function waitValue(fn, timeout = 20000) {
  const started = Date.now();
  while (Date.now() - started < timeout) {
    const value = await fn();
    if (value) return value;
    await new Promise((done) => setTimeout(done, 200));
  }
  throw new Error("timed out waiting for the live stack");
}

const COPY = {
  "zh-Hans": {
    planTitle: "修复重试循环偶发失效",
    planPrompt: "在不放宽 3 次尝试上限的前提下修复重试循环，并补上回归测试。",
    autoTitle: "只读调研重试语义",
    trayTitle: "复核重试修复（返工演示）",
    autoPrompt: "只读研究重试语义，并整理一份设计。",
    researchTitle: "研究重试语义",
    qaTitle: "用四阶段质检验证修复",
    quickTitle: "快速修复与精确提交复核",
    agentTitle: "修复重试循环偶发失效",
    autoArtifact: "研究重试语义",
    finding: "第二次重试仍泄漏计时器",
    testMissing: "缺少回归测试",
    stagePrompts: {
      investigate: "只读定位失败路径，并交接排查结论。",
      design: "整理设计与验证方案，并交接产物。",
      implement: "实现修复、补充回归测试并提交。",
      verify: "复核精确提交，通过或附上问题退回。",
      review: "复核精确提交，通过或附上问题退回。",
      fast: "快速完成小范围修复并提交。",
    },
    roles: {
      "@architect": { name: "架构师", purpose: "只读梳理设计与验证方案。" },
      "@qa": { name: "质检", purpose: "复核精确提交，通过或附上问题退回。" },
    },
    skipProjectPath: "演示计算机",
    customRoleNames: { "@architect": "架构师 · Architect", "@qa": "质检 · QA" },
    rewindBubble: "保持 3 次尝试上限，并展示回归测试。",
    rewindMenu: "回退到这里",
    rewindCheckpoint: "回退代码和对话（检查点）",
    rewindConfirm: "回退对话并从这一回合的检查点恢复文件",
    rewindDetail: "第 1 回合 · 2 个文件有改动",
    rewindDone: /已回退对话，恢复了 \d+ 个文件/,
  },
  en: {
    planTitle: "Fix the flaky retry loop",
    planPrompt: "Fix the flaky retry loop without losing the 3-attempt limit, and add the regression test.",
    autoTitle: "Research the retry semantics",
    trayTitle: "Review the retry fix (rework demo)",
    autoPrompt: "Research the retry semantics read-only and shape a design.",
    researchTitle: "Research the retry semantics",
    qaTitle: "Prove the fix with a four-stage QA flow",
    quickTitle: "Quick fix and exact-commit review",
    agentTitle: "Fix the flaky retry loop",
    autoArtifact: "Research the retry semantics",
    finding: "the second attempt still leaks the timer",
    testMissing: "the regression test is missing",
    stagePrompts: {
      investigate: "Investigate the failing path read-only and hand on the findings.",
      design: "Shape the design and verification plan, and hand it on as an artifact.",
      implement: "Implement the fix, add the regression test, and commit it.",
      verify: "Verify the exact commit and pass it or send it back with findings.",
      review: "Review the exact commit and pass it or send it back with findings.",
      fast: "Make the small fix and commit it.",
    },
    roles: {
      "@architect": { name: "Architect", purpose: "Shapes the design and verification plan, read-only." },
      "@qa": { name: "QA", purpose: "Verifies the exact commit and passes it or sends it back with findings." },
    },
    skipProjectPath: "Demo computer",
    customRoleNames: { "@architect": "Architect", "@qa": "QA" },
    rewindBubble: "Keep the 3-attempt limit and show me the regression test.",
    rewindMenu: "Rewind to here",
    rewindCheckpoint: "Code and conversation (checkpoint)",
    rewindConfirm: "Rewind the conversation and restore the files",
    rewindDetail: "turn 1 · 2 files changed",
    rewindDone: /Conversation rewound; \d+ files restored/,
  },
};

const stage = (id, kind, role, contract, prompt) => ({ id, kind, role, runtime: "claude", prompt, contract });
const topology = (copy) => {
  const s = copy.stagePrompts;
  return {
    research: [stage("investigate", "investigate", "@codeinsight", { artifact: true }, s.investigate), stage("design", "design", "@architect", { artifact: true }, s.design)],
    qa: [stage("investigate", "investigate", "@codeinsight", { artifact: true }, s.investigate), stage("implement", "implement", "@dev", { commit: true }, s.implement), stage("verify", "verify", "@qa", { commit: true, verdict: true }, s.verify)],
    qaReview: [stage("investigate", "investigate", "@codeinsight", { artifact: true }, s.investigate), stage("implement", "implement", "@dev", { commit: true }, s.implement), stage("verify", "verify", "@qa", { commit: true, verdict: true }, s.verify), stage("review", "review", "@review", { commit: true, verdict: true }, s.review)],
    quick: [stage("fast", "implement", "@fast", { commit: true }, s.fast), stage("review", "review", "@review", { commit: true, verdict: true }, s.review)],
    full: [stage("investigate", "investigate", "@codeinsight", { artifact: true }, s.investigate), stage("implement", "implement", "@dev", { commit: true }, s.implement), stage("review", "review", "@review", { commit: true, verdict: true }, s.review)],
  };
};
async function ensureRoles(copy) {
  const roles = Object.entries(copy.roles).map(([role, meta]) => ({
    role, name: meta.name, purpose: meta.purpose,
    capability: role === "@architect" ? "design" : "verify", runtime: "claude",
    readonly: true, worktree: false,
    default_contract: role === "@architect" ? { artifact: true } : { commit: true, verdict: true },
  }));
  const saved = await api("PUT", "/api/v1/assistant/collaboration-roles", { roles });
  assert.ok(saved.roles.some((r) => r.role === "@architect" && r.custom), "configured custom architect role");
  assert.ok(saved.roles.some((r) => r.role === "@qa" && r.custom), "configured custom QA role");
}

async function waitFor(page, fn, arg, timeout = 20000) {
  await page.waitForFunction(fn, arg, { timeout });
}
async function shot(page, outDir, name, mode) {
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(250);
  await page.screenshot({ path: join(outDir, `${name}-${mode}.png`) });
}
async function openPanel(page) {
  await page.goto(base + "/s/demo/demo-session");
  await page.locator('[data-injected="task_notice"]').first().waitFor({ state: "visible" });
  await page.locator('[data-injected="task_notice"]').first().click();
  await page.locator("aside[data-side-panel]").waitFor({ state: "visible" });
  await page.locator("aside[data-side-panel] [data-role-pipeline]").waitFor({ state: "visible" });
}
const rolesSwitch = '[data-configuration-field="collaboration_roles"] [role="switch"]';
const checkpointSwitch = '[data-configuration-field="workspace_checkpoint_rewind"] [role="switch"]';
const BASELINE_EN = 452_557;

const VARIANTS = [
  { mode: "desktop-light", viewport: { width: 1440, height: 900 }, theme: "light" },
  { mode: "desktop-dark", viewport: { width: 1440, height: 900 }, theme: "dark" },
  { mode: "mobile-light", viewport: { width: 390, height: 844 }, theme: "light" },
  { mode: "mobile-dark", viewport: { width: 390, height: 844 }, theme: "dark" },
];
const limit = Number(process.env.WEB_LIVE_VARIANTS || 4);
const LANGS = [
  { key: "zh-Hans", variants: VARIANTS.slice(0, limit) },
  { key: "en", variants: [VARIANTS[0], VARIANTS[3]].slice(0, limit) },
].filter((l) => !process.env.WEB_LIVE_LANG || l.key === process.env.WEB_LIVE_LANG);
const browser = await chromium.launch({ channel: "msedge", headless: true });
try {
  for (const lang of LANGS) {
    const copy = COPY[lang.key];
    const outDir = join(OUT, lang.key);
    mkdirSync(outDir, { recursive: true });
    evidence.languages.push({ language: lang.key, dir: outDir, variants: lang.variants.map((v) => v.mode) });
    await fetch(base + `/__fixture/lang?lang=${encodeURIComponent(lang.key)}`);
    await setTodo("", "");
    await settings(false, false);
    await api("PUT", "/api/v1/assistant", { tasks_kernel: true });
    await ensureRoles(copy);
    for (const [vi, v] of lang.variants.entries()) {
      const st = await state();
      assert.ok(/^[0-9a-f]{40}$/.test(st.initial_fix), "real initial fix commit");
      assert.ok(/^[0-9a-f]{40}$/.test(st.rework_fix), "real rework commit");
      const planId = `plan_${lang.key.replace(/-/g, "_")}_${vi}`;
      await seedPlan(planId, copy);
      const context = await browser.newContext({ viewport: v.viewport, deviceScaleFactor: 2, locale: lang.key === "zh-Hans" ? "zh-CN" : "en-US", colorScheme: v.theme });
      await context.addInitScript(({ theme, language }) => {
        localStorage.setItem("persona.token", "live-demo-token");
        localStorage.setItem("persona.language", language);
        localStorage.setItem("persona.theme", theme);
      }, { theme: v.theme, language: lang.key });
      const page = await context.newPage();
      const apiRequests = [];
      const errors = [];
      const consoleErrors = [];
      page.on("pageerror", (e) => errors.push(e.message));
      page.on("console", (m) => { const text = m.text(); if (m.type() === "error" && !text.startsWith("Failed to load resource:")) consoleErrors.push(text); });
      page.on("request", (r) => { const u = new URL(r.url()); if (u.pathname.startsWith("/api/v1")) apiRequests.push(`${r.method()} ${u.pathname}${u.search}`); });
      const variant = { language: lang.key, mode: v.mode, initialFix: st.initial_fix, reworkFix: st.rework_fix, checkpoint: st.checkpoint_ref, head: st.head, plan: planId, todos: [] };
      const made = [];
      const shots = (name) => shot(page, outDir, name, v.mode);

      // 01: one unified Labs block; both off, then only collaboration_roles, then checkpoint too.
      await page.goto(base + "/settings?tab=labs");
      const unified = page.locator('[data-configuration="assistant-collaboration-workspace"]');
      await unified.waitFor({ state: "visible" });
      await unified.scrollIntoViewIfNeeded();
      await shots("01a-unified-labs-both-off");
      assert.equal(await unified.locator(rolesSwitch).getAttribute("aria-checked"), "false");
      assert.equal(await unified.locator(checkpointSwitch).getAttribute("aria-checked"), "false");
      await unified.locator(rolesSwitch).click();
      await waitFor(page, (sel) => document.querySelector(sel)?.getAttribute("aria-checked") === "true", rolesSwitch);
      assert.equal(await unified.locator(checkpointSwitch).getAttribute("aria-checked"), "false", "the switches are independent");
      await page.locator("[data-collaboration-roles-preview]").getByText("@architect", { exact: true }).waitFor({ state: "visible" });
      await page.locator("[data-collaboration-roles-preview]").scrollIntoViewIfNeeded();
      await shots("01b-only-collaboration-roles-on");
      await unified.locator(checkpointSwitch).click();
      await waitFor(page, (sel) => document.querySelector(sel)?.getAttribute("aria-checked") === "true", checkpointSwitch);
      await page.locator("[data-checkpoint-preview='after']").scrollIntoViewIfNeeded();
      await shots("01c-both-on-rewind-preview");

      // 02: the configured catalog, with both custom roles.
      await page.goto(base + "/settings?tab=models&view=uses");
      const catalog = page.locator("[data-collaboration-roles]");
      await catalog.waitFor({ state: "visible", timeout: 20000 });
      for (const role of ["@codeinsight", "@dev", "@fast", "@review", "@architect", "@qa"]) await catalog.getByText(role, { exact: true }).waitFor({ state: "visible" });
      assert.equal(await catalog.locator("[data-role-custom]").count(), 2, "two custom roles in the catalog");
      await catalog.scrollIntoViewIfNeeded();
      await shots("02-configured-role-catalog");

      // 03: Main Chat plan card (compact summary), Customize, then the real start and an auto-authorized read-only plan.
      await page.goto(base + "/persona/main-chat");
      await page.locator("[data-plan-pipeline-choice]").waitFor({ state: "visible", timeout: 20000 });
      assert.match((await page.locator("[data-plan-pipeline-summary]").textContent()) ?? "", /@codeinsight/);
      await page.locator("[data-plan-pipeline-choice]").scrollIntoViewIfNeeded();
      await shots("03a-main-plan-compact-summary");
      await page.locator("[data-plan-pipeline-customize]").click();
      await page.locator("[data-role-stage-composer]").waitFor({ state: "visible", timeout: 20000 });
      await page.locator('[data-composer-preset="custom"]').click();
      assert.equal(await page.locator("[data-composer-stage]").count(), 2, "the custom preset composes the two custom roles");
      assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1), true, "expanded composer does not overflow horizontally");
      await page.locator("[data-plan-pipeline-choice]").scrollIntoViewIfNeeded();
      await shots("03b-main-plan-expanded-composer");
      const startResponse = page.waitForResponse((r) => r.url().includes(`/task-plans/${planId}/start`) && r.request().method() === "POST");
      await page.locator("[data-plan-actions] button").first().click();
      await startResponse;
      const planTodo = await waitValue(async () => (await allTodos()).find((t) => t.plan_id === planId));
      const planPipe = await pipelineOf(planTodo.id);
      assert.deepEqual(planPipe.stages.map((s) => s.role), ["@architect", "@qa"]);
      made.push(planTodo.id);
      evidence.plans.push({ language: lang.key, mode: v.mode, plan: planId, todo: planTodo.id, roles: planPipe.stages.map((s) => s.role), state: planPipe.state });
      const auto = await seedReadonlyPlan(copy);
      const autoPlanId = String(auto.result).match(/plan_[0-9a-f]+/)?.[0];
      assert.ok(autoPlanId, `the auto-started plan named no plan id: ${String(auto.result).slice(0, 200)}`);
      const autoTodo = await waitValue(async () => (await allTodos()).find((t) => t.plan_id === autoPlanId && t.role_pipeline?.state === "running"), 30000);
      const autoPipe = await pipelineOf(autoTodo.id);
      assert.deepEqual(autoPipe.stages.map((s) => s.role), ["@codeinsight", "@architect"]);
      const openPlans = (await api("GET", "/api/v1/task-plans?conversation=main-chat")).plans ?? [];
      assert.equal(openPlans.some((p) => p.id === autoPlanId), false, "the read-only pipeline plan never waited on a card");
      made.push(autoTodo.id);
      evidence.autoStarts.push({ language: lang.key, mode: v.mode, plan: autoPlanId, result: auto.result, todo: autoTodo.id, roles: autoPipe.stages.map((s) => s.role), state: autoPipe.state, openCard: false });
      await page.locator("[data-assistant-actionbar]").scrollIntoViewIfNeeded();
      await page.locator("[data-chat-scroll]").first().evaluate((el) => { el.scrollTop = 0; });
      await page.waitForTimeout(300);
      await shots("03c-started-and-auto-readonly-pipeline");

      // 04: a Direction's concurrent topologies, then the Main Chat global In-progress tray.
      const dirResearch = await newTodo(copy.researchTitle, st.direction);
      const dirQa = await newTodo(copy.qaTitle, st.direction);
      const dirQuick = await newTodo(copy.quickTitle, st.direction);
      made.push(dirResearch, dirQa, dirQuick);
      const topo = topology(copy);
      await startPipeline(dirResearch, topo.research);
      await startPipeline(dirQa, topo.qaReview);
      await startPipeline(dirQuick, topo.quick);
      await receipt(dirQuick, { stage_index: 0, kind: "done", head: st.initial_fix, summary: copy.stagePrompts.fast });
      const sentBack = await receipt(dirQuick, { stage_index: 1, kind: "done", head: st.initial_fix, verdict: "changes", findings: [copy.finding], summary: copy.finding, rework_to_stage: 0 });
      assert.equal(sentBack.pipeline.state, "rework");
      await page.goto(base + "/persona/" + encodeURIComponent(st.direction));
      await page.locator("[data-direction-pipeline-strip]").waitFor({ state: "visible", timeout: 20000 });
      await waitFor(page, () => document.querySelectorAll("[data-direction-pipeline-card]").length === 3);
      await page.locator("[data-direction-pipeline-rework]").waitFor({ state: "visible" });
      assert.equal(await page.evaluate(() => [...document.querySelectorAll("[data-direction-pipeline-card]")].every((card) => (card.textContent || "").split("Rework").length <= 2)), true, "a rework card keeps one Rework badge");
      assert.equal(await page.evaluate(() => [...document.querySelectorAll("[data-direction-pipeline-cards] > div")].every((card) => card.getBoundingClientRect().height <= 80)), true, "each direction card stays two tight lines");
      await page.locator("[data-direction-pipeline-strip]").scrollIntoViewIfNeeded();
      await shots("04a-direction-concurrent-strip");
      // A plan-origin task with the full three-stage topology gives the global Main Chat tray an orange rework row.
      const trayPlan = `plan_${lang.key.replace(/-/g, "_")}_tray_${vi}`;
      await seedPlan(trayPlan, { ...copy, planTitle: copy.trayTitle });
      await api("POST", `/api/v1/task-plans/${encodeURIComponent(trayPlan)}/start`, {});
      const trayTodo = await waitValue(async () => (await allTodos()).find((t) => t.plan_id === trayPlan && t.role_pipeline));
      made.push(trayTodo.id);
      await receipt(trayTodo.id, { stage_index: 0, kind: "done", artifact_ref: "artifacts/tray-findings.md" });
      await receipt(trayTodo.id, { stage_index: 1, kind: "done", head: st.initial_fix, summary: copy.stagePrompts.implement });
      const trayRework = await receipt(trayTodo.id, { stage_index: 2, kind: "done", head: st.initial_fix, verdict: "changes", findings: [copy.finding], summary: copy.finding, rework_to_stage: 1 });
      assert.equal(trayRework.pipeline.state, "rework");
      evidence.trayReworks = [...(evidence.trayReworks ?? []), { language: lang.key, mode: v.mode, todo: trayTodo.id, finding: copy.finding }];
      await page.goto(base + "/persona/main-chat");
      const runningEntry = page.locator('[data-tray-entry="running"]');
      await runningEntry.waitFor({ state: "visible", timeout: 20000 });
      await runningEntry.click();
      await page.locator("[data-pipeline-pulse]").waitFor({ state: "visible", timeout: 20000 });
      await page.locator('[data-running-view="overview"]').click();
      await page.locator("[data-assistant-actionbar] [data-role-pipeline-mini]").first().waitFor({ state: "visible", timeout: 20000 });
      assert.ok(await page.locator("[data-assistant-actionbar] [data-role-pipeline-mini]").count() >= 2, "the global tray shows several pipelines");
      await page.locator('[data-role-pipeline-mini="rework"]').waitFor({ state: "visible", timeout: 20000 });
      await runningEntry.scrollIntoViewIfNeeded();
      await shots("04b-main-chat-global-running-tray");

      // 05: one real Agent task: the compact rail in the page and TaskPanel, and the real checkpoint rewind.
      const agentTodo = await newTodo(copy.agentTitle, "");
      made.push(agentTodo);
      await linkAgent(agentTodo, copy.agentTitle);
      let p = await startPipeline(agentTodo, topo.full);
      assert.equal(p.pipeline.state, "running");
      await openPanel(page);
      await waitFor(page, () => document.querySelector("aside[data-side-panel] [data-role-pipeline]")?.getAttribute("data-role-pipeline") === "running");
      const railBox = await page.locator("aside[data-side-panel] [data-role-pipeline]").first().boundingBox();
      assert.ok(railBox && railBox.height <= 56, `compact rail height ${railBox?.height}`);
      assert.equal(await page.evaluate(() => {
        const aside = document.querySelector("aside[data-side-panel]");
        const rail = aside?.querySelector("[data-role-pipeline]")?.getBoundingClientRect();
        const scroll = aside?.querySelector("[data-chat-scroll]")?.getBoundingClientRect();
        return !rail || !scroll || rail.bottom <= scroll.top + 1;
      }), true, "the rail sits above the transcript without overlap");
      await shots("05a-compact-agent-rail");
      p = await receipt(agentTodo, { stage_index: 0, kind: "done", artifact_ref: "artifacts/retry-findings.md" });
      assert.equal(p.pipeline.current, 1);
      const checkpointList = await api("GET", "/api/v1/sessions/demo/demo-session/checkpoints");
      assert.ok(checkpointList.checkpoints?.some((c) => c.turn === 1), "checkpoint came from the real node");
      await openPanel(page);
      await waitFor(page, () => document.querySelector('aside[data-side-panel] [data-role-stage="1"]')?.getAttribute("data-role-stage-current") === "true");
      await page.waitForTimeout(700);
      const panel = page.locator("aside[data-side-panel]");
      const bubble = panel.getByText(copy.rewindBubble, { exact: false }).first();
      await bubble.click({ button: "right" });
      await page.getByRole("menuitem", { name: copy.rewindMenu, exact: true }).click();
      await page.getByRole("menuitem", { name: copy.rewindCheckpoint }).hover();
      await page.getByText(copy.rewindDetail).waitFor({ state: "visible" });
      await shots("05b-checkpoint-rewind-menu");
      await dirty();
      const rewind = page.waitForResponse((r) => r.url().includes("/sessions/demo/demo-session/rewind") && r.request().method() === "POST");
      await page.getByRole("menuitem", { name: copy.rewindCheckpoint }).click();
      await page.getByRole("menuitem", { name: new RegExp(copy.rewindConfirm) }).click();
      const rewindBody = await (await rewind).json();
      evidence.rewinds.push({ language: lang.key, mode: v.mode, response: rewindBody });
      assert.equal(rewindBody.conversation_rewound, true);
      assert.ok(rewindBody.restored_count >= 1, "real files restored");
      assert.ok(rewindBody.backup_ref.includes("/pre-restore-"), "real safety snapshot ref");
      const after = await proof();
      evidence.proofs.push({ language: lang.key, mode: v.mode, ...after });
      assert.equal(after.head, st.head, "HEAD untouched");
      assert.equal(after.branch, "main");
      assert.ok(after.branches.includes(`main ${st.head}`), "main branch untouched");
      assert.ok(after.branches.includes(`rework ${st.rework_fix}`), "rework branch untouched");
      assert.ok(after.refs.some((r) => r.includes("/pre-restore-")), "pre-restore ref on disk");
      assert.match(after.retry, /limit = 3/);
      assert.match(after.retry, /stage 2/);
      assert.equal(after.debug, "", "the later untracked file was removed");
      await page.getByText(copy.rewindDone).waitFor({ state: "visible" });
      await shots("05c-atomic-rewind-done");
      evidence.checkpoints.push({ language: lang.key, mode: v.mode, response: checkpointList });

      // 06: rework, hot swap synced in both panes, the one-line pending state, and the disclosed handoff drawer.
      p = await receipt(agentTodo, { stage_index: 1, kind: "done", head: st.initial_fix, summary: copy.stagePrompts.implement });
      assert.equal(p.pipeline.current, 2);
      p = await receipt(agentTodo, { stage_index: 2, kind: "done", head: st.initial_fix, verdict: "changes", findings: [copy.finding], summary: copy.finding, rework_to_stage: 1 });
      assert.equal(p.pipeline.state, "rework");
      await openPanel(page);
      await waitFor(page, () => document.querySelector("aside[data-side-panel] [data-role-pipeline]")?.getAttribute("data-role-pipeline") === "rework");
      const findingLine = page.locator("aside[data-side-panel] [data-role-pipeline-findings]");
      await findingLine.waitFor({ state: "visible" });
      assert.ok((await findingLine.textContent() || "").includes(copy.finding));
      const reworkBox = await page.locator("aside[data-side-panel] [data-role-pipeline]").first().boundingBox();
      assert.ok(reworkBox && reworkBox.height <= 80, `rework rail height ${reworkBox?.height}`);
      await shots("06a-compact-rework-line");
      await panel.getByTestId("role-pipeline-hotswap").click();
      await page.getByRole("menuitem", { name: /@fast/ }).click();
      await page.waitForFunction(() => {
        const rails = [...document.querySelectorAll("[data-role-pipeline]")].filter((r) => r.offsetParent !== null);
        return rails.length >= 1 && rails.every((r) => (r.textContent || "").includes("@fast"));
      }, null, { timeout: 20000 });
      await shots("06b-hot-swap-synced-both-panes");
      p = await receipt(agentTodo, { stage_index: 1, kind: "done", head: st.rework_fix, summary: copy.stagePrompts.fast });
      assert.equal(p.pipeline.current, 2);
      p = await receipt(agentTodo, { stage_index: 2, kind: "done", head: st.rework_fix, verdict: "pass", summary: copy.stagePrompts.review });
      assert.equal(p.pipeline.state, "pending_review");
      await openPanel(page);
      await waitFor(page, () => document.querySelector("aside[data-side-panel] [data-role-pipeline]")?.getAttribute("data-role-pipeline") === "pending_review");
      assert.equal(await page.locator("aside[data-side-panel] [data-role-pipeline-findings]").count(), 0, "no stale rework caption");
      const pendingBox = await page.locator("aside[data-side-panel] [data-role-pipeline]").first().boundingBox();
      assert.ok(pendingBox && pendingBox.height <= 56, `pending rail height ${pendingBox?.height}`);
      await shots("06c-pending-review-single-line");
      await panel.locator("[data-role-pipeline-details-toggle]").click();
      await panel.locator("[data-role-pipeline-details]").waitFor({ state: "visible" });
      assert.ok((await panel.locator("[data-role-pipeline-details]").textContent() || "").includes(st.rework_fix.slice(0, 10)));
      await shots("06d-handoff-details-drawer");

      // 07: the passed task in the to-dos list is all green with no stale orange, and its detail uses the compact rail.
      await page.goto(base + "/todos");
      const passedMini = page.locator('[data-role-pipeline-mini="pending_review"]').first();
      await passedMini.waitFor({ state: "visible", timeout: 20000 });
      assert.equal((await passedMini.textContent() || "").includes("!"), false, "the passed mini rail has no sent-back bang");
      assert.equal(await passedMini.locator("[data-role-pipeline-mini-finding]").count(), 0, "no stale finding in the passed mini rail");
      const passedStages = await passedMini.evaluate((el) => [...el.querySelectorAll("[data-mini-stage]")].filter((s) => (s.textContent || "").includes("@")).map((s) => ({ text: s.textContent || "", cls: s.className })));
      assert.equal(passedStages.length, 3, "all three passed stages are drawn");
      assert.equal(passedStages.every((s) => s.text.includes("✓") && s.cls.includes("green") && !s.text.includes("!")), true, "every passed stage is green and none is sent back");
      await shots("07a-todos-list-passed-green");
      await page.goto(base + "/todos/" + encodeURIComponent(agentTodo));
      await page.locator("[data-role-pipeline]").waitFor({ state: "visible", timeout: 20000 });
      const detailBox = await page.locator("[data-role-pipeline]").first().boundingBox();
      assert.ok(detailBox && detailBox.height <= 56, `detail rail height ${detailBox?.height}`);
      await shots("07b-todo-detail-compact-rail");

      // 07c: the same task in the Tasks kernel workspace: the compact trail on the Kanban card and board row, then the
      // same rail inside the slide-over task detail. The summary is the projected role_pipeline, not a per-card request.
      await page.goto(base + "/tasks");
      if (v.viewport.width < 700) {
        // A phone opens the flat list; the same projected summary and full rail must follow there.
        await page.locator('[data-testid="tw-switch-basic"]').click();
        const listRow = page.locator(`[data-task-row="${agentTodo}"]`);
        await listRow.waitFor({ state: "visible", timeout: 30000 });
        await listRow.locator("xpath=..").locator("[data-role-pipeline-mini]").waitFor({ state: "visible", timeout: 20000 });
        assert.equal(await listRow.locator("xpath=..").locator("[data-role-pipeline-mini]").count(), 1, "the phone list row carries the projected trail");
        await listRow.click();
        await page.locator(`[data-testid="task-detail-view"] [data-role-pipeline-rail]`).waitFor({ state: "visible", timeout: 20000 });
      } else {
        await page.locator('[data-testid="task-workspace-board"]').waitFor({ state: "visible", timeout: 30000 });
        await page.locator('[data-testid="tw-overview-mode-board"]').click();
        const kanbanCard = page.locator(`[data-testid="tw-kanban-card"][data-task-id="${agentTodo}"]`);
        await kanbanCard.waitFor({ state: "visible", timeout: 30000 });
        await kanbanCard.locator("[data-role-pipeline-mini]").waitFor({ state: "visible", timeout: 20000 });
        assert.equal(await kanbanCard.locator("[data-role-pipeline-mini]").count(), 1, "the Kanban card carries the projected trail");
        assert.equal(await page.locator(`[data-tw-task="${agentTodo}"] [data-role-pipeline-mini]`).count(), 1, "the board row carries the projected trail");
        await kanbanCard.click();
        await page.locator('[data-testid="tw-kanban-drawer"] [data-role-pipeline-rail]').waitFor({ state: "visible", timeout: 20000 });
      }
      await shots("07c-task-workspace-kanban-and-detail");
      if (v.viewport.width >= 700) await page.locator('[data-testid="tw-kanban-drawer-close"]').click();

      // 08: both switches off. No pipeline, checkpoint or role-catalog request may be made, and no rail is drawn.
      await settings(false, false);
      const offRequests = [];
      page.on("request", (r) => { const u = new URL(r.url()); if (u.pathname.startsWith("/api/") && /pipeline|checkpoints|collaboration-roles/.test(u.pathname)) offRequests.push(u.pathname); });
      await page.goto(base + "/settings?tab=labs");
      await page.locator("[data-collaboration-roles-preview]").scrollIntoViewIfNeeded();
      await page.waitForTimeout(800);
      await shots("08a-unified-labs-off-again");
      await page.goto(base + "/persona/" + encodeURIComponent(st.direction));
      await page.waitForTimeout(900);
      assert.equal(await page.locator("[data-direction-pipeline-strip]").count(), 0, "no direction strip while off");
      await page.goto(base + "/s/demo/demo-session");
      await page.locator('[data-injected="task_notice"]').first().waitFor({ state: "visible" });
      await page.locator('[data-injected="task_notice"]').first().click();
      await page.locator("aside[data-side-panel] textarea").first().waitFor({ state: "visible" });
      assert.equal(await page.locator("[data-role-pipeline]").count(), 0, "no stage rail while off");
      assert.equal(await page.locator("[data-role-pipeline-mini]").count(), 0, "no mini rail while off");
      assert.deepEqual(offRequests, [], "off must make no pipeline/checkpoint/role request");
      await shots("08b-agent-default-unchanged");

      // 08c: the Tasks kernel stays on, but with collaboration_roles off its rows, cards and detail draw no trail and
      // read no pipeline or role catalog.
      await page.goto(base + "/tasks");
      if (v.viewport.width < 700) {
        await page.locator('[data-testid="tw-switch-basic"]').click();
        const offRow = page.locator(`[data-task-row="${agentTodo}"]`);
        await offRow.waitFor({ state: "visible", timeout: 30000 });
        assert.equal(await page.locator("[data-role-pipeline-mini]").count(), 0, "no phone list trail while off");
        await offRow.click();
        await page.locator('[data-testid="task-detail-view"]').waitFor({ state: "visible", timeout: 20000 });
        assert.equal(await page.locator("[data-testid='task-detail-view'] [data-role-pipeline]").count(), 0, "no phone detail rail while off");
      } else {
        await page.locator('[data-testid="task-workspace-board"]').waitFor({ state: "visible", timeout: 30000 });
        await page.locator('[data-testid="tw-overview-mode-board"]').click();
        const offCard = page.locator(`[data-testid="tw-kanban-card"][data-task-id="${agentTodo}"]`);
        await offCard.waitFor({ state: "visible", timeout: 30000 });
        assert.equal(await page.locator("[data-role-pipeline-mini]").count(), 0, "no task-workspace trail while off");
        await offCard.click();
        await page.locator('[data-testid="tw-kanban-drawer"] [data-testid="task-detail-view"]').waitFor({ state: "visible", timeout: 20000 });
        assert.equal(await page.locator('[data-testid="tw-kanban-drawer"] [data-role-pipeline]').count(), 0, "no detail rail while off");
      }
      assert.deepEqual(offRequests, [], "off must keep making no pipeline/checkpoint/role request");
      await shots("08c-task-workspace-collab-off");

      assert.deepEqual(errors, [], `page errors in ${lang.key}/${v.mode}`);
      assert.deepEqual(consoleErrors, [], `console errors in ${lang.key}/${v.mode}`);
      variant.apiRequests = apiRequests;
      variant.offRequests = offRequests;
      variant.errors = errors;
      variant.consoleErrors = consoleErrors;
      variant.todos = made;
      evidence.variants.push(variant);
      for (const id of made) await api("DELETE", `/api/v1/todos/${encodeURIComponent(id)}`).catch(() => {});
      await context.close();
    }
  }
  writeFileSync(join(OUT, "live-run.json"), JSON.stringify(evidence, null, 2));
  await rm(join(OUT, "live-failure.log"), { force: true });
  console.log("LIVE_DEMO_V3_OK", evidence.variants.length, "variants", evidence.rewinds.length, "real rewinds", evidence.plans.length, "plan pipelines", evidence.autoStarts.length, "auto starts");
} catch (error) {
  await rm(join(OUT, "live-failure.log"), { force: true });
  writeFileSync(join(OUT, "live-failure.log"), fixtureLog + "\n" + (error?.stack ?? String(error)));
  throw error;
} finally {
  await browser.close();
  try { await fetch(base + "/__fixture/stop", { method: "POST" }); } catch {}
  await new Promise((done) => { if (fixture.exitCode !== null) done(); else { fixture.once("exit", done); setTimeout(() => { fixture.kill("SIGTERM"); done(); }, 3000); } });
  logStream.end();
  await rm(scratch, { recursive: true, force: true }).catch(() => {});
}
