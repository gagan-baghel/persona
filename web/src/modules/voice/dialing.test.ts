// A call pressed where there is no conversation yet (docs/assistant/voice.md 6.14): the press's audio waits for the
// conversation the page opens, however long that takes, and the conversation's page then has DIALING_TAKE_MS to start
// the call with it. Cancel, a refused start, a new press or the time running out close that audio and leave nothing to
// start; Cancel while the conversation is still being opened shows as hanging up until that start is over (the page
// test, chat/starter-call.test.tsx, sees that state).
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { takeVoiceCall } from "../../lib/voice-request";
import type { VoiceContexts } from "./audio-contexts";
import { dial, DIALING_TAKE_MS, hangUp, takeDialing } from "./dialing";

const toasts = vi.hoisted(() => [] as string[]);
vi.mock("../../ui/atoms", () => ({ toast: (text: string) => void toasts.push(text) }));

const contexts = () => {
  const ctx = () => ({ close: vi.fn(async () => {}), resume: vi.fn(async () => {}) });
  return { capture: ctx(), player: ctx() } as unknown as VoiceContexts & { capture: { close: ReturnType<typeof vi.fn> } };
};

type Opened = { machine_id: string; session_id: string } | null;
const openings: ((c: Opened) => void)[] = [];

/** An `open` the test settles: what the page's start would answer, after as long as the test says. */
function opening() {
  let settle!: (c: Opened) => void;
  let wanted!: () => boolean;
  const open = vi.fn((w: () => boolean) => {
    wanted = w;
    return new Promise<Opened>((r) => {
      settle = r;
      openings.push(r);
    });
  });
  return { open, settle: (c: Opened) => settle(c), wanted: () => wanted() };
}

const flush = () => vi.advanceTimersByTimeAsync(0);

beforeEach(() => {
  vi.useFakeTimers();
  toasts.length = 0;
});
afterEach(async () => {
  hangUp();
  // every start a test left on its way settles, so no call lingers into the next test
  for (const settle of openings.splice(0)) settle(null);
  await flush();
  vi.useRealTimers();
});

describe("a call pressed before its conversation exists", () => {
  it("keeps the press's audio while the conversation takes longer than a hand-off's 20 s to open, then hands it over", async () => {
    const audio = contexts();
    const o = opening();
    dial("Persona", o.open, () => audio);
    expect(o.open).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(45_000); // a cold start of the conversation's computer
    expect(o.wanted()).toBe(true);
    o.settle({ machine_id: "server", session_id: "c1" });
    await flush();
    // the request counts from now: the page still has its full time
    await vi.advanceTimersByTimeAsync(DIALING_TAKE_MS - 1_000);
    expect(takeVoiceCall("server", "c1")).toBe(true);
    expect(takeDialing("server", "c1")).toBe(audio);
    expect(audio.capture.close).not.toHaveBeenCalled(); // the call owns it now
    expect(takeDialing("server", "c1")).toBeUndefined();
  });

  it("hands the audio only to the conversation it opened", async () => {
    const o = opening();
    const audio = contexts();
    dial("Persona", o.open, () => audio);
    o.settle({ machine_id: "server", session_id: "c1" });
    await flush();
    expect(takeDialing("server", "other")).toBeUndefined();
    expect(takeVoiceCall("server", "c1")).toBe(true); // as its page does, before it takes the audio
    expect(takeDialing("server", "c1")).toBe(audio);
  });

  it("hangs up while the conversation opens: no longer wanted, its audio closed once, nothing asked of the page after", async () => {
    const o = opening();
    const audio = contexts();
    const d = dial("Persona", o.open, () => audio);
    hangUp(d);
    expect(o.wanted()).toBe(false);
    expect(audio.capture.close).toHaveBeenCalledTimes(1);
    hangUp(d); // a second Cancel changes nothing
    expect(audio.capture.close).toHaveBeenCalledTimes(1);
    // the hub opened it all the same
    o.settle({ machine_id: "server", session_id: "c1" });
    await flush();
    expect(takeVoiceCall("server", "c1")).toBe(false);
    expect(takeDialing("server", "c1")).toBeUndefined();
  });

  it("takes its request back when cancelled on the conversation's page, so that page does not start it later", async () => {
    const o = opening();
    const audio = contexts();
    const d = dial("Persona", o.open, () => audio);
    o.settle({ machine_id: "server", session_id: "c1" });
    await flush();
    hangUp({ ...d, id: d.id - 1 }); // an earlier press's record ends nothing
    expect(audio.capture.close).not.toHaveBeenCalled();
    hangUp(d);
    expect(audio.capture.close).toHaveBeenCalledTimes(1);
    expect(takeVoiceCall("server", "c1")).toBe(false);
    expect(takeDialing("server", "c1")).toBeUndefined();
  });

  it("ends when the start is refused or fails", async () => {
    const refused = opening();
    const audio = contexts();
    dial("Persona", refused.open, () => audio);
    refused.settle(null);
    await flush();
    expect(audio.capture.close).toHaveBeenCalledTimes(1);
    expect(refused.wanted()).toBe(false);
    const failed = contexts();
    dial("Persona", () => Promise.reject(new Error("offline")), () => failed);
    await flush();
    expect(failed.capture.close).toHaveBeenCalledTimes(1);
  });

  it("ends, and says the call did not start, when the conversation's page never takes it", async () => {
    const o = opening();
    const audio = contexts();
    dial("Persona", o.open, () => audio);
    o.settle({ machine_id: "server", session_id: "c3" });
    await flush();
    expect(toasts).toEqual([]);
    await vi.advanceTimersByTimeAsync(DIALING_TAKE_MS + 1);
    expect(audio.capture.close).toHaveBeenCalledTimes(1);
    expect(takeDialing("server", "c3")).toBeUndefined();
    expect(takeVoiceCall("server", "c3")).toBe(false);
    expect(toasts).toHaveLength(1);
  });

  it("ends the call on its way when another is pressed, taking back the request of one already handed over", async () => {
    const first = contexts();
    const a = opening();
    dial("Persona", a.open, () => first);
    a.settle({ machine_id: "server", session_id: "c4" });
    await flush();
    // pressed again before c4's page took it: c4 must not start a call later without that press's audio
    const second = contexts();
    dial("Persona", opening().open, () => second);
    expect(first.capture.close).toHaveBeenCalledTimes(1);
    expect(takeVoiceCall("server", "c4")).toBe(false);
    expect(second.capture.close).not.toHaveBeenCalled();
  });
});
