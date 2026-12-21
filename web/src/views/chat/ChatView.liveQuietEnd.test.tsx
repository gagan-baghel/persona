// @vitest-environment jsdom
// A Persona conversation's live text ends at its empty delta or its reply item, both of which come through the
// session's subscription. When neither arrives, an idle preview settles and stays visible until the reply lands.
// The page checks its newest items when it still needs the saved reply (#28633, #28694).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, ItemsPage, Session } from "../../lib/types";
import { FakeSocket, SyncHub, type SyncCase } from "./sync/fake-hub";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = (q: string) => ({ matches: /pointer: *fine|hover: *hover/.test(q), addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
});

vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("../assistant/AssistantChat", () => ({
  AssistantFace: () => null,
  CompactionStrip: () => null,
  useAssistantMenu: () => ({ items: [], dialogs: null }),
}));
vi.mock("../assistant/Readiness", () => ({
  useReadinessGate: () => ({ readiness: null, step: null, blocked: undefined, dialog: null, help() {}, confirm() {} }),
  ReadinessCard: () => null,
  ChatOnlyNote: () => null,
  FailureCard: () => null,
}));
vi.mock("../assistant/Tasks", () => ({
  DayLine: () => null,
  FeedLineView: () => null,
  QuickResultCard: () => null,
  RouteChip: () => null,
  AssistantActionBar: () => null,
  TaskDock: () => null,
  TaskQuestions: () => null,
}));

const store = await import("../../lib/store");
const { setToken } = await import("../../lib/api");
const { t } = await import("../../i18n");
const { ChatView } = await import("../shell/chat/ChatView");
const { resetStalePullsForTests } = await import("./useTranscript");
const { loadPages } = await import("../../lib/lazy-page");
await loadPages();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const MID = "m1";
const SID = "s1";
const question: Item = { id: "u#0", seq: 10, role: "user", kind: "text", text: "Anything unreleased?", ts: "2026-01-02T03:00:00Z" };
const thinking: Item = { id: "p#thinking", seq: 11, role: "assistant", kind: "thinking", text: "Checking...", ts: "2026-01-02T03:00:01Z" };
const reply: Item = { id: "p#text", seq: 12, role: "assistant", kind: "text", text: "FINAL ANSWER all merged changes are released.", ts: "2026-01-02T03:01:00Z" };
const turnEnd = { id: "d#12", seq: 12, role: "system", kind: "turn_duration", turn_duration: { duration_ms: 60000 }, ts: "2026-01-02T03:01:00Z" } as unknown as Item;
const PREVIEW = "PREVIEW half of the";
const QUIET_MS = 2_000;

const startSession: Partial<Session> = { status: "working", assistant: true };

function makeCase(): SyncCase {
  return {
    name: "live_quiet_end",
    description: "",
    chat: { machine_id: MID, session_id: SID, assistant: true },
    devices: ["a"],
    start: {
      hub: {
        history: "h1",
        lines: [question, thinking],
        to_seq: 11,
        interactions: [],
        session: { state: "working", ...startSession },
        event_stream: "e1",
        event_seq: 0,
      },
    },
    steps: [],
    end: {},
  };
}

let host: HTMLDivElement;
let root: Root;
let hub: SyncHub;
let debugLines: string[];

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "requestAnimationFrame", "cancelAnimationFrame"] });
  vi.setSystemTime(new Date("2026-01-02T03:05:00Z"));
  vi.stubGlobal("WebSocket", FakeSocket);
  localStorage.clear();
  setToken("tok");
  host = document.createElement("div");
  document.body.appendChild(host);
  debugLines = [];
  vi.spyOn(console, "debug").mockImplementation((...args: unknown[]) => { debugLines.push(args.map(String).join(" ")); });
});

afterEach(async () => {
  await act(async () => root?.unmount());
  host.remove();
  store.disconnect();
  store.reset();
  resetStalePullsForTests();
  FakeSocket.hub = null;
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
  localStorage.clear();
});

async function settle(ms = 0) {
  for (let i = 0; i < 4; i++) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(i === 0 ? ms : 17);
    });
  }
}

/** Mounts the conversation; after `serve` is set, page reads get that page instead of the hub's (what the hub holds
 *  when its pushes never reached this page). */
async function mount() {
  hub = new SyncHub(makeCase(), "a");
  FakeSocket.hub = hub;
  const reads = { count: 0, serve: undefined as Item[] | undefined };
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (url.includes("/items?") && url.includes("turns=")) {
      reads.count++; // a page read, which is what the fallback makes (not the index or a single item)
      if (reads.serve) {
        const page: ItemsPage = { items: reads.serve, history: "h1", has_more: false, to_seq: reads.serve.at(-1)!.seq };
        return new Response(JSON.stringify(page), { status: 200, headers: { "Content-Type": "application/json" } });
      }
    }
    return hub.fetch(input, init);
  });
  store.connect();
  await settle();
  root = createRoot(host);
  await act(async () => root.render(<ChatView mid={MID} sid={SID} assistant />));
  await settle(100);
  await act(async () => { await vi.dynamicImportSettled(); });
  return reads;
}

async function streamPreview(text = PREVIEW) {
  await act(async () => { hub.push({ type: "delta", machine_id: MID, session_id: SID, text }); });
  await settle(150);
}

async function rowSays(status: "working" | "done") {
  const current = store.getSession(MID, SID)!;
  await act(async () => {
    hub.push({ type: "sessions", machine_id: MID, sessions: [{ ...current, state: status === "working" ? "working" : "idle", status }] });
  });
  await settle(50);
}

const shows = (text: string) => host.textContent?.includes(text) ?? false;

describe("a queued follow-up during a Persona conversation's live reply", () => {
  it("shows saved progress once above the queued follow-up and streams the next step", async () => {
    await mount();
    const progress: Item = { ...reply, text: "I will check the release notes." };
    const tool: Item = { id: "p#tool", seq: 13, role: "assistant", kind: "tool_use", tool_use_id: "tool-1", tool_name: "Read" };
    const queued: Item = { ...question, id: "q#0", seq: 14, text: "Check the draft too.", queued: true };
    const push = async (rows: Item[], from: number) => {
      await act(async () => {
        hub.push({ type: "items", machine_id: MID, session_id: SID, items: rows, history: "h1", from_seq: from, to_seq: rows.at(-1)!.seq });
      });
      await settle(150);
    };

    await streamPreview(progress.text);
    expect(shows(progress.text!)).toBe(true);
    const handoffCopies: number[] = [];
    const observer = new MutationObserver(() => {
      const visible = host.textContent ?? "";
      if (visible.includes(queued.text!)) handoffCopies.push(visible.split(progress.text!).length - 1);
    });
    observer.observe(host, { childList: true, characterData: true, subtree: true });
    try {
      await push([progress, tool, queued], 11);
      await act(async () => { await vi.dynamicImportSettled(); });
    } finally {
      observer.disconnect();
    }
    expect([...new Set(handoffCopies)]).toEqual([1]);
    expect(shows(queued.text!)).toBe(true);
    expect(shows(t("chat-segmentview.queued"))).toBe(true);
    const visible = host.textContent!;
    expect(visible.split(progress.text!)).toHaveLength(2);
    expect(visible.indexOf(progress.text!)).toBeLessThan(visible.indexOf(queued.text!));

    // An identical delta can be replayed and bound to the queued follow-up.
    await streamPreview(progress.text);
    const afterReplay = host.textContent!;
    expect(afterReplay.split(progress.text!)).toHaveLength(2);
    expect(afterReplay.indexOf(progress.text!)).toBeLessThan(afterReplay.indexOf(queued.text!));

    const result: Item = { id: "r#0", seq: 15, role: "user", kind: "tool_result", tool_use_id: tool.tool_use_id, text: "Notes" };
    await push([result], 14);
    const later = { ...progress, id: "p#later", seq: 16, text: "Now comparing the draft with the release notes." };
    await streamPreview("Now comparing the draft");
    expect(shows("Now comparing the draft")).toBe(true);
    await streamPreview(later.text);
    const anotherTool = { ...tool, id: "p#tool2", seq: 17, tool_use_id: "tool-2" };
    await push([later, anotherTool], 15);
    expect(shows(later.text)).toBe(true);
    const partial = { ...progress, id: "p#partial", seq: 18, text: "The draft is missing one entry." };
    await streamPreview(partial.text);
    expect(shows(partial.text)).toBe(true);
    await streamPreview("");
    const interrupted: Item = { id: "stop#0", seq: 19, role: "system", kind: "notice", text: "Interrupted" }; // i18n-ignore: transcript marker
    await push([partial, interrupted], 17);
    await rowSays("done");
    expect(shows(t("chat-chatview.interrupted"))).toBe(true);
    expect(host.textContent!.split(partial.text)).toHaveLength(2);
    expect(host.textContent!.split(progress.text!)).toHaveLength(2);

    await rowSays("working");
    const next = { ...question, id: "next#0", seq: 20, text: "Continue the comparison." };
    await push([next], 19);
    await streamPreview(progress.text);
    expect(host.textContent!.split(progress.text!)).toHaveLength(3);
    expect(host.textContent!.lastIndexOf(progress.text!)).toBeGreaterThan(host.textContent!.indexOf(next.text));
  });
});

describe("a Persona conversation's live text when its turn's end never arrives (#28694)", () => {
  it("reads the newest items after a quiet period on a finished row and shows the reply instead of the preview", async () => {
    const reads = await mount();
    await streamPreview();
    expect(shows(PREVIEW)).toBe(true);
    // The empty delta and the reply's push are lost; the row still says the turn is over.
    await rowSays("done");
    reads.serve = [question, thinking, reply, turnEnd];
    const before = reads.count;
    await settle(QUIET_MS + 500);
    await act(async () => { await vi.dynamicImportSettled(); });
    await settle(200);
    expect(reads.count).toBeGreaterThan(before);
    expect(shows(reply.text!)).toBe(true);
    expect(shows(PREVIEW)).toBe(false);
    expect(debugLines.some((line) => line.includes("live text ended by fallback"))).toBe(true);
  });

  it("does not look while the row says the turn still runs", async () => {
    const reads = await mount();
    await streamPreview();
    reads.serve = [question, thinking, reply, turnEnd];
    const before = reads.count;
    await settle(QUIET_MS * 3);
    expect(reads.count).toBe(before);
    expect(shows(PREVIEW)).toBe(true);
    expect(debugLines.some((line) => line.includes("fallback"))).toBe(false);
  });

  it("keeps the preview visible after completion when the newest page still has no reply", async () => {
    const reads = await mount();
    await streamPreview();
    await rowSays("done");
    reads.serve = [question, thinking];
    const before = reads.count;
    await settle(QUIET_MS * 5);
    expect(reads.count).toBeGreaterThan(before);
    expect(shows(PREVIEW)).toBe(true);
    expect(host.querySelector('[data-work-group="live"]')).toBeNull();
    expect(debugLines.some((line) => line.includes("live text ended by fallback"))).toBe(true);

    await act(async () => {
      hub.push({ type: "items", machine_id: MID, session_id: SID, items: [reply, turnEnd], history: "h1", from_seq: 11, to_seq: 12 });
    });
    await settle();
    expect(shows(reply.text!)).toBe(true);
    expect(shows(PREVIEW)).toBe(false);
  });

  it("starts the live text again when a later turn's delta comes after the fallback ended it", async () => {
    const reads = await mount();
    await streamPreview();
    await rowSays("done");
    reads.serve = [question, thinking, reply, turnEnd];
    await settle(QUIET_MS + 500);
    await act(async () => { await vi.dynamicImportSettled(); });
    await settle(200);
    expect(shows(PREVIEW)).toBe(false);
    await rowSays("working");
    await streamPreview("NEXT TURN streaming");
    expect(shows("NEXT TURN streaming")).toBe(true);
  });
});
