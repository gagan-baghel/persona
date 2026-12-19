// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import { defaultManager } from "../../lib/manager-choice";
import { refreshTodos, reset } from "../../lib/store";
import type { Todo } from "../../lib/todos";
import { pillClass } from "../../ui/atoms";
import { ConversationTasksPanel } from "../chat/ConversationTasksPanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
beforeAll(() => loadPages(), 60_000);

const at = "2026-12-01T01:00:00Z";
const conversation = "c1";

function makeTodo(overrides: Partial<Todo> & { id: string; title: string }): Todo {
  return { created_at: at, updated_at: at, origin: conversation, ...overrides };
}

describe("conversation tasks draw the trays' row (#24888)", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    localStorage.clear();
    reset();
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    localStorage.clear();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  async function serveTodos(todos: Todo[]) {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ todos }), { status: 200, headers: { "Content-Type": "application/json" } })));
    await refreshTodos();
  }

  it("draws the side panel's tasks as the same row, with no box and no Agent link of its own", async () => {
    await serveTodos([makeTodo({ id: "t-panel", title: "Collect the week's receipts" })]);
    await act(async () => root.render(<ConversationTasksPanel sid={conversation} manager={defaultManager()} onClose={() => undefined} />));
    const row = host.querySelector<HTMLElement>('[data-conversation-task="t-panel"]')!;
    expect(row).not.toBeNull();
    expect(row.querySelector(".text-sm.font-semibold")?.textContent).toBe("Collect the week's receipts");
    expect(row.querySelector("[data-task-mark]")).not.toBeNull();
    expect(row.querySelector("[data-task-status]")?.textContent?.trim()).not.toBe("");
    // the boxed row and its underlined title are gone; the row opens the task, whose panel is that Agent's own chat
    expect(host.querySelector(".rounded-control.bg-field.p-3")).toBeNull();
    expect(host.querySelector("button.hover\\:underline")).toBeNull();
    expect(host.textContent).not.toContain("Agent");
  });

  it("builds every status pill from the shared one, outlined labels included", () => {
    // the filled default a state uses, and the outline a label that names something else uses: one shape, one size
    expect(pillClass()).toContain("rounded-full");
    expect(pillClass()).toContain("text-[11px]");
    expect(pillClass({ tone: "outline" })).toContain("border border-line");
    // an outline pill takes its colour from what it says (an archived conversation is dimmer), so it carries none
    expect(pillClass({ tone: "outline" })).not.toContain("text-ink-2");
  });
});
