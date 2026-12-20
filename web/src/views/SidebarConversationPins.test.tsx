// @vitest-environment jsdom
// End-to-end sidebar integration for decoupled Directions & Pinned sections (#31269):
// - Dual-section rendering (Directions only, Pinned only, both) under `core/navigation.conversation-pinned-section`
// - Active pinned chat past Recent cap does not duplicate under Recent (`activeInPins`)
// - Expanded direction suppresses filed sessions already shown in Pinned while keeping tasks visible
// - Real-time `assistant_settings` WS broadcast without `sidebar` refreshes pins across clients
// - Neutral `waiting` direction tone (#31257) stays distinct from `needs_you`
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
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

import { initI18n, t } from "../i18n";
import { resetConversationPinMutations } from "../lib/assistant-conversation-pin-actions";
import { resetDirectionNames } from "../lib/direction-names";
import { resetManagerChoice } from "../lib/manager-choice";
import { resetSidebarRowDisplay, setSidebarRowDisplayOption } from "../lib/sidebar-display";
import { connect, flushPushes, refresh, reset } from "../lib/store";
import type { ConversationPin, Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const at = (minutesAgo: number) => new Date(Date.UTC(2026, 11, 10, 12, 0) - minutesAgo * 60_000).toISOString();

const chat = (id: string, minutesAgo: number, extra: Partial<Session> = {}): Session =>
  ({
    machine_id: "hub",
    session_id: id,
    title: `Chat ${id}`,
    cwd: "/persona",
    status: "idle",
    state: "idle",
    assistant: true,
    origin: "user",
    updated_at: at(minutesAgo),
    ...extra,
  }) as Session;

class FakeSocket {
  static last: FakeSocket | null = null;
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  constructor() { FakeSocket.last = this; }
  send() {}
  close() { this.readyState = 3; }
}

const json = (body: unknown) =>
  Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));

let host: HTMLDivElement;
let root: Root;
let leaders: string[];
let pinnedConversations: ConversationPin[];
let pinsSupported: boolean;
let pinsOrthogonal: boolean;
let conversations: Session[];
let directionTree: { directions: unknown[] };

const flush = async () => {
  await act(async () => { await vi.dynamicImportSettled(); });
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

const personaRowHrefs = () =>
  [...host.querySelectorAll<HTMLAnchorElement>('[data-sidebar-root] a[href^="/persona/"]')]
    .map((a) => a.getAttribute("href")!)
    .filter((href) => href !== "/persona/new");

const pinnedContainer = () =>
  host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.conversation-pinned-section"]');

beforeEach(async () => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  resetDirectionNames();
  resetManagerChoice();
  resetConversationPinMutations();
  await initI18n("en");

  leaders = [];
  pinnedConversations = [];
  pinsSupported = true;
  pinsOrthogonal = false;
  conversations = [
    chat("main", 0),
    chat("dir-1", 30, { title: "Release Direction" }),
    chat("pin-old", 900, { title: "Pinned Travel Notes" }),
    chat("pin-filed", 800, { title: "Pinned Filed Chat" }),
    ...Array.from({ length: 6 }, (_, i) => chat(`r${i + 1}`, 1 + i)),
  ];
  directionTree = { directions: [] };

  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      if (path === "/api/v1/assistant") {
        return json({
          machine_id: "hub",
          online: true,
          main: "main",
          leaders,
          pinned_conversations: pinnedConversations,
          conversation_pins_supported: pinsSupported,
          conversation_pins_orthogonal: pinsOrthogonal,
          conversations,
        });
      }
      if (path === "/api/v1/assistant/directions/tree") return json(directionTree);
      if (path === "/api/v1/sessions") return json({ sessions: conversations });
      if (path === "/api/v1/machines") return json({ machines: [{ id: "hub", name: "Hub", online: true }] });
      return json({});
    }),
  );

  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetDirectionNames();
  resetManagerChoice();
  resetConversationPinMutations();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

async function renderSidebar(route: Parameters<typeof Sidebar>[0]["route"] = { name: "home" }) {
  await act(async () => { await refresh(); });
  act(() => root.render(<Sidebar route={route} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
}

describe("Sidebar decoupled Directions & Pinned sections (#31269)", () => {
  it("renders Pinned-only when there are no directions, and omits the empty Directions subsection", async () => {
    leaders = [];
    pinnedConversations = [{ conversation_id: "pin-old", machine_id: "hub" }];
    await renderSidebar();

    const box = pinnedContainer();
    expect(box).not.toBeNull();
    expect(box!.querySelector("[data-pinned-conversations]")).not.toBeNull();
    expect(box!.textContent).toContain(t("sidebar.pinned_section"));
    expect(box!.textContent).not.toContain(t("sidebar.directions"));
    expect(box!.querySelector('a[href="/persona/pin-old"]')).not.toBeNull();
    // Pinned row appears once across the entire sidebar.
    expect(personaRowHrefs().filter((h) => h === "/persona/pin-old")).toHaveLength(1);
  });

  it("renders Directions and Pinned as separate subsections and does not duplicate an active pinned chat into Recent", async () => {
    leaders = ["dir-1"];
    pinnedConversations = [{ conversation_id: "pin-old", machine_id: "hub" }];
    directionTree = {
      directions: [
        { id: "dir-1", name: "Release Direction", counts: { working: 0, needs_you: 0, stuck: 0, review: 0 }, running: false, tasks: [] },
      ],
    };
    // Active route is pin-old, which is much older than the 5 Recent chats.
    await renderSidebar({ name: "persona", sid: "pin-old" });

    const box = pinnedContainer()!;
    expect(box.textContent).toContain(t("sidebar.directions"));
    expect(box.textContent).toContain(t("sidebar.pinned_section"));
    const dirIdx = box.textContent!.indexOf(t("sidebar.directions"));
    const pinIdx = box.textContent!.indexOf(t("sidebar.pinned_section"));
    expect(dirIdx).toBeGreaterThanOrEqual(0);
    expect(pinIdx).toBeGreaterThan(dirIdx);
    // Active pinned chat appears exactly once (in Pinned, not duplicated by activeOffWindow in Recent).
    expect(personaRowHrefs().filter((h) => h === "/persona/pin-old")).toHaveLength(1);
  });

  it("suppresses filed sessions already shown in Pinned when a direction expands, while keeping tasks visible", async () => {
    leaders = ["dir-1"];
    pinnedConversations = [{ conversation_id: "pin-filed", machine_id: "hub" }];
    localStorage.setItem("fold:direction:dir-1", "0");
    directionTree = {
      directions: [
        {
          id: "dir-1",
          name: "Release Direction",
          counts: { working: 0, needs_you: 0, stuck: 0, review: 0 },
          running: false,
          tasks: [{ id: "todo-1", title: "Verify rollout", state: "waiting", agents: [] }],
          sessions: [
            { machine_id: "hub", session_id: "pin-filed", title: "Pinned Filed Chat", assistant: true, state: "idle", updated_at: at(800) },
          ],
        },
      ],
    };

    await renderSidebar();

    // Task stays visible with neutral waiting tone (not needs_you), while filed session already in Pinned is not duplicated.
    expect(host.querySelector('a[href="/todos?id=todo-1"]')).not.toBeNull();
    expect(personaRowHrefs().filter((h) => h === "/persona/pin-filed")).toHaveLength(1);
  });

  it("refreshes pinned conversations on WS assistant_settings broadcast without sidebar payload", async () => {
    leaders = [];
    pinnedConversations = [];
    await renderSidebar();
    expect(pinnedContainer()).toBeNull();

    // Simulate another client pinning `pin-old` and the hub broadcasting `assistant_settings` without `sidebar`.
    pinnedConversations = [{ conversation_id: "pin-old", machine_id: "hub" }];
    act(() => {
      connect();
      FakeSocket.last!.readyState = 1;
      FakeSocket.last!.onopen?.();
      FakeSocket.last!.onmessage?.({
        data: JSON.stringify({ type: "assistant_settings", manager: "assistant" }),
      });
      flushPushes();
    });
    await flush();

    await vi.waitFor(() => {
      expect(pinnedContainer()?.querySelector('a[href="/persona/pin-old"]')).not.toBeNull();
    });
  });

  it("renders unified 2-section Pinned + Recent with direction indicators and disclosure trees in both sections when orthogonal (#32533)", async () => {
    pinsOrthogonal = true;
    leaders = ["dir-1", "dir-unpinned"];
    conversations = [
      chat("main", 0),
      chat("dir-1", 30, { title: "Release Direction" }),
      chat("dir-unpinned", 2, { title: "Design System Direction" }),
      chat("pin-old", 900, { title: "Pinned Travel Notes" }),
      chat("r1", 1, { title: "Quick Question" }),
    ];
    pinnedConversations = [
      { conversation_id: "dir-1", machine_id: "hub" },
      { conversation_id: "pin-old", machine_id: "hub" },
    ];
    localStorage.setItem("fold:direction:dir-1", "0");
    localStorage.setItem("fold:direction:dir-unpinned", "0");
    directionTree = {
      directions: [
        {
          id: "dir-1",
          name: "Release Direction",
          counts: { working: 1, needs_you: 0, stuck: 0, review: 0 },
          running: true,
          tasks: [{ id: "todo-pinned", title: "Cut release tag", state: "working", agents: [] }],
          sessions: [],
        },
        {
          id: "dir-unpinned",
          name: "Design System Direction",
          counts: { working: 0, needs_you: 0, stuck: 0, review: 0 },
          running: false,
          tasks: [{ id: "todo-recent", title: "Audit sidebar contrast", state: "waiting", agents: [] }],
          sessions: [],
        },
      ],
    };

    await renderSidebar();

    const box = pinnedContainer()!;
    expect(box).not.toBeNull();
    // Single Pinned section (no standalone Directions heading).
    expect(box.textContent).toContain(t("sidebar.pinned_section"));
    expect(box.textContent).not.toContain(t("sidebar.directions"));
    expect(box.querySelector("[data-pinned-conversations]")).not.toBeNull();
    expect(box.querySelector("[data-directions-section]")).toBeNull();

    // Pinned contains both the pinned direction and the pinned ordinary chat.
    expect(box.querySelector('a[href="/persona/dir-1"]')).not.toBeNull();
    expect(box.querySelector('a[href="/persona/pin-old"]')).not.toBeNull();
    // Unpinned direction sits in Recent (not inside Pinned), still keeping its direction indicator and disclosure tree!
    expect(box.querySelector('a[href="/persona/dir-unpinned"]')).toBeNull();
    const recentSection = host.querySelector<HTMLElement>('[data-ui-placement="core/navigation.conversation-recent-section"]')!;
    expect(recentSection.querySelector('a[href="/persona/dir-unpinned"]')).not.toBeNull();

    // Direction badge is hidden by default (#33332), while expanded task trees stay visible.
    expect(box.querySelectorAll("[data-direction-indicator]")).toHaveLength(0);
    expect(recentSection.querySelectorAll("[data-direction-indicator]")).toHaveLength(0);
    expect(host.querySelector('a[href="/todos?id=todo-pinned"]')).not.toBeNull();
    expect(host.querySelector('a[href="/todos?id=todo-recent"]')).not.toBeNull();

    // Explicitly opting into directionBadge shows the indicator on both pinned and unpinned directions with narrow give-way.
    act(() => setSidebarRowDisplayOption("directionBadge", true));
    await flush();
    expect(box.querySelectorAll('[data-direction-indicator][data-ui-placement="core/navigation.conversation-row-direction-badge"]')).toHaveLength(1);
    expect(recentSection.querySelectorAll('[data-direction-indicator][data-ui-placement="core/navigation.conversation-row-direction-badge"]')).toHaveLength(1);
    expect(box.querySelector<HTMLElement>("[data-direction-indicator]")?.className).toContain("@max-[264px]:hidden");
    act(() => resetSidebarRowDisplay());
    await flush();

    // Every conversation renders at most once across the entire sidebar.
    expect(personaRowHrefs().filter((h) => h === "/persona/dir-1")).toHaveLength(1);
    expect(personaRowHrefs().filter((h) => h === "/persona/dir-unpinned")).toHaveLength(1);
    expect(personaRowHrefs().filter((h) => h === "/persona/pin-old")).toHaveLength(1);

    // Drag-and-drop reorder in mixed Pinned swaps pin-old before dir-1.
    const dragItems = [...box.querySelectorAll<HTMLElement>("[data-direction-drag-item]")];
    expect(dragItems.map((el) => el.getAttribute("data-direction-drag-item"))).toEqual(["dir-1", "pin-old"]);
    const pinOldHandle = box.querySelector<HTMLElement>('[data-direction-drag-handle="pin-old"]')!;
    const dirItem = dragItems[0];
    dirItem.getBoundingClientRect = () => DOMRect.fromRect({ x: 0, y: 0, width: 240, height: 32 });
    act(() => {
      pinOldHandle.dispatchEvent(new Event("dragstart", { bubbles: true, cancelable: true }));
    });
    act(() => {
      const over = new MouseEvent("dragover", { bubbles: true, cancelable: true, clientY: 4 });
      dirItem.dispatchEvent(over);
    });
    act(() => {
      const drop = new MouseEvent("drop", { bubbles: true, cancelable: true, clientY: 4 });
      dirItem.dispatchEvent(drop);
    });
    await flush();
    const reordered = [...box.querySelectorAll<HTMLElement>("[data-direction-drag-item]")].map((el) => el.getAttribute("data-direction-drag-item"));
    expect(reordered).toEqual(["pin-old", "dir-1"]);
  });
});
