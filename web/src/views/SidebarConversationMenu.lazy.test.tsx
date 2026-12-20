// @vitest-environment jsdom
// The row menu's real Sidebar chunk is held pending while the user opens it.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const rowMenuChunk = vi.hoisted(() => {
  let resolve!: () => void;
  let started = false;
  const ready = new Promise<void>((done) => { resolve = done; });
  return {
    ready,
    started: () => started,
    start: () => { started = true; },
    resolve: () => resolve(),
  };
});
vi.mock("./ConversationRowMenu", async () => {
  rowMenuChunk.start();
  await rowMenuChunk.ready;
  return vi.importActual<typeof import("./ConversationRowMenu")>("./ConversationRowMenu");
});

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
  const css = ((globalThis as { CSS?: Partial<typeof CSS> }).CSS ??= {});
  css.escape ??= (s: string) => s.replace(/[^\w-]/g, (c) => `\\${c}`);
});

import { t } from "../i18n";
import { refresh, reset } from "../lib/store";
import type { Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const conversation = (session_id: string, title: string): Session => ({
  machine_id: "hub", session_id, title, cwd: "/persona", status: "idle", state: "idle", assistant: true, origin: "user", updated_at: "2026-05-01T10:00:00Z",
});
const main = conversation("main", "Persona");
const pinned = conversation("pinned", "Release notes");
const answers: Record<string, unknown> = {
  "/api/v1/assistant": { machine_id: "hub", online: true, main: "main", leaders: ["pinned"], conversations: [main, pinned] },
  "/api/v1/sessions": { sessions: [main, pinned] },
  "/api/v1/machines": { machines: [{ id: "hub", name: "Hub", online: true }] },
};
const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));

let host: HTMLDivElement;
let root: Root;
let posts: string[];
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
};
const menus = () => document.querySelectorAll('[role="menu"]');
const link = (text: string) => [...host.querySelectorAll("a")].find((a) => a.textContent?.includes(text));
const more = (row: Element | undefined) => row?.closest(".group\\/row")?.querySelector<HTMLButtonElement>("button[aria-haspopup=\"menu\"]") ?? null;
const press = async (el: HTMLElement) => {
  el.focus();
  act(() => void el.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, pointerType: "mouse" })));
  await flush();
  act(() => el.click());
  await flush();
};
const menuItem = (label: string) => [...document.querySelectorAll<HTMLElement>('[role="menu"] [role="menuitem"]')]
  .find((el) => el.textContent?.includes(label));

beforeEach(() => {
  localStorage.clear();
  localStorage.setItem("persona.agentGrouping", "machine");
  posts = [];
  vi.stubGlobal("fetch", vi.fn((url: string, init?: RequestInit) => {
    const path = new URL(url, "http://x").pathname;
    if (init?.method === "POST") posts.push(path);
    return json(answers[path] ?? {});
  }));
  history.replaceState(null, "", "/overview");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  rowMenuChunk.resolve();
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("the deferred conversation-row menu chunk", () => {
  it("opens after the chunk resolves, then keeps leader confirmation, Escape, and focus behavior", async () => {
    await act(() => refresh());
    act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
    await flush();
    const button = more(link("Release notes"));
    expect(button).not.toBeNull();
    expect(rowMenuChunk.started()).toBe(false);

    try {
      await press(button!);
      expect(rowMenuChunk.started()).toBe(true);
      expect(menus()).toHaveLength(0);
      expect(posts).toEqual([]);
    } finally {
      rowMenuChunk.resolve();
    }

    await vi.waitFor(() => expect(menuItem(t("conversation-menu.end_leader"))).toBeDefined());
    for (const label of ["rename", "archive", "copy_id", "end"]) {
      expect(menuItem(t(`conversation-menu.${label}`)), label).toBeDefined();
    }

    act(() => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
    await flush();
    expect(menus()).toHaveLength(0);
    expect(document.activeElement).toBe(button);

    await press(button!);
    await vi.waitFor(() => expect(menuItem(t("conversation-menu.end_leader"))).toBeDefined());
    act(() => menuItem(t("conversation-menu.end_leader"))!.click());
    await flush();
    expect(menuItem(t("conversation-menu.end_leader_confirm"))).toBeDefined();
    expect(posts).toEqual([]);
    act(() => menuItem(t("conversation-menu.end_leader_confirm"))!.click());
    await flush();
    expect(posts).toEqual(["/api/v1/assistant/directions/pinned/end"]);
  });
});
