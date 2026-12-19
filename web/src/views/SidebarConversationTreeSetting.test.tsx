// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { resetDirectionNames } from "../lib/direction-names";
import type { Direction, DirectionTree } from "../lib/direction-tree";
import { refresh, reset } from "../lib/store";
import type { Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";
import { SidebarConversationTreeRow } from "./settings/LookSettings";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((media: string) => ({ matches: false, media, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const chat = (session_id: string, title: string): Session => ({
  machine_id: "hub", session_id, title, cwd: "", status: "idle", state: "idle", assistant: true, origin: "user",
  updated_at: "2026-12-04T11:00:00Z",
});
const branch = (id: string, name: string, taskId: string, title: string): Direction => ({
  id, name, running: true, counts: { working: 1, needs_you: 0, stuck: 0, review: 0 },
  tasks: [{ id: taskId, title, state: "working", agents: [{ machine_id: "studio", session_id: `${taskId}-helper`, title, state: "working", agent: "codex" }] }],
});
const main = { ...branch("main", "", "picnic", "Pack the picnic"), secretary: true };
const pinned = branch("orchard", "Community orchard", "fruit", "Compare apple varieties");
const regular = branch("garden", "Herb garden", "seeds", "Compare seed varieties");
const plain = chat("books", "Reading list");
const modern: DirectionTree = { directions: [pinned, main], conversations: [regular] };
const classic: DirectionTree = { directions: [pinned, { ...main, tasks: [...main.tasks!, ...regular.tasks!] }] };

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 6; i++) await act(async () => { await Promise.resolve(); });
};
const disclosure = (id: string) => host.querySelector<HTMLButtonElement>(`[data-direction="${id}"] button[aria-expanded]`);
const preview = () => host.querySelector("[data-sidebar-conversation-tree-preview]");
const mainOrbit = () => host.querySelector("[data-main-chat-row] [data-persona-orbit]");
const slots = () => host.querySelectorAll('[data-conversation-slot="spacer"]');

beforeEach(() => {
  localStorage.clear();
  resetDirectionNames();
  history.replaceState(null, "", "/settings/appearance");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetDirectionNames();
  vi.unstubAllGlobals();
});

it("switches the real sidebar, direction request and settings preview without navigation", async () => {
  const treeReads: URL[] = [];
  vi.stubGlobal("fetch", vi.fn(async (raw: string) => {
    const url = new URL(raw, window.location.href);
    if (url.pathname === "/api/v1/assistant/directions/tree") {
      treeReads.push(url);
      return Response.json(url.searchParams.get("conversation_homes") === "1" ? modern : classic);
    }
    if (url.pathname === "/api/v1/assistant") return Response.json({
      machine_id: "hub", main: "main", leaders: ["orchard"],
      conversations: [chat("main", "Main chat"), chat("orchard", pinned.name), chat("garden", regular.name), plain],
    });
    if (url.pathname === "/api/v1/machines") return Response.json({ machines: [{ id: "hub", name: "Home", online: true }] });
    return Response.json({});
  }));
  await act(() => refresh());
  act(() => root.render(<>
    <Sidebar route={{ name: "settings" }} onSearch={() => {}} onNewAgent={() => {}} />
    <SidebarConversationTreeRow />
  </>));
  await flush();

  const toggle = host.querySelector<HTMLButtonElement>(`button[role="switch"][aria-label="${t("ui-look.sidebar_conversation_tree")}"]`)!;
  const originalLocation = location.href;
  expect(treeReads.at(-1)?.searchParams.has("conversation_homes")).toBe(false);
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  expect(preview()?.getAttribute("data-sidebar-conversation-tree-preview")).toBe("off");
  expect(preview()?.querySelector("[data-conversation-preview-children]")).toBeNull();
  expect(mainOrbit()).toBeNull();
  expect(disclosure("main")).toBeNull();
  expect(disclosure("garden")).toBeNull();
  expect(slots()).toHaveLength(0);
  act(() => disclosure("orchard")!.click());
  expect(disclosure("orchard")?.getAttribute("aria-expanded")).toBe("true");

  act(() => toggle.click());
  expect(toggle.getAttribute("aria-checked")).toBe("true");
  expect(preview()?.getAttribute("data-sidebar-conversation-tree-preview")).toBe("on");
  expect(preview()?.querySelector("[data-conversation-preview-agent]")).not.toBeNull();
  await flush();
  expect(treeReads.at(-1)?.searchParams.get("conversation_homes")).toBe("1");
  expect(mainOrbit()).not.toBeNull();
  act(() => disclosure("main")!.click());
  act(() => disclosure("garden")!.click());
  expect(disclosure("main")?.getAttribute("aria-expanded")).toBe("true");
  expect(disclosure("garden")?.getAttribute("aria-expanded")).toBe("true");
  expect(disclosure("orchard")?.getAttribute("aria-expanded")).toBe("true");
  expect(slots()).toHaveLength(1);

  act(() => toggle.click());
  expect(toggle.getAttribute("aria-checked")).toBe("false");
  expect(preview()?.getAttribute("data-sidebar-conversation-tree-preview")).toBe("off");
  await flush();
  expect(treeReads.at(-1)?.searchParams.has("conversation_homes")).toBe(false);
  expect(mainOrbit()).toBeNull();
  expect(disclosure("main")).toBeNull();
  expect(disclosure("garden")).toBeNull();
  expect(slots()).toHaveLength(0);
  expect(disclosure("orchard")?.getAttribute("aria-expanded")).toBe("true");
  expect(location.href).toBe(originalLocation);
});
