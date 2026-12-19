// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Task } from "../../lib/routines";
import { runtimeAgents } from "../../lib/runtime-list";
import type { State } from "../../lib/store";
import type { Session } from "../../lib/types";
import { Profile } from "./Profile";

const mocks = vi.hoisted(() => ({
  api: vi.fn(),
  mail: vi.fn(),
  store: {} as Pick<State, "assistant" | "conn" | "features" | "interactions" | "loaded" | "machines" | "mesh" | "readOnlySession">,
  agents: [] as Session[],
  complete: { loaded: true, error: "" },
}));

vi.mock("../../lib/api", async (load) => ({ ...(await load<typeof import("../../lib/api")>()), api: mocks.api }));
vi.mock("../../lib/store", async (load) => ({
  ...(await load<typeof import("../../lib/store")>()),
  useStore: (select: (state: typeof mocks.store) => unknown) => select(mocks.store),
}));
vi.mock("../../lib/current-assistant", async (load) => ({
  ...(await load<typeof import("../../lib/current-assistant")>()),
  useScope: () => ({ several: false }),
  useScopedMachines: () => mocks.store.machines,
}));
vi.mock("../../lib/sessions", async (load) => ({
  ...(await load<typeof import("../../lib/sessions")>()),
  useFullAgentSessions: () => ({ ...mocks.complete, sessions: mocks.agents }),
}));
vi.mock("../../lib/mail", () => ({ useMailboxEnabled: () => true, loadMailAccounts: mocks.mail }));
vi.mock("../../sharing/review-unread", () => ({ useReviewsUnread: () => 0 }));
vi.mock("./Persona", () => ({ PersonaAvatar: () => null, usePersona: () => ({ name: "Persona" }) }));
vi.mock("./PersonaPicker", () => ({ PersonaPicker: () => <button type="button">Choose an appearance</button> }));
vi.mock("../settings/AssistantSettings", () => ({
  AssistantSettings: ({ bare }: { bare: boolean }) => (
    <label>
      {bare ? "Assistant setting" : "Settings with a page header"}
      <input defaultValue="Saved setting" />
    </label>
  ),
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const futureTask = (id: number, minutes = id): Task => ({
  id: String(id), title: `Routine ${id}`, repeat: "once", enabled: true,
  at: new Date(Date.now() + minutes * 60_000).toISOString(), prompt: "",
});

let host: HTMLDivElement;
let root: Root;
let replies: Record<string, unknown>;

beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  history.replaceState(null, "", "/assistant");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  Object.assign(mocks.store, {
    conn: "online", loaded: true, readOnlySession: false, features: ["channels"], mesh: [],
    interactions: [],
    assistant: { main: "main-chat", machine_id: "box", conversations: [{ state: "working" }] },
    machines: [
      { id: "box", name: "Studio", online: true },
      { id: "spare", name: "Laptop", online: false },
      { id: "pending", name: "Unconfirmed", online: true, trust: "pending" },
    ],
  });
  mocks.agents = ["one", "two"].map((session_id) => ({ session_id, machine_id: "box", state: "working" }) as Session);
  mocks.complete = { loaded: true, error: "" };
  mocks.mail.mockResolvedValue([{ status: "ok" }, { status: "error" }]);
  replies = {
    "/assistant/tasks": { tasks: [futureTask(4), futureTask(2), futureTask(1), futureTask(3), futureTask(0, -2)] },
    "/channels": { channels: [{ id: "feishu", source: "builtin", installed: true, enabled: true, state: "connected" }] },
    "/auth/tokens": {
      tokens: [
        { id: "phone", kind: "phone" },
        { id: "tablet", kind: "phone" },
        { id: "removed", kind: "phone", revoked_at: "2020-01-01" },
        { id: "expired", kind: "phone", expires_at: "2020-01-01" },
        { id: "web", kind: "web" },
      ],
      online: ["phone", "removed", "expired", "web"],
    },
    "/assistant/urgent-call": { settings: { enabled: true } },
  };
  mocks.api.mockImplementation(async (path: string) => {
    if (!(path in replies)) throw new Error(`Read failed: ${path}`);
    return replies[path];
  });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
  vi.resetAllMocks();
  vi.restoreAllMocks();
});

const render = async () => {
  await import("./ProfilePanels");
  await act(async () => root.render(<Profile onToggleSidebar={() => {}} />));
};
const tabs = () => [...host.querySelectorAll<HTMLButtonElement>('[role="tab"]')];
const panel = () => host.querySelector<HTMLElement>('[role="tabpanel"]:not([hidden])')!;
const key = (el: HTMLElement, name: string) => act(async () => {
  el.dispatchEvent(new KeyboardEvent("keydown", { key: name, bubbles: true, cancelable: true }));
});
const link = (scope: ParentNode, text: string) => [...scope.querySelectorAll<HTMLAnchorElement>("a")].find((a) => a.textContent?.includes(text))!;
const group = (text: string) => [...panel().querySelectorAll("section")].find((s) => s.querySelector("h2")?.textContent === text)!;

describe("assistant profile", () => {
  it("opens on overview, follows the tab keyboard pattern, and keeps bare settings with their local edits", async () => {
    await render();
    expect(tabs().map((tab) => tab.textContent)).toEqual(["概览与日程", "形象", "助手设置"]);
    expect(tabs().map((tab) => tab.tabIndex)).toEqual([0, -1, -1]);
    expect(tabs()[0]!.getAttribute("aria-controls")).toBe(panel().id);
    expect(panel().getAttribute("aria-labelledby")).toBe(tabs()[0]!.id);
    expect(panel().textContent).toContain("接下来");
    expect(host.querySelector("input")).toBeNull();

    tabs()[0]!.focus();
    await key(tabs()[0]!, "ArrowRight");
    expect(document.activeElement).toBe(tabs()[1]);
    expect(tabs()[1]!.getAttribute("aria-selected")).toBe("true");
    expect(panel().textContent).toContain("Choose an appearance");

    await key(tabs()[1]!, "End");
    expect(document.activeElement).toBe(tabs()[2]);
    expect(panel().textContent).toContain("Assistant setting");
    expect(link(panel(), "全局设置中心").getAttribute("href")).toBe("/settings");
    const input = panel().querySelector("input")!;
    input.value = "Unsaved setting";
    await key(tabs()[2]!, "ArrowRight");
    expect(document.activeElement).toBe(tabs()[0]);
    expect(panel().contains(input)).toBe(false);
    await key(tabs()[0]!, "ArrowLeft");
    expect(document.activeElement).toBe(tabs()[2]);
    expect(panel().querySelector("input")?.value).toBe("Unsaved setting");
    await key(tabs()[2]!, "Home");
    await act(async () => tabs()[2]!.click());
    expect(panel().querySelector("input")?.value).toBe("Unsaved setting");
    expect(location.pathname).toBe("/assistant");
    act(() => link(panel(), "全局设置中心").click());
    expect(location.pathname).toBe("/settings");
  });

  it("shows the three soonest future routines and routes the card, capsules, and header button", async () => {
    await render();
    const upcoming = group("接下来");
    expect([...upcoming.querySelectorAll("a")].map((a) => a.textContent?.match(/Routine \d/)?.[0]).filter(Boolean))
      .toEqual(["Routine 1", "Routine 2", "Routine 3"]);
    const shortcuts: [HTMLElement, string][] = [
      [link(upcoming, "查看全部"), "/routines"],
      [link(upcoming, "Routine 2"), "/routines"],
      [link(host, "Studio"), "/machines"],
      [link(host, "进行中"), "/tasks"],
      [link(host, "下一项"), "/routines"],
      [host.querySelector<HTMLButtonElement>('button[aria-label="打开设置"]')!, "/settings"],
    ];
    for (const [el, path] of shortcuts) {
      act(() => el.click());
      expect(location.pathname).toBe(path);
    }
  });

  it("uses live data for the Access rows and opens each matching destination", async () => {
    await render();
    const access = group("访问范围");
    const rows = [
      ["电脑", "1 / 2 台在线", "/machines"],
      ["Agents", "2 个进行中", "/agents"],
      ["飞书", "已连接", "/settings?tab=integrations&integration=builtin%3Afeishu-bot"],
      ["手机与平板", "1 / 2 台在线", "/settings?tab=devices"],
      ["邮件", "1 / 2 个账号正常", "/settings?tab=integrations&integration=builtin%3Amail"],
      ["紧急来电", "已开启", "/settings?tab=notifications"],
    ];
    for (const [label, status, path] of rows) {
      const destination = link(access, label!);
      expect(destination.textContent).toContain(status);
      expect(destination.getAttribute("href")).toBe(path);
      act(() => destination.click());
      expect(location.pathname + location.search).toBe(path);
    }
  });

  it("does not report failed reads or a partial Agent list as disconnected or empty", async () => {
    delete replies["/assistant/tasks"];
    delete replies["/channels"];
    delete replies["/assistant/urgent-call"];
    replies["/auth/tokens"] = { tokens: [{ id: "phone", kind: "phone" }] };
    mocks.complete = { loaded: false, error: "Complete Agent list unavailable" };
    mocks.store.machines = [];
    mocks.mail.mockRejectedValue(new Error("Mail status unavailable"));
    await render();
    const access = group("访问范围");
    for (const label of ["电脑", "Agents", "飞书", "邮件", "紧急来电"]) {
      expect(link(access, label).textContent).toContain("状态暂不可查");
    }
    expect(link(access, "手机与平板").textContent).toContain("1 台已配对");
    expect(group("接下来").textContent).toContain("暂时无法读取日程");
    expect(link(group("接下来"), "查看全部").getAttribute("href")).toBe("/routines");
  });

  it("uses the hub's Agent total when the visible page is only part of the list", async () => {
    mocks.store.features = ["sessions_list", "sessions_agents_only"];
    mocks.complete.loaded = false;
    const list = runtimeAgents.getSnapshot();
    vi.spyOn(runtimeAgents, "getSnapshot").mockReturnValue({
      ...list,
      loaded: true,
      hasMore: true,
      counts: { total: 12, machine: {}, project: {}, group: {}, state: { working: 5 }, revision: "1" },
    });
    await render();
    expect(link(group("访问范围"), "Agents").textContent).toContain("5 个进行中");
  });

  it("recognizes a connected Feishu account without a channel and distinguishes confirmed empty states", async () => {
    mocks.store.features = ["connectors"];
    mocks.store.machines = [];
    mocks.agents = [];
    mocks.mail.mockResolvedValue([]);
    replies["/machines"] = { machines: [] };
    replies["/connectors"] = { connectors: [{ id: "larkcli", status: "ok" }] };
    replies["/auth/tokens"] = { tokens: [] };
    replies["/assistant/urgent-call"] = { settings: { enabled: false } };
    await render();

    const access = group("访问范围");
    expect(link(access, "飞书").textContent).toContain("已连接");
    expect(link(access, "飞书").getAttribute("href")).toContain("builtin%3Afeishu-bot");
    expect(link(access, "电脑").textContent).toContain("尚未配对");
    expect(link(access, "邮件").textContent).toContain("未连接");
    expect(link(access, "手机与平板").textContent).toContain("尚未配对");
    expect(link(access, "紧急来电").textContent).toContain("已关闭");
    expect(link(access, "Agents").textContent).toContain("暂无运行中的 Agent");
  });
});
