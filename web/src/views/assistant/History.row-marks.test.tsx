// @vitest-environment jsdom
// The two marks the sidebar row carries and All Persona chats did not (#25035): Pinned (the sidebar says it by the group
// a chat sits in, which a flat page has no room for) and the to-do a chat works on.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { onDraftEvent } from "../../lib/drafts";
import type { Session } from "../../lib/types";

const hub = vi.hoisted(() => ({
  fetched: [] as Session[],
  state: { assistant: null as unknown, sessions: {} as Record<string, unknown[]> },
  listeners: new Set<() => void>(),
}));
vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string) => {
      if (path === "/assistant?archived=1") return { conversations: hub.fetched };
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
    onHubEvent: () => () => {},
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T =>
      useSyncExternalStore(
        (l) => (hub.listeners.add(l), () => void hub.listeners.delete(l)),
        () => select({ ...real.getState(), ...hub.state } as ReturnType<typeof real.getState>),
      ),
  };
});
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
  status: "idle",
  assistant: true,
  updated_at: "2026-11-01T09:00:00Z",
  ...p,
} as Session);

let host: HTMLDivElement;
let root: Root;
const mount = async () => {
  root = createRoot(host);
  act(() => root.render(<History onToggleSidebar={() => {}} />));
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const row = (sid: string) => [...host.querySelectorAll("a")].find((a) => a.getAttribute("href")?.includes(`/persona/${sid}`));
const mark = (sid: string, name: string) => row(sid)?.querySelector(`[data-testid='${name}']`) as HTMLElement | null;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("All Persona chats rows", () => {
  it("distinguishes direction badges from ordinary pinned badges and to-do marks", async () => {
    hub.fetched = [conv("main"), conv("lead"), conv("pinned"), conv("with-todo", { todo: { id: "t1", title: "给物业的报修邮件" } }), conv("plain")];
    hub.state = {
      assistant: {
        machine_id: "server",
        main: "main",
        conversations: hub.fetched,
        leaders: ["lead"],
        pinned_conversations: [{ conversation_id: "pinned", machine_id: "server" }],
      },
      sessions: { server: hub.fetched },
    };
    await mount();

    expect(mark("lead", "row-direction")).not.toBeNull();
    expect(mark("lead", "row-direction")?.getAttribute("title")).toBe(t("sidebar.direction_badge"));
    expect(mark("lead", "row-pinned")).toBeNull();
    expect(mark("pinned", "row-pinned")).not.toBeNull();
    expect(mark("pinned", "row-pinned")?.getAttribute("title")).toBe(t("sidebar.pinned"));
    expect(mark("pinned", "row-direction")).toBeNull();
    expect(mark("plain", "row-pinned")).toBeNull();
    expect(mark("plain", "row-direction")).toBeNull();
    expect(mark("with-todo", "row-pinned")).toBeNull();

    // the to-do's title is what the mark says, as the sidebar row says it
    expect(mark("with-todo", "row-todo")?.getAttribute("aria-label")).toBe(t("sidebar.todo_tag", { title: "给物业的报修邮件" }));
    expect(mark("plain", "row-todo")).toBeNull();
    expect(mark("lead", "row-todo")).toBeNull();
  });

  it("says a draft left in a chat's box in place of its last message, as its sidebar row does, not while that box is open (#38161)", async () => {
    hub.fetched = [
      conv("main"),
      conv("drafted", { last_text: "上次的回答" }),
      conv("open-box", { last_text: "正在写的那个" }),
      conv("plain", { last_text: "最近一条消息" }),
    ];
    hub.state = { assistant: { machine_id: "server", main: "main", conversations: hub.fetched }, sessions: { server: hub.fetched } };
    localStorage.setItem("draft:server/drafted", "先跑一遍测试\n\n再看  覆盖率");
    localStorage.setItem("draft:server/open-box", "写到一半");
    const stop = onDraftEvent("server/open-box", () => {});
    try {
      await mount();
      const draft = row("drafted")?.querySelector("[data-draft]");
      expect(draft?.textContent).toBe("草稿：先跑一遍测试 再看 覆盖率");
      expect(draft?.querySelector(".text-status-needs-ink")?.textContent).toBe("草稿：");
      expect(row("drafted")?.textContent).not.toContain("上次的回答");
      expect(row("open-box")?.querySelector("[data-draft]")).toBeNull();
      expect(row("open-box")?.textContent).toContain("正在写的那个");
      expect(row("plain")?.querySelector("[data-draft]")).toBeNull();
      expect(row("plain")?.textContent).toContain("最近一条消息");
    } finally {
      stop();
      localStorage.removeItem("draft:server/drafted");
      localStorage.removeItem("draft:server/open-box");
    }
  });

  it("shows both direction and pinned marks simultaneously on a pinned direction in orthogonal mode (#32533)", async () => {
    hub.fetched = [conv("main"), conv("dir-pinned"), conv("dir-unpinned"), conv("plain-pinned")];
    hub.state = {
      assistant: {
        machine_id: "server",
        main: "main",
        conversations: hub.fetched,
        leaders: ["dir-pinned", "dir-unpinned"],
        pinned_conversations: [
          { conversation_id: "dir-pinned", machine_id: "server" },
          { conversation_id: "plain-pinned", machine_id: "server" },
        ],
        conversation_pins_supported: true,
        conversation_pins_orthogonal: true,
      },
      sessions: { server: hub.fetched },
    };
    await mount();

    expect(mark("dir-pinned", "row-direction")).not.toBeNull();
    expect(mark("dir-pinned", "row-pinned")).not.toBeNull();
    expect(mark("dir-unpinned", "row-direction")).not.toBeNull();
    expect(mark("dir-unpinned", "row-pinned")).toBeNull();
    expect(mark("plain-pinned", "row-direction")).toBeNull();
    expect(mark("plain-pinned", "row-pinned")).not.toBeNull();
  });
});


describe("All Chats' authoritative total", () => {
  it.each([undefined, null, { unarchived_chat_count: 42 }, { unarchived_chat_count: 0 }])("renders the hub total or the older-hub fallback: %j", async (sidebar) => {
    hub.fetched = [conv("main"), conv("ordinary"), conv("archived", { archived: true })];
    hub.state = { assistant: { machine_id: "server", main: "main", conversations: hub.fetched, sidebar }, sessions: {} };
    await mount();
    const count = sidebar?.unarchived_chat_count ?? 2;
    expect(host.querySelector("h1")?.parentElement?.querySelector("[aria-hidden]")?.textContent).toBe(String(count));
  });
});
