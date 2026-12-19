// @vitest-environment jsdom
// #2602: every conversation shares one collapsed summary and one replace-in-place latest text slot.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { emptyTaskIndex } from "../../lib/tasks";
import { getState } from "../../lib/store";
import type { Item } from "../../lib/types";
import { segments, segmentIdentity, type Segment, type Step } from "../../lib/turns";
import type { WorkLineStyle } from "../../lib/work-groups";
import { ChatContext, type ChatContextValue } from "./chat-context";
import { forgetExpanded, openExpanded } from "./expanded";
import { SegmentView } from "./SegmentView";
import { turnCapsule } from "./TurnStatusCapsule";

beforeAll(async () => {
  await turnCapsule.load();
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const T0 = Date.parse("2026-11-04T10:00:00Z");
const at = (s: number) => new Date(T0 + s * 1000).toISOString();
const tool = (n: number, done = true): Step => ({
  kind: "tool", id: `t${n}#0`,
  use: { id: `t${n}#0`, seq: n, role: "assistant", kind: "tool_use", tool_name: "Bash", tool_use_id: `c-${n}`, tool_input: { command: `echo ${n}` }, ts: at(n) },
  result: done ? { id: `t${n}-r#0`, seq: n, role: "user", kind: "tool_result", tool_use_id: `c-${n}`, text: "ok", ts: at(n + 1) } : undefined,
  images: [],
});
const words = (n: number, text: string): Step => {
  const item: Item = { id: `a${n}#0`, seq: n, role: "assistant", kind: "text", text, ts: at(n) };
  return { kind: "text", id: item.id, item };
};
const seg = (steps: Step[]): Segment => ({ id: "seg", steps, tools: steps.length, thoughts: 0, replies: 0, folds: [], start: at(0) });
let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  forgetExpanded();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });
function draw(style: WorkLineStyle, s: Segment, live: boolean, expand: (f: Item) => Promise<boolean | void> = async () => {}, streaming?: string) {
  const ctx: ChatContextValue = { tasks: emptyTaskIndex(), subagents: [], scope: "x:", lineStyle: style };
  act(() => root.render(<ChatContext.Provider value={ctx}><SegmentView key={segmentIdentity(s)} seg={s} live={live} mid="m" sid="s" expandFold={expand} streaming={streaming} /></ChatContext.Provider>));
}
// the header, or the one in the row it shares with the plan's chip (PlanCard.tsx PlanHead)
const header = () => host.querySelector<HTMLButtonElement>("[data-work-group] > button, [data-work-group] > [data-work-head] > button")!;
const detail = () => host.querySelector("[data-work-detail]");
const detailText = () => detail()?.textContent ?? "";
const slot = () => host.querySelector("[data-latest-text]");
const tap = () => act(() => header().click());
const openInnerRuns = () => {
  for (const b of host.querySelectorAll<HTMLButtonElement>("[data-work-detail] [data-work-group] > button")) {
    if (b.getAttribute("aria-expanded") === "false") act(() => b.click());
  }
};
const running = [tool(1), words(2, "First progress."), tool(3), words(4, "Latest progress."), tool(5, false)];
const finished = [...running.slice(0, -1), tool(5), words(9, "Final result.")];

describe("friendly live working status", () => {
  const conn = getState().conn;
  const summary = "Search GitHub for related latency and progress UI across existing issues";
  const command = "gh issue list --search 'progress UI'";
  const bash = tool(5, false) as Extract<Step, { kind: "tool" }>;
  const active = { ...bash, use: { ...bash.use, tool_input: { command, toolSummary: summary, description: summary, cwd: "/example/project", timeout: 120 } } };

  afterEach(async () => {
    vi.useRealTimers();
    getState().conn = conn;
    await initI18n("zh-Hans");
  });

  it.each([
    ["en", "Checking GitHub", "2 steps finished", "21s", "22s"],
    ["zh-Hans", "正在查 GitHub", "已完成 2 步", "21 秒", "22 秒"],
    ["ja", "GitHub を確認中", "2 ステップ完了", "21秒", "22秒"],
  ])("in %s shows confirmed progress and exposes the original call on demand", async (lang, label, count, elapsed, nextElapsed) => {
    await initI18n(lang);
    vi.useFakeTimers();
    vi.setSystemTime(T0 + 21_000);
    getState().conn = "online";
    const steps = [tool(1), words(2, "First update"), tool(3), words(4, "Latest update"), active];
    draw("assistant", seg(steps), true);
    expect(header().getAttribute("aria-expanded")).toBe("false");
    expect(header().textContent).toContain(label);
    expect(header().textContent).toContain(count);
    expect(header().querySelector("[data-work-elapsed]")?.textContent).toBe(elapsed);
    expect(header().textContent).not.toContain(summary);
    expect(header().textContent).not.toContain(command);
    expect(detail()).toBeNull();

    await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
    expect(header().querySelector("[data-work-elapsed]")?.textContent).toBe(nextElapsed);
    tap();
    openInnerRuns();
    const row = host.querySelector<HTMLButtonElement>('[data-tool-use="c-5"] > button')!;
    expect(row.getAttribute("aria-expanded")).toBe("false");
    expect(row.textContent).toContain(label);
    expect(row.title).not.toContain(summary);
    act(() => row.click());
    const input = row.parentElement!.querySelector("[data-inline-detail]")!;
    expect(input.textContent).toContain(summary);
    expect(input.textContent).toContain(command);
    expect(input.textContent).toContain("/example/project");
    expect(input.textContent).toContain("timeout: 120");
  });

  it.each([
    ["zh-Hans", "正在运行命令"],
    ["ja", "コマンドを実行中"],
  ])("keeps legacy English description-only calls inside the %s Agent trace", async (lang, label) => {
    await initI18n(lang);
    const legacy = { ...active, use: { ...active.use, tool_input: { description: summary } } };
    draw("agents", seg([legacy]), true);
    expect(header().textContent).toContain(label);
    expect(header().textContent).not.toContain("Search GitHub");
    tap();
    const row = host.querySelector<HTMLButtonElement>('[data-tool-use="c-5"] > button')!;
    expect(row.textContent).toContain(label);
    expect(row.title).not.toContain("Search GitHub");
    act(() => row.click());
    expect(detailText()).toContain(summary);
  });

  it("opens the recorded summary and line bounds for a file call", () => {
    const read = {
      ...active,
      use: { ...active.use, tool_name: "Read", tool_input: { file_path: "/example/notes.md", StartLine: 2, EndLine: 18, toolSummary: summary } },
    };
    draw("assistant", seg([read]), true);
    expect(header().textContent).toContain("正在读文件 · notes.md");
    tap();
    const row = host.querySelector<HTMLButtonElement>('[data-tool-use="c-5"] > button')!;
    expect(row.getAttribute("aria-expanded")).toBe("false");
    act(() => row.click());
    expect(detailText()).toContain(summary);
    expect(detailText()).toContain('"EndLine": 18');
    expect(detailText()).toContain('"/example/notes.md"');
  });
});

describe.each(["assistant", "agents"] as const)("%s compact execution", (style) => {
  it("starts folded with one latest text, no tool or thinking preview", () => {
    draw(style, seg(running), true);
    expect(header().getAttribute("aria-expanded")).toBe("false");
    expect(detail()).toBeNull();
    expect(slot()?.textContent).toContain("Latest progress.");
    expect(host.textContent).not.toContain("First progress.");
    expect(host.textContent).not.toContain("echo 1");
    expect(header().textContent).toContain("正在运行命令");
    expect(host.textContent).not.toContain("echo 5");
    expect(host.textContent).not.toContain("echo 3");
    expect(host.querySelectorAll("[data-work-group]")).toHaveLength(1);
    expect(host.querySelector("[data-live-preview]")).toBeNull();
  });
  it("replaces text in the same DOM slot, retaining older text for manual inspection", () => {
    draw(style, seg(running), true);
    const originalSlot = slot();
    draw(style, seg([...running, words(6, "New progress."), tool(7, false)]), true);
    expect(slot()).toBe(originalSlot);
    expect(slot()?.textContent).toContain("New progress.");
    expect(host.textContent).not.toContain("Latest progress.");
    tap();
    expect(detailText()).toContain("First progress.");
    expect(detailText()).toContain("Latest progress.");
    openInnerRuns();
    for (const n of [1, 3, 5, 7]) expect(detailText()).toContain(`echo ${n}`);
  });
  it("folds long intermediate Markdown too, keeping only the final result", () => {
    draw(style, seg([tool(1), words(2, `## Intermediate report\n${"Example progress. ".repeat(50)}`), tool(3), words(4, "Final result.")]), false);
    expect(host.textContent).not.toContain("Intermediate report");
    expect(slot()?.textContent).toContain("Final result.");
    tap();
    expect(detailText()).toContain("Intermediate report");
  });
  it("opens a single running call manually; later calls do not reset the choice", () => {
    draw(style, seg([tool(1, false)]), true);
    expect(header().disabled).toBe(false);
    expect(detail()).toBeNull();
    tap();
    expect(detailText()).toContain("echo 1");
    draw(style, seg([tool(1), tool(2, false)]), true);
    expect(header().getAttribute("aria-expanded")).toBe("true");
    expect(detailText()).toContain("echo 2");
    tap();
    draw(style, seg([tool(1), tool(2), tool(3, false)]), true);
    expect(header().getAttribute("aria-expanded")).toBe("false");
  });
  it("completion collapses a manually opened run and restores the slot for the final reply", () => {
    draw(style, seg(running), true);
    tap();
    expect(slot()).toBeNull();
    draw(style, seg(finished), false);
    expect(header().getAttribute("aria-expanded")).toBe("false");
    expect(slot()?.textContent).toContain("Final result.");
    tap();
    for (const n of [1, 3, 5]) expect(detailText()).toContain(`echo ${n}`);
    expect(detailText()).toContain("Latest progress.");
    tap();
    expect(header().getAttribute("aria-expanded")).toBe("false");
  });
  it("does not restore a historical expansion when a resumed untouched run completes", () => {
    draw(style, seg(finished), false);
    tap();
    expect(header().getAttribute("aria-expanded")).toBe("true");
    draw(style, seg([...finished, tool(10, false)]), true);
    expect(header().getAttribute("aria-expanded")).toBe("false");
    draw(style, seg([...finished, tool(10), words(12, "Resumed result.")]), false);
    expect(header().getAttribute("aria-expanded")).toBe("false");
    tap();
    expect(detailText()).toContain("echo 10");
  });
  it("streaming replaces persisted narration, then commits the final text without a duplicate", () => {
    draw(style, seg(running), true);
    const originalSlot = slot();
    draw(style, seg(running), true, undefined, "New streamed progress.");
    expect(slot()).toBe(originalSlot);
    expect(slot()?.querySelectorAll("[data-answer]")).toHaveLength(1);
    expect(slot()?.textContent).toContain("New streamed progress.");
    expect(host.textContent).not.toContain("Latest progress.");
    tap();
    expect(detailText()).toContain("Latest progress.");
    expect(detail()?.contains(slot())).toBe(true);
    draw(style, seg(finished), false);
    expect(detail()?.contains(slot())).not.toBe(true);
    expect(host.querySelectorAll("[data-latest-text]")).toHaveLength(1);
    expect(slot()?.querySelectorAll("[data-answer]")).toHaveLength(1);
    expect(slot()?.textContent).toContain("Final result.");
  });
  it("keeps a text-only summary open when its first tool arrives", () => {
    const steps = [words(1, "Earlier text."), words(2, "Latest text.")];
    draw(style, seg(steps), true);
    tap();
    expect(detailText()).toContain("Earlier text.");
    expect(detailText()).toContain("Latest text.");
    draw(style, seg([...steps, tool(3, false)]), true);
    expect(header().getAttribute("aria-expanded")).toBe("true");
    expect(detailText()).toContain("echo 3");
  });
  it("does not drop earlier text across an unloaded history gap", () => {
    const first = words(1, "Earlier history text.");
    const later = words(2, "Latest history text.") as Extract<Step, { kind: "text" }>;
    draw(style, seg([first, { ...later, item: { ...later.item, ts: at(3600) } }]), false);
    expect(host.textContent).toContain("Earlier history text.");
    expect(slot()?.textContent).toContain("Latest history text.");
  });
  it("jump-to-call opens a running summary and completion still collapses it", () => {
    draw(style, seg(running), true);
    const id = host.querySelector<HTMLElement>("[data-work-group]")!.dataset.groupId!;
    act(() => openExpanded([`x:${id}`, "x:work-1.0"]));
    expect(header().getAttribute("aria-expanded")).toBe("true");
    expect(detailText()).toContain("echo 1");
    expect(detailText()).toContain("Latest progress.");
    expect(slot()).toBeNull();
    draw(style, seg(finished), false);
    expect(header().getAttribute("aria-expanded")).toBe("false");
  });
  it("all tool kinds and every plan update stay inside one summary until manually opened", async () => {
    const named = (n: number, name: string, input: Record<string, unknown>): Step => {
      const s = tool(n) as Extract<Step, { kind: "tool" }>;
      return { ...s, use: { ...s.use, tool_name: name, tool_input: input } };
    };
    const steps = [
      named(1, "TodoWrite", { todos: [{ content: "First plan", status: "pending" }, { content: "Second step", status: "pending" }] }),
      named(2, "TodoWrite", { todos: [{ content: "Revised plan", status: "pending" }, { content: "Last step", status: "pending" }] }),
      named(3, "Agent", { description: "Example subagent", prompt: "Check the example" }),
      named(4, "Workflow", { name: "Example workflow" }), words(5, "Latest text."),
    ];
    draw(style, seg(steps), true);
    expect(host.querySelectorAll("[data-work-group]")).toHaveLength(1);
    expect(host.textContent).not.toContain("Example subagent");
    expect(host.textContent).not.toContain("Example workflow");
    await act(async () => { header().click(); await vi.dynamicImportSettled(); });
    expect(detailText()).toContain("Example subagent");
    expect(detailText()).toContain("Example workflow");
    // the plan is never a card among the steps (its chip is the header's, PlanCard.interact.test.tsx): every update
    // stays inspectable as a row
    expect(detail()!.querySelector("[data-plan-card], [data-plan-chip]")).toBeNull();
    expect(detail()!.querySelectorAll('[data-action-row="TodoWrite"]')).toHaveLength(2);
  });
  it("reloaded completed history starts folded and remains manually inspectable", () => {
    draw(style, seg(finished), false);
    expect(header().getAttribute("aria-expanded")).toBe("false");
    tap();
    expect(detailText()).toContain("First progress.");
    expect(detailText()).toContain("echo 1");
  });
});

const fold = (a: number, b: number): Step => {
  const item: Item = { id: `fold:t${a}#0`, seq: a, role: "assistant", kind: "fold", ts: at(a), fold: { items: (b - a + 1) * 2, tools: b - a + 1, thoughts: 0, until: at(b + 1), through_seq: b } };
  return { kind: "fold", id: item.id, item };
};
const calls = (a: number, b: number) => Array.from({ length: b - a + 1 }, (_, i) => tool(a + i));
function foldingChat(style: WorkLineStyle, start: Step[], live: boolean) {
  let steps = start;
  const expand = vi.fn(async (f: Item) => {
    steps = steps.flatMap((s) => s.kind === "fold" && s.item.id === f.id ? calls(f.seq, f.fold!.through_seq) : [s]);
    draw(style, seg(steps), live, expand);
  });
  return { expand, draw: () => draw(style, seg(steps), live, expand) };
}
const settle = async () => { for (let i = 0; i < 10; i++) await act(() => new Promise<void>((r) => setTimeout(r, 2))); };
describe.each(["assistant", "agents"] as const)("%s folded history", (style) => {
  it("keeps manual expansion when a fold resolves to a nonzero tool block", async () => {
    const folded = fold(1, 1);
    const text = words(3, "Latest text.");
    const first = tool(1) as Extract<Step, { kind: "tool" }>;
    const expanded = { ...first, id: "t1#1", use: { ...first.use, id: "t1#1" } };
    const sourceSegment = (steps: Step[]) => segments(steps.flatMap((s) => s.kind === "tool" ? [s.use, ...(s.result ? [s.result] : [])] : [s.item]))[0];
    const before = sourceSegment([folded, text]);
    const after = sourceSegment([expanded, text]);
    expect(before.id).not.toBe(after.id);
    const expand = vi.fn(async () => draw(style, after, true, expand));
    draw(style, before, true, expand);
    tap();
    const openSlot = slot();
    expect(detail()?.contains(openSlot)).toBe(true);
    await settle();
    expect(slot()).toBe(openSlot);
    expect(expand).toHaveBeenCalledTimes(1);
    expect(header().getAttribute("aria-expanded")).toBe("true");
    expect(detailText()).toContain("echo 1");
  });
  it.each([true, false])("fetches folded tools only when manually opened (live=%s)", async (live) => {
    const chat = foldingChat(style, [fold(1, 3), words(4, "Earlier progress."), fold(5, 7), words(8, "Latest text.")], live);
    chat.draw();
    await settle();
    expect(chat.expand).not.toHaveBeenCalled();
    expect(host.textContent).not.toContain("Earlier progress.");
    tap();
    await settle();
    expect(new Set(chat.expand.mock.calls.map(([f]) => f.seq))).toEqual(new Set([1, 5]));
    openInnerRuns();
    for (const n of [1, 2, 3, 5, 6, 7]) expect(detailText()).toContain(`echo ${n}`);
    expect(detailText()).toContain("Earlier progress.");
    expect(host.querySelectorAll('[data-work-group] > button span[style*="width: 11px"]')).toHaveLength(0);
  });
  it("stops rendering the fold loading spinner on failure while keeping live steps and retry working", async () => {
    let steps: Step[] = [fold(1, 5), tool(6, false)];
    let rejectNext = true;
    const expand = vi.fn(async (f: Item) => {
      if (rejectNext) throw new Error("409 missing_generation");
      steps = steps.flatMap((s) => s.kind === "fold" && s.item.id === f.id ? calls(f.seq, f.fold!.through_seq) : [s]);
      draw(style, seg(steps), true, expand);
      return true;
    });
    draw(style, seg(steps), true, expand);
    tap();
    await settle();
    expect(host.textContent).toContain(t("chat-workgroup.load_failed"));
    expect(host.textContent).not.toContain("正在取 10 条");
    expect(detailText()).toContain("echo 6");
    const retry = host.querySelector<HTMLButtonElement>('[role="status"] button')!;
    expect(retry.textContent).toBe("重试");
    rejectNext = false;
    act(() => retry.click());
    await settle();
    expect(host.textContent).not.toContain(t("chat-workgroup.load_failed"));
    expect(host.textContent).not.toContain("正在取 10 条");
    for (const n of [1, 2, 3, 4, 5, 6]) expect(detailText()).toContain(`echo ${n}`);
  });
  it.each(["incomplete", "rejected"])("continues later folds after an %s read and on Retry", async (failure) => {
    const expand = vi.fn(async (item: Item) => {
      if (item.seq !== 1) return true;
      if (failure === "rejected") throw new Error("409 missing_generation");
      return false;
    });
    draw(style, seg([fold(1, 3), words(4, "Earlier progress."), fold(5, 7)]), false, expand);
    tap();
    await settle();
    expect(expand.mock.calls.map(([item]) => item.seq)).toEqual([1, 5]);
    expect(host.textContent).toContain(t("chat-workgroup.load_failed"));
    const retry = host.querySelector<HTMLButtonElement>('[role="status"] button')!;
    act(() => retry.click());
    await settle();
    expect(expand.mock.calls.map(([item]) => item.seq)).toEqual([1, 5, 1, 5]);
    expect(host.textContent).toContain(t("chat-workgroup.load_failed"));
    expect(host.textContent).not.toContain("正在取 10 条");
  });
  it("shows Retry and stops spinning when expandFold resolves incomplete (false)", async () => {
    const expand = vi.fn(async () => false);
    draw(style, seg([fold(1, 5)]), false, expand);
    tap();
    await settle();
    expect(expand).toHaveBeenCalledTimes(1);
    expect(host.textContent).toContain(t("chat-workgroup.load_failed"));
    expect(host.textContent).not.toContain("正在取 10 条");
    expect(detail()).toBeNull();
  });
});
