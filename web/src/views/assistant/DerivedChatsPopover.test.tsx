// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { loadOlderClosed } from "../../features/tasks/closed-history";
import { applyCompleteSessions, getState, refreshTodos, reset, updateTodoCache } from "../../lib/store";
import type { Todo } from "../../lib/todos";
import type { Session } from "../../lib/types";
import { DerivedChatsPopover } from "./DerivedChatsPopover";
import { POPOVER_POINTER_LEAVE_MS } from "./usePopoverPointerLeave";

const api = vi.hoisted(() => vi.fn<(path: string, init?: RequestInit) => Promise<unknown>>());
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api,
}));

vi.mock("../../lib/use-child-sessions", () => ({
  useChildSessions: () => ({ rows: [] }),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const date = "2026-12-06T06:41:26Z";
const closedCursor = { assistant: { has_more: true, next_cursor: "closed-1" } };
const olderPage = "/todos?limit=50&cursor=closed-1&fields=list";
const failure = "History temporarily unavailable";

function conversation(id: string, title = id): Session {
  return {
    machine_id: "m1",
    manager: "assistant",
    session_id: id,
    title,
    assistant: true,
    cwd: "",
    status: "idle",
    state: "idle",
    updated_at: date,
  };
}

function historicalTodo(origin: Session): Todo {
  return {
    id: "older-todo",
    title: "Archived to-do",
    done_at: date,
    updated_at: date,
    created_at: "2026-12-05T23:57:14Z",
    origin: origin.session_id,
    agents: [{ machine_id: "m1", session_id: "older-worker", title: "Archived worker", linked_at: date }],
  };
}

describe("DerivedChatsPopover", () => {
  let host: HTMLDivElement;
  let anchor: HTMLButtonElement;
  let root: Root;

  beforeEach(() => {
    reset();
    api.mockReset();
    host = document.createElement("div");
    anchor = document.createElement("button");
    anchor.getBoundingClientRect = () => ({ left: 0, top: 100, right: 240, bottom: 132, width: 240, height: 32, x: 0, y: 100, toJSON() {} });
    document.body.append(host, anchor);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    anchor.remove();
    reset();
  });

  const dialog = () => document.body.querySelector<HTMLElement>("[data-derived-chats]");
  const historyButton = () => dialog()?.querySelector<HTMLButtonElement>("[data-derived-load-older]");

  const render = async (
    conv: Session,
    open = true,
    extra: Partial<React.ComponentProps<typeof DerivedChatsPopover>> = {},
  ) => {
    const onClose = extra.onClose ?? vi.fn();
    await act(async () => {
      root.render(
        <DerivedChatsPopover
          open={open}
          onClose={onClose}
          anchor={anchor}
          target={{ kind: "conversation", conversation: conv }}
          conversations={[conv]}
          activeKey={`j:${conv.session_id}`}
          {...extra}
        />,
      );
    });
    return onClose;
  };

  it("renders localized labels without raw translation keys and clips overflowing tabs inside the popover", async () => {
    const conv = conversation("conv1", "Example conversation");
    applyCompleteSessions([{
      ...conversation("w1", "Example worker"),
      assistant: false,
      parent_session_id: conv.session_id,
      state: "working",
    }]);
    updateTodoCache(() => ({
      todos: [{ id: "td1", title: "Example to-do", created_at: date, updated_at: date, conversation_id: conv.session_id }],
    }));

    await render(conv);

    expect(dialog()).not.toBeNull();
    expect(dialog()?.className).toContain("overflow-hidden");
    expect(dialog()?.textContent).not.toContain("assistant-history.");
    expect(dialog()?.textContent).toContain("进行中");
    expect(dialog()?.textContent).toContain("关联待办");
    expect(dialog()?.textContent).toContain("全部");
    expect(dialog()?.textContent).toContain("派生 Agent");
    expect(dialog()?.textContent).toContain("查看关联待办");

    const tabs = dialog()?.querySelector<HTMLElement>("[data-derived-filter-tabs]");
    expect(tabs?.className).toContain("overflow-x-auto");
    expect(tabs?.className).toContain("min-w-0");
  });

  it("defaults to active tab even for historical-only derived work, reveals history on Show all, and auto-loads older closed todos when empty", async () => {
    const histConv = conversation("conv_hist");
    updateTodoCache(() => ({ todos: [historicalTodo(histConv)], closedCursors: closedCursor }));
    api.mockResolvedValueOnce({ todos: [], has_more: false });

    await render(histConv);

    expect(dialog()?.querySelector('[data-derived-tab="active"]')?.getAttribute("aria-checked")).toBe("true");
    expect(dialog()?.textContent).toContain("暂无运行中的派生工作");
    expect(api).not.toHaveBeenCalled();

    const showAll = dialog()?.querySelector<HTMLButtonElement>("[data-derived-show-all]");
    expect(showAll).not.toBeNull();
    await act(async () => {
      showAll?.click();
    });
    expect(dialog()?.querySelector('[data-derived-tab="all"]')?.getAttribute("aria-checked")).toBe("true");
    expect(dialog()?.textContent).toContain("Archived worker");
    expect(dialog()?.textContent).toContain("Archived to-do");

    await render(conversation("conv_empty"));

    expect(dialog()?.textContent).toContain(t("assistant-history.derived_empty"));
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage]);
  });

  it.each(["switching conversations", "reopening the popover"])("auto-pages again after a previous failure when %s", async (transition) => {
    const first = conversation("first");
    const next = transition === "switching conversations" ? conversation("next") : first;
    updateTodoCache(() => ({ closedCursors: closedCursor }));
    api.mockRejectedValueOnce(new Error(failure));
    api.mockResolvedValueOnce({
      todos: [{ ...historicalTodo(conversation("unrelated")), id: "unrelated-todo" }],
      next_cursor: "closed-2",
      has_more: true,
    });
    api.mockResolvedValueOnce({ todos: [historicalTodo(next)], has_more: false });

    await render(first);
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage]);

    if (transition === "reopening the popover") await render(first, false);
    await render(next);

    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage, olderPage, "/todos?limit=50&cursor=closed-2&fields=list"]);
    expect(dialog()?.querySelector('[data-derived-tab="active"]')?.getAttribute("aria-checked")).toBe("true");
    expect(dialog()?.querySelector('[role="alert"]')).toBeNull();
    await act(async () => dialog()?.querySelector<HTMLButtonElement>("[data-derived-show-all]")?.click());
    expect(dialog()?.textContent).toContain("Archived to-do");
  });

  it("shows the actual failure instead of a false empty state and waits for each explicit retry", async () => {
    updateTodoCache(() => ({ closedCursors: closedCursor }));
    let rejectRetry!: (error: Error) => void;
    const pendingRetry = new Promise<never>((_, reject) => { rejectRetry = reject; });
    api.mockRejectedValueOnce(new Error(failure));
    api.mockReturnValueOnce(pendingRetry);
    api.mockResolvedValueOnce({ todos: [], has_more: false });

    await render(conversation("empty"));

    expect(dialog()?.querySelector('[role="alert"]')?.textContent).toBe(failure);
    expect(dialog()?.textContent).not.toContain(t("assistant-history.derived_empty"));
    expect(historyButton()?.textContent).toBe(t("todos.closed_retry"));
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage]);

    await act(async () => historyButton()?.click());
    expect(historyButton()?.disabled).toBe(true);
    expect(historyButton()?.textContent).toBe(t("assistant-history.derived_loading_history"));
    expect(dialog()?.querySelector('[role="alert"]')).toBeNull();

    await act(async () => rejectRetry(new Error(failure)));
    expect(dialog()?.querySelector('[role="alert"]')?.textContent).toBe(failure);
    expect(historyButton()?.disabled).toBe(false);
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage, olderPage]);

    await act(async () => historyButton()?.click());
    expect(dialog()?.querySelector('[role="alert"]')).toBeNull();
    expect(dialog()?.textContent).toContain(t("assistant-history.derived_empty"));
    expect(historyButton()).toBeNull();
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage, olderPage, olderPage]);
  });

  it("keeps loaded work visible with a retry when loading more history fails", async () => {
    const conv = conversation("partial");
    updateTodoCache(() => ({
      todos: [{ id: "active-todo", title: "Current to-do", created_at: date, updated_at: date, origin: conv.session_id }],
      closedCursors: closedCursor,
    }));
    api.mockRejectedValueOnce(new Error(failure));
    api.mockResolvedValueOnce({ todos: [historicalTodo(conv)], has_more: false });

    await render(conv);
    expect(api).not.toHaveBeenCalled();
    await act(async () => dialog()?.querySelector<HTMLButtonElement>('[data-derived-tab="all"]')?.click());
    expect(dialog()?.textContent).toContain("Current to-do");
    await act(async () => historyButton()?.click());

    expect(dialog()?.textContent).toContain("Current to-do");
    expect(dialog()?.querySelector('[role="alert"]')?.textContent).toBe(failure);
    expect(historyButton()?.textContent).toBe(t("todos.closed_retry"));

    await act(async () => historyButton()?.click());
    expect(dialog()?.textContent).toContain("Current to-do");
    expect(dialog()?.textContent).toContain("Archived to-do");
    expect(dialog()?.querySelector('[role="alert"]')).toBeNull();
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage, olderPage]);
  });

  it("shows only the target manager's history error when there is already derived work", async () => {
    const first = conversation("first");
    const second = { ...conversation("second"), manager: "manager-b" };
    updateTodoCache(() => ({
      todos: [historicalTodo(first), { ...historicalTodo(second), id: "older-todo-b", manager: second.manager }],
      closedCursors: { ...closedCursor, [second.manager]: { has_more: true, next_cursor: "b-closed-1" } },
    }));
    api.mockRejectedValueOnce(new Error(failure));

    await loadOlderClosed(first.manager);
    await render(first);
    expect(dialog()?.querySelector('[role="alert"]')?.textContent).toBe(failure);

    await render(second);
    expect(dialog()?.querySelector('[role="alert"]')).toBeNull();
    expect(historyButton()?.textContent).toBe(t("assistant-history.derived_load_older"));
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage]);
  });

  it("keeps a failed opening at the same cursor across a full refresh until Retry is clicked", async () => {
    const conv = conversation("empty");
    updateTodoCache(() => ({ closedCursors: closedCursor }));
    api.mockRejectedValueOnce(new Error(failure));
    api.mockResolvedValueOnce({ todos: [], closed_cursors: closedCursor });
    api.mockResolvedValueOnce({ todos: [historicalTodo(conv)], has_more: false });

    await render(conv);
    expect(dialog()?.querySelector('[role="alert"]')?.textContent).toBe(failure);

    await act(async () => refreshTodos());

    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage, "/todos"]);
    expect(historyButton()?.textContent).toBe(t("todos.closed_retry"));

    await act(async () => historyButton()?.click());
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage, "/todos", olderPage]);
    expect(dialog()?.querySelector('[role="alert"]')).toBeNull();
    await act(async () => dialog()?.querySelector<HTMLButtonElement>("[data-derived-show-all]")?.click());
    expect(dialog()?.textContent).toContain("Archived to-do");
  });

  it("resumes auto-paging after another history load advances the target manager's cursor", async () => {
    const conv = conversation("empty");
    updateTodoCache(() => ({ closedCursors: closedCursor }));
    api.mockRejectedValueOnce(new Error(failure));
    api.mockResolvedValueOnce({
      todos: [historicalTodo(conversation("unrelated"))],
      next_cursor: "closed-2",
      has_more: true,
    });
    api.mockResolvedValueOnce({ todos: [{ ...historicalTodo(conv), id: "related-todo" }], has_more: false });

    await render(conv);
    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage]);

    await act(async () => loadOlderClosed(conv.manager));

    expect(api.mock.calls.map(([path]) => path)).toEqual([olderPage, olderPage, "/todos?limit=50&cursor=closed-2&fields=list"]);
    expect(dialog()?.querySelector('[role="alert"]')).toBeNull();
    await act(async () => dialog()?.querySelector<HTMLButtonElement>("[data-derived-show-all]")?.click());
    expect(dialog()?.querySelector('[data-derived-todo="related-todo"]')).not.toBeNull();
  });

  it("queries ?related_conversation_id directly instead of scanning global history when supported", async () => {
    const conv = conversation("conv_target", "Target chat");
    updateTodoCache(() => ({
      closedCursors: closedCursor,
    }));
    getState().features = ["todo_related_conversation"];
    api.mockResolvedValueOnce({ todos: [historicalTodo(conv)], has_more: false });

    await render(conv);

    expect(api.mock.calls.map(([path]) => path)).toEqual([
      "/todos?related_conversation_id=conv_target&limit=50&fields=list",
    ]);
    expect(historyButton()).toBeNull();
    await act(async () => dialog()?.querySelector<HTMLButtonElement>("[data-derived-show-all]")?.click());
    expect(dialog()?.querySelector('[data-derived-todo="older-todo"]')).not.toBeNull();
  });

  describe("closeOnPointerLeave", () => {
    const pointer = (el: EventTarget, type: string, pointerType = "mouse", relatedTarget: EventTarget | null = null) =>
      act(() => {
        el.dispatchEvent(new PointerEvent(type, { pointerType, bubbles: type === "pointermove", relatedTarget }));
      });

    const typeSearch = (value: string) => {
      const field = dialog()!.querySelector<HTMLInputElement>("input")!;
      act(() => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field, value);
        field.dispatchEvent(new Event("input", { bubbles: true }));
      });
    };

    beforeEach(() => {
      vi.useFakeTimers();
    });

    afterEach(() => {
      vi.useRealTimers();
    });

    it("does not auto-close on mouse leave by default", async () => {
      const onClose = await render(conversation("c1", "Direction"));
      pointer(anchor, "pointerleave", "mouse");
      pointer(dialog()!, "pointerleave", "mouse");
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS + 100); });
      expect(onClose).not.toHaveBeenCalled();
    });

    it("auto-closes after debounce when mouse leaves anchor without entering panel even though search is focused", async () => {
      const conv = conversation("c1", "Direction");
      const onClose = await render(conv, true, { closeOnPointerLeave: true });
      expect(document.activeElement).toBe(dialog()!.querySelector("input"));

      pointer(anchor, "pointerleave", "mouse");
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS - 10); });
      expect(onClose).not.toHaveBeenCalled();
      act(() => { vi.advanceTimersByTime(20); });
      expect(onClose).toHaveBeenCalledTimes(1);
    });

    it("bridges anchor to panel, keeps open across internal tab switches, and closes after leaving panel", async () => {
      const conv = conversation("c1", "Direction");
      updateTodoCache(() => ({ todos: [historicalTodo(conv)] }));
      const onClose = await render(conv, true, { closeOnPointerLeave: true });

      pointer(anchor, "pointerleave", "mouse");
      act(() => { vi.advanceTimersByTime(80); });
      pointer(dialog()!, "pointerenter", "mouse");
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS + 100); });
      expect(onClose).not.toHaveBeenCalled();

      // Clicking "Show all" removes that button from the DOM inside the panel; must not falsely close.
      const showAll = dialog()!.querySelector<HTMLButtonElement>("[data-derived-show-all]")!;
      await act(async () => { showAll.click(); });
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS + 100); });
      expect(onClose).not.toHaveBeenCalled();

      pointer(dialog()!, "pointerleave", "mouse");
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS); });
      expect(onClose).toHaveBeenCalledTimes(1);
    });

    it("stays open while search query is non-empty and restores close-on-leave once cleared", async () => {
      const conv = conversation("c1", "Direction");
      const onClose = await render(conv, true, { closeOnPointerLeave: true });

      typeSearch("worker");
      pointer(dialog()!, "pointerleave", "mouse");
      pointer(document.body, "pointermove", "mouse");
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS + 100); });
      expect(onClose).not.toHaveBeenCalled();

      typeSearch("");
      pointer(dialog()!, "pointerleave", "mouse");
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS); });
      expect(onClose).toHaveBeenCalledTimes(1);
    });

    it.each(["touch", "pen"])("ignores %s pointer events", async (pointerType) => {
      const onClose = await render(conversation("c1", "Direction"), true, { closeOnPointerLeave: true });
      pointer(anchor, "pointerleave", pointerType);
      pointer(dialog()!, "pointerleave", pointerType);
      pointer(document.body, "pointermove", pointerType);
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS + 100); });
      expect(onClose).not.toHaveBeenCalled();
    });

    it("respects openedByKeyboard and cleans up pending timer on unmount", async () => {
      const onClose = await render(conversation("c1", "Direction"), true, { closeOnPointerLeave: true, openedByKeyboard: true });
      pointer(document.body, "pointermove", "mouse");
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS + 100); });
      expect(onClose).not.toHaveBeenCalled();

      pointer(dialog()!, "pointerenter", "mouse");
      pointer(dialog()!, "pointerleave", "mouse");
      act(() => root.unmount());
      root = createRoot(host);
      act(() => { vi.advanceTimersByTime(POPOVER_POINTER_LEAVE_MS + 100); });
      expect(onClose).not.toHaveBeenCalled();
    });
  });
});
