// @vitest-environment jsdom
// The inbox's groups (#2059): the time boundaries (local calendar days; just now only in Done; the last week by day,
// then 7+ days and 1+ month), the source order (the chips'), one group means none.
import { describe, expect, it } from "vitest";
import { t } from "../i18n";
import type { InboxItem } from "./inbox";
import { channelKey, chatStacks, dayGroupCounts, doneGroups, groupByChannel, groupBySource, openAtFirst, sectionGroups, sortTimeKeys, sourceKey, timeKey, timeRange } from "./inbox-groups";

// Mon 9 Nov 2026, 15:00 local
const now = new Date(2026, 10, 9, 15, 0).getTime();
const at = (days: number, hours = 0, minutes = 0) => new Date(2026, 10, 9 - days, 15 - hours, -minutes).toISOString();
const item = (id: string, patch: Partial<InboxItem> = {}): InboxItem => ({
  id, source: "lark", kind: "dm", account: "feishu", account_name: "Lark", title: id, preview: "", count: 1, updated_at: at(0), ...patch,
});

describe("chatStacks", () => {
  it("keeps the input order and requires the same source, account, manager and Lark feed", () => {
    const lark = { feed_id: "same-chat", is_group: true };
    const newest = item("new", { title: "Operations", lark });
    const older = item("old", { title: "Ops", lark: { ...lark, account_id: 1 }, updated_at: at(2) });
    const stacks = chatStacks([
      newest,
      item("same-name", { title: newest.title, lark: { ...lark, feed_id: "other-chat" } }),
      item("other-manager", { manager: "other", lark }),
      item("other-source", { source: "other", lark }),
      item("other-account", { account: "other", lark }),
      item("other-lark-account", { lark: { ...lark, account_id: 2 } }),
      older,
    ]);
    expect([...stacks.keys()]).toEqual([newest, older]);
    expect(stacks.get(newest)?.items).toEqual([newest, older]);
    expect(stacks.get(older)).toBe(stacks.get(newest));
  });

  it("uses the Lark CLI chat, a declared chat channel or a chat tag while leaving unrelated notifications separate", () => {
    const cli = item("cli", { source: "larkcli", external_path: [{ provider: "lark", container: { kind: "chat", id: "oc_chat" } }] });
    const oldCLI = item("cli-old", { source: "larkcli", connector: { thread: "larkcli:chat:oc_chat:thread:topic:handoff:message" } });
    const otherCLI = item("cli-other", { source: "larkcli", connector: { thread: "larkcli:chat:oc_other:thread:topic" } });
    const connector = (id: string, kind: "group" | "webhook") =>
      item(id, { source: "example", connector: { thread: "same-thread", channel: { id: "same-channel", kind } } });
    const group1 = connector("group1", "group");
    const group2 = connector("group2", "group");
    const notice1 = connector("webhook1", "webhook");
    const notice2 = connector("webhook2", "webhook");
    const tagged = (id: string) => item(id, { source: "imessage", mutes: [{ tag: "chat", value: "chat1", name: "Family" }] });
    const tagged1 = tagged("tagged1");
    const tagged2 = tagged("tagged2");
    const mail = (id: string) => item(id, { source: "mail", kind: "mail", title: "Same subject" });
    const stacks = chatStacks([cli, oldCLI, otherCLI, group1, group2, notice1, notice2, tagged1, tagged2, mail("mail1"), mail("mail2")]);
    expect([...stacks.keys()]).toEqual([cli, oldCLI, group1, group2, tagged1, tagged2]);
    expect(stacks.get(cli)?.items).toEqual([cli, oldCLI]);
    expect(stacks.get(group2)?.items).toEqual([group1, group2]);
    expect(stacks.get(tagged1)?.items).toEqual([tagged1, tagged2]);
  });
});

describe("timeKey", () => {
  it("counts calendar days, not 24 hours", () => {
    expect(timeKey(new Date(2026, 10, 9, 0, 5).toISOString(), now)).toBe("today");
    expect(timeKey(new Date(2026, 10, 8, 23, 55).toISOString(), now)).toBe("yesterday");
    expect(timeKey(new Date(2026, 10, 7, 9, 0).toISOString(), now)).toBe("d:2026-11-07");
    expect(timeKey(new Date(2026, 10, 3, 9, 0).toISOString(), now)).toBe("d:2026-11-03"); // 6 days: still its own day
    expect(timeKey(new Date(2026, 10, 2, 9, 0).toISOString(), now)).toBe("week"); // 7 days
    expect(timeKey(new Date(2026, 9, 11, 9, 0).toISOString(), now)).toBe("week"); // 29 days
    expect(timeKey(new Date(2026, 9, 10, 9, 0).toISOString(), now)).toBe("month"); // 30 days
  });

  it("just now only where asked (Done), and within the hour", () => {
    expect(timeKey(at(0, 0, 30), now)).toBe("today");
    expect(timeKey(at(0, 0, 30), now, true)).toBe("just");
    expect(timeKey(at(0, 1, 5), now, true)).toBe("today");
  });

  it("a time in the future is today; none or a bad one goes last", () => {
    expect(timeKey(new Date(now + 3_600_000).toISOString(), now)).toBe("today");
    expect(timeKey(undefined, now)).toBe("month");
    expect(timeKey("nope", now)).toBe("month");
  });
});

describe("groups", () => {
  it("Done newest first: just now, today, yesterday, each day, 7+ days, 1+ month", () => {
    const done = (id: string, iso: string) => item(id, { done_at: iso, done_by: "user" });
    const groups = doneGroups([done("m", at(40)), done("d5", at(5)), done("j", at(0, 0, 10)), done("w", at(9)), done("y", at(1)), done("t", at(0, 3)), done("d2", at(2))], now);
    expect(groups.map((g) => g.key)).toEqual(["just", "today", "yesterday", "d:2026-11-07", "d:2026-11-04", "week", "month"]);
    expect(groups.map((g) => g.items.map((it) => it.id))).toEqual([["j"], ["t"], ["y"], ["d2"], ["d5"], ["w"], ["m"]]);
    expect(groups[0].title).toBe("刚刚处理");
    expect(groups[5].title).toBe("7 天前");
  });

  it("by source in the chips' order, a source they don't name after them, items in their order", () => {
    const list = [
      item("g1", { source: "github", account: "github", account_name: "GitHub", connector: { thread: "t" } as InboxItem["connector"] }),
      item("m1", { source: "mail", account: "acc1" }),
      item("l1"),
      item("x1", { source: "moments", account: "x", account_name: "Moments" }),
      item("l2"),
    ];
    const groups = groupBySource(list, ["lark", "mail:acc1", "c:github"], (a) => (a === "acc1" ? "me@example.com" : a));
    expect(groups.map((g) => [g.key, g.title, g.items.map((it) => it.id)])).toEqual([
      ["lark", "飞书", ["l1", "l2"]],
      ["mail:acc1", "邮件 · me@example.com", ["m1"]],
      ["c:github", "GitHub", ["g1"]],
      ["moments", "Moments", ["x1"]],
    ]);
    expect(sourceKey(list[0])).toBe("c:github");
  });

  it("one group is no group: the items show without a title", () => {
    expect(sectionGroups([item("l1"), item("l2")], "source", now, ["lark"], (a) => a)).toEqual([]);
    expect(sectionGroups([item("a", { updated_at: at(0) }), item("b", { updated_at: at(1) })], "time", now, [], (a) => a).map((g) => g.key)).toEqual(["today", "yesterday"]);
  });

  it("open at first: every group, except Done's older than today", () => {
    expect(openAtFirst("action", "lark")).toBe(true);
    expect(openAtFirst("noise", "mail:acc1")).toBe(true);
    expect(["just", "today", "yesterday", "week"].map((k) => openAtFirst("done", k))).toEqual([true, true, false, false]);
  });
});

// docs/assistant/inbox.md "Channels and scopes" (#21259): a channel is its item's source and the connector's channel id.
describe("By channel", () => {
  type Channel = NonNullable<NonNullable<InboxItem["connector"]>["channel"]>;
  const names: Record<string, string> = { examplechat: "Example chat", otherchat: "Other chat" };
  const chat = (id: string, source: string, channel?: Channel, patch: Partial<InboxItem> = {}) =>
    item(id, { source, account: source, account_name: names[source] ?? source, connector: { thread: id, ...(channel && { channel }) }, ...patch });
  const order = ["lark", "c:examplechat", "c:otherchat"];
  const mailName = (a: string) => a;
  const release: Channel = { id: "oc_release", kind: "group", name: "Release room" };
  const rows = (groups: { key: string; title: string; items: InboxItem[] }[]) => groups.map((g) => [g.key, g.title, g.items.map((it) => it.id)]);

  it("a group per channel, titled by its name (its id without one); items without one stay in their source's group", () => {
    const list = [
      chat("e1", "examplechat", release),
      chat("e2", "examplechat", { id: "hook_ci", kind: "webhook" }),
      chat("e3", "examplechat", release),
      chat("e4", "examplechat"),
      chat("e5", "examplechat", { id: "dm_lucy", kind: "direct", name: "Lucy" }),
    ];
    // inside a source, by newest item (the list is newest first)
    expect(rows(groupByChannel(list, order, mailName))).toEqual([
      ["ch:examplechat:oc_release", "Release room", ["e1", "e3"]],
      ["ch:examplechat:hook_ci", "hook_ci", ["e2"]],
      ["c:examplechat", "Example chat", ["e4"]],
      ["ch:examplechat:dm_lucy", "Lucy", ["e5"]],
    ]);
    expect(channelKey(list[0])).toBe("ch:examplechat:oc_release");
    expect(channelKey(list[3])).toBeUndefined();
    // both halves encoded, so neither can run into the other
    expect(channelKey(chat("x", "a:b", { id: "c:d/e", kind: "group" }))).toBe("ch:a%3Ab:c%3Ad%2Fe");
  });

  it("keeps By source's order of sources, two connectors' channels of one id apart, and names the source when titles meet", () => {
    const list = [
      chat("o1", "otherchat", release),
      chat("e1", "examplechat", release),
      item("l1"),
      chat("e2", "examplechat", { id: "oc_design", kind: "group", name: "Design" }),
      chat("u1", "unlisted", { id: "room", kind: "topic", name: "Room" }),
    ];
    expect(rows(groupByChannel(list, order, mailName))).toEqual([
      ["lark", t("lib-inbox-groups.group_lark"), ["l1"]],
      ["ch:examplechat:oc_release", "Release room · Example chat", ["e1"]],
      ["ch:examplechat:oc_design", "Design", ["e2"]],
      ["ch:otherchat:oc_release", "Release room · Other chat", ["o1"]],
      // a source the chips don't name comes after them, as By source puts it
      ["ch:unlisted:room", "Room", ["u1"]],
    ]);
  });

  it("is By source exactly while no item has a channel, and sectionGroups draws it", () => {
    const list = [
      item("g1", { source: "github", account: "github", account_name: "GitHub", connector: { thread: "t" } }),
      item("x1", { source: "moments", account: "x", account_name: "Moments" }),
      item("m1", { source: "mail", account: "acc1" }),
      item("l1"),
      item("y1", { source: "other", account: "y", account_name: "Other" }),
      item("x2", { source: "moments", account: "x", account_name: "Moments" }),
    ];
    const chips = ["lark", "mail:acc1", "c:github"];
    expect(groupByChannel(list, chips, mailName)).toEqual(groupBySource(list, chips, mailName));
    expect(sectionGroups([chat("e1", "examplechat", release), chat("e2", "examplechat", { id: "oc_design", kind: "group" })], "channel", now, order, mailName).map((g) => g.key))
      .toEqual(["ch:examplechat:oc_release", "ch:examplechat:oc_design"]);
    // one channel: one group, so no titles
    expect(sectionGroups([chat("e1", "examplechat", release), chat("e3", "examplechat", release)], "channel", now, order, mailName)).toEqual([]);
  });
});

describe("Done's groups from the hub's day counts (#2969)", () => {
  it("a group's range holds exactly its own moments: its start and its last moment are in it, its end is not", () => {
    for (const key of ["yesterday", "d:2026-11-07", "d:2026-11-03", "week"]) {
      const { start, end } = timeRange(key, now);
      expect(timeKey(new Date(start).toISOString(), now)).toBe(key);
      expect(timeKey(new Date(end - 1).toISOString(), now)).toBe(key);
      expect(timeKey(new Date(end).toISOString(), now)).not.toBe(key);
    }
    expect(timeRange("today", now)).toEqual({ start: new Date(2026, 10, 9).getTime(), end: Infinity });
    expect(timeRange("month", now)).toEqual({ start: -Infinity, end: new Date(2026, 9, 11).getTime() });
    expect(timeKey(new Date(timeRange("month", now).end - 1).toISOString(), now)).toBe("month");
  });

  it("each day's count goes to its group; Just now (the list's) comes off Today", () => {
    // 2 Nov is 7 days back (7+ days), 11 Oct 29 (still 7+ days), 10 Oct 30 (1+ month)
    const counts = dayGroupCounts({ "2026-11-09": 5, "2026-11-08": 3, "2026-11-04": 2, "2026-11-02": 7, "2026-10-12": 1, "2026-10-11": 1, "2026-10-10": 4, "2026-09-01": 6 }, now, 2);
    expect(Object.fromEntries(counts)).toEqual({ just: 2, today: 3, yesterday: 3, "d:2026-11-04": 2, week: 9, month: 10 });
    expect(Object.fromEntries(dayGroupCounts({ "2026-11-09": 2 }, now, 2))).toEqual({ just: 2 }); // all of today is just now
    expect(sortTimeKeys(["month", "d:2026-11-04", "just", "week", "yesterday", "today", "week"], now)).toEqual(["just", "today", "yesterday", "d:2026-11-04", "week", "month"]);
  });
});

describe("lark-cli is Lark in the list", () => {
  it("groups lark-cli's items with Lark's and keeps them out of the connector chips", async () => {
    const { matches } = await import("./inbox-list");
    const { connectorSources } = await import("./inbox-page");
    const cli = { id: "larkcli:1", source: "larkcli", account: "larkcli", account_name: "飞书 · 我的消息", connector: { thread: "t" }, kind: "dm", title: "示例" } as unknown as InboxItem;
    const gh = { id: "github:1", source: "github", account: "github", account_name: "GitHub", connector: { thread: "g" }, kind: "author", title: "PR" } as unknown as InboxItem;
    expect(sourceKey(cli)).toBe("lark");
    expect(groupBySource([cli], ["lark"], (a) => a)[0].title).toBe("飞书");
    expect(connectorSources([cli, gh]).map((c) => c.id)).toEqual(["github"]);
    expect(matches(cli, { source: "feishu", kind: "", query: "" })).toBe(true);
    expect(matches(gh, { source: "feishu", kind: "", query: "" })).toBe(false);
  });
});
