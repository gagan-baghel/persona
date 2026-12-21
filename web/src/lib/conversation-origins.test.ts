import { describe, expect, it } from "vitest";
import { autoConversations, autoOrigin, buildTaskChatFallback, externalFrom, externalOpening, externalOrigin, matchesOrigin, needsTaskChatFallback, openerOf, originMarkLabel, parseOriginFilter, recentConversations, rowBelongsToAssistant, unlistedConversations } from "./conversation-origins";
import type { Item, Session } from "./types";

const conv = (id: string, extra: Partial<Session> = {}) => ({ machine_id: "hub", session_id: id, title: id, cwd: "", status: "idle", ...extra }) as Session;

describe("conversation origins (docs/protocol/protocol.md「Origin of assistant chats」)", () => {
  it("counts none, user and channel as the user's own and anything else as automatic", () => {
    expect(autoOrigin(conv("a"))).toBeUndefined();
    expect(autoOrigin(conv("a", { origin: "user" }))).toBeUndefined();
    expect(autoOrigin(conv("a", { origin: "channel" }))).toBeUndefined();
    expect(autoOrigin(conv("a", { origin: "inbox" }))).toBe("inbox");
    expect(autoOrigin(conv("a", { origin: "lark_agent" }))).toBe("lark_agent");
    expect(autoOrigin(conv("a", { origin: "something_new" }))).toBe("other");
  });

  it("tallies the automatic ones by origin, in the sidebar's order, with what runs and waits", () => {
    const list = [
      conv("main", { origin: "task" }),
      conv("t1", { origin: "task", state: "working" }),
      conv("i1", { origin: "inbox" }),
      conv("i2", { origin: "inbox", state: "needs_you" }),
      conv("i3", { origin: "inbox", archived: true, state: "needs_you" }),
      conv("x", { origin: "future" }),
      conv("mine"),
    ];
    const { total, groups } = autoConversations(list, "main");
    expect(total).toEqual({ count: 4, working: 1, needsYou: 1 });
    expect(groups).toEqual([
      { origin: "inbox", count: 2, working: 0, needsYou: 1 },
      { origin: "task", count: 1, working: 1, needsYou: 0 },
      { origin: "other", count: 1, working: 0, needsYou: 0 },
    ]);
  });

  it("filters 全部对话 by an address's filter", () => {
    expect(parseOriginFilter(undefined)).toBe("all");
    expect(parseOriginFilter("bogus")).toBe("all");
    expect(parseOriginFilter("mine")).toBe("mine");
    expect(parseOriginFilter("inbox")).toBe("inbox");
    expect(matchesOrigin(conv("a", { origin: "inbox" }), "mine")).toBe(false);
    expect(matchesOrigin(conv("a", { origin: "channel" }), "mine")).toBe(true);
    expect(matchesOrigin(conv("a", { origin: "inbox" }), "inbox")).toBe(true);
    expect(matchesOrigin(conv("a", { origin: "task" }), "inbox")).toBe(false);
    expect(matchesOrigin(conv("a", { origin: "task" }), "all")).toBe(true);
  });

  it("filters to every chat an external source opened for the phone tab bar's External", () => {
    expect(parseOriginFilter("external")).toBe("external");
    expect(matchesOrigin(conv("a", { origin: "lark_agent" }), "external")).toBe(true);
    expect(matchesOrigin(conv("a", { origin: "extension" }), "external")).toBe(true);
    for (const origin of [undefined, "", "user", "channel", "inbox", "task", "spawned", "something_new"]) {
      expect(matchesOrigin(conv("a", { origin }), "external"), String(origin)).toBe(false);
    }
    // the background supervisor is with the scheduled tasks whatever its row says
    expect(matchesOrigin(conv("bg", { origin: "lark_agent" }), "external", "bg")).toBe(false);
  });

  it("counts only Lark /agent and other extensions as external, by the trimmed origin (#3758)", () => {
    expect(externalOrigin(conv("a", { origin: "lark_agent" }))).toBe("lark_agent");
    expect(externalOrigin(conv("a", { origin: " extension " }))).toBe("extension");
    for (const origin of [undefined, "", "user", "channel", "inbox", "task", "spawned", "other", "something_new", "Extension"]) {
      expect(externalOrigin(conv("a", { origin })), String(origin)).toBeUndefined();
    }
    expect(externalOrigin(undefined)).toBeUndefined();
  });

  it("says where an external conversation came from with the channel line's words (tests run in zh-Hans)", () => {
    expect(externalFrom("lark_agent")).toBe("来自 飞书 /agent");
    expect(externalFrom("extension")).toBe("来自扩展");
  });

  it("finds the message an external conversation was opened with only once the items reach its start", () => {
    const item = (id: string, role: string, kind: string, extra: Partial<Item> = {}) => ({ id, seq: 0, role, kind, ...extra }) as Item;
    const items = [item("n", "assistant", "notice"), item("tool-pic", "user", "image", { tool_use_id: "t1" }), item("u1#0", "user", "text"), item("a1", "assistant", "text"), item("u2#0", "user", "text")];
    const lark = conv("c", { origin: "lark_agent" });
    expect(externalOpening(lark, items, false)).toEqual({ id: "u1#0", origin: "lark_agent" });
    // earlier items still to load: the first one here is not the first
    expect(externalOpening(lark, items, true)).toBeUndefined();
    // a message that starts with a picture is opened by that picture's item, as lib/turns.ts groups it
    expect(externalOpening(conv("c", { origin: "extension" }), [item("p1#0", "user", "image"), item("p1#1", "user", "text")], false)).toEqual({ id: "p1#0", origin: "extension" });
    expect(externalOpening(lark, [item("a1", "assistant", "text")], false)).toBeUndefined();
    expect(externalOpening(conv("c", { origin: "channel" }), items, false)).toBeUndefined();
    expect(externalOpening(conv("c"), items, false)).toBeUndefined();
  });

  it("names the extension that opened an external conversation by opened_by, else origin_ref (#10358)", () => {
    expect(openerOf("lark_agent", { opened_by: "bridge", origin_ref: "bridge" })).toBe("bridge");
    expect(openerOf("extension", { opened_by: " notes " })).toBe("notes");
    // one opened before the hub noted opened_by: origin_ref is that extension too
    expect(openerOf("lark_agent", { origin_ref: "bridge" })).toBe("bridge");
    expect(openerOf("extension", { opened_by: "", origin_ref: "notes" })).toBe("notes");
    // the backfill knows no extension, and the other origins' refs are not extensions
    expect(openerOf("lark_agent", {})).toBeUndefined();
    expect(openerOf("lark_agent", undefined)).toBeUndefined();
    expect(openerOf("inbox", { origin_ref: "item-1" })).toBeUndefined();
    expect(openerOf("spawned", { origin_ref: "conv-1", opened_by: "x" })).toBeUndefined();
    expect(openerOf(undefined, { opened_by: "x" })).toBeUndefined();
  });
});

describe("the sidebar's Recent (#4873, #5195)", () => {
  const at = (h: number) => new Date(Date.UTC(2026, 10, 12, 12) - h * 3_600_000).toISOString();
  const list = [
    conv("main", { updated_at: at(0) }),
    conv("lead", { updated_at: at(0.5) }),
    conv("bg", { origin: "task", updated_at: at(0.05) }),
    conv("inbox", { origin: "inbox", updated_at: at(0.2) }),
    conv("gone", { archived: true, updated_at: at(0.1) }),
    conv("a", { origin: "user", updated_at: at(1) }),
    conv("lark", { origin: "lark_agent", updated_at: at(1.5) }),
    conv("b", { updated_at: at(2) }),
    conv("wx", { origin: "channel", updated_at: at(3) }),
    conv("task", { origin: "task", updated_at: at(4) }),
    conv("e2", { updated_at: at(5) }),
    conv("e1", { updated_at: at(5) }),
    conv("never"),
  ];

  it("is every chat newest first whoever opened it, never the main one, a leader, an archived one or the background supervisor", () => {
    expect(recentConversations(list, "main", ["lead"], "bg").map((c) => c.session_id)).toEqual(["inbox", "a", "lark", "b", "wx", "e1", "e2", "never"]);
  });

  it("applies the shared manual order after all existing Recent filters, keeping new rows visible", () => {
    expect(recentConversations(list, "main", ["lead"], "bg", false, ["b", "inbox", "not-loaded"]).map((c) => c.session_id)).toEqual(["b", "inbox", "a", "lark", "wx", "e1", "e2", "never"]);
    expect(recentConversations(list, "main", ["lead"], "bg", false, ["main", "lead", "gone"]).map((c) => c.session_id)).toEqual(["inbox", "a", "lark", "b", "wx", "e1", "e2", "never"]);
  });

  it("never lets stale manual conversation_order override an active stabilized time comparator (#35503)", () => {
    const chats = [
      conv("main", { updated_at: "2026-12-18T18:00:00Z" }),
      conv("old-dec15", { updated_at: "2026-12-15T09:00:00Z" }),
      conv("mid-dec18", { updated_at: "2026-12-18T15:08:00Z" }),
      conv("unread-dec18", { updated_at: "2026-12-18T17:28:00Z", state: "unread", status: "done" }),
    ];
    const byUpdatedDesc = (a: Session, b: Session) => Date.parse(b.updated_at ?? "") - Date.parse(a.updated_at ?? "");
    // With an active comparator (stabilized time sorting), stale manual order is ignored.
    expect(
      recentConversations(chats, "main", [], undefined, false, ["old-dec15", "mid-dec18"], undefined, undefined, byUpdatedDesc)
        .map((c) => c.session_id),
    ).toEqual(["unread-dec18", "mid-dec18", "old-dec15"]);
    // Without an active comparator (timeSort === "off"), manual order continues to apply.
    expect(
      recentConversations(chats, "main", [], undefined, false, ["old-dec15", "mid-dec18"])
        .map((c) => c.session_id),
    ).toEqual(["old-dec15", "mid-dec18", "unread-dec18"]);
  });

  it("leaves the scheduled tasks' own chats out of Recent, however new they are (#6228): they keep their entry on Scheduled Tasks and All chats", () => {
    const taskFirst = [conv("main", { updated_at: at(0) }), conv("task", { origin: "task", updated_at: at(0.1) }), conv("mine", { origin: "user", updated_at: at(1) })];
    expect(recentConversations(taskFirst, "main", []).map((c) => c.session_id)).toEqual(["mine"]);
    // the background supervisor is a task-origin chat: a hub without its id still keeps it out of Recent, in All chats
    expect(recentConversations(list, "main", ["lead"]).map((c) => c.session_id)).not.toContain("bg");
  });

  it("brings the background supervisor and the tasks' chats back by time when the user shows them (#8324)", () => {
    expect(recentConversations(list, "main", ["lead"], "bg", true).map((c) => c.session_id)).toEqual(["bg", "inbox", "a", "lark", "b", "wx", "task", "e1", "e2", "never"]);
    // still never the main one, a leader or an archived one
    expect(recentConversations(list, "main", ["lead"], "bg", true).map((c) => c.session_id)).not.toContain("gone");
  });

  it("takes an ended leader back and is empty when nothing else is left", () => {
    expect(recentConversations(list, "main", [], "bg").map((c) => c.session_id).slice(0, 3)).toEqual(["inbox", "lead", "a"]);
    expect(recentConversations(list.slice(0, 3), "main", ["lead"], "bg")).toEqual([]);
  });

  it("names the assistant's conversations the held answer does not list, whoever made them, to read it again (#10190)", () => {
    const held = { main: "main", background_supervisor: "bg", conversations: [conv("listed", { assistant: true })] };
    const known = [
      conv("main", { assistant: true }), // the main one, which the answer names
      conv("bg", { assistant: true, origin: "task" }), // the background supervisor it names
      conv("listed", { assistant: true, state: "working" }), // listed: its change is laid over it, nothing is read
      conv("agent", { origin: "user" }), // an Agent's session, not the assistant's
      conv("old", { assistant: true, archived: true }), // the answer leaves archived ones out
      conv("gone", { assistant: true, deleted: true }),
      conv("health", { assistant: true, space: "health" }), // another space's
      conv("aside", { assistant: true, origin: "aside", folded_as: "side", folded_under: "main" }), // a side chat: its parent's panel only
    ];
    const made = [
      conv("lark", { assistant: true, origin: "lark_agent" }), // an integration's POST /assistant/conversations
      conv("phone", { assistant: true, origin: "user" }), // started on the phone
      conv("morning", { assistant: true, origin: "task", origin_ref: "task_1" }), // a scheduled task's
    ];
    expect(unlistedConversations(held, known)).toEqual([]);
    expect(unlistedConversations(held, [...known, ...made])).toEqual(["lark", "phone", "morning"]);
    expect(unlistedConversations({ conversations: [] }, [conv("first", { assistant: true })])).toEqual(["first"]);
  });

  it("checks listed conversations on the candidate's machine", () => {
    const held = {
      machine_id: "m1",
      main: "main",
      conversations: [conv("shared", { machine_id: "m4" }), conv("listed", { machine_id: "m1" })],
    };
    const rows = [
      conv("shared", { machine_id: "m1", assistant: true }),
      conv("listed", { machine_id: "m1", assistant: true }),
      conv("remote", { machine_id: "m4", assistant: true }),
    ];
    expect(unlistedConversations(held, rows)).toEqual(["shared"]);
  });

  it("admits a same-manager conversation on another machine but keeps other managers isolated (#31841)", () => {
    const held = { machine_id: "hub", manager: "assistant", main: "main", conversations: [] };
    const rows = [
      conv("spawned-mac", { machine_id: "mac", manager: "assistant", assistant: true, origin: "spawned" }),
      conv("other-manager", { machine_id: "mac", manager: "m-2", assistant: true, origin: "spawned" }),
      conv("unmarked", { machine_id: "mac", assistant: true, origin: "spawned" }),
    ];
    expect(unlistedConversations(held, rows)).toEqual(["spawned-mac"]);
    // An older hub marks neither side: the machine rule still isolates the other computer.
    expect(unlistedConversations({ machine_id: "hub", main: "main", conversations: [] }, rows)).toEqual([]);
    // A manager on the answer but no manager on the row falls back to the machine rule.
    expect(unlistedConversations({ machine_id: "hub", manager: "assistant", main: "main", conversations: [] },
      [conv("spawned-hub", { machine_id: "hub", assistant: true, origin: "spawned" }), conv("spawned-mac2", { machine_id: "mac", assistant: true, origin: "spawned" })])).toEqual(["spawned-hub"]);
  });

  it("keeps manager isolation when the answer has an empty machine id but a manager (#31841 round 2)", () => {
    // A secondary manager with no machine of its own answers machine_id: "" while carrying its manager.
    const noHost = { machine_id: "", manager: "m-2" };
    expect(rowBelongsToAssistant(noHost, conv("hub-assistant", { machine_id: "hub", manager: "assistant" }))).toBe(false);
    expect(rowBelongsToAssistant(noHost, conv("mac-m2", { machine_id: "mac", manager: "m-2" }))).toBe(true);
    // The empty machine id does not become a wildcard for the machine rule either.
    expect(rowBelongsToAssistant(noHost, conv("empty", { machine_id: "", manager: "m-2" }))).toBe(true);
    expect(unlistedConversations({ ...noHost, main: "main", conversations: [] }, [
      conv("hub-assistant", { machine_id: "hub", manager: "assistant", assistant: true, origin: "spawned" }),
      conv("mac-m2", { machine_id: "mac", manager: "m-2", assistant: true, origin: "spawned" }),
    ])).toEqual(["mac-m2"]);
    // Only a fixture that omits machine_id entirely and names no manager keeps the blanket fallback.
    expect(rowBelongsToAssistant({}, conv("first"))).toBe(true);
    expect(rowBelongsToAssistant({ manager: "m-2" }, conv("hub", { machine_id: "hub", manager: "assistant" }))).toBe(false);
  });

  it("does not request a refresh for internal agent rows", () => {
    const rows = [
      conv("introduced", { assistant: true, agent_introduced: true }),
      conv("subagent", { assistant: true, is_subagent: true }),
      conv("ordinary", { assistant: true }),
    ];
    expect(unlistedConversations({ conversations: [] }, rows)).toEqual(["ordinary"]);
  });
});

describe("a row's origin mark (#5195)", () => {
  it("is named as All chats' filter for its group, an external one by where it came from", () => {
    expect(originMarkLabel("inbox")).toBe("收件箱");
    expect(originMarkLabel("task")).toBe("定时任务");
    expect(originMarkLabel("spawned")).toBe("对话派生");
    expect(originMarkLabel("other")).toBe("其他");
    expect(originMarkLabel("lark_agent")).toBe(externalFrom("lark_agent"));
    expect(originMarkLabel("extension")).toBe(externalFrom("extension"));
  });
});

describe("scheduled-task origin fallback on older hubs without origin (#25038)", () => {
  const fallback = buildTaskChatFallback(
    [
      { id: "t-morning", title: "Morning Briefing", run_session_id: "own-morning", last_session_id: "last-morning" },
      { id: "t-long", title: "Weekly Engineering Digest Summary", run_session_id: "own-long" },
      { id: "t-cont", title: "Continue Reminder", session_id: "user-continued", last_session_id: "user-continued" },
    ],
    [
      { ref_id: "t-morning", session_id: "run-hist-1" },
      { ref_id: "t-cont", session_id: "user-continued" },
      { ref_id: "t-morning", session_id: "main" },
    ],
    "main",
  );

  it("marks task-owned chats via run_session_id, last_session_id, run history, and older hub titles when origin is absent", () => {
    expect(autoOrigin(conv("own-morning"), undefined, fallback)).toBe("task");
    expect(autoOrigin(conv("last-morning"), undefined, fallback)).toBe("task");
    expect(autoOrigin(conv("run-hist-1"), undefined, fallback)).toBe("task");
    // Older chat past the 200-run history matched by fixed hub title + mutual prefix for truncated titles.
    expect(autoOrigin(conv("old-1", { title: "1101 | 定时 | Morning Briefing" }), undefined, fallback)).toBe("task"); // i18n-ignore
    expect(autoOrigin(conv("old-2", { title: "1102 | 定时 | Weekly Engineering" }), undefined, fallback)).toBe("task"); // i18n-ignore
    expect(autoOrigin(conv("old-3", { title: "1103 | 定时 | Morning Briefing follow-up" }), undefined, fallback)).toBe("task"); // i18n-ignore
  });

  it("never overrides explicit hub origins, main chat, continued user chats, or unrelated 定时 titles", () => {
    // Explicit hub origin always wins over the fallback.
    expect(autoOrigin(conv("own-morning", { origin: "user" }), undefined, fallback)).toBeUndefined();
    expect(autoOrigin(conv("run-hist-1", { origin: "channel" }), undefined, fallback)).toBeUndefined();
    expect(autoOrigin(conv("own-morning", { origin: "inbox" }), undefined, fallback)).toBe("inbox");
    // Main chat and continued originating chats stay user-owned even when runs targeted them.
    expect(autoOrigin(conv("main", { title: "1101 | 定时 | Morning Briefing" }), undefined, fallback)).toBeUndefined(); // i18n-ignore
    expect(autoOrigin(conv("user-continued", { title: "1101 | 定时 | Continue Reminder" }), undefined, fallback)).toBeUndefined(); // i18n-ignore
    // Scheduled kind alone is not enough because the model can classify user chats with that kind.
    expect(autoOrigin(conv("user-1", { title: "1104 | 定时 | Unrelated topic" }), undefined, fallback)).toBeUndefined(); // i18n-ignore
    expect(autoOrigin(conv("user-2", { title: "1104 | 探索 | Morning Briefing" }), undefined, fallback)).toBeUndefined(); // i18n-ignore
  });

  it("feeds matchesOrigin, autoConversations, and recentConversations consistently with iOS", () => {
    const list = [
      conv("main", { updated_at: "2026-12-01T10:05:00Z" }),
      conv("own-morning", { updated_at: "2026-12-01T10:04:00Z" }),
      conv("old-1", { title: "1101 | 定时 | Morning Briefing", updated_at: "2026-12-01T10:03:00Z" }), // i18n-ignore
      conv("user-continued", { updated_at: "2026-12-01T10:02:00Z" }),
      conv("plain", { updated_at: "2026-12-01T10:01:00Z" }),
    ];
    expect(matchesOrigin(list[1], "task", undefined, fallback)).toBe(true);
    expect(matchesOrigin(list[1], "mine", undefined, fallback)).toBe(false);
    expect(matchesOrigin(list[3], "mine", undefined, fallback)).toBe(true);
    expect(autoConversations(list, "main", undefined, fallback).groups).toEqual([
      { origin: "task", count: 2, working: 0, needsYou: 0 },
    ]);
    expect(recentConversations(list, "main", [], undefined, false, undefined, undefined, undefined, undefined, fallback).map((c) => c.session_id))
      .toEqual(["user-continued", "plain"]);
    expect(recentConversations(list, "main", [], undefined, true, undefined, undefined, undefined, undefined, fallback).map((c) => c.session_id))
      .toEqual(["own-morning", "old-1", "user-continued", "plain"]);
  });

  it("detects whether a conversation list needs fallback reads", () => {
    expect(needsTaskChatFallback([conv("main"), conv("bg"), conv("a", { origin: "user" }), conv("b", { origin: "task" })], "main", "bg")).toBe(false);
    expect(needsTaskChatFallback([conv("main"), conv("side", { origin: "aside" })], "main", "bg")).toBe(false);
    expect(needsTaskChatFallback([conv("main"), conv("unmarked")], "main", "bg")).toBe(true);
  });
});
