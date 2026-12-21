// @vitest-environment jsdom
// Opened steps and user bubbles the web drew short of the apps (#2990): a Codex patch's diff (G001), "Show full text" for a text
// the hub cut (G002), plans and questions instead of raw JSON (G017), and the photos sent with a message (G026).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item } from "../../lib/types";
import type { ToolStep } from "../../lib/work-groups";

const full = vi.hoisted(() => ({ calls: [] as string[], fail: false }));
vi.mock("../../lib/api", async (original) => ({
  ...(await original<typeof import("../../lib/api")>()),
  fullItem: (_mid: string, _sid: string, id: string) => {
    full.calls.push(id);
    return full.fail ? Promise.reject(new Error("offline")) : Promise.resolve({ id, text: "全部的输出\n第二行" });
  },
}));
const panels = vi.hoisted(() => ({ opened: [] as unknown[] }));
vi.mock("../../lib/panel", async (original) => ({
  ...(await original<typeof import("../../lib/panel")>()),
  openPanel: (p: unknown) => panels.opened.push(p),
}));
import { setToken } from "../../lib/api";
import { loadPages } from "../../lib/lazy-page";
import { resetSignedURLCache } from "../../lib/url-sign";
import { mockUrlSignFetch } from "../../test/url-sign-fixture";
import { t } from "../../i18n";
import { ActionRow } from "./ActionRow";
import { forgetExpanded } from "./expanded";
import { ChatActionsContext } from "./chat-actions";
import { NoticeRow } from "./Steps";
import { Answer, UserBubble } from "./SegmentView";
import { ThinkingRow } from "./ThinkingRow";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 4; i++) await act(async () => { await Promise.resolve(); });
};
const button = (pred: (b: HTMLButtonElement) => boolean) => [...document.querySelectorAll<HTMLButtonElement>("button")].find(pred)!;

const use = (name: string, input: Record<string, unknown>): Item => ({ id: "t1#0", seq: 1, role: "assistant", kind: "tool_use", tool_name: name, tool_use_id: "c1", tool_input: input });
const result = (text: string, extra: Partial<Item> = {}): Item => ({ id: "t1-r#0", seq: 2, role: "user", kind: "tool_result", tool_use_id: "c1", text, ...extra });
const step = (u: Item, r?: Item): ToolStep => ({ kind: "tool", id: u.id, use: u, result: r, images: [] });
const render = (s: ToolStep) => act(() => root.render(<ActionRow step={s} mid="m" sid="s" />));
const openRow = () => act(() => host.querySelector<HTMLButtonElement>("[data-action-row] > button")!.click());

beforeEach(() => {
  forgetExpanded(); // every row here has the same id
  full.calls = [];
  full.fail = false;
  panels.opened = [];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
});

describe("a Codex file change (G001)", () => {
  it("counts its patch's lines, folds its diff open in place and opens it in the changes panel", () => {
    render(step(use("Edit", { file_path: "/w/src/a.ts", change: "update", diff: "@@ -1,2 +1,3 @@\n keep\n-old\n+new\n+more" }), result("update /w/src/a.ts")));
    expect(host.textContent).toContain("+2");
    expect(host.textContent).toContain("-1");
    expect(document.querySelector("[data-diff-line]")).toBeNull();
    openRow();
    expect([...document.querySelectorAll("[data-diff-line]")].map((l) => l.getAttribute("data-diff-line"))).toEqual(["same", "del", "add", "add"]);
    expect(panels.opened).toEqual([]);
    act(() => host.querySelector<HTMLButtonElement>("[data-open-changes]")!.click());
    expect(panels.opened).toEqual([
      expect.objectContaining({ kind: "changes", mid: "m", sid: "s", at: { path: "/w/src/a.ts", call: "c1" } }),
    ]);
  });

  it("opens the file when the patch is empty (an empty new file, a pure move)", () => {
    render(step(use("Edit", { file_path: "/w/src/empty.ts", change: "add", diff: "" }), result("add /w/src/empty.ts")));
    expect(host.textContent).not.toContain("+0");
    openRow();
    expect(document.querySelector("[data-diff-line]")).toBeNull();
    expect(panels.opened).toEqual([expect.objectContaining({ kind: "file", mid: "m", path: "/w/src/empty.ts" })]);
  });
});

describe("a cut output (G002)", () => {
  const cut = result("开头的输出\n…（已截断，点开看全文，共 90000 字节）", { full_size: 90_000 });

  it("offers 看全文 without the hub's note, and shows the whole once loaded", async () => {
    render(step(use("Bash", { command: "cat big.log" }), cut));
    openRow();
    expect(host.textContent).toContain("开头的输出");
    expect(host.textContent).not.toContain("已截断，点开看全文");
    const more = host.querySelector<HTMLButtonElement>("[data-full-text]")!;
    expect(more.textContent).toMatch(/^内容已截断，查看全文（\d/);
    act(() => more.click());
    await flush();
    expect(full.calls).toEqual(["t1-r#0"]);
    expect(host.textContent).toContain("全部的输出\n第二行");
    expect(host.querySelector("[data-full-text]")).toBeNull();
  });

  it("says when loading failed, and tries again", async () => {
    full.fail = true;
    render(step(use("Bash", { command: "cat big.log" }), cut));
    openRow();
    act(() => host.querySelector<HTMLButtonElement>("[data-full-text]")!.click());
    await flush();
    const more = host.querySelector<HTMLButtonElement>("[data-full-text]")!;
    expect(more.getAttribute("data-full-text")).toBe("failed");
    expect(more.textContent).toBe("加载失败，点击重试");
    full.fail = false;
    act(() => more.click());
    await flush();
    expect(full.calls).toHaveLength(2);
    expect(host.textContent).toContain("全部的输出");
  });
});

describe("a cut reply (G002)", () => {
  it("offers 看全文 under a long answer and swaps the whole text in", async () => {
    const item: Item = { id: "a1#0", seq: 3, role: "assistant", kind: "text", text: "开头\n…（已截断，共 90000 字节）", full_size: 90_000 };
    act(() => root.render(<Answer item={item} mid="m" sid="s" />));
    expect(host.textContent).toContain("开头");
    expect(host.textContent).not.toContain("共 90000 字节）");
    act(() => host.querySelector<HTMLButtonElement>("[data-full-text]")!.click());
    await flush();
    expect(full.calls).toEqual(["a1#0"]);
    expect(host.textContent).toContain("全部的输出");
    expect(host.querySelector("[data-full-text]")).toBeNull();
  });
});

describe("plans and questions (G017)", () => {
  // StepDetail is a chunk of its own (StepDetail.lazy.test.tsx): in before these draw it synchronously.
  beforeAll(async () => {
    await loadPages();
  });
  it("draws a plan as Markdown, not JSON", () => {
    render(step(use("ExitPlanMode", { plan: "## 计划\n\n- 第一步" }), result("User has approved your plan.")));
    openRow();
    const detail = host.querySelector("[data-step-detail=plan]")!;
    expect(detail.querySelector("h2")?.textContent).toBe("计划");
    expect(host.textContent).not.toContain('"plan"');
  });

  it("lists AskUserQuestion's questions and options, the answer under them", () => {
    const input = { questions: [{ question: "用哪个？", header: "方案", options: [{ label: "A", description: "快" }, { label: "B" }] }] };
    render(step(use("AskUserQuestion", input), result('User has answered your questions: "用哪个？"="A".')));
    openRow();
    const detail = host.querySelector("[data-step-detail=questions]")!;
    expect(detail.textContent).toContain("方案");
    expect(detail.textContent).toContain("用哪个？");
    expect(detail.textContent).toContain("A：快");
    expect(host.textContent).toContain('"用哪个？"="A"');
    expect(host.textContent).not.toContain('"questions"');
  });

  it("ticks what was picked in the assistant's ask_user, without its result text", () => {
    const input = { questions: [{ question: "要哪些？", multiSelect: true, options: [{ label: "x" }, { label: "y" }] }, { question: "叫什么？", options: [{ label: "甲" }] }] };
    render(step(use("mcp__persona__ask_user", input), result("The user answered:\n- 要哪些？ → x\n- 叫什么？ → 乙\n")));
    openRow();
    const detail = host.querySelector("[data-step-detail=ask-user]")!;
    const picked = [...detail.querySelectorAll("[data-picked]")].map((e) => e.textContent);
    expect(picked).toEqual(["已选：x", "已选：乙"]);
    expect(detail.textContent).toContain("可多选");
    expect(host.textContent).not.toContain("The user answered");
  });

  it("still ticks the answer when the question or option has edge whitespace", () => {
    const input = { questions: [{ question: "继续吗？ ", options: [{ label: " 是" }, { label: "否" }] }] };
    render(step(use("mcp__persona__ask_user", input), result("The user answered:\n- 继续吗？  →  是\n")));
    openRow();
    const picked = [...host.querySelectorAll("[data-step-detail=ask-user] [data-picked]")].map((e) => e.textContent);
    expect(picked).toEqual(["已选：是"]);
    expect(host.textContent).not.toContain("未回答");
  });

  it("says so when nobody answered", () => {
    const input = { questions: [{ question: "继续吗？", options: [{ label: "是" }] }] };
    render(step(use("mcp__persona__ask_user", input), result("The user did not answer (dismissed or timed out).")));
    openRow();
    expect(host.querySelector("[data-step-detail=ask-user]")!.textContent).toContain("未回答");
    expect(host.querySelector("[data-picked]")).toBeNull();
  });

  it("renders Antigravity mcp_persona_ask_user and scoped hex names with timestamp-wrapped answers", () => {
    const input = { questions: [{ question: "Which branch?", options: [{ label: "main" }, { label: "dev" }] }] };
    const wrapped =
      "Created At: 2026-11-23T16:10:40+08:00\nCompleted At: 2026-11-23T16:10:44+08:00\nOutput:\nThe user answered:\n- Which branch? → main\n";

    render(step(use("mcp_persona_ask_user", input), result("The user answered:\n- Which branch? → dev\n")));
    openRow();
    let detail = host.querySelector("[data-step-detail=ask-user]");
    expect(detail).not.toBeNull();
    expect([...detail!.querySelectorAll("[data-picked]")].map((e) => e.textContent)).toEqual(["已选：dev"]);
    expect(host.textContent).not.toContain("The user answered");

    forgetExpanded();
    render(step(use("mcp_persona_0c671287_ask_user", input), result(wrapped)));
    openRow();
    detail = host.querySelector("[data-step-detail=ask-user]");
    expect(detail).not.toBeNull();
    expect([...detail!.querySelectorAll("[data-picked]")].map((e) => e.textContent)).toEqual(["已选：main"]);
    expect(detail!.textContent).not.toContain("未回答");
    expect(host.textContent).not.toContain("Created At:");
    expect(host.textContent).not.toContain("The user answered");
  });

  it("keeps error output visible for Antigravity ask_user failures and ignores unrelated mcp_persona_other_ask_user", () => {
    const input = { questions: [{ question: "Continue?", options: [{ label: "Yes" }] }] };

    render(step(use("mcp_persona_ask_user", input), result("ask_user timed out", { is_error: true })));
    openRow();
    expect(host.querySelector("[data-step-detail=ask-user]")).not.toBeNull();
    expect(host.textContent).toContain("ask_user timed out");

    forgetExpanded();
    render(step(use("mcp_persona_other_ask_user", input), result("The user answered:\n- Continue? → Yes\n")));
    openRow();
    expect(host.querySelector("[data-step-detail=ask-user]")).toBeNull();
    expect(host.textContent).toContain("The user answered");
  });
});

describe("photos sent with a message (G026)", () => {
  beforeEach(() => {
    resetSignedURLCache();
    setToken("tok-test");
    vi.stubGlobal("fetch", mockUrlSignFetch());
  });
  afterEach(() => {
    resetSignedURLCache();
    vi.unstubAllGlobals();
  });

  it("draws them over the bubble and opens them in the viewer", async () => {
    act(() => root.render(<UserBubble msg={{ id: "u1", text: "看图", images: [], contexts: [], photos: ["/tmp/persona/a.jpg", "/tmp/persona/b.png"] }} mid="m" sid="s" />));
    await flush();
    const thumbs = host.querySelectorAll<HTMLImageElement>("[data-attached-photos] img");
    expect(thumbs).toHaveLength(2);
    expect(thumbs[0].getAttribute("src")).toContain("/machines/m/file/thumb?path=%2Ftmp%2Fpersona%2Fa.jpg");
    expect(thumbs[0].getAttribute("src")).toContain("sig=v1.test");
    expect(thumbs[0].getAttribute("src")).not.toContain("token=");
    act(() => button((b) => b.getAttribute("aria-label")?.startsWith("图片 2") ?? false).click());
    // the viewer is a chunk of its own (LazyImageViewer.tsx), drawn once it is in
    const viewer = await vi.waitFor(() => {
      const v = document.querySelector<HTMLElement>('[aria-label="图片 2 / 2"]');
      expect(v).not.toBeNull();
      return v;
    });
    await flush();
    expect(viewer!.querySelector("img")?.getAttribute("src")).toContain("/machines/m/file/download?path=%2Ftmp%2Fpersona%2Fb.png");
    expect(viewer!.querySelector("img")?.getAttribute("src")).toContain("sig=v1.test");
  });

  it("falls back from the thumbnail to the file, then to a glyph", async () => {
    act(() => root.render(<UserBubble msg={{ id: "u1", text: "", images: [], contexts: [], photos: ["/tmp/persona/a.jpg"] }} mid="m" sid="s" />));
    await flush();
    const img = () => host.querySelector<HTMLImageElement>("[data-attached-photos] img");
    expect(img()!.getAttribute("src")).toContain("/file/thumb?");
    expect(img()!.getAttribute("src")).toContain("sig=v1.test");
    act(() => { img()!.dispatchEvent(new Event("error")); });
    await flush();
    expect(img()!.getAttribute("src")).toContain("/file/download?");
    expect(img()!.getAttribute("src")).toContain("sig=v1.test");
    act(() => { img()!.dispatchEvent(new Event("error")); });
    expect(img()).toBeNull();
    expect(host.querySelector("[data-attached-photos] button svg")).not.toBeNull();
  });
});

describe("cut full_size recovery in user bubbles, thinking, notices, and copy", () => {
  it("offers Show full text on cut user bubbles, expands on click, and copies complete text", async () => {
    const rawText = "长提问开头\n…（已截断，共 90000 字节）";
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    try {
      const msg = {
        id: "u-cut#0",
        text: rawText,
        images: [],
        contexts: [],
        rawInput: [{ id: "u-cut#0", seq: 1, role: "user" as const, kind: "text" as const, text: rawText, full_size: 90_000 }],
      };
      act(() => root.render(
        <ChatActionsContext.Provider value={{ draftKey: "m/s", canCompose: false, speaker: "Persona", title: "Chat", images: () => [] }}>
          <UserBubble msg={msg} mid="m" sid="s" />
        </ChatActionsContext.Provider>,
      ));
      expect(host.textContent).toContain("长提问开头");
      expect(host.textContent).not.toContain("共 90000 字节");
      const more = host.querySelector<HTMLButtonElement>("[data-full-text]")!;
      expect(more).not.toBeNull();

      await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-messageactions.copy_message")}"]`)!.click());
      await flush();
      expect(full.calls).toEqual(["u-cut#0"]);
      expect(writeText).toHaveBeenCalledWith("全部的输出\n第二行");
      expect(host.textContent).toContain("全部的输出\n第二行");
      expect(host.querySelector("[data-full-text]")).toBeNull();
    } finally {
      Reflect.deleteProperty(navigator, "clipboard");
    }
  });

  it("loads complete text for Quote, Use as context, and Select text on cut user bubbles", async () => {
    const { onDraftEvent, setQuotes } = await import("../../lib/drafts");
    const { getContexts, removeContext } = await import("../../lib/links");
    const drafts: unknown[] = [];
    const stopDraft = onDraftEvent("m/s", (ev) => drafts.push(ev));
    setQuotes("m/s", []);
    for (const c of getContexts("m/s")) removeContext("m/s", c.id);
    const rawText = "长提问开头\n…（已截断，共 90000 字节）";
    const msg = {
      id: "u-ctx#0",
      text: rawText,
      images: [],
      contexts: [],
      rawInput: [{ id: "u-ctx#0", seq: 1, role: "user" as const, kind: "text" as const, text: rawText, full_size: 90_000 }],
    };
    const menuItem = (label: string) => [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')].find((b) => b.textContent?.trim() === label)!;
    try {
      act(() => root.render(
        <ChatActionsContext.Provider value={{ draftKey: "m/s", canCompose: true, speaker: "Persona", title: "Chat", images: () => [] }}>
          <UserBubble msg={msg} mid="m" sid="s" />
        </ChatActionsContext.Provider>,
      ));
      await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-messageactions.quote")}"]`)!.click());
      await flush();
      expect(drafts).toEqual([expect.objectContaining({ type: "quote", text: "全部的输出\n第二行" })]);

      await act(async () => host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-messageactions.more")}"]`)!.click());
      await act(async () => { await vi.dynamicImportSettled(); });
      await act(async () => menuItem(t("chat-messageactions.use_as_context")).click());
      await flush();
      expect(getContexts("m/s").at(-1)?.text).toBe("全部的输出\n第二行");

      const { SelectMessageText } = await import("../shell/chat/ReplyBar");
      await act(async () => root.render(
        <SelectMessageText open onClose={() => {}} text="前缀" load={async () => {
          const it = await (await import("../../lib/api")).fullItem("m", "s", "sel#0");
          return it.text ?? "";
        }} />,
      ));
      await flush();
      const selection = document.querySelector<HTMLElement>('[role="dialog"] .select-text');
      expect(selection?.textContent).toBe("全部的输出\n第二行");
      expect(full.calls).toEqual(["u-ctx#0", "sel#0"]);
    } finally {
      stopDraft();
      setQuotes("m/s", []);
      for (const c of getContexts("m/s")) removeContext("m/s", c.id);
    }
  });

  it("offers Show full text in expanded ThinkingRow and NoticeRow", async () => {
    const thought: Item = { id: "th-cut#0", seq: 2, role: "assistant", kind: "thinking", text: "思考开头\n…（已截断，共 90000 字节）", full_size: 90_000 };
    act(() => root.render(<ThinkingRow item={thought} scope="test:" mid="m" sid="s" />));
    expect(host.textContent).toContain("思考开头");
    expect(host.textContent).not.toContain("共 90000 字节");
    act(() => host.querySelector<HTMLDivElement>('[data-thinking="words"] [role="button"]')!.click());
    await flush();
    act(() => host.querySelector<HTMLButtonElement>("[data-full-text]")!.click());
    await flush();
    expect(full.calls).toContain("th-cut#0");
    expect(host.textContent).toContain("全部的输出");

    full.calls = [];
    const notice: Item = { id: "nt-cut#0", seq: 3, role: "system", kind: "notice", text: "普通通知前缀\n…（已截断，共 90000 字节）", full_size: 90_000 };
    act(() => root.render(<NoticeRow item={notice} mid="m" sid="s" />));
    expect(host.textContent).toContain("普通通知前缀");
    expect(host.textContent).not.toContain("共 90000 字节");
    act(() => host.querySelector<HTMLButtonElement>("[data-full-text]")!.click());
    await flush();
    expect(full.calls).toEqual(["nt-cut#0"]);
    expect(host.textContent).toContain("全部的输出");
  });
});
