// @vitest-environment jsdom
// A turn that ends without its reply in hand must not say "No response returned" just because a message sent right
// after it took the last line before that reply was read: the empty-response check confirms such a turn with one
// full-page reread wherever it sits, then shows the recovered reply, or the empty fallback once the read confirms it.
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
const question: Item = { id: "u#0", seq: 10, role: "user", kind: "text", text: "Summarize the logs", ts: "2026-01-02T03:00:00Z" };
const thinking: Item = { id: "p#thinking", seq: 11, role: "assistant", kind: "thinking", text: "Inspecting logs...", ts: "2026-01-02T03:00:01Z" };
const inPlaceAnswer: Item = { id: "p#text", seq: 11, role: "assistant", kind: "text", text: "All checks are green.", ts: "2026-01-02T03:00:02Z" };

function makeCase(session: Partial<Session>, lines: Item[] = [question, thinking]): SyncCase {
  return {
    name: "empty_superseded",
    description: "",
    chat: { machine_id: MID, session_id: SID, assistant: false },
    devices: ["a"],
    start: {
      hub: {
        history: "h1",
        lines,
        to_seq: lines.at(-1)?.seq ?? 0,
        interactions: [],
        session: { state: "working", status: "working", ...session },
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

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "requestAnimationFrame", "cancelAnimationFrame"] });
  vi.setSystemTime(new Date("2026-01-02T03:05:00Z"));
  vi.stubGlobal("WebSocket", FakeSocket);
  localStorage.clear();
  setToken("tok");
  host = document.createElement("div");
  document.body.appendChild(host);
});

afterEach(async () => {
  await act(async () => root?.unmount());
  host.remove();
  store.disconnect();
  store.reset();
  resetStalePullsForTests();
  FakeSocket.hub = null;
  vi.unstubAllGlobals();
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

const noReply = () => host.textContent?.includes(t("chat-empty-response.no_response")) ?? false;
const retryButton = () => [...host.querySelectorAll("button")].find((b) => b.textContent === t("chat-lines.retry"));

const next: Item = { id: "u#1", seq: 12, role: "user", kind: "text", text: "And the deploy?", ts: "2026-01-02T03:00:05Z" };
const nextThinking: Item = { id: "p2#thinking", seq: 13, role: "assistant", kind: "thinking", text: "Checking deploy...", ts: "2026-01-02T03:00:06Z" };
const json = (page: ItemsPage) => new Response(JSON.stringify(page), { status: 200, headers: { "Content-Type": "application/json" } });

async function mount(onFullPage: (call: number) => Promise<Response> | undefined) {
  hub = new SyncHub(makeCase({ state: "working", status: "working" }), "a");
  FakeSocket.hub = hub;
  let fullPageCalls = 0;
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (url.includes("/items?") && url.includes("turns=")) {
      fullPageCalls++;
      const own = onFullPage(fullPageCalls);
      if (own) return own;
    }
    return hub.fetch(input, init);
  });
  store.connect();
  await settle();
  root = createRoot(host);
  await act(async () => root.render(<ChatView mid={MID} sid={SID} />));
  await settle(100);
  await act(async () => { await vi.dynamicImportSettled(); });
  return () => fullPageCalls;
}

/** The next message lands while the hub keeps working: the earlier turn ended without its reply on this page. */
async function sendNext() {
  await act(async () => {
    hub.push({ type: "items", machine_id: MID, session_id: SID, history: "h1", items: [next, nextThinking], from_seq: 11, to_seq: 13 });
  });
}

describe("ChatView empty-response confirmation for a turn a new message pushed off the end", () => {
  it("does not show No response returned on the earlier turn when the next message lands first, and recovers its reply", async () => {
    let holdConfirm: ((res: Response) => void) | undefined;
    const calls = await mount((call) => call === 2 ? new Promise<Response>((resolve) => { holdConfirm = resolve; }) : undefined);
    expect(calls()).toBe(1);
    expect(noReply()).toBe(false);

    await sendNext();
    await settle(20);

    // the earlier turn is now second to last and has no reply here: it waits for the confirming reread
    expect(host.textContent).toContain("And the deploy?");
    expect(calls()).toBe(2);
    expect(holdConfirm).toBeDefined();
    expect(noReply()).toBe(false);
    expect(retryButton()).toBeUndefined();

    // the hub had the reply written in place at seq 11
    await act(async () => {
      holdConfirm!(json({ items: [question, thinking, inPlaceAnswer, next, nextThinking], history: "h1", has_more: false, to_seq: 13 }));
    });
    await settle(1000);
    await act(async () => { await vi.dynamicImportSettled(); });

    expect(host.textContent).toContain("All checks are green.");
    expect(noReply()).toBe(false);
    expect(retryButton()).toBeUndefined();

    // bounded: no further rereads
    await settle(5000);
    expect(calls()).toBe(2);
  });

  it("protects the earlier turn when the next message is sent during the idle confirmation", async () => {
    let holdConfirm: ((res: Response) => void) | undefined;
    const calls = await mount((call) => call === 2 ? new Promise<Response>((resolve) => { holdConfirm = resolve; }) : undefined);

    const current = store.getSession(MID, SID)!;
    await act(async () => {
      hub.push({ type: "sessions", machine_id: MID, sessions: [{ ...current, state: "idle", status: "done", view: { phase: "done", reason: { kind: "seen" }, rank: 40 } }] });
    });
    await settle(20);
    expect(calls()).toBe(2);
    expect(noReply()).toBe(false);

    // the next message goes in and the hub works on it before the confirming read comes back
    await act(async () => {
      hub.push({ type: "sessions", machine_id: MID, sessions: [{ ...current, state: "working", status: "working" }] });
    });
    await sendNext();
    await settle(20);
    expect(host.textContent).toContain("And the deploy?");
    expect(noReply()).toBe(false);
    expect(retryButton()).toBeUndefined();

    await act(async () => {
      holdConfirm!(json({ items: [question, thinking, inPlaceAnswer, next, nextThinking], history: "h1", has_more: false, to_seq: 13 }));
    });
    await settle(1000);
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(host.textContent).toContain("All checks are green.");
    expect(noReply()).toBe(false);
  });

  it("shows No response returned on the earlier turn once the confirming reread finds it genuinely empty", async () => {
    const calls = await mount((call) => call === 2
      ? Promise.resolve(json({ items: [question, thinking, next, nextThinking], history: "h1", has_more: false, to_seq: 13 }))
      : undefined);
    await sendNext();
    await settle(20);
    expect(calls()).toBe(2);
    expect(noReply()).toBe(false);

    // the reread (the hub's own page, still without a reply for the earlier turn) and the grace elapse
    await settle(1000);
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(noReply()).toBe(true);
    // it is not the last line and the agent is working on the next message: no Retry that would resend it out of order
    expect(retryButton()).toBeUndefined();

    await settle(5000);
    expect(calls()).toBe(2);
  });

  it("does not mark an earlier open turn empty when the confirming reread fails with 502 or timeout", async () => {
    let failConfirm = true;
    const calls = await mount((call) => {
      if (call >= 2 && failConfirm) {
        return Promise.resolve(new Response(JSON.stringify({ code: "timeout", error: "gateway timeout" }), {
          status: 504,
          headers: { "Content-Type": "application/json" },
        }));
      }
      if (call >= 2) {
        return Promise.resolve(json({ items: [question, thinking, next, nextThinking], history: "h1", has_more: false, to_seq: 13 }));
      }
      return undefined;
    });

    await sendNext();
    await settle(1500);
    await act(async () => { await vi.dynamicImportSettled(); });

    expect(calls()).toBeGreaterThanOrEqual(2);
    expect(noReply()).toBe(false);
    expect(retryButton()).toBeUndefined();

    // Even after waiting longer while still failing, openTurns.done must not be populated and no retry loop occurs.
    const callsWhileFailing = calls();
    await settle(3000);
    expect(noReply()).toBe(false);
    expect(calls()).toBe(callsWhileFailing);

    // After recovery with a fresh authoritative page (e.g. on reconnect), the empty notice is shown.
    failConfirm = false;
    await act(async () => {
      hub.drop();
      hub.accepting = true;
    });
    await settle(3000);
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(noReply()).toBe(true);
  });
});
