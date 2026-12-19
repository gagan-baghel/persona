// @vitest-environment jsdom
// Selecting in the inbox (#2059): "Select" at the top right turns the open items in sight into checkboxes (the agents waiting
// and the done items stay as they are, dimmed), the bar under the list says how many are picked, "Select all" picks what the
// list shows, "Mark as done" files the picked ones in one bulk request and ends selecting; Done or Esc ends it too. Marking
// is Persona's only (the user's choice): no "Mark as read", nothing written back to Lark or mail.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const calls = vi.hoisted(() => ({ list: [] as { path: string; method: string; json?: unknown }[], items: [] as unknown[], cleanAll: undefined as (() => void) | undefined }));
vi.mock("../../ui/atoms", async (orig) => {
  const m = await orig<typeof import("../../ui/atoms")>();
  return {
    ...m,
    Menu: (props: React.ComponentProps<typeof m.Menu>) => {
      const entry = props.items.find((item) => item.key === "clean-all");
      if (entry) calls.cleanAll = entry.onSelect;
      return <m.Menu {...props} />;
    },
  };
});
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string, init?: { method?: string; json?: { items?: { id: string }[] } }) => {
    calls.list.push({ path, method: init?.method ?? "GET", json: init?.json });
    if (path.startsWith("/inbox?")) return Promise.resolve({ items: calls.items });
    if (path === "/mail/accounts") return Promise.resolve({ accounts: [] });
    if (path === "/inbox/bulk") {
      const ids = new Set((init?.json?.items ?? []).map((x) => x.id));
      const changed = (calls.items as { id: string }[]).filter((x) => ids.has(x.id)).map((x) => ({ ...x, done_at: "2026-11-09T05:00:00Z", done_by: "user" }));
      return Promise.resolve({ changed, unchanged: [], skipped: [] });
    }
    return Promise.resolve({});
  },
}));
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return { ...m, useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true })) };
});

import { t } from "../../i18n";
import { reloadInbox, resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { Inbox } from "./Inbox";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item = (id: string, patch: Partial<InboxItem> = {}): InboxItem => ({
  id, source: "lark", kind: "group", account: "feishu", account_name: "Lark", title: `chat ${id}`, preview: "text", count: 1,
  updated_at: "2026-11-09T04:00:00Z", tier: "action", version: `v-${id}`, lark: { feed_id: id, is_group: true }, ...patch,
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const button = (text: string) => [...host.querySelectorAll("button")].find((b) => b.textContent?.trim() === text);
// the rows in sight: a closed section keeps its rows, inert
const boxes = () => [...host.querySelectorAll<HTMLElement>('[role="checkbox"]')].filter((b) => !b.closest("[inert]"));
const bar = () => host.querySelector("[data-pick-bar]");
const click = async (el: Element | undefined) => {
  expect(el).toBeDefined();
  await act(async () => (el as HTMLElement).click());
  await flush();
};

beforeEach(async () => {
  calls.list = [];
  calls.cleanAll = undefined;
  // two in Needs you, one in FYI, one in Collapsed (closed at first), one done
  calls.items = [item("a1", { agent: { state: "drafted", draft: "好的，周五前给你。" } as InboxItem["agent"] }), item("a2"), item("f1", { tier: "fyi" }), item("n1", { tier: "noise" }), item("d1", { done_at: "2026-11-09T03:00:00Z", done_by: "user" })];
  resetInboxForTests();
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  Element.prototype.scrollIntoView = vi.fn();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<Inbox onToggleSidebar={() => {}} />));
  await flush();
  // the section bar opens on Needs you (#9053): these cases start on the stacked page, All
  await click(choice("all"));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

const choice = (id: string) => host.querySelector<HTMLButtonElement>(`[data-bar-choice="${id}"]`) ?? undefined;

describe("inbox selection (#2059)", () => {
  // a right click (the owner, 2026-12-03): "Select" in a row's menu starts selecting with the row picked; while selecting,
  // a right click on a row picks it and opens what the bar does, for all that is picked
  const rightClick = async (id: string) => {
    const row = host.querySelector(`[data-item="${id}"]`);
    expect(row).not.toBeNull();
    await act(async () => { row!.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 10, clientY: 10 })); });
    await flush();
  };
  const menuItem = (text: string) => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((el) => el.textContent?.includes(text));

  it("a right click's Select starts selecting with that row picked; a right click while selecting picks and acts on all", async () => {
    await rightClick("a2");
    await click(menuItem("选择"));
    expect(bar()).not.toBeNull();
    expect(host.querySelector('[data-item="a2"]')?.hasAttribute("data-picked")).toBe(true);
    expect(host.querySelectorAll("[data-picked]")).toHaveLength(1);
    await rightClick("a1");
    expect(host.querySelector('[data-item="a1"]')?.hasAttribute("data-picked")).toBe(true);
    await click(menuItem("标为已处理"));
    const bulk = calls.list.filter((c) => c.path === "/inbox/bulk");
    expect(bulk).toHaveLength(1);
    expect(bulk[0].json).toEqual({ action: "done", items: [{ id: "a1", version: "v-a1" }, { id: "a2", version: "v-a2" }] });
    expect(bar()).toBeNull();
  });

  it("disables Clean up all in the toolbar and overflow while only one item is selected", async () => {
    const toolbar = host.querySelector<HTMLButtonElement>("[data-clean-all]")!;
    const more = host.querySelector<HTMLButtonElement>(`[data-inbox-filters] button[aria-label="${t("inbox-inboxlist.more")}"]`)!;
    expect(toolbar.disabled).toBe(false);

    await click(button("选择"));
    await click(boxes()[1]);
    expect(host.querySelectorAll("[data-picked]")).toHaveLength(1);
    expect(toolbar.disabled).toBe(true);
    await click(more);
    const cleanAll = menuItem(t("inbox-inboxlist.clean_all")) as HTMLButtonElement;
    await click(cleanAll);
    expect(calls.list.filter((c) => c.path === "/inbox/bulk")).toHaveLength(0);
    expect(cleanAll.disabled).toBe(true);

    // Call the action without the widget's disabled check: the handler must enforce selection too.
    expect(calls.cleanAll).toBeDefined();
    await act(async () => calls.cleanAll!());
    expect(calls.list.filter((c) => c.path === "/inbox/bulk")).toHaveLength(0);
  });

  it("the selecting menu's Stop selecting ends it", async () => {
    await click(button("选择"));
    await rightClick("f1");
    await click(menuItem("退出选择"));
    expect(bar()).toBeNull();
    expect(calls.list.filter((c) => c.path === "/inbox/bulk")).toHaveLength(0);
  });

  it("Select turns the open items in sight into ticks; a click picks instead of opening", async () => {
    expect(boxes()).toHaveLength(0);
    expect(bar()).toBeNull();
    await click(button("选择"));
    // Needs you and FYI are open: a1, a2, f1; Collapsed (n1) and Done (d1) are closed
    expect(boxes().map((b) => b.closest("[data-item]")?.getAttribute("data-item"))).toEqual(["a1", "a2", "f1"]);
    expect(host.querySelector('[data-item="a1"] a')).toBeNull();
    expect(button("完成")).toBeDefined();
    expect(button("选择")).toBeUndefined();
    expect(bar()?.textContent).toContain("已选 0 项");
    expect(button("标为已处理")?.disabled).toBe(true);
    expect(button("标为已读")).toBeUndefined();

    await click(boxes()[1]);
    expect(boxes()[1].getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector('[data-item="a2"]')?.hasAttribute("data-picked")).toBe(true);
    expect(bar()?.textContent).toContain("已选 1 项");
    expect(button("标为已处理")?.disabled).toBe(false);
    await click(boxes()[1]);
    expect(bar()?.textContent).toContain("已选 0 项");
    // the draft under a row is inert while selecting: a click there picks the row, it sends nothing
    const draft = [...host.querySelectorAll<HTMLElement>('[data-item="a1"] [inert]')][0];
    expect(draft).toBeDefined();
    await click(draft);
    expect(boxes()[0].getAttribute("aria-checked")).toBe("true");
  });

  it("Select All picks only what the list shows; a second click deselects all", async () => {
    await click(button("选择"));
    await click(button("全选"));
    expect(boxes().every((b) => b.getAttribute("aria-checked") === "true")).toBe(true);
    expect(bar()?.textContent).toContain("已选 3 项");
    await click(button("取消全选"));
    expect(boxes().some((b) => b.getAttribute("aria-checked") === "true")).toBe(false);
  });

  it("picks and unpicks every matching item from one conversation checkbox", async () => {
    const chat = { feed_id: "demo-chat", is_group: true };
    calls.items = [
      item("a1", { lark: chat, title: "Choose a kite color" }),
      item("a2", { lark: chat, title: "Check the string length" }),
      item("f1", { lark: chat, tier: "fyi" }),
    ];
    await act(() => reloadInbox());
    await click(button("选择"));
    const search = host.querySelector<HTMLInputElement>(`input[aria-label="${t("inbox-inboxlist.search_label")}"]`)!;
    const query = async (value: string) => {
      await act(async () => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(search, value);
        search.dispatchEvent(new Event("input", { bubbles: true }));
      });
      await flush();
    };
    await query("string length");
    await click(boxes()[0]);
    await query("");
    const box = boxes()[0];
    expect(box.closest("[data-item]")?.getAttribute("data-item")).toBe("a1");
    expect(box.getAttribute("aria-checked")).toBe("mixed");
    await click(box);
    expect(box.getAttribute("aria-checked")).toBe("true");
    expect(bar()?.textContent).toContain("已选 2 项");
    expect(boxes()[1].getAttribute("aria-checked")).toBe("false");
    await click(box);
    expect(box.getAttribute("aria-checked")).toBe("false");
    expect(bar()?.textContent).toContain("已选 0 项");
    await click(box);
    await click(button("标为已处理"));
    expect(calls.list.find((c) => c.path === "/inbox/bulk")?.json).toEqual({
      action: "done", items: [{ id: "a1", version: "v-a1" }, { id: "a2", version: "v-a2" }],
    });
  });

  it("done items can't be picked and are dimmed", async () => {
    await click(button("选择"));
    await click([...host.querySelectorAll("[data-section=done] button")].find((b) => b.getAttribute("aria-expanded") !== null));
    const done = host.querySelector('[data-item="d1"]')!;
    expect(done.querySelector('[role="checkbox"]')).toBeNull();
    expect(done.querySelector("a")).toBeNull();
    expect(done.className).toContain("opacity-45");
  });

  it("Mark as Done is one bulk request with versions, then selection ends", async () => {
    await click(button("选择"));
    await click(boxes()[0]);
    await click(boxes()[2]);
    await click(button("标为已处理"));
    const bulk = calls.list.filter((c) => c.path === "/inbox/bulk");
    expect(bulk).toHaveLength(1);
    expect(bulk[0].json).toEqual({ action: "done", items: [{ id: "a1", version: "v-a1" }, { id: "f1", version: "v-f1" }] });
    expect(boxes()).toHaveLength(0);
    expect(bar()).toBeNull();
    expect(button("选择")).toBeDefined();
  });

  // the section bar (#9053): Select All picks the chosen section's rows; picks under another choice stay picked, and the
  // bar counts them as out of sight
  it("under a choice, Select All picks its rows; picks survive a switch and are counted out of sight", async () => {
    await click(button("选择"));
    await click(host.querySelector('[data-item="f1"] [role="checkbox"]') ?? undefined);
    await click(choice("action"));
    expect(boxes().map((b) => b.closest("[data-item]")?.getAttribute("data-item"))).toEqual(["a1", "a2"]);
    await click(button("全选"));
    expect(bar()?.textContent).toContain("已选 3 项（1 项未显示）");
    await click(choice("fyi"));
    expect(boxes().map((b) => [b.closest("[data-item]")?.getAttribute("data-item"), b.getAttribute("aria-checked")])).toEqual([["f1", "true"]]);
    expect(bar()?.textContent).toContain("已选 3 项（2 项未显示）");
    await click(button("标为已处理"));
    const bulk = calls.list.filter((c) => c.path === "/inbox/bulk");
    expect((bulk[0].json as { items: { id: string }[] }).items.map((x) => x.id).sort()).toEqual(["a1", "a2", "f1"]);
  });

  it("Done and Esc both end selection without sending anything", async () => {
    await click(button("选择"));
    await click(boxes()[0]);
    await click(button("完成"));
    expect(boxes()).toHaveLength(0);
    await click(button("选择"));
    expect(bar()?.textContent).toContain("已选 0 项"); // a new selection starts empty
    await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    await flush();
    expect(bar()).toBeNull();
    expect(calls.list.some((c) => c.path === "/inbox/bulk")).toBe(false);
  });

  it("keeps selection when Escape targets an open overlay, IME composition, or a text field", async () => {
    await click(button("选择"));
    await click(boxes()[1]);
    expect(bar()?.textContent).toContain("已选 1 项");

    // Open dialog above Inbox: Escape must not clear selection.
    const dialog = document.createElement("div");
    dialog.setAttribute("role", "dialog");
    document.body.append(dialog);
    try {
      await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", cancelable: true })));
      await flush();
      expect(bar()?.textContent).toContain("已选 1 项");
    } finally {
      dialog.remove();
    }

    // IME Escape (isComposing / Safari keyCode 229) must not clear selection.
    await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", isComposing: true, cancelable: true })));
    const safariEsc = new KeyboardEvent("keydown", { key: "Escape", cancelable: true });
    Object.defineProperty(safariEsc, "keyCode", { value: 229 });
    await act(async () => window.dispatchEvent(safariEsc));
    await flush();
    expect(bar()?.textContent).toContain("已选 1 项");

    // Escape inside a text field (e.g. detail reply textarea) must not clear selection.
    const area = document.createElement("textarea");
    host.append(area);
    try {
      area.focus();
      await act(async () => area.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
      await flush();
      expect(bar()?.textContent).toContain("已选 1 项");
    } finally {
      area.remove();
    }

    // Plain Escape outside overlays/text fields clears selection.
    await act(async () => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", cancelable: true })));
    await flush();
    expect(bar()).toBeNull();
  });
});
