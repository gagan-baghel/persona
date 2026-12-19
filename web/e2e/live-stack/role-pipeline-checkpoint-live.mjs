// Real live-stack Edge demo for collaboration roles and checkpoint rewind. It builds a disposable copy of server/,
// starts the real Hub, a real assistant.Service on its bus and a real node.Node over a temporary Git repository, and
// serves the compiled Web build. No Playwright route interception of /api/v1 is installed; the only fixture answers are
// the Go fixture's shell routes (managers, optional catalogs) and a node-boundary stand-in for a Claude TUI's
// conversation rewind and transcript. Checkpoint capture/list/restore and every pipeline route are production code.
//
// Usage: node web/e2e/live-stack/role-pipeline-checkpoint-live.mjs [port]
import { chromium } from "playwright-core";
import { mkdirSync, writeFileSync } from "node:fs";
import { cp, copyFile, mkdtemp, rm } from "node:fs/promises";
import { execFileSync, spawn } from "node:child_process";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { tmpdir } from "node:os";
import assert from "node:assert/strict";

const web = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const repo = resolve(web, "..");
const OUT = "/tmp/persona-demo-screenshots/multi-role-checkpoint-demo";
const TOKEN = "live-demo-token";
const port = Number(process.argv[2] || process.env.WEB_LIVE_PORT || 18984);
mkdirSync(OUT, { recursive: true });
const scratch = await mkdtemp(join(tmpdir(), "persona-live-stack-"));
const logPath = join(scratch, "fixture.log");
const evidence = {
  base: `http://127.0.0.1:${port}`,
  noPlaywrightRouteInterception: true,
  head: execFileSync("git", ["rev-parse", "HEAD"], { cwd: repo, encoding: "utf8" }).trim(),
  webChanges: execFileSync("git", ["status", "--porcelain", "--", "web/src"], { cwd: repo, encoding: "utf8" }).trim().split("\n").filter(Boolean).length,
  mockedRoutes: [], variants: [], consoleErrors: [], pageErrors: [], rewinds: [], checkpoints: [], proofs: [],
};

// Build the fixture in a disposable copy, as web/e2e/agents_hub_test.go is built, so neither the repo nor any real
// node, hub or database is touched. The test process gives node.New a temporary HOME itself.
await cp(join(repo, "server"), join(scratch, "server"), { recursive: true });
await cp(join(repo, "sdk/go"), join(scratch, "sdk/go"), { recursive: true });
await copyFile(join(web, "e2e/live-stack/fixture/hub_fixture_test.go"), join(scratch, "server/internal/hub/web_live_fixture_test.go"));
await copyFile(join(web, "e2e/live-stack/fixture/node_export.go"), join(scratch, "server/internal/node/web_fixture_export.go"));
await copyFile(join(web, "e2e/live-stack/fixture/assistant_export.go"), join(scratch, "server/internal/assistant/web_fixture_export.go"));
const env = { ...process.env, WEB_LIVE_DIST: join(web, "dist"), WEB_LIVE_PORT: String(port), GOTMPDIR: scratch };
delete env.PERSONA_TEST_DATABASE_URL;
delete env.PERSONA_TEST_POSTGRES_BIN;
await run("go", ["test", "-c", "-o", join(scratch, "hub.test"), "./internal/hub"], join(scratch, "server"), 240_000);
const fixture = spawn(join(scratch, "hub.test"), ["-test.run=^TestWebLiveFixture$", "-test.v", "-test.timeout=21m"], { env, cwd: scratch, stdio: ["ignore", "pipe", "pipe"] });
let fixtureLog = "";
const logStream = (await import("node:fs")).createWriteStream(logPath);
fixture.stdout.on("data", (d) => { fixtureLog += d; logStream.write(d); });
fixture.stderr.on("data", (d) => { fixtureLog += d; logStream.write(d); });
await waitReady(fixture, () => fixtureLog, 45_000);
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
  const headers = { Authorization: 'Bearer ' + TOKEN };
  if (manager) headers['X-Persona-Manager'] = 'assistant';
  if (body !== undefined) headers['Content-Type'] = 'application/json';
  const res = await fetch(base + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
  const text = await res.text();
  let data; try { data = JSON.parse(text); } catch { data = text; }
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text.slice(0, 300)}`);
  return data;
}
async function state() { return await (await fetch(base + '/__fixture/state')).json(); }
async function proof() { return await (await fetch(base + '/__fixture/proof')).json(); }
async function setTodo(id) { await fetch(base + '/__fixture/todo?id=' + encodeURIComponent(id)); }
async function dirty() { await (await fetch(base + '/__fixture/dirty')).json(); }

const stages = [
  { id: 'investigate', kind: 'investigate', role: '@codeinsight', runtime: 'claude', prompt: 'Find the failing path, the smallest safe fix and the tests that prove it.', contract: { artifact: true } },
  { id: 'implement', kind: 'implement', role: '@dev', runtime: 'claude', prompt: 'Implement the fix in this task\'s isolated worktree, add the regression test, and commit it.', contract: { commit: true } },
  { id: 'review', kind: 'review', role: '@review', runtime: 'claude', prompt: 'Review exactly the reported commit and pass it, or send it back.', contract: { commit: true, verdict: true } },
];

async function settings(collaboration, checkpoint) {
  const cur = await api('GET', '/api/v1/assistant');
  return await api('PUT', '/api/v1/assistant', {
    collaboration_roles: collaboration, workspace_checkpoint_rewind: checkpoint,
    expected_collaboration_roles: cur.collaboration_roles === true,
    expected_workspace_checkpoint_rewind: cur.workspace_checkpoint_rewind === true,
  });
}
async function newTodo() {
  const t = await api('POST', '/api/v1/todos', {
    title: 'Fix the flaky retry loop',
    notes: 'The retry counter never resets after a transient failure. It should keep the 3-attempt limit.',
  });
  const id = t.todo.id;
  await api('PUT', `/api/v1/todos/${encodeURIComponent(id)}/agents/demo/demo-session`, {});
  await setTodo(id);
  return id;
}
async function startPipeline(id) {
  return await api('POST', `/api/v1/todos/${encodeURIComponent(id)}/pipeline`, { max_rework_rounds: 2, stages });
}
async function receipt(id, r) {
  return await api('POST', `/api/v1/todos/${encodeURIComponent(id)}/pipeline/receipt`, { receipt: r });
}

async function waitFor(page, fn, arg, timeout = 20000) {
  await page.waitForFunction(fn, arg, { timeout });
}
async function shot(page, name) {
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(250);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}
async function openPanel(page) {
  await page.goto(base + '/s/demo/demo-session');
  await page.locator('[data-injected="task_notice"]').first().waitFor({ state: 'visible' });
  await page.locator('[data-injected="task_notice"]').first().click();
  await page.locator('aside[data-side-panel]').waitFor({ state: 'visible' });
  await page.locator('aside[data-side-panel] [data-role-pipeline]').waitFor({ state: 'visible' });
}

const VARIANTS = [
  { mode: 'desktop-light', viewport: { width: 1440, height: 900 }, theme: 'light' },
  { mode: 'desktop-dark', viewport: { width: 1440, height: 900 }, theme: 'dark' },
  { mode: 'mobile-light', viewport: { width: 390, height: 844 }, theme: 'light' },
  { mode: 'mobile-dark', viewport: { width: 390, height: 844 }, theme: 'dark' },
].slice(0, Number(process.env.WEB_LIVE_VARIANTS || 4));

const browser = await chromium.launch({ channel: 'msedge', headless: true });
try {
  for (const v of VARIANTS) {
    const st = await state();
    assert.ok(/^[0-9a-f]{40}$/.test(st.initial_fix), 'real initial fix commit');
    assert.ok(/^[0-9a-f]{40}$/.test(st.rework_fix), 'real rework commit');
    assert.notEqual(st.initial_fix, st.rework_fix);
    await settings(false, false);
    const context = await browser.newContext({ viewport: v.viewport, deviceScaleFactor: 2, locale: 'en-US', colorScheme: v.theme });
    await context.addInitScript(({ theme }) => {
      localStorage.setItem('persona.token', 'live-demo-token');
      localStorage.setItem('persona.language', 'en');
      localStorage.setItem('persona.theme', theme);
    }, { theme: v.theme });
    const page = await context.newPage();
    const apiRequests = [];
    const errors = [];
    const consoleErrors = [];
    page.on('pageerror', (e) => errors.push(e.message));
    page.on('console', (m) => {
      const text = m.text();
      if (m.type() === 'error' && !text.startsWith('Failed to load resource:')) consoleErrors.push(text);
    });
    page.on('request', (r) => { const u = new URL(r.url()); if (u.pathname.startsWith('/api/v1')) apiRequests.push(`${r.method()} ${u.pathname}${u.search}`); });
    const variant = { mode: v.mode, initialFix: st.initial_fix, reworkFix: st.rework_fix, checkpoint: st.checkpoint_ref, head: st.head };

    // 01: both switches off, then on from the real Labs form (real CAS profile writes).
    await page.goto(base + '/settings?tab=labs');
    const unified = page.locator('[data-configuration="assistant-collaboration-workspace"]');
    const rolesSwitch = '[data-configuration-field="collaboration_roles"] [role="switch"]';
    const checkpointSwitch = '[data-configuration-field="workspace_checkpoint_rewind"] [role="switch"]';
    await unified.waitFor({ state: 'visible' });
    await unified.scrollIntoViewIfNeeded();
    await shot(page, `01a-labs-switches-off-${v.mode}`);
    await unified.locator(rolesSwitch).click();
    await unified.locator(checkpointSwitch).click();
    await waitFor(page, (sel) => document.querySelector(sel)?.getAttribute('aria-checked') === 'true', rolesSwitch);
    await waitFor(page, (sel) => document.querySelector(sel)?.getAttribute('aria-checked') === 'true', checkpointSwitch);
    await page.locator('[data-collaboration-roles-preview]').scrollIntoViewIfNeeded();
    await shot(page, `01b-labs-switches-on-${v.mode}`);
    await page.locator('[data-checkpoint-rewind-preview]').scrollIntoViewIfNeeded();
    await page.locator('[data-checkpoint-preview="after"]').waitFor({ state: 'visible' });
    await shot(page, `01c-checkpoint-preview-on-${v.mode}`);

    // 02: the real role catalog, from the manager's GET /assistant/collaboration-roles.
    await page.goto(base + '/settings?tab=models&view=uses');
    const catalog = page.locator('[data-collaboration-roles]');
    await catalog.waitFor({ state: 'visible', timeout: 20000 });
    for (const role of ['@codeinsight', '@dev', '@fast', '@review']) await catalog.getByText(role, { exact: true }).waitFor({ state: 'visible' });
    await catalog.scrollIntoViewIfNeeded();
    await shot(page, `02-roles-catalog-${v.mode}`);

    // Seed a real to-do and its real pipeline for this variant.
    const todo = await newTodo();
    variant.todo = todo;
    let p = await startPipeline(todo);
    assert.equal(p.pipeline.state, 'running');
    assert.equal(p.pipeline.current, 0);
    await openPanel(page);
    await waitFor(page, () => document.querySelector('aside[data-side-panel] [data-role-pipeline]')?.getAttribute('data-role-pipeline') === 'running');
    await waitFor(page, () => document.querySelector('[data-role-stage="0"]')?.getAttribute('data-role-stage-current') === 'true');
    await shot(page, `03-pipeline-stage1-investigate-${v.mode}`);

    // 04: a real receipt moves the durable document to stage 2; the real node lists the checkpoint.
    p = await receipt(todo, { stage_index: 0, kind: 'done', artifact_ref: 'artifacts/retry-findings.md' });
    assert.equal(p.pipeline.current, 1);
    const checkpointList = await api('GET', '/api/v1/sessions/demo/demo-session/checkpoints');
    assert.ok(checkpointList.checkpoints?.some((c) => c.turn === 1), 'checkpoint came from the real node');
    await openPanel(page);
    await waitFor(page, () => document.querySelector('[data-role-stage="1"]')?.getAttribute('data-role-stage-current') === 'true');
    await page.waitForTimeout(800);
    const panel = page.locator('aside[data-side-panel]');
    const bubble = panel.getByText('Keep the 3-attempt limit and show me the regression test.', { exact: false }).first();
    await bubble.click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'Rewind to here', exact: true }).click();
    await page.getByRole('menuitem', { name: /Code and conversation \(checkpoint\)/ }).hover();
    await page.getByText('turn 1 · 2 files changed', { exact: true }).waitFor({ state: 'visible' });
    await shot(page, `04-pipeline-stage2-worktree-and-rewind-menu-${v.mode}`);
    evidence.checkpoints.push({ mode: v.mode, response: checkpointList });

    // 05: the real atomic route: conversation rewound first, then real files restored with a real backup ref.
    await dirty();
    const rewind = page.waitForResponse((r) => r.url().includes('/sessions/demo/demo-session/rewind') && r.request().method() === 'POST');
    await page.getByRole('menuitem', { name: /Code and conversation \(checkpoint\)/ }).click();
    await page.getByRole('menuitem', { name: /Rewind the conversation and restore the files/ }).click();
    const rewindBody = await (await rewind).json();
    evidence.rewinds.push({ mode: v.mode, response: rewindBody });
    assert.equal(rewindBody.conversation_rewound, true);
    assert.ok(rewindBody.restored_count >= 1, 'real files restored');
    assert.ok(rewindBody.backup_ref.includes('/pre-restore-'), 'real safety snapshot ref');
    const after = await proof();
    evidence.proofs.push({ mode: v.mode, ...after });
    assert.equal(after.head, st.head, 'HEAD untouched');
    assert.equal(after.branch, 'main');
    assert.ok(after.branches.includes(`main ${st.head}`), 'main branch untouched');
    assert.ok(after.branches.includes(`rework ${st.rework_fix}`), 'rework branch untouched');
    assert.ok(after.refs.some((r) => r.includes('/pre-restore-')), 'pre-restore ref on disk');
    assert.match(after.retry, /limit = 3/);
    assert.match(after.retry, /stage 2/);
    assert.equal(after.debug, '', 'the later untracked file was removed');
    await page.getByText(/Conversation rewound; \d+ files restored/).waitFor({ state: 'visible' });
    const composer = panel.locator('textarea').first();
    assert.equal(await composer.inputValue(), 'Keep the 3-attempt limit and show me the regression test.');
    await shot(page, `05-atomic-rewind-done-${v.mode}`);

    // 06: a real review rework, carrying a real commit SHA and findings.
    p = await receipt(todo, { stage_index: 1, kind: 'done', head: st.initial_fix, summary: 'reset the retry counter' });
    assert.equal(p.pipeline.current, 2);
    p = await receipt(todo, { stage_index: 2, kind: 'done', head: st.initial_fix, verdict: 'changes', findings: ['the second attempt still leaks the timer'], summary: 'the retry is fixed but the timer leak remains' });
    assert.equal(p.pipeline.state, 'rework');
    assert.equal(p.pipeline.current, 1);
    assert.equal(p.pipeline.rework_rounds, 1);
    await openPanel(page);
    await waitFor(page, () => document.querySelector('aside[data-side-panel] [data-role-pipeline]')?.getAttribute('data-role-pipeline') === 'rework');
    await waitFor(page, () => (document.querySelector('aside[data-side-panel] [data-role-pipeline-findings]')?.textContent || '').includes('the second attempt still leaks the timer'));
    await shot(page, `06-pipeline-stage3-review-rework-${v.mode}`);

    // 07: the real in-task hot swap, then the real rework fix and final accepted review.
    await panel.getByTestId('role-pipeline-hotswap').click();
    await page.getByRole('menuitem', { name: /@fast/ }).click();
    await page.getByText(/This stage now runs as @fast/).waitFor({ state: 'visible' });
    await panel.locator('[data-role-pipeline-hotswap-receipt]').getByText(/@dev → @fast/).waitFor({ state: 'visible' });
    await shot(page, `07a-in-task-role-hotswap-${v.mode}`);
    p = await receipt(todo, { stage_index: 1, kind: 'done', head: st.rework_fix, summary: 'keep the 3-attempt limit and add the regression test' });
    assert.equal(p.pipeline.current, 2);
    p = await receipt(todo, { stage_index: 2, kind: 'done', head: st.rework_fix, verdict: 'pass', summary: 'the exact rework commit passes' });
    assert.equal(p.pipeline.state, 'pending_review');
    await openPanel(page);
    await waitFor(page, () => document.querySelector('aside[data-side-panel] [data-role-pipeline]')?.getAttribute('data-role-pipeline') === 'pending_review');
    await panel.locator('[data-role-pipeline-passed]').waitFor({ state: 'visible' });
    await shot(page, `07b-pipeline-complete-${v.mode}`);

    // 08: switches off. No pipeline, checkpoint or role-catalog request may be made.
    await settings(false, false);
    const offRequests = [];
    page.on('request', (r) => { const u = new URL(r.url()); if (u.pathname.startsWith('/api/') && /pipeline|checkpoints|collaboration-roles/.test(u.pathname)) offRequests.push(u.pathname); });
    await page.goto(base + '/settings?tab=labs');
    await page.locator('[data-configuration="assistant-collaboration-workspace"]').scrollIntoViewIfNeeded();
    await page.waitForTimeout(1000);
    await shot(page, `08a-labs-off-unchanged-${v.mode}`);
    await page.goto(base + '/s/demo/demo-session');
    await page.locator('[data-injected="task_notice"]').first().waitFor({ state: 'visible' });
    await page.locator('[data-injected="task_notice"]').first().click();
    await page.locator('aside[data-side-panel] textarea').first().waitFor({ state: 'visible' });
    await page.locator('[data-role-pipeline]').waitFor({ state: 'detached', timeout: 3000 }).catch(() => {});
    assert.equal(await page.locator('[data-role-pipeline]').count(), 0, 'no stage rail while off');
    assert.deepEqual(offRequests, [], 'off must make no pipeline/checkpoint/role request');
    await shot(page, `08b-task-default-unchanged-${v.mode}`);

    assert.deepEqual(errors, [], `page errors in ${v.mode}`);
    assert.deepEqual(consoleErrors, [], `console errors in ${v.mode}`);
    variant.apiRequests = apiRequests;
    variant.offRequests = offRequests;
    variant.errors = errors;
    variant.consoleErrors = consoleErrors;
    evidence.variants.push(variant);

    // Clean this variant's to-do; the next variant makes its own.
    await api('DELETE', `/api/v1/todos/${encodeURIComponent(todo)}`).catch(() => {});
    await context.close();
  }
  writeFileSync(join(OUT, "live-run.json"), JSON.stringify(evidence, null, 2));
  console.log("LIVE_DEMO_OK", evidence.variants.length, "variants", evidence.rewinds.length, "real rewinds");
} catch (error) {
  writeFileSync(join(OUT, "live-failure.log"), fixtureLog + "\n" + (error?.stack ?? String(error)));
  throw error;
} finally {
  await browser.close();
  try { await fetch(base + "/__fixture/stop", { method: "POST" }); } catch {}
  await new Promise((done) => { if (fixture.exitCode !== null) done(); else { fixture.once("exit", done); setTimeout(() => { fixture.kill("SIGTERM"); done(); }, 3000); } });
  logStream.end();
  await rm(scratch, { recursive: true, force: true }).catch(() => {});
}
