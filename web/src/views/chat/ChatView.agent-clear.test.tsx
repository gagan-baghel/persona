// @vitest-environment jsdom
// Session header ⋯ "Clear context" action and route/panel preservation for terminal Agent clear (#22891).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { openAgentMore } from "../../test/agent-menu";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  g.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
  g.IntersectionObserver = class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } };
  (g.CSS as { escape?: (s: string) => string } | undefined) ?? (g.CSS = {});
  (g.CSS as { escape?: (s: string) => string }).escape ??= (s: string) => s;
});

const transcript = vi.hoisted(() => ({
  items: [], loading: false, error: "", hasMore: false, streaming: "",
  loadingEarlier: false, loadEarlier: async () => {}, expandFold: async () => {}, reload: vi.fn(),
}));
const askConfirmMock = vi.hoisted(() => vi.fn(async () => true));
const toastMock = vi.hoisted(() => vi.fn());

vi.mock("./useTranscript", () => ({ useTranscript: () => transcript }));
vi.mock("../../lib/node-ask", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/node-ask")>(),
  askConfirm: askConfirmMock,
}));
vi.mock("../../ui/atoms", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../ui/atoms")>(),
  toast: toastMock,
}));

const { ChatView } = await import("../shell/chat/ChatView");
const { clearedSessionRoute } = await import("../../lib/session-clear");
const { getState, reset, upsertSession } = await import("../../lib/store");
const { t } = await import("../../i18n");
(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const until = async (ok: () => boolean) => {
  for (let i = 0; i < 200 && !ok(); i++) {
    await act(async () => { await new Promise((r) => setTimeout(r, 5)); });
  }
};

async function openClearMenuItem(): Promise<HTMLElement | undefined> {
  const more = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-chatview.more_actions")}"]`)!;
  act(() => more.click());
  await until(() => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].length > 0);
  openAgentMore();
  await until(() => [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].some((item) => item.textContent === t("chat-chatview.search_menu")));
  return [...document.querySelectorAll<HTMLElement>('[role="menuitem"]')].find((item) => item.textContent === t("assistant-assistantchat.clear"));
}

beforeEach(() => {
  localStorage.clear();
  askConfirmMock.mockReset().mockResolvedValue(true);
  toastMock.mockReset();
  transcript.reload.mockReset();
  history.replaceState(null, "", "/t/m1/w1/w1:t1/s1?view=chat&work=1");
  Object.assign(getState(), {
    loaded: true, features: ["session_clear"],
    machines: [{ id: "m1", name: "Current computer", online: true, session_clear: "supported" }, { id: "old", name: "Older computer", online: true, session_clear: "unsupported" }],
  });
  upsertSession({
    machine_id: "m1",
    session_id: "s1",
    title: "Refactor",
    cwd: "/repo",
    status: "idle",
    state: "idle",
    pane_id: "w1:p1",
    agent: "codex",
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

describe("terminal Agent Clear context menu action (#22891)", () => {
  it("preserves tab, view, and work route context when navigating to a replacement session", () => {
    expect(clearedSessionRoute("m1", "s1", "s2", { name: "tab", mid: "m1", space: "w1", slot: "w1:t1", sid: "s1", view: "chat", work: true, at: "msg-1" }))
      .toEqual({ name: "tab", mid: "m1", space: "w1", slot: "w1:t1", sid: "s2", view: "chat", work: true });
    expect(clearedSessionRoute("m1", "s1", "s2", { name: "session", mid: "m1", sid: "s1", view: "term", at: "msg-1" }))
      .toEqual({ name: "session", mid: "m1", sid: "s2", view: "term" });
    expect(clearedSessionRoute("m1", "s1", "s2", undefined))
      .toEqual({ name: "session", mid: "m1", sid: "s2" });
  });

  it("confirms before clearing, shows pending feedback, and preserves the /t/ route on HTTP 200", async () => {
    let resolveClear!: (value: Response) => void;
    const clearPending = new Promise<Response>((r) => { resolveClear = r; });
    const fetcher = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/v1/sessions/m1/s1/clear" && init?.method === "POST") return clearPending;
      if (url.includes("/mutes") || url.includes("/pins")) {
        return Promise.resolve(new Response(JSON.stringify({ sessions: [], spaces: [] }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        }));
      }
      return Promise.resolve(new Response(JSON.stringify({ machines: [], sessions: {} }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }));
    });
    vi.stubGlobal("fetch", fetcher);

    act(() => root.render(<ChatView mid="m1" sid="s1" inPage onToggleSidebar={() => {}} />));
    const item = await openClearMenuItem();
    expect(item).toBeDefined();

    await act(async () => { item!.click(); });
    await until(() => fetcher.mock.calls.some(([url]) => String(url) === "/api/v1/sessions/m1/s1/clear"));
    expect(askConfirmMock).toHaveBeenCalledTimes(1);
    expect(host.textContent).toContain(t("assistant-assistantchat.direction_clear_working"));

    await act(async () => {
      resolveClear(new Response(JSON.stringify({ ok: true, session_id: "s2", previous_session_id: "s1" }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }));
      await new Promise((r) => setTimeout(r, 10));
    });

    await until(() => location.pathname === "/t/m1/w1/w1:t1/s2");
    expect(location.search).toBe("?view=chat&work=1");
  });

  it("does not post when the user cancels the confirmation dialog", async () => {
    askConfirmMock.mockResolvedValueOnce(false);
    const fetcher = vi.fn(async (_input: RequestInfo | URL) => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);

    act(() => root.render(<ChatView mid="m1" sid="s1" inPage onToggleSidebar={() => {}} />));
    const item = await openClearMenuItem();
    expect(item).toBeDefined();
    await act(async () => { item!.click(); await new Promise((r) => setTimeout(r, 10)); });
    expect(askConfirmMock).toHaveBeenCalledTimes(1);
    expect(fetcher.mock.calls.some(([url]) => String(url) === "/api/v1/sessions/m1/s1/clear")).toBe(false);
  });

  it("hides Clear context when the session now runs on the older computer", async () => {
    const row = getState().sessions.m1[0];
    upsertSession({ ...row, execution_machine_id: "old" });
    vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200 })));

    act(() => root.render(<ChatView mid="m1" sid="s1" inPage onToggleSidebar={() => {}} />));
    expect(await openClearMenuItem()).toBeUndefined();
  });

  it("hides Clear context in the menu when the hub does not advertise session_clear", async () => {
    Object.assign(getState(), { features: [] });
    vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } })));

    act(() => root.render(<ChatView mid="m1" sid="s1" inPage onToggleSidebar={() => {}} />));
    const item = await openClearMenuItem();
    expect(item).toBeUndefined();
  });
});
