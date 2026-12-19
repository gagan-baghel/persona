// @vitest-environment jsdom
// Short unreferenced `notice` lines (#4305) draw as one small centered line; multi-line, >60-char, or
// task-referenced notices draw as a left-aligned collapsible card; unknown kinds draw as nothing.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { FeedItem } from "../../lib/feed";
import { closePanel, getPanel } from "../../lib/panel";
import { refresh } from "../../lib/store";
import { FeedLineView } from "./Tasks";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const now = "2026-11-06T08:00:00Z";
const TODO = { id: "todo-notice-1", title: "修复登录页崩溃", created_at: now, updated_at: now };

let host: HTMLDivElement;
let root: Root;
let todosFixture: (typeof TODO)[] = [];

const click = (el: Element | null) => act(() => (el as HTMLElement).click());

beforeEach(async () => {
  todosFixture = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) =>
      Promise.resolve(
        new Response(JSON.stringify(String(url).includes("/todos") ? { todos: todosFixture } : {}), {
          headers: { "Content-Type": "application/json" },
        }),
      ),
    ),
  );
  await refresh();
  closePanel();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  closePanel();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const item = (kind: string, body?: Record<string, unknown>, ref?: string): FeedItem =>
  ({ id: "f1", conversation: "c1", at: now, kind, ref, body }) as FeedItem;

describe("FeedLineView notice", () => {
  it("draws the hub's text as one centered line", () => {
    act(() => root.render(<FeedLineView item={item("notice", { text: "电脑和模型接好了，定时任务恢复运行，这次是「早报」" })} />));
    const line = host.querySelector('[data-testid="feed-notice"]');
    expect(line?.textContent).toBe("电脑和模型接好了，定时任务恢复运行，这次是「早报」");
    expect(line?.className).toContain("text-center");
    expect(line?.className).not.toContain("rounded-card");
  });

  it("keeps a 60-char single-line unreferenced notice centered", () => {
    const exact60 = "a".repeat(60);
    act(() => root.render(<FeedLineView item={item("notice", { text: exact60 })} />));
    const line = host.querySelector('[data-testid="feed-notice"]');
    expect(line?.className).toContain("text-center");
    expect(host.querySelector("[aria-expanded]")).toBeNull();
  });

  it("draws nothing without words", () => {
    act(() => root.render(<FeedLineView item={item("notice", { text: " " })} />));
    expect(host.innerHTML).toBe("");
  });

  it("still skips a kind it does not know", () => {
    act(() => root.render(<FeedLineView item={item("something_newer", { text: "not for this client" })} />));
    expect(host.innerHTML).toBe("");
  });

  it("renders a single-line notice >60 chars left-aligned in a collapsible card", () => {
    const longText = "a".repeat(61);
    act(() => root.render(<FeedLineView item={item("notice", { text: longText })} />));

    const card = host.querySelector('[data-testid="feed-notice"]');
    expect(card).not.toBeNull();
    expect(card?.className).toContain("text-left");
    expect(card?.className).toContain("rounded-card");
    expect(card?.className).toContain("bg-inset");
    expect(card?.className).toContain("shadow-hairline");
    expect(card?.className).not.toContain("text-center");
    expect(card?.getAttribute("aria-expanded")).toBe("false");

    const body = card?.querySelector(".whitespace-pre-wrap");
    expect(body?.textContent).toBe(longText);
    expect(body?.className).toContain("line-clamp-4");

    click(card);
    expect(card?.getAttribute("aria-expanded")).toBe("true");
    expect(body?.className).not.toContain("line-clamp-4");

    click(card);
    expect(card?.getAttribute("aria-expanded")).toBe("false");
    expect(body?.className).toContain("line-clamp-4");
  });

  it("separates first-line title and body for multi-line notices without a task ref", () => {
    const text = "系统通知标题\n第一行详情\n第二行详情";
    act(() => root.render(<FeedLineView item={item("notice", { text })} />));

    const card = host.querySelector('[data-testid="feed-notice"]');
    expect(card?.className).toContain("text-left");
    expect(card?.className).toContain("rounded-card");
    expect(card?.className).toContain("bg-inset");

    const toggle = card?.querySelector("button[aria-expanded]") ?? null;
    expect(toggle?.getAttribute("aria-expanded")).toBe("false");
    expect(toggle?.textContent).toBe("系统通知标题");

    const body = card?.querySelector("p.whitespace-pre-wrap") ?? null;
    expect(body?.textContent).toBe("第一行详情\n第二行详情");
    expect(body?.className).toContain("line-clamp-4");

    // Clicking the body expands when there is no active text selection.
    click(body);
    expect(toggle?.getAttribute("aria-expanded")).toBe("true");
    expect(body?.className).not.toContain("line-clamp-4");

    // Drag-selecting text inside the body does not toggle collapse state.
    vi.spyOn(window, "getSelection").mockReturnValue({ toString: () => "第一行" } as Selection);
    click(body);
    expect(toggle?.getAttribute("aria-expanded")).toBe("true");

    vi.restoreAllMocks();
    click(toggle);
    expect(toggle?.getAttribute("aria-expanded")).toBe("false");
    expect(body?.className).toContain("line-clamp-4");
  });

  it("renders task conclusion notices left-aligned, preserves newlines, toggles collapse, and opens the task", async () => {
    todosFixture = [TODO];
    await refresh();

    const text = "结论：修复登录页崩溃\n已完成根因定位与修复\n补充单元测试\n验证构建通过\n检查边界情况\n清理临时日志";
    act(() => root.render(<FeedLineView item={item("notice", { text }, TODO.id)} />));

    const card = host.querySelector('[data-testid="feed-notice"]');
    expect(card).not.toBeNull();
    expect(card?.className).toContain("text-left");
    expect(card?.className).toContain("rounded-card");
    expect(card?.className).toContain("bg-inset");
    expect(card?.className).toContain("shadow-hairline");
    expect(host.querySelector("button button")).toBeNull();

    const taskBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === "结论：修复登录页崩溃") ?? null;
    expect(taskBtn).not.toBeNull();
    const toggle = host.querySelector("button[aria-expanded]");
    expect(toggle?.getAttribute("aria-expanded")).toBe("false");

    const body = card?.querySelector("p.whitespace-pre-wrap") ?? null;
    expect(body?.textContent).toBe("已完成根因定位与修复\n补充单元测试\n验证构建通过\n检查边界情况\n清理临时日志");
    expect(body?.className).toContain("line-clamp-4");

    // Clicking the task header opens the task panel without toggling expansion.
    click(taskBtn);
    expect(getPanel()).toMatchObject({ kind: "task", todo: TODO.id });
    expect(toggle?.getAttribute("aria-expanded")).toBe("false");

    // Clicking the expand toggle expands the body without changing the panel.
    closePanel();
    click(toggle);
    expect(toggle?.getAttribute("aria-expanded")).toBe("true");
    expect(body?.className).not.toContain("line-clamp-4");
    expect(getPanel()).toBeNull();

    // Clicking the toggle again collapses it.
    click(toggle);
    expect(toggle?.getAttribute("aria-expanded")).toBe("false");
    expect(body?.className).toContain("line-clamp-4");
  });

  it("renders short single-line task-referenced notices left-aligned with task link when todo is known", async () => {
    todosFixture = [TODO];
    await refresh();

    act(() => root.render(<FeedLineView item={item("notice", { text: "已恢复运行" }, TODO.id)} />));
    const card = host.querySelector('[data-testid="feed-notice"]');
    expect(card?.className).toContain("text-left");
    expect(card?.className).toContain("rounded-card");

    const taskBtn = [...host.querySelectorAll("button")].find((b) => b.textContent === TODO.title) ?? null;
    expect(taskBtn).not.toBeNull();
    click(taskBtn);
    expect(getPanel()).toMatchObject({ kind: "task", todo: TODO.id });
    expect(card?.querySelector("p.whitespace-pre-wrap")?.textContent).toBe("已恢复运行");
  });

  it("renders short single-line referenced notices left-aligned without a fallback task header when ref is not a known todo", () => {
    act(() => root.render(<FeedLineView item={item("notice", { text: "已移除收件箱关联" }, "plan-123")} />));
    const card = host.querySelector('[data-testid="feed-notice"]');
    expect(card?.tagName).toBe("BUTTON");
    expect(card?.className).toContain("text-left");
    expect(card?.className).toContain("rounded-card");
    expect(card?.textContent).toBe("已移除收件箱关联");
  });
});
