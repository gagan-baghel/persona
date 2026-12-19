// @vitest-environment jsdom
// Verifies cold-load boundary fold recovery, blank-thinking filtering, and fold-read aborting on session switch / rewrite.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { chatLines } from "../../lib/turns";
import type { ItemsEvent, listenSession } from "../../lib/store";
import type { Item, ItemsPage } from "../../lib/types";

type Listener = Parameters<typeof listenSession>[2];
const listeners = new Map<string, Listener>();
const calls: { path: string; signal?: AbortSignal; resolve: (page: ItemsPage) => void; reject: (err: unknown) => void }[] = [];

vi.mock("../../lib/api", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/api")>()),
  api: vi.fn((path: string, options?: { signal?: AbortSignal }) => new Promise<ItemsPage>((resolve, reject) => {
    calls.push({ path, signal: options?.signal, resolve, reject });
  })),
}));

vi.mock("../../lib/store", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/store")>()),
  getState: () => ({ conn: "online", machines: [], sessions: [] }),
  listenSession: (mid: string, sid: string, listener: Listener) => {
    const key = `${mid}/${sid}`;
    listeners.set(key, listener);
    return () => {
      if (listeners.get(key) === listener) listeners.delete(key);
    };
  },
  markConversationDeleted: () => {},
  send: () => {},
}));

vi.mock("../../lib/early-reads", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../lib/early-reads")>()),
  noteItemsRead: () => {},
  takeEarlyItems: () => undefined,
}));

const { useTranscript, resetStalePullsForTests } = await import("./useTranscript");
const { discardMemoryPage } = await import("../../lib/feed-cache");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const T0 = Date.parse("2026-12-15T15:00:00Z");
const at = (seconds: number) => new Date(T0 + seconds * 1000).toISOString();
const user = (seq: number, text: string, extra: Partial<Item> = {}): Item => ({
  id: `u${seq}#0`,
  seq,
  role: "user",
  kind: "text",
  text,
  ts: at(seq * 10),
  ...extra,
});
const reply = (seq: number, text: string, extra: Partial<Item> = {}): Item => ({
  id: `a${seq}#0`,
  seq,
  role: "assistant",
  kind: "text",
  text,
  ts: at(seq * 10),
  ...extra,
});
const tool = (seq: number, id: string): Item => ({
  id: `t${seq}#0`,
  seq,
  role: "assistant",
  kind: "tool_use",
  tool_use_id: id,
  tool_name: "Bash",
  tool_input: { command: `step ${seq}` },
  ts: at(seq * 10),
});
const res = (seq: number, id: string): Item => ({
  id: `r${seq}#0`,
  seq,
  role: "user",
  kind: "tool_result",
  tool_use_id: id,
  text: "ok",
  ts: at(seq * 10),
});

let host: HTMLDivElement;
let root: Root;
let shown: ReturnType<typeof useTranscript>;

function Probe({ mid = "m1", sid = "s1" }: { mid?: string; sid?: string }) {
  shown = useTranscript(mid, sid, { assistant: true });
  return null;
}

async function flushMicrotasks() {
  for (let i = 0; i < 4; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

async function answerCall(match: string, page: ItemsPage) {
  const idx = calls.findIndex((c) => c.path.includes(match));
  if (idx < 0) throw new Error(`no pending call matching ${match}; have: ${calls.map((c) => c.path).join(", ")}`);
  const [call] = calls.splice(idx, 1);
  call.resolve(page);
  await flushMicrotasks();
}

beforeEach(() => {
  calls.length = 0;
  listeners.clear();
  resetStalePullsForTests();
  discardMemoryPage(null, "m1", "s1");
  discardMemoryPage(null, "m1", "s2");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  calls.length = 0;
  listeners.clear();
});

describe("useTranscript boundary fold recovery on history reload (#32887)", () => {
  it("recovers prior user-facing replies hidden inside pre-interjection and spanning folds on cold reload", async () => {
    const guide1 = "Step 1: open https://console.example.com/setup to finish auth";
    const guide2 = "Step 2: run verify and check https://docs.example.com/check";
    const foldBeforeInterjection: Item = {
      id: "fold:t2#0",
      seq: 2,
      role: "assistant",
      kind: "fold",
      ts: at(20),
      fold: { items: 5, tools: 2, thoughts: 0, until: at(60), through_seq: 6, through_id: "r6#0" },
    };
    const spanningFold: Item = {
      id: "fold:t8#0",
      seq: 8,
      role: "assistant",
      kind: "fold",
      ts: at(80),
      fold: { items: 8, tools: 3, thoughts: 0, until: at(150), through_seq: 15, through_id: "r15#0" },
    };

    act(() => root.render(<Probe />));
    await answerCall("turns=2", {
      history: "h1",
      to_seq: 16,
      has_more: false,
      items: [
        user(1, "Give me setup steps"),
        foldBeforeInterjection,
        user(7, "How do I verify next?", { queued: true }),
        spanningFold,
        user(12, "Check logs too", { queued: true }),
        reply(16, "Log check finished."),
      ],
    });

    await answerCall("from_seq=2&through_seq=6", {
      history: "h1",
      more: false,
      items: [tool(2, "c1"), res(3, "c1"), reply(4, guide1, { narration: true }), tool(5, "c2"), res(6, "c2")],
    });
    await answerCall("from_seq=8&through_seq=15", {
      history: "h1",
      more: false,
      items: [
        tool(8, "c3"),
        res(9, "c3"),
        reply(10, guide2, { narration: true }),
        user(12, "Check logs too", { queued: true }),
        tool(13, "c4"),
        res(14, "c4"),
        tool(15, "c5"),
      ],
    });

    const segs = chatLines(shown.items).flatMap((l) => (l.kind === "segment" ? [l.seg] : []));
    expect(segs).toHaveLength(3);
    expect(segs[0].answer?.text).toBe(guide1);
    expect(segs[1].answer?.text).toBe(guide2);
    expect(segs[2].answer?.text).toBe("Log check finished.");
    expect(calls).toHaveLength(0);
  });

  it("does not trigger extra requests on a normal single-turn folded page or loop when a recovery fetch fails", async () => {
    const singleTurnFold: Item = {
      id: "fold:t2#0",
      seq: 2,
      role: "assistant",
      kind: "fold",
      ts: at(20),
      fold: { items: 5, tools: 2, thoughts: 0, until: at(60), through_seq: 6, through_id: "r6#0" },
    };
    act(() => root.render(<Probe sid="s1" />));
    await answerCall("turns=2", {
      history: "h1",
      to_seq: 7,
      has_more: false,
      items: [user(1, "Fix unit tests"), singleTurnFold, reply(7, "Fixed.")],
    });
    expect(calls).toHaveLength(0);

    act(() => root.render(<Probe sid="s2" />));
    const failingSpanning: Item = {
      id: "fold:t2#0",
      seq: 2,
      role: "assistant",
      kind: "fold",
      ts: at(20),
      fold: { items: 6, tools: 2, thoughts: 0, until: at(90), through_seq: 9, through_id: "r9#0" },
    };
    await answerCall("/s2/items?", {
      history: "h2",
      to_seq: 10,
      has_more: false,
      items: [user(1, "First question"), failingSpanning, user(5, "Interjection", { queued: true }), reply(10, "Done")],
    });
    expect(calls.filter((c) => c.path.includes("from_seq=2&through_seq=9"))).toHaveLength(1);
    calls.shift()!.reject(new Error("network down"));
    await flushMicrotasks();
    expect(calls).toHaveLength(0);
  });

  it("aborts an in-flight recovery when the session changes", async () => {
    const spanning: Item = {
      id: "fold:t2#0",
      seq: 2,
      role: "assistant",
      kind: "fold",
      fold: { items: 4, tools: 1, thoughts: 0, through_seq: 6, through_id: "r6#0" },
    };
    act(() => root.render(<Probe sid="s1" />));
    await answerCall("turns=2", {
      history: "h1",
      to_seq: 7,
      has_more: false,
      items: [user(1, "First question"), spanning, user(5, "Follow-up", { queued: true }), reply(7, "Done")],
    });
    const recovery = calls.find((c) => c.path.includes("from_seq=2&through_seq=6"));
    expect(recovery).toBeDefined();

    act(() => root.render(<Probe sid="s2" />));
    expect(recovery?.signal?.aborted).toBe(true);
    await answerCall("/s2/items?", { history: "h2", to_seq: 0, has_more: false, items: [] });
  });

  it("caps recovery reads and never retries duplicate folds or empty responses", async () => {
    const folded: Item[] = [];
    for (let n = 0; n < 10; n++) {
      const base = n * 10;
      const fold: Item = {
        id: `fold:t${base + 2}#0`,
        seq: base + 2,
        role: "assistant",
        kind: "fold",
        fold: { items: 1, tools: 0, thoughts: 0, through_seq: base + 4, through_id: `a${base + 4}#0` },
      };
      folded.push(user(base + 1, `Question ${n}`), fold, fold, user(base + 5, `Follow-up ${n}`, { queued: true }));
    }
    const page: ItemsPage = { history: "h1", to_seq: 100, has_more: false, items: [...folded, reply(100, "Done")] };
    act(() => root.render(<Probe sid="s1" />));
    await answerCall("turns=2", page);

    const recoveries = calls.filter((c) => c.path.includes("from_seq="));
    expect(recoveries).toHaveLength(8);
    expect(new Set(recoveries.map((c) => c.path)).size).toBe(8);
    for (const call of recoveries) {
      calls.splice(calls.indexOf(call), 1);
      call.resolve({ history: "h1", more: false, items: [] });
      await flushMicrotasks();
    }
    expect(calls.filter((c) => c.path.includes("from_seq="))).toHaveLength(0);

    let refresh: Promise<boolean | void> | void;
    act(() => {
      refresh = shown.refresh!();
    });
    await answerCall("turns=2", page);
    await act(async () => refresh);
    expect(calls.filter((c) => c.path.includes("from_seq="))).toHaveLength(0);
  });

  it("keeps a blank-thinking pre-interjection fold collapsed without unpacking or retrying", async () => {
    const blankThinkingFold: Item = {
      id: "fold:t2#0",
      seq: 2,
      role: "assistant",
      kind: "fold",
      ts: at(20),
      fold: { items: 5, tools: 2, thoughts: 0, until: at(60), through_seq: 6, through_id: "r6#0" },
    };
    const page: ItemsPage = {
      history: "h1",
      to_seq: 8,
      has_more: false,
      items: [user(1, "First question"), blankThinkingFold, user(7, "Second question", { queued: true }), reply(8, "Second reply")],
    };
    act(() => root.render(<Probe sid="s1" />));
    await answerCall("turns=2", page);

    // Recovery probes once, discovers only tools + blank thinking (no assistant reply, no spanned user),
    // and leaves the fold intact rather than unpacking it into transcript items.
    await answerCall("from_seq=2&through_seq=6", {
      history: "h1",
      more: false,
      items: [
        tool(2, "c1"),
        res(3, "c1"),
        { id: "th4#0", seq: 4, role: "assistant", kind: "thinking", text: "   ", ts: at(40) },
        tool(5, "c2"),
        res(6, "c2"),
      ],
    });
    expect(shown.items.some((item) => item.id === blankThinkingFold.id && item.kind === "fold")).toBe(true);
    expect(shown.items.some((item) => item.id === "th4#0")).toBe(false);

    let refresh: Promise<boolean | void> | void;
    act(() => {
      refresh = shown.refresh!();
    });
    await answerCall("turns=2", page);
    await act(async () => refresh);
    expect(calls.filter((c) => c.path.includes("from_seq="))).toHaveLength(0);
  });

  it("aborts an in-flight manual expandFold on session switch and on history rewrite", async () => {
    const manualFold: Item = {
      id: "fold:t2#0",
      seq: 2,
      role: "assistant",
      kind: "fold",
      fold: { items: 4, tools: 2, thoughts: 0, through_seq: 5, through_id: "r5#0" },
    };
    act(() => root.render(<Probe sid="s1" />));
    await answerCall("turns=2", {
      history: "h1",
      to_seq: 6,
      has_more: false,
      items: [user(1, "First question"), manualFold, reply(6, "Answer")],
    });
    expect(calls).toHaveLength(0);

    // 1. In-flight manual expandFold aborts on history rewrite.
    act(() => {
      void shown.expandFold(manualFold).catch(() => {});
    });
    const rewriteRead = calls.find((c) => c.path.includes("from_seq=2&through_seq=5"));
    expect(rewriteRead?.signal).toBeDefined();
    expect(rewriteRead?.signal?.aborted).toBe(false);

    act(() => {
      listeners.get("m1/s1")?.items?.({
        machine_id: "m1",
        session_id: "s1",
        history: "h2",
        items: [user(1, "First question"), manualFold, reply(6, "Answer")],
        to_seq: 6,
      } as ItemsEvent);
    });
    expect(rewriteRead?.signal?.aborted).toBe(true);
    calls.splice(calls.indexOf(rewriteRead!), 1);
    await answerCall("turns=2", {
      history: "h2",
      to_seq: 6,
      has_more: false,
      items: [user(1, "First question"), manualFold, reply(6, "Answer")],
    });

    // 2. In-flight manual expandFold aborts on session switch.
    act(() => {
      void shown.expandFold(manualFold).catch(() => {});
    });
    const switchRead = calls.find((c) => c.path.includes("from_seq=2&through_seq=5"));
    expect(switchRead?.signal).toBeDefined();
    expect(switchRead?.signal?.aborted).toBe(false);

    act(() => root.render(<Probe sid="s2" />));
    expect(switchRead?.signal?.aborted).toBe(true);
    await answerCall("/s2/items?", { history: "h3", to_seq: 0, has_more: false, items: [] });
  });

  it("retains unpersisted retiredPreviews across partial-page history rotation until loadEarlier reloads or reply persists", async () => {
    act(() => root.render(<Probe sid="s1" />));
    await answerCall("turns=2", {
      history: "h1",
      to_seq: 1,
      has_more: false,
      items: [user(1, "First question")],
    });

    // Stream an unpersisted preview for u1, then echo u2 so u1 moves into retiredPreviews.
    act(() => {
      listeners.get("m1/s1")?.delta?.("Turn 1 preview");
    });
    await flushMicrotasks();
    act(() => {
      listeners.get("m1/s1")?.items?.({
        machine_id: "m1",
        session_id: "s1",
        history: "h1",
        items: [user(3, "Second question", { queued: true })],
        from_seq: 1,
        to_seq: 3,
      } as ItemsEvent);
    });
    await flushMicrotasks();
    expect(shown.retiredPreviews?.["u1"]).toBe("Turn 1 preview");

    // History rotates to a newer partial page that temporarily excludes u1 (has_more=true).
    act(() => {
      listeners.get("m1/s1")?.items?.({
        machine_id: "m1",
        session_id: "s1",
        history: "h2",
        items: [user(3, "Second question", { queued: true })],
        to_seq: 3,
      } as ItemsEvent);
    });
    await answerCall("turns=2", {
      history: "h2",
      to_seq: 3,
      has_more: true,
      items: [user(3, "Second question", { queued: true })],
    });
    expect(shown.retiredPreviews?.["u1"]).toBe("Turn 1 preview");

    // loadEarlier brings u1 back without a persisted reply yet: retired preview must still be present.
    let earlier: Promise<symbol | undefined>;
    act(() => {
      earlier = shown.loadEarlier();
    });
    await answerCall("before_seq=3", {
      history: "h2",
      has_more: false,
      items: [user(1, "First question")],
    });
    await act(async () => { await earlier; });
    expect(shown.items.some((item) => item.id === "u1#0")).toBe(true);
    expect(shown.retiredPreviews?.["u1"]).toBe("Turn 1 preview");

    // Once u1's persisted reply arrives, retiredPreviews prunes u1 cleanly.
    act(() => {
      listeners.get("m1/s1")?.items?.({
        machine_id: "m1",
        session_id: "s1",
        history: "h2",
        items: [reply(2, "Turn 1 persisted reply")],
        from_seq: 1,
        to_seq: 3,
      } as ItemsEvent);
    });
    await flushMicrotasks();
    expect(shown.retiredPreviews?.["u1"]).toBeUndefined();
  });
});
