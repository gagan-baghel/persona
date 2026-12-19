// @vitest-environment jsdom
// The Inbox by keyboard. Audit item 71: Select and Done are one button, so the focus stays on it as it turns, and comes
// back to it when selecting ends from elsewhere (Esc on a row's tick). Audit item 74: on a narrow page the opened item has
// the list's place, so the focus that went with the row moves to the item's title; ‹, Esc or Back returns it to that row,
// or to the row now in its place when the item went to Done, and Esc goes back only there (a wide page has the list
// beside the item, and is left alone).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

type BulkChange = { action: "done" | "reopen"; items: { id: string; version: string }[] };
const calls = vi.hoisted(() => ({ items: [] as InboxItem[], bulk: [] as BulkChange[] }));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string, init?: { json?: BulkChange }) => {
    if (path.startsWith("/inbox?")) return Promise.resolve({ items: calls.items });
    if (path === "/mail/accounts") return Promise.resolve({ accounts: [] });
    if (path === "/inbox/bulk" && init?.json) {
      const request = init.json;
      calls.bulk.push(request);
      const ids = new Set(request.items.map((it) => it.id));
      const done = request.action === "done";
      calls.items = calls.items.map((it) => ids.has(it.id) ? {
        ...it, done_at: done ? new Date().toISOString() : null, done_by: done ? "user" : null,
      } : it);
      return Promise.resolve({ changed: calls.items.filter((it) => ids.has(it.id)), unchanged: [], skipped: [] });
    }
    return Promise.resolve({});
  },
}));
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return { ...m, useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true })) };
});
vi.mock("../../lib/extension-slots", () => ({ useInboxItemPlace: () => undefined }));
vi.mock("../../lib/translate", () => ({ useTranslatePrefs: () => ({ enabled: false }), hubTranslation: () => undefined }));
vi.mock("./LarkThread", () => ({ LarkThread: () => null, chatOfItem: () => ({}) }));

import { reloadInbox, resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { settleRosterDefault } from "../../lib/manager-choice";
import { t } from "../../i18n";
import { Toasts } from "../../ui/atoms";
import { Inbox } from "./Inbox";

settleRosterDefault();
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item = (id: string): InboxItem => ({
  id, source: "lark", kind: "group", account: "feishu", account_name: "Lark", title: `chat ${id}`, preview: "text", count: 1,
  updated_at: "2026-11-09T04:00:00Z", tier: "action", version: `v-${id}`, lark: { feed_id: id, is_group: true },
});

let host: HTMLDivElement;
let root: Root;
// jsdom lays nothing out: what the page draws is what this says (the list hidden while an item has its place: narrow)
let drawn: (el: Element) => boolean;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const render = async (id?: string, toasts = false) => {
  act(() => root.render(<><Inbox id={id} onToggleSidebar={() => {}} />{toasts && <Toasts />}</>));
  await flush();
};
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
const rowLink = (id: string) => host.querySelector<HTMLAnchorElement>(`[data-item="${id}"] > a`)!;
const list = () => host.querySelector<HTMLElement>(`section[aria-label="${t("inbox-inbox.list")}"]`)!;
const detail = () => host.querySelector<HTMLElement>(`section[aria-label="${t("inbox-inbox.detail")}"]`)!;
const title = () => detail().querySelector<HTMLElement>("h2[data-item-title]")!;
// Done in the opened item's header, which goes back to the list
const headerDone = () => [...detail().querySelectorAll("button")].find((b) => b.textContent?.trim() === "已处理")!;
const doneSection = () => host.querySelector<HTMLElement>('[data-section="done"]')!;
// the section bar opens on Needs you (#9053); All stacks Done under the open sections, where it folds
const showAll = () => act(() => host.querySelector<HTMLButtonElement>('[data-bar-choice="all"]')!.click());
// narrow: the opened item and the list take turns, and what is in the hidden one is not drawn
const narrow = () => {
  drawn = (el) => (location.pathname !== "/inbox" ? !list().contains(el) : !detail().contains(el));
};
const escape = (target: EventTarget = document.activeElement ?? window) =>
  act(() => { target.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
const popped = (go: () => void) =>
  new Promise<void>((done, fail) => {
    const timer = setTimeout(() => fail(new Error("no Back happened")), 1_000);
    addEventListener("popstate", () => (clearTimeout(timer), done()), { once: true });
    go();
  });

beforeEach(async () => {
  calls.bulk = [];
  calls.items = [item("a1"), item("a2"), item("a3"), { ...item("d1"), done_at: new Date().toISOString(), done_by: "user" }];
  resetInboxForTests();
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  // as a browser that answers a scroll with a promise (an effect handing it back to React broke the page)
  Element.prototype.scrollIntoView = vi.fn(() => Promise.resolve()) as unknown as Element["scrollIntoView"];
  drawn = () => true;
  Object.defineProperty(Element.prototype, "checkVisibility", { configurable: true, value(this: Element) { return drawn(this); } });
  history.pushState(null, "", "/inbox");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await render();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  delete (Element.prototype as { checkVisibility?: unknown }).checkVisibility;
  history.replaceState(null, "", "/");
});

describe("Select / Done keep the focus (audit item 71)", () => {
  it("stays on the one button as Select turns into Done and back", async () => {
    const select = button("选择")!;
    act(() => select.focus());
    await act(async () => select.click());
    await flush();
    expect(document.activeElement?.textContent?.trim()).toBe("完成");
    expect(document.activeElement).toBe(select);
    await act(async () => (document.activeElement as HTMLButtonElement).click());
    await flush();
    expect(document.activeElement?.textContent?.trim()).toBe("选择");
  });

  it("comes back to Select when Esc on a row's tick ends selecting", async () => {
    await act(async () => button("选择")!.click());
    await flush();
    const tick = host.querySelector<HTMLElement>('[data-item="a1"] [role="checkbox"]')!;
    act(() => tick.focus());
    await escape(tick);
    await flush();
    expect(host.querySelector('[role="checkbox"]')).toBeNull();
    expect(document.activeElement?.textContent?.trim()).toBe("选择");
  });
});

describe("the opened item and its row by keyboard on a narrow page (audit item 74)", () => {
  it("moves the focus to the item, and Esc brings it back to the row it was opened from", async () => {
    // narrow: the list is hidden while an item is open, and what was in it with it
    drawn = (el) => !(location.pathname !== "/inbox" && list().contains(el));
    const link = rowLink("a2");
    act(() => link.focus());
    act(() => link.click());
    await render("a2");
    // the item's title, which says what opened (a heading that takes the focus, with its ring)
    expect(document.activeElement).toBe(title());
    expect(title().textContent).toContain("chat a2");

    await popped(() => void escape());
    expect(location.pathname).toBe("/inbox");
    drawn = (el) => !detail().contains(el); // the list has its place back; the item's pane is hidden
    await render();
    expect(document.activeElement).toBe(rowLink("a2"));
  });

  it("leaves Esc to a field, and to a wide page, where the list is beside the item", async () => {
    act(() => rowLink("a1").click());
    await render("a1");
    // wide: the list is drawn beside the item, so Esc does not leave it
    await escape(window);
    expect(location.pathname).toBe("/inbox/a1");
    // narrow, but typing in a field: Esc is the field's
    drawn = (el) => !list().contains(el) && el !== list();
    const field = document.createElement("textarea");
    detail().append(field);
    act(() => field.focus());
    await escape(field);
    expect(location.pathname).toBe("/inbox/a1");
    field.remove();
  });

  // Done from the item files it under Done: its row there is a new one. The focus goes to the row now in its place, not
  // after it into Done, and the list does not scroll there (with Done open, it jumped to the Done section); under the
  // Needs you choice, where Done is not drawn, the list stays on Needs you
  it.each([["open"], ["folded"], ["not shown"]])("after Done in the item's header, with Done %s, comes back to the row now in its place", async (fold) => {
    if (fold !== "not shown") showAll();
    if (fold === "open") {
      await act(async () => doneSection().querySelector<HTMLButtonElement>("button[aria-expanded]")!.click());
      await flush();
    }
    narrow();
    act(() => rowLink("a1").focus());
    act(() => rowLink("a1").click());
    await render("a1");
    expect(document.activeElement).toBe(title());
    vi.mocked(Element.prototype.scrollIntoView).mockClear();
    act(() => headerDone().focus());
    await popped(() => act(() => headerDone().click()));
    await render();
    expect(location.pathname).toBe("/inbox");
    if (fold === "open") expect(doneSection().querySelector('[data-item="a1"]')).not.toBeNull();
    expect(document.activeElement).toBe(rowLink("a2"));
    if (fold === "not shown") {
      expect(host.querySelector('[data-bar-choice="action"]')?.getAttribute("aria-checked")).toBe("true");
      expect(doneSection()).toBeNull();
      return;
    }
    const scrolled = vi.mocked(Element.prototype.scrollIntoView).mock.contexts as Element[];
    expect(scrolled.filter((el) => doneSection().contains(el))).toEqual([]);
  });

  it("leaves a wide page's list alone after Done in the item's header, with Done open", async () => {
    showAll();
    await act(async () => doneSection().querySelector<HTMLButtonElement>("button[aria-expanded]")!.click());
    await flush();
    act(() => rowLink("a1").click());
    await render("a1");
    vi.mocked(Element.prototype.scrollIntoView).mockClear();
    act(() => headerDone().focus());
    await popped(() => act(() => headerDone().click()));
    await render();
    expect(doneSection().querySelector('[data-item="a1"]')).not.toBeNull();
    // as before the narrow page's rule: nothing in Done takes the focus, and the list is not scrolled there
    expect(doneSection().contains(document.activeElement)).toBe(false);
    const scrolled = vi.mocked(Element.prototype.scrollIntoView).mock.contexts as Element[];
    expect(scrolled.filter((el) => doneSection().contains(el))).toEqual([]);
  });

  it("keeps a focus still in sight: a wide page's row stays focused when it opens its item", async () => {
    const link = rowLink("a1");
    act(() => link.focus());
    act(() => link.click());
    await render("a1");
    expect(document.activeElement).toBe(link);
  });

  // an item opened from outside the Inbox (a link, ⌘K) lands the list on Done, where it lives, and the list stays there
  // (#9053): back on it, the focus is on the item's row in Done
  it("comes back to the item's row in the section an item from outside landed the list on", async () => {
    narrow();
    await act(async () => history.pushState(null, "", "/inbox/d1"));
    await render("d1");
    expect(host.querySelector('[data-bar-choice="done"]')?.getAttribute("aria-checked")).toBe("true");
    expect(document.activeElement).toBe(title());
    await act(async () => popped(() => history.back()));
    await render();
    expect(location.pathname).toBe("/inbox");
    expect(host.querySelector('[data-bar-choice="done"]')?.getAttribute("aria-checked")).toBe("true");
    expect(document.activeElement).toBe(rowLink("d1"));
  });

  // its row gone from the section the list landed on (moved back out of Done while open), nothing of it is drawn to
  // return to: the focus goes to the section bar's choice, not the page
  it("comes back to the section bar's choice when the item's row is no longer in the section shown", async () => {
    narrow();
    await act(async () => history.pushState(null, "", "/inbox/d1"));
    await render("d1");
    expect(host.querySelector('[data-bar-choice="done"]')?.getAttribute("aria-checked")).toBe("true");
    calls.items = calls.items.map((it) => ((it as InboxItem).id === "d1" ? { ...(it as InboxItem), done_at: undefined, done_by: undefined } : it));
    await act(async () => { await reloadInbox(); });
    await flush();
    await act(async () => popped(() => history.back()));
    await render();
    expect(location.pathname).toBe("/inbox");
    expect(document.activeElement).toBe(host.querySelector('[data-bar-choice="done"]'));
  });
});

describe("J / K and ? (the Inbox's single keys)", () => {
  const press = (key: string, target: EventTarget = document.body, over: KeyboardEventInit = {}) =>
    act(() => { target.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...over })); });

  it("J opens the first row, then the next; K the one before; none while selecting", async () => {
    press("j");
    expect(location.pathname).toBe("/inbox/a1");
    await render("a1");
    press("j");
    expect(location.pathname).toBe("/inbox/a2");
    await render("a2");
    press("k");
    expect(location.pathname).toBe("/inbox/a1");
    await render("a1");
    // at the top K stays
    press("k");
    expect(location.pathname).toBe("/inbox/a1");
    await act(async () => button("选择")!.click());
    await flush();
    press("j");
    expect(location.pathname).toBe("/inbox/a1");
  });

  it("moves one row from an older item opened through the conversation switcher", async () => {
    await loadConversation();
    press("j");
    expect(location.pathname).toBe("/inbox/a1");
    await render("a1");
    const older = chatSwitcher()?.querySelector<HTMLAnchorElement>('a[href="/inbox/a3"]')!;
    expect(older.textContent).toContain("Member B");
    expect(older.textContent).toContain("Confirm the string length");
    expect(chatSwitcher()?.textContent).not.toContain("Demo Group");
    act(() => older.focus());
    act(() => older.click());
    expect(location.pathname).toBe("/inbox/a3");
    await render("a3");
    expect(older.getAttribute("aria-current")).toBe("page");
    expect(document.activeElement).toBe(older);
    expect(title().textContent).toContain("Demo Group");
    expect(rowLink("a1").getAttribute("aria-current")).toBe("page");
    expect(rowLink("a3")).toBeNull();
    press("j", older);
    expect(location.pathname).toBe("/inbox/a2");
    await render("a2");
    expect(chatSwitcher()).toBeNull();
    press("k");
    expect(location.pathname).toBe("/inbox/a1");
  });

  it("? lists the keys", async () => {
    press("?", document.body, { shiftKey: true });
    const list = document.querySelector("[data-inbox-keys]");
    expect(list?.textContent).toContain("J");
    expect(list?.textContent).toContain(t("inbox-quick.key_background"));
  });
});

const chatSwitcher = () => detail().querySelector("[data-inbox-chat-switcher]");

async function loadConversation() {
  const [latest, other, earlier, filed] = calls.items;
  const chat = { feed_id: "demo-chat", is_group: true };
  calls.items = [
    { ...latest, lark: chat, title: "Choose a kite color", where: "Demo Group", sender: "Member A" },
    other,
    { ...earlier, lark: chat, title: "Demo Group：Check an earlier item", where: "Demo Group", sender: "Member B", summary: "Confirm the string length" },
    { ...filed, lark: chat },
    { ...item("fyi"), lark: chat, tier: "fyi" },
  ];
  await act(() => reloadInbox());
  await flush();
}

it("marks the current section's conversation items done and reopens them through Undo", async () => {
  await loadConversation();
  act(() => rowLink("a1").click());
  await render("a1", true);
  const strip = chatSwitcher()!;
  expect([...strip.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual(["/inbox/a1", "/inbox/a3"]);
  expect(strip.querySelector("[aria-current=page]")?.getAttribute("href")).toBe("/inbox/a1");
  const allDone = button(t("inbox-inboxdetail.chat_mark_all_done"))!;
  await popped(() => act(() => allDone.click()));
  await render(undefined, true);
  expect(location.pathname).toBe("/inbox");
  expect(rowLink("a1")).toBeNull();
  expect(rowLink("a2")).not.toBeNull();
  const items = [{ id: "a1", version: "v-a1" }, { id: "a3", version: "v-a3" }];
  expect(calls.bulk).toEqual([{ action: "done", items }]);
  const undo = [...document.querySelectorAll("button")].findLast((b) => b.textContent?.trim() === t("lib-inbox.undo"))!;
  await act(async () => undo.click());
  await flush();
  expect(calls.bulk).toEqual([{ action: "done", items }, { action: "reopen", items }]);
  expect(rowLink("a1")).not.toBeNull();
  expect(rowLink("a3")).toBeNull();
});
