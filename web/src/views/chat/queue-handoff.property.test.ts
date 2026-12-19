// @vitest-environment jsdom
// Model-based property tests driving queue-handoff.ts and message-send.ts across 2,500+ randomized event traces (#22388).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "../../lib/types";
import {
  beginMessageSend,
  configureMessageFeedback,
  markMessageQueued,
  messageFeedback,
  observeMessageItems,
  resetMessageFeedback,
  resumeMessageHandoff,
  settleMessageEcho,
  stopMessageFeedback,
} from "../../lib/message-send";
import {
  acceptQueuedIds,
  ownQueuedSlice,
  partitionPendingForRender,
  promoteDequeuedToHandoff,
  removeWithdrawnQueuedIds,
  setQueuedRemoving,
  type HandoffTrackable,
} from "./queue-handoff";

const MID = "hub";
const SID = "c1";
const TEXT_POOL = ["Plan A", "Check status", "Follow up", ""];

interface ModelMsg {
  id: string;
  raw: string;
  images: { mime: string; data: string }[];
  queueing: boolean;
  /** Alive on client + expected visible (neither withdrawn nor failed nor echoed). */
  live: boolean;
  withdrawn: boolean;
  echoed: boolean;
  settled: boolean;
  feedbackStopped: boolean;
  serverQueued: boolean;
  inFlightPost: boolean;
  flight: ReturnType<typeof beginMessageSend>;
}

type Op =
  | { kind: "SEND"; duplicate?: boolean; imageOnly?: boolean }
  | { kind: "HTTP_ACK_QUEUED"; idx: number }
  | { kind: "HTTP_ACK_DELIVERED"; idx: number }
  | { kind: "HTTP_FAIL"; idx: number }
  | { kind: "WS_ADMIT_QUEUE"; idx: number; relayed: number }
  | { kind: "WS_DEQUEUE_HEAD" }
  | { kind: "USER_DELETE_START"; idx: number }
  | { kind: "USER_DELETE_COMMIT"; idx: number }
  | { kind: "USER_DELETE_FAIL"; idx: number }
  | { kind: "USER_INTERRUPT" }
  | { kind: "ECHO"; idx: number }
  | { kind: "ASSISTANT_REPLY" }
  | { kind: "SET_RELAYED"; relayed: number };

function mulberry32(seed: number) {
  let a = seed >>> 0;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

function genOps(seed: number, length: number): Op[] {
  const rng = mulberry32(seed);
  const ops: Op[] = [];
  const randInt = (max: number) => Math.floor(rng() * max);
  for (let i = 0; i < length; i++) {
    const r = rng();
    if (r < 0.22) ops.push({ kind: "SEND", duplicate: rng() < 0.4, imageOnly: rng() < 0.15 });
    else if (r < 0.34) ops.push({ kind: "WS_ADMIT_QUEUE", idx: randInt(8), relayed: randInt(3) });
    else if (r < 0.43) ops.push({ kind: "HTTP_ACK_QUEUED", idx: randInt(8) });
    else if (r < 0.50) ops.push({ kind: "HTTP_ACK_DELIVERED", idx: randInt(8) });
    else if (r < 0.56) ops.push({ kind: "HTTP_FAIL", idx: randInt(8) });
    else if (r < 0.67) ops.push({ kind: "WS_DEQUEUE_HEAD" });
    else if (r < 0.72) ops.push({ kind: "USER_DELETE_START", idx: randInt(8) });
    else if (r < 0.77) ops.push({ kind: "USER_DELETE_COMMIT", idx: randInt(8) });
    else if (r < 0.80) ops.push({ kind: "USER_DELETE_FAIL", idx: randInt(8) });
    else if (r < 0.84) ops.push({ kind: "USER_INTERRUPT" });
    else if (r < 0.91) ops.push({ kind: "ECHO", idx: randInt(8) });
    else if (r < 0.98) ops.push({ kind: "ASSISTANT_REPLY" });
    else ops.push({ kind: "SET_RELAYED", relayed: randInt(3) });
  }
  return ops;
}

function runTrace(ops: Op[]): string | null {
  resetMessageFeedback();
  let now = 10_000;
  let seq = 0;
  let state: "working" | "idle" = "working";
  let serverQueued: string[] = [];
  let queuedRelayed = 0;
  let row: Session = {
    machine_id: MID,
    session_id: SID,
    title: "PBT",
    cwd: "/code",
    state,
    status: state,
    queued: [],
    queued_relayed: 0,
  } as unknown as Session;

  const events = new Map<string, (msg: Record<string, unknown>) => void>();
  const subscribers: (() => void)[] = [];
  configureMessageFeedback({
    getSession: (m, s) => (m === MID && s === SID ? row : undefined),
    onHubEvent: (name, fn) => { events.set(name, fn); },
    send: vi.fn(),
    subscribe: (fn) => { subscribers.push(fn); return () => {}; },
    receiptsAllowed: () => true,
  });

  const publishSession = () => {
    const queued = [...serverQueued, ...Array.from({ length: queuedRelayed }, (_, i) => `relay-${i}`)];
    row = {
      ...row,
      state,
      status: state,
      queued,
      queued_relayed: queuedRelayed,
    } as unknown as Session;
    for (const s of subscribers) s();
  };

  let pending: HandoffTrackable[] = [];
  const models: ModelMsg[] = [];
  const serverQueueIds: string[] = [];

  const syncPartitionAndPromote = (stepLabel: string): string | null => {
    now += 10;
    const ownQueued = ownQueuedSlice(row);
    const partBefore = partitionPendingForRender(pending, ownQueued, state);

    // Check Idempotency of pure render partitioning.
    const partRepeat = partitionPendingForRender(pending, ownQueued, state);
    if (
      partRepeat.optimisticQueue.length !== partBefore.optimisticQueue.length
      || partRepeat.shownPending.length !== partBefore.shownPending.length
      || partRepeat.inQueueIds.size !== partBefore.inQueueIds.size
    ) {
      return `${stepLabel}: partitionPendingForRender is not idempotent`;
    }

    const promo = promoteDequeuedToHandoff(pending, ownQueued, now);
    if (promo.promotedIds.length > 0) {
      pending = promo.nextPending;
      for (const id of promo.promotedIds) {
        const entry = pending.find((p) => p.id === id);
        resumeMessageHandoff(MID, SID, id, entry?.raw);
      }
    }
    // Check Idempotency of promoteDequeuedToHandoff once applied.
    const promoAgain = promoteDequeuedToHandoff(pending, ownQueued, now);
    if (promoAgain.promotedIds.length !== 0 || promoAgain.nextPending !== pending) {
      return `${stepLabel}: promoteDequeuedToHandoff was not idempotent on second pass`;
    }

    const partAfter = partitionPendingForRender(pending, ownQueued, state);

    // Build visible ownership map across optimisticQueue, active queue-owned entries, and shownPending.
    const counts = new Map<string, number>();
    const bump = (id: string) => counts.set(id, (counts.get(id) ?? 0) + 1);
    for (const p of partAfter.optimisticQueue) bump(p.id);
    for (const id of partAfter.inQueueIds) {
      // Only queueAccepted (non-removing) or optimisticQueue holds queue ownership; optimisticQueue was already bumped above.
      if (!partAfter.optimisticQueue.some((p) => p.id === id) && !pending.find((p) => p.id === id)?.removing) {
        bump(id);
      }
    }
    for (const p of partAfter.shownPending) bump(p.id);

    for (const m of models) {
      const pEntry = pending.find((p) => p.id === m.id);
      const isDeletingOnQueue = Boolean(pEntry?.removing);
      const seen = (counts.get(m.id) ?? 0) + (isDeletingOnQueue && m.serverQueued ? 1 : 0);
      if (m.live && !isDeletingOnQueue && seen === 0) {
        return `${stepLabel}: blackout (count=0) for live message ${m.id} (${m.raw})`;
      }
      if (m.live && isDeletingOnQueue && !m.serverQueued && seen > 0) {
        return `${stepLabel}: flashed bubble (${seen}) while Delete in flight for ${m.id}`;
      }
      if (m.live && seen > 1) {
        return `${stepLabel}: duplicate (count=${seen}) for live message ${m.id} (${m.raw})`;
      }
      if ((m.withdrawn || m.echoed) && seen > 0) {
        return `${stepLabel}: resurrected ${m.withdrawn ? "withdrawn" : "echoed"} message ${m.id} (count=${seen})`;
      }
      if (m.live && pEntry?.handoff && !isDeletingOnQueue && !m.feedbackStopped) {
        const fb = messageFeedback(MID, SID, m.id);
        if (fb !== "processing" && fb !== "sending") {
          return `${stepLabel}: missing handoff feedback (got ${JSON.stringify(fb)}) for ${m.id}`;
        }
      }
      if (m.withdrawn || m.settled || m.feedbackStopped) {
        const fb = messageFeedback(MID, SID, m.id);
        if (fb) {
          return `${stepLabel}: non-empty feedback ${fb} for ${m.withdrawn ? "withdrawn" : m.settled ? "settled" : "interrupted"} message ${m.id}`;
        }
      }
    }
    return null;
  };

  for (let step = 0; step < ops.length; step++) {
    const op = ops[step];
    const label = `step ${step} (${op.kind})`;
    switch (op.kind) {
      case "SEND": {
        const id = `msg-${models.length + 1}`;
        const existing = models.find((m) => m.live && m.raw);
        const raw = op.imageOnly ? "" : op.duplicate && existing ? existing.raw : TEXT_POOL[step % (TEXT_POOL.length - 1)];
        const images = op.imageOnly ? [{ mime: "image/png", data: "aW1hZ2U=" }] : [];
        const queueing = state === "working";
        const flight = beginMessageSend(MID, SID, id, raw);
        pending = [...pending, { id, raw, images, at: ++now, posting: true, queueing }];
        models.push({ id, raw, images, queueing, live: true, withdrawn: false, echoed: false, settled: false, feedbackStopped: false, serverQueued: false, inFlightPost: true, flight });
        break;
      }
      case "HTTP_ACK_QUEUED": {
        const cand = models.filter((m) => m.inFlightPost);
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        target.inFlightPost = false;
        target.flight.finish("queued");
        pending = pending.map((p) => {
          if (p.id !== target.id) return p;
          if (p.handoff) return { ...p, posting: false, acceptedAt: now };
          return { ...p, posting: false, acceptedAt: now, queueing: true, queued: true };
        });
        break;
      }
      case "HTTP_ACK_DELIVERED": {
        const cand = models.filter((m) => m.inFlightPost && !m.serverQueued && !pending.find((p) => p.id === m.id)?.queueAccepted && !pending.find((p) => p.id === m.id)?.handoff);
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        target.inFlightPost = false;
        target.queueing = false;
        target.flight.finish("delivered");
        pending = pending.map((p) => (p.id === target.id ? { ...p, posting: false, queueing: false, acceptedAt: now } : p));
        break;
      }
      case "HTTP_FAIL": {
        const cand = models.filter((m) => m.inFlightPost);
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        target.inFlightPost = false;
        if (target.flight.accepted() && !target.flight.echoed()) {
          target.flight.finish("queued");
          pending = pending.map((p) => (p.id === target.id ? { ...p, posting: false } : p));
          break;
        }
        if (target.flight.echoed()) break;
        target.flight.finish("failed");
        target.live = false;
        pending = pending.filter((p) => p.id !== target.id);
        break;
      }
      case "WS_ADMIT_QUEUE": {
        const cand = models.filter((m) => m.live && m.queueing && !m.serverQueued && !pending.find((p) => p.id === m.id)?.queueAccepted);
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        const pEntry = pending.find((p) => p.id === target.id);
        if (pEntry?.removing || pEntry?.handoff) break;
        target.serverQueued = true;
        serverQueued.push(target.raw);
        serverQueueIds.push(target.id);
        queuedRelayed = op.relayed;
        state = "working";
        publishSession();
        markMessageQueued(MID, SID, target.id);
        pending = acceptQueuedIds(pending, [target.id]);
        break;
      }
      case "WS_DEQUEUE_HEAD": {
        if (!serverQueued.length) break;
        serverQueued.shift();
        const dequeuedId = serverQueueIds.shift();
        const m = models.find((x) => x.id === dequeuedId);
        if (m) m.serverQueued = false;
        state = "working";
        publishSession();
        break;
      }
      case "USER_DELETE_START": {
        const cand = pending.filter((p) => p.queueAccepted && !p.removing && serverQueueIds.includes(p.id));
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        pending = setQueuedRemoving(pending, target.id, true);
        break;
      }
      case "USER_DELETE_COMMIT": {
        const cand = pending.filter((p) => p.removing);
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        const qPos = serverQueueIds.indexOf(target.id);
        if (qPos >= 0) {
          serverQueueIds.splice(qPos, 1);
          serverQueued.splice(qPos, 1);
        }
        const m = models.find((x) => x.id === target.id);
        if (m) {
          m.live = false;
          m.withdrawn = true;
          m.serverQueued = false;
        }
        settleMessageEcho(MID, SID, target.id, true);
        pending = removeWithdrawnQueuedIds(pending, [target.id]);
        publishSession();
        break;
      }
      case "USER_DELETE_FAIL": {
        const cand = pending.filter((p) => p.removing);
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        pending = setQueuedRemoving(pending, target.id, false);
        break;
      }
      case "USER_INTERRUPT": {
        const cancelled = pending.filter((p) => p.queueAccepted).map((p) => p.id);
        for (const id of cancelled) pending = setQueuedRemoving(pending, id, true);
        serverQueued = [];
        serverQueueIds.length = 0;
        state = "idle";
        for (const id of cancelled) {
          const m = models.find((x) => x.id === id);
          if (m) {
            m.live = false;
            m.withdrawn = true;
            m.serverQueued = false;
          }
          settleMessageEcho(MID, SID, id, true);
        }
        for (const m of models) {
          const pEntry = pending.find((p) => p.id === m.id);
          if (!m.withdrawn && (!m.inFlightPost || m.echoed || pEntry?.handoff)) m.feedbackStopped = true;
          if (m.echoed) m.settled = true;
        }
        pending = removeWithdrawnQueuedIds(pending, cancelled);
        stopMessageFeedback(MID, SID);
        publishSession();
        break;
      }
      case "ECHO": {
        const cand = models.filter((m) => m.live && !m.serverQueued && !pending.find((p) => p.id === m.id)?.queueAccepted);
        const target = cand[op.idx % (cand.length || 1)];
        if (!target) break;
        seq += 1;
        target.live = false;
        target.echoed = true;
        observeMessageItems(MID, SID, [{ id: `echo-${seq}#0`, seq, role: "user", kind: "text", text: target.raw, client_msg_id: target.id }]);
        pending = pending.filter((p) => p.id !== target.id);
        break;
      }
      case "ASSISTANT_REPLY": {
        if (!models.some((m) => m.echoed && !m.settled)) break;
        seq += 1;
        observeMessageItems(MID, SID, [{ id: `asst-${seq}#0`, seq, role: "assistant", kind: "text", text: "ok" }]);
        for (const m of models) if (m.echoed) m.settled = true;
        break;
      }
      case "SET_RELAYED": {
        queuedRelayed = op.relayed;
        publishSession();
        break;
      }
    }
    const err = syncPartitionAndPromote(label);
    if (err) return err;
  }
  return null;
}

function shrinkTrace(ops: Op[]): Op[] {
  let current = ops.slice();
  let chunk = Math.max(1, Math.floor(current.length / 2));
  while (chunk >= 1 && current.length > 1) {
    let reduced = false;
    for (let start = 0; start < current.length; start += chunk) {
      const candidate = [...current.slice(0, start), ...current.slice(start + chunk)];
      if (candidate.length > 0 && runTrace(candidate) !== null) {
        current = candidate;
        reduced = true;
        break;
      }
    }
    if (!reduced) chunk = Math.floor(chunk / 2);
  }
  return current;
}

describe("queue-handoff model-based property tests (#22388)", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    resetMessageFeedback();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  // Keep all traces when this CPU-bound check runs alongside other test workers.
  it("holds Never-Blackout, Never-Duplicate, Monotonicity, and Idempotency across 2,500 random traces", () => {
    const TOTAL_TRACES = 2_500;
    for (let seed = 1; seed <= TOTAL_TRACES; seed++) {
      const ops = genOps(seed, 25 + (seed % 21));
      const failure = runTrace(ops);
      if (failure !== null) {
        const minimal = shrinkTrace(ops);
        const minimalFailure = runTrace(minimal);
        expect.fail(`Property violated at seed=${seed}: ${minimalFailure}\nShrunk trace (${minimal.length} ops): ${JSON.stringify(minimal)}`);
      }
    }
  }, 10_000);
});
