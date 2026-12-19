// The collaboration role pipeline and the atomic checkpoint rewind, end to end in the compiled web app: the Labs
// switches, the role catalog, the live stage rail, an in-task role hot-swap, and the Rewind menu's checkpoint path.
// The suite also captures the demo screenshots under /tmp/persona-demo-screenshots/multi-role-checkpoint-demo.
import { mkdirSync } from "node:fs";
import type { Page } from "@playwright/test";
import { AGENT_ID, AT, expect, MAIN_ID, MAIN_SESSION, MACHINE, test } from "./fixtures/mock-hub";
import type { RolePipeline, RolePipelineStage } from "../../src/lib/role-pipeline";
import type { Todo } from "../../src/lib/todos";

const OUT = "/tmp/persona-demo-screenshots/multi-role-checkpoint-demo";
const HEAD = "9f2c4a1d7e8b0c3d5f6a7b8c9d0e1f2a3b4c5d6e";
const HEAD2 = "4b7d9e1f3a5c7e9b1d3f5a7c9e1b3d5f7a9c1e3b";
const TASK_ID = "fix-retry";
const DESKTOP = { width: 1440, height: 900 };
const MOBILE = { width: 390, height: 844 };

const stages: RolePipelineStage[] = [
  { id: "investigate", kind: "investigate", role: "@codeinsight", runtime: "claude", readonly: true, prompt: "Find the failing path, the smallest safe fix and the tests that prove it.", contract: { artifact: true } },
  { id: "implement", kind: "implement", role: "@dev", runtime: "claude", worktree: true, prompt: "Implement the fix in this task's isolated worktree and commit it.", contract: { commit: true } },
  { id: "review", kind: "review", role: "@review", runtime: "claude", prompt: "Review exactly the reported commit and pass it, or send it back.", contract: { commit: true, verdict: true } },
];

function pipeline(state: RolePipeline["state"], current: number, extra: Partial<RolePipeline> = {}): RolePipeline {
  return {
    todo_id: TASK_ID, title: "Bug fix · flaky retry loop", stages, max_rework_rounds: 2, state, current,
    rework_rounds: 0, attempts: [], reworks: [], hot_swaps: [], stage_heads: ["", "", ""],
    created_at: AT, updated_at: AT, revision: 1, ...extra,
  };
}

/** The task list's compact pipeline projection, as the hub sends it beside each to-do. */
function pipelineSummary(p: RolePipeline) {
  return {
    state: p.state, current: p.current, total: p.stages.length, rework_rounds: p.rework_rounds,
    max_rework_rounds: p.max_rework_rounds, updated_at: p.updated_at,
    stages: p.stages.map((s, i) => ({ id: s.id, kind: s.kind, role: s.role, runtime: s.runtime, current: i === p.current })),
  };
}

const stagesDone = {
  0: { stage_index: 0, role: "@codeinsight", kind: "done", round: 1, artifact_ref: "artifacts/retry-findings.md", accepted: true, at: AT },
  1: { stage_index: 1, role: "@dev", kind: "done", round: 1, head: HEAD, accepted: true, at: AT },
};

const todo: Todo = {
  id: TASK_ID,
  title: "Fix the flaky retry loop",
  notes: "The retry counter never resets after a transient failure. It should keep the 3-attempt limit.",
  origin: MAIN_ID,
  created_at: AT,
  updated_at: AT,
  agents: [{ machine_id: MACHINE.id, session_id: AGENT_ID, linked_at: AT, title: "Fix the flaky retry loop", cwd: "/demo/project", agent: "claude" }],
  supervision: {
    supervisor: MAIN_ID, state: "needs_user",
    reviews: [{ at: AT, verdict: "needs_user", reason: "Should the fix keep the 3-attempt limit or make it configurable?" }],
  },
  phase: "working",
  view: { phase: "ready", section: "needs_you", reason: "needs_user", rank: 0 },
} as Todo;

const agentSession = {
  ...MAIN_SESSION, session_id: AGENT_ID, title: "Fix the flaky retry loop", name: "Fix the flaky retry loop", assistant: false,
  agent: "claude", state: "idle", status: "idle", cwd: "/demo/project", started_by_persona: true,
  capabilities: { send: true, interrupt: true, approve: true, rewind: true, rewind_code: true, edit_in_place: true },
};

const agentItems = {
  items: [
    { id: "u1#0", seq: 1, role: "user", kind: "text", text: "Fix the flaky retry loop and prove it with the regression test.", ts: AT },
    { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "Stage 2: the retry counter now resets on a successful attempt; the regression test passes.", ts: AT },
    { id: "u2#0", seq: 3, role: "user", kind: "text", text: "Keep the 3-attempt limit and show me the regression test.", ts: AT },
    { id: "a2#0", seq: 4, role: "assistant", kind: "text", text: "The limit is unchanged; the test is in place.", ts: AT },
  ],
  has_more: false,
};

const checkpoints = [
  { turn: 1, ref: "refs/persona/checkpoints/agent-side/1", hash: HEAD, created_at: AT, changed: 2 },
  { turn: 2, ref: "refs/persona/checkpoints/agent-side/2", hash: HEAD2, created_at: AT, changed: 1 },
];

const roles = [
  { role: "@codeinsight", name: "Code Insight", purpose: "Read-only investigation that hands on an artifact.", kind: "investigate", runtime: "claude", readonly: true },
  { role: "@dev", name: "Developer", purpose: "Implements the change in an isolated worktree.", kind: "implement", runtime: "claude", worktree: true },
  { role: "@fast", name: "Fast Fixer", purpose: "Small, well-scoped changes on the faster runtime.", kind: "implement", runtime: "codex", worktree: true },
  { role: "@review", name: "Reviewer", purpose: "Checks the exact commit and passes it or sends it back.", kind: "review", runtime: "claude" },
];

interface DemoState {
  settings: Record<string, unknown>;
  pipeline: RolePipeline | null;
  requests: string[];
  rewinds: number;
}

function demoState(state: RolePipeline["state"] = "running", current = 0, extra: Partial<RolePipeline> = {}, collaboration = true, checkpoint = true): DemoState {
  return {
    settings: {
      manager: "assistant", machine_id: MACHINE.id, main: MAIN_ID, launcher: "claude", timezone: "UTC",
      conversations: [MAIN_SESSION], tasks: [], memory: [], todos_v2: true,
      collaboration_roles: collaboration, workspace_checkpoint_rewind: checkpoint,
    },
    pipeline: pipeline(state, current, extra),
    requests: [], rewinds: 0,
  };
}

function apiFor(state: DemoState) {
  const save = (body: unknown) => {
    const b = body as Record<string, unknown>;
    for (const key of ["collaboration_roles", "workspace_checkpoint_rewind"]) {
      if (typeof b[key] === "boolean") state.settings[key] = b[key];
    }
  };
  return ({ path, method, body }: { path: string; method: string; body: unknown }) => {
    state.requests.push(`${method} ${path}`);
    if (path === "/assistant") {
      if (method === "PUT" || method === "PATCH") save(body);
      return { body: state.settings };
    }
    if (path === "/assistant/collaboration-roles") return { body: { roles } };
    if (path === "/managers") return { body: { managers: [{ id: "assistant", name: "Persona", online: true, builtin: true, default: true }], default: "assistant" } };
    if (path === "/looks") return { body: { looks: [], current: { id: null, effective: "builtin" } } };
    if (path === "/launchers/discover") return { body: { models: [] } };
    if (path === `/machines/${MACHINE.id}/claude-dirs`) return { body: { dirs: [], blocked: [], home: "/Users/demo", live: false } };
    if (path === "/model-config") {
      return { body: { purposes: [{ id: "supervise", name: "Background supervisor", group: "persona", kind: "api", override: {}, effective: {}, revision: 1 }], providers: [] } };
    }
    if (path === "/todos") return { body: { todos: [state.pipeline ? { ...todo, role_pipeline: pipelineSummary(state.pipeline) } : todo] } };
    if (path === `/todos/${TASK_ID}`) return { body: { todo: { ...todo, ...(state.pipeline ? { role_pipeline: pipelineSummary(state.pipeline), phase: state.pipeline.state === "pending_review" ? "reviewing" : "working" } : {}) } } };
    if (path === "/sessions") return { body: { sessions: [MAIN_SESSION, agentSession] } };
    if (path === `/sessions/${MACHINE.id}/${AGENT_ID}`) return { body: { session: agentSession } };
    if (path === `/sessions/${MACHINE.id}/${AGENT_ID}/items`) return { body: agentItems };
    if (path === `/sessions/${MACHINE.id}/${AGENT_ID}/checkpoints`) return { body: { checkpoints } };
    if (path === `/sessions/${MACHINE.id}/${AGENT_ID}/rewind` && method === "POST") {
      state.rewinds++;
      return {
        body: {
          prompt: "Keep the 3-attempt limit and show me the regression test.", restore: "code_and_conversation",
          code_restored: true, input_cleared: true, conversation_rewound: true, checkpoint_turn: 1,
          checkpoint_hash: HEAD, restored_count: 2, removed_count: 1,
          restored_files: ["+retry.go", "+retry_test.go", "-debug.log"],
          backup_ref: "refs/persona/checkpoints/agent-side/pre-restore-1797178000000000000",
          backup_hash: "c0ffee", history: "h2",
        },
      };
    }
    if (path === `/todos/${TASK_ID}/pipeline`) {
      if (method === "GET" && !state.pipeline) return { status: 404, body: { code: "pipeline_not_found" } };
      if (method === "POST") state.pipeline = pipeline("running", 0);
      return { body: state.pipeline ? { pipeline: state.pipeline } : {} };
    }
    if (path === `/todos/${TASK_ID}/pipeline/hot-swap` && state.pipeline) {
      const role = (body as { role?: string })?.role ?? "@fast";
      const from = state.pipeline.stages[state.pipeline.current].role;
      state.pipeline = {
        ...state.pipeline,
        stages: state.pipeline.stages.map((s, i) => i === state.pipeline!.current ? { ...s, role, runtime: role === "@fast" ? "codex" : s.runtime } : s),
        hot_swaps: [...(state.pipeline.hot_swaps ?? []), { stage_index: state.pipeline.current, from_role: from, to_role: role, runtime: "codex", handoff_sent: true, at: AT }],
      };
      return { body: { pipeline: state.pipeline } };
    }
    if (path === `/todos/${TASK_ID}/pipeline/receipt` && state.pipeline) {
      return { body: { pipeline: state.pipeline } };
    }
    return undefined;
  };
}

async function openTaskPanel(page: Page) {
  await page.locator('[data-tray-entry="needs"]').click();
  const row = page.locator("[data-needs-row]").filter({ hasText: todo.title }).first();
  await row.click();
  await page.getByRole("button", { name: todo.title, exact: true }).first().click();
  await expect(page.locator("aside[data-side-panel]")).toBeVisible();
}

async function shot(page: Page, name: string) {
  mkdirSync(OUT, { recursive: true });
  await page.evaluate(() => document.fonts.ready);
  await page.screenshot({ path: `${OUT}/${name}.png` });
}

const VARIANTS = [
  { mode: "desktop-light", viewport: DESKTOP, theme: "light" },
  { mode: "desktop-dark", viewport: DESKTOP, theme: "dark" },
  { mode: "mobile-light", viewport: MOBILE, theme: "light" },
  { mode: "mobile-dark", viewport: MOBILE, theme: "dark" },
] as const;

for (const v of VARIANTS) {
  test.describe(`${v.mode}`, () => {
    test(`01 Labs switches and live previews ${v.mode}`, async ({ openApp }) => {
      const state = demoState("running", 0, {}, true, false);
      // Start with both switches off to capture the before state, then turn them on.
      state.settings.collaboration_roles = false;
      state.settings.workspace_checkpoint_rewind = false;
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/settings?tab=labs", todos: [todo], api: apiFor(state) });
      const checkpointCard = page.locator('[data-configuration="assistant-workspace-checkpoint-rewind"]');
      await checkpointCard.scrollIntoViewIfNeeded();
      await expect(checkpointCard).toBeVisible();
      await expect(page.locator("[data-checkpoint-rewind-preview]")).toBeVisible();
      await shot(page, `01a-labs-switches-off-${v.mode}`);

      await page.locator('[data-configuration="assistant-collaboration-roles"] [role="switch"]').click();
      await page.locator('[data-configuration="assistant-workspace-checkpoint-rewind"] [role="switch"]').click();
      await expect(page.locator('[data-checkpoint-preview="after"]')).toBeVisible();
      await page.locator("[data-collaboration-roles-preview]").scrollIntoViewIfNeeded();
      await shot(page, `01b-labs-switches-on-${v.mode}`);
      await page.locator("[data-checkpoint-rewind-preview]").scrollIntoViewIfNeeded();
      await expect(page.locator("[data-checkpoint-rewind-preview]")).toBeVisible();
      await shot(page, `01c-checkpoint-preview-on-${v.mode}`);
    });

    test(`02 Roles catalog ${v.mode}`, async ({ openApp }) => {
      const state = demoState();
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/settings?tab=models&view=uses", todos: [todo], api: apiFor(state) });
      const card = page.locator("[data-collaboration-roles]");
      await expect(card).toBeVisible({ timeout: 15_000 });
      for (const role of ["@codeinsight", "@dev", "@fast", "@review"]) await expect(card.getByText(role, { exact: true })).toBeVisible();
      await card.scrollIntoViewIfNeeded();
      await shot(page, `02-roles-catalog-${v.mode}`);
    });

    test(`03 Stage 1 investigate ${v.mode}`, async ({ openApp }) => {
      const state = demoState("running", 0);
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/", todos: [todo], api: apiFor(state) });
      await openTaskPanel(page);
      const rail = page.locator('[data-role-pipeline="running"]');
      await expect(rail).toBeVisible();
      await expect(rail.locator('[data-role-stage="0"]')).toHaveAttribute("data-role-stage-current", "true");
      await expect(rail.getByText("@codeinsight", { exact: true })).toBeVisible();
      await expect(rail.getByText(/Investigate/).first()).toBeVisible();
      await shot(page, `03-pipeline-stage1-investigate-${v.mode}`);
    });

    test(`04 Stage 2 worktree and the checkpoint Rewind menu ${v.mode}`, async ({ openApp }) => {
      const state = demoState("running", 1, { attempts: [stagesDone[0]], stage_heads: ["", "", ""] });
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/", todos: [todo], api: apiFor(state) });
      const loaded = page.waitForResponse((r) => r.url().includes("/checkpoints"));
      await openTaskPanel(page);
      await loaded;
      const rail = page.locator('[data-role-pipeline="running"]');
      await expect(rail.locator('[data-role-stage="1"]')).toHaveAttribute("data-role-stage-current", "true");
      await expect(rail.getByText("@dev", { exact: true })).toBeVisible();
      await expect(rail.getByText("worktree", { exact: true })).toBeVisible();

      const panel = page.locator("aside[data-side-panel]");
      const bubble = panel.getByText("Keep the 3-attempt limit and show me the regression test.", { exact: false }).first();
      await bubble.click({ button: "right" });
      await page.getByRole("menuitem", { name: "Rewind to here", exact: true }).click();
      await page.getByRole("menuitem", { name: /Code and conversation \(checkpoint\)/ }).hover();
      await expect(page.getByText("turn 1 · 2 files changed", { exact: true })).toBeVisible();
      await shot(page, `04-pipeline-stage2-worktree-and-rewind-menu-${v.mode}`);
    });

    test(`05 Atomic rewind receipt ${v.mode}`, async ({ openApp }) => {
      const state = demoState("running", 1, { attempts: [stagesDone[0]] });
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/", todos: [todo], api: apiFor(state) });
      const loaded = page.waitForResponse((r) => r.url().includes("/checkpoints"));
      await openTaskPanel(page);
      await loaded;
      const panel = page.locator("aside[data-side-panel]");
      const bubble = panel.getByText("Keep the 3-attempt limit and show me the regression test.", { exact: false }).first();
      await bubble.click({ button: "right" });
      await page.getByRole("menuitem", { name: "Rewind to here", exact: true }).click();
      await page.getByRole("menuitem", { name: /Code and conversation \(checkpoint\)/ }).click();
      const confirm = page.getByRole("menuitem", { name: /Rewind the conversation and restore the files/ });
      await confirm.click();
      await expect(page.getByText(/Conversation rewound; 3 files restored/)).toBeVisible();
      await expect(page.getByText(/Safety snapshot saved/)).toBeVisible();
      const composer = panel.locator("textarea").first();
      await expect(composer).toHaveValue("Keep the 3-attempt limit and show me the regression test.");
      expect(state.rewinds).toBe(1);
      await shot(page, `05-atomic-rewind-done-${v.mode}`);
    });

    test(`06 Stage 3 review rework ${v.mode}`, async ({ openApp }) => {
      const state = demoState("rework", 1, {
        rework_rounds: 1,
        attempts: [
          stagesDone[0],
          stagesDone[1],
          { stage_index: 2, role: "@review", kind: "done", round: 1, head: HEAD, verdict: "changes", accepted: true, findings: ["the second attempt still leaks the timer"], at: AT },
          { stage_index: 1, role: "@dev", kind: "done", round: 2, head: HEAD, accepted: true, at: AT },
        ],
        reworks: [{ from_stage: 2, to_stage: 1, round: 1, findings: ["the second attempt still leaks the timer"], head: HEAD, summary: "the retry is fixed but the timer leak remains", at: AT }],
        stage_heads: ["", HEAD, ""],
      });
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/", todos: [todo], api: apiFor(state) });
      await openTaskPanel(page);
      const rail = page.locator('[data-role-pipeline="rework"]');
      await expect(rail).toBeVisible();
      await expect(rail.locator("[data-role-pipeline-findings]")).toContainText("the second attempt still leaks the timer");
      await expect(rail.getByText("Rework 1/2", { exact: false })).toBeVisible();
      await shot(page, `06-pipeline-stage3-review-rework-${v.mode}`);
    });

    test(`07 In-task role hot-swap and final acceptance ${v.mode}`, async ({ openApp }) => {
      const state = demoState("running", 1, { attempts: [stagesDone[0]] });
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/", todos: [todo], api: apiFor(state) });
      await openTaskPanel(page);
      await page.getByTestId("role-pipeline-hotswap").click();
      await page.getByRole("menuitem", { name: /@fast/ }).click();
      await expect(page.getByText(/This stage now runs as @fast/)).toBeVisible();
      await expect(page.locator("[data-role-pipeline-hotswap-receipt]")).toContainText("@dev → @fast");
      await shot(page, `07a-in-task-role-hotswap-${v.mode}`);

      state.pipeline = pipeline("pending_review", 2, {
        attempts: [
          stagesDone[0], stagesDone[1],
          { stage_index: 2, role: "@review", kind: "done", round: 1, head: HEAD, verdict: "pass", accepted: true, at: AT },
        ],
        hot_swaps: state.pipeline?.hot_swaps, stage_heads: ["", HEAD, HEAD],
      });
      await page.reload();
      await openTaskPanel(page);
      const rail = page.locator('[data-role-pipeline="pending_review"]');
      await expect(rail).toBeVisible({ timeout: 15_000 });
      await expect(rail.locator("[data-role-pipeline-passed]")).toBeVisible();
      await shot(page, `07b-pipeline-complete-${v.mode}`);
    });

    test(`08 Labs off stays unchanged ${v.mode}`, async ({ openApp }) => {
      const state = demoState("running", 1, {}, false, false);
      const page = await openApp({ theme: v.theme, viewport: v.viewport, path: "/settings?tab=labs", todos: [todo], api: apiFor(state) });
      await page.locator('[data-configuration="assistant-collaboration-roles"]').scrollIntoViewIfNeeded();
      await shot(page, `08a-labs-off-unchanged-${v.mode}`);
      await page.goto("/");
      await openTaskPanel(page);
      await expect(page.locator("aside[data-side-panel] textarea")).toBeVisible();
      await expect(page.locator("[data-role-pipeline]")).toHaveCount(0);
      expect(state.requests.filter((r) => /pipeline|checkpoints|collaboration-roles/.test(r)), "OFF must make no pipeline request").toEqual([]);
      await shot(page, `08b-task-default-unchanged-${v.mode}`);
    });
  });
}
