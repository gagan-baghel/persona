// @vitest-environment jsdom
// "All chats" lists the background supervisor (#5082) with the scheduled tasks' chats, marked built in, and its menu only
// copies its id: it is not renamed, archived or made 常驻. And it opens on All, each chat the hub opened by itself with its
// origin's mark, decided as its filter is (#5195).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Session } from "../../lib/types";

const hub = vi.hoisted(() => ({
  fetched: [] as unknown[],
  tasks: [] as unknown[],
  runs: [] as unknown[],
  state: { assistant: null as unknown, sessions: {} as Record<string, unknown[]>, conn: "connecting" as "connecting" | "online" },
}));
vi.mock("../../lib/api", async (original) => {
  const real = await original<typeof import("../../lib/api")>();
  return {
    ...real,
    api: vi.fn(async (path: string) => {
      if (path === "/assistant?archived=1") return { conversations: hub.fetched };
      if (path === "/assistant/tasks") return { tasks: hub.tasks };
      if (path === "/assistant/runs") return { runs: hub.runs };
      throw new real.ApiError(404, "not found", {});
    }),
  };
});
vi.mock("../../lib/store", async (original) => {
  const real = await original<typeof import("../../lib/store")>();
  return {
    ...real,
    refreshAssistant: async () => {},
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T): T => select({ ...real.getState(), ...hub.state } as ReturnType<typeof real.getState>),
  };
});
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));
import { History } from "./History";
import { forgetTaskChatFallback } from "../../lib/task-chat-fallback";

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
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const mount = async (origin?: string) => {
  root = createRoot(host);
  act(() => root.render(<History origin={origin} onToggleSidebar={() => {}} />));
  await flush();
};
const titles = () => [...host.querySelectorAll("a")].map((a) => a.getAttribute("title")?.split("\n")[0]);
const menuOf = async (title: string) => {
  const row = [...host.querySelectorAll("a")].find((a) => a.getAttribute("title")?.startsWith(title))!.parentElement!;
  await act(async () => (row.querySelector('button[aria-label="更多"]') as HTMLButtonElement).click());
  return [...document.querySelectorAll('[role="menuitem"]')].map((b) => b.textContent?.trim());
};

beforeEach(() => {
  forgetTaskChatFallback();
  const list = [conv("main"), conv("bg", { title: "后台督办", origin: "task" }), conv("morning", { origin: "task" }), conv("mine", { origin: "user" })];
  hub.fetched = list;
  hub.tasks = [];
  hub.runs = [];
  hub.state = { assistant: { machine_id: "server", main: "main", background_supervisor: "bg", conversations: list }, sessions: { server: list }, conn: "connecting" };
  host = document.createElement("div");
  document.body.append(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  forgetTaskChatFallback();
});

describe("全部对话's background supervisor (#5082)", () => {
  it("is with the scheduled tasks' chats, under its plain name, marked built in", async () => {
    await mount("task");
    expect(titles()).toEqual(["后台督办", "对话 morning"]);
    const row = [...host.querySelectorAll("a")].find((a) => a.getAttribute("title")?.startsWith("后台督办"))!;
    expect(row.querySelector('[data-testid="built-in"]')?.textContent).toBe("内置");
    expect(host.querySelectorAll('[data-testid="built-in"]')).toHaveLength(1);
  });

  it("is not among the user's own", async () => {
    await mount("mine");
    expect(titles()).toEqual(["主对话", "对话 mine"]);
  });

  it("only copies its id, while a scheduled task's chat keeps its whole menu", async () => {
    await mount("task");
    expect(await menuOf("后台督办")).toEqual(["复制会话 ID"]);
    await act(async () => document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
    const full = await menuOf("对话 morning");
    // 设为常驻 (with its accelerator), 重命名…, 编辑标签…, 复制会话 ID, 归档, and its place: 上移, 下移 (2026-12-02)
    expect(full).toHaveLength(7);
    expect(full).toEqual(expect.arrayContaining(["重命名…", "编辑标签…", "复制会话 ID", "归档", "上移", "下移"]));
  });

  it("goes by its origin on a hub that does not name it", async () => {
    hub.state = { ...hub.state, assistant: { ...(hub.state.assistant as object), background_supervisor: undefined } };
    await mount("task");
    expect(titles()).toEqual(["后台督办", "对话 morning"]);
    expect(host.querySelector('[data-testid="built-in"]')).toBeNull();
  });
});

describe("全部对话's filters and marks (#5195)", () => {
  const mark = (title: string) => [...host.querySelectorAll("a")].find((a) => a.getAttribute("title")?.startsWith(title))!.querySelector("[data-origin-mark]");

  it("opens on 全部, every chat with the mark of the filter it is under", async () => {
    await mount();
    const pressed = [...host.querySelectorAll('[role="group"] button[aria-pressed="true"]')].map((b) => b.textContent?.trim());
    expect(pressed).toEqual(["全部"]);
    expect(mark("对话 morning")?.getAttribute("data-origin-mark")).toBe("task");
    expect(mark("对话 morning")?.getAttribute("aria-label")).toBe("定时任务");
    expect(mark("后台督办")?.getAttribute("data-origin-mark")).toBe("task");
    expect(mark("对话 mine")).toBeNull();
  });

  it("marks the background supervisor as the scheduled tasks' whatever its row says", async () => {
    const list = [conv("main"), conv("bg", { title: "后台督办" }), conv("mine", { origin: "user" })];
    hub.fetched = list;
    hub.state = { ...hub.state, assistant: { ...(hub.state.assistant as object), conversations: list }, sessions: { server: list } };
    await mount();
    expect(mark("后台督办")?.getAttribute("data-origin-mark")).toBe("task");
  });

  it("marks and filters scheduled task chats from /assistant/tasks and /assistant/runs when the hub omits origin (#25038)", async () => {
    const list = [
      conv("main"),
      conv("own-morning", { title: "晨间简报" }),
      conv("run-old", { title: "早报历史" }),
      conv("titled-old", { title: "1101 | 定时 | 每日巡检" }), // i18n-ignore
      conv("continued", { title: "我自己的续聊" }),
      conv("explicit-user", { title: "1102 | 定时 | 每日巡检", origin: "user" }), // i18n-ignore
    ];
    hub.fetched = list;
    hub.tasks = [
      { id: "t-morning", title: "每日巡检", run_session_id: "own-morning" },
      { id: "t-cont", title: "续聊提醒", session_id: "continued", last_session_id: "continued" },
    ];
    hub.runs = [
      { ref_id: "t-morning", session_id: "run-old" },
      { ref_id: "t-cont", session_id: "continued" },
    ];
    hub.state = {
      assistant: { machine_id: "server", main: "main", conversations: list },
      sessions: { server: list },
      conn: "online",
    };
    await mount();

    expect(mark("晨间简报")?.getAttribute("data-origin-mark")).toBe("task");
    expect(mark("早报历史")?.getAttribute("data-origin-mark")).toBe("task");
    expect(mark("1101 | 定时 | 每日巡检")?.getAttribute("data-origin-mark")).toBe("task"); // i18n-ignore
    expect(mark("我自己的续聊")).toBeNull();
    expect(mark("1102 | 定时 | 每日巡检")).toBeNull(); // i18n-ignore

    // Switching to the Scheduled filter lists only the fallback-recognized scheduled chats.
    act(() => root.unmount());
    await mount("task");
    expect(titles()).toEqual(["晨间简报", "早报历史", "1101 | 定时 | 每日巡检"]); // i18n-ignore
  });
});
