// @vitest-environment jsdom
// "Hand to AI" › "Also mark as done" (docs/assistant/inbox.md "Item actions"): off by default for every target — the main
// chat, a new Persona chat, a running agent and "New agent…", whose agent files nothing unless the user asked; a box the
// user set keeps its value when the target changes.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const world = vi.hoisted(() => ({ sessions: {} as Record<string, unknown[]>, machines: [] as unknown[] }));
vi.mock("../../lib/store", async (orig) => {
  const real = await orig<typeof import("../../lib/store")>();
  return {
    ...real,
    getState: () => ({ ...real.getState(), sessions: world.sessions, machines: world.machines }),
    useStore: <T,>(sel: (s: ReturnType<typeof real.getState>) => T) =>
      real.useStore((s) => sel({ ...s, sessions: world.sessions, machines: world.machines } as ReturnType<typeof real.getState>)),
  };
});
vi.mock("../../lib/router", () => ({ navigate: vi.fn() }));
vi.mock("../../lib/new-agent", async (orig) => ({ ...(await orig<typeof import("../../lib/new-agent")>()), openNewAgent: vi.fn() }));
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { reloadInbox, resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { handOffSourceKey, rememberHandOff, agentTarget } from "../../lib/handoff-memory";
import { openNewAgent, type NewAgentPreset } from "../../lib/new-agent";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import { navigate } from "../../lib/router";
import type { Session } from "../../lib/types";
import { handOffs } from "./handoff-send";
import { HandOffDialog } from "./InboxDialogs";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const item: InboxItem = {
  id: "lark:f1:1", manager: "assistant", source: "lark", kind: "dm", account: "feishu", account_name: "Lark", title: "Example", preview: "text", count: 1,
  version: "v1", updated_at: "2026-11-01T09:00:00Z", tier: "action", lark: { feed_id: "f1", is_group: false },
  mutes: [{ tag: "chat", value: "oc_example", name: "Example" }],
};
const agent = { machine_id: "mac", session_id: "s1", title: "Release check", cwd: "/code", status: "idle", state: "idle" } as Session;
const handoffURL = `/api/v1/inbox/${item.id}/handoff`;
const queueURL = `${handoffURL}/queue`;
const doneURL = `/api/v1/inbox/${item.id}/done`;
const mainMessagesURL = "/api/v1/sessions/mac/main-a/messages";

let host: HTMLDivElement;
let root: Root;
let legacyHub: boolean;
type Call = { url: string; method: string; body?: Record<string, unknown> };
const calls: Call[] = [];

function answer(status: number, body: unknown) {
  return { ok: status < 300, status, text: async () => JSON.stringify(body), headers: new Headers() } as Response;
}

beforeEach(() => {
  calls.length = 0;
  legacyHub = false;
  let operation = "";
  localStorage.clear();
  resetManagerChoice();
  resetInboxForTests();
  setRosterDefault("assistant");
  world.sessions = { mac: [agent] };
  world.machines = [{ id: "mac", name: "Studio", online: true }];
  vi.mocked(openNewAgent).mockClear();
  vi.mocked(navigate).mockClear();
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const path = String(url);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    calls.push({ url: path, method, body });
    if (path === queueURL && method === "POST") {
      if (legacyHub) return answer(404, {});
      operation = String(body?.client_id ?? "");
      return answer(202, { operation_id: operation, state: "queued" });
    }
    if (path.startsWith("/api/v1/assistant/turns/")) {
      if (!operation || path !== `/api/v1/assistant/turns/${operation}` || method !== "GET") return answer(404, {});
      return answer(200, { operation_id: operation, state: "done", session: { machine_id: "mac", session_id: "s-new" } });
    }
    if (legacyHub && path === handoffURL && method === "POST") return answer(404, {});
    if (path === doneURL && method === "POST") return answer(200, { ...item, done_by: "user", done_at: item.updated_at });
    if (path.startsWith("/api/v1/sessions?")) return answer(200, { sessions: world.sessions.mac });
    if (path.includes("/inbox?")) return answer(200, { items: [item] });
    if (path.includes("/inbox/")) return answer(200, item);
    if (path.endsWith("/assistant")) return answer(200, { machine_id: "mac", conversations: [], main: "main-a" });
    return answer(200, {});
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  handOffs.reset();
  act(() => root.unmount());
  host.remove();
  resetManagerChoice();
  resetInboxForTests();
  vi.unstubAllGlobals();
});

const render = () => act(() => root.render(<HandOffDialog item={item} onClose={() => {}} />));
const pick = (label: string) => {
  const radio = [...document.body.querySelectorAll('[role="radio"]')].find((b) => b.textContent?.includes(label)) as HTMLButtonElement;
  expect(radio).toBeTruthy();
  act(() => radio.click());
};
const agentRow = () => {
  const radio = [...document.body.querySelectorAll('[role="radio"]')].find((b) => b.textContent?.includes("Release check")) as HTMLButtonElement;
  expect(radio).toBeTruthy();
  act(() => radio.click());
};
const doneBox = () => document.body.querySelector('input[type="checkbox"]') as HTMLInputElement;
const toggle = () => act(() => doneBox().click());
const newAgentRow = () => document.body.querySelector('[data-testid="handoff-new-agent"]') as HTMLButtonElement;
const filed = (c: Call) => c.method === "POST" && c.url === doneURL;

describe("Hand to AI: the done box's default", () => {
  it("is off for the main chat, a new chat and a running agent", () => {
    render();
    expect(doneBox().checked).toBe(false);
    pick("Persona（新对话）");
    expect(doneBox().checked).toBe(false);
    agentRow();
    expect(doneBox().checked).toBe(false);
    pick("Persona（主对话）");
    expect(doneBox().checked).toBe(false);
  });

  it("is off when the source's last target was an agent (Last time)", () => {
    rememberHandOff(handOffSourceKey(item.source, item.mutes)!, agentTarget("mac", "s1"));
    render();
    expect(doneBox().checked).toBe(false);
  });

  it("stays off through every target when the user never set it", () => {
    render();
    for (const label of ["Persona（新对话）", "Persona（主对话）"]) {
      pick(label);
      expect(doneBox().checked).toBe(false);
    }
    agentRow();
    expect(doneBox().checked).toBe(false);
  });

  it("keeps the user's tick when the target changes", () => {
    render();
    toggle();
    expect(doneBox().checked).toBe(true);
    pick("Persona（新对话）");
    expect(doneBox().checked).toBe(true);
    agentRow();
    expect(doneBox().checked).toBe(true);
    pick("Persona（主对话）");
    expect(doneBox().checked).toBe(true);
  });

  it("keeps the user's clear when the target changes", () => {
    render();
    toggle(); // on
    toggle(); // and off, the user's choice
    pick("Persona（新对话）");
    agentRow();
    pick("Persona（主对话）");
    expect(doneBox().checked).toBe(false);
  });
});

describe("Hand to AI: what the default does on the way out", () => {
  it.each([
    { outcome: "leaves the item open by default", markDone: false },
    { outcome: "asks the manager to file the item when checked", markDone: true },
  ])("a new chat $outcome with a queued handoff (#22192)", async ({ markDone }) => {
    await reloadInbox();
    render();
    pick("Persona（新对话）");
    if (markDone) toggle();
    const button = [...document.body.querySelectorAll("button")].find((b) => b.textContent?.trim() === "发送")!;
    await act(async () => button.click());

    // The manager owns filing for this version. The client only posts the handoff and reads its receipt.
    await vi.waitFor(() => expect(navigate).toHaveBeenCalledWith(expect.objectContaining({ name: "persona", sid: "s-new" })), { timeout: 2_000 });
    const posts = calls.filter((c) => c.method === "POST");
    expect(posts).toEqual([{ url: queueURL, method: "POST", body: expect.objectContaining({
      client_id: expect.any(String), version: item.version, mark_done: markDone,
    }) }]);
    expect(calls).toContainEqual({ url: `/api/v1/assistant/turns/${posts[0].body!.client_id}`, method: "GET" });
  });

  it.each([false, true])("an older hub files after the main chat receives the message only when checked (%s) (#22192)", async (markDone) => {
    legacyHub = true;
    await reloadInbox();
    const fetcher = vi.mocked(fetch);
    const otherwise = fetcher.getMockImplementation()!;
    let acceptMessage: (() => void) | undefined;
    fetcher.mockImplementation((url, init) => {
      const response = otherwise(url, init);
      if (String(url) !== mainMessagesURL || init?.method !== "POST") return response;
      return new Promise<Response>((resolve) => { acceptMessage = () => resolve(response); });
    });
    render();
    if (markDone) toggle();
    const button = [...document.body.querySelectorAll("button")].find((b) => b.textContent?.trim() === "发送")!;
    await act(async () => button.click());
    await vi.waitFor(() => expect(acceptMessage).toBeDefined());
    expect(calls.some(filed)).toBe(false);
    await act(async () => acceptMessage!());
    expect(calls.filter((c) => c.method === "POST").map((c) => c.url)).toEqual([
      queueURL, handoffURL, mainMessagesURL, ...(markDone ? [doneURL] : []),
    ]);
    if (markDone) expect(calls.find(filed)?.body).toEqual({ done: true });
  });

  it("an agent leaves the item open by default and files it when the user ticked the box", async () => {
    await reloadInbox();
    render();
    agentRow();
    const button = [...document.body.querySelectorAll("button")].find((b) => b.textContent?.trim() === "发送")!;
    await act(async () => button.click());
    await vi.waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url === "/api/v1/sessions/mac/s1/messages")).toBe(true));
    await new Promise((r) => setTimeout(r, 30));
    expect(calls.some(filed)).toBe(false);

    resetInboxForTests();
    await reloadInbox();
    render();
    agentRow();
    toggle();
    await act(async () => [...document.body.querySelectorAll("button")].find((b) => b.textContent?.trim() === "发送")!.click());
    await vi.waitFor(() => expect(calls.some(filed)).toBe(true));
  });

  it("New agent… starts the agent and leaves the item open by default", async () => {
    await reloadInbox();
    render();
    await act(async () => newAgentRow().click());
    await vi.waitFor(() => expect(openNewAgent).toHaveBeenCalledTimes(1));
    const preset = vi.mocked(openNewAgent).mock.calls[0][0] as NewAgentPreset;
    act(() => preset.onStarted!(agent));
    await new Promise((r) => setTimeout(r, 30));
    expect(calls.some(filed)).toBe(false);
  });

  it("New agent… files the item when the user ticked the box", async () => {
    await reloadInbox();
    render();
    toggle();
    await act(async () => newAgentRow().click());
    await vi.waitFor(() => expect(openNewAgent).toHaveBeenCalledTimes(1));
    const preset = vi.mocked(openNewAgent).mock.calls[0][0] as NewAgentPreset;
    act(() => preset.onStarted!(agent));
    await vi.waitFor(() => expect(calls.some(filed)).toBe(true));
  });
});
