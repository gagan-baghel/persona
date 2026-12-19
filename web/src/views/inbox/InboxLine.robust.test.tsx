// @vitest-environment jsdom
// The Trail must not depend on a tree answer that has both lists: a hub (or a page's fake) answering the tree route with
// `{}` leaves the section empty, as before, instead of throwing away the whole item page. And "Same matter as…" offers
// open items only, filtered as you type, and puts the choice on this item with the bare parent object.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { needInboxPage, resetInboxForTests, type InboxItem, type InboxTree } from "../../lib/inbox";
import { t } from "../../i18n";
import type { Todo } from "../../lib/todos";

const holder = vi.hoisted(() => ({
  items: [] as unknown[],
  fill: null as Promise<unknown> | null,
  requests: [] as { path: string; init?: { method?: string; json?: unknown; headers?: Record<string, string> } }[],
  tree: undefined as InboxTree | undefined,
  todo: undefined as Todo | undefined,
}));

vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string, init?: { method?: string; json?: unknown; headers?: Record<string, string> }) => {
    holder.requests.push({ path, init });
    if (path.startsWith("/inbox?")) {
      if (path.includes("first=50")) return Promise.resolve({ partial: true, items: holder.items, cursor: "preview" });
      return holder.fill ?? Promise.resolve({ items: holder.items });
    }
    if (path === "/todos/closed-21") return Promise.resolve({ todo: holder.todo });
    // a tree answer without `ancestors` / `children`: what a page's fake hub gives
    return Promise.resolve(path === "/inbox/tree/inbox/self" ? holder.tree ?? {} : {});
  },
}));
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { InboxLine } from "./InboxLine";
import { InboxSameMatter } from "./InboxSameMatter";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item = (id: string, title: string, over: Partial<InboxItem> = {}): InboxItem => ({
  id, source: "examplechat", kind: "group", account: "examplechat", account_name: "Example Chat", title, preview: "", count: 1, ...over,
});
const self = item("self", "本件", { manager: "m-1", updated_at: "2026-01-01T00:00:00Z" });

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  resetInboxForTests();
  holder.fill = null;
  holder.items = [];
  holder.requests = [];
  holder.tree = undefined;
  holder.todo = undefined;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("收件箱：线索对树的形状", () => {
  it("draws nothing, and keeps the page, when the tree answer has no ancestors or children", async () => {
    act(() => root.render(<InboxLine item={self} />));
    await flush();
    expect(holder.requests.some((r) => r.path === "/inbox/tree/inbox/self")).toBe(true);
    expect(host.querySelector("[data-inbox-line]")).toBeNull();
  });

  it("names an older closed to-do in the trail using its detail", async () => {
    holder.tree = { node: { kind: "inbox", id: self.id }, item: self, ancestors: [{ kind: "todo", id: "closed-21" }], children: [] };
    holder.todo = { id: "closed-21", title: "Older completed task", created_at: "", updated_at: "", done_at: "2026-01-01T00:00:00Z" };
    await act(async () => root.render(<InboxLine item={self} />));
    await flush();

    expect(holder.requests.filter((r) => r.path.startsWith("/todos")).map(({ path, init }) => [path, init?.headers]))
      .toEqual([["/todos/closed-21", { "X-Persona-Manager": "m-1" }]]);
    expect(host.querySelector("[data-inbox-line]")?.textContent).toContain(holder.todo.title);
  });
});

describe("收件箱：是同一件事…", () => {
  const tree: InboxTree = {
    node: { kind: "inbox", id: "self" },
    item: self,
    ancestors: [],
    children: [item("child", "自己的下级", { manager: "m-1" })],
  };
  const show = async () => {
    holder.items = [
      self,
      item("child", "自己的下级", { manager: "m-1" }),
      item("done", "已处理", { manager: "m-1", done_at: "2026-01-01T00:00:00Z" }),
      item("other", "别的管理者", { manager: "m-2" }),
    ];
    act(() => root.render(<InboxSameMatter open item={self} tree={tree} onClose={() => {}} />));
    await flush();
  };
  const rows = () => [...document.body.querySelectorAll<HTMLButtonElement>("[data-same-matter]")];
  const search = () => document.body.querySelector<HTMLInputElement>("input")!;

  it("offers this manager's open items but not itself or its children", async () => {
    await show();
    expect(rows()).toHaveLength(0);
  });

  it("does not claim an empty result while filling the preview and offers Retry if it fails", async () => {
    let fail!: () => void;
    holder.fill = new Promise((_, reject) => { fail = () => reject(new TypeError("Failed to fetch")); });
    holder.items = [self];
    needInboxPage();
    act(() => root.render(<InboxSameMatter open item={self} tree={tree} onClose={() => {}} />));
    await flush();
    expect(document.body.textContent).not.toContain(t("inbox-inboxline.empty"));
    await act(async () => fail());
    await flush();
    expect(document.body.textContent).not.toContain(t("inbox-inboxline.empty"));
    const retry = [...document.body.querySelectorAll("button")].find((button) => button.textContent?.trim() === t("inbox-inboxlist.retry"));
    expect(retry).toBeDefined();
    holder.fill = Promise.resolve({ delta: true, items: [item("a", "发布准备", { manager: "m-1" })] });
    await act(async () => retry!.click());
    await flush();
    expect(rows().map((r) => r.dataset.sameMatter)).toEqual(["a"]);
    expect(holder.requests.filter((r) => r.path.includes("since=preview"))).toHaveLength(2);
  });

  it("does not offer a possible descendant until the full list resolves its parent chain", async () => {
    let fill!: () => void;
    const child = item("mid", "下级", { manager: "m-1", parent: { kind: "inbox", id: "self" } });
    holder.fill = new Promise((resolve) => { fill = () => resolve({ delta: true, items: [child] }); });
    holder.items = [self, item("nested", "下级的下级", { manager: "m-1", parent: { kind: "inbox", id: "mid" } })];
    needInboxPage();
    act(() => root.render(<InboxSameMatter open item={self} tree={tree} onClose={() => {}} />));
    await flush();
    expect(rows()).toHaveLength(0);
    await act(async () => fill());
    await flush();
    expect(rows()).toHaveLength(0);
    expect(document.body.textContent).toContain(t("inbox-inboxline.empty"));
  });

  it("filters as the user types, by title", async () => {
    holder.items = [self, item("a", "发布准备", { manager: "m-1" }), item("b", "设计评审", { manager: "m-1" })];
    act(() => root.render(<InboxSameMatter open item={self} tree={tree} onClose={() => {}} />));
    await flush();
    expect(rows().map((r) => r.dataset.sameMatter)).toEqual(["a", "b"]);
    act(() => {
      const field = search();
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
      setter.call(field, "评审");
      field.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await flush();
    expect(rows().map((r) => r.dataset.sameMatter)).toEqual(["b"]);
  });

  it("puts the pick on this item with the bare parent object, then closes", async () => {
    const onClose = vi.fn();
    holder.items = [self, item("a", "发布准备", { manager: "m-1" })];
    act(() => root.render(<InboxSameMatter open item={self} tree={tree} onClose={onClose} />));
    await flush();
    await act(async () => { rows()[0].click(); });
    await flush();
    const put = holder.requests.find((r) => r.init?.method === "PUT")!;
    expect(put.path).toBe("/inbox/self/parent");
    expect(JSON.stringify(put.init?.json)).toBe('{"kind":"inbox","id":"a"}');
    expect(put.init?.headers).toEqual({ "X-Persona-Manager": "m-1" });
    expect(onClose).toHaveBeenCalled();
  });
});
