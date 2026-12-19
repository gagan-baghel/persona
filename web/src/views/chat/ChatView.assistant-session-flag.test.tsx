// @vitest-environment jsdom
// A Persona conversation is one on either route: the Persona page's `assistant` prop, or the session's own
// `assistant` flag on the generic route (#5033, #9248). A direction leader's standing conversation — opened from the
// sidebar on /s/… with no prop — and a chat embedded in the Team or Sides panel (TeamPanel passes `assistant` only for a
// filed Assistant session, never for an Agent) reach ChatView without the prop. Its composer must still offer what a
// Persona conversation has: `AssistantModelPill` (its pick kept for the conversation), the permission picker with every
// mode, and Plan mode — not an Agent's `AgentModelPill`, which is a label when the session offers no model switch, so the
// picker looked locked or absent. The page's prop alone decides the header's own copy, unchanged.
import { act, type ComponentProps } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.IntersectionObserver ??= class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } } as unknown as typeof IntersectionObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

// The two model pills and the permission picker are counted through stand-ins that keep their props: what ChatView chose
// for this conversation is exactly what each got.
const picked = vi.hoisted(() => ({
  assistantPill: 0,
  agentPill: 0,
  permission: null as { assistant?: boolean } | null,
  planSession: undefined as unknown,
  planAssistant: undefined as unknown,
}));
vi.mock("./ModelPill", async (load) => {
  const real = await load<typeof import("./ModelPill")>();
  const { createElement } = await import("react");
  return {
    ...real,
    AssistantModelPill: (_p: ComponentProps<typeof real.AssistantModelPill>) => (picked.assistantPill++, createElement("div", { "data-stand-in": "assistant-model-pill" })),
    AgentModelPill: (p: ComponentProps<typeof real.AgentModelPill>) => (picked.agentPill++, createElement("div", { "data-stand-in": "agent-model-pill", "data-session": p.session.session_id })),
  };
});
vi.mock("./PermissionPicker", async (load) => {
  const real = await load<typeof import("./PermissionPicker")>();
  const { createElement } = await import("react");
  return {
    ...real,
    PermissionPicker: (p: ComponentProps<typeof real.PermissionPicker>) => {
      picked.permission = { assistant: p.assistant };
      return createElement("div", { "data-stand-in": "permission-picker" });
    },
    usePlanMode: (session: unknown, assistant?: boolean) => {
      picked.planSession = session;
      picked.planAssistant = assistant;
      return undefined;
    },
  };
});
vi.mock("../../lib/store", async (load) => ({
  ...(await load<typeof import("../../lib/store")>()),
  listenSession: () => () => {},
}));
vi.mock("../../lib/panel", async (load) => ({ ...(await load<typeof import("../../lib/panel")>()), usePanel: () => null }));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

import { applyCompleteSessions, reset } from "../../lib/store";
import { resetRoster } from "../../lib/managers";
import { resetManagerChoice } from "../../lib/manager-choice";
import type { Session } from "../../lib/types";
import { ChatView } from "../shell/chat/ChatView";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const settle = () => act(async () => { await new Promise((r) => setTimeout(r, 0)); });
const row = (x: Partial<Session> = {}): Session =>
  ({ machine_id: "mac", session_id: "s1", title: "Direction", cwd: "/code", status: "idle", state: "idle", ...x }) as Session;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  vi.stubGlobal("fetch", vi.fn((url: string) => Promise.resolve(Response.json(String(url).includes("/items") ? { items: [], to_seq: 0 } : {}))));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  Object.assign(picked, { assistantPill: 0, agentPill: 0, permission: null, planSession: undefined, planAssistant: undefined });
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  vi.unstubAllGlobals();
});

async function open(session: Session, props: Partial<ComponentProps<typeof ChatView>> = {}) {
  act(() => applyCompleteSessions([session]));
  await act(async () => root.render(<ChatView mid={session.machine_id} sid={session.session_id} {...props} />));
  for (let i = 0; i < 6; i++) await settle();
  await act(async () => { await vi.dynamicImportSettled(); });
  await vi.waitFor(() => expect(host.querySelector('[data-stand-in="permission-picker"], [data-stand-in="agent-model-pill"], [data-stand-in="assistant-model-pill"]')).not.toBeNull());
}

it("an embedded direction-leader conversation (session.assistant, no prop) gets the Persona composer: its own model pill, the permission picker and Plan mode", async () => {
  await open(row({ assistant: true, agent: "agy", launcher: "agy", model: "gemini-4-neon", permission_mode: "default" }), { embedded: true });

  expect(host.querySelector('[data-stand-in="assistant-model-pill"]')).not.toBeNull();
  expect(host.querySelector('[data-stand-in="agent-model-pill"]')).toBeNull();
  // the permission picker is a Persona conversation's, and Plan mode was asked about this session as one
  expect(host.querySelector('[data-stand-in="permission-picker"]')).not.toBeNull();
  expect(picked.permission).toEqual({ assistant: true });
  expect(picked.planAssistant).toBe(true);
  expect((picked.planSession as Session | undefined)?.session_id).toBe("s1");
});

it("a leader conversation opened on the generic route with no prop is the same Persona conversation", async () => {
  await open(row({ assistant: true, agent: "claude", launcher: "claude", model: "opus", permission_mode: "default" }), { inPage: true });

  expect(host.querySelector('[data-stand-in="assistant-model-pill"]')).not.toBeNull();
  expect(host.querySelector('[data-stand-in="agent-model-pill"]')).toBeNull();
  expect(picked.permission).toEqual({ assistant: true });
  expect(picked.planAssistant).toBe(true);
});

it("an Agent embedded in a panel keeps its Agent pill and the picker's Agent rules", async () => {
  await open(row({ agent: "claude", launcher: "claude", model: "opus", status: "working", state: "working" }), { embedded: true });

  expect(host.querySelector('[data-stand-in="agent-model-pill"]')).not.toBeNull();
  expect(host.querySelector('[data-stand-in="assistant-model-pill"]')).toBeNull();
  expect(picked.planAssistant).toBeFalsy();
});

it("a read-only link still shows the conversation's own model pill but never an editable composer", async () => {
  const session = row({ assistant: true, agent: "claude", launcher: "claude", model: "opus" });
  // applies `also` in the same update, as the hello does for a temporary read-only credential
  act(() => applyCompleteSessions([session], [], { readOnlySession: true }));
  try {
    await act(async () => root.render(<ChatView mid={session.machine_id} sid={session.session_id} inPage />));
    for (let i = 0; i < 6; i++) await settle();
    await act(async () => { await vi.dynamicImportSettled(); });
    // the read-only notice is the composer's place; the pill is the conversation's, not an Agent's
    await vi.waitFor(() => expect(host.querySelector("[data-readonly-session-composer]")).not.toBeNull());
    expect(host.querySelector('[data-stand-in="agent-model-pill"]')).toBeNull();
  } finally {
    act(() => applyCompleteSessions([session], [], { readOnlySession: false }));
  }
});
