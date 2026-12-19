// A queued message pulled back for editing that led with a quote or comments (#29430) puts them back above the input
// as quote bars and comment rows, the way it was composed, never as `> ` lines typed into the words.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DraftEvent } from "../../lib/drafts";
import type { Session } from "../../lib/types";

const { getQuotes, onDraftEvent, setQuotes, withQuoteBlock } = await import("../../lib/drafts");
const { parseQueued } = await import("../../lib/queue");
const { restoreQueued } = await import("./queue-restore");

const KEY = "mac/s-quotes";
const session = { machine_id: "mac", session_id: "s-quotes", cwd: "/code" } as Session;
const words = "Please tidy this up";
const quote = { text: "The earlier reply", from: "Persona" };
const comments = [
  { text: "first passage", comment: { body: "Make it shorter" } },
  { text: "second passage", comment: { body: "Say why" } },
];

let events: DraftEvent[];
let stop: (() => void) | undefined;
const appended = () => events.flatMap((e) => (e.type === "append" ? [e.text] : []));

const storage = new Map<string, string>();
beforeEach(() => {
  storage.clear();
  vi.stubGlobal("localStorage", {
    getItem: (k: string) => storage.get(k) ?? null, setItem: (k: string, v: string) => void storage.set(k, v),
    removeItem: (k: string) => void storage.delete(k), key: (i: number) => [...storage.keys()][i] ?? null,
    get length() { return storage.size; },
  });
  setQuotes(KEY, []);
  events = [];
  stop = onDraftEvent(KEY, (e) => void events.push(e));
});
afterEach(() => {
  stop?.();
  stop = undefined;
  setQuotes(KEY, []);
  vi.unstubAllGlobals();
});

describe("restoreQueued with leading quotes (#29430)", () => {
  it("puts a message quote back in the quote bar and only the words in the box", async () => {
    await restoreQueued(KEY, session, parseQueued(withQuoteBlock(quote, words)));
    expect(appended()).toEqual([words]);
    expect(appended().join("\n")).not.toMatch(/^>/m);
    const list = getQuotes(KEY).list;
    expect(list).toHaveLength(1);
    expect(list[0]).toMatchObject({ text: quote.text });
    expect(list[0].comment).toBeUndefined();
  });

  it("puts comments back as comment rows, in their order, after the quote", async () => {
    await restoreQueued(KEY, session, parseQueued(withQuoteBlock([quote, ...comments], words)));
    expect(appended()).toEqual([words]);
    const list = getQuotes(KEY).list;
    expect(list.map((q) => q.comment?.body ?? null)).toEqual([null, "Make it shorter", "Say why"]);
    expect(list.slice(1).map((q) => q.text)).toEqual(["first passage", "second passage"]);
  });

  it("keeps the comments already above the box and adds the pulled-back ones after them", async () => {
    setQuotes(KEY, [{ id: "mine", text: "my passage", comment: { body: "Mine" } }]);
    await restoreQueued(KEY, session, parseQueued(withQuoteBlock(comments, words)));
    expect(getQuotes(KEY).list.map((q) => q.comment?.body)).toEqual(["Mine", "Make it shorter", "Say why"]);
  });

  it("keeps the box's own quote and leaves the pulled-back quote in the words, its comments still above the box", async () => {
    setQuotes(KEY, [{ id: "own", text: "what I was quoting" }]);
    await restoreQueued(KEY, session, parseQueued(withQuoteBlock([quote, ...comments], words)));
    // a box holds one message quote: the pulled-back one goes back as its `> ` block, so nothing is lost
    expect(appended()).toEqual([withQuoteBlock(quote, words)]);
    const list = getQuotes(KEY).list;
    expect(list.map((q) => [q.text, q.comment?.body ?? null])).toEqual([
      ["what I was quoting", null],
      ["first passage", "Make it shorter"],
      ["second passage", "Say why"],
    ]);
  });

  it("leaves a message with no quotes as it was", async () => {
    await restoreQueued(KEY, session, parseQueued(`${words}\n> not a leading quote`));
    expect(appended()).toEqual([`${words}\n> not a leading quote`]);
    expect(getQuotes(KEY).list).toHaveLength(0);
  });
});
