// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { initI18n } from "../../i18n";
import { openFirstScreenGate } from "../../lib/first-screen-gate";
import { resetRoster, setRoster } from "../../lib/managers";
import { applyCompleteSessions, reset } from "../../lib/store";
import type { AssistantInfo, Item } from "../../lib/types";
import { ChatView } from "../shell/chat/ChatView";

const { read, transcript } = vi.hoisted(() => ({
  read: vi.fn(),
  transcript: {
    items: [] as Item[], history: "logical:chat", clearFloorSeq: undefined as number | undefined,
    loading: false, firstRead: true, error: "", hasMore: false, streaming: "", loadingEarlier: false,
    loadEarlier: async () => undefined,
  },
}));
vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/conversation-switch", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/conversation-switch")>(),
  conversationSwitchState: read,
  sharedConversationSwitchState: (session: unknown, _history: unknown, signal: AbortSignal, manager?: string) => read(session, signal, manager),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
const old: Item[] = [
  { id: "old#0", seq: 1, role: "user", kind: "text", text: "Plan a visit." },
  { id: "reply#0", seq: 2, role: "assistant", kind: "text", text: "I found two places." },
];
const next: Item = { id: "segment:second:new#0", seq: 3, role: "user", kind: "text", text: "Which one is open on Sunday?" };
const confirmed = { enabled: true, epoch: 2, last_auto_fresh_segment: 2, last_auto_fresh_segment_after_seq: 2 };
const assistant: AssistantInfo = {
  machine_id: "demo", main: "main", conversations: [], manager: "personal",
  auto_fresh_segment: { enabled: true, idle_minutes: 60, min_compactions: 2, idle_minutes_default: 60,
    idle_minutes_min: 10, idle_minutes_max: 120, min_compactions_default: 2, min_compactions_max: 10 },
};
const roster = { default: "personal", managers: [{ id: "personal", name: "Assistant", online: true }] };
const notice = () => [...host.querySelectorAll('[role="status"], [role="separator"]')].find((el) => el.textContent?.includes("Section 2 started automatically"));
const render = async () => {
  await act(async () => root.render(<ChatView mid="demo" sid="main" assistant assistantManager="personal" inPage />));
  await act(async () => { await vi.dynamicImportSettled(); });
};

beforeEach(async () => {
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("IntersectionObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    if (url.endsWith("/assistant")) return Response.json(assistant);
    if (url.endsWith("/managers")) return Response.json(roster);
    return Response.json({});
  }));
  await initI18n("en");
  await import("./AutoFreshSegmentNotice");
  localStorage.clear();
  openFirstScreenGate();
  setRoster(roster);
  applyCompleteSessions([{ machine_id: "demo", session_id: "main", title: "Travel", cwd: "", manager: "personal", assistant: true, status: "idle", state: "idle" }], [],
    { assistant, loaded: true, readOnlySession: false });
  Object.assign(transcript, { items: old, clearFloorSeq: undefined, hasMore: false, history: "logical:chat" });
  read.mockReset().mockResolvedValue(confirmed);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  vi.unstubAllGlobals();
});

it("keeps the divider in the scroller after the old section and before the new section's first message", async () => {
  await render();
  const scroller = host.querySelector("[data-chat-scroll]")!;
  expect(read).toHaveBeenCalled();
  expect(notice()?.closest("[data-chat-scroll]")).toBe(scroller);
  expect(scroller.textContent).toMatch(/I found two places\..*Section 2 started automatically/s);

  transcript.items = [...old, next];
  await render();
  expect(scroller.textContent).toMatch(/I found two places\..*Section 2 started automatically.*Which one is open on Sunday\?/s);
  expect(scroller.querySelector('[role="separator"]')).toBe(notice());
});

it("waits for older messages when the loaded page starts after the boundary", async () => {
  transcript.items = [{ ...next, seq: 7 }];
  transcript.hasMore = true;
  await render();
  expect(notice()).toBeUndefined();

  transcript.items = [...old, next];
  await render();
  expect(notice()?.closest("[data-chat-scroll]")).not.toBeNull();
  expect(notice()?.getAttribute("aria-label")).toBe("Section 2 started automatically");
});

it("drops the old divider immediately on clear while the section request is pending", async () => {
  await render();
  expect(notice()).toBeDefined();

  read.mockImplementation(() => new Promise(() => {}));
  Object.assign(transcript, { items: [], clearFloorSeq: 3, history: "logical:cleared" });
  await render();
  expect(notice()).toBeUndefined();
});

it("shows no divider for a chat without an automatic section", async () => {
  read.mockResolvedValue({ enabled: true, epoch: 2 });
  await render();
  expect(notice()).toBeUndefined();
});
