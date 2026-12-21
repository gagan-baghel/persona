import { describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  const kept = new Map<string, string>();
  const g = globalThis as Record<string, unknown>;
  g.localStorage = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v), removeItem: (k: string) => void kept.delete(k) };
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});

import type { Session } from "../lib/types";
import type { ToastAction } from "../ui/atoms";
import { activation, rowLabel } from "../ui/menu-model";
import type { ConversationMenuDeps } from "./ConversationMenu";
import { conversationMenuItems, convertDirectionToPinItem, leaderItem, pinItem } from "./ConversationMenuItems";

const conv = (o: Partial<Session> = {}) => ({ machine_id: "hub", session_id: "c1", title: "周报", status: "idle", assistant: true, ...o }) as Session;

function deps(over: Partial<ConversationMenuDeps> = {}) {
  const calls: string[] = [];
  const actions: ToastAction[] = [];
  const d: ConversationMenuDeps = {
    rename: async (_s, title) => void calls.push(`rename:${title}`),
    archive: async (s) => void calls.push(`archive:${s.session_id}`),
    unarchive: async (s) => void calls.push(`unarchive:${s.session_id}`),
    end: async (s) => void calls.push(`end:${s.session_id}`),
    refresh: async () => void calls.push("refresh"),
    lead: async (s, on) => void calls.push(`${on ? "make" : "end"}:${s.session_id}`),
    pin: async (s, on) => void calls.push(`${on ? "pin" : "unpin"}:${s.session_id}`),
    endAndPin: async (s) => void calls.push(`endAndPin:${s.session_id}`),
    copy: (text) => void calls.push(`copy:${text}`),
    notify: (text, tone, action) => {
      calls.push(`${tone}:${text}`);
      if (action) actions.push(action);
    },
    ...over,
  };
  return { d, calls, actions };
}


describe("a Persona conversation's sidebar menu (iOS AssistantSidebar)", () => {
  it("offers independent Pin, Make direction…, Rename…, Archive, Copy session ID and End… when pins are supported", () => {
    const items = conversationMenuItems(conv(), { main: false, canPin: true });
    expect(items.map((i) => i.label)).toEqual(["在新标签页打开", "置顶", "设为方向…", "重命名…", "归档", "复制会话 ID", "结束…"]);
    expect(items.find((i) => i.key === "pin")?.confirm).toBeUndefined();
    expect(items.find((i) => i.key === "end")).toMatchObject({ danger: true, confirm: "确认结束", inline: true });
  });

  it("hides ordinary Pin and Convert to pin on legacy hubs while keeping direction actions", () => {
    expect(conversationMenuItems(conv(), { main: false, canPin: false }).map((i) => i.label)).toEqual([
      "在新标签页打开", "设为方向…", "重命名…", "归档", "复制会话 ID", "结束…",
    ]);
    expect(conversationMenuItems(conv({ status: "offline" }), { main: false, leader: true, canConvertToPin: false }).map((i) => i.label)).toEqual([
      "在新标签页打开", "结束方向…", "重命名…", "归档…", "复制会话 ID",
    ]);
  });

  it("offers immediate Unpin and Make direction… for an ordinary pinned chat", () => {
    const items = conversationMenuItems(conv(), { main: false, pinned: true, canPin: true });
    expect(items.map((i) => i.label)).toEqual(["在新标签页打开", "取消置顶", "设为方向…", "重命名…", "归档", "复制会话 ID", "结束…"]);
    expect(items.find((i) => i.key === "pin")?.confirm).toBeUndefined();
    expect(items.find((i) => i.key === "leader")?.confirmDetail).toContain("结束普通置顶");
  });

  it("offers Convert to pin…, End direction…, and confirmed Archive… for a real direction", () => {
    const items = conversationMenuItems(conv({ status: "offline" }), { main: false, leader: true, canConvertToPin: true });
    expect(items.map((i) => i.label)).toEqual(["在新标签页打开", "转为普通置顶…", "结束方向…", "重命名…", "归档…", "复制会话 ID"]);
    expect(items.find((i) => i.key === "convert-to-pin")).toMatchObject({ confirm: "确认转为普通置顶", inline: true });
    expect(items.find((i) => i.key === "archive")).toMatchObject({ confirm: "确认归档方向", inline: true });
  });

  it("consolidates to Pin/Unpin + divider + unified Direction… for both ordinary chats and directions in orthogonal mode (#32533)", () => {
    const onManage = vi.fn();
    const ordinary = conversationMenuItems(conv(), {
      main: false,
      canPin: true,
      orthogonalPins: true,
      onManageDirection: onManage,
    });
    expect(ordinary.map((i) => i.label)).toEqual(["在新标签页打开", "置顶", "方向归属…", "重命名…", "归档", "复制会话 ID", "结束…"]);
    expect(ordinary.find((i) => i.key === "pin")).toMatchObject({ accel: "p" });
    expect(ordinary.find((i) => i.key === "pin")?.confirm).toBeUndefined();
    expect(ordinary.find((i) => i.key === "move-to-direction")).toMatchObject({ label: "方向归属…", divider: true, keepOpen: true });
    expect(ordinary.find((i) => i.key === "leader")).toBeUndefined();
    expect(ordinary.find((i) => i.key === "convert-to-pin")).toBeUndefined();

    const direction = conversationMenuItems(conv({ status: "offline" }), {
      main: false,
      leader: true,
      pinned: true,
      canPin: true,
      canConvertToPin: false,
      orthogonalPins: true,
      onManageDirection: onManage,
    });
    expect(direction.map((i) => i.label)).toEqual(["在新标签页打开", "取消置顶", "方向归属…", "重命名…", "归档…", "复制会话 ID"]);
    expect(direction.find((i) => i.key === "pin")).toMatchObject({ accel: "p" });
    expect(direction.find((i) => i.key === "pin")?.confirm).toBeUndefined();
    expect(direction.find((i) => i.key === "move-to-direction")).toMatchObject({ label: "方向归属…", divider: true, keepOpen: true });
    expect(direction.find((i) => i.key === "convert-to-pin")).toBeUndefined();
    expect(direction.find((i) => i.key === "leader")).toBeUndefined();
  });

  it("gives the main conversation only 复制会话 ID and 结束… (no ordinary pin)", () => {
    expect(conversationMenuItems(conv(), { main: true, canPin: true }).map((i) => i.key)).toEqual(["open-tab", "copy", "end"]);
  });

  it("runs immediate Pin / Unpin without confirmation and converts a direction via endAndPin", async () => {
    const { d, calls } = deps();
    const pin = pinItem(conv(), false, d);
    expect(activation(pin, null)).toBe("run");
    await pin.onSelect();
    expect(calls).toEqual(["pin:c1", "ok:已置顶「周报」", "refresh"]);

    calls.length = 0;
    const unpin = pinItem(conv(), true, d);
    expect(activation(unpin, null)).toBe("run");
    await unpin.onSelect();
    expect(calls).toEqual(["unpin:c1", "ok:已取消置顶「周报」", "refresh"]);

    calls.length = 0;
    const convert = convertDirectionToPinItem(conv(), d);
    expect(activation(convert, null)).toBe("confirm");
    expect(activation(convert, "convert-to-pin")).toBe("run");
    expect(convert.confirmDetail).toContain("尝试交回主对话");
    await convert.onSelect();
    expect(calls).toEqual(["endAndPin:c1", "ok:已将「周报」转为普通置顶", "refresh"]);
  });

  it("asks a second time before making or ending a direction (#6214, #31269)", () => {
    const make = leaderItem(conv(), false);
    const end = leaderItem(conv(), true);
    expect(make).toMatchObject({ confirm: "确认设为方向", inline: true });
    expect(end).toMatchObject({ confirm: "确认结束方向", inline: true });
    expect(make.confirmDetail).toContain("单独跟进");
    expect(end.confirmDetail).toContain("尝试交回主对话");
    // the first choice only arms the row; the second runs it
    expect(activation(make, null)).toBe("confirm");
    expect(activation(make, "leader")).toBe("run");
    expect(rowLabel(make, "leader")).toBe("确认设为方向");
    expect(activation(end, null)).toBe("confirm");
    expect(activation(end, "leader")).toBe("run");
    expect(rowLabel(end, "leader")).toBe("确认结束方向");
  });

  it("makes a chat a direction and ends one through the hub, says so, then reads the list again", async () => {
    const { d, calls } = deps();
    await conversationMenuItems(conv(), { main: false }, d).find((i) => i.key === "leader")!.onSelect();
    expect(calls).toEqual(["make:c1", "ok:已将「周报」设为方向", "refresh"]);
    calls.length = 0;
    await leaderItem(conv(), true, d).onSelect();
    expect(calls).toEqual(["end:c1", "ok:已结束方向「周报」", "refresh"]);
  });

  it("says so when the hub refuses", async () => {
    const { d, calls } = deps({ lead: async () => { throw new Error("at most 20 directions: end one first"); } });
    await leaderItem(conv(), false, d).onSelect();
    expect(calls).toEqual(["error:更改方向失败：at most 20 directions: end one first", "refresh"]);
  });

  it("renames, archives, copies the id and ends through the hub, then reads the list again", async () => {
    const { d, calls } = deps();
    const items = conversationMenuItems(conv(), { main: false }, d);
    expect(items.find((i) => i.key === "rename")!.rename!.value).toBe("周报");
    await items.find((i) => i.key === "rename")!.rename!.commit("新标题");
    await items.find((i) => i.key === "archive")!.onSelect();
    await items.find((i) => i.key === "copy")!.onSelect();
    await items.find((i) => i.key === "end")!.onSelect();
    expect(calls).toEqual(["rename:新标题", "ok:已重命名", "refresh", "archive:c1", "ok:已归档「周报」", "refresh", "copy:c1", "end:c1", "ok:对话已结束，历史记录仍会保留", "refresh"]);
  });

  it("offers 撤销 after archiving, which unarchives it and reads the list again", async () => {
    const { d, calls, actions } = deps();
    await conversationMenuItems(conv(), { main: false }, d).find((i) => i.key === "archive")!.onSelect();
    expect(actions.map((a) => a.label)).toEqual(["撤销"]);
    calls.length = 0;
    actions[0].run();
    await vi.waitFor(() => expect(calls).toEqual(["unarchive:c1", "ok:已取消归档「周报」", "refresh"]));
  });

  it("says why when 撤销 fails, and offers no 撤销 when archiving failed", async () => {
    const { d, calls, actions } = deps({ unarchive: async () => Promise.reject(new Error("offline")) });
    await conversationMenuItems(conv(), { main: false }, d).find((i) => i.key === "archive")!.onSelect();
    calls.length = 0;
    actions[0].run();
    await vi.waitFor(() => expect(calls).toEqual(["error:撤销失败：offline", "refresh"]));
    const failed = deps({ archive: async () => Promise.reject(new Error("offline")) });
    await conversationMenuItems(conv(), { main: false }, failed.d).find((i) => i.key === "archive")!.onSelect();
    expect(failed.actions).toEqual([]);
    expect(failed.calls).toEqual(["error:offline", "refresh"]);
  });

  it("optimistically flags the live row archived on success and clears it on undo (#26006)", async () => {
    const flags: Array<[string, boolean]> = [];
    const { d, actions } = deps({ setArchived: (s, archived) => flags.push([s.session_id, archived]) });
    await conversationMenuItems(conv(), { main: false }, d).find((i) => i.key === "archive")!.onSelect();
    expect(flags).toEqual([["c1", true]]);
    flags.length = 0;
    actions[0].run();
    await vi.waitFor(() => expect(flags).toEqual([["c1", false]]));
  });

  it("does not flag archived when the archive POST fails", async () => {
    const flags: Array<[string, boolean]> = [];
    const { d } = deps({ archive: async () => Promise.reject(new Error("boom")), setArchived: (s, archived) => flags.push([s.session_id, archived]) });
    await conversationMenuItems(conv(), { main: false }, d).find((i) => i.key === "archive")!.onSelect();
    expect(flags).toEqual([]);
  });

  it("gives the background supervisor only 复制会话 ID: it is built in, running or not (#5082)", async () => {
    const { d, calls } = deps();
    const items = conversationMenuItems(conv(), { main: false, builtIn: true }, d);
    expect(items.map((i) => i.label)).toEqual(["在新标签页打开", "复制会话 ID"]);
    expect(conversationMenuItems(conv({ status: "offline" }), { main: false, leader: true, builtIn: true }).map((i) => i.key)).toEqual(["open-tab", "copy"]);
    await items.find((i) => i.key === "copy")!.onSelect();
    expect(calls).toEqual(["copy:c1"]);
  });

  it("keeps the menu open with the reason when ending fails", async () => {
    const { d, calls } = deps({ end: async () => Promise.reject(new Error("offline")) });
    const end = conversationMenuItems(conv(), { main: false }, d).find((i) => i.key === "end")!;
    await expect(end.onSelect()).rejects.toThrow("无法结束对话：offline");
    expect(calls).toEqual([]);
  });
});

describe("Mark as read on a conversation's row (#7356)", () => {
  it("is offered only for an Unread conversation while Manual mark as read is on, and marks it as the user's", async () => {
    const { setManualReadLocal } = await import("../lib/manual-read");
    const read: string[] = [];
    const { d } = deps({ markRead: (s) => void read.push(s.session_id) });
    const keys = (s: Session) => conversationMenuItems(s, { main: false }, d).map((i) => i.key);
    expect(keys(conv({ state: "unread", status: "done" }))).not.toContain("mark-read");
    setManualReadLocal(true);
    try {
      expect(keys(conv({ state: "idle", status: "done" }))).not.toContain("mark-read");
      const items = conversationMenuItems(conv({ state: "unread", status: "done" }), { main: true }, d);
      expect(items[1].key).toBe("mark-read");
      void items[1].onSelect?.();
      expect(read).toEqual(["c1"]);
    } finally {
      setManualReadLocal(false);
    }
  });
});
