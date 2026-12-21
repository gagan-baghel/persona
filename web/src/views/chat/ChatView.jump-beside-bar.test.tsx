// @vitest-environment jsdom
// Jump to bottom comes and goes as the reader scrolls; beside the run's status bar it floats over the chat's bottom and
// never joins the bar's row, so the bar keeps its place and width while the reader scrolls, wide or narrow (#24239).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, Session } from "../../lib/types";
import { initI18n } from "../../i18n";

await initI18n("zh-Hans");

const media = vi.hoisted(() => {
  const state = new Map<string, { matches: boolean; listeners: Set<() => void> }>();
  const entry = (q: string) => {
    let e = state.get(q);
    if (!e) state.set(q, (e = { matches: false, listeners: new Set() }));
    return e;
  };
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({
    get matches() {
      return entry(q).matches;
    },
    media: q,
    addEventListener: (_: string, l: () => void) => entry(q).listeners.add(l),
    removeEventListener: (_: string, l: () => void) => entry(q).listeners.delete(l),
  });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
  return {
    set(q: string, matches: boolean) {
      const e = entry(q);
      e.matches = matches;
      e.listeners.forEach((l) => l());
    },
  };
});

const captured = vi.hoisted(() => ({
  session: { machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "working", state: "working", state_since: "2026-11-13T01:00:01Z" } as Session,
}));
const transcript = vi.hoisted(() => ({ items: [] as Item[], loading: false, error: "", hasMore: false, streaming: "" }));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/store", async (importOriginal) => {
  const store = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...store,
    getSession: () => captured.session,
    useStore: <T,>(select: (s: ReturnType<typeof store.getState>) => T) =>
      select({ ...store.getState(), conn: "online", sessions: { hub: [captured.session] } }),
  };
});
vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../../lib/router", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/router")>(), useRoute: () => ({ name: "session", mid: "hub", id: "c1" }) }));

const { ChatView } = await import("../shell/chat/ChatView");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const WIDE = "(min-width: 640px)";
let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  // the dock's bar suspends while its module loads
  await act(() => vi.dynamicImportSettled());
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const bar = () => host.querySelector<HTMLElement>("[data-running-status]");
/** The element on the dock's first row that holds the bar, and that row. */
const barSlot = () => {
  let el = bar();
  while (el && el.parentElement?.parentElement?.hasAttribute("data-chat-dock-above") === false) el = el.parentElement;
  return el;
};
const jump = () => host.querySelector<HTMLElement>("[data-jump-pill]");

async function scrollAway() {
  const sc = host.querySelector<HTMLElement>("[data-chat-scroll]")!;
  Object.defineProperty(sc, "scrollHeight", { configurable: true, value: 3000 });
  Object.defineProperty(sc, "clientHeight", { configurable: true, value: 500 });
  await act(async () => sc.dispatchEvent(new WheelEvent("wheel", { deltaY: -120, bubbles: true })));
  await flush();
}

beforeEach(() => {
  localStorage.clear();
  transcript.items = Array.from({ length: 12 }, (_, i): Item => ({
    id: `i${i}#0`, seq: i + 1, role: i % 2 ? "assistant" : "user", kind: "text", text: `line ${i}`, ts: `2026-11-13T01:00:${String(i).padStart(2, "0")}Z`,
  }));
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  media.set(WIDE, false);
  vi.unstubAllGlobals();
});

describe("Jump to bottom beside the run's status bar (#24239)", () => {
  for (const wide of [true, false]) {
    it(`floats over the chat and leaves the bar's row as it was (${wide ? "wide" : "narrow"})`, async () => {
      media.set(WIDE, wide);
      act(() => root.render(<ChatView mid="hub" sid="c1" />));
      await flush();
      const slot = barSlot();
      expect(slot).not.toBeNull();
      const row = slot!.parentElement!;
      const look = () => ({ children: row.children.length, slot: slot!.className, style: slot!.getAttribute("style") });
      const before = look();
      expect(before.children).toBe(1);
      expect(jump()).toBeNull();

      await scrollAway();
      const pill = jump();
      expect(pill).not.toBeNull();
      // not on the dock's row, nor anywhere in the dock: over the chat
      expect(pill!.closest("[data-chat-dock]")).toBeNull();
      // the row holds what it held: no spacer, no pill, the bar's slot as it was (no half-width flex basis)
      expect(barSlot()).toBe(slot);
      expect(look()).toEqual(before);
    });
  }
});
