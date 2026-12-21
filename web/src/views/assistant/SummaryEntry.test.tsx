// @vitest-environment jsdom
// The progress summary in the capsule row (#25535, replacing the card pinned to the top, #23000): the hub's pinned card
// is the row's last entry, Summary, with the hub's entry_count and a "new" mark while the hub says needs_look; it opens
// in a tray holding the card, and opening it tells the hub (`opened`, #24076). In the transcript it is one line that
// opens the same tray.
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { applySnapshot, resetCards } from "../../lib/assistant-views";
import type { AssistantView } from "../../lib/extension-wire";
import { loadFeed, type FeedItem } from "../../lib/feed";
import { loadPages } from "../../lib/lazy-page";
import { reset } from "../../lib/store";
import { openedSummary, requestSummaryTray, summaryCard, summaryCount, summaryIsNew, summaryStatus } from "../../lib/summary-card";
import { AssistantActionBar, FeedLineView } from "./Tasks";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
beforeAll(() => loadPages(), 60_000);

const conversation = "summary-demo";
const at = "2026-12-08T09:00:00Z";
const card = (over: Partial<AssistantView["view"]> = {}, id = "view_progress_run1", createdAt = at): AssistantView => ({
  id, conversation, version: 2, pin: "top", created_at: createdAt, updated_at: createdAt,
  view: {
    title: "你离开期间",
    sections: [
      { key: "status", items: [{ type: "text", text: "09:12 更新", style: "caption" }] },
      { key: "unanswered", title: "你的话还没人回", items: [{ type: "row", title: "“把首页的图换成新的”" }] },
      { key: "confirm", title: "新任务和不确定的归类", items: [{ type: "row", title: "给设计评审准备三张样稿" }] },
    ],
    counts: [{ label: "等你拍板", count: 2, color: "blue" }, { label: "没人回", count: 1, color: "orange" }, { label: "待归类", count: 7, color: "purple" }],
    entry_count: 8,
    ...over,
  } as AssistantView["view"],
});
const item = (c: AssistantView): FeedItem => ({ id: `feed_${c.id}`, conversation, at: c.created_at, kind: "view", ref: c.id, body: { view: c } });

let host: HTMLDivElement;
let root: Root;
let posts: { path: string; body: unknown }[];

function draw(c?: AssistantView) {
  if (c) act(() => applySnapshot(conversation, { views: { [c.id]: c } }));
  act(() => root.render(<StrictMode><AssistantActionBar conversation={conversation} />{c && <FeedLineView item={item(c)} simplified />}</StrictMode>));
}
const entry = () => host.querySelector<HTMLButtonElement>('[data-assistant-actionbar] [data-tray-entry="summary"]');
const keys = () => [...host.querySelectorAll<HTMLButtonElement>("[data-assistant-actionbar] [data-tray-entry]")].map((b) => b.dataset.trayEntry);
const tray = () => host.querySelector<HTMLElement>("[data-tray-summary]");

beforeEach(() => {
  posts = [];
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if (init?.method === "POST") posts.push({ path: String(url), body: JSON.parse(String(init.body ?? "{}")) });
    return new Response("{}", { headers: { "Content-Type": "application/json" } });
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  resetCards();
  reset();
  vi.unstubAllGlobals();
});

describe("the progress summary in the capsule row", () => {
  it("is not there without a summary", () => {
    draw();
    expect(entry()).toBeNull();
  });

  it("is the row's last entry, with the hub's entry_count", () => {
    draw(card({ needs_look: false }));
    expect(keys().at(-1)).toBe("summary");
    expect(entry()!.textContent).toContain(t("assistant-tasks.tray_summary"));
    expect(entry()!.querySelector("[data-tray-entry-count]")?.textContent).toBe("8");
    expect(entry()!.querySelector("[data-summary-new]")).toBeNull();
  });

  it("shows no number from a hub without entry_count, never one counted from the card", () => {
    draw(card({ entry_count: undefined, needs_look: false }));
    expect(entry()!.querySelector("[data-tray-entry-count]")).toBeNull();
  });

  it("is marked new while the hub says needs_look, and opening it says opened once", async () => {
    draw(card({ needs_look: true }));
    expect(entry()!.querySelector("[data-summary-new]")).not.toBeNull();
    await act(async () => entry()!.click());
    await vi.waitFor(() => expect(tray()).not.toBeNull());
    expect(posts).toEqual([{ path: expect.stringContaining(`/assistant/conversations/${conversation}/views/view_progress_run1/actions`), body: { action: "opened", client_msg_id: expect.any(String) } }]);
    // the tray: the card's title in the header, its status line, its sections
    expect(host.querySelector("[data-tray-header]")!.textContent).toContain("你离开期间");
    expect(tray()!.querySelector("[data-summary-status]")!.textContent).toBe("09:12 更新");
    expect(tray()!.textContent).toContain("给设计评审准备三张样稿");
  });

  it("sends nothing when the summary is not new", async () => {
    draw(card({ needs_look: false }));
    await act(async () => entry()!.click());
    await vi.waitFor(() => expect(tray()).not.toBeNull());
    expect(posts).toEqual([]);
  });

  it("is one line in the transcript that opens the same tray", async () => {
    draw(card({ needs_look: true }));
    const line = host.querySelector<HTMLButtonElement>("[data-summary-line]")!;
    expect(line.textContent).toContain("你离开期间");
    expect([...line.querySelectorAll("[data-summary-count]")].map((c) => c.textContent)).toEqual(["2等你拍板", "1没人回", "7待归类"]);
    expect(line.querySelector("[data-summary-new]")).not.toBeNull();
    // the full card is not drawn in the transcript: none of its rows is on the page until the tray opens
    expect(host.textContent).not.toContain("给设计评审准备三张样稿");
    await act(async () => line.click());
    await vi.waitFor(() => expect(tray()).not.toBeNull());
    expect(entry()!.getAttribute("aria-expanded")).toBe("true");
  });

  it("keeps In progress chip count and Summary progress card aligned on the hub tray (#23240)", async () => {
    const conv = "summary-aligned-23240";
    const hubTray = {
      epoch: "e1",
      rev: 1,
      as_of: 1,
      entries: {
        running: { n: 1, rows: [{ key: "task:t_active" }, { key: "task:t_child", root: "task:t_active" }] },
        parked: { n: 1, rows: [{ key: "task:t_parked" }] },
      },
    };
    vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method === "POST") posts.push({ path: String(url), body: JSON.parse(String(init.body ?? "{}")) });
      if (String(url).includes(`/assistant/conversations/${conv}/feed`)) {
        return new Response(JSON.stringify({ items: [], tray: hubTray }), { headers: { "Content-Type": "application/json" } });
      }
      return new Response("{}", { headers: { "Content-Type": "application/json" } });
    }));
    await act(async () => loadFeed(conv));
    const alignedCard: AssistantView = {
      ...card({
        sections: [
          { key: "status", items: [{ type: "text", text: "09:12 更新", style: "caption" }] },
          { key: "working", title: "In progress", icon: "clock", icon_color: "gray", items: [{ type: "row", title: "Ship checkout fix", subtitle: "Running tests" }] },
        ],
        counts: [],
        entry_count: 0,
        needs_look: false,
      }),
      conversation: conv,
    };
    act(() => applySnapshot(conv, { views: { [alignedCard.id]: alignedCard } }));
    act(() => root.render(<StrictMode><AssistantActionBar conversation={conv} /></StrictMode>));
    const runningBtn = host.querySelector<HTMLButtonElement>('[data-assistant-actionbar] [data-tray-entry="running"]')!;
    expect(runningBtn.querySelector("[data-tray-entry-count]")?.textContent).toBe("1");
    expect(entry()!.querySelector("[data-tray-entry-count]")).toBeNull();
    await act(async () => entry()!.click());
    await vi.waitFor(() => expect(tray()).not.toBeNull());
    expect(tray()!.textContent).toContain("In progress");
    expect(tray()!.textContent).toContain("Ship checkout fix");
  });
});

describe("summary-card", () => {
  it("picks the newest pinned card, and reads only the hub's fields", () => {
    const old = card({}, "view_progress_run0", "2026-12-08T08:00:00Z");
    const now = card({ entry_count: 3, needs_look: true });
    const loose = { ...card({}, "view_other"), pin: undefined };
    expect(summaryCard({ [old.id]: old, [now.id]: now, [loose.id]: loose })?.id).toBe(now.id);
    expect(summaryCount(now)).toBe(3);
    expect(summaryCount(card({ entry_count: undefined }))).toBe(0);
    expect(summaryIsNew(now)).toBe(true);
    expect(summaryIsNew(card({ needs_look: undefined }))).toBe(false);
    expect(summaryStatus(now)).toBe("09:12 更新");
  });

  it("asks only this conversation's row to open", () => {
    const seen: string[] = [];
    const listener = (e: Event) => seen.push((e as CustomEvent).detail);
    window.addEventListener("persona:summary-open", listener);
    requestSummaryTray(conversation);
    window.removeEventListener("persona:summary-open", listener);
    expect(seen).toEqual([conversation]);
  });

  it("ignores a refused opened", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ error: "view_changed" }), { status: 409 })));
    expect(() => openedSummary(conversation, card({ needs_look: true }))).not.toThrow();
    await new Promise((r) => setTimeout(r, 0));
  });
});
