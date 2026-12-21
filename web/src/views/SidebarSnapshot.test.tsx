// @vitest-environment jsdom
// A reload draws the last Agents list this browser showed at once (local first, the owner's choice of 2026-12-01): it
// says it is the last list and from when, its ⋯ changes nothing while the hub has not answered, and the hub's list
// replaces it for good.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { t } from "../i18n";
import { keepAgentsSnapshot, resetAgentsSnapshot } from "../lib/agents-snapshot";
import { shortTime } from "../lib/format";
import { refresh, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const mac: Machine = { id: "mac", name: "MacBook", online: true };
// at work, so its space is listed open (an idle one folds under Idle spaces)
const agent = (id: string, title: string): Session => ({ machine_id: "mac", session_id: id, title, cwd: "/src/app", status: "working", state: "working", updated_at: "2026-12-01T09:00:00Z", space_id: "w1", space_name: "app", slot_id: `w1:${id}`, slot_index: 0 });

let host: HTMLDivElement;
let root: Root;
let answer: ((path: string) => unknown) | null = null;
const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const agentsBlock = () => host.querySelector<HTMLElement>("[data-sidebar-agents]")!;

beforeEach(() => {
  localStorage.clear();
  localStorage.setItem("persona.token", "token");
  localStorage.setItem("persona.agentGrouping", "machine");
  resetAgentsSnapshot();
  keepAgentsSnapshot([mac], [agent("old", "Last time's agent")], Date.parse("2026-12-01T09:30:00Z"));
  window.dispatchEvent(new Event("pagehide"));
  resetAgentsSnapshot(); // a new page: it reads what the last one kept
  answer = null;
  // the hub does not answer until a test says what it says
  vi.stubGlobal("fetch", vi.fn((url: string) => {
    const path = new URL(url, "http://hub.example.com").pathname;
    if (!answer) return new Promise<Response>(() => {});
    return Promise.resolve(new Response(JSON.stringify(answer(path) ?? {}), { headers: { "Content-Type": "application/json" } }));
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetAgentsSnapshot();
  vi.unstubAllGlobals();
});

describe("the last Agents list on a reload", () => {
  it("is drawn before the hub answers, marked as the last list, and changes nothing", async () => {
    act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
    await flush();
    expect(agentsBlock().textContent).toContain("Last time's agent");
    expect(agentsBlock().textContent).not.toContain(t("sidebar.loading"));
    const note = agentsBlock().querySelector("[data-agents-snapshot]");
    expect(note?.getAttribute("data-agents-snapshot")).toBe("loading");
    expect(note?.textContent).toBe(t("sidebar.snapshot_loading", { time: shortTime("2026-12-01T09:30:00.000Z") }));
    // nothing starts here: no New Agent, and an Agent's ⋯ only says it waits for the hub
    expect(agentsBlock().querySelector(`button[aria-label="${t("sidebar.new_agent")}"]`)).toBeNull();
    const more = agentsBlock().querySelector<HTMLButtonElement>(`button[aria-label="${t("sidebar.agent_actions")}"]`)!;
    await act(async () => more.click());
    const items = [...document.querySelectorAll('[role="menuitem"]')];
    expect(items.map((el) => el.textContent)).toEqual([t("sidebar.snapshot_menu")]);
    expect((items[0] as HTMLButtonElement).disabled).toBe(true);
  });

  it("gives way to the hub's list for good once it answers", async () => {
    act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
    await flush();
    expect(agentsBlock().textContent).toContain("Last time's agent");

    answer = (path) => (path.endsWith("/sessions") ? { sessions: [agent("new", "Fresh agent")] } : path.endsWith("/machines") ? { machines: [mac] } : {});
    await act(async () => { await refresh(); });
    await flush();
    expect(agentsBlock().querySelector("[data-agents-snapshot]")).toBeNull();
    expect(agentsBlock().textContent).toContain("Fresh agent");
    expect(agentsBlock().textContent).not.toContain("Last time's agent");
  });
});
