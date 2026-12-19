// Ported from cindy's workGroupDeliveryProse / workGroupDurationAnchor / workGroupRunningSubagent / workGroupHistoryGap
// tests (apps/desktop/src/renderer/__tests__), on transcript items instead of cindy's chat messages.
import { describe, expect, it } from "vitest";
import { chatLines, exchangeSteps, segments } from "./turns";
import type { Item } from "./types";
import {
  nestedLineDefault,
  togglesLiveOverride,
  workLineOpen,
  workLineStyle,
  groupsHolding,
  collaborationHandle,
  explorationSummary,
  groupOpens,
  groupTitle,
  isThinkingOnlyGroup,
  isCollaborationStep,
  isRowStep,
  isWorkflowStep,
  planProgress,
  planTodos,
  spawnedChild,
  workBlocks,
  workDuration,
  toolDurationMs,
  toolDurationLabel,
  TICKING_DURATION,
  type AgentStatus,
  type ToolStep,
  type WorkGroupNode,
  type WorkNode,
} from "./work-groups";

const T0 = Date.parse("2026-07-01T00:00:00.000Z");
const iso = (offsetMs: number) => new Date(T0 + offsetMs).toISOString();
let seq = 0;
const mk = (role: Item["role"], kind: Item["kind"], at: number | undefined, extra: Partial<Item> = {}): Item => {
  seq++;
  return { id: `${extra.id ?? `i${seq}`}#0`, seq, role, kind, ...(at !== undefined ? { ts: iso(at) } : {}), ...extra, ...(extra.id ? { id: `${extra.id}#0` } : {}) };
};
const user = (id: string, at?: number, text = "巡检待放行的 PR，给一份产品决策简报") => mk("user", "text", at, { id, text });
const say = (id: string, text: string, at?: number) => mk("assistant", "text", at, { id, text });
const think = (id: string, at?: number, text = "Reviewing the repository structure…") => mk("assistant", "thinking", at, { id, text });
const tool = (id: string, name = "Bash", at?: number, resultAt?: number, input: Record<string, unknown> = { command: "gh pr diff 1111" }, result = "ok"): Item[] => [
  mk("assistant", "tool_use", at, { id, tool_name: name, tool_use_id: `tu-${id}`, tool_input: input }),
  mk("user", "tool_result", resultAt ?? at, { id: `${id}-r`, tool_use_id: `tu-${id}`, text: result }),
];

function blocks(items: Item[], live = false, agentStatus?: (s: ToolStep) => AgentStatus): WorkNode[] {
  const seg = segments(items)[0];
  void agentStatus;
  return workBlocks(exchangeSteps(seg), { live, turnStart: seg.user?.ts ?? seg.start });
}

const idOf = (n: WorkNode) => (n.kind === "step" ? n.step.id.replace(/#\d+$/, "") : n.id);
/** A timeline's children: a step by its id, an inner group as the ids of its steps. */
const shape = (n: WorkNode): string | string[] => (n.kind === "step" ? idOf(n) : n.children.map(idOf));
const topSteps = (ns: WorkNode[]) => ns.filter((n) => n.kind === "step").map(idOf);
const groups = (ns: WorkNode[]) => ns.filter((n): n is WorkGroupNode => n.kind === "group");
function folded(ns: WorkNode[], id: string): boolean {
  const has = (n: WorkNode): boolean => (n.kind === "step" ? idOf(n) === id : n.children.some(has));
  return groups(ns).some((g) => g.children.some(has));
}

/** "body → side-effect actions to wrap up → a one-line wrap-up": the shape that folded a 3250-character brief (cindy, 2026-07-31). */
const briefThenNotify = (body: string): Item[] => [
  user("u1"),
  think("th1"),
  ...tool("diff", "Bash", undefined, undefined, { command: "gh pr diff 1111" }, "diff --git a/apps/mobile/app/devices/index.tsx"),
  say("brief", body),
  ...tool("notify", "mcp__scheduler__notify"),
  say("wrap", "本轮有 3 条首次亮相的 PR 需要你决策，已触发通知。"),
];
const longPlain = `本轮 7 条有活动，3 条首次亮相。${"逐条核对了改动落在哪些产品面。".repeat(50)}`;

describe("collaboration steps", () => {
  it("recognizes Persona's wire and runtime tool names without classifying another provider's tools", () => {
    const handleFor = (tool_name: string) => collaborationHandle(mk("assistant", "tool_use", undefined, { tool_name, tool_input: { tier: "@review" } }));
    expect(handleFor("task_spawn")).toBe("review");
    expect(handleFor("mcp__persona__agent_start")).toBe("review");
    expect(handleFor("mcp_persona_0123abcd_task_spawn")).toBe("review");
    expect(handleFor("mcp__other__task_spawn")).toBeUndefined();
    expect(collaborationHandle({ tool_name: "mcp__persona__persona_call", tool_input: { name: "task_plan", arguments: { tasks: [{ tier: " @Review " }] } } })).toBe("review");
    expect(collaborationHandle({ tool_name: "task_plan", tool_input: { tasks: [{ tier: "dev" }, { tier: "review" }] } })).toBeUndefined();
  });

  it("keeps child cards in order around a single folded summary for tools and older words", () => {
    const seg = segments([
      user("role-exchange"),
      ...tool("role-review", "mcp__persona__task_spawn", undefined, undefined, { tier: "review" }),
      ...tool("read-before", "Read"),
      say("narration", "Checking the outline first."),
      ...tool("role-writing", "mcp__persona__agent_start", undefined, undefined, { tier: "writing" }),
      ...tool("read-after", "Read"),
      say("answer", "The updated outline is ready."),
    ])[0];
    const steps = exchangeSteps(seg);
    const opts = { live: false, identity: seg.id };
    const enabled = workBlocks(steps, { ...opts, collaborationRoles: true });
    expect(enabled.map((node) => node.kind)).toEqual(["step", "group", "step"]);
    expect(topSteps(enabled)).toEqual(["role-review", "answer"]);
    expect(groupsHolding(enabled, "tu-role-review")).toEqual([]);
    expect(groupsHolding(enabled, "tu-role-writing")?.[0]).toBe(groups(enabled)[0].id);
    expect(groupsHolding(enabled, "tu-read-before")?.[0]).toBe(groups(enabled)[0].id);
    expect(groupsHolding(enabled, "tu-read-after")?.[0]).toBe(groups(enabled)[0].id);
    expect(folded(enabled, "narration")).toBe(true);

    const disabled = workBlocks(steps, opts);
    expect(topSteps(disabled)).toEqual(["answer"]);
    expect(groupsHolding(disabled, "tu-role-review")).not.toEqual([]);
    expect(folded(disabled, "role-writing")).toBe(true);
  });

  it.each([
    ["task_plan", { tasks: [{ tier: "dev", title: "Prepare the sample calendar" }] }],
    ["agent_start", { tier: "dev", title: "Prepare the sample calendar" }],
  ])("keeps both %s attempts inside one folded summary", (toolName, input) => {
    const failed = tool("failed", toolName, 1000, 2000, input, "No worker was available.");
    failed[1].is_error = true;
    const seg = segments([user("u", 0), ...failed, ...tool("retry", toolName, 3000, 4000, input),
      ...tool("review", "task_spawn", 5000, 6000, { tier: "review" }), say("reply", "The calendar is underway.", 7000)])[0];
    const steps = exchangeSteps(seg);
    const nodes = workBlocks(steps, { live: false, turnStart: seg.user?.ts, collaborationRoles: true });
    expect(steps.filter(isCollaborationStep)).toHaveLength(3);
    expect(groups(nodes).map((node) => node.children.map(idOf))).toEqual([["failed", "retry"]]);
    expect(topSteps(nodes)).toEqual(["review", "reply"]);
  });

  it("keeps a pending or failed spawn in the fold and matches a started child by both session and machine", () => {
    const receipt = JSON.stringify({ machine_id: "example-computer", session_id: "example-agent" });
    const [use, result] = tool("spawn", "task_spawn", 1000, 2000, { title: "Check the dates" }, receipt);
    const input = user("u", 0);
    const pending = segments([input, use])[0];
    const nodes = workBlocks(exchangeSteps(pending), { live: true, turnStart: pending.user?.ts, collaborationRoles: true });
    expect(topSteps(nodes)).toEqual([]);
    expect(folded(nodes, "spawn")).toBe(true);

    const [started] = exchangeSteps(segments([input, use, result])[0]);
    expect(spawnedChild(started, "example-computer", "example-agent")).toBe(true);
    expect(spawnedChild(started, "other-computer", "example-agent")).toBe(false);
    expect(spawnedChild(started, "example-computer", "other-agent")).toBe(false);

    const failed = segments([input, use, { ...result, is_error: true }])[0];
    const failedNodes = workBlocks(exchangeSteps(failed), { live: false, collaborationRoles: true });
    expect(topSteps(failedNodes)).toEqual([]);
    expect(folded(failedNodes, "spawn")).toBe(true);
  });
});

describe("only the final text stays outside execution (#2602)", () => {
  it("folds long intermediate text along with the tools", () => {
    expect(longPlain.length).toBeGreaterThanOrEqual(600);
    const b = blocks(briefThenNotify(longPlain));
    expect(topSteps(b)).toEqual(["wrap"]);
    expect(folded(b, "brief")).toBe(true);
    expect(folded(b, "th1")).toBe(true);
  });

  it.each([
    ["a heading", "## 产品决策简报\n\n本轮 7 条有活动。"],
    ["a list of three", "需要你决定的三条：\n- #1111 手机离线缓存\n- #692 effort 阻断发送\n- #1080 插件授权重构"],
    ["a table", "PR 一览：\n\n| PR | 建议 |\n| --- | --- |\n| #1111 | 放行 |"],
    ["a Markdown image", "图表如下 ![chart](https://example.com/chart.png)"],
    ["an <img>", '缩略图：<img src="https://example.com/thumb.png" width="150">'],
  ])("folds intermediate Markdown with %s", (_, body) => {
    expect(topSteps(blocks(briefThenNotify(body)))).toEqual(["wrap"]);
  });

  it.each([
    ["a one-line note", "我已经读完所有必要信息，现在写简报。"],
    ["a plain link", "先看 [PR](https://github.com/x/y/pull/1) 的 diff。"],
    ["an <img> without src", "说明里提到 <img> 标签。"],
    ["a custom <img-wrapper>", '<img-wrapper src="https://example.com/a.png">'],
    ["a list of two", "接下来两件事：\n- 读 diff\n- 写简报"],
    ["a lone rule", "先跑脚本生成简报数据。\n\n---\n\n然后读结果。"],
  ])("a progress note folds: %s", (_, body) => {
    const b = blocks(briefThenNotify(body));
    expect(topSteps(b)).toEqual(["wrap"]);
    expect(folded(b, "brief")).toBe(true);
  });


});

describe("a finished exchange", () => {
  it("keeps final text outside and opens to cindy's timeline: narration, each run of work between an inner group", () => {
    const b = blocks([user("u1", 0), think("th1", 5951), say("a1", "Checking the code.", 6062), ...tool("b1", "Bash", 6500, 7000), say("a2", "Final result.", 29000)]);
    expect(topSteps(b)).toEqual(["a2"]);
    const [outer] = groups(b);
    expect(outer.children.map(shape)).toEqual([["th1"], "a1", ["b1"]]);
    expect(outer.durationMs).toBe(29000);
    expect(outer.live).toBe(false);
    const [first, second] = groups(outer.children);
    // the first run from your message to the narration after it; the next from that narration to the answer
    expect([first.durationMs, second.durationMs]).toEqual([6062, 29000 - 6062]);
    expect([first.startedAt, second.startedAt]).toEqual([T0, T0 + 6062]);
    expect([first.live, second.live]).toEqual([false, false]);
    expect(groupTitle(first)).toBe("已工作 6 秒");
    expect(groupTitle(outer)).toBe("已工作 29 秒");
  });

  it("without your message the first run counts from its own step", () => {
    const b = blocks([think("th1", 5951), say("a1", "我先摸一下。", 6062), ...tool("b1", "Bash", 6500, 7000), say("a2", "看法如下。", 29000)]);
    expect(groups(b)[0].durationMs).toBe(29000 - 5951);
  });

  it("an interrupted exchange keeps its latest text and one completed summary", () => {
    const b = blocks([user("u1", 0), ...tool("t1", "Bash", 1000), say("a1", "接着看。", 2000), ...tool("t2", "Read", 3000)]);
    expect(b.map((n) => n.kind)).toEqual(["group", "step"]);
    expect(groups(b).every((g) => !g.live)).toBe(true);
  });

  it("only the final text segment stays visible, earlier segments remain inspectable", () => {
    const b = blocks([user("u1", 0), ...tool("t1", "Bash", 1000), say("a1", "第一部分。", 5000), say("a2", "第二部分。", 6000)]);
    expect(topSteps(b)).toEqual(["a2"]);
    expect(folded(b, "a1")).toBe(true);
  });
});

describe("Codex commentary as assistant text (#5853)", () => {
  it("answers a mid-turn question in the text slot, then stays readable as folded narration", () => {
    const items = [user("u1", 0, "What is the current status?"), ...tool("check", "Bash", 1000), say("status", "The focused tests pass; the full run is next.", 2000), ...tool("verify", "Bash", 3000)];
    const running = blocks(items, true);
    expect(topSteps(running)).toEqual(["status"]);
    expect(folded(running, "status")).toBe(false);

    const done = blocks([...items, say("final", "All checks passed.", 4000)]);
    expect(topSteps(done)).toEqual(["final"]);
    expect(groups(done)[0].children.map(shape)).toEqual([["check"], "status", ["verify"]]);
  });
});

describe("Codex visualization fragments stand alone (#10321)", () => {
  const viz = (id: string, at?: number) =>
    mk("assistant", "visualization", at, { id, visualization: { path: `/home/me/.codex/visualizations/2026/10/28/thread/${id}.html`, mode: "wide" } });

  it("keeps a fragment after the answer outside the collapsed summary", () => {
    const b = blocks([user("u1", 0), ...tool("b1", "Bash", 1000, 1500), say("a1", "Done.", 2000), viz("v1", 2000)]);
    expect(topSteps(b)).toEqual(["v1", "a1"]);
    expect(folded(b, "v1")).toBe(false);
    expect(folded(b, "b1")).toBe(true);
  });

  it("treats the fragment as response content, not work after the answer: the words stay out of the summary", () => {
    const b = blocks([user("u1", 0), ...tool("b1", "Bash", 1000, 1500), say("a1", "Done.", 2000), viz("v1", 2000)]);
    expect(folded(b, "a1")).toBe(false);
  });

  it("a marker-only turn leaves the fragment standalone beside one summary", () => {
    const b = blocks([user("u1", 0), ...tool("b1", "Bash", 1000, 1500), viz("v1", 2000)]);
    expect(groups(b)).toHaveLength(1);
    expect(topSteps(b)).toEqual(["v1"]);
    expect(folded(b, "v1")).toBe(false);
  });

  it("keeps several fragments standalone in order, none inside the summary", () => {
    const b = blocks([user("u1", 0), ...tool("b1", "Bash", 1000, 1500), viz("v1", 2000), viz("v2", 2001)]);
    expect(topSteps(b)).toEqual(["v1", "v2"]);
    expect(folded(b, "v1")).toBe(false);
    expect(folded(b, "v2")).toBe(false);
  });
});

describe("while the agent works", () => {
  it("the tail run is live; its clock starts at your message", () => {
    const b = blocks([user("u1", 0), think("th1", 5951)], true);
    const [g] = groups(b);
    expect(g.live).toBe(true);
    expect(g.startedAt).toBe(T0);
    expect(groupTitle(g)).toBe("进行中");
  });

  it("new text replaces earlier text while subsequent tools remain in the same summary", () => {
    const items = [user("u1", 0), ...tool("t1", "Bash", 1000), say("a1", "First progress.", 2000), ...tool("t2", "Bash", 3000)];
    const first = blocks(items, true);
    expect(first.map((n) => n.kind === "group" ? `g:${n.live}` : idOf(n))).toEqual(["g:true", "a1"]);
    const newer = blocks([...items, say("a2", "Latest progress.", 4000), ...tool("t3", "Bash", 5000)], true);
    expect(topSteps(newer)).toEqual(["a2"]);
    expect(groups(newer)).toHaveLength(1);
    expect(groups(newer)[0].id).toBe(groups(first)[0].id);
    expect(folded(newer, "a1")).toBe(true);
    expect(groups(newer)[0].children.map(shape)).toEqual([["t1"], "a1", ["t2"], ["t3"]]);
    expect(groups(groups(newer)[0].children).map((g) => g.live)).toEqual([false, false, true]);
  });

  it("the first running tool can be opened without a preview threshold", () => {
    const [g] = groups(blocks([user("u1", 0), ...tool("t1", "Bash", 1000)], true));
    expect(groupOpens(g)).toBe(true);
    expect(groupOpens({ ...g, children: [] })).toBe(false);
  });

  it("thinking and folded latest_thinking stay in the summary, not the text slot", () => {
    const thought = think("note", 500, "Checking the example.");
    const fold = mk("assistant", "fold", 500, { id: "fold:note", fold: { items: 13, tools: 6, thoughts: 1, through_seq: 99, latest_thinking: thought } });
    const b = blocks([user("u1", 0), fold, say("a1", "Latest text.", 2000), think("new", 3000)], true);
    expect(topSteps(b)).toEqual(["a1"]);
    expect(groups(b)[0].children.map(shape)).toEqual([["fold:note"], ["new"]]);
    expect(groups(groups(b)[0].children)[0].children[0]).toMatchObject({ step: { item: fold } });
  });

  it("keeps the same work rows when a stream supersedes trailing words, and lets the reader open the older words", () => {
    const seg = segments([user("u", 0), ...tool("check", "Read", 1000), say("a1", "Progress.", 2000)])[0];
    const draw = (streaming: boolean) => groups(workBlocks(exchangeSteps(seg), { live: true, streaming, turnStart: seg.user?.ts, identity: seg.id }))[0];
    const initial = draw(false), next = draw(true);
    expect(next.id).toBe(initial.id);
    expect(initial.children.map(shape)).toEqual(["check"]);
    expect(next.children.map(shape)).toEqual(["check", "a1"]);
  });

  it("streaming supersedes the persisted text without losing it from inspection", () => {
    const seg = segments([user("u1", 0), say("a1", "Earlier progress.", 1000), ...tool("t1", "Bash", 2000)])[0];
    const b = workBlocks(exchangeSteps(seg), { live: true, streaming: true, turnStart: seg.user?.ts });
    expect(topSteps(b)).toEqual([]);
    expect(folded(b, "a1")).toBe(true);
  });

  it("the summary keeps its key when the final text arrives and the run ends", () => {
    const items = [user("u1", 0), ...tool("t1", "Bash", 1000), say("a1", "Progress.", 2000), ...tool("t2", "Bash", 3000)];
    const running = blocks(items, true);
    const done = blocks([...items, say("final", "Final result.", 4000)]);
    expect(groups(done)[0].id).toBe(groups(running)[0].id);
    expect(topSteps(done)).toEqual(["final"]);
    expect(folded(done, "a1")).toBe(true);
  });
});

// #5155: an opened summary is cindy's timeline (messageWorkGroups.ts createCompletedWorkGroup); the outer line stays as
// super rule 2 has it.
describe("the timeline inside a summary", () => {
  const MIN = 60_000;
  const turn = () => [user("u1", 0), think("th1", 1000), ...tool("t1", "Read", 2000, 2500, { file_path: "/a.ts" }), say("n1", "Found it.", 3000), ...tool("t2", "Bash", 4000, 6000), think("th2", 6500), ...tool("t3", "Bash", 7000, 9000)];
  const inner = (b: WorkNode[]) => groups(groups(b)[0].children);

  it("done: narration and inner groups in order, each run's clock between the words around it", () => {
    const b = blocks([...turn(), say("final", "All done.", 10_000)]);
    expect(topSteps(b)).toEqual(["final"]);
    const [outer] = groups(b);
    expect(outer.children.map(shape)).toEqual([["th1", "t1"], "n1", ["t2", "th2", "t3"]]);
    expect(inner(b).map((g) => [g.durationMs, g.live])).toEqual([[3000, false], [7000, false]]);
    // the inner groups read like any finished group: the one that only read says so; the outer line only how long
    expect(inner(b).map(groupTitle)).toEqual(["已工作 3 秒 · 读取 1 个文件", "已工作 7 秒"]);
    expect(groupTitle(outer)).toBe("已工作 10 秒");
  });

  it("live: the last run is the live one with its own clock from the narration before it; earlier runs are done", () => {
    const b = blocks(turn(), true);
    expect(topSteps(b)).toEqual(["n1"]);
    expect(groups(b)[0].children.map(shape)).toEqual([["th1", "t1"], ["t2", "th2", "t3"]]);
    const more = blocks([...turn(), say("n2", "Tests pass; one more check.", 9500), ...tool("t4", "Bash", 10_000)], true);
    expect(topSteps(more)).toEqual(["n2"]);
    expect(groups(more)[0].live).toBe(true);
    expect(groups(more)[0].children.map(shape)).toEqual([["th1", "t1"], "n1", ["t2", "th2", "t3"], ["t4"]]);
    expect(inner(more).map((g) => g.live)).toEqual([false, false, true]);
    expect(inner(more)[2].startedAt).toBe(T0 + 9500);
    expect(groupTitle(inner(more)[2])).toBe("进行中");
  });

  it("keeps the same chronological boundaries live and after reload, even before a newer reply arrives (#7606)", () => {
    const prefix = [...turn(), say("n2", "Tests pass.", 9500), ...tool("t4", "Bash", 10_000, 11_000)];
    for (const live of [true, false]) {
      const b = blocks(prefix, live);
      expect(topSteps(b)).toEqual(["n2"]);
      expect(groups(b)[0].children.map(shape)).toEqual([
        ["th1", "t1"], "n1", ["t2", "th2", "t3"], ["t4"],
      ]);
      expect(inner(b).map((g) => [g.startedAt, g.durationMs, g.live])).toEqual([
        [T0, 3000, false], [T0 + 3000, 6500, false], [T0 + 9500, 1500, live],
      ]);
      expect(groups(b)[0].durationMs).toBe(11_000);
    }
    const completed = blocks([...prefix, say("final", "Done.", 12_000)]);
    expect(groups(completed)[0].children.map(shape)).toEqual([["th1", "t1"], "n1", ["t2", "th2", "t3"], "n2", ["t4"]]);
    expect(folded(completed, "n2")).toBe(true);
  });

  it("live, with the latest words after the last run: that run is over, the outer line still works", () => {
    const b = blocks([...turn(), say("n2", "Checked.", 9500)], true);
    const [outer] = groups(b);
    expect(outer.live).toBe(true);
    expect(outer.children.map(shape)).toEqual([["th1", "t1"], "n1", ["t2", "th2", "t3"]]);
    expect(inner(b).map((g) => [g.live, g.durationMs])).toEqual([[false, 3000], [false, 6500]]);
  });

  it("while words stream, the run after the last persisted words is live", () => {
    const seg = segments([...turn(), say("n2", "Checked.", 9500), ...tool("t4", "Bash", 10_000)])[0];
    const b = workBlocks(exchangeSteps(seg), { live: true, streaming: true, turnStart: seg.user?.ts });
    expect(topSteps(b)).toEqual([]);
    expect(groups(b)[0].children.map(shape)).toEqual([["th1", "t1"], "n1", ["t2", "th2", "t3"], "n2", ["t4"]]);
    expect(inner(b).map((g) => g.live)).toEqual([false, false, true]);
  });

  it.each([true, false])("places interleaved narration once inside open work (live: %s)", (live) => {
    const s = segments(turn())[0];
    const draw = (open: boolean, streaming = false) =>
      workBlocks(exchangeSteps(s), { live, interrupted: !live, streaming, turnStart: s.user?.ts, isOpen: () => open });
    const collapsed = draw(false);
    expect(topSteps(collapsed)).toEqual(["n1"]);
    expect(folded(collapsed, "n1")).toBe(false);
    const expanded = draw(true);
    expect(topSteps(expanded)).toEqual([]);
    expect(groups(expanded)[0].children.map(shape)).toEqual([["th1", "t1"], "n1", ["t2", "th2", "t3"]]);
    expect(draw(true, true)).toEqual(expanded);
    expect(workBlocks(exchangeSteps(s), { live: false, isOpen: () => true })).toEqual(
      workBlocks(exchangeSteps(s), { live: false }),
    );
  });

  it.each([true, false])("uses the interrupted turn's own boundary when a result arrives late (next turn: %s)", (nextTurn) => {
    const items = [
      user("u1", 0), ...tool("t1", "Read", 1000), say("n1", "Found it.", 2000),
      mk("assistant", "tool_use", 3000, { id: "check", tool_name: "Bash", tool_use_id: "check" }),
      mk("assistant", "notice", 4000, { text: "Interrupted" }),
      ...(nextTurn ? [user("u2", 5000, "Next question.")] : []),
      mk("user", "tool_result", 6000, { tool_use_id: "check", text: "Stopped." }),
    ];
    const s = chatLines(items).find((line) => line.kind === "segment")!.seg;
    const nodes = workBlocks(exchangeSteps(s), { live: false, interrupted: s.cut, isOpen: () => true });
    expect(topSteps(nodes)).toEqual(nextTurn ? [] : ["n1"]);
    expect(folded(nodes, "n1")).toBe(nextTurn);
  });

  it("without intermediate narration the summary keeps its steps directly (cindy's single level)", () => {
    const b = blocks([user("u1", 0), think("th1", 1000), ...tool("t1", "Bash", 2000), ...tool("t2", "Read", 3000), say("final", "Done.", 4000)]);
    expect(groups(b)[0].children.map(shape)).toEqual(["th1", "t1", "t2"]);
  });

  it.each([false, true])("summarizes work after the only visible reply with earlier work present: %s", (earlierWork) => {
    const seg = segments([user("u1", 0), ...(earlierWork ? tool("t1", "Bash", 1000) : []),
      say("reply", "Checked.", 2000), ...tool("t2", "Read", 3000, 5000, { file_path: "/example.txt" })])[0];
    const draw = (live: boolean, streaming = false) => workBlocks(exchangeSteps(seg), { live, streaming, turnStart: seg.user?.ts, identity: seg.id });
    const running = draw(true);
    const [outer] = groups(running);
    expect(topSteps(running)).toEqual(["reply"]);
    expect(outer.children.map(shape)).toEqual(earlierWork ? [["t1"], ["t2"]] : ["t2"]);
    expect(outer).toMatchObject({ live: true, startedAt: T0, durationMs: 5000 });
    const [done] = groups(draw(false));
    expect(done).toMatchObject({ id: outer.id, live: false, startedAt: outer.startedAt, durationMs: outer.durationMs });
    expect(done.children.map(shape)).toEqual(outer.children.map(shape));
    const streamed = draw(true, true);
    const [streamGroup] = groups(streamed);
    expect(topSteps(streamed)).toEqual([]);
    expect(streamGroup).toMatchObject({ id: outer.id, startedAt: T0, durationMs: 5000 });
    expect(streamGroup.children.map(shape)).toEqual(earlierWork ? [["t1"], "reply", ["t2"]] : ["reply", ["t2"]]);
    expect(groups(streamGroup.children).at(-1)).toMatchObject({ live: true, startedAt: T0 + 2000, durationMs: 3000 });
  });

  it("narration only: the words, no inner group", () => {
    const b = blocks([user("u1", 0), say("n1", "First part.", 1000), say("n2", "Second part.", 2000)]);
    expect(topSteps(b)).toEqual(["n2"]);
    expect(groups(b)[0].children.map(shape)).toEqual(["n1"]);
  });

  it("a text without words is no boundary: it stays in the run around it", () => {
    const seg = segments([user("u1", 0), ...tool("t1", "Bash", 1000), ...tool("t2", "Bash", 2000), say("n1", "Halfway.", 3000), ...tool("t3", "Bash", 4000), say("final", "Done.", 5000)])[0];
    const steps = exchangeSteps(seg);
    const blank = say("blank", "", 1500);
    steps.splice(1, 0, { kind: "text", id: blank.id, item: blank });
    const b = workBlocks(steps, { live: false, turnStart: seg.user?.ts });
    expect(groups(b)[0].children.map(shape)).toEqual([["t1", "blank", "t2"], "n1", ["t3"]]);
  });

  it("thoughts without words are no steps (cindy draws none): no summary of them alone, no empty inner group, no split run", () => {
    const only = blocks([user("u1", 0), think("blank", 1000, ""), say("final", "Done.", 3000)]);
    expect(only.map((n) => (n.kind === "group" ? "g" : idOf(n)))).toEqual(["final"]);
    expect(blocks([user("u1", 0), think("blank", 1000, "  ")], true)).toEqual([]);
    const b = blocks([user("u1", 0), ...tool("t1", "Read", 1000), think("x1", 1500, ""), ...tool("t2", "Grep", 2000, undefined, { pattern: "x" }),
      say("n1", "First.", 3000), think("x2", 3500, ""), say("n2", "Second.", 4000), ...tool("t3", "Bash", 5000), say("final", "Done.", 6000)]);
    expect(groups(b)[0].children.map(shape)).toEqual([["t1", "t2"], "n1", "n2", ["t3"]]);
    expect(folded(b, "x1")).toBe(false);
    // the first run counts from your message as before; the call is still found
    expect(groups(groups(b)[0].children)[0].durationMs).toBe(3000);
    expect(groupsHolding(b, "tu-t2")).toEqual([groups(b)[0].id, groups(groups(b)[0].children)[0].id]);
  });

  it("inner groups keep their keys from live to done and when narration arrives; the outer keeps its own", () => {
    const identity = "exchange-1";
    const draw = (items: Item[], live: boolean) => {
      const seg = segments(items)[0];
      return workBlocks(exchangeSteps(seg), { live, turnStart: seg.user?.ts, identity });
    };
    const before = turn();
    const more = [say("n2", "More.", 9500), ...tool("t4", "Bash", 10_000)];
    const final = say("final", "Done.", 11_000);
    const first = draw(before, true);
    const running = draw([...before, ...more], true);
    const done = draw([...before, ...more, final], false);
    for (const b of [first, running, done]) expect(groups(b)[0].id).toBe(`work-turn-${identity}`);
    expect(inner(first).map((g) => g.id)).toEqual(inner(running).slice(0, 2).map((g) => g.id));
    expect(inner(running).map((g) => g.id)).toEqual(inner(done).map((g) => g.id));
    // an inner group is known by its first step, as a group always was
    expect(inner(done)[0].id).toBe(groups(blocks(before.slice(0, 4)))[0].id);
    expect(new Set(inner(done).map((g) => g.id)).size).toBe(inner(done).length);
  });

  it("an outer group without the exchange's key does not share its first inner group's", () => {
    // before a compaction the turn's earlier part has no identity: its outer line is work-…, as it always was
    const compact = mk("system", "notice", 9500, { id: "cmp", text: "Compacted", compact: { trigger: "auto" } });
    const b = blocks([...turn(), say("n2", "Saved the context.", 9200), compact, ...tool("t5", "Bash", 10_000), say("final", "Done.", 11_000)]);
    const outerBefore = groups(b)[0];
    const [firstRun] = groups(outerBefore.children);
    expect(outerBefore.id).toMatch(/^work-\d/);
    expect(firstRun.id).toBe(outerBefore.id.replace("work-", "work-run-"));
  });

  it("a compaction divider still ends the summary before it; the part after it groups on its own", () => {
    const compact = mk("system", "notice", 9500, { id: "cmp", text: "Compacted", compact: { trigger: "auto" } });
    const b = blocks([...turn(), say("n2", "Saved the context.", 9200), compact, ...tool("t5", "Bash", 10_000), say("n3", "Halfway.", 10_500), ...tool("t6", "Bash", 11_000), say("final", "Done.", 12_000)]);
    expect(b.map((n) => (n.kind === "group" ? "g" : idOf(n)))).toEqual(["g", "n2", "cmp", "g", "final"]);
    expect(groups(b)[0].children.map(shape)).toEqual([["th1", "t1"], "n1", ["t2", "th2", "t3"]]);
    expect(groups(b)[1].children.map(shape)).toEqual([["t5"], "n3", ["t6"]]);
    // the run after the divider counts from it
    expect(groups(groups(b)[1].children)[0].startedAt).toBe(T0 + 9500);
  });

  it("an unloaded history gap still splits the turn; neither side's timeline spans it", () => {
    const b = blocks([user("u1", 0), ...tool("t1", "Bash", MIN), say("n1", "Earlier.", 2 * MIN), ...tool("t2", "Bash", 3 * MIN), say("n1b", "Before the gap.", 4 * MIN), ...tool("t3", "Bash", 50 * MIN), say("n2", "Later.", 51 * MIN), ...tool("t4", "Bash", 52 * MIN), say("final", "Done.", 53 * MIN)]);
    const gs = groups(b);
    expect(gs).toHaveLength(2);
    expect(gs[0].children.map(shape)).toEqual([["t1"], "n1", ["t2"]]);
    expect(gs[1].children.map(shape)).toEqual([["t3"], "n2", ["t4"]]);
    for (const g of [...gs, ...gs.flatMap((g) => groups(g.children))]) expect(g.durationMs ?? 0).toBeLessThan(30 * MIN);
  });

  it("a call in an inner group is found through both groups, outer first", () => {
    const b = blocks([...turn(), say("final", "All done.", 10_000)]);
    expect(groupsHolding(b, "tu-t3")).toEqual([groups(b)[0].id, inner(b)[1].id]);
  });
});

describe("subagents", () => {
  const items = () => [user("u1", 0), ...tool("pre", "Bash", 500), ...tool("task1", "Agent", 1000, 9000, { description: "回归", prompt: "跑回归" }), say("final", "都做完了。", 10000)];

  // Super rule 2 keeps every tool call in the exchange's one summary, a running subagent's too (cindy keeps a running
  // one in the open; that waits on an amendment of the rule).
  it("a running subagent stays inside the execution summary", () => {
    const b = blocks(items(), false, () => "running");
    expect(topSteps(b)).toEqual(["final"]);
    expect(folded(b, "task1")).toBe(true);
    expect(groups(b).length).toBeGreaterThan(0);
  });

  it("a finished subagent stays inside the same summary without changing the key", () => {
    const same = items();
    const running = blocks(same, false, () => "running");
    const done = blocks(same, false, () => "completed");
    expect(topSteps(done)).toEqual(["final"]);
    expect(folded(done, "task1")).toBe(true);
    // the same groups, with the same keys, either way
    expect(groups(done).map((g) => g.id)).toEqual(groups(running).map((g) => g.id));
  });

  it("a subagent card and the tools around it share one summary", () => {
    const b = blocks([user("u1", 0), ...tool("a", "Bash", 500), ...tool("task1", "Agent", 1000), ...tool("b", "Bash", 2000)], true, () => "running");
    expect(b.map((n) => (n.kind === "group" ? "g" : idOf(n)))).toEqual(["g"]);
  });
});

describe("history gaps", () => {
  const MIN = 60_000;
  it("steps on either side of a gap over 30 minutes are in different groups, neither spanning it", () => {
    const b = blocks([user("u1", 0), ...tool("t1", "Read", MIN), ...tool("t2", "Read", 2 * MIN), ...tool("t3", "Read", 50 * MIN), ...tool("t4", "Read", 51 * MIN), say("a", "好了。", 52 * MIN)]);
    const gs = groups(b);
    expect(gs.length).toBe(2);
    expect(gs.every((g) => (g.durationMs ?? 0) < 30 * MIN)).toBe(true);
  });

  it("a tool that ran 40 minutes is not a gap: the answer after its result still closes the exchange", () => {
    const b = blocks([user("u1", 0), ...tool("long", "Bash", MIN, 41 * MIN), say("a", "构建好了。", 42 * MIN)]);
    expect(topSteps(b)).toEqual(["a"]);
    expect(groups(b)[0].durationMs).toBe(42 * MIN);
  });

  it("calls each close to the last, an hour in all, stay one group", () => {
    const b = blocks([user("u1", 0), ...Array.from({ length: 7 }, (_, i) => tool(`t${i}`, "Bash", i * 10 * MIN)).flat(), say("a", "完成。", 61 * MIN)]);
    expect(groups(b)).toHaveLength(1);
  });

  it("without words after it, a group's end is its latest result, not its last call", () => {
    const b = blocks([...tool("long", "Bash", 0, 40 * MIN), ...tool("short", "Bash", MIN, 2 * MIN)]);
    expect(groups(b)[0].durationMs).toBe(40 * MIN);
  });
});

describe("a work line's time carries on from its running clock (#5119)", () => {
  const S = 1000;
  // the mock's tool_turn flow (#3005): a call, its result at 8m 12s, a pause, the answer at 8m 17s
  const running = () => [user("u1", 0), ...tool("a", "Bash", 2 * S, 492 * S)];
  const answer = () => say("done", "It was closed by the merge.", 497 * S);

  it("the finished time is never shorter than the running clock showed", () => {
    const shown: number[] = [];
    // each tick until the answer is in, then the tick it lands on while the agent is still at work (WorkGroup's Elapsed)
    for (let tick = 490; tick <= 497; tick++) {
      const [g] = groups(blocks(running(), true));
      expect(g.live).toBe(true);
      shown.push(T0 + tick * S - g.startedAt!);
    }
    const [still] = groups(blocks([...running(), answer()], true));
    expect(still.live).toBe(true);
    shown.push(T0 + 497 * S - still.startedAt!);
    const [done] = groups(blocks([...running(), answer()]));
    expect(done.live).toBe(false);
    expect(done.durationMs).toBe(497 * S);
    expect(shown.every((ms) => ms <= done.durationMs!)).toBe(true);
    expect(workDuration(done.durationMs!)).toBe(workDuration(shown.at(-1)!));
  });

  it("an exchange stopped before its answer ends at the interrupt", () => {
    const [g] = groups(blocks([...running(), mk("system", "notice", 495 * S, { id: "stop", text: "已中断" })]));
    expect(g.durationMs).toBe(495 * S);
  });

  it("compacted while idle an hour later: the compaction is not part of the time", () => {
    const b = blocks([...running(), answer(), mk("system", "notice", 3600 * S, { id: "idle", text: "上下文已压缩", compact: { trigger: "idle" } })]);
    expect(groups(b)[0].durationMs).toBe(497 * S);
  });
});

describe("titles and plans", () => {
  it("a group that only read and searched says so", () => {
    const b = blocks([user("u1", 0), ...tool("r1", "Read", 1000, undefined, { file_path: "/a.ts" }), ...tool("r2", "Read", 2000, undefined, { file_path: "/b.ts" }), ...tool("r3", "Read", 2500, undefined, { file_path: "/a.ts" }), ...tool("g", "Grep", 3000, undefined, { pattern: "x" }), say("a", "看完了。", 65_000)]);
    const [g] = groups(b);
    expect(explorationSummary(g)).toBe("读取 2 个文件 · 搜索 1 次");
    expect(groupTitle(g)).toBe("已工作 1 分 5 秒 · 读取 2 个文件 · 搜索 1 次");
  });

  it("one that updated its plan does not, the update drawn as a row or as the card (#5156)", () => {
    const todos = { todos: [{ content: "Read", status: "completed" }, { content: "Edit", status: "in_progress" }] };
    const read = (id: string, at: number) => tool(id, "Read", at, undefined, { file_path: `/${id}.ts` });
    const g = groups(blocks([user("u1", 0), ...read("r1", 1000), ...tool("p", "TodoWrite", 1500, undefined, todos), ...read("r2", 2000), say("a", "好。", 6000)]))[0];
    expect(explorationSummary(g)).toBe("");
    expect(groupTitle(g)).toBe("已工作 6 秒");
    const one = groups(blocks([user("u1", 0), ...read("r1", 1000), ...tool("p", "TodoWrite", 1500, undefined, { todos: todos.todos.slice(0, 1) }), say("a", "好。", 6000)]))[0];
    expect(groupTitle(one)).toBe("已工作 6 秒");
  });

  it("one that ran a command does not", () => {
    const g = groups(blocks([user("u1", 0), ...tool("r1", "Read", 1000, undefined, { file_path: "/a.ts" }), ...tool("b", "Bash", 2000), say("a", "好。", 6000)]))[0];
    expect(groupTitle(g)).toBe("已工作 6 秒");
  });

  it("formats durations like cindy's formatSessionDuration, in the language's own units: seconds, then minutes, then hours and days", () => {
    expect(workDuration(0)).toBe("1 秒");
    expect(workDuration(Number.NaN)).toBe("1 秒");
    expect(workDuration(6062)).toBe("6 秒");
    expect(workDuration(59_499)).toBe("59 秒");
    expect(workDuration(65_000)).toBe("1 分 5 秒");
    expect(workDuration(120_000)).toBe("2 分钟");
    expect(workDuration(3_599_000)).toBe("59 分 59 秒");
    expect(workDuration(3_600_000)).toBe("1 小时 0 分");
    expect(workDuration(3_900_000)).toBe("1 小时 5 分");
    expect(workDuration(93_900_000)).toBe("1 天 2 小时 5 分");
    expect(workDuration(86_400_000)).toBe("1 天 0 小时 0 分");
  });

  it("reads as cindy's running status bar with its options: from zero seconds, the seconds always kept under an hour (#5312)", () => {
    expect(workDuration(0, TICKING_DURATION)).toBe("0 秒");
    expect(workDuration(59_000, TICKING_DURATION)).toBe("59 秒");
    expect(workDuration(60_000, TICKING_DURATION)).toBe("1 分 0 秒");
    expect(workDuration(65_000, TICKING_DURATION)).toBe("1 分 5 秒");
    expect(workDuration(3_600_000, TICKING_DURATION)).toBe("1 小时 0 分");
  });

  it("a group without its times is Work details", () => {
    expect(groupTitle({ kind: "group", id: "g", children: [], live: false })).toBe("工作过程");
  });

  it("identifies a nested run that contains only thinking steps (#20097)", () => {
    const thinkingOnly: WorkGroupNode = {
      kind: "group", id: "think-run", live: false, clock: "run", durationMs: 1000,
      children: [{ kind: "step", step: { kind: "thinking", id: "th#0", item: think("th") } }],
    };
    const withTool: WorkGroupNode = {
      kind: "group", id: "tool-run", live: false, clock: "run", durationMs: 1000,
      children: [
        { kind: "step", step: { kind: "thinking", id: "th#0", item: think("th") } },
        { kind: "step", step: { kind: "tool", id: "t1", use: { id: "t1", seq: 1, role: "assistant", kind: "tool_use", tool_name: "Bash", tool_use_id: "t1", tool_input: {} }, images: [] } },
      ],
    };
    const withText: WorkGroupNode = {
      kind: "group", id: "text-run", live: false, clock: "run", durationMs: 1000,
      children: [{ kind: "step", step: { kind: "text", id: "tx#0", item: say("tx", "narration") } }],
    };
    const liveThinking: WorkGroupNode = { ...thinkingOnly, live: true };
    expect(isThinkingOnlyGroup(thinkingOnly)).toBe(true);
    expect(isThinkingOnlyGroup(withTool)).toBe(false);
    expect(isThinkingOnlyGroup(withText)).toBe(false);
    // A live thinking run keeps the live "Working…" capsule label, not the static thinking title.
    expect(isThinkingOnlyGroup(liveThinking)).toBe(false);
  });

  it("keeps every plan update in the manual trace, the latest list of two or more too", () => {
    const todos = (s: string[]) => ({ todos: s.map((content, i) => ({ content, status: i === 0 ? "completed" : i === 1 ? "in_progress" : "pending" })) });
    const items = [user("u1", 0), ...tool("p1", "TodoWrite", 1000, undefined, todos(["Read", "Edit"])), ...tool("t", "Bash", 2000), ...tool("p2", "TodoWrite", 3000, undefined, todos(["Read", "Edit", "Test"])), ...tool("one", "TodoWrite", 3500, undefined, todos(["One"])), say("a", "Done.", 4000)];
    const b = blocks(items);
    expect(topSteps(b)).toEqual(["a"]);
    for (const id of ["p1", "p2", "one"]) expect(folded(b, id)).toBe(true);
    const steps = exchangeSteps(segments(items)[0]);
    const selected = steps.find((s) => s.id === "p2#0") as ToolStep;
    expect(planProgress(planTodos(selected))).toEqual({ done: 1, total: 3, current: "Edit", step: 2, allDone: false });
  });

});

describe("planProgress", () => {
  it("names the next pending step when none is in progress, the same one step points at", () => {
    const p = planProgress([
      { content: "A", status: "completed" },
      { content: "B", status: "pending" },
      { content: "C", status: "pending" },
    ]);
    expect(p).toMatchObject({ done: 1, total: 3, step: 2, current: "B", allDone: false });
  });
  it("names the one in progress, else the last when all are done", () => {
    expect(planProgress([{ content: "A", status: "completed" }, { content: "B", status: "in_progress" }]).current).toBe("B");
    expect(planProgress([{ content: "A", status: "completed" }, { content: "B", status: "completed" }])).toMatchObject({ current: "B", step: 2, allDone: true });
  });
});

describe("groupsHolding (#2719: a background task's notice → the call that started it)", () => {
  const items = () => [
    user("u1", 0),
    think("th", 1000),
    ...tool("grep", "Grep", 2000, 2500, { pattern: "x" }),
    ...tool("bg", "Bash", 3000, 3500, { command: "npm test", run_in_background: true }, "Command running in background with ID: b1"),
    ...tool("read", "Read", 4000, 4500, { file_path: "/a.ts" }),
    say("a", "测试在后台跑，跑完我再看。", 5000),
  ];

  it("names the groups to open, outer first, down to the call", () => {
    const b = blocks(items());
    const path = groupsHolding(b, "tu-bg");
    expect(path).not.toBeNull();
    expect(path!.length).toBeGreaterThan(0);
    // every id on the path is a group, each one inside the one before it
    let level: WorkNode[] = b;
    for (const id of path!) {
      const g = groups(level).find((x) => x.id === id);
      expect(g, id).toBeTruthy();
      level = g!.children;
    }
    expect(level.some((n) => n.kind === "step" && n.step.kind === "tool" && n.step.use.tool_use_id === "tu-bg")).toBe(true);
  });

  it("is empty for a call left in the open, null for one not there", () => {
    const b = blocks([user("u1", 0), ...tool("bg", "Bash", 1000, 1500, { command: "npm test" }), say("a", "好了", 2000)], true);
    const open = b.find((n) => n.kind === "step" && n.step.kind === "tool");
    if (open) expect(groupsHolding(b, "tu-bg")).toEqual([]);
    expect(groupsHolding(blocks(items()), "tu-nope")).toBeNull();
    expect(groupsHolding([], "tu-bg")).toBeNull();
  });

  it("looks in the open timeline's inner groups too", () => {
    const g = (id: string, children: WorkNode[]): WorkGroupNode => ({ kind: "group", id, children, live: false });
    const step = blocks(items()).flatMap(function all(n): WorkNode[] { return n.kind === "group" ? n.children.flatMap(all) : [n]; })
      .find((n) => n.kind === "step" && n.step.kind === "tool" && n.step.use.tool_use_id === "tu-bg")!;
    const tree = [g("outer", [g("inner-1", []), g("inner-2", [step])])];
    expect(groupsHolding(tree, "tu-bg")).toEqual(["outer", "inner-2"]);
  });
});

// #3434: a Workflow call is its run's card, not a row; while the hub lists the run (running or ended) it stays out of the
// folded work
describe("workflow calls", () => {
  const launch = () => [
    user("u1", 0),
    ...tool("grep", "Grep", 1000, 2000, { pattern: "x" }),
    ...tool("wf", "Workflow", 3000, 3000, { name: "parity-audit" }, "Workflow launched in background"),
    say("ans", "Started it in the background.", 4000),
  ];

  it("is not an ordinary row, and a group that launched one did more than read", () => {
    const [seg] = segments(launch());
    const wf = exchangeSteps(seg).find((s) => s.kind === "tool" && s.use.tool_name === "Workflow")!;
    expect(isWorkflowStep(wf)).toBe(true);
    expect(isRowStep(wf)).toBe(false);
    const g = groups(blocks(launch()))[0];
    expect(explorationSummary(g)).toBe("");
  });

  it("keeps workflow execution inside the same summary, whether live or completed", () => {
    const seg = segments(launch())[0];
    const steps = exchangeSteps(seg);
    for (const live of [true, false]) {
      const nodes = workBlocks(steps, { live, turnStart: seg.user?.ts });
      expect(folded(nodes, "wf")).toBe(true);
      expect(topSteps(nodes)).toEqual(["ans"]);
      expect(groups(nodes)).toHaveLength(1);
    }
  });
});

describe("workLineOpen (#2602)", () => {
  it.each(["assistant", "agents"] as const)("%s uses the same collapsed default and manual inspection", (style) => {
    expect(workLineOpen({ style, turnLive: true, remembered: false })).toBe(false);
    expect(workLineOpen({ style, turnLive: true, remembered: false, liveOverride: true })).toBe(true);
    expect(workLineOpen({ style, turnLive: true, remembered: true, liveOverride: false })).toBe(false);
    expect(workLineOpen({ style, turnLive: false, remembered: false, liveOverride: true })).toBe(false);
    expect(workLineOpen({ style, turnLive: false, remembered: true })).toBe(true);
    expect(togglesLiveOverride(style, true)).toBe(true);
    expect(togglesLiveOverride(style, false)).toBe(false);
    expect(nestedLineDefault(style)).toBe(true);
  });
});

describe("workLineStyle (#1614)", () => {
  it("a Persona conversation is assistant style on the assistant page and when opened from the Agents page", () => {
    expect(workLineStyle(true, undefined)).toBe("assistant");
    expect(workLineStyle(false, true)).toBe("assistant");
    expect(workLineStyle(undefined, true)).toBe("assistant");
    expect(workLineStyle(false, false)).toBe("agents");
    expect(workLineStyle(undefined, undefined)).toBe("agents");
  });
});

describe("a tool call's own elapsed time (#8163)", () => {
  const stepOf = (startAt?: number, endAt?: number): ToolStep => {
    const use = mk("assistant", "tool_use", startAt, { id: "c1", tool_name: "Bash", tool_use_id: "tu-c1", tool_input: { command: "npm test" } });
    const result = endAt !== undefined ? mk("user", "tool_result", endAt, { id: "c1-r", tool_use_id: "tu-c1", text: "ok" }) : undefined;
    return { kind: "tool", id: use.id, use, ...(result ? { result } : {}), images: [] };
  };

  it("measures the span purely from the call and result timestamps", () => {
    expect(toolDurationMs(stepOf(1000, 5000))).toBe(4000);
    expect(toolDurationLabel(stepOf(1000, 5000))).toBeNull();
    expect(toolDurationLabel(stepOf(0, 29_999))).toBeNull();
    expect(toolDurationLabel(stepOf(0, 30_000))).toBe("30 秒");
    expect(toolDurationLabel(stepOf(0, 252_000))).toBe("4 分 12 秒");
    // the same formatter as the group total, including its rounding to whole seconds
    expect(toolDurationLabel(stepOf(0, 65_400))).toBe("1 分 5 秒");
  });

  it("omits a sub-second span and a call without a reliable end", () => {
    expect(toolDurationMs(stepOf(1000, 1400))).toBe(400);
    expect(toolDurationLabel(stepOf(1000, 1400))).toBeNull();
    expect(toolDurationMs(stepOf(1000))).toBeNull();
    expect(toolDurationLabel(stepOf(1000))).toBeNull();
  });

  it("treats an inverted or unparseable pair as no duration, never as a guessed span", () => {
    expect(toolDurationMs(stepOf(5000, 1000))).toBeNull();
    expect(toolDurationLabel(stepOf(5000, 1000))).toBeNull();
    const noStart = stepOf(undefined, 5000);
    expect(toolDurationMs(noStart)).toBeNull();
    expect(toolDurationLabel(noStart)).toBeNull();
  });
});
