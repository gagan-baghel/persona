// @vitest-environment jsdom
// A conversation's project dialog (#31854): the suggested project is offered first and marked, one tap binds it with a
// PUT, and a bound conversation can be taken out of its project.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const hub = vi.hoisted(() => ({
  view: { conversation_id: "conv1", project: "", suggestions: [{ project: "release", name: "Release train" }] } as Record<string, unknown>,
  puts: [] as unknown[],
  notesGetStatus: 200,
  notesGet: { notes: "", notes_at: null as string | null },
  notesPuts: [] as unknown[],
  notesConflictOnce: null as { notes: string; notes_at: string | null } | null,
}));
vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string, init?: { method?: string; json?: Record<string, unknown> }) => {
      if (path === "/assistant/conversations/conv1/project") {
        if (init?.method === "PUT") {
          hub.puts.push(init.json);
          const proj = String(init.json!.project ?? "");
          hub.view = { conversation_id: "conv1", project: proj, name: proj ? "Release train" : undefined };
        }
        return hub.view;
      }
      if (path === "/assistant/directions/conv1") {
        if (hub.notesGetStatus !== 200) throw new real.ApiError(hub.notesGetStatus, "not found", { code: "direction_not_found" });
        return hub.notesGet;
      }
      if (path === "/assistant/directions/conv1/notes" && init?.method === "PUT") {
        if (hub.notesConflictOnce) {
          const conflict = hub.notesConflictOnce;
          hub.notesConflictOnce = null;
          throw new real.ApiError(409, "notes changed", { code: "notes_changed", notes: conflict.notes, notes_at: conflict.notes_at });
        }
        hub.notesPuts.push(init.json);
        const kept = String(init.json?.notes ?? "").trim();
        hub.notesGet = { notes: kept, notes_at: "2026-12-25T01:00:00Z" };
        return hub.notesGet;
      }
      throw new real.ApiError(404, "not found", {});
    }),
  };
});

import { clearConversationNotesDrafts, ConversationProjectDialog } from "./ConversationProjectDialog";
import { t } from "../../i18n";

const projects = [
  { slug: "garden", name: "Garden", long: false },
  { slug: "release", name: "Release train", long: false },
];

let root: Root;
let host: HTMLDivElement;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  host = document.createElement("div");
  document.body.appendChild(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  clearConversationNotesDrafts();
  hub.view = { conversation_id: "conv1", project: "", suggestions: [{ project: "release", name: "Release train" }] };
  hub.puts = [];
  hub.notesGetStatus = 200;
  hub.notesGet = { notes: "", notes_at: null };
  hub.notesPuts = [];
  hub.notesConflictOnce = null;
});

const flush = () => act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const choices = () => Array.from(document.querySelectorAll<HTMLButtonElement>("[data-conversation-project-choices] button"));
function setTextarea(el: HTMLTextAreaElement, value: string) {
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

describe("ConversationProjectDialog", () => {
  it("offers the suggestion first and binds it with one tap", async () => {
    const closed = vi.fn();
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={closed} projects={projects} />));
    await flush();
    const buttons = choices();
    expect(buttons.map((b) => b.textContent)).toEqual([expect.stringContaining("Release train"), "Garden"]);
    expect(buttons[0].textContent).toContain(t("assistant-conversation-project.suggested"));
    await act(async () => { buttons[0].click(); });
    await flush();
    expect(hub.puts).toEqual([{ project: "release" }]);
    expect(closed).toHaveBeenCalled();
  });

  it("takes a bound conversation out of its project", async () => {
    hub.view = { conversation_id: "conv1", project: "release", name: "Release train" };
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={() => {}} projects={projects} />));
    await flush();
    expect(choices()[0].getAttribute("aria-pressed")).toBe("true");
    const remove = Array.from(document.querySelectorAll("button")).find((b) => b.textContent === t("assistant-conversation-project.remove"));
    expect(remove).toBeTruthy();
    await act(async () => { remove!.click(); });
    await flush();
    expect(hub.puts).toEqual([{ project: "" }]);
  });

  it("loads and saves standing notes for ordinary conversations and handles 404 fallback + 409 notes_changed conflict", async () => {
    hub.notesGetStatus = 404;
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={() => {}} projects={projects} />));
    await flush();
    const textarea = document.querySelector<HTMLTextAreaElement>("[data-conversation-notes-input]")!;
    expect(textarea.value).toBe("");
    expect(document.querySelector('[role="alert"]')).toBeNull();

    // Trigger 409 notes_changed on first save, then overwrite using the server's latest notes_at.
    hub.notesConflictOnce = { notes: "Server edited note", notes_at: "2026-12-25T00:30:00Z" };
    await act(async () => setTextarea(textarea, "  Check rollback plan  "));
    const saveBtn = document.querySelector<HTMLButtonElement>("[data-conversation-notes-save]")!;
    expect(saveBtn.disabled).toBe(false);
    await act(async () => { saveBtn.click(); });
    await flush();

    expect(document.querySelector("[data-conversation-notes-conflict]")).not.toBeNull();
    const overwriteBtn = document.querySelector<HTMLButtonElement>("[data-conversation-notes-overwrite]")!;
    await act(async () => { overwriteBtn.click(); });
    await flush();

    expect(hub.notesPuts).toEqual([{ notes: "  Check rollback plan  ", notes_at: "2026-12-25T00:30:00Z" }]);
    expect(textarea.value).toBe("Check rollback plan");
    expect(document.querySelector("[data-conversation-notes-conflict]")).toBeNull();
  });

  it("keeps the dialog open when saving or removing a project with unsaved notes and preserves drafts across reopen", async () => {
    const closed = vi.fn();
    hub.notesGet = { notes: "Initial rule", notes_at: "2026-12-25T00:00:00Z" };
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={closed} projects={projects} />));
    await flush();

    // Verify design-system Tailwind height tokens (no arbitrary [...px] classes).
    const listEl = document.querySelector<HTMLUListElement>("[data-conversation-project-choices]")!;
    const textarea = document.querySelector<HTMLTextAreaElement>("[data-conversation-notes-input]")!;
    expect(listEl.className).toContain("max-h-44");
    expect(listEl.className).not.toMatch(/(?:min|max)-h-\[\d+px\]/);
    expect(textarea.className).toContain("min-h-20");
    expect(textarea.className).not.toMatch(/(?:min|max)-h-\[\d+px\]/);

    // Edit standing notes without saving, then bind a project: dialog must stay open and preserve the draft.
    await act(async () => setTextarea(textarea, "Initial rule + unsaved edit"));
    await act(async () => { choices()[0].click(); });
    await flush();
    expect(hub.puts).toEqual([{ project: "release" }]);
    expect(closed).not.toHaveBeenCalled();
    expect(choices()[0].getAttribute("aria-pressed")).toBe("true");
    expect(textarea.value).toBe("Initial rule + unsaved edit");

    // Removing the bound project with unsaved notes also keeps the dialog open and preserves the draft.
    const remove = Array.from(document.querySelectorAll("button")).find((b) => b.textContent === t("assistant-conversation-project.remove"));
    expect(remove).toBeTruthy();
    await act(async () => { remove!.click(); });
    await flush();
    expect(hub.puts).toEqual([{ project: "release" }, { project: "" }]);
    expect(closed).not.toHaveBeenCalled();
    expect(textarea.value).toBe("Initial rule + unsaved edit");

    // Close and reopen: unsaved draft is restored for the same conversation until saved.
    act(() => root.render(<ConversationProjectDialog open={false} conversationId="conv1" onClose={closed} projects={projects} />));
    await flush();
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={closed} projects={projects} />));
    await flush();
    const reopenedTextarea = document.querySelector<HTMLTextAreaElement>("[data-conversation-notes-input]")!;
    expect(reopenedTextarea.value).toBe("Initial rule + unsaved edit");

    // Saving notes clears the cached draft so subsequent reopens show the persisted server value.
    const saveBtn = document.querySelector<HTMLButtonElement>("[data-conversation-notes-save]")!;
    await act(async () => { saveBtn.click(); });
    await flush();
    expect(hub.notesPuts).toEqual([{ notes: "Initial rule + unsaved edit", notes_at: "2026-12-25T00:00:00Z" }]);

    hub.notesGet = { notes: "Updated on server", notes_at: "2026-12-25T02:00:00Z" };
    act(() => root.render(<ConversationProjectDialog open={false} conversationId="conv1" onClose={closed} projects={projects} />));
    await flush();
    act(() => root.render(<ConversationProjectDialog open conversationId="conv1" onClose={closed} projects={projects} />));
    await flush();
    expect(document.querySelector<HTMLTextAreaElement>("[data-conversation-notes-input]")!.value).toBe("Updated on server");
  });
});
