// @vitest-environment jsdom
// The session overview as the right-hand workspace's first tab (#30419, step 6, the owner's D3; Settings › Labs):
// the side panel's Overview tab holds a place (views/shell/overlays/SidePanel.tsx OverviewSlot) and the Agent's chat draws its overview
// there, keeping the transcript and its jumps; nothing is drawn beside the chat. Off, the overview opens beside it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.IntersectionObserver ??= class { observe() {} unobserve() {} disconnect() {} takeRecords() { return []; } } as unknown as typeof IntersectionObserver;
  window.matchMedia = ((query: string) => ({
    matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});
vi.mock("../../lib/store", async (load) => ({
  ...(await load<typeof import("../../lib/store")>()),
  listenSession: () => () => {},
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }) }));

import { applyCompleteSessions, reset } from "../../lib/store";
import { closePanel, getPanel, openPanel, subscribePanel } from "../../lib/panel";
import type { Session } from "../../lib/types";
import { WORKSPACE_LAB_KEY } from "../../lib/labs";
import { initI18n } from "../../i18n";
import { ChatView } from "../shell/chat/ChatView";
import { SidePanel } from "../shell/overlays/SidePanel";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const agent = { machine_id: "mac", session_id: "s1", title: "Checks", cwd: "/code", agent: "codex", status: "idle", state: "idle" } as Session;
const settle = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};

let host: HTMLDivElement;
let root: Root;
beforeEach(async () => {
  await initI18n("en");
  localStorage.clear();
  history.replaceState(null, "", "/s/mac/s1");
  vi.stubGlobal("fetch", vi.fn((url: string) => Promise.resolve(new Response(JSON.stringify(String(url).includes("/items") ? { items: [], to_seq: 0 } : {}), { status: 200, headers: { "Content-Type": "application/json" } }))));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  act(() => closePanel());
  host.remove();
  reset();
  localStorage.clear();
  history.replaceState(null, "", "/");
  vi.unstubAllGlobals();
});

async function draw() {
  // the overview's lazy part, in before the chat asks for it
  await import("./SessionOverview");
  act(() => applyCompleteSessions([agent]));
  act(() => root.render(
    <>
      <ChatView mid="mac" sid="s1" inPage />
      <SidePanel deps={{ panel: getPanel, subscribePanel, narrow: false, closeOnBack: false, closePanel }} />
    </>,
  ));
  await settle();
}

const slot = () => host.querySelector<HTMLElement>('[data-overview-slot="mac/s1"]');
const overviews = () => [...host.querySelectorAll<HTMLElement>("[data-session-overview]")];

it("draws the chat's overview into the Overview tab, not beside the chat, while the trial is on", async () => {
  localStorage.setItem(WORKSPACE_LAB_KEY, "1");
  await draw();
  act(() => openPanel({ kind: "overview", mid: "mac", sid: "s1" }));
  await settle();
  expect(slot()).not.toBeNull();
  expect(overviews()).toHaveLength(1);
  expect(slot()!.contains(overviews()[0]!)).toBe(true);
  expect(overviews()[0]!.hasAttribute("data-in-panel")).toBe(true);
  // the panel closing takes it away
  act(() => closePanel());
  await settle();
  expect(overviews()).toHaveLength(0);
});

it("lets the overview go when another tab's panel is shown, and draws it again on return", async () => {
  localStorage.setItem(WORKSPACE_LAB_KEY, "1");
  await draw();
  act(() => openPanel({ kind: "overview", mid: "mac", sid: "s1" }));
  await settle();
  expect(overviews()).toHaveLength(1);
  act(() => openPanel({ kind: "files", mid: "mac", sid: "s1", cwd: "/code" }));
  await settle();
  expect(overviews()).toHaveLength(0);
  act(() => openPanel({ kind: "overview", mid: "mac", sid: "s1" }));
  await settle();
  expect(overviews()).toHaveLength(1);
  expect(slot()!.contains(overviews()[0]!)).toBe(true);
});
