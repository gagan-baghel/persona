// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import type { api } from "../../lib/api";
import { memoryEntries, type MemoryFile } from "../../lib/memory";
import { MemoryDialog } from "./AssistantMemory";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const file: MemoryFile = {
  name: "travel-preferences.md",
  content: "---\nprivate: metadata\n---\n",
  card: { title: "Travel preferences", category: "reference", body: "**Keep this plain.**", revision: "initial", edit_metadata: true },
};
const button = (text: string) => [...document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')].find((b) => b.textContent?.trim() === text)!;
const click = async (text: string) => { await act(async () => button(text).click()); };
let host: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia;
  await initI18n("en");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => { act(() => root.unmount()); host.remove(); });

it("edits the displayed fields and sends only the changed value plus the revision", async () => {
  const saved = { ...file, card: { ...file.card!, category: "project", revision: "updated" } };
  const request = vi.fn(async () => saved);
  await act(async () => root.render(<MemoryDialog entry={memoryEntries([file])[0]} scopedApi={request as unknown as typeof api} onClose={() => {}} onChanged={() => {}} />));
  expect(document.body.textContent).toContain("**Keep this plain.**");
  expect(document.body.textContent).not.toContain("travel-preferences.md");
  expect(document.body.textContent).not.toContain("private: metadata");
  await click("Edit");
  const editor = document.querySelector('[role="dialog"]')!;
  expect(editor.querySelector("input")?.value).toBe("Travel preferences");
  expect(editor.querySelector("textarea")?.value).toBe("**Keep this plain.**");
  const category = editor.querySelector("select")!;
  await act(async () => {
    category.value = "project";
    category.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await click("Save");
  expect(request).toHaveBeenCalledWith("/assistant/memory/travel-preferences.md", { method: "PATCH", json: { revision: "initial", category: "project" } });
  expect(editor.textContent).toContain("Project");
});

it("keeps an old hub's note readable and confirms before deleting", async () => {
  const request = vi.fn(async () => ({}));
  const close = vi.fn();
  const legacy = { ...file, card: undefined, content: "---\nname: Travel\n---\nRemember the train." };
  await act(async () => root.render(<MemoryDialog entry={memoryEntries([legacy])[0]} scopedApi={request as unknown as typeof api} onClose={close} onChanged={() => {}} />));
  expect(document.body.textContent).toContain("Remember the train.");
  expect(button("Edit")).toBeUndefined();
  await click("Delete");
  expect(request).not.toHaveBeenCalled();
  expect(document.body.textContent).toContain("Delete this memory?");
  await click("Cancel");
  expect(request).not.toHaveBeenCalled();
  await click("Delete");
  await click("Delete");
  expect(request).toHaveBeenCalledWith("/assistant/memory/travel-preferences.md", { method: "DELETE" });
  expect(close).toHaveBeenCalledOnce();
});

it("blocks duplicate concurrent PATCH/DELETE requests on rapid double-clicks and suppresses callbacks after unmount", async () => {
  let resolvePatch!: (v: MemoryFile) => void;
  const patchPromise = new Promise<MemoryFile>((resolve) => { resolvePatch = resolve; });
  const request = vi.fn(() => patchPromise);
  const onClose = vi.fn();
  const onChanged = vi.fn();

  await act(async () => root.render(<MemoryDialog entry={memoryEntries([file])[0]} scopedApi={request as unknown as typeof api} onClose={onClose} onChanged={onChanged} />));
  await click("Edit");
  const category = document.querySelector<HTMLSelectElement>('[role="dialog"] select')!;
  await act(async () => {
    category.value = "project";
    category.dispatchEvent(new Event("change", { bubbles: true }));
  });

  // Two synchronous clicks before React disables the Save button must send only one PATCH.
  await act(async () => {
    const saveBtn = button("Save");
    saveBtn.click();
    saveBtn.click();
  });
  expect(request).toHaveBeenCalledTimes(1);

  // Unmounting while PATCH is still in flight must suppress onChanged/onClose when it resolves.
  await act(async () => root.unmount());
  await act(async () => {
    resolvePatch({ ...file, card: { ...file.card!, category: "project", revision: "updated" } });
    await Promise.resolve();
  });
  expect(onChanged).not.toHaveBeenCalled();
  expect(onClose).not.toHaveBeenCalled();

  // Re-mount for synchronous double-click on Delete confirmation.
  root = createRoot(host);
  let resolveDel!: () => void;
  const delPromise = new Promise<void>((resolve) => { resolveDel = resolve; });
  const delRequest = vi.fn(() => delPromise);
  await act(async () => root.render(<MemoryDialog entry={memoryEntries([file])[0]} scopedApi={delRequest as unknown as typeof api} onClose={onClose} onChanged={onChanged} />));
  await click("Delete");
  await act(async () => {
    const delBtn = button("Delete");
    delBtn.click();
    delBtn.click();
  });
  expect(delRequest).toHaveBeenCalledTimes(1);
  await act(async () => root.unmount());
  await act(async () => {
    resolveDel();
    await Promise.resolve();
  });
  expect(onClose).not.toHaveBeenCalled();
  expect(onChanged).not.toHaveBeenCalled();
});

it("syncs updated entry revisions when viewing without overwriting an active draft", async () => {
  const updatedFile: MemoryFile = {
    ...file,
    card: { ...file.card!, body: "**Server updated body.**", revision: "rev-2" },
  };
  const request = vi.fn(async () => updatedFile);

  // 1. In view mode, prop updates sync displayed content and revision immediately.
  await act(async () => root.render(<MemoryDialog entry={memoryEntries([file])[0]} scopedApi={request as unknown as typeof api} onClose={() => {}} onChanged={() => {}} />));
  expect(document.body.textContent).toContain("**Keep this plain.**");
  await act(async () => root.render(<MemoryDialog entry={memoryEntries([updatedFile])[0]} scopedApi={request as unknown as typeof api} onClose={() => {}} onChanged={() => {}} />));
  expect(document.body.textContent).toContain("**Server updated body.**");

  // 2. While editing a draft, prop updates do NOT silently clobber the draft or swap its base revision; cancelling reveals the fresh server version.
  await click("Edit");
  const textarea = document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!;
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
    setter.call(textarea, "My unsaved draft");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const rev3File: MemoryFile = {
    ...file,
    card: { ...file.card!, body: "**Third revision from server.**", revision: "rev-3" },
  };
  await act(async () => root.render(<MemoryDialog entry={memoryEntries([rev3File])[0]} scopedApi={request as unknown as typeof api} onClose={() => {}} onChanged={() => {}} />));
  expect(document.querySelector<HTMLTextAreaElement>('[role="dialog"] textarea')!.value).toBe("My unsaved draft");

  await click("Cancel");
  expect(document.body.textContent).toContain("**Third revision from server.**");
});
