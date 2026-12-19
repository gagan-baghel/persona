import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { BATCH, FLUSH_MS, MAX_BODY, MAX_QUEUED, PER_MINUTE, SpanSender, type SendReply, type WebSpan } from "./sender";

const span = (i: number, extra: Partial<WebSpan> = {}): WebSpan => ({ trace_id: "a".repeat(32), span_id: i.toString(16).padStart(16, "0"), kind: "op", name: "chat.send", start: 1, duration: 2, ...extra });

function harness(reply: SendReply = { enabled: true, trace_ratio: 1 }) {
  const sent: { spans: WebSpan[]; keepalive: boolean }[] = [];
  const replies: SendReply[] = [];
  let fail = false;
  const sender = new SpanSender({
    send: async (spans, keepalive) => {
      if (fail) throw new Error("offline");
      sent.push({ spans, keepalive });
      return reply;
    },
    now: () => Date.now(),
    setTimer: (fn, ms) => setTimeout(fn, ms),
    clearTimer: (t) => clearTimeout(t as ReturnType<typeof setTimeout>),
    onReply: (r) => replies.push(r),
  });
  return { sender, sent, replies, setFail: (v: boolean) => (fail = v) };
}

describe("sending spans", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("asks for the ratio with an empty batch first", async () => {
    const h = harness();
    h.sender.hello();
    await vi.advanceTimersByTimeAsync(0);
    expect(h.sent).toEqual([{ spans: [], keepalive: false }]);
    expect(h.replies).toEqual([{ enabled: true, trace_ratio: 1 }]);
  });

  it("sends after FLUSH_MS, at most BATCH a request", async () => {
    const h = harness();
    for (let i = 0; i < BATCH + 5; i++) h.sender.push(span(i));
    await vi.advanceTimersByTimeAsync(0);
    expect(h.sent.map((s) => s.spans.length)).toEqual([BATCH, 5]);
    h.sender.push(span(99));
    await vi.advanceTimersByTimeAsync(FLUSH_MS - 1);
    expect(h.sent).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(h.sent).toHaveLength(3);
  });

  it("keeps each request's body under MAX_BODY", async () => {
    const h = harness();
    const big = (i: number) => span(i, { attrs: { page: "x".repeat(1_400) } });
    for (let i = 0; i < 20; i++) h.sender.push(big(i));
    await h.sender.flush();
    for (const s of h.sent) expect(JSON.stringify({ spans: s.spans }).length).toBeLessThanOrEqual(MAX_BODY);
    expect(h.sent.flatMap((s) => s.spans)).toHaveLength(20);
  });

  it("sends at most PER_MINUTE a minute and keeps at most MAX_QUEUED", async () => {
    const h = harness();
    for (let i = 0; i < MAX_QUEUED + 10; i++) h.sender.push(span(i));
    await vi.advanceTimersByTimeAsync(0);
    expect(h.sent.flatMap((s) => s.spans)).toHaveLength(PER_MINUTE);
    expect(h.sender.dropped).toBeGreaterThanOrEqual(10);
  });

  it("drops what failed, never retries it, and sends as the page hides with keepalive", async () => {
    const h = harness();
    h.setFail(true);
    h.sender.push(span(1));
    await h.sender.flush();
    expect(h.sender.dropped).toBe(1);
    h.setFail(false);
    h.sender.push(span(2));
    await h.sender.flush(true);
    expect(h.sent).toEqual([{ spans: [span(2)], keepalive: true }]);
  });
});
