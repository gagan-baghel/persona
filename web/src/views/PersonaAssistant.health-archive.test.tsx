// @vitest-environment jsdom
// A `/persona/<id>` deep link of a stored Health conversation while the module is off: the page moves to the read-only
// archive (target kept), scanning the paged hub's summary rows too, and waits through a cold start rather than mounting
// the writer chat before the first list says whose conversation it is. With the module on the chat opens unchanged.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setToken } from "../lib/api";
import { resetManagerChoice, setRosterDefault } from "../lib/manager-choice";
import { resetRoster, setRoster } from "../lib/managers";
import { getState, reset, upsertSession } from "../lib/store";
import type { Session } from "../lib/types";
import { registerModule, resetModulesForTest } from "../core/module-host";
import { setModuleSwitchedOff } from "../core/module-switch";
import { PersonaAssistant } from "./shell/overlays/PersonaAssistant";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
vi.hoisted(() => {
  Object.assign(globalThis, {
    matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    ResizeObserver: class { observe() {} unobserve() {} disconnect() {} },
    IntersectionObserver: class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } },
  });
});
vi.mock("./shell/chat/ChatView", () => ({
  ChatView: (p: { mid: string; sid: string; landAt?: string }) => <div data-chat={`${p.mid}/${p.sid}`} data-at={p.landAt ?? ""} />,
}));
vi.mock("./assistant/Readiness", () => ({
  useReadinessGate: () => ({ readiness: null }), ReadinessCard: () => null, ChatOnlyNote: () => null, FailureCard: () => null,
}));

const healthRow: Session = { machine_id: "hub", session_id: "health-c1", title: "Sleep review", cwd: "", status: "idle", state: "idle", assistant: true, space: "health" };
const plainRow: Session = { ...healthRow, session_id: "plain-c1", space: undefined };

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  localStorage.clear();
  resetManagerChoice();
  reset();
  resetRoster();
  resetModulesForTest();
  // an enabled Health descriptor (no hub feature gate), so the off cases exercise the browser switch alone
  registerModule({ id: "health", title: () => "Health", description: () => "Health", load: async () => ({}) });
  setToken("t");
  setRosterDefault("assistant");
  setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Persona", online: true }] });
  vi.stubGlobal("fetch", vi.fn(async (input: string) => {
    const url = String(input);
    const body = url === "/api/v1/assistant" ? { machine_id: "hub", conversations: [] } : {};
    return { ok: true, status: 200, text: async () => JSON.stringify(body), headers: new Headers() } as Response;
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetRoster();
  resetManagerChoice();
  setModuleSwitchedOff("health", false);
  resetModulesForTest();
  vi.unstubAllGlobals();
});

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const open = async (sid: string, at?: string) => {
  history.replaceState(null, "", `/persona/${sid}${at ? `?at=${encodeURIComponent(at)}` : ""}`);
  act(() => root.render(<PersonaAssistant sid={sid} at={at} onToggleSidebar={() => {}} />));
  await flush();
};
const chat = () => host.querySelector<HTMLElement>("[data-chat]");

describe("a Health conversation's /persona link with the module off", () => {
  it("waits through a cold start without the writer chat, then moves to the archive keeping ?at=", async () => {
    setModuleSwitchedOff("health", true);
    await open("health-c1", "u1#0");
    expect(getState().loaded).toBe(false);
    expect(chat()).toBeNull();
    expect(location.pathname).toBe("/persona/health-c1");
    act(() => upsertSession(healthRow));
    act(() => Object.assign(getState(), { loaded: true }));
    await flush();
    expect(location.pathname).toBe("/tracks/health/health-c1");
    expect(location.search).toBe("?at=u1%230");
    expect(chat()).toBeNull();
  });

  it("a paged hub's summary-only row is enough to choose the archive", async () => {
    setModuleSwitchedOff("health", true);
    Object.assign(getState(), { loaded: true, sessionSummaries: [healthRow] });
    await open("health-c1", "item-1");
    expect(location.pathname).toBe("/tracks/health/health-c1");
    expect(location.search).toBe("?at=item-1");
    expect(chat()).toBeNull();
  });

  it("an ordinary conversation's link is not moved", async () => {
    setModuleSwitchedOff("health", true);
    Object.assign(getState(), {
      loaded: true,
      sessions: { hub: [plainRow] },
      assistant: { machine_id: "hub", main: "main-a", conversations: [plainRow] },
    });
    await open("plain-c1", "item-1");
    expect(location.pathname).toBe("/persona/plain-c1");
    expect(chat()?.dataset.chat).toBe("hub/plain-c1");
    expect(chat()?.dataset.at).toBe("item-1");
  });

  it("moves a Health conversation known only from the assistant payload", async () => {
    // b6d3a81fda lists conversations on the assistant too; a row that reached no list still names its space.
    setModuleSwitchedOff("health", true);
    Object.assign(getState(), {
      loaded: true,
      sessions: {},
      sessionSummaries: [],
      assistant: { machine_id: "hub", main: "main-a", conversations: [healthRow] },
    });
    await open("health-c1", "item-1");
    expect(location.pathname).toBe("/tracks/health/health-c1");
    expect(location.search).toBe("?at=item-1");
    expect(chat()).toBeNull();
  });

  it("moves a Health conversation stored on another computer to the archive, target kept", async () => {
    // b6d3a81fda: a conversation runs on its own computer, not the assistant's; the archive redirect must still win.
    setModuleSwitchedOff("health", true);
    const remote = { ...healthRow, machine_id: "mac" };
    Object.assign(getState(), {
      loaded: true,
      sessions: { mac: [remote] },
      assistant: { machine_id: "hub", main: "main-a", conversations: [remote] },
    });
    await open("health-c1", "u1#0");
    expect(location.pathname).toBe("/tracks/health/health-c1");
    expect(location.search).toBe("?at=u1%230");
    expect(chat()).toBeNull();
  });
});

describe("the same link with the module on", () => {
  it("opens the writer chat at the message, no archive redirect", async () => {
    Object.assign(getState(), {
      loaded: true,
      sessions: { hub: [healthRow] },
      assistant: { machine_id: "hub", main: "main-a", conversations: [healthRow] },
    });
    await open("health-c1", "item-1");
    expect(location.pathname).toBe("/persona/health-c1");
    expect(chat()?.dataset.chat).toBe("hub/health-c1");
    expect(chat()?.dataset.at).toBe("item-1");
  });

  it("opens an ordinary conversation stored on another computer, on that computer", async () => {
    // b6d3a81fda: the row's own machine_id names the chat's computer when it differs from the assistant's.
    const remote = { ...plainRow, machine_id: "mac" };
    Object.assign(getState(), {
      loaded: true,
      sessions: { mac: [remote] },
      assistant: { machine_id: "hub", main: "main-a", conversations: [remote] },
    });
    await open("plain-c1", "item-1");
    expect(location.pathname).toBe("/persona/plain-c1");
    expect(chat()?.dataset.chat).toBe("mac/plain-c1");
    expect(chat()?.dataset.at).toBe("item-1");
  });
});
