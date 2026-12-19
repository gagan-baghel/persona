// @vitest-environment jsdom
// Issue #21060: the Archived conversations get a top-level chip in the All chats filter bar with a live count and a
// dedicated /history/archived view that lists archived chats at the top (search/tag aware), instead of only the folded
// section at the bottom. The folded section stays for the default All view.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "../../lib/types";
import { parseOriginFilter } from "../../lib/conversation-origins";
import { href, parse } from "../../lib/router";

const hub = vi.hoisted(() => ({
  fetched: [] as { session_id: string; archived?: boolean }[],
  failRead: false,
  state: { assistant: null as unknown, sessions: {} as Record<string, unknown[]> },
  listeners: new Set<() => void>(),
  posted: [] as string[],
}));
vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string, init?: { method?: string }) => {
      if (init?.method === "POST") hub.posted.push(path);
      if (path === "/assistant?archived=1") {
        if (hub.failRead) throw new real.ApiError(0, "offline", {});
        return { conversations: hub.fetched };
      }
      if (init?.method === "POST") return { ok: true };
      throw new real.ApiError(404, "not found", {});
    }),
  };
});
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  const { useSyncExternalStore } = await import("react");
  return {
    ...real,
    refreshAssistant: async () => {},
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T =>
      useSyncExternalStore(
        (l) => (hub.listeners.add(l), () => void hub.listeners.delete(l)),
        () => select({ ...real.getState(), ...hub.state } as ReturnType<typeof real.getState>),
      ),
  };
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { History } from "./History";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.matchMedia = (q: string) => ({ matches: q.includes("min-width"), addEventListener() {}, removeEventListener() {} });
});

const conv = (sid: string, p: Partial<Session> = {}): Session => ({
  machine_id: "server", session_id: sid, title: `对话 ${sid}`, cwd: "/home/me/.persona/assistant", status: "idle", assistant: true,
  updated_at: "2026-11-01T09:00:00Z", ...p,
} as Session);

let host: HTMLDivElement;
let root: Root | undefined;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const settle = async () => {
  await act(async () => { await new Promise((ok) => setTimeout(ok, 260)); });
  await flush();
};
const mount = async (origin?: string) => {
  const r = createRoot(host);
  root = r;
  act(() => r.render(<History origin={origin} onToggleSidebar={() => {}} />));
  await flush();
};
const archivedChip = () =>
  [...host.querySelectorAll("button[aria-pressed]")].find((b) => b.textContent?.includes("已归档")) as HTMLButtonElement | undefined;
const rowLink = (sid: string) => [...host.querySelectorAll("a")].find((a) => a.textContent?.includes(`对话 ${sid}`));
const typeQuery = async (q: string) => {
  const input = host.querySelector("input") as HTMLInputElement;
  const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    set.call(input, q);
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await settle();
};
const chooseRowAction = async (sid: string, label: string) => {
  const row = rowLink(sid)!.parentElement!;
  await act(async () => (row.querySelector('button[aria-label="更多"]') as HTMLButtonElement).click());
  const item = [...document.querySelectorAll('[role="menuitem"], button')].find((b) => b.textContent?.trim() === label) as HTMLElement;
  await act(async () => item.click());
  await flush();
};

beforeEach(() => {
  hub.posted = [];
  hub.failRead = false;
  hub.fetched = [conv("main"), conv("back", { archived: true } as Partial<Session>), conv("keep")];
  hub.state = {
    assistant: { machine_id: "server", main: "main", conversations: [conv("main"), conv("keep")] },
    sessions: { server: [conv("main"), conv("back", { archived: true } as Partial<Session>), conv("keep")] },
  };
  host = document.createElement("div");
  document.body.append(host);
});
afterEach(() => {
  root?.unmount();
  root = undefined;
  host?.remove();
});

describe("router: /history/archived is the Archived view; unknown segments fall back to All", () => {
  it("parses and builds the archived address", () => {
    expect(parse("/history/archived")).toEqual({ name: "history", origin: "archived" });
    expect(href({ name: "history", origin: "archived" })).toBe("/history/archived");
  });

  it("treats an unknown history segment as the All origin filter at the page boundary", () => {
    expect(parse("/history/whatever")).toEqual({ name: "history", origin: "whatever" });
    expect(parseOriginFilter("whatever")).toBe("all");
    expect(parseOriginFilter("archived")).toBe("all");
  });
});

describe("All chats top Archived chip (#21060)", () => {
  it("shows the chip bar with the Archived count even when there are no automatic source chips", async () => {
    await mount();
    const group = host.querySelector('[role="group"][aria-label="筛选对话"]');
    expect(group).not.toBeNull();
    const chip = archivedChip();
    expect(chip).toBeTruthy();
    expect(chip?.getAttribute("aria-pressed")).toBe("false");
    // label plus the tabular count, same shape as the source chips
    expect(chip?.textContent?.replace(/\s+/g, "")).toContain("已归档1");
    // the old folded heading still exists on the default All view
    expect([...host.querySelectorAll("button[aria-expanded]")].some((b) => b.textContent?.includes("已归档（1）"))).toBe(true);
  });

  it("navigates to /history/archived when the chip is clicked", async () => {
    await mount();
    await act(async () => archivedChip()!.click());
    expect(window.location.pathname).toBe("/history/archived");
  });

  it("renders archived chats at the top in the dedicated view with the footer and the chip pressed", async () => {
    await mount("archived");
    const chip = archivedChip();
    expect(chip?.getAttribute("aria-pressed")).toBe("true");
    const allChip = [...host.querySelectorAll("button[aria-pressed]")].find((b) => b.textContent?.trim() === "全部");
    expect(allChip?.getAttribute("aria-pressed")).toBe("false");
    // archived row is listed; active chats are not
    expect(rowLink("back")).toBeTruthy();
    expect(rowLink("main")).toBeFalsy();
    expect(rowLink("keep")).toBeFalsy();
    // the folded bottom section is gone in the dedicated view
    expect([...host.querySelectorAll("button[aria-expanded]")].some((b) => b.textContent?.includes("已归档"))).toBe(false);
    // the explanation stays with the archived rows
    expect(host.textContent).toContain("归档仅会将对话从列表中隐藏");
  });

  it("filters the archived view by search and shows the no-results state", async () => {
    await mount("archived");
    expect(rowLink("back")).toBeTruthy();
    await typeQuery("back");
    expect(rowLink("back")).toBeTruthy();
    await typeQuery("keep");
    expect(rowLink("back")).toBeFalsy();
    expect(host.textContent).toContain("未找到与「keep」匹配的对话");
  });

  it("does not show the Archived empty state after a failed first read (#21124 ARK P3)", async () => {
    hub.failRead = true;
    hub.fetched = [];
    hub.state = { assistant: null, sessions: {} };
    await mount("archived");
    // The read failed before anything was loaded: the page must show the load-failure state, not the
    // "No archived chats" empty state (which would falsely tell the owner there is nothing archived).
    expect(host.textContent).toContain("无法加载对话列表");
    expect(host.textContent).not.toContain("暂无已归档对话");
  });

  it("shows only the Archived empty state on a hub with no conversations (#21124 ARK R5)", async () => {
    // A fresh/emptied hub opened directly at /history/archived must not stack the generic page empty
    // ("暂无对话" + the send-a-message body) with the Archived empty.
    hub.fetched = [];
    hub.state = { assistant: null, sessions: {} };
    await mount("archived");
    expect(host.textContent).toContain("暂无已归档对话");
    // The generic page empty (title 暂无对话 + the send-a-message body) must not stack with the Archived empty.
    expect(host.textContent).not.toContain("向 Persona 发送一条消息后");
  });

  it("does not stack the Archived empty state with the needs-action empty (#21124 ARK P3)", async () => {
    // A non-archived chat with a pending topic makes the Needs-action chip appear; the archived row has no pending
    // topics, so enabling that filter empties the archived bucket. The needs-action empty must own the message alone.
    hub.fetched = [
      conv("main"),
      conv("back", { archived: true } as Partial<Session>),
      conv("keep"),
      conv("topic", { topic_summary: { needs_action: 1, resolved: 0, total: 1, freshness: "fresh", version: 1 } } as Partial<Session>),
    ];
    hub.state = {
      assistant: { machine_id: "server", main: "main", conversations: hub.fetched },
      sessions: { server: hub.fetched },
    };
    await mount("archived");
    const needsChip = [...host.querySelectorAll("button[aria-pressed]")].find((b) => b.textContent?.includes("待处理议题")) as HTMLButtonElement;
    expect(needsChip).toBeTruthy();
    await act(async () => needsChip.click());
    await flush();
    expect(host.textContent).toContain("暂无含待处理议题的对话");
    expect(host.textContent).not.toContain("暂无已归档对话");
  });

  it("removes an unarchived row from the view and decrements the chip count optimistically", async () => {
    await mount("archived");
    expect(archivedChip()?.textContent?.replace(/\s+/g, "")).toContain("已归档1");
    await chooseRowAction("back", "取消归档");
    expect(hub.posted).toContain("/assistant/conversations/back/unarchive");
    expect(rowLink("back")).toBeFalsy();
    expect(archivedChip()?.textContent?.replace(/\s+/g, "")).toContain("已归档0");
    expect(host.textContent).toContain("暂无已归档对话");
  });
});
