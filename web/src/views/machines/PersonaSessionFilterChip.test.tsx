// @vitest-environment jsdom
// G20: the Work tab's Persona-only filter chip shows the filter state, the hidden-session count from the machine
// route, and a one-click off that writes the same route; it stays useful without a count (older node).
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

import { PersonaSessionFilterChip } from "./PersonaSessionFilterChip";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (v: unknown, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "Content-Type": "application/json" } });

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const chip = () => host.querySelector<HTMLElement>('[data-testid="persona-filter-chip"]');
const offButton = () => host.querySelector<HTMLButtonElement>('[data-testid="persona-filter-chip-off"]');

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

describe("PersonaSessionFilterChip", () => {
  it("shows the label and hidden count while the filter is on, and turns it off in one click", async () => {
    const state: Record<string, unknown> = { on: true, source: "machine", hidden_count: 3, total_count: 7 };
    const calls: string[] = [];
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      calls.push(`${method} ${url}`);
      if (url === "/api/v1/machines/mac/persona-session-filter") {
        if (method === "PUT") {
          const body = JSON.parse(String(init?.body)) as { on: boolean };
          state.on = body.on;
          if (!body.on) {
            delete state.hidden_count;
            delete state.total_count;
          }
          return Promise.resolve(json({ on: body.on, source: "machine" }));
        }
        return Promise.resolve(json(state));
      }
      return Promise.resolve(json({ error: "not found" }, 404));
    }));

    act(() => root.render(<PersonaSessionFilterChip machineID="mac" />));
    await flush();

    const el = chip();
    expect(el).not.toBeNull();
    expect(el?.textContent).toContain("仅显示 Persona 会话");
    expect(el?.textContent).toContain("3 个已隐藏");
    expect(offButton()?.getAttribute("aria-label")).toBe("关闭「仅显示 Persona 会话」筛选");

    act(() => offButton()!.click());
    await flush();

    expect(calls).toContain("PUT /api/v1/machines/mac/persona-session-filter");
    expect(chip()).toBeNull();
  });

  it("renders no chip when the filter is off", async () => {
    vi.stubGlobal("fetch", vi.fn(() =>
      Promise.resolve(json({ on: false, source: "machine" }))));
    act(() => root.render(<PersonaSessionFilterChip machineID="mac" />));
    await flush();
    expect(chip()).toBeNull();
  });

  it("shows the chip without a count when the node reports no accounting (older node)", async () => {
    vi.stubGlobal("fetch", vi.fn(() =>
      Promise.resolve(json({ on: true, source: "default" }))));
    act(() => root.render(<PersonaSessionFilterChip machineID="mac" />));
    await flush();
    const el = chip();
    expect(el).not.toBeNull();
    expect(el?.textContent).toContain("仅显示 Persona 会话");
    expect(el?.textContent).not.toContain("个已隐藏");
    expect(offButton()).not.toBeNull();
  });

  it("refreshes when the hub broadcasts this computer's filter change", async () => {
    let on = true;
    vi.stubGlobal("fetch", vi.fn(() =>
      Promise.resolve(json({ on, source: "machine", hidden_count: on ? 2 : 0, total_count: 2 }))));
    act(() => root.render(<PersonaSessionFilterChip machineID="mac" />));
    await flush();
    expect(chip()?.textContent).toContain("2 个已隐藏");

    on = false;
    act(() => { hubEvents.get("persona_session_filter")?.forEach((fn) =>
      fn({ type: "persona_session_filter", machine_id: "mac" })); });
    await flush();
    expect(chip()).toBeNull();
  });

  // Finding 2 (web side): the first GET can race the server's delayed count refresh and omit the count; the second
  // machine-scoped broadcast after that refresh makes the open chip refetch and show the count.
  it("shows the count after a delayed refresh broadcast when the first GET omitted it", async () => {
    let countsReady = false;
    vi.stubGlobal("fetch", vi.fn(() =>
      Promise.resolve(json(countsReady
        ? { on: true, source: "machine", hidden_count: 3, total_count: 7 }
        : { on: true, source: "machine" }))));
    act(() => root.render(<PersonaSessionFilterChip machineID="mac" />));
    await flush();
    expect(chip()).not.toBeNull();
    expect(chip()?.textContent).not.toContain("个已隐藏");

    countsReady = true;
    act(() => { hubEvents.get("persona_session_filter")?.forEach((fn) =>
      fn({ type: "persona_session_filter", machine_id: "mac" })); });
    await flush();
    expect(chip()?.textContent).toContain("3 个已隐藏");
  });

  // Finding 3: while the chip stays mounted, a session-list change hint triggers a debounced refetch and the count
  // updates to the new inventory value (the bounded poll/focus/visibility triggers use the same refresh path).
  it("updates the count after a session-list change triggers a refetch", async () => {
    let hidden = 3;
    vi.stubGlobal("fetch", vi.fn(() =>
      Promise.resolve(json({ on: true, source: "machine", hidden_count: hidden, total_count: 7 }))));
    act(() => root.render(<PersonaSessionFilterChip machineID="mac" />));
    await flush();
    expect(chip()?.textContent).toContain("3 个已隐藏");

    hidden = 5;
    act(() => { hubEvents.get("sessions_list")?.forEach((fn) => fn({ type: "sessions_list" })); });
    // The session-event refresh is debounced (500 ms); let the timer and the refetch settle.
    await act(async () => { await new Promise((r) => setTimeout(r, 750)); });
    await flush();
    expect(chip()?.textContent).toContain("5 个已隐藏");
  });
});
