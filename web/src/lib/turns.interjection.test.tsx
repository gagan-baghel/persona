// @vitest-environment jsdom
// Regression suite for #32887: preserve prior user-facing assistant replies across follow-up
// interjections in long-running turns while strictly keeping per-turn tool execution collapsed
// by default (docs/SUPER_RULES.md Rule 2).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { t } from "../i18n";
import { emptyTaskIndex } from "./tasks";
import {
  chatLines,
  exchangeSteps,
  foldsNeedingBoundaryRecovery,
  mergeItems,
  segments,
  withoutFolded,
} from "./turns";
import type { Item } from "./types";
import { workBlocks } from "./work-groups";
import { ChatContext, type ChatContextValue } from "../views/chat/chat-context";
import { forgetExpanded } from "../views/chat/expanded";
import { ChatLineView } from "../views/chat/Lines";
import { turnCapsule } from "../views/chat/TurnStatusCapsule";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const T0 = Date.parse("2026-12-15T15:00:00Z");
const at = (seconds: number) => new Date(T0 + seconds * 1000).toISOString();

const user = (seq: number, text: string, extra: Partial<Item> = {}): Item => ({
  id: `u${seq}#0`,
  seq,
  role: "user",
  kind: "text",
  text,
  ts: at(seq * 10),
  ...extra,
});
const reply = (seq: number, text: string, extra: Partial<Item> = {}): Item => ({
  id: `a${seq}#0`,
  seq,
  role: "assistant",
  kind: "text",
  text,
  ts: at(seq * 10),
  ...extra,
});
const toolUse = (seq: number, callId: string, command = `echo step-${seq}`): Item => ({
  id: `t${seq}#0`,
  seq,
  role: "assistant",
  kind: "tool_use",
  tool_use_id: callId,
  tool_name: "Bash",
  tool_input: { command },
  ts: at(seq * 10),
});
const toolRes = (seq: number, callId: string, text = "ok"): Item => ({
  id: `r${seq}#0`,
  seq,
  role: "user",
  kind: "tool_result",
  tool_use_id: callId,
  text,
  ts: at(seq * 10),
});
const foldItem = (
  seq: number,
  throughSeq: number,
  opts: Partial<NonNullable<Item["fold"]>> = {},
): Item => ({
  id: `fold:t${seq}#0`,
  seq,
  role: "assistant",
  kind: "fold",
  ts: at(seq * 10),
  fold: {
    items: 5,
    tools: 2,
    thoughts: 0,
    until: at(throughSeq * 10),
    through_seq: throughSeq,
    through_id: `r${throughSeq}#0`,
    ...opts,
  },
});

describe("withoutFolded and mergeItems across real user interjections (#32887)", () => {
  it("preserves prior user-facing replies before steered/queued follow-ups when a folded page arrives", () => {
    const guide1 = "部署步骤：\n1. 打开 https://console.example.com/deploy\n2. 生成访问令牌";
    const guide2 = "权限配置步骤：\n1. 勾选 read/write\n2. 参考 https://docs.example.com/auth";
    const liveHave: Item[] = [
      user(1, "给我部署和登录的操作步骤"),
      reply(2, "先检查当前环境配置。", { narration: true }),
      toolUse(3, "c1", "cat config.yaml"),
      toolRes(4, "c1"),
      reply(5, guide1, { narration: true }),
      toolUse(6, "c2", "check-health"),
      toolRes(7, "c2"),
      user(8, "令牌权限应该怎么选？", { queued: true }),
      toolUse(9, "c3", "inspect-roles"),
      toolRes(10, "c3"),
      reply(11, guide2, { narration: true }),
      toolUse(12, "c4", "verify-policy"),
      toolRes(13, "c4"),
      user(14, "顺便帮我跑一下回归检查", { queued: true }),
      toolUse(15, "c5", "npm test"),
      toolRes(16, "c5"),
      reply(17, "正在跑回归测试，稍等。", { narration: true }),
    ];

    // Server folded page (matches Codex FoldPage keeping opening a2 + FoldWorkLatest folding a5 and a11).
    const foldedPage: Item[] = [
      user(1, "给我部署和登录的操作步骤"),
      reply(2, "先检查当前环境配置。", { narration: true }),
      foldItem(3, 7, { items: 5, tools: 2, thoughts: 0 }),
      user(8, "令牌权限应该怎么选？", { queued: true }),
      foldItem(9, 13, { items: 5, tools: 2, thoughts: 0 }),
      user(14, "顺便帮我跑一下回归检查", { queued: true }),
      foldItem(15, 16, { items: 2, tools: 1, thoughts: 0 }),
      reply(17, "正在跑回归测试，稍等。", { narration: true }),
    ];

    const refreshed = mergeItems(withoutFolded(liveHave, foldedPage), foldedPage);
    const lines = chatLines(refreshed, { live: true });
    const segs = lines.flatMap((line) => (line.kind === "segment" ? [line.seg] : []));

    expect(segs).toHaveLength(3);
    expect(segs[0].user?.text).toBe("给我部署和登录的操作步骤");
    expect(segs[0].answer?.text).toBe(guide1);
    expect(segs[1].user?.text).toBe("令牌权限应该怎么选？");
    expect(segs[1].answer?.text).toBe(guide2);
    expect(segs[2].user?.text).toBe("顺便帮我跑一下回归检查");
    expect(segs[2].answer?.text).toBe("正在跑回归测试，稍等。");

    // Within turn 1, the earlier opening narration ("先检查当前环境配置。") stays collapsed inside work steps (Rule 2).
    const turn0Blocks = workBlocks(exchangeSteps(segs[0]), { live: false, turnStart: segs[0].user?.ts });
    expect(turn0Blocks.filter((n) => n.kind === "step").map((n) => (n.kind === "step" ? n.step.id : ""))).toEqual(["a5#0"]);
    expect(turn0Blocks.filter((n) => n.kind === "group")).toHaveLength(1);
  });

  it("refuses to let a server fold spanning a real user message wipe kept replies or drop before-boundary work", () => {
    const guide1 = "第一步：打开 https://example.com/step-1 并确认账号。";
    const guide2 = "第二步：执行 init 并检查 https://example.com/step-2。";
    const liveHave: Item[] = [
      user(1, "开始排查"),
      toolUse(2, "c1"),
      toolRes(3, "c1"),
      reply(4, guide1),
      toolUse(5, "c2"),
      toolRes(6, "c2"),
      user(7, "下一步怎么操作？", { queued: true }),
      toolUse(8, "c3"),
      toolRes(9, "c3"),
      reply(10, guide2),
      user(11, "继续查日志", { queued: true }),
      toolUse(12, "c4"),
      toolRes(13, "c4"),
      reply(14, "日志已检查完成。"),
    ];

    // Malformed / overly broad fold spanning across user(7) and user(11).
    const spanningFold = foldItem(2, 13, { items: 12, tools: 4, thoughts: 0, until: at(2884) });
    const badPage: Item[] = [
      user(1, "开始排查"),
      spanningFold,
      user(7, "下一步怎么操作？", { queued: true }),
      user(11, "继续查日志", { queued: true }),
      reply(14, "日志已检查完成。"),
    ];

    const refreshed = mergeItems(withoutFolded(liveHave, badPage), badPage);
    const segs = chatLines(refreshed).flatMap((l) => (l.kind === "segment" ? [l.seg] : []));
    expect(segs).toHaveLength(3);
    expect(segs[0].answer?.text).toBe(guide1);
    expect(segs[1].answer?.text).toBe(guide2);
    expect(segs[2].answer?.text).toBe("日志已检查完成。");

    // On a cold page where only the spanning fold + a reply after user(7) exist, mergeItems must NOT
    // silently drop the fold before user(7) just because a10 sits after user(7).
    const coldWithLaterReply = mergeItems([], [
      user(1, "开始排查"),
      spanningFold,
      user(7, "下一步怎么操作？", { queued: true }),
      reply(10, guide2),
    ]);
    expect(coldWithLaterReply.some((it) => it.id === spanningFold.id)).toBe(true);
    expect(coldWithLaterReply.some((it) => it.id === "a10#0")).toBe(true);

    // Before the spanning fold is expanded, segments() must clamp its end timestamp so segment 0's
    // collapsed drawer duration does not bleed past user(7)'s timestamp.
    const coldSegs = segments(coldWithLaterReply);
    expect(coldSegs).toHaveLength(2);
    expect(coldSegs[0].end).toBe(user(7, "").ts);
    expect(coldSegs[1].answer?.text).toBe(guide2);
  });

  it("still refolds intermediate narration inside a single user turn (SUPER_RULES Rule 2)", () => {
    const have: Item[] = [
      user(1, "帮我修复单测"),
      toolUse(2, "c1"),
      toolRes(3, "c1"),
      reply(4, "我先定位到了失败用例。", { narration: true }),
      toolUse(5, "c2"),
      toolRes(6, "c2"),
      reply(7, "单测已经全部修复通过。"),
    ];
    const page: Item[] = [
      user(1, "帮我修复单测"),
      foldItem(2, 6, { items: 5, tools: 2, thoughts: 0 }),
      reply(7, "单测已经全部修复通过。"),
    ];
    const merged = mergeItems(withoutFolded(have, page), page);
    expect(merged.map((i) => i.id)).toEqual(["u1#0", "fold:t2#0", "a7#0"]);
    expect(foldsNeedingBoundaryRecovery(merged)).toEqual([]);
  });

  it("refolds earlier narration before an interjection when the page already keeps a newer reply before that interjection", () => {
    const have: Item[] = [
      user(1, "给我部署指引"),
      toolUse(2, "c1"),
      toolRes(3, "c1"),
      reply(4, "正在读取部署配置。", { narration: true }),
      toolUse(5, "c2"),
      toolRes(6, "c2"),
      reply(7, "最终部署步骤：1. 打开 https://example.com 2. 执行 init"),
      user(8, "下一步怎么验证？", { queued: true }),
      reply(9, "执行 verify 命令即可。"),
    ];
    const page: Item[] = [
      user(1, "给我部署指引"),
      foldItem(2, 6, { items: 5, tools: 2, thoughts: 0 }),
      reply(7, "最终部署步骤：1. 打开 https://example.com 2. 执行 init"),
      user(8, "下一步怎么验证？", { queued: true }),
      reply(9, "执行 verify 命令即可。"),
    ];
    const merged = mergeItems(withoutFolded(have, page), page);
    expect(merged.map((i) => i.id)).toEqual(["u1#0", "fold:t2#0", "a7#0", "u8#0", "a9#0"]);
    expect(foldsNeedingBoundaryRecovery(merged)).toEqual([]);
  });

  it("keeps a thousand folded turns unique and preserves independent manual expansion", () => {
    const have: Item[] = [];
    const page: Item[] = [];
    for (let n = 0; n < 1000; n++) {
      const base = n * 4;
      have.push(user(base + 1, `Question ${n}`), toolUse(base + 2, `call-${n}`), toolRes(base + 3, `call-${n}`));
      page.push(user(base + 1, `Question ${n}`), foldItem(base + 2, base + 3, { items: 2, tools: 1, thoughts: 0 }));
    }
    const merged = mergeItems(withoutFolded(have, page), page);
    expect(merged).toHaveLength(2000);
    expect(new Set(merged.map((it) => it.id)).size).toBe(2000);
    expect(merged.filter((it) => it.kind === "fold")).toHaveLength(1000);
    expect(foldsNeedingBoundaryRecovery(merged)).toEqual([]);

    const expanded = mergeItems(merged, [toolUse(2, "call-0"), toolRes(3, "call-0")]);
    expect(expanded).toHaveLength(2001);
    expect(new Set(expanded.map((it) => it.id)).size).toBe(2001);
    expect(expanded.some((it) => it.id === "fold:t2#0")).toBe(false);
    expect(expanded.filter((it) => it.kind === "fold")).toHaveLength(999);
  });
});

describe("foldsNeedingBoundaryRecovery precision (#32887)", () => {
  it("flags folds spanning a real user boundary regardless of item counts", () => {
    const spanning = foldItem(2, 12, { items: 4, tools: 2, thoughts: 0 });
    const items = [user(1, "第一问"), spanning, user(7, "插话", { queued: true }), reply(13, "最终结果")];
    expect(foldsNeedingBoundaryRecovery(items).map((f) => f.id)).toEqual([spanning.id]);
  });

  it("flags only the latest trailing pre-interjection fold that may hide an assistant reply", () => {
    const f1 = foldItem(2, 4, { items: 5, tools: 2, thoughts: 0 });
    const f2 = foldItem(6, 9, { items: 5, tools: 2, thoughts: 0 });
    const agentCall: Item = { id: "t5#0", seq: 5, role: "assistant", kind: "tool_use", tool_use_id: "ag1", tool_name: "Agent", tool_input: { prompt: "check" } };
    const pureToolsFold = foldItem(11, 14, { items: 4, tools: 2, thoughts: 0 });
    const trailingSingleTurnFold = foldItem(16, 20, { items: 5, tools: 2, thoughts: 0 });
    const items: Item[] = [
      user(1, "第一问"),
      reply(1, "先看下。", { id: "a1#1", narration: true }),
      f1,
      agentCall,
      f2,
      user(10, "第二问", { queued: true }),
      pureToolsFold,
      user(15, "第三问", { queued: true }),
      trailingSingleTurnFold,
      reply(21, "最后回复"),
    ];
    // Only f2 is flagged (latest trailing fold before u10 that may hide text).
    // pureToolsFold has items === tools*2 + thoughts (no hidden text); trailingSingleTurnFold has no following user.
    expect(foldsNeedingBoundaryRecovery(items).map((f) => f.id)).toEqual([f2.id]);
  });

  it("does not flag folds belonging to background or supervision rounds, even with sibling image blocks", () => {
    const supUser = user(1, "督办检查", {
      injected: { kind: "system", state: "supervise", line: "督办巡检" },
      source: { kind: "supervision" },
    });
    const supImage: Item = { id: "u1#1", seq: 1, role: "user", kind: "image", image: { mime: "image/png", lazy: true } };
    const bgFold = foldItem(2, 6, { items: 5, tools: 2, thoughts: 0 });
    const items = [supUser, supImage, bgFold, user(7, "用户提问"), reply(8, "回答")];
    expect(foldsNeedingBoundaryRecovery(items)).toEqual([]);
  });

  it("flags a pre-interjection fold whose tool_use completed after the follow-up (items === tools * 2)", () => {
    const foldWithBgToolAndReply = foldItem(2, 5, { items: 4, tools: 2, thoughts: 0 });
    const items: Item[] = [
      user(1, "启动后台构建并给出配置步骤"),
      foldWithBgToolAndReply,
      user(6, "第二步的令牌在哪里找？", { queued: true }),
      toolRes(7, "bg_build_call"), // matching tool_use was inside foldWithBgToolAndReply
    ];
    expect(foldsNeedingBoundaryRecovery(items).map((f) => f.id)).toEqual([foldWithBgToolAndReply.id]);
  });

  it("does not mistake system, relay, automatic continuation, or hidden feedback for a real follow-up", () => {
    const boundaries: Item[] = [
      user(5, "System check", { injected: { kind: "system", state: "lost_tasks", line: "System check" } }),
      user(5, "Relayed request", { source: { kind: "conversation", conversation_id: "side", title: "Relay" } }),
      user(5, "Automatic continuation", { source: { kind: "followup" } }),
      user(5, "<persona-view-errors>Not visible</persona-view-errors>"),
    ];
    for (const boundary of boundaries) {
      const fold = foldItem(2, 4, { items: 1, tools: 0, thoughts: 0 });
      expect(foldsNeedingBoundaryRecovery([user(1, "Question"), fold, boundary])).toEqual([]);
    }

    const fold = foldItem(2, 4, { items: 1, tools: 0, thoughts: 0 });
    const hidden = user(5, "<persona-view-errors>Not visible</persona-view-errors>");
    expect(foldsNeedingBoundaryRecovery([user(1, "Question"), fold, hidden, user(6, "Real follow-up", { queued: true })])).toEqual([fold]);
  });
});

describe("rendered multi-interjection timeline visibility and Rule 2 collapse (#32887)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeAll(async () => {
    await turnCapsule.load();
  });

  beforeEach(() => {
    forgetExpanded();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });

  it("keeps prior multi-step instructions visible across 2 follow-ups while each turn's tools stay collapsed by default", () => {
    const guide1 = "第一步操作指引：\n1. 打开 https://console.example.com/setup\n2. 复制环境密钥";
    const guide2 = "第二步排查指引：\n1. 检查端口 8080\n2. 访问 https://docs.example.com/troubleshoot";
    const items: Item[] = [
      user(1, "请给我部署和登录的操作步骤", { client_msg_id: "m1" }),
      reply(2, "我先查一下部署文档。", { narration: true }),
      toolUse(3, "c1", "cat deploy.md"),
      toolRes(4, "c1"),
      reply(5, guide1),
      toolUse(6, "c2", "check-env"),
      toolRes(7, "c2"),
      user(8, "启动后端口报错怎么排查？", { queued: true, client_msg_id: "m2" }),
      toolUse(9, "c3", "ss -tlnp"),
      toolRes(10, "c3"),
      reply(11, guide2),
      user(12, "再帮我顺便跑一遍完整回归", { queued: true, client_msg_id: "m3" }),
      toolUse(13, "c4", "npm run test:all"),
      toolRes(14, "c4"),
      toolUse(15, "c5", "npm run build"), // still running!
    ];

    const lines = chatLines(items, { live: true });
    const ctx: ChatContextValue = { tasks: emptyTaskIndex(), subagents: [], scope: "interject:", lineStyle: "assistant" };
    act(() => {
      root.render(
        <ChatContext.Provider value={ctx}>
          {lines.map((line) => (
            <ChatLineView key={line.id} line={line} mid="m1" sid="s1" assistant expandFold={async () => true} />
          ))}
        </ChatContext.Provider>,
      );
    });

    const sections = host.querySelectorAll<HTMLElement>("[data-segment]");
    expect(sections).toHaveLength(3);

    // Both prior instruction replies stay visibly anchored on the main timeline without opening any drawer.
    expect(sections[0].querySelector("[data-answer]")?.textContent).toContain("第一步操作指引");
    expect(sections[0].querySelector("[data-answer]")?.textContent).toContain("https://console.example.com/setup");
    expect(sections[1].querySelector("[data-answer]")?.textContent).toContain("第二步排查指引");
    expect(sections[1].querySelector("[data-answer]")?.textContent).toContain("https://docs.example.com/troubleshoot");

    // Earlier within-turn narration & every turn's tool calls stay collapsed by default (Rule 2).
    expect(sections[0].textContent).not.toContain("我先查一下部署文档");
    expect(sections[0].textContent).not.toContain("cat deploy.md");
    expect(sections[1].textContent).not.toContain("ss -tlnp");
    expect(sections[2].textContent).not.toContain("npm run test:all");

    const workButtons = host.querySelectorAll<HTMLButtonElement>("[data-work-group] > button");
    expect(workButtons).toHaveLength(3);
    for (const btn of workButtons) {
      expect(btn.getAttribute("aria-expanded")).toBe("false");
    }

    // Already-answered follow-up u8 must not stay stuck showing the "Queued / 排队中" label.
    const queuedLabel = t("chat-segmentview.queued");
    expect(sections[1].querySelector("[data-user-bubble]")?.textContent).not.toContain(queuedLabel);

    // Manual expansion of turn 1's collapsed drawer reveals its tools and earlier narration (Rule 2.4).
    act(() => workButtons[0].click());
    expect(workButtons[0].getAttribute("aria-expanded")).toBe("true");
    expect(sections[0].querySelector("[data-work-detail]")?.textContent).toContain("我先查一下部署文档");
    expect(sections[0].querySelector("[data-work-detail]")?.textContent).toContain("deploy.md");
    // Expanding turn 1 leaves turn 2's and turn 3's drawers collapsed.
    expect(workButtons[1].getAttribute("aria-expanded")).toBe("false");
    expect(workButtons[2].getAttribute("aria-expanded")).toBe("false");
  });

  it("clears stale queued labels on consecutive follow-ups once newer work starts", () => {
    const items: Item[] = [
      user(1, "Show the setup steps"),
      reply(2, "Open the settings page and copy the setup value."),
      user(3, "First follow-up", { queued: true, client_msg_id: "first-follow-up" }),
      user(4, "Second follow-up", { queued: true, client_msg_id: "second-follow-up" }),
      toolUse(5, "newer-work", "check setup"),
    ];
    const draw = (entries: Item[]) => {
      const lines = chatLines(entries, { live: true });
      const ctx: ChatContextValue = { tasks: emptyTaskIndex(), subagents: [], scope: "consecutive:", lineStyle: "assistant" };
      act(() => {
        root.render(
          <ChatContext.Provider value={ctx}>
            {lines.map((line) => (
              <ChatLineView key={line.id} line={line} mid="m1" sid="s1" assistant expandFold={async () => true} />
            ))}
          </ChatContext.Provider>,
        );
      });
    };

    draw(items.slice(0, -1));
    const queuedLabel = t("chat-segmentview.queued");
    let sections = host.querySelectorAll<HTMLElement>("[data-segment]");
    expect(sections).toHaveLength(3);
    expect(sections[1].querySelector("[data-user-bubble]")?.textContent).toContain(queuedLabel);
    expect(sections[2].querySelector("[data-user-bubble]")?.textContent).toContain(queuedLabel);

    draw(items);
    sections = host.querySelectorAll<HTMLElement>("[data-segment]");
    expect(sections[0].querySelector("[data-answer]")?.textContent).toContain("Open the settings page");
    expect(sections[1].querySelector("[data-user-bubble]")?.textContent).not.toContain(queuedLabel);
    expect(sections[2].querySelector("[data-user-bubble]")?.textContent).not.toContain(queuedLabel);
  });
});
