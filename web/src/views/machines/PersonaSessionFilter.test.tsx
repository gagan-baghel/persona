// @vitest-environment jsdom
// Per-computer Persona session filter (#26244): reads and writes /api/v1/machines/{mid}/persona-session-filter,
// scopes live event refreshes to the matching computer (or manager on legacy events), and falls back to the legacy
// manager-wide route with hub-wide copy when an older hub answers 404 or 405.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  const kept = new Map<string, string>();
  const g = globalThis as unknown as { localStorage: Pick<Storage, "getItem" | "setItem" | "removeItem"> };
  g.localStorage = {
    getItem: (k: string) => kept.get(k) ?? null,
    setItem: (k: string, v: string) => void kept.set(k, v),
    removeItem: (k: string) => void kept.delete(k),
  };
});

type HubListener = (msg: Record<string, unknown>) => void;
const hubEvents = new Map<string, Set<HubListener>>();
const helloListeners = new Set<() => void>();

vi.mock("../../lib/store", () => ({
  onHubEvent: (type: string, fn: HubListener) => {
    if (!hubEvents.has(type)) hubEvents.set(type, new Set());
    hubEvents.get(type)!.add(fn);
    return () => { hubEvents.get(type)?.delete(fn); };
  },
  onHello: (fn: () => void) => {
    helloListeners.add(fn);
    return () => { helloListeners.delete(fn); };
  },
}));

import { PersonaSessionFilter } from "./PersonaSessionFilter";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (v: unknown, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const sw = () => host.querySelector<HTMLButtonElement>('button[role="switch"]');
const emitEvent = (type: string, msg: Record<string, unknown>) => {
  act(() => { hubEvents.get(type)?.forEach((fn) => fn(msg)); });
};

beforeEach(() => {
  hubEvents.clear();
  helloListeners.clear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("PersonaSessionFilter", () => {
  it("reads and writes per computer and only refreshes on events for this computer", async () => {
    const state: Record<string, { on: boolean; source: "machine" | "default" }> = {
      mac: { on: false, source: "default" },
      studio: { on: true, source: "machine" },
    };
    const calls: string[] = [];
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      calls.push(`${method} ${url}`);
      const m = /^\/api\/v1\/machines\/([^/?]+)\/persona-session-filter$/.exec(url);
      if (!m) return Promise.resolve(json({ error: "not found" }, 404));
      const id = decodeURIComponent(m[1]!);
      if (method === "PUT") {
        const body = JSON.parse(String(init?.body)) as { on: boolean };
        state[id] = { on: body.on, source: "machine" };
      }
      return Promise.resolve(json(state[id]));
    }));

    act(() => root.render(<PersonaSessionFilter machineID="mac" />));
    await flush();

    expect(sw()?.getAttribute("aria-checked")).toBe("false");
    expect(host.textContent).toContain("仅对这台电脑生效");
    expect(host.textContent).not.toContain("适用于此 Persona 服务器上的所有电脑");

    // Toggle on: writes only mac's endpoint and leaves studio alone.
    act(() => sw()!.click());
    await flush();
    expect(calls).toContain("PUT /api/v1/machines/mac/persona-session-filter");
    expect(state.mac).toEqual({ on: true, source: "machine" });
    expect(sw()?.getAttribute("aria-checked")).toBe("true");

    // Event for another computer must not trigger a reload.
    const beforeOther = calls.length;
    emitEvent("persona_session_filter", { type: "persona_session_filter", machine_id: "studio" });
    await flush();
    expect(calls.length).toBe(beforeOther);

    // Event for this computer triggers a reload with the updated value.
    state.mac = { on: false, source: "machine" };
    emitEvent("persona_session_filter", { type: "persona_session_filter", machine_id: "mac" });
    await flush();
    expect(calls.length).toBeGreaterThan(beforeOther);
    expect(sw()?.getAttribute("aria-checked")).toBe("false");

    // Switching machineID prop loads the other computer cleanly.
    act(() => root.render(<PersonaSessionFilter machineID="studio" />));
    await flush();
    expect(sw()?.getAttribute("aria-checked")).toBe("true");
  });

  it("reverts when saving fails", async () => {
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/v1/machines/mac/persona-session-filter") {
        if (init?.method === "PUT") return Promise.resolve(json({ error: "denied" }, 403));
        return Promise.resolve(json({ on: false, source: "default" }));
      }
      return Promise.resolve(json({ error: "not found" }, 404));
    }));

    act(() => root.render(<PersonaSessionFilter machineID="mac" />));
    await flush();
    expect(sw()?.getAttribute("aria-checked")).toBe("false");

    act(() => sw()!.click());
    await flush();
    expect(sw()?.getAttribute("aria-checked")).toBe("false");
    expect(sw()?.disabled).toBe(false);
  });

  it.each([404, 405])("falls back to the legacy hub-wide route on %d and preserves hub-wide copy", async (missingStatus) => {
    let legacy = { on: false, configured: false };
    const puts: string[] = [];
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url === "/api/v1/machines/mac/persona-session-filter") {
        return Promise.resolve(json({ error: "missing" }, missingStatus));
      }
      if (url === "/api/v1/machines/persona-session-filter") {
        if (init?.method === "PUT") {
          const body = JSON.parse(String(init.body)) as { on: boolean };
          puts.push(url);
          legacy = { on: body.on, configured: true };
        }
        return Promise.resolve(json(legacy));
      }
      return Promise.resolve(json({ error: "not found" }, 404));
    }));

    act(() => root.render(<PersonaSessionFilter machineID="mac" />));
    await flush();

    expect(sw()?.getAttribute("aria-checked")).toBe("false");
    expect(host.textContent).toContain("适用于此 Persona 服务器上的所有电脑");
    expect(host.textContent).toContain("首次更改后，此开关会覆盖各机器的配置文件默认值");

    act(() => sw()!.click());
    await flush();
    expect(puts).toEqual(["/api/v1/machines/persona-session-filter"]);
    expect(sw()?.getAttribute("aria-checked")).toBe("true");
    expect(host.textContent).toContain("适用于此 Persona 服务器上的所有电脑");
    expect(host.textContent).not.toContain("首次更改后，此开关会覆盖各机器的配置文件默认值");
  });

  it("hides the switch when neither per-computer nor legacy route exists", async () => {
    vi.stubGlobal("fetch", vi.fn(() => Promise.resolve(json({ error: "not found" }, 404))));

    act(() => root.render(<PersonaSessionFilter machineID="mac" />));
    await flush();
    expect(sw()).toBeNull();
    expect(host.textContent).toBe("");
  });

  it("refreshes on legacy manager-wide events only for this computer's manager", async () => {
    let on = false;
    const gets: string[] = [];
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const url = String(input);
      gets.push(url);
      if (url === "/api/v1/machines/remote/persona-session-filter") {
        return Promise.resolve(json({ on, source: "default" }));
      }
      return Promise.resolve(json({ error: "not found" }, 404));
    }));

    act(() => root.render(<PersonaSessionFilter machineID="remote" manager="mgr-b" />));
    await flush();
    expect(sw()?.getAttribute("aria-checked")).toBe("false");
    const initialGets = gets.length;

    // Default manager event (no manager field) should not refresh a mgr-b computer.
    emitEvent("persona_session_filter", { type: "persona_session_filter" });
    await flush();
    expect(gets.length).toBe(initialGets);

    // Matching manager event refreshes it.
    on = true;
    emitEvent("persona_session_filter", { type: "persona_session_filter", manager: "mgr-b" });
    await flush();
    expect(gets.length).toBeGreaterThan(initialGets);
    expect(sw()?.getAttribute("aria-checked")).toBe("true");
  });
});
