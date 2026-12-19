// @vitest-environment jsdom
// The list's rows as approved on 2026-12-01 (R1): no card per item but rows on the list with a hairline between them from
// the text column, none after a run's last row; the title and time; the AI's one line marked ✦ in the AI's color, with
// the count; the kind's mark (its word kept for screen readers), where, who and what was said last; no "Needs you" line on
// an item that is simply in Needs you, while a state of its own is still drawn.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const hub = vi.hoisted(() => ({ items: [] as unknown[] }));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string) => {
    if (path === "/mail/accounts") return Promise.resolve({ accounts: [] });
    if (path.startsWith("/inbox")) return Promise.resolve({ items: structuredClone(hub.items) });
    if (path === "/sessions") return Promise.resolve({ sessions: [] });
    if (path === "/interactions") return Promise.resolve({ interactions: [] });
    if (path === "/machines") return Promise.resolve({ machines: [] });
    return Promise.resolve({});
  },
}));

import { reloadInbox, resetInboxForTests } from "../../lib/inbox";
import { resetMailForTests } from "../../lib/mail";
import { refresh, reset } from "../../lib/store";
import { InboxList } from "./InboxList";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const lark = (id: string, patch: Record<string, unknown> = {}) => ({
  id, source: "lark", kind: "group", account: "feishu", account_name: "Lark", title: `标题 ${id}`, preview: `${id} 的最新一句`,
  count: 1, tier: "action", read: true, updated_at: "2026-05-01T10:00:00Z", lark: { feed_id: id, is_group: true }, ...patch,
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const rowOf = (id: string) => host.querySelector<HTMLElement>(`[data-item="${id}"]`)!;
const show = async (selected?: string) => {
  act(() => root.render(<InboxList selected={selected ? { id: selected } : undefined} />));
  await flush();
  // the section bar opens on 需要你 (#9053): every section, 全部
  act(() => host.querySelector<HTMLButtonElement>('[data-bar-choice="all"]')!.click());
  await flush();
};

beforeEach(async () => {
  localStorage.clear();
  resetInboxForTests();
  resetMailForTests();
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  Element.prototype.scrollIntoView = vi.fn();
  hub.items = [
    // an @me in a group, unread, six new messages, with the AI's summary
    lark("at", { kind: "mention", title: "新增分数表在两个环境里看不到", where: "评测平台开发群", sender: "林一", preview: "确实有点隐蔽", summary: "补充说明了问题比较隐蔽，仍请你查看原因", count: 6, read: false, updated_at: "2026-05-01T10:05:00Z" }),
    // a direct chat with no summary, already read, in FYI
    lark("dm", { kind: "dm", title: "陈晨", where: "陈晨", sender: "陈晨", preview: "我这边没权限", tier: "fyi", lark: { feed_id: "dm", is_group: false } }),
    // simply in Needs you: nothing prepared
    lark("plain", { now: "needs_you", summary: "例会改到周四", updated_at: "2026-05-01T10:04:00Z" }),
    // states of their own
    lark("confirm", { now: "confirm_reply", status: "action", suggestion: { version: 1, kind: "reply", text: "好的，我来看" }, updated_at: "2026-05-01T10:03:00Z" }),
    lark("failed", { now: "failed", status: "action", handling: { owner: "manager", state: "failed", error: "超时" }, updated_at: "2026-05-01T10:02:00Z" }),
  ];
  await act(() => refresh());
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  reset();
});

describe("收件箱列表行（R1）", () => {
  it("line 2 is the AI's summary marked ✦ in the AI's color with the count; line 3 the kind's mark and where · who：what was said", async () => {
    await show();
    const row = rowOf("at");
    const summary = row.querySelector<HTMLElement>("[data-row-summary]")!;
    const said = row.querySelector<HTMLElement>("[data-row-said]")!;
    expect(summary.firstElementChild?.textContent).toBe("补充说明了问题比较隐蔽，仍请你查看原因");
    expect(summary.firstElementChild?.querySelector("svg")?.getAttribute("class")).toContain("text-ai");
    expect(summary.compareDocumentPosition(said) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // the count, a plain number at the summary's end, in the attention color for an @me, said with its unit
    const count = summary.querySelector<HTMLElement>("[data-row-count]")!;
    expect(count.querySelector("[aria-hidden]")?.textContent).toBe("6");
    expect(count.querySelector(".sr-only")?.textContent).toBe("6 条消息");
    expect(count.className).toContain("text-attention");
    expect(said.textContent).toBe("评测平台开发群 · 林一：确实有点隐蔽");
    const mark = said.querySelector<HTMLElement>('[role="img"]')!;
    expect(mark.getAttribute("aria-label")).toBe("@我");
    expect(mark.className).toContain("text-attention");
    // the kind is a mark now, not a pill on the title's line
    expect(row.textContent).not.toContain("@我");
    // a 28px avatar, the unread dot beside it (and said), the title in semibold
    expect(row.querySelector('a span[style*="width: 28px"]')).not.toBeNull();
    expect(row.querySelector("[data-unread-dot]")).not.toBeNull();
    expect(row.querySelector(".sr-only")?.textContent).toBe("未读");
    expect(row.querySelector("a .text-meta")?.className).toContain("font-semibold");
  });

  it("without a summary the said line is the second line and there is no third; a read row has no dot", async () => {
    await show();
    const row = rowOf("dm");
    expect(row.querySelector("[data-row-summary]")).toBeNull();
    const said = row.querySelectorAll<HTMLElement>("[data-row-said]");
    expect(said).toHaveLength(1);
    expect(said[0]!.textContent).toBe("陈晨：我这边没权限");
    expect(said[0]!.className).toContain("text-tree-row");
    expect(said[0]!.querySelector('[role="img"]')?.getAttribute("aria-label")).toBe("私聊");
    expect(row.querySelector("[data-row-count]")).toBeNull();
    expect(row.querySelector("[data-unread-dot]")).toBeNull();
    // read and not in Needs you: medium, not semibold
    expect(row.querySelector("a .text-meta")?.className).toContain("font-medium");
  });

  it("draws no state line on an item simply in Needs you, and still draws a state of its own", async () => {
    await show();
    expect(rowOf("plain").querySelector("[data-event-mark]")).toBeNull();
    expect(rowOf("plain").textContent).not.toContain("需要你");
    expect(rowOf("confirm").querySelector('[data-event-mark="now"]')?.textContent).toBe("等你确认回复");
    expect(rowOf("failed").querySelector('[data-event-mark="now"]')?.textContent).toBe("AI 没处理完：超时");
  });

  it("sits on the list: a hairline from the text column between rows, none after the last, no card", async () => {
    await show();
    const rows = [...host.querySelectorAll<HTMLElement>('[data-section="action"] [data-item]')];
    expect(rows.map((r) => r.dataset.item)).toEqual(["at", "plain", "confirm", "failed"]);
    // one run of rows, one under the other with no gap; the last of it is the last child, whose hairline is hidden
    const run = rows[0]!.parentElement!;
    expect(rows.every((r) => r.parentElement === run)).toBe(true);
    expect(run.className).not.toMatch(/\bgap-/);
    expect(rows.map((r) => r.matches(":last-child"))).toEqual([false, false, false, true]);
    for (const r of rows) {
      expect(r.className).toContain("after:h-px");
      expect(r.className).toContain("after:bg-line");
      expect(r.className).toContain("after:left-12");
      expect(r.className).toContain("last:after:hidden");
      expect(r.className).toContain("rounded-[8px]");
      expect(r.className).toContain("hover:bg-hover");
      expect(r.className).not.toContain("shadow-card");
      expect(r.className).not.toContain("bg-surface");
    }
    // the row's buttons: borderless, 24px, in the time's place at the first line's end
    const buttons = [...rows[0]!.querySelectorAll<HTMLElement>("[data-row-actions] button")];
    expect(buttons.map((b) => b.dataset.rowAction)).toEqual(["background", "todo", "done"]);
    for (const b of buttons) {
      expect(b.className).toContain("size-6");
      expect(b.className).not.toContain("shadow-btn");
      expect(b.className).not.toContain("bg-surface");
    }
  });

  it("the opened row takes the accent tint and drops the hairlines at its edges", async () => {
    await show("plain");
    const row = rowOf("plain");
    expect(row.dataset.filled).toBe("true");
    expect(row.className).toContain("bg-accent/10");
    expect(row.className).toContain("after:hidden");
    expect(row.className).not.toContain("hover:bg-hover");
    // the row over it hides its own hairline beside a filled row
    expect(rowOf("at").className).toContain("[&:has(+[data-filled])]:after:hidden");
    expect(rowOf("at").hasAttribute("data-filled")).toBe(false);
  });

  it("draws matching open items as one standard row with a separate item count", async () => {
    localStorage.setItem("inbox.grouping", "time");
    await show();
    const single = rowOf("plain");
    const singleMarkup = single.outerHTML;
    const group = { feed_id: "demo-chat", is_group: true };
    hub.items.push(
      lark("chat-newest", { lark: group, title: "Choose a kite color", count: 4 }),
      lark("chat-earlier", { lark: group, updated_at: "2026-04-28T23:59:00Z" }),
      lark("chat-fyi", { lark: group, tier: "fyi" }),
      lark("chat-noise", { lark: group, tier: "noise" }),
    );
    await act(() => reloadInbox());
    const flat = rowOf("chat-newest");
    const link = flat.querySelector(":scope > a")!;
    expect(flat.closest("section")?.dataset.section).toBe("action");
    expect(flat.className).toBe(single.className);
    expect(link.getAttribute("href")).toBe("/inbox/chat-newest");
    expect(link.textContent?.match(/Choose a kite color/g)).toHaveLength(1);
    expect(link.querySelector("[data-chat-open-count]")?.getAttribute("aria-label")).toBe("2 条未处理事项");
    expect(link.querySelector("[data-row-count]")?.getAttribute("title")).toBe("4 条消息");
    expect(flat.querySelector("[data-item]")).toBeNull();
    expect(rowOf("chat-earlier")).toBeNull();
    expect(rowOf("chat-fyi").querySelector("[data-chat-open-count]")).toBeNull();
    expect(rowOf("plain")).toBe(single);
    expect(single.outerHTML).toBe(singleMarkup);
  });
});
