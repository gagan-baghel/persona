// /clear in the main conversation (#5095): listed in its command list when the hub can clear it, and sending it clears
// the context instead of handing the word to Persona; other conversations, and a hub without the feature, keep the
// words as words.
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ComposerCommand } from "../../lib/extension-prompts";
import type { Machine, Session } from "../../lib/types";
import type { Outgoing } from "../shell/chat/Composer";

const captured = vi.hoisted(() => ({
  onSend: undefined as ((out: Outgoing) => Promise<boolean>) | undefined,
  commands: undefined as ComposerCommand[] | undefined,
  session: { machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "idle", assistant: true } as Session,
  state: { main: "c1", features: ["assistant_main_clear"] },
  machines: [] as Machine[],
}));

vi.mock("../shell/chat/Composer", async (importOriginal) => ({
  ...await importOriginal<typeof import("../shell/chat/Composer")>(),
  Composer: ({ onSend, commands }: { onSend: (out: Outgoing) => Promise<boolean>; commands?: ComposerCommand[] }) => {
    captured.onSend = onSend;
    captured.commands = commands;
    return null;
  },
}));
const transcriptReload = vi.hoisted(() => vi.fn());
vi.mock("./useTranscript", () => ({ useTranscript: () => ({ items: [], loading: false, error: "", hasMore: false, streaming: "", reload: transcriptReload }) }));
vi.mock("../../lib/store", async (importOriginal) => {
  const store = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...store,
    getSession: () => captured.session,
    useStore: <T,>(select: (s: ReturnType<typeof store.getState>) => T) =>
      select({
        ...store.getState(),
        sessions: { hub: [captured.session] },
        features: captured.state.features,
        machines: captured.machines,
        assistant: { machine_id: "hub", main: captured.state.main, conversations: [] } as unknown as ReturnType<typeof store.getState>["assistant"],
      }),
  };
});
vi.mock("../../lib/panel", async (importOriginal) => ({ ...await importOriginal<typeof import("../../lib/panel")>(), usePanel: () => null }));
const toastMock = vi.hoisted(() => vi.fn());
vi.mock("../../ui/atoms", async (importOriginal) => ({ ...await importOriginal<typeof import("../../ui/atoms")>(), toast: toastMock }));
const navigate = vi.hoisted(() => vi.fn());
vi.mock("../../lib/router", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/router")>(),
  navigate,
  useRoute: () => ({ name: "persona" }),
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));
vi.mock("../assistant/AssistantChat", () => ({
  AssistantFace: () => null,
  AssistantLauncherChip: () => null,
  CompactionStrip: () => null,
  useAssistantMenu: () => ({ items: [], dialogs: null }),
}));
vi.mock("../assistant/Tasks", () => ({
  DayLine: () => null,
  FeedLineView: () => null,
  QuickResultCard: () => null,
  RouteChip: () => null,
  AssistantActionBar: () => null,
}));

import { forgetMainCleared } from "../../lib/main-clear";
import { ChatView } from "../shell/chat/ChatView";

function render(sid = "c1", assistant = true) {
  captured.onSend = undefined;
  renderToStaticMarkup(<ChatView mid="hub" sid={sid} assistant={assistant} />);
  return { send: captured.onSend!, commands: captured.commands ?? [] };
}

let fetcher: ReturnType<typeof vi.fn>;
beforeEach(() => {
  captured.state = { main: "c1", features: ["assistant_main_clear"] };
  captured.machines = [{ id: "hub", name: "Current computer", online: true, session_clear: "supported" }];
  captured.session = { machine_id: "hub", session_id: "c1", title: "Conversation", cwd: "/code", status: "idle", assistant: true } as Session;
  navigate.mockClear();
  toastMock.mockClear();
  transcriptReload.mockClear();
  vi.stubGlobal("localStorage", { getItem: () => "", setItem: vi.fn(), removeItem: vi.fn() });
  fetcher = vi.fn().mockResolvedValue({ ok: true, status: 200, text: async () => "{}" });
  vi.stubGlobal("fetch", fetcher);
});
afterEach(() => {
  forgetMainCleared();
  vi.unstubAllGlobals();
});

const paths = () => fetcher.mock.calls.map(([url, init]) => `${init?.method ?? "GET"} ${url}`);

describe("/clear in the main conversation", () => {
  it("is in its command list, with no confirmation", () => {
    const { commands } = render();
    // with /permissions, which every Persona conversation offers (#6476)
    expect(commands.map((c) => c.word)).toEqual(["/clear", "/permissions"]);
    expect(commands.find((c) => c.word === "/clear")?.confirm).toBeUndefined();
  });

  it("clears the context in place instead of going to Persona", async () => {
    const { send } = render();
    expect(await send({ text: "/clear", images: [] })).toBe(true);
    expect(paths()).toContain("POST /api/v1/assistant/main/clear");
    expect(paths()).not.toContain("POST /api/v1/sessions/hub/c1/messages");
    const [, init] = fetcher.mock.calls.find(([url]) => url === "/api/v1/assistant/main/clear")!;
    expect(JSON.parse(init.body)).toEqual({ expect: "c1" });
    expect(navigate).toHaveBeenCalledWith({ name: "persona" });
  });

  it("an edit of the last message to /clear stays an edit: its rewind already ran, the words go", async () => {
    const { send } = render();
    expect(await send({ text: "/clear", images: [], edit: { clearDraft: "" } })).toBe(true);
    expect(paths()).toEqual(["POST /api/v1/sessions/hub/c1/messages"]);
  });

  it("anything more than the word is a message", async () => {
    const { send } = render();
    expect(await send({ text: "/clear the table in my notes", images: [] })).toBe(true);
    expect(paths()).toEqual(["POST /api/v1/sessions/hub/c1/messages"]);
  });

  it.each([
    ["another of Persona's conversations", "c9", true, ["assistant_main_clear"]],
    ["a hub that cannot clear it", "c1", true, []],
  ] as const)("not in %s: no /clear (only /permissions, #6476), and /clear goes as words", async (_, sid, assistant, features) => {
    captured.state = { main: "c1", features: [...features] };
    captured.session = { ...captured.session, session_id: sid };
    const { send, commands } = render(sid, assistant);
    expect(commands.map((c) => c.word)).toEqual(["/permissions"]);
    expect(await send({ text: "/clear", images: [] })).toBe(true);
    expect(paths()).toEqual([`POST /api/v1/sessions/hub/${sid}/messages`]);
    captured.session = { ...captured.session, session_id: "c1" };
  });
});

describe("/clear in terminal Agent sessions (#22891)", () => {
  const agentSession = (o: Partial<Session> = {}): Session => ({
    machine_id: "hub",
    session_id: "s1",
    title: "Agent",
    cwd: "/code",
    status: "idle",
    state: "idle",
    pane_id: "w1:p1",
    agent: "claude",
    ...o,
  } as Session);

  it.each(["claude", "codex", "agy"] as const)(
    "lists /clear with confirmation for idle %s when hub advertises session_clear",
    (agent) => {
      captured.state = { main: "c1", features: ["session_clear"] };
      captured.session = agentSession({ agent });
      const { commands } = render("s1", false);
      const clearCmd = commands.find((c) => c.word === "/clear");
      expect(clearCmd).toBeDefined();
      expect(clearCmd?.confirm).toBeTruthy();
    },
  );

  it("uses the current execution computer for the slash palette when a session moves", () => {
    captured.state = { main: "c1", features: ["session_clear"] };
    captured.machines.push({ id: "old", name: "Older computer", online: true, session_clear: "unsupported" });
    const listed = () => render("s1", false).commands.some((c) => c.word === "/clear");

    captured.session = agentSession({ agent: "claude" });
    expect(listed()).toBe(true);

    captured.session = { ...captured.session, execution_machine_id: "old" };
    expect(listed()).toBe(false);

    captured.machines[1] = { ...captured.machines[1], session_clear: "supported", online: false };
    expect(listed()).toBe(false);

    captured.machines[1] = { ...captured.machines[1], online: true };
    expect(listed()).toBe(true);
  });

  it("keeps a typed /clear on the structured server route when the node cannot clear", async () => {
    captured.state = { main: "c1", features: ["session_clear"] };
    captured.machines = [{ id: "hub", name: "Older computer", online: true, session_clear: "unsupported" }];
    captured.session = agentSession({ agent: "claude" });
    const message = "Update Persona on Older computer to clear this Agent's context.";
    fetcher.mockResolvedValueOnce({
      ok: false,
      status: 409,
      headers: new Headers({ "Content-Type": "application/json" }),
      text: async () => JSON.stringify({ code: "node_outdated", error: message }),
    });
    const { send, commands } = render("s1", false);
    expect(commands.some((c) => c.word === "/clear")).toBe(false);
    expect(await send({ text: "/clear", images: [] })).toBe(false);
    expect(paths()).toEqual(["POST /api/v1/sessions/hub/s1/clear"]);
    expect(toastMock).toHaveBeenCalledWith(message, "error");
  });

  it("sends a typed /clear on a busy terminal session to the endpoint instead of the message queue", async () => {
    captured.state = { main: "c1", features: ["session_clear"] };
    captured.session = agentSession({ agent: "claude", status: "working", state: "working" });
    fetcher.mockResolvedValueOnce({
      ok: false,
      status: 409,
      headers: new Headers({ "Content-Type": "application/json" }),
      text: async () => JSON.stringify({ code: "clear_busy", error: "The agent is currently busy." }),
    });
    const { send, commands } = render("s1", false);
    expect(commands.some((c) => c.word === "/clear")).toBe(false);
    expect(await send({ text: "/clear", images: [] })).toBe(false);
    expect(paths()).toEqual(["POST /api/v1/sessions/hub/s1/clear"]);
  });

  it.each(["supported", undefined] as const)("uses the clear endpoint and follows the new session ID with reported support %s", async (support) => {
    captured.state = { main: "c1", features: ["session_clear"] };
    captured.machines[0] = { ...captured.machines[0], session_clear: support };
    captured.session = agentSession({ agent: "codex" });
    fetcher.mockImplementation(async (url: string) => {
      if (url === "/api/v1/sessions/hub/s1/clear") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, session_id: "s2", previous_session_id: "s1" }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    const { send } = render("s1", false);
    expect(await send({ text: "/clear", images: [] })).toBe(true);
    expect(paths()).toContain("POST /api/v1/sessions/hub/s1/clear");
    expect(paths()).not.toContain("POST /api/v1/sessions/hub/s1/messages");
    expect(navigate).toHaveBeenCalledWith({ name: "session", mid: "hub", sid: "s2" }, true);
    expect(transcriptReload).not.toHaveBeenCalled();
  });

  it("refreshes in place without navigating when Antigravity returns the same session ID", async () => {
    captured.state = { main: "c1", features: ["session_clear"] };
    captured.session = agentSession({ agent: "agy", session_id: "agy-pane-1" });
    fetcher.mockImplementation(async (url: string) => {
      if (url === "/api/v1/sessions/hub/agy-pane-1/clear") {
        return { ok: true, status: 200, text: async () => JSON.stringify({ ok: true, session_id: "agy-pane-1", previous_session_id: "agy-pane-1" }) };
      }
      return { ok: true, status: 200, text: async () => "{}" };
    });
    const { send } = render("agy-pane-1", false);
    expect(await send({ text: "/clear", images: [] })).toBe(true);
    expect(paths()).toContain("POST /api/v1/sessions/hub/agy-pane-1/clear");
    expect(navigate).not.toHaveBeenCalled();
    expect(transcriptReload).toHaveBeenCalledTimes(1);
  });

  it("surfaces the server's localized error via toast and returns false on failure", async () => {
    captured.state = { main: "c1", features: ["session_clear"] };
    captured.session = agentSession({ agent: "claude" });
    fetcher.mockResolvedValueOnce({
      ok: false,
      status: 409,
      headers: new Headers({ "Content-Type": "application/json" }),
      text: async () => JSON.stringify({ code: "clear_busy", error: "The agent is currently busy." }),
    });
    const { send } = render("s1", false);
    expect(await send({ text: "/clear", images: [] })).toBe(false);
    expect(toastMock).toHaveBeenCalledWith("The agent is currently busy.", "error");
    expect(navigate).not.toHaveBeenCalled();
  });

  it("falls back to literal /messages for Claude when hub lacks session_clear, and never intercepts edits or images", async () => {
    captured.state = { main: "c1", features: [] };
    captured.session = agentSession({ agent: "claude" });
    const legacy = render("s1", false);
    expect(legacy.commands.some((c) => c.word === "/clear")).toBe(true);
    expect(await legacy.send({ text: "/clear", images: [] })).toBe(true);
    expect(paths()).toEqual(["POST /api/v1/sessions/hub/s1/messages"]);

    fetcher.mockClear();
    captured.state = { main: "c1", features: ["session_clear"] };
    const withFlag = render("s1", false);
    expect(await withFlag.send({ text: "/clear", images: [], edit: { clearDraft: "" } })).toBe(true);
    expect(paths()).toEqual(["POST /api/v1/sessions/hub/s1/messages"]);
  });
});
