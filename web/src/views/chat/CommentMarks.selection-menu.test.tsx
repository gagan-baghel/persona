// @vitest-environment jsdom
// Settings › Labs "Menu for selected words" (#31799): a right click on the words the floating bar is open for opens
// Persona's menu over them instead of the browser's, only while the trial is on.
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { setQuotes } from "../../lib/drafts";
import { SELECTION_MENU_LAB_KEY as LABS_PAGE_KEY } from "../../lib/labs-selection-menu";
import { ChatActionsContext, type ChatActions } from "./chat-actions";
import * as overlay from "./CommentBarOverlay";
import { CommentMarks, SELECTION_MENU_LAB_KEY } from "./CommentMarks";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const draftKey = "selection-menu";
const WORDS = { left: 10, top: 20, right: 60, bottom: 36 };
const ON = { x: 30, y: 28 };
const BESIDE = { x: 300, y: 300 };

let origGetClientRects: typeof Range.prototype.getClientRects;
let origResizeObserver: PropertyDescriptor | undefined;
const mounted: { root: Root; host: HTMLDivElement }[] = [];

function Pane({ text, actions }: { text: string; actions?: Partial<ChatActions> }) {
  const scroller = useRef<HTMLDivElement | null>(null);
  const chat: ChatActions = { draftKey, title: "Chat", canCompose: true, speaker: "Assistant", images: () => [], ...actions };
  return (
    <ChatActionsContext.Provider value={chat}>
      <div ref={scroller}>
        <div data-items="reply#0"><p>{text}</p><p>Second paragraph.</p></div>
        <CommentMarks scroller={scroller} />
      </div>
    </ChatActionsContext.Provider>
  );
}

async function selectWords(text = "Read this exact passage.", from = 5, to = 15) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  mounted.push({ root, host });
  act(() => root.render(<Pane text={text} />));
  const scroller = host.firstElementChild as HTMLElement;
  scroller.getBoundingClientRect = () => new DOMRect(0, 0, 600, 500);
  const words = scroller.querySelector("p")!;
  const range = document.createRange();
  range.setStart(words.firstChild!, from);
  range.setEnd(words.firstChild!, to);
  await act(async () => {
    const selection = document.getSelection()!;
    selection.removeAllRanges();
    selection.addRange(range);
    document.dispatchEvent(new Event("selectionchange"));
    await new Promise(requestAnimationFrame);
  });
  return { scroller, words, range };
}

/** A right click: the button goes down (a Mac may select a word under it in between), then the menu is asked for. */
async function rightClick(target: Element, at: { x: number; y: number }, init: MouseEventInit = {}, between?: () => void) {
  target.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, button: 2, clientX: at.x, clientY: at.y, ...init }));
  between?.();
  const event = new MouseEvent("contextmenu", { bubbles: true, cancelable: true, button: 2, clientX: at.x, clientY: at.y, ...init });
  await act(async () => {
    target.dispatchEvent(event);
    await new Promise(requestAnimationFrame);
  });
  return event;
}

const menuRows = () => [...document.querySelectorAll('[role="menu"] [role^="menuitem"]')].map((row) => row.querySelector(".flex-1")?.textContent);
const bar = () => document.querySelector<HTMLElement>("[data-comment-bar]");

beforeAll(async () => {
  await initI18n("en");
  await overlay.preloadCommentBar();
});

beforeEach(() => {
  origGetClientRects = Range.prototype.getClientRects;
  origResizeObserver = Object.getOwnPropertyDescriptor(globalThis, "ResizeObserver");
  Range.prototype.getClientRects = function rects() {
    return [new DOMRect(WORDS.left, WORDS.top, WORDS.right - WORDS.left, WORDS.bottom - WORDS.top)] as unknown as DOMRectList;
  };
  Object.defineProperty(globalThis, "ResizeObserver", {
    configurable: true, writable: true,
    value: class { observe() {} unobserve() {} disconnect() {} },
  });
  Object.defineProperty(window, "innerWidth", { value: 1280, configurable: true });
  Object.defineProperty(window, "innerHeight", { value: 800, configurable: true });
  window.matchMedia = vi.fn().mockImplementation((query: string) => ({
    matches: query === "(any-pointer: fine)", media: query, addEventListener: () => {}, removeEventListener: () => {},
    addListener: () => {}, removeListener: () => {}, dispatchEvent: () => false,
  }));
});

afterEach(() => {
  while (mounted.length) {
    const { root, host } = mounted.pop()!;
    act(() => root.unmount());
    host.remove();
  }
  document.getSelection()?.removeAllRanges();
  setQuotes(draftKey, []);
  localStorage.clear();
  Range.prototype.getClientRects = origGetClientRects;
  if (origResizeObserver) Object.defineProperty(globalThis, "ResizeObserver", origResizeObserver);
  else Reflect.deleteProperty(globalThis, "ResizeObserver");
  Reflect.deleteProperty(window, "personaDesktop");
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

it("reads the key the Labs page writes", () => {
  expect(SELECTION_MENU_LAB_KEY).toBe(LABS_PAGE_KEY);
});

describe("with the trial off (the default)", () => {
  it("leaves the browser its own menu over the words", async () => {
    const { words } = await selectWords();
    const message = vi.fn();
    words.addEventListener("contextmenu", message);
    const event = await rightClick(words, ON);
    expect(event.defaultPrevented).toBe(false);
    expect(message).toHaveBeenCalledTimes(1);
    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(bar()?.hasAttribute("data-menu-open")).toBe(false);
  });
});

describe("with the trial on", () => {
  beforeEach(() => localStorage.setItem(SELECTION_MENU_LAB_KEY, "1"));

  it("opens the menu over the words, the bar steps aside, and the message's own menu never hears the click", async () => {
    const { words } = await selectWords();
    const message = vi.fn();
    words.addEventListener("contextmenu", message);
    const event = await rightClick(words, ON);
    expect(event.defaultPrevented).toBe(true);
    expect(message).not.toHaveBeenCalled();
    expect(menuRows()).toEqual([t("chat-messageactions.copy"), t("chat-comments.add_comment")]);
    expect(document.querySelector('[role="menu"]')?.textContent).toContain("this exact");
    expect(bar()?.getAttribute("data-menu-open")).toBe("true");
    expect(bar()?.getAttribute("aria-hidden")).toBe("true");
    expect(document.getSelection()!.toString()).toBe("this exact");
  });

  it("keeps the browser's menu for Shift + right click, except in the desktop app, which has none", async () => {
    const { words } = await selectWords();
    expect((await rightClick(words, ON, { shiftKey: true })).defaultPrevented).toBe(false);
    expect(document.querySelector('[role="menu"]')).toBeNull();
    (window as { personaDesktop?: unknown }).personaDesktop = { platform: "darwin" };
    expect((await rightClick(words, ON, { shiftKey: true })).defaultPrevented).toBe(true);
    expect(menuRows()).toContain(t("chat-comments.add_comment"));
  });

  it("is not for a right click beside the words", async () => {
    const { words } = await selectWords();
    expect((await rightClick(words, BESIDE)).defaultPrevented).toBe(false);
    expect(document.querySelector('[role="menu"]')).toBeNull();
  });

  it("goes by the words selected as the button went down, not the word a Mac selects under it", async () => {
    const { words, range } = await selectWords();
    const event = await rightClick(words, ON, {}, () => {
      const word = document.createRange();
      word.setStart(words.firstChild!, 0);
      word.setEnd(words.firstChild!, 4);
      document.getSelection()!.removeAllRanges();
      document.getSelection()!.addRange(word);
    });
    expect(event.defaultPrevented).toBe(true);
    expect(document.getSelection()!.toString()).toBe(range.toString());
  });

  it("is not for a right click with nothing selected, even once a Mac selected the word under it", async () => {
    const { words } = await selectWords();
    await act(async () => {
      document.getSelection()!.removeAllRanges();
      document.dispatchEvent(new Event("selectionchange"));
      await new Promise(requestAnimationFrame);
    });
    expect(bar()).toBeNull();
    const event = await rightClick(words, ON, {}, () => {
      const word = document.createRange();
      word.setStart(words.firstChild!, 0);
      word.setEnd(words.firstChild!, 4);
      document.getSelection()!.addRange(word);
    });
    expect(event.defaultPrevented).toBe(false);
  });

  it("opens from Shift+F10 under the end of the words, the first row ready for the keys", async () => {
    await selectWords();
    await act(async () => {
      document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "F10", shiftKey: true, bubbles: true, cancelable: true }));
      await new Promise(requestAnimationFrame);
    });
    expect(menuRows()).toEqual([t("chat-messageactions.copy"), t("chat-comments.add_comment")]);
  });

  it("Add comment brings the bar back with its note focused; Esc brings it back as it was", async () => {
    const { words } = await selectWords();
    await rightClick(words, ON);
    await act(async () => {
      document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
      await new Promise(requestAnimationFrame);
    });
    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(bar()?.hasAttribute("data-menu-open")).toBe(false);
    await rightClick(words, ON);
    const add = [...document.querySelectorAll<HTMLElement>('[role="menu"] [role^="menuitem"]')].find((row) => row.textContent?.includes(t("chat-comments.add_comment")))!;
    await act(async () => {
      add.click();
      await new Promise(requestAnimationFrame);
      await new Promise(requestAnimationFrame);
    });
    expect(document.querySelector('[role="menu"]')).toBeNull();
    expect(bar()?.hasAttribute("data-menu-open")).toBe(false);
    expect(document.activeElement).toBe(document.querySelector("[data-comment-bar] textarea"));
  });

  it("over the words of a note being written: only what keeps the note, and the note stays", async () => {
    const { words } = await selectWords();
    const field = document.querySelector<HTMLTextAreaElement>("[data-comment-bar] textarea")!;
    await act(async () => {
      field.focus();
      document.getSelection()!.removeAllRanges();
      const setValue = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!;
      setValue.call(field, "Is this the phone score?");
      field.dispatchEvent(new Event("input", { bubbles: true }));
      await new Promise(requestAnimationFrame);
    });
    const event = await rightClick(words, ON);
    expect(event.defaultPrevented).toBe(true);
    expect(menuRows()).toEqual([t("chat-comments.add_comment")]);
    expect(document.querySelector<HTMLTextAreaElement>("[data-comment-bar] textarea")?.value).toBe("Is this the phone score?");
  });
});
