// @vitest-environment jsdom
// The reply translation client against a scripted hub (docs/protocol/protocol.md, the /api/v1/translate/message
// `stream` row): the events it takes, the replies it puts together, polling, stopping, busy models and failures.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const request = vi.hoisted(() => vi.fn());
vi.mock("./api", async (original) => ({ ...await original<typeof import("./api")>(), api: request }));

import { initI18n } from "../i18n";
import { ApiError, setToken } from "./api";
import {
  bilingualText, copiedText, installSlots, layoutMatches, replyTranslationEntry, resetReplyTranslationsForTests, translatedText,
  type ReplyTranslationEntry, type TranslationBlock,
} from "./reply-translation-stream";

const reply = "# Install\n\nRun `npm i` first.\n\n> quoted line\n> next line\n\n| A | B |\n|---|---|\n| one | two |\n\n```sh\nmake\n```\n";
const blocks: TranslationBlock[] = [
  { id: "1", kind: "heading", prefix: "# ", source: "Install" },
  { id: "2", kind: "paragraph", prefix: "\n\n", source: "Run `npm i` first." },
  { id: "3", kind: "quote", prefix: "\n\n> ", source: "quoted line\n> next line", cont: "> " },
  { id: "4", kind: "cell", prefix: "\n\n| ", source: "A" },
  { id: "5", kind: "cell", prefix: " | ", source: "B" },
  { id: "6", kind: "cell", prefix: " |\n|---|---|\n| ", source: "one" },
  { id: "7", kind: "cell", prefix: " | ", source: "two" },
];
const suffix = " |\n\n```sh\nmake\n```\n";
const start = { type: "start", target: "zh-Hans", blocks, suffix };

/** A hub that answers the start with `first` events and each poll with the next batch; it records what was sent. */
function hub(first: unknown[], ...polls: (unknown[] | Error)[]) {
  const sent: Record<string, unknown>[] = [];
  let next = first.length;
  request.mockImplementation(async (_path: string, init: { json: Record<string, unknown>; signal?: AbortSignal }) => {
    sent.push(init.json);
    if (init.json.cancel) return { id: init.json.id, events: [], next };
    if (init.json.stream) return { id: "t1", events: first, next };
    const batch = polls.shift();
    if (batch instanceof Error) throw batch;
    if (!batch) return new Promise(() => {}); // held: nothing more
    next += batch.length;
    return { id: "t1", events: batch, next };
  });
  return sent;
}

const tick = () => new Promise((done) => setTimeout(done, 0));
async function until(entry: ReplyTranslationEntry, phase: string) {
  await vi.waitFor(() => expect(entry.phase).toBe(phase));
}

beforeEach(async () => {
  await initI18n("en");
  resetReplyTranslationsForTests();
  setToken(`stream-${Math.random()}`);
  request.mockReset();
});
afterEach(() => vi.useRealTimers());

describe("events", () => {
  it("takes the layout, the pieces and the ends, polling with the cursor until done", async () => {
    const sent = hub([start, { type: "end", id: "4", text: "甲" }],
      [{ type: "delta", id: "1", text: "安" }, { type: "delta", id: "1", text: "装" }],
      [{ type: "end", id: "1", text: "安装" }, { type: "delta", id: "2", text: "先运行" }],
      [{ type: "end", id: "2", text: "先运行 `npm i`。" }, { type: "end", id: "3", text: "引用的行\n下一行" }, { type: "end", id: "5", kept: true },
        { type: "end", id: "6", text: "一 | 壹" }, { type: "end", id: "7", text: "二" }, { type: "done" }]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "done");
    expect(sent.map((s) => s.after ?? s.stream)).toEqual([true, 2, 4, 6]);
    expect(layoutMatches(entry)).toBe(true);
    expect(translatedText(entry)).toBe("# 安装\n\n先运行 `npm i`。\n\n> 引用的行\n> 下一行\n\n| 甲 | B |\n|---|---|\n| 一 | 壹 | 二 |\n\n```sh\nmake\n```\n");
  });

  it("grows Translation only in order: the blocks up to the one still coming, what came of it included", async () => {
    hub([start, { type: "end", id: "3", text: "引用" }], [{ type: "end", id: "1", text: "安装" }, { type: "delta", id: "2", text: "先" }]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.waitFor(() => expect(entry.texts.get("2")).toBe("先"));
    expect(translatedText(entry)).toBe("# 安装\n\n先");
    expect(entry.running).toBe(true);
  });

  it("puts a placeholder after every block for Bilingual, a space before it so a web address keeps its end", () => {
    hub([start]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.blocks = blocks;
    entry.suffix = suffix;
    const text = bilingualText(entry);
    expect(text.replace(/(\d+)/g, "[$1]")).toBe(
      "# Install [1]\n\nRun `npm i` first. [2]\n\n> quoted line\n> next line [3]\n\n| A [4] | B [5] |\n|---|---|\n| one [6] | two [7] |\n\n```sh\nmake\n```\n");
  });

  it("copies what shows: Bilingual's original with each translation after its block, Translation only's reply", async () => {
    hub([start, { type: "end", id: "1", text: "安装" }, { type: "end", id: "3", text: "引用\n下一行" }, { type: "end", id: "4", text: "甲" }, { type: "done" }]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "done");
    entry.setMode("bilingual");
    expect(copiedText(entry)).toBe("# Install\n安装\n\nRun `npm i` first.\n\n> quoted line\n> next line\n> 引用\n> 下一行\n\n| A<br>甲 | B |\n|---|---|\n| one | two |\n\n```sh\nmake\n```\n");
    entry.setMode("translation");
    expect(copiedText(entry)).toBe(translatedText(entry));
    expect(entry.copied()).toBe(translatedText(entry));
  });

  it("shows an older manager's whole translation", async () => {
    request.mockResolvedValue({ text: "整段译文" });
    const entry = replyTranslationEntry("Whole reply", "zh-Hans", "assistant");
    entry.show();
    await until(entry, "done");
    expect([entry.whole, translatedText(entry), copiedText(entry), entry.blocks]).toEqual(["整段译文", "整段译文", "整段译文", null]);
  });

  it("asks the model nothing for a reply already in the language: no blocks, done", async () => {
    hub([{ type: "start", target: "zh-Hans", blocks: [], suffix: "全是中文。" }, { type: "done" }]);
    const entry = replyTranslationEntry("全是中文。", "zh-Hans", "assistant");
    entry.show();
    await until(entry, "done");
    expect([entry.blocks, layoutMatches(entry), translatedText(entry)]).toEqual([[], true, "全是中文。"]);
  });
});

describe("stopping", () => {
  it("cancels on the hub and stops asking when hidden; shown again, it starts over from what the hub kept", async () => {
    const sent = hub([start], [{ type: "end", id: "1", text: "安装" }, { type: "delta", id: "2", text: "半" }]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.waitFor(() => expect(entry.texts.get("2")).toBe("半"));
    const signal = (request.mock.calls.at(-1)![1] as { signal: AbortSignal }).signal;
    entry.hide();
    expect(signal.aborted).toBe(true);
    expect(sent.at(-1)).toEqual({ id: "t1", cancel: true });
    expect([entry.phase, entry.texts.get("1"), entry.texts.has("2")]).toEqual(["stopped", "安装", false]);
    entry.show();
    expect(sent.at(-1)).toMatchObject({ stream: true });
  });

  it("stops when its last view goes, a tick later, but not when a view comes back at once", async () => {
    const sent = hub([start]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.waitFor(() => expect(entry.phase).toBe("streaming"));
    let detach = entry.attach();
    detach();
    detach = entry.attach(); // React's development check draws it again at once
    await tick();
    expect(entry.running).toBe(true);
    detach();
    detach();
    await tick();
    expect(entry.phase).toBe("stopped");
    expect(sent.filter((s) => s.cancel)).toEqual([{ id: "t1", cancel: true }]);
  });

  it("cancels a translation whose start came back after it was stopped", async () => {
    let answer!: (v: unknown) => void;
    const sent: unknown[] = [];
    request.mockImplementation(async (_p: string, init: { json: unknown }) => {
      sent.push(init.json);
      return (init.json as { stream?: boolean }).stream ? new Promise((done) => { answer = done; }) : {};
    });
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    entry.hide();
    answer({ id: "late", events: [start], next: 1 });
    await vi.waitFor(() => expect(sent.at(-1)).toEqual({ id: "late", cancel: true }));
    expect(entry.blocks).toBeNull();
  });

  it("tells the hub with keepalive when the page goes away", async () => {
    hub([start]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.waitFor(() => expect(entry.phase).toBe("streaming"));
    window.dispatchEvent(new Event("pagehide"));
    expect(request.mock.calls.at(-1)).toEqual(["/translate/message", expect.objectContaining({ json: { id: "t1", cancel: true }, keepalive: true })]);
  });

  it("drops what it has when the signed-in owner changes", async () => {
    hub([start]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.waitFor(() => expect(entry.phase).toBe("streaming"));
    setToken("someone-else");
    expect(entry.phase).toBe("stopped");
    expect(replyTranslationEntry(reply, "zh-Hans", "assistant")).not.toBe(entry);
  });
});

describe("failures", () => {
  const busy = (seconds: number) => new ApiError(429, "The model is busy.", { code: "model_busy", error: "The model is busy." }, true, undefined, "/translate/message", seconds);

  it("waits out a busy model once, its words shown meanwhile, then asks again", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    let calls = 0;
    request.mockImplementation(async (_p: string, init: { json: { stream?: boolean } }) => {
      if (init.json.stream && ++calls === 1) throw busy(2);
      return init.json.stream ? { id: "t1", events: [start, { type: "done" }], next: 2 } : {};
    });
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.advanceTimersByTimeAsync(0);
    expect([entry.notice, entry.phase]).toEqual(["The model is busy.", "starting"]);
    await vi.advanceTimersByTimeAsync(1999);
    expect(calls).toBe(1);
    await vi.advanceTimersByTimeAsync(1);
    await until(entry, "done");
    expect([calls, entry.notice, entry.error]).toEqual([2, undefined, undefined]);
  });

  it("fails on a second busy answer, and at once on a pause longer than a minute", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    hub([start], [{ type: "error", code: "model_busy", error: "Busy.", retry_after: 1 }]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.advanceTimersByTimeAsync(0);
    expect(entry.notice).toBe("Busy.");
    request.mockImplementation(async () => ({ id: "t2", events: [start, { type: "error", code: "model_busy", error: "Still busy.", retry_after: 1 }], next: 2 }));
    await vi.advanceTimersByTimeAsync(1000);
    await until(entry, "failed");
    expect(entry.error).toBe("Still busy.");
    request.mockRejectedValue(busy(120));
    const long = replyTranslationEntry("Another reply", "zh-Hans", "assistant");
    long.show();
    await until(long, "failed");
    expect(long.error).toBe("The model is busy.");
  });

  it("keeps the blocks that ended when the translation fails, drops a block cut short, and says why", async () => {
    hub([start], [{ type: "end", id: "1", text: "安装" }, { type: "delta", id: "2", text: "半句" }, { type: "error", code: "internal", error: "The model went away." }]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "failed");
    expect([entry.error, entry.texts.get("1"), entry.texts.has("2"), entry.visible]).toEqual(["The model went away.", "安装", false, true]);
    expect(translatedText(entry)).toBe(`# 安装\n\nRun \`npm i\` first.\n\n> quoted line\n> next line\n\n| A | B |\n|---|---|\n| one | two${suffix}`);
  });

  it("is not visible when it failed before anything came", async () => {
    request.mockRejectedValue(new Error("Offline"));
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "failed");
    expect([entry.visible, entry.hasText]).toEqual([false, false]);
  });

  it("starts over when the hub let the translation go", async () => {
    let starts = 0;
    request.mockImplementation(async (_p: string, init: { json: { stream?: boolean } }) => {
      if (init.json.stream) return ++starts === 1 ? { id: "gone", events: [start], next: 1 } : { id: "t2", events: [start, { type: "done" }], next: 2 };
      throw new ApiError(404, "gone", { code: "translation_gone", error: "gone" }, true, undefined, "/translate/message");
    });
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "done");
    expect(starts).toBe(2);
  });

  it("asks again after a dropped connection, up to three times", async () => {
    const dropped = () => new TypeError("Failed to fetch");
    hub([start], dropped(), dropped(), dropped(), [{ type: "done" }]);
    const ok = replyTranslationEntry(reply, "zh-Hans", "assistant");
    ok.show();
    await vi.waitFor(() => expect(ok.phase).toBe("done"), { timeout: 5000 });
    hub([start], dropped(), dropped(), dropped(), dropped());
    const failed = replyTranslationEntry("Another reply", "zh-Hans", "assistant");
    failed.show();
    await vi.waitFor(() => expect(failed.phase).toBe("failed"), { timeout: 5000 });
  });

  it("exits running state and drops partial text when the hub cancels the translation", async () => {
    hub([start], [{ type: "delta", id: "1", text: "半" }, { type: "error", code: "cancelled" }]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "stopped");
    expect(entry.running).toBe(false);
    expect(entry.texts.has("1")).toBe(false);

    // Calling show() again can restart after hub-initiated cancellation.
    hub([start, { type: "end", id: "1", text: "安装" }, { type: "done" }]);
    entry.show();
    await until(entry, "done");
    expect(entry.texts.get("1")).toBe("安装");
  });

  it("caps translation_gone restarts instead of looping forever", async () => {
    let starts = 0;
    request.mockImplementation(async (_p: string, init: { json: { stream?: boolean } }) => {
      if (init.json.stream) {
        if (++starts > 5) throw new Error("unbounded translation_gone retry loop");
        return { id: `gone-${starts}`, events: [start], next: 1 };
      }
      throw new ApiError(404, "gone", { code: "translation_gone", error: "gone" }, true, undefined, "/translate/message");
    });
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "failed");
    expect(starts).toBe(2);
    expect(entry.error).toContain("gone");
  });

  it("cancels a pending detach stop timer when stopped and restarted before the tick fires", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    hub([start]);
    const entry = replyTranslationEntry(reply, "zh-Hans", "assistant");
    entry.show();
    await vi.advanceTimersByTimeAsync(0);
    expect(entry.phase).toBe("streaming");

    const detach = entry.attach();
    detach(); // schedules deferred stop timer for this run
    entry.hide();
    expect(entry.phase).toBe("stopped");

    hub([start]);
    entry.show();
    await vi.advanceTimersByTimeAsync(0);
    expect(entry.running).toBe(true);
    expect(entry.phase).toBe("streaming");
  });

  it("invalidates cached bilingual override, unplaced flag, and stale block IDs when a restarted run changes layout", async () => {
    installSlots({ rehype: [], components: () => ({}) });
    const text = "Hello world";
    const start1 = {
      type: "start",
      target: "zh-Hans",
      blocks: [{ id: "old1", kind: "paragraph", prefix: "", source: text }],
      suffix: "",
    };
    const start2 = {
      type: "start",
      target: "zh-Hans",
      blocks: [{ id: "new1", kind: "paragraph", prefix: "", source: text }],
      suffix: "",
    };
    hub([start1, { type: "end", id: "old1", text: "旧" }], [{ type: "error", code: "internal", error: "boom" }]);
    const entry = replyTranslationEntry(text, "zh-Hans", "assistant");
    entry.show();
    await until(entry, "failed");
    expect(entry.override?.text).toContain("old1");
    entry.notPlaced();
    expect(entry.inPlace).toBe(true);

    hub([start2, { type: "end", id: "new1", text: "新" }, { type: "done" }]);
    entry.show();
    await until(entry, "done");
    expect(entry.inPlace).toBe(false);
    expect(entry.override?.text).toContain("new1");
    expect(entry.override?.text).not.toContain("old1");
    expect(entry.texts.has("old1")).toBe(false);
    expect(entry.ended.has("old1")).toBe(false);
  });
});
