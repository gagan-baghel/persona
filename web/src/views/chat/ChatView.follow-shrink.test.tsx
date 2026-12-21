// @vitest-environment jsdom
// Regression: a reader pinned to the end stays pinned when the content shrinks under them. A press on the view itself
// (its scroll bar, the side margin) often gets no release event (a scroll bar press, pointercancel, a release outside
// the window), so `dragging` stayed set; the browser clamping the offset when the content got shorter (a work group
// folding, the live line ending) then read as a scroll bar drag up and ended following, and the next message left the
// view where it was: the reader had to press "back to bottom". The size observer runs in the frame the content
// shrank, before that clamped scroll event is dispatched, as browsers order them.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({ matches: q.includes("pointer: fine"), addEventListener() {}, removeEventListener() {} });
  const observers: Array<(entries: ResizeObserverEntry[]) => void> = [];
  g.__resizeObservers = observers;
  g.ResizeObserver = class {
    constructor(cb: (entries: ResizeObserverEntry[]) => void) { observers.push(cb); }
    observe() {} unobserve() {} disconnect() {}
  };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});
vi.mock("../shell/chat/Composer", async (importOriginal) => ({ ...await importOriginal<typeof import("../shell/chat/Composer")>(), Composer: () => null }));
const transcript = vi.hoisted(() => ({
  items: [] as Item[],
  history: "" as string | undefined,
  replaceEpoch: 0,
  replacing: false,
  loading: false,
  error: "",
  hasMore: true,
  loadingEarlier: false,
  earlierPage: undefined as symbol | undefined,
  streaming: "",
  streamEnded: false,
  loadEarlier: (() => Promise.resolve(undefined)) as () => Promise<symbol | undefined>,
}));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("./NavRail", async (importOriginal) => ({
  ...await importOriginal<typeof import("./NavRail")>(),
  NavRail: () => null,
}));
vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));
vi.mock("./InboxBack", () => ({ InboxBack: () => null }));

import { applyCompleteSessions, reset } from "../../lib/store";
const { ChatView } = await import("../shell/chat/ChatView");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

/** The size observers' callbacks, as the browser runs them after layout in the frame the content changed size. */
const sizesChanged = () => {
  for (const cb of (globalThis as unknown as { __resizeObservers: Array<(entries: ResizeObserverEntry[]) => void> }).__resizeObservers) cb([]);
};

let host: HTMLDivElement;
let root: Root;
let size = { scrollHeight: 0, clientHeight: 0 };
let top = 0;

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(new Response("{}", { status: 200 }))));
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(() => size.scrollHeight);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(() => size.clientHeight);
  top = 0;
  vi.spyOn(HTMLElement.prototype, "scrollTop", "get").mockImplementation(() => top);
  vi.spyOn(HTMLElement.prototype, "scrollTop", "set").mockImplementation((v: number) => {
    top = Math.max(0, Math.min(v, Math.max(0, size.scrollHeight - size.clientHeight)));
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => {
    for (let i = 0; i < 4; i++) await Promise.resolve();
    root.unmount();
  });
  host.remove();
  reset();
  vi.restoreAllMocks();
  vi.clearAllTimers();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  await Promise.resolve();
});

const row = { machine_id: "mac", session_id: "s1", title: "s1", cwd: "/code", status: "idle", state: "idle" } as Session;

const currentItems: Item[] = [
  { id: "u2#0", seq: 20, ts: "2026-11-21T08:02:00Z", role: "user", kind: "text", text: "current turn" },
  { id: "a2#0", seq: 21, ts: "2026-11-21T08:02:10Z", role: "assistant", kind: "text", text: "current reply" },
];

describe("ChatView stays at the end while content shrinks", () => {
  const render = () => act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
  const openAtEnd = () => {
    size = { scrollHeight: 2000, clientHeight: 800 };
    Object.assign(transcript, {
      items: [], history: "h1", replaceEpoch: 0, replacing: false, loading: true, hasMore: false,
      loadingEarlier: false, earlierPage: undefined, streaming: "", streamEnded: false, loadEarlier: () => Promise.resolve(undefined),
    });
    act(() => applyCompleteSessions([row]));
    render();
    Object.assign(transcript, { items: currentItems, loading: false });
    render();
    const scroller = host.querySelector<HTMLElement>("[data-chat-scroll]")!;
    expect(scroller.scrollTop).toBe(1200);
    act(() => scroller.dispatchEvent(new Event("scroll"))); // the browser's event for the pin itself
    return scroller;
  };

  it.each(["pointercancel", "no release event"])("keeps following after a press on the view that never released (%s) and a clamped scroll", (how) => {
    const scroller = openAtEnd();
    act(() => { scroller.dispatchEvent(new Event("pointerdown", { bubbles: true })); });
    if (how === "pointercancel") act(() => { scroller.dispatchEvent(new Event("pointercancel", { bubbles: true })); });

    // Content gets shorter (a work block folds, the live line ends): the browser clamps scrollTop to the new end, the
    // size observer runs in that frame, and the clamp's scroll event comes after it.
    size = { scrollHeight: 1700, clientHeight: 800 };
    scroller.scrollTop = 900;
    act(() => sizesChanged());
    act(() => scroller.dispatchEvent(new Event("scroll")));

    // New content arrives: the view is still following and moves with it.
    size = { scrollHeight: 2500, clientHeight: 800 };
    Object.assign(transcript, { items: [...currentItems, { id: "a3#0", seq: 22, ts: "2026-11-21T08:03:00Z", role: "assistant", kind: "text", text: "newer" } as Item] });
    render();
    expect(scroller.scrollTop).toBe(1700);
  });

  it("still leaves the end when the scroll bar is really dragged up", () => {
    const scroller = openAtEnd();
    act(() => { scroller.dispatchEvent(new Event("pointerdown", { bubbles: true })); });
    scroller.scrollTop = 900;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    size = { scrollHeight: 2500, clientHeight: 800 };
    Object.assign(transcript, { items: [...currentItems, { id: "a3#0", seq: 22, ts: "2026-11-21T08:03:00Z", role: "assistant", kind: "text", text: "newer" } as Item] });
    render();
    expect(scroller.scrollTop).toBe(900);
  });

  it("keeps the ended reply mounted when the session needs input before its item arrives", async () => {
    const scroller = openAtEnd();
    Object.assign(transcript, { items: [currentItems[0]], streaming: "Reply awaiting its saved item." });
    await act(async () => applyCompleteSessions([{ ...row, state: "working" }]));
    const preview = scroller.querySelector("[data-answer]");
    expect(preview?.textContent).toContain(transcript.streaming);

    await act(async () => applyCompleteSessions([{ ...row, state: "needs_you" }]));
    expect(scroller.querySelector("[data-answer]")).toBe(preview);
    expect(preview?.textContent).toContain(transcript.streaming);

    transcript.streamEnded = true;
    render();
    expect(scroller.querySelector("[data-answer]")).toBe(preview);
    expect(scroller.querySelector("[data-jump-pill]")).toBeNull();
  });

  it("pins before resize delivery when the end marker changes the reply layout", async () => {
    const scroller = openAtEnd();
    Object.assign(transcript, { items: [currentItems[0]], streaming: "The last streamed paragraph." });
    await act(async () => applyCompleteSessions([{ ...row, state: "working" }]));
    expect(scroller.querySelector("[data-answer]")?.textContent).toContain(transcript.streaming);

    // The end marker changes the reply layout without a new item or new words.
    size.scrollHeight += 120;
    transcript.streamEnded = true;
    render();
    expect(scroller.scrollTop).toBe(1320);
    expect(scroller.querySelector("[data-jump-pill]")).toBeNull();
  });

  it("anchors the visible paragraph when work shrinks inside its exchange", async () => {
    const scroller = openAtEnd();
    Object.assign(transcript, { items: [currentItems[0]], streaming: "First paragraph.\n\nReading paragraph.\n\nLast paragraph." });
    const { loadMarkdown } = await import("../../ui/MarkdownOnDemand");
    await loadMarkdown();
    await act(async () => applyCompleteSessions([{ ...row, state: "working" }]));

    let workHeight = 360;
    const paragraph = () => [...scroller.querySelectorAll("[data-answer] p")].find((p) => p.textContent === "Reading paragraph.");
    expect(paragraph()).toBeTruthy();
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this === scroller) return new DOMRect(0, 0, 800, size.clientHeight);
      if (this.matches("[data-segment]")) return new DOMRect(0, 400 - top, 800, 1600);
      if (this.matches("[data-answer] p")) {
        const index = [...scroller.querySelectorAll("[data-answer] p")].indexOf(this);
        return new DOMRect(0, 400 + workHeight + index * 280 - top, 800, 40);
      }
      return new DOMRect();
    });
    act(() => {
      scroller.dispatchEvent(new WheelEvent("wheel", { deltaY: -200, bubbles: true }));
      scroller.scrollTop = 1000;
      scroller.dispatchEvent(new Event("scroll"));
    });
    const before = paragraph()!.getBoundingClientRect().top;
    expect(before).toBe(40);

    workHeight -= 240;
    size.scrollHeight -= 240;
    // Chromium clamps the old scroll position before the layout effect or observer can compensate it.
    scroller.scrollTop = scroller.scrollTop;
    expect(scroller.scrollTop).toBe(960);
    transcript.streamEnded = true;
    render();
    expect(paragraph()!.getBoundingClientRect().top).toBe(before);

    // Geometry can also change asynchronously when rich content finishes loading above the paragraph.
    workHeight += 30;
    size.scrollHeight += 30;
    act(() => sizesChanged());
    expect(paragraph()!.getBoundingClientRect().top).toBe(before);
  });
});
