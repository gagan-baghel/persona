import { describe, expect, it } from "vitest";
import type { Session } from "../../lib/types";
import { arrange, conversationTitle, filterConversations, groupByDay, hasTopicsNeedsAction, inUseTags, mergeConversations, normalizeTags, splitTitle, withTag, withTopicsNeedsAction, TAG_MAX_LENGTH, TAGS_MAX, type Conversation } from "./conversations";

const now = new Date(2026, 10, 2, 10, 0);
const at = (d: number, h = 9) => new Date(2026, 10, d, h).toISOString();
const conv = (sid: string, p: Partial<Conversation> = {}): Conversation => ({
  machine_id: "server", session_id: sid, title: sid, cwd: "/home/me/.persona/assistant", status: "idle", assistant: true, ...p,
});

describe("titles", () => {
  it("splits the hub's titles", () => {
    expect(splitTitle("1101 | 修复 | 搜索框和顶栏重叠")).toEqual({ head: "1101 | 修复 | ", topic: "搜索框和顶栏重叠" });
    expect(splitTitle("早报 · 周三")).toBeNull();
    expect(splitTitle("1101 | 修复")).toBeNull();
  });

  it("calls an untitled one 新对话", () => {
    expect(conversationTitle({ title: "" })).toBe("新对话");
    expect(conversationTitle({ title: "Claude Code" })).toBe("新对话");
    expect(conversationTitle({ title: " 早报 " })).toBe("早报");
  });

  it("reads a chat titled by its <persona-context> tag: what was typed after it, else the tag's title, else 新对话", () => {
    expect(conversationTitle({ title: '<persona-context kind="context" title="飞书 · 发布群 &quot;周五&quot;" url="">' })).toBe('飞书 · 发布群 "周五"');
    expect(conversationTitle({ title: '<persona-context kind="context" title="A &amp; B &lt;x&gt;" url="">\n正文' })).toBe("A & B <x>");
    expect(conversationTitle({ title: '<persona-context kind="context" title="群" url="">\n正文\n</persona-context>\n\n帮我总结一下\n第二行' })).toBe("帮我总结一下");
    expect(conversationTitle({ title: '<persona-context kind="context" title="" url="">' })).toBe("新对话");
    expect(conversationTitle({ title: "<persona-context kind=" })).toBe("新对话");
    // a title that only mentions the tag further on is the user's own words
    expect(conversationTitle({ title: "什么是 <persona-context> 标签" })).toBe("什么是 <persona-context> 标签");
  });

  it("calls the main conversation Persona, whatever its first message was (#1313)", () => {
    expect(conversationTitle({ title: "我的邮箱里最近有哪些需要我处理或回复的邮件？挑重要的说。" }, true)).toBe("Persona");
    expect(conversationTitle({ title: "" }, true)).toBe("Persona");
  });
});

describe("conversation tags", () => {
  it("trims, drops empties and de-duplicates to the first occurrence", () => {
    expect(normalizeTags(["  planning ", "", "planning", "trip"])).toEqual(["planning", "trip"]);
    expect(normalizeTags([])).toEqual([]);
    expect(normalizeTags(["  ", ""])).toEqual([]);
  });

  it("keeps the hub's length and count limits as constants the dialog enforces", () => {
    expect(TAG_MAX_LENGTH).toBe(32);
    expect(TAGS_MAX).toBe(10);
  });

  it("lists every tag in use once, sorted", () => {
    const list = [conv("a", { tags: ["trip", "planning"] }), conv("b", { tags: ["trip"] }), conv("c")];
    expect(inUseTags(list)).toEqual(["planning", "trip"]);
    expect(inUseTags([conv("c")])).toEqual([]);
  });

  it("filters by one exact tag; an empty filter is the whole list", () => {
    const list = [conv("a", { tags: ["trip"] }), conv("b", { tags: ["planning"] }), conv("c", { tags: ["trip", "planning"] })];
    expect(withTag(list, "trip").map((s) => s.session_id)).toEqual(["a", "c"]);
    expect(withTag(list, "missing")).toEqual([]);
    expect(withTag(list, "")).toBe(list);
  });
});

describe("search", () => {
  const list = [conv("a", { title: "约周五吃饭", last_text: "已经在日历里加好了。" }), conv("b", { title: "Weekly Report", last_text: "" }), conv("c", { title: "" })];
  it("matches the title or the last message, ignoring case and width", () => {
    expect(filterConversations(list, "日历").map((s) => s.session_id)).toEqual(["a"]);
    expect(filterConversations(list, "ｗｅｅｋｌｙ").map((s) => s.session_id)).toEqual(["b"]);
    expect(filterConversations(list, "新对话").map((s) => s.session_id)).toEqual(["c"]);
    expect(filterConversations(list, "  ")).toHaveLength(3);
  });
});

describe("arrange", () => {
  it("groups by day, newest first", () => {
    const g = groupByDay([conv("a", { updated_at: at(1) }), conv("b", { updated_at: at(2) }), conv("c", { updated_at: new Date(2026, 9, 10).toISOString() }), conv("d"), conv("e", { updated_at: new Date(2026, 9, 30).toISOString() })], now);
    expect(g.map((x) => [x.title, x.items.map((s) => s.session_id)])).toEqual([["今天", ["b"]], ["昨天", ["a"]], ["最近 7 天", ["e"]], ["更早", ["c", "d"]]]);
  });

  it("puts the main one first and the archived apart", () => {
    const list = [conv("main", { updated_at: at(1) }), conv("x", { updated_at: at(2) }), conv("old", { updated_at: at(2, 8), archived: true })];
    const a = arrange(list, "main", now);
    expect(a.main?.session_id).toBe("main");
    expect(a.days.flatMap((d) => d.items.map((s) => s.session_id))).toEqual(["x"]);
    expect(a.archived.map((s) => s.session_id)).toEqual(["old"]);
    expect(arrange(list, undefined, now).main).toBeUndefined();
  });

  it("uses a saved order without moving the main chat or hiding new and archived rows", () => {
    const list = [conv("main", { updated_at: at(2) }), conv("a", { updated_at: at(2) }), conv("b", { updated_at: at(1) }), conv("new", { updated_at: at(2, 10) }), conv("old", { archived: true })];
    const a = arrange(list, "main", now, ["b", "a", "not-loaded", "old"]);
    expect(a.main?.session_id).toBe("main");
    expect(a.days).toHaveLength(1);
    expect(a.days[0].title).toBe("");
    expect(a.days[0].items.map((s) => s.session_id)).toEqual(["b", "a", "new"]);
    expect(a.archived.map((s) => s.session_id)).toEqual(["old"]);
  });

  it("merges what was fetched with the store and the live sessions", () => {
    const fetched = [conv("a", { archived: true, title: "旧标题" }), conv("b")];
    const listed: Session[] = [conv("b", { title: "新的 b" }), conv("n", { title: "刚开的" })];
    const live: Session[] = [conv("a", { title: "新标题", state: "unread", archived: true }), conv("other", { assistant: false })];
    const m = mergeConversations(fetched, listed, live);
    expect(m.map((s) => [s.session_id, s.title, s.archived, s.state])).toEqual([
      ["a", "新标题", true, "unread"],
      ["b", "新的 b", undefined, undefined],
      ["n", "刚开的", undefined, undefined],
    ]);
  });

  it("includes live-only chats from the selected manager once, with their archive state", () => {
    const listed = [conv("listed", { manager: "work" })];
    const live = [
      conv("listed", { manager: "work", archived: true }),
      conv("new", { manager: "work" }),
      conv("new-archived", { manager: "work", archived: true }),
      conv("other-manager"),
      conv("health-chat", { manager: "work", space: "health" }),
      conv("agent", { manager: "work", assistant: false }),
    ];
    const history = mergeConversations([conv("fetched-archive", { archived: true })], listed, live, "work");
    const sidebar = mergeConversations([], listed, live, "work");
    expect(history.filter((s) => !s.archived).map((s) => s.session_id)).toEqual(["new"]);
    expect(sidebar.filter((s) => !s.archived).map((s) => s.session_id)).toEqual(["new"]);
    expect(sidebar.filter((s) => s.archived).map((s) => s.session_id)).toEqual(["listed", "new-archived"]);
  });

  it("takes the archive mark from the live sessions both ways: one brought back elsewhere leaves 已归档", () => {
    // the hub marks every assistant session it pushes (archived only when it is, omitempty): one unarchived on another
    // device, by a message sent to it or by Persona comes without the mark
    const fetched = [conv("back", { archived: true }), conv("gone")];
    const live: Session[] = [conv("back"), conv("gone", { archived: true })];
    const m = mergeConversations(fetched, [], live);
    expect(m.map((s) => [s.session_id, !!s.archived])).toEqual([
      ["back", false],
      ["gone", true],
    ]);
    expect(arrange(m, undefined, now).archived.map((s) => s.session_id)).toEqual(["gone"]);
  });

  it("reconciles topic_summary by highest version and preserves it across live WS rows", () => {
    const fetched = [
      conv("newer-fetched", { topic_summary: { needs_action: 2, total: 3, freshness: "fresh", version: 5 } }),
      conv("newer-listed", { topic_summary: { needs_action: 1, total: 2, freshness: "stale", version: 2 } }),
      conv("no-board"),
    ];
    const listed: Session[] = [
      conv("newer-fetched", { topic_summary: { needs_action: 1, total: 2, freshness: "fresh", version: 3 } }),
      conv("newer-listed", { topic_summary: { needs_action: 0, resolved: 2, total: 2, freshness: "fresh", version: 4 } }),
    ];
    const live: Session[] = [
      conv("newer-fetched", { state: "unread" }),
      conv("newer-listed", { state: "idle" }),
      conv("no-board", { state: "idle" }),
    ];
    const merged = mergeConversations(fetched, listed, live);
    const byId = Object.fromEntries(merged.map((c) => [c.session_id, c]));
    expect(byId["newer-fetched"].topic_summary).toEqual({ needs_action: 2, total: 3, freshness: "fresh", version: 5 });
    expect(byId["newer-listed"].topic_summary).toEqual({ needs_action: 0, resolved: 2, total: 2, freshness: "fresh", version: 4 });
    expect(byId["no-board"].topic_summary).toBeUndefined();
  });
});

describe("Conversation Topics needs_action list filter", () => {
  it("matches only conversations whose server-reported needs_action count is positive", () => {
    const list = [
      conv("pending", { topic_summary: { needs_action: 2, resolved: 1, total: 3, freshness: "fresh", version: 2 } }),
      conv("resolved", { topic_summary: { needs_action: 0, resolved: 2, total: 2, freshness: "fresh", version: 1 } }),
      conv("no-board"),
    ];
    expect(hasTopicsNeedsAction(list[0])).toBe(true);
    expect(hasTopicsNeedsAction(list[1])).toBe(false);
    expect(hasTopicsNeedsAction(list[2])).toBe(false);
    expect(withTopicsNeedsAction(list, false).map((s) => s.session_id)).toEqual(["pending", "resolved", "no-board"]);
    expect(withTopicsNeedsAction(list, true).map((s) => s.session_id)).toEqual(["pending"]);
  });
});
