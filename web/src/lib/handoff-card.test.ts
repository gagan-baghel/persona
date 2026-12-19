import { afterEach, describe, expect, it } from "vitest";
import { conversationWrapUps, handoffCardBody, handoffCardState, wrapUpItems, wrapUpWait, type HandoffCardBody } from "./handoff-card";
import type { FeedItem } from "./feed";
import type { InboxItem } from "./inbox";
import type { Scope } from "./current-assistant";
import { resetManagerChoice, setRosterDefault } from "./manager-choice";

// A hand-off conversation's write-back card (#5932): the item, not the card, says whether it can still be sent.
const card: HandoffCardBody = { version: 2, kind: "reply", text: "周五上午给你", recap: "示例客户要报价", title: "示例客户", source: "lark" };
const item = (patch: Partial<InboxItem> = {}): InboxItem =>
  ({
    id: "lark:f1:100", source: "lark", kind: "dm", title: "示例客户", preview: "", count: 1, tier: "action",
    suggestion: { version: 2, kind: "reply", text: "周五上午给你", conversation: { machine_id: "server", session_id: "m1" } },
    handoffs: [{ machine_id: "server", session_id: "m1", at: "2026-11-13T09:00:00Z" }],
    ...patch,
  }) as InboxItem;

describe("a hand-off card's state", () => {
  it("is live while the item's suggestion is this version from this conversation", () => {
    expect(handoffCardState(card, "m1", item(), true)).toEqual({ state: "live" });
  });

  it("is replaced by a newer suggestion, one from elsewhere, or none (turned down)", () => {
    expect(handoffCardState(card, "m1", item({ suggestion: { version: 3, kind: "reply", text: "x", conversation: { machine_id: "server", session_id: "m1" } } }), true).state).toBe("replaced");
    expect(handoffCardState(card, "m1", item({ suggestion: { version: 2, kind: "reply", text: "x" } }), true).state).toBe("replaced");
    expect(handoffCardState(card, "m1", item({ suggestion: undefined }), true).state).toBe("replaced");
  });

  it("says what went out once the confirmed reply was sent, and that the user answered at the source", () => {
    const sent = item({ done_at: "2026-11-13T10:00:00Z", done_by: "replied", suggestion: undefined, chain: [{ id: "c1", kind: "confirmed", text: "你确认了", detail: "周五上午给你（改过）" }] });
    expect(handoffCardState(card, "m1", sent, true)).toEqual({ state: "sent", text: "周五上午给你（改过）" });
    const self = item({ done_at: "2026-11-13T10:00:00Z", done_by: "replied", suggestion: undefined, chain: [{ id: "c1", kind: "self_replied", text: "你在飞书回复了" }] });
    expect(handoffCardState(card, "m1", self, true).state).toBe("self");
  });

  it("is filed when the item was handled another way, and only the newest card says how it ended", () => {
    const done = item({ done_at: "2026-11-13T10:00:00Z", done_by: "user", suggestion: undefined });
    expect(handoffCardState(card, "m1", done, true).state).toBe("filed");
    expect(handoffCardState(card, "m1", done, false).state).toBe("replaced");
  });

  it("is unknown without the item", () => {
    expect(handoffCardState(card, "m1", undefined, true).state).toBe("unknown");
  });

  it("reads the body, and none without its version and text", () => {
    const feed = (body: Record<string, unknown>): FeedItem => ({ id: "f1", conversation: "m1", at: "2026-11-13T09:00:00Z", kind: "inbox_suggestion", ref: "lark:f1:100", body });
    expect(handoffCardBody(feed({ ...card }))?.version).toBe(2);
    expect(handoffCardBody(feed({ text: "x" }))).toBeUndefined();
  });
});

describe("Wrap up items", () => {
  it("are the open items handed to this conversation, newest hand-off first, two at most", () => {
    const handed = (id: string, at: string, sid = "m1", done = false) =>
      item({ id, title: id, handoffs: [{ machine_id: "server", session_id: sid, at }], done_at: done ? at : undefined });
    const items = [
      handed("a", "2026-11-13T08:00:00Z"),
      handed("b", "2026-11-13T09:00:00Z"),
      handed("c", "2026-11-13T07:00:00Z"),
      handed("done", "2026-11-13T10:00:00Z", "m1", true),
      handed("other", "2026-11-13T10:00:00Z", "m2"),
      item({ id: "plain", handoffs: undefined }),
    ];
    expect(wrapUpItems(items, "m1").map((x) => x.id)).toEqual(["b", "a"]);
    expect(wrapUpItems(items, "m3")).toEqual([]);
  });

  it("leave out an item handled with nothing waiting, and keep one whose suggestion waits or that is still worked on", () => {
    const handed = (id: string, patch: Partial<InboxItem>) => item({ id, title: id, ...patch });
    const items = [
      handed("handled", { suggestion: undefined, handling: { state: "done" } }),
      handed("to-send", { handling: { state: "done" } }),
      handed("working", { suggestion: undefined, handling: { state: "agent" } }),
    ];
    expect(wrapUpItems(items, "m1").map((x) => x.id).sort()).toEqual(["to-send", "working"]);
  });

  it("say what waits: a reply to send, anything else to confirm, nothing without a suggestion", () => {
    expect(wrapUpWait(item())).toBe("send");
    expect(wrapUpWait(item({ suggestion: { version: 3, kind: "conclusion", text: "x" } }))).toBe("confirm");
    expect(wrapUpWait(item({ suggestion: { version: 3, kind: "agent", text: "x" } }))).toBe("confirm");
    expect(wrapUpWait(item({ suggestion: undefined }))).toBeUndefined();
  });
});

describe("the Wrap up entry's list (#24989)", () => {
  const handed = (id: string, at: string, patch: Partial<InboxItem> = {}) =>
    item({ id, title: id, handoffs: [{ machine_id: "server", session_id: "m1", at }], ...patch });
  // one assistant: scoped() keeps every item, so these cases are about the lists, not the scope
  const every: Scope = { several: false, id: "home", manager: null, has: () => true };

  afterEach(resetManagerChoice);

  it("adds a routed item only the history still holds, and counts an item in both lists once", () => {
    const inList = handed("a", "2026-11-13T08:00:00Z");
    const onlyHistory = handed("b", "2026-11-13T09:00:00Z");
    const rows = conversationWrapUps([inList, { ...inList }], [{ ...inList }, onlyHistory], every, "m1");
    expect(rows.map((x) => x.id)).toEqual(["b", "a"]);
  });

  it("leaves out a routed item that is already done, and anything handed to another conversation", () => {
    const done = item({ id: "done", title: "done", handoffs: [{ machine_id: "server", session_id: "m1", at: "2026-11-13T10:00:00Z" }], done_at: "2026-11-13T10:00:00Z" });
    const elsewhere = item({ id: "other", title: "other", handoffs: [{ machine_id: "server", session_id: "m2", at: "2026-11-13T10:00:00Z" }] });
    expect(conversationWrapUps([], [done, elsewhere], every, "m1")).toEqual([]);
  });

  it("is what the capsule counts: the same list the tray draws", () => {
    const rows = [handed("a", "2026-11-13T08:00:00Z"), handed("b", "2026-11-13T09:00:00Z")];
    expect(conversationWrapUps(rows, [], every, "m1")).toEqual(wrapUpItems(rows, "m1"));
  });

  it("keeps equal ids from different managers distinct and applies the current scope", () => {
    const first = handed("shared", "2026-11-13T08:00:00Z", { manager: "first" });
    const second = handed("shared", "2026-11-13T09:00:00Z", { manager: "second" });
    const scope = { ...every, several: true, id: "second", has: (manager?: string) => manager === "second" };

    expect(conversationWrapUps([first], [second], every, "m1")).toEqual([second, first]);
    expect(conversationWrapUps([first], [second], scope, "m1")).toEqual([second]);
  });

  it("treats omitted and empty managers as the current roster default", () => {
    setRosterDefault("primary");
    const unstamped = handed("shared", "2026-11-13T08:00:00Z");
    const explicit = handed("shared", "2026-11-13T09:00:00Z", { manager: "primary" });
    const empty = handed("shared", "2026-11-13T10:00:00Z", { manager: "" });

    expect(conversationWrapUps([unstamped, explicit, empty], [], every, "m1")).toEqual([unstamped]);
    expect(conversationWrapUps([explicit], [unstamped, empty], every, "m1")).toEqual([explicit]);
  });

  it("prefers the current item to a newer hand-off timestamp in history", () => {
    const current = handed("shared", "2026-11-13T08:00:00Z", { title: "Current title" });
    const stale = handed("shared", "2026-11-13T10:00:00Z", { title: "Old title" });
    const routed = handed("routed", "2026-11-13T09:00:00Z");

    expect(conversationWrapUps([current], [stale, routed], every, "m1")).toEqual([routed, current]);
  });

  it.each<[string, Partial<InboxItem>]>([
    ["closed", { done_at: "2026-11-13T10:00:00Z" }],
    ["no longer handed to the conversation", { handoffs: [{ machine_id: "server", session_id: "m2" }] }],
    ["handled without a suggestion", { handling: { state: "done" }, suggestion: undefined }],
  ])("keeps an older history entry hidden when its current item is %s", (_state, patch) => {
    const stale = handed("shared", "2026-11-13T08:00:00Z");
    expect(conversationWrapUps([{ ...stale, ...patch }], [stale], every, "m1")).toEqual([]);
  });

  it("uses the first scoped version even when a later duplicate could wrap up", () => {
    const current = handed("shared", "2026-11-13T09:00:00Z");
    const earlier = { ...current, handoffs: undefined };

    expect(conversationWrapUps([earlier, current], [], every, "m1")).toEqual([]);
    expect(conversationWrapUps([], [earlier, current], every, "m1")).toEqual([]);
    expect(conversationWrapUps([], [{ ...earlier, done_at: "2026-11-13T10:00:00Z" }, current], every, "m1")).toEqual([current]);
  });

  it("scopes duplicates within a source before keeping the first version", () => {
    setRosterDefault("primary");
    const unstamped = handed("shared", "2026-11-13T08:00:00Z");
    const explicit = handed("shared", "2026-11-13T09:00:00Z", { manager: "primary" });
    const scope = { ...every, several: true, id: "primary", has: (manager?: string) => manager === "primary" };

    expect(conversationWrapUps([unstamped, explicit], [], scope, "m1")).toEqual([explicit]);
    expect(conversationWrapUps([unstamped], [explicit], scope, "m1")).toEqual([]);
  });

  it("keeps the two latest hand-offs across both sources and preserves list order on ties", () => {
    const oldest = handed("oldest", "2026-11-13T07:00:00Z");
    const first = handed("first", "2026-11-13T09:00:00Z");
    const tied = handed("tied", "2026-11-13T09:00:00Z");
    const newest = handed("newest", "2026-11-13T12:00:00Z");
    const handedAgain = handed("again", "2026-11-13T11:00:00Z", {
      handoffs: [
        { machine_id: "server", session_id: "m1", at: "2026-11-13T11:00:00Z" },
        { machine_id: "server", session_id: "m1", at: "2026-11-13T08:00:00Z" },
        { machine_id: "server", session_id: "m2", at: "2026-11-13T13:00:00Z" },
      ],
    });

    expect(conversationWrapUps([oldest, first, handedAgain], [tied, newest], every, "m1")).toEqual([newest, first]);
  });

  it("does linear work on 5,000 open items and scopes only matching identities", () => {
    const current = handed("current", "2026-11-13T08:00:00Z");
    const routed = handed("routed", "2026-11-13T09:00:00Z");
    const unrelated = item({ handoffs: [{ machine_id: "server", session_id: "m2" }], suggestion: undefined });
    const select = (size: number) => {
      let idReads = 0;
      let scopeChecks = 0;
      const open = Array.from({ length: size }, (_, index) => {
        const id = `other-${index}`;
        return {
          ...unrelated,
          get id() {
            idReads++;
            return id;
          },
        };
      });
      const scope = {
        ...every,
        several: true,
        has: () => {
          scopeChecks++;
          return true;
        },
      };
      const rows = conversationWrapUps([...open, current], [...open, routed], scope, "m1");
      return { rows, idReads, scopeChecks };
    };

    const small = select(2_500);
    const large = select(5_000);
    expect(large.rows).toEqual([routed, current]);
    // Count work so runner speed and other processes cannot affect the result.
    expect(large.idReads).toBeLessThanOrEqual(20_000);
    expect(large.idReads).toBeLessThanOrEqual(2 * small.idReads);
    expect(large.scopeChecks).toBe(2);
  });
});
