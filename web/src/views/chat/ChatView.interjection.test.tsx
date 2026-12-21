// @vitest-environment jsdom
// Regression tests for interjection ordering, mid-reply streaming handoff, and final reply placement outside work folds.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { Item, ItemsPage, Session } from "../../lib/types";
import { emptyTaskIndex } from "../../lib/tasks";
import { segments } from "../../lib/turns";
import { ChatContext, type ChatContextValue } from "./chat-context";
import { forgetExpanded } from "./expanded";
import { SegmentView } from "./SegmentView";
import { turnCapsule } from "./TurnStatusCapsule";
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
const { outboxKey } = await import("../../lib/outbox");
await loadPages();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const MID = "m1";
const SID = "s1";

const uItem = (seq: number, text: string, extra: Partial<Item> = {}): Item => ({
  id: `u${seq}#0`, seq, role: "user", kind: "text", text,
  ts: new Date(Date.parse("2026-01-02T03:00:00Z") + seq * 5_000).toISOString(),
  ...extra,
});
const aItem = (seq: number, text: string, extra: Partial<Item> = {}): Item => ({
  id: `a${seq}#0`, seq, role: "assistant", kind: "text", text,
  ts: new Date(Date.parse("2026-01-02T03:00:00Z") + seq * 5_000).toISOString(),
  ...extra,
});
const toolCall = (seq: number, callId: string): Item => ({
  id: `t${seq}#0`, seq, role: "assistant", kind: "tool_use",
  tool_use_id: callId, tool_name: "Bash", tool_input: { command: `step-${seq}` },
  ts: new Date(Date.parse("2026-01-02T03:00:00Z") + seq * 5_000).toISOString(),
});
const toolDone = (seq: number, callId: string): Item => ({
  id: `r${seq}#0`, seq, role: "user", kind: "tool_result",
  tool_use_id: callId, text: "ok",
  ts: new Date(Date.parse("2026-01-02T03:00:00Z") + seq * 5_000).toISOString(),
});

function makeCase(lines: Item[], session: Partial<Session> = {}): SyncCase {
  return {
    name: "interjection_regression",
    description: "",
    chat: { machine_id: MID, session_id: SID, assistant: true },
    devices: ["a"],
    start: {
      hub: {
        history: "h1",
        lines,
        to_seq: lines.at(-1)?.seq ?? 0,
        interactions: [],
        session: { state: "working", status: "working", assistant: true, ...session },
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
let hub: SyncHub | null = null;

beforeAll(async () => {
  await turnCapsule.load();
});

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "requestAnimationFrame", "cancelAnimationFrame"] });
  vi.setSystemTime(new Date("2026-01-02T03:05:00Z"));
  vi.stubGlobal("WebSocket", FakeSocket);
  forgetExpanded();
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
  hub = null;
  vi.unstubAllGlobals();
  vi.useRealTimers();
  localStorage.clear();
});

async function settle(ms = 0) {
  for (let i = 0; i < 4; i++) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(i === 0 ? ms : 30);
    });
  }
}

async function mountChat(lines: Item[], onFetch?: (url: string) => Promise<Response> | undefined, session: Partial<Session> = {}) {
  hub = new SyncHub(makeCase(lines, session), "a");
  FakeSocket.hub = hub;
  vi.stubGlobal("fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const custom = onFetch?.(url);
    if (custom) return custom;
    return hub!.fetch(input, init);
  });
  store.connect();
  await settle();
  root = createRoot(host);
  await act(async () => root.render(<ChatView mid={MID} sid={SID} assistant />));
  await settle(100);
  await act(async () => { await vi.dynamicImportSettled(); });
}

const noReply = () => host.textContent?.includes(t("chat-empty-response.no_response")) ?? false;

describe("Bug A: interjection causal order", () => {
  it("keeps Turn 1 streaming preview strictly before an outgoing interjection bubble", async () => {
    await mountChat([uItem(1, "First question"), toolCall(2, "c1"), toolDone(3, "c1")]);
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "First step result" });
    });
    await settle(120);
    expect(host.textContent).toContain("First step result");

    // User sends an interjection while Turn 1 is still streaming (outgoing bubble before echo).
    await act(async () => {
      store.setOutbox(outboxKey(MID, SID), [{ id: "m2", text: "Second follow-up", images: [], at: Date.now(), state: "sending" }]);
    });
    await settle(100);

    const firstReplyEl = [...host.querySelectorAll<HTMLElement>("[data-answer]")].find((el) => el.textContent?.includes("First step result"));
    const secondBubbleEl = [...host.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((el) => el.textContent?.includes("Second follow-up"));
    expect(firstReplyEl).toBeDefined();
    expect(secondBubbleEl).toBeDefined();
    // Turn 1's reply MUST stay before the user's newer interjection bubble.
    expect(firstReplyEl!.compareDocumentPosition(secondBubbleEl!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(noReply()).toBe(false);
  });

  it("never carries Turn 1 streaming reply under a queued interjection bubble when u2 echoes with new tool steps", async () => {
    await mountChat([uItem(1, "First question"), toolCall(2, "c1"), toolDone(3, "c1")]);
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Prior turn reply" });
    });
    await settle(120);
    expect(host.textContent).toContain("Prior turn reply");

    // Queued interjection echoes and starts running its own tool call.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(4, "Interjection message", { queued: true }), toolCall(5, "c2")],
        from_seq: 3,
        to_seq: 5,
      });
    });
    await settle(120);

    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(2);
    // Prior turn's unpersisted streaming reply MUST remain visible on segment 0 (not evaporate on echo).
    expect(sections[0].textContent).toContain("Prior turn reply");
    expect(sections[1].textContent).toContain("Interjection message");
    // Prior turn's streaming reply MUST NOT appear inside segment 1 after the interjection bubble.
    expect(sections[1].textContent).not.toContain("Prior turn reply");

    // Turn 2 must still be able to stream independently into segment 1 without disturbing segment 0.
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Second turn live reply" });
    });
    await settle(120);
    const updated = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(updated[0].textContent).toContain("Prior turn reply");
    expect(updated[0].textContent).not.toContain("Second turn live reply");
    expect(updated[1].textContent).toContain("Second turn live reply");
    expect(updated[1].textContent).not.toContain("Prior turn reply");

    // Once Turn 1's persisted reply lands, segment 0 hands off cleanly while Turn 2 keeps streaming.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [aItem(3, "Prior turn reply", { id: "a3#1" })],
        from_seq: 3,
        to_seq: 5,
      });
    });
    await settle(120);
    const handedOff = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(handedOff[0].querySelectorAll("[data-answer]")).toHaveLength(1);
    expect(handedOff[0].textContent).toContain("Prior turn reply");
    expect(handedOff[1].textContent).toContain("Second turn live reply");
  });

  it("never re-binds Turn 1 streaming reply onto a non-queued follow-up when Turn 1 had earlier narration + tools", async () => {
    await mountChat([
      uItem(1, "First question"),
      aItem(2, "Checking data"),
      toolCall(3, "c1"),
      toolDone(4, "c1"),
    ]);
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Prior final answer" });
    });
    await settle(120);
    expect(host.textContent).toContain("Prior final answer");

    // Non-queued follow-up arrives (e.g. Antigravity USER_INPUT) and starts its own tool work.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(5, "New user message"), toolCall(6, "c2")],
        from_seq: 4,
        to_seq: 6,
      });
    });
    await settle(120);

    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(2);
    expect(sections[0].textContent).toContain("Prior final answer");
    expect(sections[1].textContent).toContain("New user message");
    expect(sections[1].textContent).not.toContain("Prior final answer");

    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Follow-up streaming answer" });
    });
    await settle(120);
    const updated = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(updated[0].textContent).toContain("Prior final answer");
    expect(updated[1].textContent).toContain("Follow-up streaming answer");
    expect(updated[1].textContent).not.toContain("Prior final answer");
  });

  it("never shows Turn 1 ended preview after a queued interjection bubble", async () => {
    await mountChat([uItem(1, "First question"), toolCall(2, "c1"), toolDone(3, "c1")]);
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Ended turn one reply" });
    });
    await settle(120);
    // Stream ends before persistence, then a queued interjection echoes at seq 4.
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "" });
    });
    await settle(80);
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(4, "Queued follow-up", { queued: true })],
        from_seq: 3,
        to_seq: 4,
      });
    });
    await settle(120);

    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(2);
    expect(sections[0].textContent).toContain("Ended turn one reply");
    expect(sections[1].textContent).toContain("Queued follow-up");
    expect(sections[1].textContent).not.toContain("Ended turn one reply");
  });

  it("anchors Turn 1's first delta after an outgoing interjection before the new bubble and never re-binds it on echo", async () => {
    await mountChat([uItem(1, "First question"), toolCall(2, "c1"), toolDone(3, "c1")]);

    // User interjects while Turn 1 is still working and has not emitted its first delta yet.
    await act(async () => {
      store.setOutbox(outboxKey(MID, SID), [{ id: "m2", text: "Second follow-up", images: [], at: Date.now(), state: "sending" }]);
    });
    await settle(100);

    // Turn 1 emits its VERY FIRST delta before u2 echoes.
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Turn 1 delayed first reply" });
    });
    await settle(120);

    const firstReplyEl = [...host.querySelectorAll<HTMLElement>("[data-answer]")].find((el) => el.textContent?.includes("Turn 1 delayed first reply"));
    const secondBubbleEl = [...host.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((el) => el.textContent?.includes("Second follow-up"));
    expect(firstReplyEl).toBeDefined();
    expect(secondBubbleEl).toBeDefined();
    expect(firstReplyEl!.compareDocumentPosition(secondBubbleEl!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(noReply()).toBe(false);

    // Now u2 echoes with matching client_msg_id: Turn 1's text must STAY on segment 0 and NEVER re-bind onto u2.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(4, "Second follow-up", { client_msg_id: "m2", queued: true })],
        from_seq: 3,
        to_seq: 4,
      });
    });
    await settle(120);

    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(2);
    expect(sections[0].textContent).toContain("Turn 1 delayed first reply");
    expect(sections[1].textContent).toContain("Second follow-up");
    expect(sections[1].textContent).not.toContain("Turn 1 delayed first reply");

    // Turn 2 streams independently on segment 1.
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Turn 2 reply" });
    });
    await settle(120);
    const updated = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(updated[0].textContent).toContain("Turn 1 delayed first reply");
    expect(updated[1].textContent).toContain("Turn 2 reply");
    expect(updated[1].textContent).not.toContain("Turn 1 delayed first reply");
  });

  it("also anchors Turn 1's first pre-echo delta when Turn 1 has no tool steps yet", async () => {
    await mountChat([uItem(1, "First question")]);

    await act(async () => {
      store.setOutbox(outboxKey(MID, SID), [{ id: "m2", text: "Quick follow-up", images: [], at: Date.now(), state: "sending" }]);
    });
    await settle(100);

    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "First reply without tools" });
    });
    await settle(120);

    const firstReplyEl = [...host.querySelectorAll<HTMLElement>("[data-answer]")].find((el) => el.textContent?.includes("First reply without tools"));
    const secondBubbleEl = [...host.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((el) => el.textContent?.includes("Quick follow-up"));
    expect(firstReplyEl).toBeDefined();
    expect(secondBubbleEl).toBeDefined();
    expect(firstReplyEl!.compareDocumentPosition(secondBubbleEl!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(2, "Quick follow-up", { client_msg_id: "m2", queued: true })],
        from_seq: 1,
        to_seq: 2,
      });
    });
    await settle(120);

    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(2);
    expect(sections[0].textContent).toContain("First reply without tools");
    expect(sections[1].textContent).toContain("Quick follow-up");
    expect(sections[1].textContent).not.toContain("First reply without tools");
  });

  it("still renders a fresh turn's pre-echo delta below the new bubble when the prior turn already went idle without a reply", async () => {
    await mountChat([uItem(1, "Old unanswered question")], undefined, { state: "idle", status: "idle" });

    // Session was idle; user sends a fresh prompt and hub begins streaming for the new prompt before echo arrives.
    await act(async () => {
      store.setOutbox(outboxKey(MID, SID), [{ id: "m2", text: "Fresh question", images: [], at: Date.now(), state: "sending" }]);
      hub!.push({ type: "session_updated", machine_id: MID, session_id: SID, state: "working", status: "working" });
    });
    await settle(100);
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Fresh turn pre-echo reply" });
    });
    await settle(120);

    const freshBubbleEl = [...host.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((el) => el.textContent?.includes("Fresh question"));
    const freshReplyEl = [...host.querySelectorAll<HTMLElement>("[data-answer]")].find((el) => el.textContent?.includes("Fresh turn pre-echo reply"));
    expect(freshBubbleEl).toBeDefined();
    expect(freshReplyEl).toBeDefined();
    expect(freshBubbleEl!.compareDocumentPosition(freshReplyEl!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(2, "Fresh question", { client_msg_id: "m2" })],
        from_seq: 1,
        to_seq: 2,
      });
    });
    await settle(120);

    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(2);
    expect(sections[0].textContent).not.toContain("Fresh turn pre-echo reply");
    expect(sections[1].textContent).toContain("Fresh turn pre-echo reply");
  });

  it("keeps each turn's streaming reply bound to its own bubble when two interjections are outgoing concurrently", async () => {
    await mountChat([uItem(1, "First question"), toolCall(2, "c1"), toolDone(3, "c1")]);
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Reply one" });
    });
    await settle(120);
    expect(host.textContent).toContain("Reply one");

    // User sends m2 and m3 back-to-back before either echoes.
    const t0 = Date.now();
    await act(async () => {
      store.setOutbox(outboxKey(MID, SID), [
        { id: "m2", text: "Second follow-up", images: [], at: t0, state: "sending" },
        { id: "m3", text: "Third follow-up", images: [], at: t0 + 100, state: "sending" },
      ]);
    });
    await settle(100);

    // m2 echoes while m3 is still pending in the outbox.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(4, "Second follow-up", { client_msg_id: "m2", queued: true })],
        from_seq: 3,
        to_seq: 4,
      });
    });
    await settle(100);

    // m2 starts streaming before m3 echoes: Reply two MUST stay inside seg 1, strictly before m3's outgoing bubble.
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Reply two" });
    });
    await settle(120);

    const midSections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(midSections).toHaveLength(2);
    expect(midSections[0].textContent).toContain("Reply one");
    expect(midSections[1].textContent).toContain("Reply two");
    expect(midSections[1].textContent).not.toContain("Reply one");
    const replyTwoEl = [...host.querySelectorAll<HTMLElement>("[data-answer]")].find((el) => el.textContent?.includes("Reply two"));
    const thirdBubbleEl = [...host.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((el) => el.textContent?.includes("Third follow-up"));
    expect(replyTwoEl).toBeDefined();
    expect(thirdBubbleEl).toBeDefined();
    expect(replyTwoEl!.compareDocumentPosition(thirdBubbleEl!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // Now m3 echoes and streams independently: Reply two stays on seg 1 and never leaks into seg 2.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(5, "Third follow-up", { client_msg_id: "m3", queued: true })],
        from_seq: 4,
        to_seq: 5,
      });
    });
    await settle(120);

    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Reply three" });
    });
    await settle(120);

    const finalSections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(finalSections).toHaveLength(3);
    expect(finalSections[0].textContent).toContain("Reply one");
    expect(finalSections[0].textContent).not.toContain("Reply two");
    expect(finalSections[1].textContent).toContain("Reply two");
    expect(finalSections[1].textContent).not.toContain("Reply one");
    expect(finalSections[1].textContent).not.toContain("Reply three");
    expect(finalSections[2].textContent).toContain("Reply three");
    expect(finalSections[2].textContent).not.toContain("Reply two");
  });

  it("advances active turn to m2 even when Turn 1 had not streamed yet and m3 is still pending", async () => {
    await mountChat([uItem(1, "First question")]);
    const t0 = Date.now();
    await act(async () => {
      store.setOutbox(outboxKey(MID, SID), [
        { id: "m2", text: "Second prompt", images: [], at: t0, state: "sending" },
        { id: "m3", text: "Third prompt", images: [], at: t0 + 100, state: "sending" },
      ]);
    });
    await settle(100);

    // m2 echoes before Turn 1 emitted any delta, while m3 is still outgoing.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(2, "Second prompt", { client_msg_id: "m2", queued: true })],
        from_seq: 1,
        to_seq: 2,
      });
    });
    await settle(100);

    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Second answer" });
    });
    await settle(120);

    const replyTwoEl = [...host.querySelectorAll<HTMLElement>("[data-answer]")].find((el) => el.textContent?.includes("Second answer"));
    const thirdBubbleEl = [...host.querySelectorAll<HTMLElement>("[data-user-bubble]")].find((el) => el.textContent?.includes("Third prompt"));
    expect(replyTwoEl).toBeDefined();
    expect(thirdBubbleEl).toBeDefined();
    expect(replyTwoEl!.compareDocumentPosition(thirdBubbleEl!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [uItem(3, "Third prompt", { client_msg_id: "m3", queued: true })],
        from_seq: 2,
        to_seq: 3,
      });
    });
    await settle(120);

    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(3);
    expect(sections[1].textContent).toContain("Second answer");
    expect(sections[2].textContent).not.toContain("Second answer");
  });
});

describe("Bug B: mid-reply interjection emptyResponse and subsequent streaming", () => {
  it("does not flash No response returned on Turn 1 while an interjection is outgoing during active work", async () => {
    await mountChat([
      uItem(1, "First question"),
      { id: "th2#0", seq: 2, role: "assistant", kind: "thinking", text: "Working on step 1" },
    ]);
    expect(noReply()).toBe(false);

    // User interjects while Turn 1 is still actively running and has no persisted reply yet.
    await act(async () => {
      store.setOutbox(outboxKey(MID, SID), [{ id: "m2", text: "Wait one sec", images: [], at: Date.now(), state: "sending" }]);
    });
    // Advance past EMPTY_TURN_SETTLE_MS (1000ms) while Turn 1 is still working and m2 is outgoing.
    await settle(1500);
    await act(async () => { await vi.dynamicImportSettled(); });

    expect(noReply()).toBe(false);
  });

  it("keeps subsequent streaming text after a queued interjection intact when Turn 1 reply arrives late or history rotates", async () => {
    let rotateToH2 = false;
    await mountChat([
      uItem(1, "First question"),
      toolCall(2, "c1"),
      toolDone(3, "c1"),
      uItem(4, "Second follow-up", { queued: true }),
    ], (url) => {
      if (rotateToH2 && url.includes("/items?") && url.includes("turns=")) {
        const page: ItemsPage = {
          items: [
            uItem(1, "First question"),
            toolCall(2, "c1"),
            toolDone(3, "c1"),
            aItem(3, "First step done", { id: "a3#1" }),
            uItem(4, "Second follow-up", { queued: true }),
          ],
          history: "h2",
          has_more: false,
          to_seq: 4,
        };
        return Promise.resolve(new Response(JSON.stringify(page), { status: 200, headers: { "Content-Type": "application/json" } }));
      }
      return undefined;
    });

    // Subsequent streaming text for u2 starts arriving.
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Streaming answer two" });
    });
    await settle(120);
    expect(host.textContent).toContain("Streaming answer two");

    // Turn 1's persisted answer arrives late at seq 3 (before u2 at seq 4).
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [aItem(3, "First step done", { id: "a3#1" })],
        from_seq: 3,
        to_seq: 4,
      });
    });
    await settle(120);

    // Turn 1's answer lands above u2, AND u2's streaming reply is NOT swallowed.
    const sections = [...host.querySelectorAll<HTMLElement>("[data-segment]")];
    expect(sections).toHaveLength(2);
    expect(sections[0].textContent).toContain("First step done");
    expect(sections[1].textContent).toContain("Streaming answer two");

    // History rotation while u2 is still streaming must not swallow u2's stream either.
    rotateToH2 = true;
    await act(async () => {
      hub!.push({ type: "items", machine_id: MID, session_id: SID, history: "h2", items: [], from_seq: 0, to_seq: 4 });
    });
    await settle(150);
    expect(host.textContent).toContain("Streaming answer two");

    // u2's persisted answer lands cleanly and replaces the stream.
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h2",
        items: [aItem(5, "Final answer two")],
        from_seq: 4,
        to_seq: 5,
      });
    });
    await settle(120);
    expect(host.textContent).toContain("Final answer two");
    expect(noReply()).toBe(false);
  });
});

describe("Bug C: final reply stays clearly outside tool call collapsible block", () => {
  it("never retires a finished segment persisted final reply into the collapsed work group when stale preview lingers", () => {
    const seg = segments([
      uItem(1, "Check build"),
      toolCall(2, "c1"),
      toolDone(3, "c1"),
      aItem(4, "Build passed cleanly."),
    ])[0];
    const ctx: ChatContextValue = { tasks: emptyTaskIndex(), subagents: [], scope: "bugc:", lineStyle: "assistant" };
    root = createRoot(host);
    act(() => {
      root.render(
        <ChatContext.Provider value={ctx}>
          <SegmentView seg={seg} live={false} mid={MID} sid={SID} streaming="Stale preview text" expandFold={async () => {}} />
        </ChatContext.Provider>,
      );
    });

    const latest = host.querySelector("[data-latest-text]");
    const workGroup = host.querySelector("[data-work-group]");
    expect(workGroup).not.toBeNull();
    expect(latest?.textContent).toContain("Build passed cleanly.");
    expect(workGroup!.contains(latest)).toBe(false);
    // Expanding the tool call block must NOT contain the final reply inside data-work-detail.
    act(() => {
      workGroup!.querySelector<HTMLButtonElement>(":scope > button")!.click();
    });
    expect(workGroup!.querySelector("[data-work-detail]")?.textContent ?? "").not.toContain("Build passed cleanly.");
  });

  it("clears live streaming when final answer arrives alongside a trailing wordless thinking item", async () => {
    await mountChat([uItem(1, "Run check"), toolCall(2, "c1"), toolDone(3, "c1")]);
    await act(async () => {
      hub!.push({ type: "delta", machine_id: MID, session_id: SID, text: "Check passed." });
    });
    await settle(120);
    expect(host.querySelector('[data-answer="streaming"]')?.textContent).toContain("Check passed.");

    const current = store.getSession(MID, SID)!;
    await act(async () => {
      hub!.push({
        type: "items",
        machine_id: MID,
        session_id: SID,
        history: "h1",
        items: [
          aItem(4, "Check passed cleanly."),
          { id: "th5#0", seq: 5, role: "assistant", kind: "thinking", text: "   " },
        ],
        from_seq: 3,
        to_seq: 5,
      });
      hub!.push({
        type: "sessions",
        machine_id: MID,
        sessions: [{ ...current, state: "idle", status: "done", view: { phase: "done", reason: { kind: "seen" }, rank: 40 } }],
      });
    });
    await settle(150);

    const latest = host.querySelector("[data-latest-text]");
    const workGroup = host.querySelector("[data-work-group]");
    expect(latest?.textContent).toContain("Check passed cleanly.");
    expect(host.querySelector('[data-answer="streaming"]')).toBeNull();
    expect(workGroup!.contains(latest)).toBe(false);
  });
});
