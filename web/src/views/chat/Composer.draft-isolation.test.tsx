// @vitest-environment jsdom
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setPairedToken } from "../../lib/api";
import { getComposerFiles, removeFile } from "../../lib/composer-files";
import {
  fromDraftImage,
  getComposerImages,
  getComposerPreparingImages,
  setComposerImages,
} from "../../lib/composer-images";
import { hasImageDraft, imageDraftMarker, imageDraftOwner } from "../../lib/composer-images-index";
import { addComposerPasted, getComposerPasted, removeComposerPasted } from "../../lib/composer-pasted";
import { addQuote, getQuotes, onStoredDraftChange, setQuotes, storeDraft } from "../../lib/drafts";
import { writeInlineDraft } from "../../lib/inline-mentions";
import { uploadAttachment } from "../../lib/file-ops";
import { setPublishedImageLimits } from "../../lib/image-limits";
import { addContext, getContexts, newContext, removeContext } from "../../lib/links";
import { skillDraft } from "../../lib/skill-mentions";
import { loadPages } from "../../lib/lazy-page";
import { Composer, type Outgoing } from "../shell/chat/Composer";

type ScaleResult = { mime: string; data: string } | null;
const pendingReads: { file: File; resolve: (result: ScaleResult) => void; reject: (error: Error) => void }[] = [];

vi.mock("../../lib/image-scale", () => ({
  fitPicture: (file: File) =>
    new Promise<ScaleResult>((resolve, reject) => {
      pendingReads.push({ file, resolve, reject });
    }),
}));

vi.mock("../../lib/file-ops", () => ({
  uploadAttachment: vi.fn(async (_mid: string, file: File) => ({
    path: `/uploads/${file.name}`,
    name: file.name,
    size: file.size,
  })),
}));

vi.mock("../../ui/atoms", async (original) => ({
  ...(await original<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let urlSeq = 0;
const createObjectURL = vi.fn(() => `blob:iso/${++urlSeq}`);
const revokeObjectURL = vi.fn();

const ALL_KEYS = [
  "hub/a",
  "hub/b",
  "hub/c",
  "cached/main",
  "current/main",
  "persona-new",
  "hub/ime-a",
  "hub/ime-b",
];

beforeEach(async () => {
  urlSeq = 0;
  pendingReads.length = 0;
  createObjectURL.mockClear();
  revokeObjectURL.mockClear();
  vi.mocked(uploadAttachment).mockClear();
  URL.createObjectURL = createObjectURL;
  URL.revokeObjectURL = revokeObjectURL;
  localStorage.clear();
  setPairedToken("iso-owner");
  setPublishedImageLimits(undefined);
  vi.stubGlobal("matchMedia", (query: string) => ({
    media: query,
    matches: query.includes("fine"),
    addEventListener() {},
    removeEventListener() {},
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await loadPages();
});

afterEach(() => {
  act(() => root.unmount());
  for (const key of ALL_KEYS) {
    setComposerImages(key, []);
    setQuotes(key, []);
    for (const file of getComposerFiles(key)) removeFile(key, file.id);
    for (const block of getComposerPasted(key)) removeComposerPasted(key, block.id);
    for (const ref of getContexts(key)) removeContext(key, ref.id);
  }
  setPairedToken("");
  setPublishedImageLimits(undefined);
  host.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const mount = (props: Partial<ComponentProps<typeof Composer>> & { draftKey: string }) =>
  act(() => root.render(<Composer placeholder="Ask anything" onSend={async () => true} {...props} />));

const textarea = () => host.querySelector<HTMLTextAreaElement>("textarea")!;
const sendButton = () => host.querySelector<HTMLButtonElement>('[data-testid="composer-send"]')!;
const fileInput = () => host.querySelector<HTMLInputElement>('input[type="file"]')!;

function typeText(text: string) {
  act(() => {
    const el = textarea();
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, text);
    el.setSelectionRange(text.length, text.length);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

function dispatchStorage(key: string | null, newValue: string | null, oldValue: string | null = null) {
  act(() => {
    if (key === null) localStorage.clear();
    else if (newValue === null) localStorage.removeItem(key);
    else localStorage.setItem(key, newValue);
    window.dispatchEvent(new StorageEvent("storage", { key, newValue, oldValue }));
  });
}

describe("Composer multi-session draft and attachment isolation", () => {
  it("preserves unsaved drafts across fast A -> B -> A switches without spurious writes on idle switches", () => {
    vi.useFakeTimers();
    localStorage.setItem("draft:hub/b", "Saved draft in B");

    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const removeItem = vi.spyOn(Storage.prototype, "removeItem");

    // Initial mount on untouched A performs zero localStorage writes even after the debounce period.
    mount({ draftKey: "hub/a" });
    act(() => vi.advanceTimersByTime(300));
    expect(setItem).not.toHaveBeenCalled();
    expect(removeItem).not.toHaveBeenCalled();

    // Type in A and switch A -> B immediately (within 250ms debounce).
    typeText("Unsent in A");
    expect(localStorage.getItem("draft:hub/a")).toBeNull();
    mount({ draftKey: "hub/b" });

    // A was flushed synchronously on switch; B shows B's draft without echoing a write for B.
    expect(localStorage.getItem("draft:hub/a")).toBe("Unsent in A");
    expect(textarea().value).toBe("Saved draft in B");
    setItem.mockClear();
    removeItem.mockClear();
    act(() => vi.advanceTimersByTime(300));
    expect(setItem).not.toHaveBeenCalled();
    expect(removeItem).not.toHaveBeenCalled();

    // Switch B -> A and verify A's draft is intact while B remains untouched.
    mount({ draftKey: "hub/a" });
    expect(textarea().value).toBe("Unsent in A");
    expect(localStorage.getItem("draft:hub/b")).toBe("Saved draft in B");

    // Clearing A to pure whitespace removes draft:hub/a cleanly on switch.
    typeText("   \n  ");
    mount({ draftKey: "hub/b" });
    expect(localStorage.getItem("draft:hub/a")).toBeNull();
    expect(textarea().value).toBe("Saved draft in B");
  });

  it("clears draft and image marker cleanly on send without a stale follow-up timer write", async () => {
    vi.useFakeTimers();
    const sent: Outgoing[] = [];
    const owner = imageDraftOwner()!;
    localStorage.setItem(imageDraftMarker("hub/a"), owner);
    const img = fromDraftImage({ name: "shot.png", mime: "image/png", data: btoa("img") });
    setComposerImages("hub/a", [img]);

    mount({ draftKey: "hub/a", onSend: async (m) => { sent.push(m); return true; } });
    typeText("Deliver once");
    act(() => vi.advanceTimersByTime(300));
    expect(localStorage.getItem("draft:hub/a")).toBe("Deliver once");

    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const removeItem = vi.spyOn(Storage.prototype, "removeItem");
    await act(async () => sendButton().click());

    expect(sent).toHaveLength(1);
    expect(textarea().value).toBe("");
    expect(localStorage.getItem("draft:hub/a")).toBeNull();
    expect(hasImageDraft("hub/a")).toBe(false);

    // No spurious post-send timer should fire and clobber concurrent writes from another tab.
    setItem.mockClear();
    removeItem.mockClear();
    act(() => vi.advanceTimersByTime(300));
    expect(setItem).not.toHaveBeenCalled();
    expect(removeItem).not.toHaveBeenCalled();
  });

  it("keeps restored skill contexts when a send fails after switching to another conversation", async () => {
    let finish!: (ok: boolean) => void;
    const skill = { id: "skill:check", kind: "skill" as const, title: "Check", url: "", text: "Run checks", attrs: { ref: "check" } };
    mount({ draftKey: "hub/a", onSend: () => new Promise<boolean>((resolve) => { finish = resolve; }) });
    typeText("Run this");
    act(() => addContext("hub/a", skill));

    await act(async () => sendButton().click());
    // Switch to B while A's send is in flight.
    mount({ draftKey: "hub/b", onSend: async () => true });
    await act(async () => finish(false));

    // Returning to A must restore BOTH text and the selected skill context.
    mount({ draftKey: "hub/a", onSend: async () => true });
    expect(textarea().value).toBe("Run this");
    expect(getContexts("hub/a").some((r) => r.kind === "skill" && r.attrs?.ref === "check")).toBe(true);
  });

  it("does not wipe a saved skill draft when mounting and immediately switching away", () => {
    const skill = { id: "skill:lint", kind: "skill" as const, title: "Lint", url: "", text: "Lint repo", attrs: { ref: "lint" } };
    const stored = skillDraft([skill], "Keep skill");
    localStorage.setItem("draft:hub/a", stored);

    mount({ draftKey: "hub/a" });
    mount({ draftKey: "hub/b" });

    expect(localStorage.getItem("draft:hub/a")).toBe(stored);
  });

  it("does not overwrite unsaved typed text when autoFocus changes within the debounce window", () => {
    vi.useFakeTimers();
    localStorage.setItem("draft:hub/a", "Old persisted");
    mount({ draftKey: "hub/a", autoFocus: false });
    typeText("Brand new unsaved");

    mount({ draftKey: "hub/a", autoFocus: true });
    expect(textarea().value).toBe("Brand new unsaved");
    act(() => vi.advanceTimersByTime(300));
    expect(localStorage.getItem("draft:hub/a")).toBe("Brand new unsaved");
  });

  it("syncs clean drafts and quotes across tabs without clobbering active local typing or echoing writes", () => {
    vi.useFakeTimers();
    localStorage.setItem("draft:hub/a", "Initial");
    setQuotes("hub/a", [{ id: "q1", text: "Old quote" }]);
    mount({ draftKey: "hub/a" });
    expect(textarea().value).toBe("Initial");
    expect(getQuotes("hub/a").list).toHaveLength(1);

    // Tab 2 edits the draft while Tab 1 is clean -> Tab 1 updates without writing back.
    localStorage.setItem("draft:hub/a", "Edited in tab 2");
    const setItem = vi.spyOn(Storage.prototype, "setItem");
    const removeItem = vi.spyOn(Storage.prototype, "removeItem");
    act(() => {
      window.dispatchEvent(new StorageEvent("storage", { key: "draft:hub/a", newValue: "Edited in tab 2", oldValue: "Initial" }));
    });
    expect(textarea().value).toBe("Edited in tab 2");
    act(() => vi.advanceTimersByTime(300));
    expect(setItem).not.toHaveBeenCalled();
    expect(removeItem).not.toHaveBeenCalled();

    // Tab 2 clears the quote and draft after sending -> Tab 1 clears both cleanly.
    dispatchStorage("quote:hub/a", null, JSON.stringify([{ id: "q1", text: "Old quote" }]));
    dispatchStorage("draft:hub/a", null, "Edited in tab 2");
    expect(getQuotes("hub/a").list).toEqual([]);
    expect(textarea().value).toBe("");

    // When Tab 1 has active unsaved local typing, a concurrent storage event from Tab 2 must not overwrite it.
    typeText("Typing locally in tab 1");
    dispatchStorage("draft:hub/a", "Stale from tab 2", null);
    expect(textarea().value).toBe("Typing locally in tab 1");
    act(() => vi.advanceTimersByTime(300));
    expect(localStorage.getItem("draft:hub/a")).toBe("Typing locally in tab 1");
  });

  it("does not resurrect persona-new from legacy alias on cross-tab deletion", () => {
    storeDraft("persona-new", "Starter draft");
    const seen: string[] = [];
    const off = onStoredDraftChange("persona-new", (next) => seen.push(next));
    try {
      // Simulate the first half of cross-tab removeStoredValue before the legacy key is removed.
      localStorage.removeItem("draft:persona-new");
      window.dispatchEvent(new StorageEvent("storage", { key: "draft:persona-new", oldValue: "Starter draft", newValue: null }));
      expect(seen).toEqual([""]);
      expect(localStorage.getItem("draft:persona-new")).toBeNull();
    } finally {
      off();
    }
  });

  it("ignores a stale file picker change event after switching to another conversation", async () => {
    mount({ draftKey: "hub/a", machineId: "hub" });
    act(() => host.querySelector<HTMLButtonElement>("[data-composer-plus]")!.click());
    act(() => host.querySelector<HTMLButtonElement>('[data-panel-action="attach"]')!.click());
    const input = fileInput();

    // Switch to B before the OS file dialog resolves.
    mount({ draftKey: "hub/b", machineId: "hub" });
    const file = new File(["secret"], "for-a.txt", { type: "text/plain" });
    await act(async () => {
      Object.defineProperty(input, "files", { value: [file], configurable: true });
      input.dispatchEvent(new Event("change", { bubbles: true }));
      await Promise.resolve();
    });

    expect(getComposerFiles("hub/b")).toEqual([]);
    expect(getComposerImages("hub/b")).toEqual([]);
    expect(uploadAttachment).not.toHaveBeenCalled();
  });

  it("ignores an async Files-panel entry drop if the user switched sessions before overlays resolved", async () => {
    const raw = JSON.stringify({ kind: "file", mid: "hub", path: "/repo/a.ts", name: "a.ts" });
    mount({ draftKey: "hub/a", machineId: "hub", mention: { cwd: "/repo", files: () => [] } });
    typeText("Draft A");

    const dropEvent = new Event("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(dropEvent, "dataTransfer", {
      value: {
        types: ["application/x-persona-file"],
        files: [],
        getData: (type: string) => (type === "application/x-persona-file" ? raw : ""),
      },
    });
    act(() => {
      textarea().dispatchEvent(dropEvent);
    });
    // Switch to B immediately before the async import().then(...) microtask runs.
    mount({ draftKey: "hub/b", machineId: "hub", mention: { cwd: "/repo", files: () => [] } });
    await act(async () => {
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(textarea().value).toBe("");
    expect(localStorage.getItem("draft:hub/b")).toBeNull();
  });

  it("carries quotes, contexts, pasted blocks, and overflow picked images across carryDraft re-addressing", async () => {
    setPublishedImageLimits({ image_bytes: 512 * 1024, request_bytes: 2 * 1024 * 1024, per_message: 1, max_side: 1568 });
    mount({ draftKey: "cached/main", machineId: "hub", carryDraft: true });
    typeText("Carried words");
    act(() => {
      addQuote("cached/main", { text: "Important quote" });
      addContext("cached/main", newContext("context", "Doc", "https://example.com", "excerpt"));
      addComposerPasted("cached/main", "Long pasted block");
    });

    // Paste two images where limit is 1: image 1 enters preparing, image 2 waits for batch loop.
    const img1 = new File(["one"], "one.png", { type: "image/png" });
    const img2 = new File(["two"], "two.png", { type: "image/png" });
    const pasteEvent = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(pasteEvent, "clipboardData", { value: { files: [img1, img2], getData: () => "" } });
    act(() => { textarea().dispatchEvent(pasteEvent); });

    await vi.waitFor(async () => {
      await act(async () => { await Promise.resolve(); });
      expect(pendingReads).toHaveLength(1);
    });

    // Re-address cached/main -> current/main while image 1 is still scaling.
    mount({ draftKey: "current/main", machineId: "hub", carryDraft: true });
    await act(async () => {
      pendingReads[0].resolve({ mime: "image/png", data: btoa("one") });
      await Promise.resolve();
      await Promise.resolve();
    });
    await vi.waitFor(() => expect(uploadAttachment).toHaveBeenCalledTimes(1));

    expect(textarea().value).toBe("Carried words");
    expect(getQuotes("cached/main").list).toEqual([]);
    expect(getQuotes("current/main").list.map((q) => q.text)).toEqual(["Important quote"]);
    expect(getContexts("cached/main")).toEqual([]);
    expect(getContexts("current/main")).toHaveLength(1);
    expect(getComposerPasted("cached/main")).toEqual([]);
    expect(getComposerPasted("current/main")).toHaveLength(1);
    expect(getComposerImages("cached/main")).toEqual([]);
    expect(getComposerImages("current/main").map((img) => img.name)).toEqual(["one.png"]);
    // Overflow image 2 must spill to current/main's files, NOT the abandoned cached/main key.
    expect(getComposerFiles("cached/main")).toEqual([]);
    expect(getComposerFiles("current/main")).toMatchObject([{ name: "two.png", state: "ready" }]);
    expect(getComposerPreparingImages("cached/main")).toEqual([]);
  });

  it("falls back to clipboardData.items when clipboardData.files is empty on image paste", async () => {
    mount({ draftKey: "hub/a" });
    const img = new File(["clip"], "clip.png", { type: "image/png" });
    const pasteEvent = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(pasteEvent, "clipboardData", {
      value: {
        files: [],
        items: [{ kind: "file", getAsFile: () => img }],
        getData: () => "",
      },
    });
    act(() => { textarea().dispatchEvent(pasteEvent); });
    expect(pasteEvent.defaultPrevented).toBe(true);
    expect(getComposerPreparingImages("hub/a")).toHaveLength(1);

    await vi.waitFor(async () => {
      await act(async () => { await Promise.resolve(); });
      expect(pendingReads).toHaveLength(1);
    });
    await act(async () => {
      pendingReads[0].resolve({ mime: "image/png", data: btoa("clip") });
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(getComposerImages("hub/a").map((a) => a.name)).toEqual(["clip.png"]);
  });

  it("blocks Enter during IME composition and resets IME state cleanly when switching sessions mid-composition", async () => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ draftKey: "hub/ime-a", onSend });
    typeText("nihao");

    // Start IME composition in session A: Enter must not send.
    act(() => { textarea().dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true })); });
    await act(async () => {
      textarea().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    expect(onSend).not.toHaveBeenCalled();

    // Switch to session B mid-composition without compositionend: B must NOT stay stuck in composing state.
    mount({ draftKey: "hub/ime-b", onSend });
    typeText("Hello B");
    await act(async () => {
      textarea().dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    expect(onSend).toHaveBeenCalledExactlyOnceWith({ text: "Hello B", images: [] });
  });

  it("prevents uncommitted IME text in InlineMentionInput from leaking into an empty conversation on switch", async () => {
    const mentionRef = { id: "file:src/a.ts", kind: "file" as const, title: "a.ts", url: "", text: "src/a.ts", attrs: { path: "src/a.ts" } };
    localStorage.setItem("draft:hub/ime-a", writeInlineDraft([mentionRef]));

    mount({ draftKey: "hub/ime-a" });
    await act(async () => { await Promise.resolve(); });
    const rich = host.querySelector<HTMLElement>('[role="textbox"][data-composer-input]')!;
    expect(rich).not.toBeNull();

    // Clear A to empty while staying in InlineMentionInput, then start uncommitted CJK composition in DOM.
    act(() => {
      rich.replaceChildren();
      rich.dispatchEvent(new Event("input", { bubbles: true }));
    });
    act(() => {
      rich.dispatchEvent(new CompositionEvent("compositionstart", { bubbles: true }));
      rich.textContent = "uncommitted-ime";
    });

    // Switch to empty conversation B and trigger blur/compositionend: A's composing text must never land in B.
    mount({ draftKey: "hub/ime-b" });
    await act(async () => {
      rich.dispatchEvent(new FocusEvent("blur", { bubbles: true }));
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(rich.textContent).toBe("");
    expect(localStorage.getItem("draft:hub/ime-b")).toBeNull();
  });

  it("isolates mixed text, ready images, and in-flight preparing images across fast A -> B -> A remounts", async () => {
    const onSend = vi.fn(async (_m: Outgoing) => true);
    mount({ draftKey: "hub/a", onSend });
    typeText("Draft A");
    const imgA = new File(["img-a"], "a.png", { type: "image/png" });
    const pasteA = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(pasteA, "clipboardData", { value: { files: [imgA], getData: () => "" } });
    act(() => { textarea().dispatchEvent(pasteA); });
    await vi.waitFor(async () => {
      await act(async () => { await Promise.resolve(); });
      expect(pendingReads).toHaveLength(1);
    });

    // Full unmount + remount into session B (as ChatView key switches in App / PersonaAssistant).
    act(() => root.unmount());
    root = createRoot(host);
    mount({ draftKey: "hub/b", onSend });
    expect(textarea().value).toBe("");
    expect(host.querySelectorAll("[data-attachment-id]")).toHaveLength(0);
    typeText("Draft B");

    // Image from A finishes scaling while user is actively viewing B: must land ONLY in A.
    await act(async () => {
      pendingReads[0].resolve({ mime: "image/png", data: btoa("img-a") });
      await Promise.resolve();
      await Promise.resolve();
    });
    expect(host.querySelectorAll("[data-attachment-id]")).toHaveLength(0);
    expect(getComposerImages("hub/b")).toEqual([]);
    expect(getComposerImages("hub/a").map((img) => img.name)).toEqual(["a.png"]);

    // Remount back to A: both A's unsaved text and A's settled image are intact, while B's text stays isolated in B.
    act(() => root.unmount());
    root = createRoot(host);
    mount({ draftKey: "hub/a", onSend });
    expect(textarea().value).toBe("Draft A");
    expect(host.querySelectorAll("[data-attachment-id]")).toHaveLength(1);
    expect(localStorage.getItem("draft:hub/b")).toBe("Draft B");
  });

  it("blocks duplicate submission when Enter or Send fires twice while async pre-flight work is pending", async () => {
    const inlineMod = await import("../../lib/inline-mentions");
    vi.spyOn(inlineMod, "inlineMessage").mockReturnValue(undefined);
    let resolveCodec!: (mod: Awaited<ReturnType<typeof inlineMod.loadInlineMessage>>) => void;
    vi.spyOn(inlineMod, "loadInlineMessage").mockImplementation(
      () => new Promise((resolve) => { resolveCodec = resolve; }),
    );
    const onSend = vi.fn(async (_m: Outgoing) => true);
    const mentionRef = { id: "file:src/x.ts", kind: "file" as const, title: "x.ts", url: "", text: "src/x.ts", attrs: { path: "src/x.ts" } };
    localStorage.setItem("draft:hub/a", writeInlineDraft(["Check ", mentionRef]));

    mount({ draftKey: "hub/a", onSend });
    await act(async () => { await Promise.resolve(); });

    // Trigger two rapid clicks on Send while loadInlineMessage is pending.
    act(() => {
      sendButton().click();
      sendButton().click();
    });
    const actualCodec = await import("../../lib/inline-message");
    await act(async () => {
      resolveCodec(actualCodec);
      await Promise.resolve();
      await Promise.resolve();
    });

    expect(onSend).toHaveBeenCalledTimes(1);
  });
});
