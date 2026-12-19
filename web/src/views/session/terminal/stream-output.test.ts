// @vitest-environment jsdom
import { Terminal } from "@xterm/xterm";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TerminalFrame } from "../../../lib/terminal";
import { TerminalStreamOutput, type ReplayRequest } from "./stream-output";

function frame(seq: number, data = `output ${seq}`, full = false, epoch = "first"): TerminalFrame {
  return { epoch, seq, full, cols: 80, rows: 24, data: btoa(data) };
}

function fixture(canReplay = true, render?: (bytes: Uint8Array, full: boolean, done: () => void) => void) {
  const writes: string[] = [];
  const parsed: (() => void)[] = [];
  const sentReplay = vi.fn((_request: ReplayRequest) => canReplay);
  const resubscribe = vi.fn();
  const stopLocal = vi.fn();
  const dropLocal = vi.fn();
  const output = new TerminalStreamOutput({
    write: (item, done) => {
      if (render) render(item.bytes, item.full, done);
      else {
        writes.push(new TextDecoder().decode(item.full ? item.bytes.subarray(1) : item.bytes));
        parsed.push(done);
      }
    },
    confirmEpoch: () => {},
    sentReplay, resubscribe, stopLocal, dropLocal,
  });
  const reply = (status: string, end_seq: number, frames: TerminalFrame[], epoch?: string, request_id?: string) => {
    output.onReplay({ status, epoch, end_seq, frames, request_id: request_id ?? sentReplay.mock.lastCall?.[0].request_id });
  };
  output.subscribe(false);
  return { output, writes, parsed, sentReplay, resubscribe, stopLocal, dropLocal, reply };
}

describe("Single pane stream merge and serial xterm writes", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("renders Hub first and merges a Hub frame arriving ahead of local output", () => {
    const { output, writes, parsed, sentReplay, reply } = fixture();
    const generation = output.generation;
    expect(output.local(frame(1, "wrong first frame", true), generation)).toBe(false);
    expect(output.hub(frame(1, "first screen", true))).toBe(true);
    expect(output.localEpoch).toBeNull();
    parsed.shift()!();
    expect(output.localEpoch).toBe("first");
    output.hub(frame(3));
    expect(sentReplay).toHaveBeenCalledWith({ epoch: "first", after_seq: 1, request_id: expect.any(String) });
    expect(output.local(frame(2), generation)).toBe(true);
    expect(output.retained).toEqual({ epoch: "first", seq: 3 });
    expect(output.parsed).toEqual({ epoch: "first", seq: 1 });
    expect(writes).toEqual(["first screen", "output 2"]);
    reply("caught_up", 3, [frame(2), frame(3)], "first");
    parsed.shift()!();
    parsed.shift()!();
    expect(writes).toEqual(["first screen", "output 2", "output 3"]);
    expect(output.parsed).toEqual(output.retained);
  });

  it("deduplicates a late same-epoch full frame and rejects a retired epoch's full frame", () => {
    const { output, writes, parsed } = fixture();
    output.hub(frame(1, "Hub", true));
    parsed.shift()!();
    output.local(frame(2, "fresh snapshot", true), output.generation);
    output.local(frame(3, "current output"), output.generation);
    output.hub(frame(2, "late snapshot", true));
    parsed.shift()!();
    parsed.shift()!();
    output.hub(frame(1, "new epoch", true, "second"));
    expect(output.hub(frame(4, "retired epoch", true))).toBe(false);
    expect(writes).toEqual(["Hub", "fresh snapshot", "current output", "new epoch"]);
  });

  it("rejects an old subscription generation and retains valid bytes across a disconnect", () => {
    const { output, parsed, writes } = fixture();
    const old = output.generation;
    output.hub(frame(1, "screen", true));
    output.local(frame(2), old);
    expect(output.subscribe(true)).toEqual({ epoch: "first", seq: 2 });
    expect(output.local(frame(3, "old generation"), old)).toBe(false);
    expect(output.local(frame(3, "no Hub confirmation"), output.generation)).toBe(false);
    output.hub(frame(3));
    parsed.shift()!();
    parsed.shift()!();
    expect(writes).toEqual(["screen", "output 2", "output 3"]);
  });

  it("preserves UTF-8 and VT fragments across transports and aborts a fragment for a rebuild", async () => {
    const term = new Terminal({ allowProposedApi: true });
    const { output } = fixture(true, (bytes, full, done) => {
      if (full) term.reset();
      term.write(bytes, done);
    });
    try {
      output.hub(frame(1, "", true));
      await vi.advanceTimersByTimeAsync(20);
      output.local(frame(2, "\xe7\x8c"), output.generation);
      output.hub(frame(3, "\xab\x1b[2;")); // the tail of 猫 and the start of a CSI position
      output.local(frame(4, "4HX"), output.generation);
      await vi.advanceTimersByTimeAsync(20);
      expect(term.buffer.active.getLine(0)?.translateToString(true)).toBe("猫");
      expect(term.buffer.active.getLine(1)?.translateToString(true)).toBe("   X");
      output.hub(frame(5, "\x1b]0;unfinished title\xe7"));
      output.hub(frame(1, "rebuilt", true, "second"));
      await vi.advanceTimersByTimeAsync(20);
      expect(term.buffer.active.getLine(0)?.translateToString(true)).toBe("rebuilt");
      expect(output.parsed).toEqual({ epoch: "second", seq: 1 });
    } finally {
      term.dispose();
    }
  });

  it("bounds paused output, drops local overflow, and replays from the last retained frame on resume", () => {
    const { output, writes, parsed, sentReplay, reply } = fixture();
    output.hub(frame(1, "Hub", true));
    parsed.shift()!();
    output.pause();
    for (let seq = 2; seq <= 4097; seq++) expect(output.local(frame(seq, ""), output.generation)).toBe(true);
    expect(output.local(frame(4098, "overflow"), output.generation)).toBe(false);
    output.localDropped();
    expect(output.localEpoch).toBeNull();
    expect(output.retained).toEqual({ epoch: "first", seq: 4097 });
    expect(output.parsed).toEqual({ epoch: "first", seq: 1 });
    expect(writes).toEqual(["Hub"]);
    expect(sentReplay).not.toHaveBeenCalled();
    output.resume();
    parsed.shift()!();
    expect(sentReplay).toHaveBeenCalledWith({ epoch: "first", after_seq: 4097, request_id: expect.any(String) });
    reply("caught_up", 4098, [frame(4098, "restored")], "first");
    while (parsed.length) parsed.shift()!();
    expect(writes.at(-1)).toBe("restored");
    expect(output.parsed).toEqual({ epoch: "first", seq: 4098 });
  });

  it("keeps the screen during local EOF and uses live Hub data to fill the missing tail", () => {
    const { output, writes, parsed, sentReplay, resubscribe } = fixture();
    output.hub(frame(1, "screen", true));
    parsed.shift()!();
    output.local(frame(2), output.generation);
    output.localDropped();
    output.hub(frame(2, "duplicate"));
    output.hub(frame(3));
    parsed.shift()!();
    expect(writes).toEqual(["screen", "output 2", "output 3"]);
    expect(sentReplay).not.toHaveBeenCalled();
    expect(resubscribe).not.toHaveBeenCalled();
  });

  it("accepts an empty caught-up reply while Hub is still behind the reported local gap", () => {
    const { output, reply, sentReplay, resubscribe } = fixture();
    output.hub(frame(1, "screen", true));
    expect(output.local(frame(3), output.generation)).toBe(false);
    output.localDropped();
    reply("caught_up", 1, [], "first");
    vi.advanceTimersByTime(2000);
    expect(sentReplay).toHaveBeenCalledTimes(1);
    expect(resubscribe).not.toHaveBeenCalled();
    output.hub(frame(2));
    output.hub(frame(3));
    expect(output.retained?.seq).toBe(3);
  });

  it("keeps the parsed/retained screen when a stale full rebuild trails a local-ahead cursor", () => {
    const { output, writes, parsed, reply } = fixture();
    output.hub(frame(1, "screen", true));
    output.local(frame(2), output.generation);
    output.local(frame(4), output.generation);
    output.localDropped();
    reply("full_rebuild", 1, [frame(1, "stale screen", true)], "first");
    parsed.shift()!();
    expect(writes).toEqual(["screen", "output 2"]);
    expect(output.retained?.seq).toBe(2);
  });

  it("rebuilds from a newer full snapshot and reconciles Hub frames held across the gap", () => {
    const { output, writes, parsed, reply } = fixture();
    output.hub(frame(1, "screen", true));
    parsed.shift()!();
    output.hub(frame(6));
    reply("full_rebuild", 5, [frame(4, "rebuild", true), frame(5)], "first");
    while (parsed.length) parsed.shift()!();
    expect(writes).toEqual(["screen", "rebuild", "output 5", "output 6"]);
    expect(output.parsed?.seq).toBe(6);
  });

  it("scopes watch-gone and timed-out replies to the requesting generation", () => {
    const { output, sentReplay, resubscribe, reply } = fixture();
    output.hub(frame(1, "screen", true));
    output.hub(frame(4));
    const previous = sentReplay.mock.lastCall![0].request_id;
    output.subscribe(true);
    output.hub(frame(4));
    reply("watch_gone", 0, [], undefined, previous);
    expect(resubscribe).not.toHaveBeenCalled();
    reply("watch_gone", 0, []);
    expect(resubscribe).toHaveBeenCalledExactlyOnceWith(true);
    output.subscribe(true);
    output.hub(frame(4));
    vi.advanceTimersByTime(1500);
    expect(resubscribe).toHaveBeenLastCalledWith(false);
  });

  it("recovers through an ordinary subscription when Hub lacks replay", () => {
    const { output, resubscribe } = fixture(false);
    output.hub(frame(1, "screen", true));
    output.hub(frame(4));
    expect(resubscribe).toHaveBeenCalledExactlyOnceWith(false);
    output.subscribe(false, true);
    expect(output.hub(frame(1, "overlapping snapshot", true))).toBe(false);
    expect(output.hub(frame(5))).toBe(false);
    expect(output.hub(frame(6))).toBe(false);
    expect(resubscribe).toHaveBeenCalledTimes(1);
    expect(output.hub(frame(7, "new baseline", true))).toBe(true);
    expect(output.retained?.seq).toBe(7);
  });
});
