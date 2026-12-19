import { describe, expect, it } from "vitest";
import {
  conversationGroups,
  groupConversations,
  groupsSupported,
  nextGroupColor,
  sameTags,
  tagGroupFoldKey,
  withPendingTags,
} from "./conversation-groups";
import { groupOf, moveGroupTo, movedTags, tagGroupFoldedCounts } from "./conversation-group-actions";
import type { ConversationGroup, Session } from "./types";

const chat = (session_id: string, extra: Partial<Session> = {}): Session => ({
  machine_id: "hub",
  session_id,
  title: session_id,
  cwd: "/persona",
  status: "idle",
  state: "idle",
  assistant: true,
  ...extra,
});
const g = (tag: string, color: ConversationGroup["color"] = "blue"): ConversationGroup => ({ tag, color });

describe("conversation groups", () => {
  it("reads the hub's effective list, including null plus legacy filters, while an explicit empty list stays empty", () => {
    expect(conversationGroups({ conversation_groups: [g("trip", "pink")], conversation_tag_filters: ["planning"] })).toEqual([g("trip", "pink")]);
    expect(conversationGroups({ conversation_groups: null, conversation_tag_filters: ["planning"] })).toEqual([g("planning", "blue")]);
    expect(conversationGroups({ conversation_groups: [], conversation_tag_filters: ["planning"] })).toEqual([]);
    expect(conversationGroups({ conversation_tag_filters: [" planning ", "trip", "planning", ""] })).toEqual([g("planning", "blue"), g("trip", "green")]);
    expect(conversationGroups(null)).toEqual([]);
    expect(groupsSupported({ conversation_groups: null, conversation_groups_conditional: true })).toBe(true);
    expect(groupsSupported({ conversation_groups: null })).toBe(false);
    expect(groupsSupported({})).toBe(false);
  });

  it("derives an unset conditional list from the first 20 filter entries without trimming, sorting or deduplicating", () => {
    const filters = [" a ", "a", "a", ...Array.from({ length: 20 }, (_, i) => String(i))];
    const effective = conversationGroups({ conversation_groups_conditional: true, conversation_tag_filters: filters });
    expect(effective.map(g => g.tag)).toEqual(filters.slice(0, 20));
    expect(effective.slice(0, 3).map(g => g.color)).toEqual(["blue", "green", "amber"]);
  });

  it("gives a new group the first color nobody has, blue first and gray last, as the hub does", () => {
    expect(nextGroupColor([])).toBe("blue");
    expect(nextGroupColor([g("a", "blue"), g("b", "pink")])).toBe("green");
    const all = (["gray", "blue", "green", "amber", "orange", "pink", "purple", "teal"] as const).map((c) => g(c, c));
    expect(nextGroupColor(all)).toBe("blue");
    expect(nextGroupColor(all.filter((x) => x.color !== "gray"))).toBe("gray");
  });

  it("puts each chat in the first group of the list it carries a tag of, keeping the input order", () => {
    const list = [chat("c1", { tags: ["trip", "planning"] }), chat("c2", { tags: ["trip"] }), chat("c3", { tags: ["planning"] }), chat("c4", { tags: ["other"] }), chat("c5")];
    const res = groupConversations(list, [g("planning"), g("trip", "green"), g("empty", "pink")]);
    expect(res.groups.map((x) => [x.tag, x.color, x.items.map((c) => c.session_id)])).toEqual([
      ["planning", "blue", ["c1", "c3"]],
      ["trip", "green", ["c2"]],
      ["empty", "pink", []],
    ]);
    expect(res.ungrouped.map((c) => c.session_id)).toEqual(["c4", "c5"]);
    expect(groupConversations(list, []).groups).toEqual([]);
    expect(groupOf(["other", "trip", "planning"], [g("planning"), g("trip")])).toBe("planning");
    expect(groupOf(undefined, [g("planning")])).toBe("");
  });

  it("moves a chat between groups by its group tags only, as the hub's convtags.Moved", () => {
    const groups = [g("planning"), g("trip")];
    expect(movedTags(["misc", "planning", "trip"], groups, "home")).toEqual(["misc", "home"]);
    expect(movedTags(["trip", "misc"], groups, "trip")).toEqual(["trip", "misc"]);
    expect(movedTags(["planning", "misc"], groups, "")).toEqual(["misc"]);
    expect(movedTags(undefined, groups, "planning")).toEqual(["planning"]);
  });

  it("reorders groups to an index and ignores a move past either end", () => {
    const list = [g("a"), g("b"), g("c")];
    expect(moveGroupTo(list, "c", 0).map((x) => x.tag)).toEqual(["c", "a", "b"]);
    expect(moveGroupTo(list, "a", 2).map((x) => x.tag)).toEqual(["b", "c", "a"]);
    expect(moveGroupTo(list, "a", -1)).toEqual(list);
    expect(moveGroupTo(list, "missing", 1)).toEqual(list);
  });

  it("draws tags waiting for the hub and keeps the rows the hub already agrees with", () => {
    const a = chat("a", { tags: ["trip"] }), b = chat("b");
    const out = withPendingTags([a, b], new Map([["a", ["trip"]], ["b", ["home"]]]));
    expect(out[0]).toBe(a);
    expect(out[1].tags).toEqual(["home"]);
    expect(withPendingTags([a], new Map())[0]).toBe(a);
    expect(sameTags(undefined, [])).toBe(true);
  });

  it("encodes fold keys and tallies folded state in priority order", () => {
    expect(tagGroupFoldKey("a/b c")).toBe("tag-group:a%2Fb%20c");
    const counts = new Map([["c2", { needs_you: 1 }]]);
    const items = [chat("c1", { state: "working", status: "running" }), chat("c2"), chat("c3", { state: "unread", status: "done" })];
    expect(tagGroupFoldedCounts(items, counts, (s) => s.state === "unread")).toEqual({ needs_you: 1, working: 1, bg_waiting: 0, unread: 1 });
  });
});
