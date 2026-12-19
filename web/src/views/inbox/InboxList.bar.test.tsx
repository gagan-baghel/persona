// @vitest-environment jsdom
// The Inbox's section bar (docs/assistant/inbox.md "Section bar", #9053): it opens on 需要你, each choice shows its
// section alone with its title as a heading, the counts are in their tones and spoken with the names, the arrow keys
// move along it, a search shows 全部 and clearing it goes back, a choice with nothing in it says so in its own words,
// and the grouping is its trailing menu. The rules themselves are replayed from spec/fixtures/inbox (lib/inbox-bar.test.ts).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const hub = vi.hoisted(() => ({ items: [] as unknown[], waiting: true }));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string) => {
    if (path === "/mail/accounts") return Promise.resolve({ accounts: [{ id: "a1", email: "me@example.com" }] });
    if (path.startsWith("/inbox?")) return Promise.resolve({ items: hub.items });
    return Promise.resolve({});
  },
}));
// an agent waiting on you, counted in 需要你
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  const interactions = [{ id: "ix1", machine_id: "m", session_id: "s1", session_title: "改登录页", kind: "question" }];
  return { ...m, useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true, interactions: (hub.waiting ? interactions : []) as never })) };
});

import { InboxList } from "./InboxList";
import { barFade } from "./InboxBar";
import { t } from "../../i18n";
import { reloadInbox, resetInboxForTests, type InboxChannelKind, type InboxItem } from "../../lib/inbox";
import { resetMailForTests } from "../../lib/mail";
import { edgeMask } from "../chat/edge-fade";
import { renderToStaticMarkup } from "react-dom/server";
import { Icon } from "../../ui/icons";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item = (id: string, patch: Partial<InboxItem> = {}): InboxItem => ({
  id, source: "lark", kind: "group", account: "feishu", account_name: "Lark", title: `chat ${id}`, preview: "text", count: 1,
  updated_at: "2026-11-09T04:00:00Z", tier: "action", version: `v-${id}`, lark: { feed_id: id, is_group: true }, ...patch,
});
// 需要你: two items (and the agent); 进行中: one; 知悉即可: two; 已折叠: one; 已处理: one
const everySection = () => [
  item("a1", { summary: "合同条款确认" }), item("a2"), item("w1", { status: "working" }), item("f1", { tier: "fyi" }),
  item("f2", { tier: "fyi", summary: "合同的附件" }), item("n1", { tier: "noise" }), item("d1", { done_at: "2026-11-09T05:00:00Z", done_by: "user" }),
];

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const choices = () => [...host.querySelectorAll<HTMLButtonElement>("[data-bar-choice]")];
const choice = (id: string) => host.querySelector<HTMLButtonElement>(`[data-bar-choice="${id}"]`)!;
const chosen = () => choices().find((b) => b.getAttribute("aria-checked") === "true")?.dataset.barChoice;
const sections = () => [...host.querySelectorAll<HTMLElement>("[data-section]")].map((s) => s.dataset.section);
const pick = (id: string) => act(() => choice(id).click());
const key = (el: HTMLElement, k: string) => act(() => { el.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true })); });
const typeSearch = async (text: string) => {
  const input = host.querySelector<HTMLInputElement>('input[aria-label="搜索收件箱"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, text);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await flush();
};
const show = async () => {
  act(() => root.render(<InboxList />));
  await flush();
};

beforeEach(() => {
  hub.items = everySection();
  hub.waiting = true;
  localStorage.clear();
  resetInboxForTests();
  resetMailForTests();
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  Element.prototype.scrollIntoView = vi.fn();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("the Inbox's section bar (#9053)", () => {
  it("opens on 需要你, with each count in its tone and spoken with its choice's name", async () => {
    await show();
    const bar = host.querySelector('[role="radiogroup"]')!;
    expect(bar.getAttribute("aria-label")).toBe("分段");
    // over the list's scroller, so it stays in sight
    expect(bar.closest("[data-inbox-list-scroll]")).toBeNull();
    // 已折叠 has a choice of its own while it has a row, before 已处理
    expect(choices().map((b) => b.dataset.barChoice)).toEqual(["action", "working", "fyi", "noise", "done", "all"]);
    expect(choices().map((b) => b.textContent)).toEqual(["需要你3", "进行中1", "知悉即可2", "已折叠1", "已处理", "全部"]);
    expect(chosen()).toBe("action");
    expect(choices().map((b) => b.tabIndex)).toEqual([0, -1, -1, -1, -1, -1]);
    expect(choices().map((b) => b.getAttribute("aria-label"))).toEqual(["需要你，3", "进行中，1", "知悉即可，2", "已折叠，1", null, null]);
    // the blue of 需要你 (the agent waiting counts), the neutral tone for the rest; the number is in the name, not read twice
    const badge = (id: string) => choice(id).querySelector<HTMLElement>("[data-count-badge]");
    expect([badge("action")?.dataset.countBadge, badge("working")?.dataset.countBadge, badge("fyi")?.dataset.countBadge, badge("noise")?.dataset.countBadge]).toEqual(["needs", "neutral", "neutral", "neutral"]);
    expect(badge("action")?.getAttribute("aria-hidden")).toBe("true");
    expect(badge("done")).toBeNull();
    // only 需要你 is drawn, its title a heading that doesn't fold
    expect(sections()).toEqual(["action"]);
    expect(host.querySelector('[data-section="action"] h3')?.textContent).toContain("需要你");
    expect(host.querySelector('[data-section="action"] > div > button[aria-expanded]')).toBeNull();
  });

  it("shows 已折叠 alone and open under its own choice, and folded at the end of 全部 as before", async () => {
    await show();
    pick("noise");
    expect(chosen()).toBe("noise");
    expect(sections()).toEqual(["noise"]);
    const noise = host.querySelector('[data-section="noise"]')!;
    expect(noise.querySelector("h3")?.textContent).toContain("已折叠");
    expect(noise.querySelector(":scope > div > button[aria-expanded]")).toBeNull(); // a heading that doesn't fold
    expect([...noise.querySelectorAll("[data-item]")].map((r) => r.getAttribute("data-item"))).toEqual(["n1"]);
    pick("all");
    expect(host.querySelector('[data-section="noise"] > div > button[aria-expanded]')?.getAttribute("aria-expanded")).toBe("false");
  });

  it("shows a choice's section alone with its title's actions, and 全部 stacks them all as before", async () => {
    await show();
    pick("fyi");
    expect(chosen()).toBe("fyi");
    expect(sections()).toEqual(["fyi"]);
    const fyi = host.querySelector('[data-section="fyi"]')!;
    expect(fyi.querySelector("h3")?.textContent).toContain("知悉即可");
    expect([...fyi.querySelectorAll("button")].some((b) => b.textContent === "全部设为已看")).toBe(true);
    expect([...fyi.querySelectorAll("[data-item]")].map((r) => r.getAttribute("data-item"))).toEqual(["f1", "f2"]);

    pick("done");
    expect(sections()).toEqual(["done"]);
    expect(host.querySelector('[data-section="done"] h3')?.textContent).toContain("已处理");
    expect(host.querySelector('[data-section="done"] [data-item="d1"]')?.closest("[inert]")).toBeNull();

    pick("all");
    expect(sections()).toEqual(["action", "working", "fyi", "noise", "done"]);
    const folds = (k: string) => host.querySelector(`[data-section="${k}"] > div > button[aria-expanded]`)?.getAttribute("aria-expanded");
    expect(["action", "working", "fyi", "noise", "done"].map(folds)).toEqual(["true", undefined, "true", "false", "false"]);
  });

  it("moves along the bar with the arrow keys, Home and End, choosing as it goes", async () => {
    await show();
    act(() => choice("action").focus());
    await key(choice("action"), "ArrowRight");
    expect(chosen()).toBe("working");
    expect(document.activeElement).toBe(choice("working"));
    expect(choice("working").tabIndex).toBe(0);
    await key(choice("working"), "End");
    expect(chosen()).toBe("all");
    expect(document.activeElement).toBe(choice("all"));
    await key(choice("all"), "Home");
    expect(chosen()).toBe("action");
    await key(choice("action"), "ArrowLeft");
    expect(chosen()).toBe("all");
    expect(sections()).toEqual(["action", "working", "fyi", "noise", "done"]);
  });

  it("searches the whole Inbox: its text shows 全部 with the matches' counts, a choice narrows, clearing goes back", async () => {
    await show();
    pick("fyi");
    await typeSearch("合同");
    expect(chosen()).toBe("all");
    expect(choices().map((b) => b.textContent)).toEqual(["需要你1", "知悉即可1", "全部"]);
    expect(sections()).toEqual(["action", "fyi"]);
    pick("action");
    expect(sections()).toEqual(["action"]);
    await typeSearch("");
    expect(chosen()).toBe("fyi");
    expect(sections()).toEqual(["fyi"]);
  });

  it("says a choice with nothing in it is empty in its own words, not 都处理完了", async () => {
    hub.items = [item("f1", { tier: "fyi" })];
    hub.waiting = false;
    await show();
    expect(chosen()).toBe("action");
    const empty = host.querySelector<HTMLElement>("[data-inbox-section-empty]")!;
    expect(empty.dataset.inboxSectionEmpty).toBe("action");
    // its own words, and under them where the rest are, as the other empty states draw their line
    expect(empty.querySelector("p")?.textContent).toBe("暂无需要你处理的事项");
    expect(empty.querySelector("[data-inbox-empty-hint]")?.textContent).toBe(t("inbox-inboxlist.empty_section_hint"));
    expect(empty.querySelector("[data-inbox-empty-hint]")?.className).toContain("text-ink-3");
    expect(host.textContent).not.toContain("已全部处理完毕");
    expect(host.querySelector(".bg-green-tint")).toBeNull();
    // no count at zero, and the rows elsewhere are counted right above
    expect(choices().map((b) => b.textContent)).toEqual(["需要你", "知悉即可1", "全部"]);
  });

  it("keeps a chosen choice while it empties, and says so", async () => {
    await show();
    pick("working");
    hub.items = everySection().map((it) => (it.id === "w1" ? { ...it, done_at: "2026-11-09T06:00:00Z", done_by: "manager" } : it));
    await act(async () => { await reloadInbox(); });
    await flush();
    expect(chosen()).toBe("working");
    expect(choice("working").textContent).toBe("进行中");
    expect(host.querySelector("[data-inbox-section-empty] p")?.textContent).toBe("暂无进行中的事项");
    expect(host.querySelector("[data-inbox-section-empty] [data-inbox-empty-hint]")?.textContent).toBe(t("inbox-inboxlist.empty_section_hint"));
    // left, it goes: no row and not chosen
    pick("action");
    expect(choice("working")).toBeNull();
  });

  it("says what comes to 已处理 under its empty words, not where the rest are", async () => {
    await show();
    pick("done");
    // its one item moved back: nothing done, with the rest counted above
    hub.items = everySection().map((it) => (it.id === "d1" ? { ...it, done_at: undefined, done_by: undefined } : it));
    await act(async () => { await reloadInbox(); });
    await flush();
    expect(chosen()).toBe("done");
    const empty = host.querySelector<HTMLElement>("[data-inbox-section-empty]")!;
    expect(empty.dataset.inboxSectionEmpty).toBe("done");
    expect(empty.querySelector("p")?.textContent).toBe("暂无已处理的事项");
    expect(empty.querySelector("[data-inbox-empty-hint]")?.textContent).toBe(t("inbox-inboxlist.empty_done_hint"));
  });

  it("says 都处理完了 only when nothing is open anywhere, with 已处理 still a choice", async () => {
    hub.items = [item("d1", { done_at: "2026-11-09T05:00:00Z", done_by: "user" })];
    hub.waiting = false;
    await show();
    expect(host.textContent).toContain("已全部处理完毕");
    expect(host.querySelector("[data-inbox-section-empty]")).toBeNull();
    expect(choices().map((b) => b.dataset.barChoice)).toEqual(["action", "done", "all"]);
    // 全部: the same, with 已处理 under it
    pick("all");
    expect(host.textContent).toContain("已全部处理完毕");
    expect(sections()).toEqual(["done"]);
  });

  // hidden, not greyed (docs/assistant/inbox.md "Section bar"): neither In progress nor Done is grouped by source or time;
  // its place stays, so All doesn't move under the pointer
  it("has the grouping in its trailing menu, hidden (its place kept) where the choice is not grouped", async () => {
    await show();
    const grouping = () => host.querySelector<HTMLButtonElement>('[data-inbox-bar] button[aria-label="分组方式"]')!;
    const hidden = () => {
      const box = grouping().closest("[data-bar-grouping]")!;
      const out = box.hasAttribute("inert");
      expect(box.classList.contains("invisible")).toBe(out);
      return out;
    };
    expect(hidden()).toBe(false);
    expect(grouping().disabled).toBe(false);
    // a menu, said so; its own mark, not the filters'
    expect(grouping().getAttribute("aria-haspopup")).toBe("menu");
    expect(grouping().getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('[role="radiogroup"][aria-label="分组方式"]')).toBeNull(); // no row of its own
    // the grouping's own mark, not the filters' (DESIGN_SYSTEM 3.4 "List controls")
    const filterMark = renderToStaticMarkup(<Icon name="filter" />).match(/ d="([^"]+)"/)?.[1];
    expect(grouping().querySelector("svg")?.innerHTML).toBe(renderToStaticMarkup(<Icon name="list-tree" />).replace(/^<svg[^>]*>|<\/svg>$/g, ""));
    expect(grouping().querySelector("path")?.getAttribute("d")).not.toBe(filterMark);
    act(() => grouping().click());
    expect(grouping().getAttribute("aria-expanded")).toBe("true");
    act(() => document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    pick("done");
    expect(hidden()).toBe(true);
    pick("working");
    expect(hidden()).toBe(true);
    pick("fyi");
    expect(hidden()).toBe(false);
    pick("all");
    expect(hidden()).toBe(false);
  });

  // blank text in the field searches nothing (the rows don't narrow), so the bar doesn't take it as a search either
  it("takes blank search text as no search", async () => {
    hub.items = [];
    hub.waiting = false;
    await show();
    await typeSearch("   ");
    expect(chosen()).toBe("action");
    expect(host.querySelector("[data-inbox-filtered-empty]")).toBeNull();
    expect(host.textContent).toContain("已全部处理完毕");
  });

  // a pill cut at an edge reads as going on, never as a sliver beside All or at the row's start (#21821)
  it("fades the sections' row by the usual widths at each edge with anything past it, the edge's outer px clear", () => {
    expect(barFade(0, 0)).toBeUndefined();
    // a few px past the end fade as much as many: a pill cut there fades out before the edge, its last px clear (#21821)
    expect(barFade(0, 3)).toBe("linear-gradient(90deg,#000 0px,#000 calc(100% - 44px),transparent calc(100% - 10px))");
    expect(barFade(0, 300)).toBe(barFade(0, 3));
    expect(barFade(120, 0)).toBe("linear-gradient(90deg,transparent 6px,#000 28px,#000 100%)");
    // the widths every other sideways row fades by (its own copy of them)
    const both = barFade(300, 300)!;
    expect(edgeMask({ left: true, right: true })).toContain("#000 28px,#000 calc(100% - 44px)");
    expect(both).toContain("#000 28px,#000 calc(100% - 44px)");
  });

  it("keeps All beside the grouping, out of the row of sections that scrolls sideways", async () => {
    await show();
    const strip = host.querySelector<HTMLElement>("[data-bar-strip]")!;
    expect([...strip.querySelectorAll<HTMLElement>("[data-bar-choice]")].map((b) => b.dataset.barChoice)).toEqual(["action", "working", "fyi", "noise", "done"]);
    expect(strip.contains(choice("all"))).toBe(false);
    expect(choice("all").closest('[role="radiogroup"]')).toBe(strip.closest('[role="radiogroup"]'));
    expect(choice("all").textContent).toBe("全部");
    // the arrows go on from the row to All, and End reaches it
    choice("action").focus();
    key(choice("action"), "End");
    expect(chosen()).toBe("all");
    expect(document.activeElement).toBe(choice("all"));
    key(choice("all"), "ArrowRight");
    expect(chosen()).toBe("action");
  });

  it("caps a count at 99+ and still says the exact number", async () => {
    hub.items = Array.from({ length: 120 }, (_, i) => item(`a${i}`));
    await show();
    expect(choice("action").querySelector("[data-count-badge]")?.textContent).toBe("99+");
    expect(choice("action").getAttribute("aria-label")).toBe("需要你，121");
  });
});

// docs/assistant/inbox.md "Channels and scopes" (#21259): By channel is a grouping the menu offers once some item names its
// connector's channel; kept on this device as the others, and drawn as By source while no item has one.
describe("By channel in the grouping menu", () => {
  const conn = (id: string, channel?: { id: string; kind: InboxChannelKind; name?: string }) =>
    item(id, { source: "examplechat", account: "examplechat", account_name: "Example chat", lark: undefined, connector: { thread: id, ...(channel && { channel }) } });
  const grouping = () => host.querySelector<HTMLButtonElement>(`[data-inbox-bar] button[aria-label="${t("inbox-inboxlist.grouping")}"]`)!;
  const radios = () => [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')];
  const options = () => radios().map((el) => [el.textContent, el.getAttribute("aria-checked")]);
  const groups = () => [...host.querySelectorAll<HTMLElement>('[data-section="action"] [data-group]')].map((g) => g.dataset.group!.split("|")[2]);
  const [bySource, byChannel, byTime] = [t("inbox-inboxlist.by_source"), t("inbox-inboxlist.by_channel"), t("inbox-inboxlist.by_time")];

  beforeEach(() => {
    hub.waiting = false;
  });

  it("is not offered while no item names a channel", async () => {
    hub.items = [item("l1"), conn("g1")];
    await show();
    act(() => grouping().click());
    expect(options()).toEqual([[bySource, "true"], [byTime, "false"]]);
  });

  it("is offered once one does, groups a connector's items by channel, and is kept on this device", async () => {
    hub.items = [item("l1"), conn("c1", { id: "oc_a", kind: "group", name: "Room A" }), conn("c2", { id: "oc_b", kind: "group", name: "Room B" })];
    await show();
    expect(groups()).toEqual(["lark", "c:examplechat"]);
    act(() => grouping().click());
    expect(options()).toEqual([[bySource, "true"], [byChannel, "false"], [byTime, "false"]]);
    await act(async () => radios().find((el) => el.textContent === byChannel)!.click());
    await flush();
    expect(localStorage.getItem("inbox.grouping")).toBe("channel");
    expect(groups()).toEqual(["lark", "ch:examplechat:oc_a", "ch:examplechat:oc_b"]);
    expect(host.querySelector('[data-group="|action|ch:examplechat:oc_a"]')?.textContent).toContain("Room A");
  });

  it("stays in the menu while chosen, and draws as By source with no channel", async () => {
    localStorage.setItem("inbox.grouping", "channel");
    hub.items = [item("l1"), conn("g1")];
    await show();
    expect(groups()).toEqual(["lark", "c:examplechat"]);
    act(() => grouping().click());
    expect(options()).toEqual([[bySource, "false"], [byChannel, "true"], [byTime, "false"]]);
  });
});

describe("the Inbox's two filter menus (R1 / B, 2026-12)", () => {
  const filters = () => host.querySelector<HTMLElement>('[role="group"][aria-label="筛选"]')!;
  const menuButton = (id: "source" | "kind") => host.querySelector<HTMLButtonElement>(`[data-filter-menu="${id}"]`)!;
  const radios = () => [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')];
  const options = () => radios().map((el) => [el.textContent?.trim(), el.getAttribute("aria-checked")]);
  const open = async (id: "source" | "kind") => {
    await act(async () => menuButton(id).click());
    await flush();
  };
  const choose = async (id: "source" | "kind", label: string) => {
    await open(id);
    const row = radios().find((el) => el.textContent?.trim() === label);
    expect(row, `${id} menu offers ${label}`).toBeTruthy();
    await act(async () => row!.click());
    await flush();
  };
  const rowIds = () => [...host.querySelectorAll("[data-item]")].map((r) => r.getAttribute("data-item"));
  const mailItem = (id: string) => item(id, { source: "mail", kind: "mail", account: "a1", account_name: "me@example.com", lark: undefined, mail: { account_id: "a1", uids: [1] } as InboxItem["mail"] });

  it("draws one row under the search: Source and Kind of one width, each saying 全部…, then ⋯; no chips, no Clear chip, no expand toggle", async () => {
    // an old device's stored flag for the chip strip's wrapping changes nothing
    localStorage.setItem("inbox.filters.expanded", "1");
    await show();
    const row = filters();
    expect([...row.querySelectorAll<HTMLElement>("[data-filter-menu]")].map((b) => [b.dataset.filterMenu, b.textContent?.trim(), b.getAttribute("aria-label"), b.getAttribute("aria-haspopup")]))
      .toEqual([["source", "全部来源", "来源：全部来源", "menu"], ["kind", "全部类型", "类型：全部类型", "menu"]]);
    // two columns of one width, on a phone too
    expect(menuButton("source").parentElement).toBe(menuButton("kind").parentElement);
    expect(menuButton("source").parentElement!.className).toContain("grid-cols-2");
    expect(menuButton("source").hasAttribute("data-on")).toBe(false);
    expect(menuButton("source").className).not.toContain("bg-accent/12");
    expect(row.querySelector("button[aria-pressed]")).toBeNull();
    expect(host.querySelector("[data-clear-filters], [data-expand-filters], [data-source-kind-divider]")).toBeNull();
    expect(row.querySelector('button[aria-label="更多操作"]')).not.toBeNull();
  });

  it("Source lists 全部来源 first, then Lark and the mail account; a choice filters, is said on the tinted button and checked; 全部来源 clears it", async () => {
    hub.items = [item("l1"), mailItem("m1")];
    hub.waiting = false;
    await show();
    await open("source");
    expect(document.querySelector('[role="menu"]')?.textContent).toContain("来源");
    expect(options()).toEqual([["全部来源", "true"], ["飞书", "false"], ["me@example.com", "false"]]);
    await act(async () => radios()[1]!.click());
    await flush();
    expect(radios()).toEqual([]);
    expect(localStorage.getItem("inbox.source")).toBe("feishu");
    expect(rowIds()).toEqual(["l1"]);
    expect(menuButton("source").textContent?.trim()).toBe("飞书");
    expect(menuButton("source").getAttribute("aria-label")).toBe("来源：飞书");
    expect(menuButton("source").dataset.on).toBe("true");
    expect(menuButton("source").className).toContain("bg-accent/12");
    expect(menuButton("source").className).toContain("text-accent-ink");
    expect(menuButton("kind").hasAttribute("data-on")).toBe(false);

    await choose("source", "me@example.com");
    expect(localStorage.getItem("inbox.source")).toBe("a1");
    expect(rowIds()).toEqual(["m1"]);
    await open("source");
    expect(options()).toEqual([["全部来源", "false"], ["飞书", "false"], ["me@example.com", "true"]]);
    await act(async () => radios()[0]!.click());
    await flush();
    expect(localStorage.getItem("inbox.source")).toBeNull();
    expect(rowIds()).toEqual(["l1", "m1"]);
    expect(menuButton("source").textContent?.trim()).toBe("全部来源");
    expect(menuButton("source").hasAttribute("data-on")).toBe(false);
  });

  it("Kind sets and clears the kind as the chips did; the Agent filter leaves the source, a source leaves the Agent filter", async () => {
    hub.items = [item("g1"), item("d1", { kind: "dm", lark: { feed_id: "d1", is_group: false } })];
    await show();
    await open("kind");
    expect(options()).toEqual([["全部类型", "true"], ["@我", "false"], ["私聊", "false"], ["群聊", "false"], ["机器人", "false"], ["文档评论", "false"], ["邮件", "false"], ["Agent", "false"]]);
    await act(async () => radios().find((el) => el.textContent === "私聊")!.click());
    await flush();
    expect(localStorage.getItem("inbox.kind")).toBe("dm");
    expect(rowIds()).toEqual(["d1"]);
    expect(menuButton("kind").textContent?.trim()).toBe("私聊");
    expect(menuButton("kind").getAttribute("aria-label")).toBe("类型：私聊");
    expect(menuButton("kind").dataset.on).toBe("true");

    // a source beside a kind keeps it
    await choose("source", "飞书");
    expect([localStorage.getItem("inbox.source"), localStorage.getItem("inbox.kind")]).toEqual(["feishu", "dm"]);
    // Agents have no source
    await choose("kind", "Agent");
    expect([localStorage.getItem("inbox.source"), localStorage.getItem("inbox.kind")]).toEqual([null, "agent"]);
    expect(menuButton("source").textContent?.trim()).toBe("全部来源");
    await choose("source", "飞书");
    expect([localStorage.getItem("inbox.source"), localStorage.getItem("inbox.kind")]).toEqual(["feishu", null]);
    expect(menuButton("kind").textContent?.trim()).toBe("全部类型");

    await choose("kind", "群聊");
    expect(rowIds()).toEqual(["g1"]);
    await choose("kind", "全部类型");
    expect(localStorage.getItem("inbox.kind")).toBeNull();
    expect(localStorage.getItem("inbox.source")).toBe("feishu");
    expect(rowIds()).toEqual(["d1", "g1"]);
  });

  it("a source kept from before that is no longer listed stays in sight on its button, so it can be cleared", async () => {
    localStorage.setItem("inbox.source", "gone");
    await show();
    expect(menuButton("source").textContent?.trim()).toBe("gone");
    expect(menuButton("source").dataset.on).toBe("true");
    await choose("source", "全部来源");
    expect(localStorage.getItem("inbox.source")).toBeNull();
  });
});
