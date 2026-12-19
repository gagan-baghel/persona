// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { currentLanguage, initI18n, t } from "../../i18n";
import { applyLeadersEvent, resetDirectionNames } from "../../lib/direction-names";
import { applyCompleteSessions, reset } from "../../lib/store";
import { chatLines, mergeItems, segments, type ChatLine } from "../../lib/turns";
import { emptyTaskIndex } from "../../lib/tasks";
import type { Item, Machine } from "../../lib/types";
import { ChatContext } from "./chat-context";
import { ChatLineView } from "./Lines";
import SupervisionInput from "./SupervisionInput";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
window.matchMedia ??= ((media: string) => ({ matches: false, media, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;

// i18n-ignore: these exact markers are the supervision wire contract, not UI copy.
const input = '📋 督办：你派出去的任务有 1 个要你处理\n<persona-supervision level="triage" />\n这是 Persona 的督办消息\nOriginal fictional input';
const structured = [
  '<persona-context kind="message-source" title="">',
  '{"kind":"supervision","relay_id":"relay-example"}',
  "</persona-context>",
  "📋 督办：你派出去的任务有 1 个要你处理",
  "（这是 Persona 的督办消息，不是用户发的。）",
  '<persona-supervision level="triage" />',
  "<persona-supervision-round />",
  "",
  `1. 任务「Release notes」（todo_example，signal=estimate_due，链接 ${location.origin}/todos/todo_example，来源对话：「Agent System Context Initialization」（direction-example），链接 ${location.origin}/persona/direction-example）：（The automatic estimate reached its review point: expected 6 minutes; 6 minutes have elapsed.`,
  "）；在 Example computer session_id=1234abcd",
  "   验收标准用 todo_get 取原文",
  "   最初的要求（2026-12-01 用户原话）：> Comment 1 > Selected text: > > First line > > Second line",
  "   它说：",
  "   **Checks passed**",
  "   Notes are ready",
  "   它给的证据：",
  "   - [Release checks](https://example.com/checks)",
  "   - [Unsafe link](javascript:alert%281%29)",
  "   它交回的文件（已经放到你这台电脑上，直接读；不要让它贴内容）：",
  "   - preview.png：/tmp/fictional-preview.png",
].join("\n");
const u: Item = { id: "input#0", seq: 1, role: "user", kind: "text", text: input };
// An input no reader understands shows its title and words, never the markers written for the model (#29529).
function expectInputWords() {
  const words = host.querySelector("[data-supervision-input] [data-supervision-words]");
  expect(host.querySelector("[data-supervision-input] pre")).toBeNull();
  expect(words?.textContent).toContain("📋 督办：你派出去的任务有 1 个要你处理");
  expect(words?.textContent).toContain("Original fictional input");
  expect(words?.textContent).not.toContain("<persona-supervision");
}
const image: Item = { id: "input#1", seq: 1, role: "user", kind: "image" };
const thought: Item = { id: "thought#0", seq: 2, role: "assistant", kind: "thinking", text: "Inspecting fictional evidence" };
const use: Item = { id: "read#0", seq: 3, role: "assistant", kind: "tool_use", tool_use_id: "read-call", tool_name: "Read", tool_input: { file_path: "/tmp/fictional-example.txt" } };
const result: Item = { id: "read-result#0", seq: 4, role: "user", kind: "tool_result", tool_use_id: "read-call", text: "Fictional source text" };
const finish: Item = { id: "finish#0", seq: 5, role: "assistant", kind: "tool_use", tool_use_id: "finish-call", tool_name: "supervision_finish", tool_input: { visibility: "silent", summary: "Fictional result" } };
const receipt: Item = { id: "finish-result#0", seq: 6, role: "user", kind: "tool_result", tool_use_id: "finish-call", text: '{"visibility":"silent","summary":"Fictional result","level":"triage"}' };
const answer: Item = { id: "answer#0", seq: 7, role: "assistant", kind: "text", text: "Fictional final reply" };
const next: Item = { id: "next#0", seq: 8, role: "user", kind: "text", text: "A later real request", queued: true, client_msg_id: "fictional-next" };
const initial = [u, thought, use, result, finish, receipt, answer];
const language = currentLanguage();
let host: HTMLDivElement;
let root: Root;
let scope: string;
let n = 0;

beforeEach(async () => {
  await initI18n("zh-Hans");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  scope = `fictional-supervision-${++n}:`;
});
afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  reset();
  resetDirectionNames();
  await initI18n(language);
});
function draw(items: Item[], live = false, streaming?: string, expandFold: (f: Item) => Promise<void> = async () => {}) {
  const lines = chatLines(items, { live });
  act(() => root.render(<ChatContext.Provider value={{ tasks: emptyTaskIndex(), subagents: [], scope }}>
    {lines.map((line) => <ChatLineView key={line.id} line={line} mid="fictional-machine" sid="fictional-chat" assistant streaming={streaming} expandFold={expandFold} />)}
  </ChatContext.Provider>));
}
const toggle = () => host.querySelector<HTMLButtonElement>("[data-supervision] > button")!;
async function openTrace() {
  await act(async () => {
    toggle().click();
    await vi.dynamicImportSettled();
  });
  await act(async () => { await vi.dynamicImportSettled(); });
}

function seedMachines(machines: Machine[]) {
  applyCompleteSessions([{ machine_id: "fictional-machine", session_id: "fictional-chat", title: "Example chat", cwd: "", status: "idle" }], [], { machines });
}

describe("quiet supervision rendering", () => {
  it("defaults to a one-line outcome, keeping a later queued user input in the open", () => {
    draw([...initial, next]);
    expect(toggle().textContent).toBe("@督办巡检 · Fictional result");
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    expect(toggle().className).toContain("text-ink-2");
    expect(toggle().className).toContain("pointer-coarse:min-h-11");
    expect(toggle().className).toContain("whitespace-nowrap");
    expect(host.textContent).not.toContain("Fictional final reply");
    expect(host.textContent).not.toContain("Original fictional input");
    expect(host.querySelector("[data-user-bubble]")?.textContent).toContain(next.text);
  });

  it("shows the role activity mark, engine, outcome, and inline disclosure for a folded round", async () => {
    const lines = chatLines(initial, { live: false });
    const fetchCatalog = vi.fn(async () => Response.json({ roles: { supervise: { display_name: "Project guide" } } }));
    vi.stubGlobal("fetch", fetchCatalog);
    await act(async () => root.render(<ChatContext.Provider value={{ tasks: emptyTaskIndex(), subagents: [], scope, collaborationRoles: true, manager: "fictional-assistant" }}>
      <ChatLineView line={lines[0]} mid="fictional-machine" sid="fictional-chat" launcher="agy" assistant expandFold={async () => {}} />
    </ChatContext.Provider>));
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(host.querySelector("[data-supervision][data-role-activity-card]")).not.toBeNull();
    expect(toggle().querySelector('[data-state="done"]')).not.toBeNull();
    expect(toggle().querySelector("span:last-child svg path")).not.toBeNull();
    expect(toggle().querySelector("[data-role-activity-binding]")?.textContent).toBe("@Project guide · Agy");
    expect(toggle().textContent).toContain(t("chat-supervision.activity_title"));
    expect(toggle().textContent).toContain("Fictional result");
    expect(toggle().textContent).toContain(t("chat-supervision.activity_done"));
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    await openTrace();
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector("[data-answer]")?.textContent).toBe(answer.text);
  });

  it.each([[true, false, "working"], [false, true, "error"], [false, false, "done"]] as const)(
    "shows a supervision activity card (live=%s, cut=%s) with a separate visible reply",
    async (live, cut, state) => {
      const [seg] = segments([{ ...u, text: structured.replace("signal=estimate_due", "signal=review") }, answer]);
      const line: ChatLine = { kind: "segment", id: seg.id, seg: { ...seg, cut }, live };
      await act(async () => {
        root.render(<ChatContext.Provider value={{ tasks: emptyTaskIndex(), subagents: [], scope, collaborationRoles: true }}>
          <ChatLineView line={line} mid="fictional-machine" sid="fictional-chat" launcher="agy" assistant expandFold={async () => {}} />
        </ChatContext.Provider>);
      });
      await act(async () => { await vi.dynamicImportSettled(); });
      const card = host.querySelector("[data-role-activity-card]")!;
      const button = card.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
      expect(card.className).toContain("overflow-hidden rounded-card bg-surface shadow-card");
      expect(button.classList.contains("bg-transparent")).toBe(true);
      expect(button.className).not.toMatch(/\brounded-/);
      expect(button.textContent).toContain(t("chat-supervision.activity_review", { title: "Release notes" }));
      expect(button.querySelector(`[data-state="${state}"]`)).not.toBeNull();
      expect(card.querySelector("[data-supervision-task]")).toBeNull();
      expect(host.querySelector(".chat-source")).toBeNull();
      await vi.waitFor(() => expect(host.querySelector("[data-answer]")?.textContent).toContain(answer.text));
      expect(card.contains(host.querySelector("[data-answer]"))).toBe(false);
      await act(async () => button.click());
      await act(async () => { await vi.dynamicImportSettled(); });
      expect(button.getAttribute("aria-expanded")).toBe("true");
      expect(button.querySelector("svg.rotate-180 path")).not.toBeNull();
      const drawer = document.getElementById(button.getAttribute("aria-controls")!)!;
      const task = drawer.querySelector("[data-supervision-task]")!;
      expect(drawer.className).toContain("border-t border-line");
      expect(task.className).not.toMatch(/rounded-card|bg-inset|shadow-hairline/);
      expect(task.querySelector("header")?.classList.contains("border-b")).toBe(false);
      expect(task.querySelector("h3 .rounded-full")).toBeNull();
      expect(task.querySelector("a")?.getAttribute("href")).toContain("todo_example");
      expect(task.querySelector('[data-supervision-section="report"]')?.classList.contains("border-t")).toBe(false);
      expect(task.querySelector('[data-supervision-section="evidence"]')?.classList.contains("border-t")).toBe(true);
      expect(card.textContent).toContain("Checks passed");
      expect(host.querySelector("[data-answer]")?.textContent).toContain(answer.text);
      act(() => button.click());
      expect(card.querySelector("[data-supervision-task]")).toBeNull();
      expect(host.querySelector("[data-answer]")?.textContent).toContain(answer.text);
    },
  );

  it("expands the original input, thoughts, tool input/result and reply through the real renderer", async () => {
    draw(initial);
    await openTrace();
    expectInputWords();
    expect(host.querySelector("[data-answer]")?.textContent).toBe(answer.text);
    expect(host.querySelector('[data-action-row="supervision_finish"]')).toBeNull();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-work-group] > button")!.click());
    expect(host.querySelector('[data-action-row="supervision_finish"]')).not.toBeNull();
    expect(host.querySelector('[data-action-row="Read"]')).not.toBeNull();
    // a thought that fits on its row says it there; rows come in their own chunk (#5155)
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(host.querySelector('[data-thinking="words"]')?.textContent).toContain(thought.text);
    act(() => host.querySelector<HTMLButtonElement>('[data-action-row="Read"] > button')!.click());
    expect(host.querySelector('[data-action-row="Read"] [data-inline-detail]')?.textContent).toContain(result.text);
    expect(host.querySelector('[data-action-row="Read"] [data-inline-detail]')?.textContent).toContain('"file_path": "/tmp/fictional-example.txt"');
    const finishButton = host.querySelector<HTMLButtonElement>('[data-action-row="supervision_finish"] > button')!;
    act(() => finishButton.click());
    const detail = host.querySelector('[data-action-row="supervision_finish"] [data-inline-detail]');
    expect(detail?.textContent).toContain('"visibility": "silent"');
    expect(detail?.textContent).toContain(receipt.text);
    expect(host.textContent).not.toContain("A later real request");
    act(() => toggle().click());
    expect(host.querySelector("[data-supervision-trace]")).toBeNull();
  });

  it("keeps the running line quiet while live prose changes, and shows that prose when opened", async () => {
    draw([u, thought], true, "Fictional streamed reply");
    expect(toggle().textContent).toBe("@督办巡检 · 正在后台处理…");
    expect(host.textContent).not.toContain("Fictional streamed reply");
    await openTrace();
    expect(host.querySelector('[data-answer="streaming"]')?.textContent).toBe("Fictional streamed reply");
    draw(initial);
    expect(toggle().textContent).toBe("@督办巡检 · Fictional result");
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
  });

  it("expands a server fold without losing the opened trace or raw tool history", async () => {
    const f: Item = { id: "fold:thought#0", seq: 2, role: "assistant", kind: "fold", fold: { items: 3, tools: 1, thoughts: 1, through_seq: 4 } };
    let items = [u, f, finish, receipt, answer];
    const expandFold = vi.fn(async () => {
      items = mergeItems(items, [thought, use, result]);
      draw(items, false, undefined, expandFold);
    });
    draw(items, false, undefined, expandFold);
    await openTrace();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-work-group] > button")!.click());
    expect(expandFold).toHaveBeenCalledWith(f);
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('[data-action-row="Read"]')).not.toBeNull();
    expectInputWords();
  });

  it("promotes a user-visible round while its tool trace remains manually expandable", () => {
    draw(initial);
    const changed = { ...receipt, text: '{"visibility":"user","summary":"A decision is needed","level":"user"}' };
    draw(initial.map((i) => i.id === receipt.id ? changed : i));
    expect(host.querySelector("[data-supervision]")).toBeNull();
    expect(host.querySelector("[data-answer]")?.textContent).toBe(answer.text);
    expect(host.querySelector('[data-action-row="supervision_finish"]')).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>("[data-work-group] > button")!.click());
    const tool = host.querySelector('[data-action-row="supervision_finish"]');
    expect(tool).not.toBeNull();
    expect(tool?.closest("[data-work-group]")).not.toBeNull();
  });

  it("shows successful notify_user content outside the still-collapsed, inspectable work", async () => {
    const notify = {
      ...finish,
      tool_name: "mcp__persona__notify_user",
      tool_input: { title: "Release ready", body: "**All checks passed.**\nOpen the report." },
    };
    draw([u, thought, use, result, notify, { ...receipt, text: "Notification sent." }, answer]);
    await act(async () => { await vi.dynamicImportSettled(); });
    const card = host.querySelector("[data-notify-user]");
    expect(card?.textContent).toContain("Release ready");
    expect(card?.querySelector("[data-notify-user-body] strong")?.textContent).toBe("All checks passed.");
    expect(card?.querySelector("[data-notify-user-body]")?.textContent).toContain("Open the report.");
    expect(card?.closest("[data-work-group]")).toBeNull();
    expect(host.querySelector("[data-work-group] > button")?.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("[data-work-detail]")).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>("[data-work-group] > button")!.click());
    expect(host.querySelector('[data-work-detail] [data-action-row="mcp__persona__notify_user"]')).not.toBeNull();
  });

  it("shows a final reply after failed delivery and keeps the work collapsed without a notification card", async () => {
    const notify = { ...finish, tool_name: "mcp__persona__notify_user", tool_input: { text: "Fictional notification" } };
    draw([u, thought, use, result, notify, { ...receipt, is_error: true, text: "Unavailable" }, answer]);
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(host.querySelector("[data-supervision]")).toBeNull();
    expect(host.querySelector("[data-answer]")?.textContent).toBe(answer.text);
    expect(host.querySelector("[data-notify-user]")).toBeNull();
    expect(host.querySelector("[data-work-group] > button")?.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector("[data-work-detail]")).toBeNull();
  });

  it.each([
    ["en", "@Supervision · Handled in the background"],
    ["zh-Hans", "@督办巡检 · 已在后台处理"],
    ["ja", "@進捗チェック · バックグラウンドで処理済み"],
  ] as const)("localizes the %s supervision fallback when there is no result", async (lang, expected) => {
    await initI18n(lang);
    draw([u]);
    expect(toggle().textContent).toBe(expected);
  });

  it("renders all child segments of a folded round without absorbing an unrelated sibling", async () => {
    const one = chatLines(initial)[0];
    if (one.kind !== "supervision") throw new Error("Expected supervision");
    const extra = chatLines([{ ...u, id: "input-part#0" }, finish, receipt, { ...answer, id: "reply-part#0" }])[0];
    if (extra.kind !== "supervision") throw new Error("Expected supervision");
    const line: ChatLine = { ...one, lines: [...one.lines, ...extra.lines] };
    act(() => root.render(<ChatLineView line={line} mid="fictional-machine" sid="fictional-chat" expandFold={async () => {}} />));
    await openTrace();
    expect(host.querySelectorAll("[data-supervision-input]")).toHaveLength(2);
    expect(host.querySelectorAll("[data-answer]")).toHaveLength(2);
  });

  it("opens a compact report with evidence and links to the task, Agent and other conversation", async () => {
    await initI18n("en");
    act(() => {
      seedMachines([{ id: "example-computer", name: "Example computer", online: true }]);
      applyLeadersEvent([{ id: "direction-example", name: "Release planning" }]);
    });
    draw([{ ...u, text: structured }, image, finish, receipt, answer]);
    expect(host.querySelector("[data-supervision-summary]")).toBeNull();
    await openTrace();

    const summary = host.querySelector("[data-supervision-summary]")!;
    expect(summary.querySelector("[data-supervision-task]")?.className).toContain("rounded-card bg-inset");
    expect(summary.querySelector("header")?.classList.contains("border-b")).toBe(true);
    expect(summary.textContent).toContain("Estimated check-in reached (6 min)");
    expect(summary.textContent).toContain("Example computer");
    const trace = host.querySelector("[data-supervision-input]")!;
    expect(trace.querySelector("[data-supervision-raw], details, pre, blockquote, img")).toBeNull();
    expect(trace.textContent).not.toMatch(/relay_id|todo_get|signal=|session_id|Agent System Context Initialization|First line|fictional-preview/);
    const links = [...summary.querySelectorAll<HTMLAnchorElement>("a[href]")];
    expect(links.map((a) => [a.textContent, new URL(a.href).pathname])).toEqual([
      ["Release notes", "/todos/todo_example"],
      ["Open session", "/s/example-computer/1234abcd"],
      ["From Release planning", "/persona/direction-example"],
      ["Release checks", "/checks"],
    ]);
    expect([...summary.querySelectorAll("[data-supervision-section]")].map((section) => section.getAttribute("data-supervision-section"))).toEqual(["report", "evidence"]);
    expect(summary.querySelector('[data-supervision-section="report"] strong')?.textContent).toBe("Checks passed");
    expect(summary.querySelector('[data-supervision-section="report"]')?.textContent).not.toContain("Agent report");
    expect(summary.querySelector('[data-supervision-section="evidence"] > p')?.textContent).toBe("Evidence");
    expect(summary.querySelector('[data-supervision-section="evidence"] ul li a')?.textContent).toBe("Release checks");
  });

  it("labels a report that follows an earlier section", async () => {
    await initI18n("en");
    const text = structured.replace("   它说：", "   它在问：Ready to review?\n   它说：");
    draw([{ ...u, text }, finish, receipt, answer]);
    await openTrace();
    expect(host.querySelector('[data-supervision-section="question"] > p')?.textContent).toBe("Waiting for an answer");
    expect(host.querySelector('[data-supervision-section="report"] > p')?.textContent).toBe("Agent report");
  });

  it("omits the source link when it points to the current conversation", async () => {
    act(() => applyLeadersEvent([{ id: "fictional-chat", name: "Current conversation" }]));
    draw([{ ...u, text: structured.replaceAll("direction-example", "fictional-chat") }, finish, receipt, answer]);
    await openTrace();
    const header = host.querySelector("[data-supervision-summary] header")!;
    expect(header.querySelector("a[href*='/persona/fictional-chat']")).toBeNull();
    expect(header.textContent).not.toContain("Current conversation");
  });

  it("keeps thumbnails available when the supervision input only has images", async () => {
    const picture: Item = { ...image, image: { mime: "image/png", data: "cGljdHVyZQ==" } };
    await act(async () => {
      root.render(<SupervisionInput items={[{ ...u, text: " " }, picture]} mid="fictional-machine" sid="fictional-chat" />);
    });
    // Thumb loads on demand through LazyPhotos, outside the first-screen bundle.
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(host.querySelector("[data-supervision-input] button img")).not.toBeNull();
    expect(host.querySelector("[data-supervision-input] pre")).toBeNull();
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    await act(async () => {
      host.querySelector<HTMLButtonElement>("[data-supervision-input] button")!.click();
    });
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(document.querySelector('[role="dialog"] img')?.getAttribute("src")).toBe("data:image/png;base64,cGljdHVyZQ==");
  });

  it("uses a canonical task link for an unsafe URL and omits an ambiguous Agent target and the internal source title", async () => {
    await initI18n("en");
    act(() => seedMachines([
      { id: "computer-a", name: "Example computer", online: true },
      { id: "computer-b", name: "Example computer", online: true },
    ]));
    const raw = structured.replace(location.origin + "/todos/todo_example", "javascript:alert(1)");
    draw([{ ...u, text: raw }, finish, receipt, answer]);
    await openTrace();
    const summary = host.querySelector("[data-supervision-summary]")!;
    expect(summary.querySelector("h3 a")?.getAttribute("href")).toBe(location.origin + "/todos?id=todo_example");
    expect(summary.textContent).toContain("Source conversation");
    expect(summary.textContent).not.toMatch(/Open session|1234abcd|Agent System Context Initialization/);
  });

  it("keeps a different injected message as original text within the opened trace", async () => {
    const other: Item = { ...u, id: "input#1", text: structured, injected: { kind: "system", state: "another_input", line: "Another input" } };
    draw([u, other, finish, receipt, answer]);
    await openTrace();
    expect(host.querySelector("[data-supervision-summary]")).toBeNull();
    expect(host.querySelector('[data-items="input#1"] pre')?.textContent).toBe(structured);
  });

  it.each([
    ["en", "Estimated check-in reached (6 min)", "Open session"],
    ["zh-Hans", "到达预计检查时间（6 分钟）", "查看会话"],
    ["ja", "進捗確認の目安に到達（6 分）", "会話を開く"],
  ] as const)("localizes the %s reason and session link", async (lang, reason, link) => {
    await initI18n(lang);
    act(() => seedMachines([{ id: "example-computer", name: "Example computer", online: true }]));
    draw([{ ...u, text: structured }, finish, receipt, answer]);
    await openTrace();
    expect(host.querySelector("[data-supervision-summary] header")?.textContent).toContain(reason);
    expect(host.querySelector('[data-supervision-summary] a[href^="/s/"]')?.textContent?.trim()).toBe(link);
  });

  it("keeps multiple tasks in order, with natural labels for common and future signals", async () => {
    await initI18n("en");
    const reasons = [
      ["review", "Ready for review"],
      ["idle+report", "Agent stopped before finishing"],
      ["report", "Agent sent an update"],
      ["ask", "Agent asked a question"],
      ["pr_merged", "Pull request merged"],
      ["parked_due", "Time to check a task on hold"],
      ["stalled", "No recent progress"],
      ["failed", "Agent couldn’t start"],
      ["future_signal", "Task update"],
    ];
    const head = structured.split("1. 任务")[0].replace("有 1 个", "有 " + reasons.length + " 个");
    const text = head + reasons.map(([signal], i) => `${i + 1}. 任务「Task ${i + 1}」（todo_${i}，signal=${signal}）：`).join("\n\n");
    draw([{ ...u, text }, finish, receipt, answer]);
    await openTrace();
    expect([...host.querySelectorAll("[data-supervision-task] header")].map((h) => h.textContent)).toEqual(
      reasons.map(([, reason], i) => "Task " + (i + 1) + "·" + reason),
    );
  });
});
