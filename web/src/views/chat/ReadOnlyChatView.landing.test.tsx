// @vitest-environment jsdom
// The read-only archive's message-link landing (?at=): no tail flash before the landing, re-arming on a conversation
// or target change, paging back as far as in-chat search, yielding to the reader's own scroll, the writer chat's
// fold-open scope, and top-aligning a row taller than the viewport.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { applyCompleteSessions, reset } from "../../lib/store";
import type { Item, Session } from "../../lib/types";
import { forgetExpanded } from "./expanded";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (query: string) => ({ matches: /prefers-reduced-motion/.test(query), addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} };
});
const transcript = vi.hoisted(() => ({
  items: [] as Item[], loading: false, hasMore: false, streaming: "", error: "",
  firstRead: true, loadingEarlier: false,
  history: "" as string, replaceEpoch: 0,
  loadEarlier: vi.fn<() => Promise<symbol | undefined>>(),
  reload: vi.fn(),
  expandFold: vi.fn<() => Promise<boolean>>(),
}));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
const landings = vi.hoisted(() => ({ scopes: [] as string[] }));
vi.mock("./land-message", async (importOriginal) => {
  const mod = await importOriginal<typeof import("./land-message")>();
  return { ...mod, landMessage: (options: Parameters<typeof mod.landMessage>[0]) => {
    landings.scopes.push(options.view.scope);
    return mod.landMessage(options);
  } };
});
const { ReadOnlyChatView } = await import("./ReadOnlyChatView");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const question: Item = { id: "question", seq: 1, role: "user", kind: "text", text: "First question" };
const latest: Item = { ...question, id: "latest", seq: 4, text: "Latest question" };
const deep: Item = { ...question, id: "deep#0", seq: 40, text: "A question five pages up" };
let host: HTMLDivElement;
let root: Root;
let scrollSets: number[];
const scroller = () => host.querySelector<HTMLElement>("[data-chat-scroll]")!;
const render = (mid = "m", sid = "one", landAt?: string) =>
  act(async () => root.render(<ReadOnlyChatView mid={mid} sid={sid} landAt={landAt} onToggleSidebar={() => {}} />));
const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });
const imports = () => act(async () => { await vi.dynamicImportSettled(); });
const scrolled = vi.fn();

beforeEach(() => {
  vi.useFakeTimers();
  localStorage.clear();
  transcript.expandFold.mockReset();
  transcript.loadEarlier.mockReset();
  transcript.reload.mockReset();
  landings.scopes.length = 0;
  scrollSets = [];
  vi.stubGlobal("CSS", { escape: (s: string) => s });
  vi.stubGlobal("fetch", vi.fn(async () => Response.json({})));
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(500);
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(5000);
  vi.spyOn(Element.prototype, "scrollTop", "set").mockImplementation(function (this: Element, value: number) {
    if (this instanceof HTMLElement && this.hasAttribute("data-chat-scroll")) scrollSets.push(value);
  });
  Object.defineProperty(HTMLElement.prototype, "scrollIntoView", { configurable: true, value: scrolled });
  applyCompleteSessions(["one", "two"].map((sid) => ({ machine_id: "m", session_id: sid, title: sid, state: "idle", status: "idle" }) as Session));
  Object.assign(transcript, { items: [question, latest], loading: false, hasMore: false, firstRead: true, loadingEarlier: false, history: "", replaceEpoch: 0 });
  host = document.body.appendChild(document.createElement("div"));
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  forgetExpanded();
  Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
  scrolled.mockClear();
  vi.restoreAllMocks();
  vi.clearAllTimers();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

it("lands a link centered on its message with the writer chat's fold-open scope", async () => {
  await render("m", "one", question.id);
  await imports();
  await advance(800);
  expect(scrolled).toHaveBeenCalledExactlyOnceWith({ block: "center" });
  // expanded.ts keys fold opening by this scope: the writer chat's `${mid}/${sid}:` form, or a folded target stays shut.
  expect(landings.scopes).toEqual(["m/one:"]);
});

it("lands on an assistant answer and upgrades its Markdown in the read-only transcript", async () => {
  const answer: Item = { ...question, id: "answer", seq: 2, role: "assistant", text: "## Archived answer\n\n**Ready**" };
  transcript.items = [question, answer];
  await render("m", "one", answer.id);
  await imports();
  await advance(800);
  expect(scrolled).toHaveBeenCalledTimes(1);
  expect(host.querySelector("[data-answer] h2")?.textContent).toBe("Archived answer");
  expect(host.querySelector("[data-answer] strong")?.textContent).toBe("Ready");
});

it("does not flash the tail while a link landing is pending, but opens at the bottom without one", async () => {
  await render("m", "one", question.id);
  await imports();
  await advance(800);
  expect(scrollSets).not.toContain(5000);
  expect(scrolled).toHaveBeenCalledTimes(1);
  await render("m", "two");
  expect(scrollSets).toContain(5000);
});

it("re-arms the landing when the conversation or the target changes", async () => {
  await render("m", "one", question.id);
  await imports();
  await advance(800);
  expect(scrolled).toHaveBeenCalledTimes(1);
  await render("m", "two", latest.id);
  await imports();
  await advance(800);
  expect(scrolled).toHaveBeenCalledTimes(2);
  await render("m2", "one", question.id);
  await imports();
  await advance(800);
  expect(scrolled).toHaveBeenCalledTimes(3);
});

it("pages back past the old three-page cap to a target five pages up", async () => {
  Object.assign(transcript, { items: [latest], hasMore: true });
  transcript.loadEarlier.mockImplementation(async () => {
    const page = transcript.loadEarlier.mock.calls.length;
    const older: Item = { ...question, id: `old-${page}`, seq: 50 - page, text: `Earlier page ${page}` };
    transcript.items = [older, ...transcript.items];
    if (page === 5) {
      transcript.items = [deep, ...transcript.items];
      transcript.hasMore = false;
    }
    root.render(<ReadOnlyChatView mid="m" sid="one" landAt={deep.id} onToggleSidebar={() => {}} />);
    return Symbol();
  });
  await render("m", "one", deep.id);
  await imports();
  await advance(2500);
  expect(transcript.loadEarlier.mock.calls.length).toBe(5);
  expect(scrolled).toHaveBeenCalledTimes(1);
});

it("a reader's wheel cancels a landing still waiting on an earlier page", async () => {
  Object.assign(transcript, { items: [latest], hasMore: true });
  let release!: (value: symbol | undefined) => void;
  transcript.loadEarlier.mockImplementation(() => new Promise((resolve) => { release = resolve; }));
  await render("m", "one", deep.id);
  await imports();
  expect(transcript.loadEarlier).toHaveBeenCalledTimes(1);
  act(() => scroller().dispatchEvent(new WheelEvent("wheel", { deltaY: 100 })));
  await act(async () => release(undefined));
  await advance(2500);
  expect(scrolled).not.toHaveBeenCalled();
  expect(transcript.loadEarlier).toHaveBeenCalledTimes(1);
});

it("top-aligns a landed row taller than the viewport instead of centering its middle away", async () => {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    const tall = !!this.dataset?.items?.split(/\s+/).includes(question.id);
    const height = tall ? 800 : 100;
    return { top: 0, bottom: height, left: 0, right: 0, width: 0, height, x: 0, y: 0, toJSON: () => ({}) } as DOMRect;
  });
  await render("m", "one", question.id);
  await imports();
  await advance(800);
  expect(scrolled).toHaveBeenCalledExactlyOnceWith({ block: "start" });
});
