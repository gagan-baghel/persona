// @vitest-environment jsdom
// Regression tests for ChatView scroll-anchor preservation and loadEarlierNearTop re-entry guards:
// - Does not re-trigger loadEarlier or drop the scroll anchor before a deferred earlierPage transition commits.
// - Compensates scrollTop once prepended items + earlierPage commit together, preventing cascading upward paging.
// - Guards loadEarlierNearTop while loading, replacing, or actively folding/unfolding a disclosure card,
//   while keeping manual upward scrolling responsive.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({ matches: q.includes("pointer: fine"), addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});
vi.mock("../shell/chat/Composer", async (importOriginal) => ({ ...await importOriginal<typeof import("../shell/chat/Composer")>(), Composer: () => null }));
const transcript = vi.hoisted(() => ({
  items: [] as Item[],
  history: "" as string | undefined,
  replaceEpoch: 0,
  replacing: false,
  loading: false,
  firstRead: false,
  error: "",
  hasMore: true,
  loadingEarlier: false,
  earlierPage: undefined as symbol | undefined,
  streaming: "",
  loadEarlier: (() => Promise.resolve(undefined)) as () => Promise<symbol | undefined>,
}));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("./NavRail", async (importOriginal) => ({
  ...await importOriginal<typeof import("./NavRail")>(),
  NavRail: () => null,
}));
vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

import { openFirstScreenGate, openFirstScreenGateForRoute } from "../../lib/first-screen-gate";
import { resetRoster, setRoster } from "../../lib/managers";
import { applyCompleteSessions, getState, reset } from "../../lib/store";
const { ChatView } = await import("../shell/chat/ChatView");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let size = { scrollHeight: 0, clientHeight: 0 };
let top = 0;

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  transcript.firstRead = false;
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

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  vi.restoreAllMocks();
  vi.clearAllTimers();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const row = { machine_id: "mac", session_id: "s1", title: "s1", cwd: "/code", status: "idle", state: "idle" } as Session;

const currentItems: Item[] = [
  { id: "u2#0", seq: 20, ts: "2026-11-21T08:02:00Z", role: "user", kind: "text", text: "current turn" },
  { id: "a2#0", seq: 21, ts: "2026-11-21T08:02:10Z", role: "assistant", kind: "text", text: "current reply" },
];

const olderItems: Item[] = [
  { id: "u1#0", seq: 10, ts: "2026-11-21T08:01:00Z", role: "user", kind: "text", text: "older turn" },
  { id: "a1#0", seq: 11, ts: "2026-11-21T08:01:10Z", role: "assistant", kind: "text", text: "older reply" },
];

describe("ChatView scroll anchor and loadEarlierNearTop guards", () => {
  it("inserts a backfilled card between the first two turns without moving the reading row", async () => {
    const sid = "feed-anchor";
    openFirstScreenGateForRoute({ name: "persona" });
    getState().assistant = { machine_id: "mac", main: sid, conversations: [] };
    applyCompleteSessions([{ ...row, session_id: sid, assistant: true }]);
    setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Assistant", online: true, feed_tail: true }] });
    Object.assign(transcript, { items: [...olderItems, ...currentItems], firstRead: true, hasMore: true, history: "h1" });
    const notice = { id: "delayed-card", conversation: sid, kind: "notice", at: "2026-11-21T08:01:30Z", body: { text: "An earlier feed card" } };
    let release!: (response: Response) => void;
    const queries: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      const url = new URL(input, "http://localhost");
      if (!url.pathname.endsWith("/feed")) return Response.json({});
      const tail = url.searchParams.get("tail");
      const older = url.searchParams.get("older_cursor");
      queries.push(tail ? `?tail=${tail}` : older ? `?older_cursor=${older}` : url.search);
      if (tail) return Response.json({
        items: [{ ...notice, id: "tail", at: "2026-11-21T08:02:20Z", body: {} }],
        watermark: "2026-11-21T08:02:30Z", older_cursor: "history",
      });
      return new Promise<Response>((resolve) => { release = resolve; });
    }));
    size = { scrollHeight: 2000, clientHeight: 800 };
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const sc = this.closest("[data-chat-scroll]");
      if (this === sc) return new DOMRect(0, 0, 800, size.clientHeight);
      const rows = [...(sc?.querySelectorAll('[data-line], [data-testid="feed-notice"]') ?? [])]
        .map((line) => line.matches("[data-line]") ? line.firstElementChild : line);
      const index = rows.indexOf(this);
      return index < 0 ? new DOMRect() : new DOMRect(0, 400 + index * 600 - top, 800, 600);
    });
    await act(async () => root.render(<ChatView mid="mac" sid={sid} assistant inPage />));
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(queries).toEqual(["?tail=40"]);
    const sc = host.querySelector<HTMLElement>("[data-chat-scroll]")!;
    expect(sc.textContent).toContain("older turn");
    expect(sc.textContent).toContain("current turn");
    expect(sc.textContent).not.toContain(notice.body.text);
    await act(async () => {
      openFirstScreenGate();
      await vi.dynamicImportSettled();
    });
    expect(queries).toEqual(["?tail=40", "?older_cursor=history"]);

    const offset = () => [...sc.querySelectorAll("[data-line]")]
      .find((line) => line.textContent?.includes("current turn"))!.firstElementChild!.getBoundingClientRect().top;
    act(() => {
      sc.dispatchEvent(new WheelEvent("wheel", { deltaY: -200, bubbles: true }));
      sc.scrollTop = 1100;
      sc.dispatchEvent(new Event("scroll"));
    });
    const before = offset();
    expect(before).toBe(-100);
    size.scrollHeight += 600;
    await act(async () => release(Response.json({ items: [notice] })));
    expect(sc.querySelector('[data-testid="feed-notice"]')?.textContent).toBe(notice.body.text);
    expect(offset()).toBe(before);
    expect(sc.scrollTop).toBe(1700);
  });

  it("keeps the visible turn through consecutive inserts above it with the same history front", () => {
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const scroller = this.closest("[data-chat-scroll]");
      if (this === scroller) return new DOMRect(0, 0, 800, size.clientHeight);
      const rows = [...(scroller?.querySelectorAll("[data-line]") ?? [])].map((line) => line.firstElementChild);
      const index = rows.indexOf(this);
      return index < 0 ? new DOMRect() : new DOMRect(0, 400 + index * 600 - top, 800, 900);
    });
    size = { scrollHeight: 2000, clientHeight: 800 };
    Object.assign(transcript, { items: currentItems, history: "h1", hasMore: false, loading: false, replacing: false });
    act(() => applyCompleteSessions([row]));
    const draw = () => act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    draw();
    const scroller = host.querySelector<HTMLElement>("[data-chat-scroll]")!;
    const offset = () => [...scroller.querySelectorAll("[data-line]")]
      .find((line) => line.textContent?.includes("current turn"))!.firstElementChild!.getBoundingClientRect().top;
    act(() => {
      scroller.dispatchEvent(new WheelEvent("wheel", { deltaY: -200, bubbles: true }));
      scroller.scrollTop = 1000;
      scroller.dispatchEvent(new Event("scroll"));
    });
    expect(offset()).toBe(-600);

    const firstChunk: Item = { ...olderItems[0], id: "first#0", seq: 1, text: "First frame" };
    size.scrollHeight += 600;
    transcript.items = [firstChunk, ...currentItems];
    draw();
    expect(scroller.scrollTop).toBe(1600);
    expect(offset()).toBe(-600);

    // The wire's next frame sits between seq 1 and the turn on screen. The first seq stays 1.
    size.scrollHeight += 600;
    transcript.items = [firstChunk, ...olderItems, ...currentItems];
    draw();
    expect(scroller.scrollTop).toBe(2200);
    expect(offset()).toBe(-600);

    size.scrollHeight += 600;
    transcript.items = [...transcript.items, { ...currentItems[0], id: "next#0", seq: 30, text: "New turn below" }];
    draw();
    expect(scroller.scrollTop).toBe(2200);
    expect(offset()).toBe(-600);

    // An out-of-order insert above, paired with removal below, leaves the total height unchanged.
    transcript.items = [firstChunk, { ...firstChunk, id: "late#0", seq: 5, text: "Late frame" }, ...olderItems, ...currentItems];
    draw();
    expect(scroller.scrollTop).toBe(2800);
    expect(offset()).toBe(-600);
  });

  it("preserves scroll anchor across a deferred earlierPage commit and prevents cascading loads", async () => {
    size = { scrollHeight: 2000, clientHeight: 800 };
    const pageToken = Symbol("earlier-page");
    let resolveLoad!: (p: symbol | undefined) => void;
    const loadEarlier = vi.fn(() => new Promise<symbol | undefined>((resolve) => { resolveLoad = resolve; }));

    // Initial mount loading -> first items settle (clears first.current just like a live load).
    Object.assign(transcript, {
      items: [],
      history: "h1",
      replaceEpoch: 0,
      replacing: false,
      loading: true,
      hasMore: true,
      loadingEarlier: false,
      earlierPage: undefined,
      streaming: "",
      loadEarlier,
    });
    act(() => applyCompleteSessions([row]));
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    Object.assign(transcript, { items: currentItems, loading: false });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));

    const scroller = host.querySelector<HTMLElement>("[data-chat-scroll]")!;
    expect(scroller.scrollTop).toBe(1200);

    // User scrolls up near the top (< 300px) to trigger one older-page load.
    act(() => { scroller.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true })); });
    scroller.scrollTop = 50;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).toHaveBeenCalledTimes(1);

    // Simulate HTTP completing (loadingEarlier flips false and returns pageToken),
    // while startTransition has NOT yet committed items or earlierPage.
    Object.assign(transcript, { loadingEarlier: true });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    await act(async () => { resolveLoad(pageToken); });
    Object.assign(transcript, { loadingEarlier: false });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));

    // Must NOT re-enter loadEarlier while the returned page is awaiting DOM commit.
    expect(loadEarlier).toHaveBeenCalledTimes(1);

    // Now the transition commits both prepended items and earlierPage together, growing scrollHeight by +2000px.
    size = { scrollHeight: 4000, clientHeight: 800 };
    Object.assign(transcript, {
      items: [...olderItems, ...currentItems],
      earlierPage: pageToken,
      hasMore: true,
    });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));

    // Scroll anchor must compensate by +2000px (50 -> 2050), keeping scrollTop well above 300 with no cascade.
    expect(scroller.scrollTop).toBe(2050);
    expect(loadEarlier).toHaveBeenCalledTimes(1);
  });

  it("blocks loadEarlierNearTop while replacing or collapsing a disclosure card, then allows manual upward scroll", async () => {
    size = { scrollHeight: 1600, clientHeight: 800 };
    const loadEarlier = vi.fn(() => Promise.resolve(undefined));
    Object.assign(transcript, {
      items: [],
      history: "h1",
      replaceEpoch: 0,
      replacing: false,
      loading: true,
      hasMore: true,
      loadingEarlier: false,
      earlierPage: undefined,
      streaming: "",
      loadEarlier,
    });
    act(() => applyCompleteSessions([row]));
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    Object.assign(transcript, { items: currentItems, loading: false, replacing: true });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));

    const scroller = host.querySelector<HTMLElement>("[data-chat-scroll]")!;

    // While replacing is true, scrolling near top must not fire loadEarlier.
    act(() => { scroller.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true })); });
    scroller.scrollTop = 40;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).not.toHaveBeenCalled();

    // Finish replacing with scrollTop > 300, then click a disclosure button inside the scroller
    // and shrink scrollHeight so scrollTop clamps < 300.
    Object.assign(transcript, { replacing: false });
    scroller.scrollTop = 600;
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    expect(loadEarlier).not.toHaveBeenCalled();

    const btn = document.createElement("button");
    btn.setAttribute("aria-expanded", "true");
    scroller.append(btn);
    act(() => { btn.dispatchEvent(new MouseEvent("click", { bubbles: true })); });

    size = { scrollHeight: 900, clientHeight: 800 };
    scroller.scrollTop = 80;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).not.toHaveBeenCalled();

    // Once the reader manually scrolls up with the wheel, the disclosure anchor drops and loadEarlier works normally.
    act(() => { scroller.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true })); });
    scroller.scrollTop = 40;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).toHaveBeenCalledTimes(1);
  });
  it("retains before.current across initial history resolution and intervening prepends until projectedLivePage commits", async () => {
    size = { scrollHeight: 2000, clientHeight: 800 };
    const pageToken = Symbol("deferred-large-page");
    let resolveLoad!: (p: symbol | undefined) => void;
    const loadEarlier = vi.fn(() => new Promise<symbol | undefined>((resolve) => { resolveLoad = resolve; }));

    // Open with empty history ("") as occurs when rendering cached items before the first history ID arrives.
    Object.assign(transcript, {
      items: [],
      history: "",
      replaceEpoch: 0,
      replacing: false,
      loading: true,
      hasMore: true,
      loadingEarlier: false,
      earlierPage: undefined,
      streaming: "",
      loadEarlier,
    });
    act(() => applyCompleteSessions([row]));
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    Object.assign(transcript, { items: currentItems, loading: false });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));

    const scroller = host.querySelector<HTMLElement>("[data-chat-scroll]")!;
    act(() => { scroller.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true })); });
    scroller.scrollTop = 60;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).toHaveBeenCalledTimes(1);

    // HTTP resolves returning pageToken while startTransition has not committed projectedLivePage yet.
    Object.assign(transcript, { loadingEarlier: true });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    await act(async () => { resolveLoad(pageToken); });
    Object.assign(transcript, { loadingEarlier: false });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));

    // 1) Initial history ID resolves ("" -> "h1") before the transition commits: must NOT drop before.current.
    Object.assign(transcript, { history: "h1" });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    expect(loadEarlier).toHaveBeenCalledTimes(1);

    // 2) An intervening prepend (e.g. gap fill / fold expansion at seq 19) lands before pageToken commits:
    // must offset +100px (60 -> 160) AND keep before.current alive for pageToken instead of clearing it.
    size = { scrollHeight: 2100, clientHeight: 800 };
    const intermediateItem: Item = { id: "mid#0", seq: 19, ts: "2026-11-21T08:01:50Z", role: "assistant", kind: "text", text: "gap fill" };
    Object.assign(transcript, { items: [intermediateItem, ...currentItems] });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    expect(scroller.scrollTop).toBe(160);
    expect(loadEarlier).toHaveBeenCalledTimes(1);

    // 3) Finally, the deferred startTransition commits olderItems + pageToken (+1800px height):
    // must compensate from the updated baseline (160 + 1800 = 1960) with no cascading loadEarlier.
    size = { scrollHeight: 3900, clientHeight: 800 };
    Object.assign(transcript, {
      items: [...olderItems, intermediateItem, ...currentItems],
      earlierPage: pageToken,
      hasMore: true,
    });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    expect(scroller.scrollTop).toBe(1960);
    expect(loadEarlier).toHaveBeenCalledTimes(1);
  });

  it("pins to the bottom when a non-scrollable collapse triggers automatic loadEarlierNearTop and ignores clamped scroll after rewrite", async () => {
    size = { scrollHeight: 1600, clientHeight: 800 };
    const pageToken = Symbol("auto-fill-page");
    let resolveLoad!: (p: symbol | undefined) => void;
    const loadEarlier = vi.fn(() => new Promise<symbol | undefined>((resolve) => { resolveLoad = resolve; }));

    Object.assign(transcript, {
      items: [],
      history: "h1",
      replaceEpoch: 0,
      replacing: false,
      loading: true,
      hasMore: true,
      loadingEarlier: false,
      earlierPage: undefined,
      streaming: "",
      loadEarlier,
    });
    act(() => applyCompleteSessions([row]));
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    Object.assign(transcript, { items: currentItems, loading: false });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));

    const scroller = host.querySelector<HTMLElement>("[data-chat-scroll]")!;
    // Reader leaves the bottom while the view is tall.
    act(() => { scroller.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true })); });
    scroller.scrollTop = 450;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).not.toHaveBeenCalled();

    // Content collapses so scrollHeight <= clientHeight (browser clamps scrollTop to 0 without an upward user scroll).
    size = { scrollHeight: 400, clientHeight: 800 };
    scroller.scrollTop = 0;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).toHaveBeenCalledTimes(1);

    // Older page commits (+2000px): because the auto-load ran on a non-scrollable view, it must land
    // pinned at the bottom (2400 - 800 = 1600), not stranded at the top (0).
    await act(async () => { resolveLoad(pageToken); });
    size = { scrollHeight: 2400, clientHeight: 800 };
    Object.assign(transcript, {
      items: [...olderItems, ...currentItems],
      earlierPage: pageToken,
      hasMore: true,
    });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    expect(scroller.scrollTop).toBe(1600);
    expect(loadEarlier).toHaveBeenCalledTimes(1);

    // After a history rewrite shrinks content to non-scrollable, a browser-clamped scroll event (delta < 0)
    // must NOT clear suppressAutoEarlier or trigger a cascade.
    size = { scrollHeight: 350, clientHeight: 800 };
    Object.assign(transcript, {
      items: currentItems,
      history: "h2",
      replaceEpoch: 1,
      earlierPage: undefined,
      hasMore: true,
    });
    act(() => root.render(<ChatView mid="mac" sid="s1" inPage />));
    scroller.scrollTop = 0;
    act(() => scroller.dispatchEvent(new Event("scroll")));
    expect(loadEarlier).toHaveBeenCalledTimes(1);
  });
});
