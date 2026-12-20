// @vitest-environment jsdom
// By machine folds what has nothing going on as the phone's list does (iOS ChatsView agentRows / expandedIdle): a busy
// space's idle rows behind "N more idle", the quiet spaces under Idle spaces; either one opened or folded by hand stays
// so in this browser, across reloads (2026-12-02: it was for one visit only).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { seedAgentsDisplay } from "../lib/agents-display";
// jsdom has no matchMedia (the sidebar's modules read it when they load) and no ResizeObserver (its highlight)
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { t } from "../i18n";
import { resetAgentListFilters } from "../lib/agent-list-filters";
import { refresh, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  static all: FakeSocket[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  constructor() {
    FakeSocket.all.push(this);
  }
  send() {}
  close() {
    this.readyState = 3;
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  push(msg: Record<string, unknown>) {
    this.onmessage?.({ data: JSON.stringify(msg) });
  }
}

const mac: Machine = { id: "mac", name: "工作电脑", online: true };
let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  await act(async () => { await vi.dynamicImportSettled(); });
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
const render = async () => {
  act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
};

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  // Settings › Agents: the Filter is on for these tests (it is off until the hub says so)
  seedAgentsDisplay({ show_botmux: true, configured: true, show_filter: true });
  resetAgentListFilters();
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetAgentListFilters();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("按机器 folds what has nothing going on", () => {
  it("keeps a busy space's idle rows and the quiet spaces behind one line, and remembers opening them in this browser", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    const placed = (id: string, space: string, state: "working" | "idle", slot: number): Session => ({
      machine_id: "mac", session_id: id, title: `title-${id}`, cwd: `/${space}`, status: state, state,
      updated_at: "2026-01-01T01:00:00Z", space_id: space, space_name: space, space_index: space === "alpha" ? 0 : 1,
      slot_id: `${space}-tab-${slot}`, slot_index: slot,
    });
    const sessions = [placed("a1", "alpha", "working", 0), placed("a2", "alpha", "idle", 1), placed("a3", "alpha", "idle", 2), placed("b1", "beta", "idle", 0)];
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      const path = new URL(url, "http://hub.example.com").pathname;
      const body = path.endsWith("/sessions") ? { sessions } : path.endsWith("/machines") ? { machines: [mac] } : {};
      return Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
    }));
    await refresh();
    await render();
    const block = () => host.querySelector<HTMLElement>("[data-sidebar-agents]")!;
    // each agent is its own tab here, so its row is the tab's link
    const row = (id: string) => [...block().querySelectorAll("a")].find((a) => a.textContent?.includes(`title-${id}`)) ?? null;
    const fold = () => block().querySelector<HTMLButtonElement>("[data-idle-fold]");
    const idleSpaces = () => [...block().querySelectorAll<HTMLButtonElement>("button[aria-expanded]")].find((b) => b.textContent?.includes(t("sidebar.idle_spaces", { count: 1 })));

    // the working agent shows; its space's two idle ones are one line naming them; beta, all idle, is under Idle spaces
    expect(row("a1")).not.toBeNull();
    expect(row("a2")).toBeNull();
    expect(row("a3")).toBeNull();
    expect(fold()?.textContent).toContain(t("sidebar.more_idle", { count: 2 }));
    expect(fold()?.textContent).toContain("title-a2");
    expect(row("b1")).toBeNull();
    expect(idleSpaces()?.getAttribute("aria-expanded")).toBe("false");

    await act(async () => fold()!.click());
    await act(async () => idleSpaces()!.click());
    await flush();
    expect(row("a2")).not.toBeNull();
    expect(row("a3")).not.toBeNull();
    expect(fold()?.textContent).toContain(t("sidebar.hide_idle", { count: 2 }));
    expect(row("b1")).not.toBeNull();
    // kept in this browser, so the next load opens them too; nothing goes to the hub
    const kept = () => Object.fromEntries(Object.keys(localStorage).filter((k) => k.startsWith("fold:idle:")).map((k) => [k, localStorage.getItem(k)]));
    expect(Object.values(kept())).toEqual(["1", "1"]);

    // drawn again in the same visit (another page and back), what was opened stays open
    act(() => root.unmount());
    root = createRoot(host);
    await render();
    expect(row("a2")).not.toBeNull();
    expect(row("b1")).not.toBeNull();

    await act(async () => fold()!.click());
    await flush();
    // they fold away with the sidebar's fold motion (no jump): out of reach at once, dropped once folded
    expect(row("a2")?.closest("[inert]")).toBeTruthy();
    expect(fold()?.textContent).toContain(t("sidebar.more_idle", { count: 2 }));
    expect(Object.values(kept()).sort()).toEqual(["0", "1"]); // folded again by hand: kept folded
  });
});
