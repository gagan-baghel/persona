// @vitest-environment jsdom
// The pinned Agents a press away (2026-12-02): nothing pinned draws nothing; otherwise "Pinned N" (with the attention
// dot while one needs you) opens a menu of them in pin order, and choosing one opens its chat.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { AgentPins } from "../../lib/pins";
import { sidebarScrollHeld } from "../../lib/sidebar-api";
import type { Session } from "../../lib/types";

const state = vi.hoisted(() => ({ sessions: [] as Session[], pins: { spaces: [], sessions: [] } as AgentPins, navigate: vi.fn() }));
vi.mock("../../lib/sessions", () => ({ useAgentSessions: () => state.sessions, useFullAgentSessions: vi.fn() }));
vi.mock("../../lib/store", async (orig) => ({ ...(await orig<typeof import("../../lib/store")>()), useStore: (pick: (s: { pins: AgentPins }) => unknown) => pick({ pins: state.pins }) }));
vi.mock("../../lib/router", async (orig) => ({ ...(await orig<typeof import("../../lib/router")>()), navigate: state.navigate }));
const { default: PinnedQuickChip } = await import("./PinnedQuickChip");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const agent = (id: string, title: string, s: Partial<Session> = {}): Session => ({ machine_id: "studio", session_id: id, title, cwd: "/work", status: "idle", state: "idle", updated_at: "2026-12-02T09:00:00Z", ...s });
let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  state.navigate.mockClear();
  state.sessions = [agent("a", "Fix the login page"), agent("b", "Write the release notes", { status: "blocked", state: "needs_you" }), agent("c", "Not pinned")];
  state.pins = { spaces: [], sessions: ["studio/b", "studio/a"] };
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const chip = () => host.querySelector<HTMLButtonElement>("[data-pinned-quick]");

describe("PinnedQuickChip", () => {
  it("draws nothing without a pinned Agent", () => {
    state.pins = { spaces: [], sessions: [] };
    const onNavigate = vi.fn();
    act(() => root.render(<PinnedQuickChip onNavigate={onNavigate} />));
    expect(chip()).toBeNull();
  });

  it("says how many are pinned, marks one that needs you, and opens them in pin order", () => {
    const onNavigate = vi.fn();
    act(() => root.render(<PinnedQuickChip onNavigate={onNavigate} />));
    expect(chip()!.getAttribute("aria-label")).toBe(`${t("sidebar.pinned_section")} 2`);
    expect(chip()!.querySelector("[data-pinned-quick-needs]")).not.toBeNull();
    act(() => chip()!.click());
    const rows = [...document.querySelectorAll('[role="menu"] [role="menuitem"]')];
    expect(rows.map((r) => r.textContent)).toEqual([expect.stringContaining("Write the release notes"), expect.stringContaining("Fix the login page")]);
    act(() => (rows[1] as HTMLElement).click());
    expect(state.navigate).toHaveBeenCalledWith({ name: "session", mid: "studio", sid: "a" });
    expect(onNavigate).toHaveBeenCalledOnce();
    // the list keeps its scroll for this move (no jump up to the Pinned group); another row's move still follows
    expect(sidebarScrollHeld("s:studio/a")).toBe(true);
    expect(sidebarScrollHeld("s:studio/b")).toBe(false);
    expect(sidebarScrollHeld("s:studio/a", Date.now() + 5000)).toBe(false);
  });

  it("marks the one on screen in the sidebar's current-row shade", () => {
    history.replaceState(null, "", "/s/studio/a");
    act(() => root.render(<PinnedQuickChip />));
    act(() => chip()!.click());
    const rows = [...document.querySelectorAll<HTMLElement>('[role="menu"] [role="menuitem"]')];
    expect(rows.map((r) => r.getAttribute("aria-current"))).toEqual([null, "page"]);
    expect(rows[1].className).toContain("bg-hover-2");
    history.replaceState(null, "", "/");
  });

  // #22669: the store's rows are the paged list's, newest first; a pinned Agent quiet for a while is not among them, so
  // the block hands over the complete list, read first, and every pin is in the menu
  it("lists a pin the paged rows lack from the complete list it is given", () => {
    state.pins = { spaces: [], sessions: ["studio/old", "studio/b", "studio/a"] };
    const complete = [agent("old", "Quiet since yesterday", { status: "offline", state: "idle" }), agent("a", "Fix the login page")];
    act(() => root.render(<PinnedQuickChip sessions={complete} />));
    expect(chip()!.getAttribute("aria-label")).toBe(`${t("sidebar.pinned_section")} 3`);
    act(() => chip()!.click());
    const rows = [...document.querySelectorAll('[role="menu"] [role="menuitem"]')];
    expect(rows.map((r) => r.textContent)).toEqual([expect.stringContaining("Quiet since yesterday"), expect.stringContaining("Write the release notes"), expect.stringContaining("Fix the login page")]);
  });

  it("has no attention dot when none needs you", () => {
    state.sessions = state.sessions.map((s) => ({ ...s, status: "idle", state: "idle" }));
    act(() => root.render(<PinnedQuickChip />));
    expect(chip()!.querySelector("[data-pinned-quick-needs]")).toBeNull();
  });
});
