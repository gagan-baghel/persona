// @vitest-environment jsdom
// End-to-end sidebar locate tests covering:
// - revealSidebarRow sticky-heading clearance & zero-wobble when already visible
// - unfolding only the target's ancestor groups (classic Sidebar & experimental SidebarDerived)
// - one-click unfold from collapsed rail via revealSidebar
// - identical titles on different machines matching strictly by machine_id + session_id
// - BotMux filter-hidden toast while preserving filter config and scroll position
// - rapid repeat clicks & conversation switch cancellation
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.IntersectionObserver ??= class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } } as unknown as typeof IntersectionObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

import { initI18n } from "../i18n";
import { writeSidebarDerivedNav } from "../lib/labs";
import { getLayout, revealSidebar, setSidebarCollapsed } from "../lib/layout";
import { clearSidebarLocate, locateInSidebar, setAgentGrouping } from "../lib/sidebar-api";
import { revealSidebarRow } from "../lib/sidebar-locate";
import { getState, refreshAssistant, reset, upsertSession } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Toasts } from "../ui/atoms";
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

async function flush(rounds = 6) {
  for (let i = 0; i < rounds; i++) {
    await act(async () => {
      await vi.dynamicImportSettled();
      await new Promise((r) => setTimeout(r, 0));
    });
  }
}

describe("revealSidebarRow geometry", () => {
  let box: HTMLDivElement;

  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
  });

  afterEach(() => {
    box.remove();
  });

  it("does not scroll when the row is already fully visible below sticky group headings", () => {
    box.style.overflowY = "auto";
    box.scrollTop = 120;
    const group = document.createElement("div");
    group.setAttribute("data-sidebar-group", "");
    const heading = document.createElement("div");
    heading.setAttribute("data-sidebar-group-heading", "");
    const row = document.createElement("a");
    group.append(heading, row);
    box.append(group);

    vi.spyOn(box, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 280, 500));
    vi.spyOn(heading, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 280, 32));
    vi.spyOn(row, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 80, 280, 30));

    expect(revealSidebarRow(row)).toBe("visible");
    expect(box.scrollTop).toBe(120);
  });

  it("scrolls when obscured by a sticky heading and avoids placing the row underneath it", () => {
    box.style.overflowY = "auto";
    box.scrollTop = 300;
    const group = document.createElement("div");
    group.setAttribute("data-sidebar-group", "");
    const heading = document.createElement("div");
    heading.setAttribute("data-sidebar-group-heading", "");
    const row = document.createElement("a");
    group.append(heading, row);
    box.append(group);

    vi.spyOn(box, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 280, 400));
    vi.spyOn(heading, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 280, 40));
    // Row top (20) is behind the sticky heading (bottom 40).
    vi.spyOn(row, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 20, 280, 32));

    expect(revealSidebarRow(row)).toBe("scrolled");
    // Visible band is [40, 400], center = 220; row center = 36 -> delta = 36 - 220 = -184 -> scrollTop = 116.
    expect(box.scrollTop).toBe(116);
  });

  it("returns clipped while inside an inert or 0px Collapse container", () => {
    box.style.overflowY = "auto";
    const collapse = document.createElement("div");
    collapse.style.overflowY = "clip";
    const row = document.createElement("a");
    collapse.append(row);
    box.append(collapse);

    vi.spyOn(collapse, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 280, 0));
    expect(revealSidebarRow(row)).toBe("clipped");
  });
});

describe("Sidebar locate current conversation", () => {
  let host: HTMLDivElement;
  let root: Root;

  const machineA: Machine = { id: "m1", name: "Mac Studio", online: true };
  const machineB: Machine = { id: "m2", name: "Linux Box", online: true };
  const mainConv: Session = {
    machine_id: "m1",
    manager: "assistant",
    session_id: "c-main",
    title: "Persona",
    assistant: true,
    cwd: "",
    status: "idle",
    state: "idle",
    updated_at: "2026-12-09T09:00:00Z",
  };
  const sessionA: Session = {
    machine_id: "m1",
    session_id: "s-a",
    title: "General Greeting",
    cwd: "/code/alpha",
    space_name: "alpha",
    status: "idle",
    state: "idle",
    updated_at: "2026-12-09T09:01:00Z",
  };
  const sessionB: Session = {
    machine_id: "m2",
    session_id: "s-b",
    title: "General Greeting",
    cwd: "/code/beta",
    space_name: "beta",
    status: "working",
    state: "working",
    updated_at: "2026-12-09T09:02:00Z",
  };
  const botmuxSession: Session = {
    machine_id: "m1",
    session_id: "s-bot",
    title: "Lark Bot Task",
    cwd: "/code/alpha",
    space_name: "alpha",
    pane_id: "botmux:oc_123",
    status: "idle",
    state: "idle",
    updated_at: "2026-12-09T09:03:00Z",
  };

  beforeEach(async () => {
    await initI18n("zh-Hans");
    localStorage.clear();
    sessionStorage.clear();
    clearSidebarLocate();
    writeSidebarDerivedNav(false);
    setSidebarCollapsed(false);
    reset();

    const sessions = [sessionA, sessionB, botmuxSession];
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) => {
        const path = new URL(url, "http://x").pathname;
        const body = path === "/api/v1/assistant"
          ? { machine_id: "m1", main: "c-main", name: "Assistant", conversations: [mainConv] }
          : path === "/api/v1/machines"
            ? { machines: [machineA, machineB] }
            : path === "/api/v1/sessions"
              ? { sessions }
              : {};
        return Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
      }),
    );

    Object.assign(getState(), {
      loaded: true,
      machines: [machineA, machineB],
      sessions: { m1: [mainConv, sessionA, botmuxSession], m2: [sessionB] },
    });
    upsertSession(mainConv);
    upsertSession(sessionA);
    upsertSession(sessionB);
    upsertSession(botmuxSession);

    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    clearSidebarLocate();
    writeSidebarDerivedNav(false);
    setSidebarCollapsed(false);
    vi.unstubAllGlobals();
    localStorage.clear();
    sessionStorage.clear();
    reset();
  });

  it("unfolds only the target machine group after manual collapse and matches identical titles by machineId+sessionId", async () => {
    await refreshAssistant();
    setAgentGrouping("machine");

    await act(async () => {
      root.render(
        <>
          <Sidebar route={{ name: "session", mid: "m1", sid: "s-a" }} onSearch={() => {}} onNewAgent={() => {}} />
          <Toasts />
        </>,
      );
    });
    await flush();

    // Manually fold both Mac Studio (holds active s-a) and Linux Box.
    const headingButtons = () => [...host.querySelectorAll<HTMLButtonElement>("[data-sidebar-group-heading] button[aria-expanded]")];
    const macHeading = headingButtons().find((b) => b.textContent?.includes("Mac Studio"));
    const linuxHeading = headingButtons().find((b) => b.textContent?.includes("Linux Box"));
    expect(macHeading).toBeDefined();
    expect(linuxHeading).toBeDefined();

    if (macHeading!.getAttribute("aria-expanded") === "true") act(() => macHeading!.click());
    if (linuxHeading!.getAttribute("aria-expanded") === "true") act(() => linuxHeading!.click());
    await flush();
    expect(macHeading!.getAttribute("aria-expanded")).toBe("false");
    expect(linuxHeading!.getAttribute("aria-expanded")).toBe("false");

    // Trigger explicit locate for m1/s-a (same active route, session id unchanged!).
    act(() => {
      locateInSidebar({ key: "s:m1/s-a", session: { machineId: "m1", sessionId: "s-a" } });
    });
    await flush();

    // Only Mac Studio opens; Linux Box stays folded!
    const macAfter = headingButtons().find((b) => b.textContent?.includes("Mac Studio"));
    const linuxAfter = headingButtons().find((b) => b.textContent?.includes("Linux Box"));
    expect(macAfter?.getAttribute("aria-expanded")).toBe("true");
    expect(linuxAfter?.getAttribute("aria-expanded")).toBe("false");
    expect(host.querySelector('a[href="/s/m1/s-a"]')).not.toBeNull();
  });

  it("shows filter-hidden toast and preserves BotMux hide rule without unfolding or scrolling", async () => {
    await refreshAssistant();
    setAgentGrouping("machine");

    await act(async () => {
      root.render(
        <>
          <Sidebar route={{ name: "session", mid: "m1", sid: "s-bot" }} onSearch={() => {}} onNewAgent={() => {}} />
          <Toasts />
        </>,
      );
    });
    await flush();

    const scroller = host.querySelector<HTMLElement>("[data-sidebar-scroller]")!;
    scroller.scrollTop = 180;

    act(() => {
      locateInSidebar({ key: "s:m1/s-bot", session: { machineId: "m1", sessionId: "s-bot" } });
    });
    await flush();

    expect(scroller.scrollTop).toBe(180);
    expect(host.querySelector('a[href="/s/m1/s-bot"]')).toBeNull();
    expect(document.body.textContent).toContain("当前对话已被侧栏筛选隐藏");
  });

  it("switches to the local tab and unfolds target in experimental SidebarDerived, while still respecting BotMux hide", async () => {
    await refreshAssistant();
    writeSidebarDerivedNav(true);
    localStorage.setItem("persona.sidebarPrimaryTab", "chats");
    setAgentGrouping("machine");

    await act(async () => {
      root.render(
        <>
          <Sidebar route={{ name: "session", mid: "m2", sid: "s-b" }} onSearch={() => {}} onNewAgent={() => {}} />
          <Toasts />
        </>,
      );
    });
    await flush();

    expect(host.querySelector('[data-primary-tab="chats"]')?.getAttribute("aria-checked")).toBe("true");

    act(() => {
      locateInSidebar({ key: "s:m2/s-b", session: { machineId: "m2", sessionId: "s-b" } });
    });
    await flush(10);

    expect(host.querySelector('[data-primary-tab="local"]')?.getAttribute("aria-checked")).toBe("true");
    expect(host.querySelector('a[href="/s/m2/s-b"]')).not.toBeNull();

    // Locate the BotMux-hidden conversation: stays on current filter & shows toast without exposing the hidden row.
    act(() => {
      locateInSidebar({ key: "s:m1/s-bot", session: { machineId: "m1", sessionId: "s-bot" } });
    });
    await flush();

    expect(host.querySelector('a[href="/s/m1/s-bot"]')).toBeNull();
    expect(document.body.textContent).toContain("当前对话已被侧栏筛选隐藏");
  });

  it("reveals collapsed sidebar layout in one call and collapses rapid duplicate locate clicks", () => {
    setSidebarCollapsed(true);
    expect(getLayout().sidebarCollapsed).toBe(true);
    revealSidebar();
    expect(getLayout().sidebarCollapsed).toBe(false);
    expect(getLayout().maximized).toBe(false);

    const r1 = locateInSidebar({ key: "s:m1/s-a", session: { machineId: "m1", sessionId: "s-a" } });
    const r2 = locateInSidebar({ key: "s:m1/s-a", session: { machineId: "m1", sessionId: "s-a" } });
    expect(r2.id).toBe(r1.id);
  });
});
