// @vitest-environment jsdom
// Conversation Topics Phase 2 list discovery (#18847): optional "Needs action" filter chip and restrained row badge
// when topic_summary.needs_action > 0; zero extra UI for chats without a board or with 0 pending topics.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "../../lib/types";

const hub = vi.hoisted(() => ({
  fetched: [] as Session[],
  state: { assistant: null as unknown, sessions: {} as Record<string, unknown[]> },
  listeners: new Set<() => void>(),
  eventHandlers: new Map<string, Set<(msg: Record<string, unknown>) => void>>(),
  fetches: 0,
}));
vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string) => {
      if (path === "/assistant?archived=1") {
        hub.fetches++;
        return { conversations: hub.fetched };
      }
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
    onHubEvent: (type: string, fn: (msg: Record<string, unknown>) => void) => {
      let set = hub.eventHandlers.get(type);
      if (!set) {
        set = new Set();
        hub.eventHandlers.set(type, set);
      }
      set.add(fn);
      return () => { set?.delete(fn); };
    },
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
  machine_id: "server",
  session_id: sid,
  title: `对话 ${sid}`,
  cwd: "/home/me/.persona/assistant",
  status: "idle",
  assistant: true,
  updated_at: "2026-11-01T09:00:00Z",
  ...p,
} as Session);

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const mount = async () => {
  root = createRoot(host);
  act(() => root.render(<History onToggleSidebar={() => {}} />));
  await flush();
};
const rowAnchor = (sid: string) =>
  [...host.querySelectorAll("a")].find((a) => a.getAttribute("href")?.includes(`/persona/${sid}`));
const shownIds = () =>
  [...host.querySelectorAll("a[href*='/persona/']")]
    .map((a) => /\/persona\/([^?]+)/.exec(a.getAttribute("href") ?? "")?.[1])
    .filter((x): x is string => !!x)
    .map((x) => decodeURIComponent(x));
const rowTopicsBadge = (sid: string) =>
  rowAnchor(sid)?.querySelector("[data-testid='row-topics-needs-action']") as HTMLElement | null;
const topicsFilterChip = () =>
  host.querySelector('[aria-label="按议题筛选"] button[aria-pressed]') as HTMLButtonElement | null;
const emitHubEvent = async (type: string, msg: Record<string, unknown>) => {
  await act(async () => {
    for (const fn of hub.eventHandlers.get(type) ?? []) fn(msg);
  });
  await flush();
};

beforeEach(() => {
  hub.fetches = 0;
  hub.eventHandlers.clear();
  host = document.createElement("div");
  document.body.append(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("Conversation Topics list discovery and needs_action filter", () => {
  it("renders zero filter chrome and zero row badges when no chat has needs_action topics", async () => {
    hub.fetched = [
      conv("main"),
      conv("short-hi"),
      conv("all-resolved", { topic_summary: { needs_action: 0, resolved: 3, total: 3, freshness: "fresh", version: 2 } }),
    ];
    hub.state = {
      assistant: { machine_id: "server", main: "main", conversations: hub.fetched },
      sessions: { server: hub.fetched },
    };
    await mount();

    expect(topicsFilterChip()).toBeNull();
    expect(rowTopicsBadge("main")).toBeNull();
    expect(rowTopicsBadge("short-hi")).toBeNull();
    expect(rowTopicsBadge("all-resolved")).toBeNull();
  });

  it("shows restrained badges only for needs_action > 0 and toggles the Needs action filter chip", async () => {
    hub.fetched = [
      conv("main"),
      conv("release", {
        tags: ["ship"],
        topic_summary: { needs_action: 2, resolved: 1, total: 3, freshness: "stale", version: 4 },
      }),
      conv("planning", {
        tags: ["plan"],
        topic_summary: { needs_action: 1, total: 1, freshness: "fresh", version: 1 },
      }),
      conv("resolved", {
        tags: ["ship"],
        topic_summary: { needs_action: 0, resolved: 2, total: 2, freshness: "fresh", version: 2 },
      }),
      conv("quiet"),
    ];
    hub.state = {
      assistant: { machine_id: "server", main: "main", conversations: hub.fetched },
      sessions: { server: hub.fetched },
    };
    await mount();

    // Badge appears ONLY on rows with needs_action > 0, with stale freshness tooltip when applicable.
    expect(rowTopicsBadge("release")?.textContent).toBe("2 待处理");
    expect(rowTopicsBadge("release")?.getAttribute("title")).toContain("有新内容待整理");
    expect(rowTopicsBadge("planning")?.textContent).toBe("1 待处理");
    expect(rowTopicsBadge("main")).toBeNull();
    expect(rowTopicsBadge("resolved")).toBeNull();
    expect(rowTopicsBadge("quiet")).toBeNull();

    // Filter chip displays count of conversations with pending topics.
    const chip = topicsFilterChip()!;
    expect(chip).not.toBeNull();
    expect(chip.getAttribute("aria-pressed")).toBe("false");
    expect(chip.textContent).toContain("待处理议题");
    expect(chip.textContent).toContain("2");

    // Activating the filter shows only conversations with needs_action > 0 (equal updated_at sorts by session_id).
    await act(async () => chip.click());
    await flush();
    expect(topicsFilterChip()?.getAttribute("aria-pressed")).toBe("true");
    expect(shownIds()).toEqual(["planning", "release"]);

    // Composes with tag filter: "ship" + "Needs action" leaves only "release" (not "resolved").
    const shipTag = [...host.querySelectorAll<HTMLButtonElement>('[aria-label="按标签筛选"] button[aria-pressed]')].find(
      (b) => b.textContent?.includes("ship"),
    )!;
    await act(async () => shipTag.click());
    await flush();
    expect(shownIds()).toEqual(["release"]);

    // Toggling off the Needs action filter restores tag-filtered results ("release" and "resolved").
    await act(async () => topicsFilterChip()!.click());
    await flush();
    expect(shownIds()).toEqual(["release", "resolved"]);
  });

  it("reloads on conversation_topics WebSocket invalidation and offers Clear filter when active filter becomes empty", async () => {
    hub.fetched = [
      conv("main"),
      conv("release", {
        topic_summary: { needs_action: 1, total: 1, freshness: "fresh", version: 1 },
      }),
    ];
    hub.state = {
      assistant: { machine_id: "server", main: "main", conversations: hub.fetched },
      sessions: { server: hub.fetched },
    };
    await mount();
    expect(hub.fetches).toBe(1);

    await act(async () => topicsFilterChip()!.click());
    await flush();
    expect(shownIds()).toEqual(["release"]);

    // Simulate resolving the last topic elsewhere and receiving the coalesced invalidation event.
    hub.fetched = [
      conv("main"),
      conv("release", {
        topic_summary: { needs_action: 0, resolved: 1, total: 1, freshness: "fresh", version: 2 },
      }),
    ];
    await emitHubEvent("conversation_topics", { type: "conversation_topics", conversation: "release", version: 2 });
    expect(hub.fetches).toBe(2);

    // Filter stays visible so the user can turn it off, and empty state offers Clear filter.
    expect(shownIds()).toEqual([]);
    expect(topicsFilterChip()?.getAttribute("aria-pressed")).toBe("true");
    expect(host.textContent).toContain("暂无含待处理议题的对话");

    const clearBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === "清除筛选")!;
    await act(async () => clearBtn.click());
    await flush();
    expect(shownIds()).toEqual(["main", "release"]);
    expect(topicsFilterChip()).toBeNull();
  });
});
