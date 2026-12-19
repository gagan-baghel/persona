// @vitest-environment jsdom
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import type { TaskPlan } from "../../lib/feed";

const media = vi.hoisted(() => {
  const state = { narrow: true };
  (globalThis as Record<string, unknown>).matchMedia = (q: string) => ({
    get matches() {
      return q === "(max-width: 1023px)" ? state.narrow : q === "(max-width: 639px)" ? state.narrow : false;
    },
    media: q,
    addEventListener() {},
    removeEventListener() {},
  });
  return state;
});

const { initI18n } = await import("../../i18n");
const { overlayDepth, openOverlay } = await import("../../lib/back-close");
const { getFeedState, loadFeed } = await import("../../lib/feed");
const { loadPages } = await import("../../lib/lazy-page");
const { reset, refresh, refreshTodos } = await import("../../lib/store");
const { AssistantActionBar } = await import("./Tasks");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
Element.prototype.scrollIntoView ??= () => {};

const conversation = "main-chat";
const at = "2026-11-25T13:00:00Z";
let host: HTMLDivElement;
let root: Root;

const settle = () => act(async () => { await new Promise((r) => setTimeout(r, 40)); });
const flush = async () => { for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); }); };
const goBack = () => act(async () => {
  const popped = new Promise<void>((r) => addEventListener("popstate", () => r(), { once: true }));
  history.back();
  await popped;
});
const entry = (key: string) => host.querySelector<HTMLButtonElement>(`[data-assistant-actionbar] [data-tray-entry="${key}"]`);
const traySection = () => host.querySelector<HTMLElement>("section.assistant-action-tray");

beforeAll(async () => {
  await initI18n("en");
  await loadPages();
}, 60_000);

beforeEach(async () => {
  media.narrow = true;
  localStorage.clear();
  history.pushState(null, "", "/inbox");
  history.pushState(null, "", "/");
  const plan: TaskPlan = { id: "p1", conversation, state: "started", created_at: at, tasks: [] };
  vi.stubGlobal("fetch", vi.fn(async (url: string) => {
    const path = String(url);
    const body = path.includes("/push/ln-mode") ? { enabled: false }
      : path.includes("/feed") ? { items: [], plans: { [plan.id]: plan }, task_cards: [] }
      : path.includes("/todos") ? { todos: [] }
      : path.includes("/sessions") ? { sessions: [] }
      : path.includes("/interactions") ? { interactions: [] }
      : /\/assistant(\?|$)/.test(path) ? { machine_id: "hub", main: conversation, conversations: [] }
      : {};
    return new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });
  }));
  await refresh();
  await refreshTodos();
  await loadFeed(conversation);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await settle();
});

afterEach(async () => {
  act(() => root.unmount());
  await settle();
  host.remove();
  localStorage.clear();
  reset();
  delete getFeedState().feeds[conversation];
  delete getFeedState().taskCards[conversation];
  vi.unstubAllGlobals();
});

describe("AssistantActionBar phone Back history (#11643)", () => {
  it("gives the tray a single Back entry across auto-open and tab switches, closing the tray before leaving the chat", async () => {
    await act(async () => root.render(<StrictMode><AssistantActionBar conversation={conversation} /></StrictMode>));
    await flush();
    expect(overlayDepth()).toBe(0);

    // Tray opened automatically by a pending task without any user tap.
    await act(async () => {
      window.dispatchEvent(new CustomEvent("persona:task-pending", { detail: conversation }));
    });
    await flush();
    expect(traySection()).toBeTruthy();
    expect(overlayDepth()).toBe(1);
    const lenAfterOpen = history.length;

    // Switching trays keeps the same single history entry.
    await act(async () => entry("running")!.click());
    await flush();
    expect(traySection()).toBeTruthy();
    expect(overlayDepth()).toBe(1);
    expect(history.length).toBe(lenAfterOpen);

    // First Back closes the tray and stays on the conversation.
    await goBack();
    await flush();
    expect(traySection()).toBeNull();
    expect(overlayDepth()).toBe(0);
    expect(location.pathname).toBe("/");

    // Second Back leaves the conversation for the previous route.
    await goBack();
    await flush();
    expect(location.pathname).toBe("/inbox");
  });

  it("unwinds its history entry on manual close and stacks cleanly under another overlay", async () => {
    await act(async () => root.render(<AssistantActionBar conversation={conversation} />));
    await flush();

    await act(async () => entry("needs")!.click());
    await flush();
    expect(traySection()).toBeTruthy();
    expect(overlayDepth()).toBe(1);

    // Toggling the capsule closes the tray and pops its history entry.
    await act(async () => entry("needs")!.click());
    await settle();
    expect(traySection()).toBeNull();
    expect(overlayDepth()).toBe(0);

    // Opening a higher overlay (e.g., dialog/menu) over the tray pops top-down.
    await act(async () => entry("needs")!.click());
    await flush();
    const onUpper = vi.fn();
    openOverlay(onUpper);
    expect(overlayDepth()).toBe(2);

    await goBack();
    await flush();
    expect(onUpper).toHaveBeenCalledOnce();
    expect(traySection()).toBeTruthy();
    expect(overlayDepth()).toBe(1);

    await goBack();
    await flush();
    expect(traySection()).toBeNull();
    expect(overlayDepth()).toBe(0);
  });

  it("writes no overlay history entries on desktop viewports", async () => {
    media.narrow = false;
    await act(async () => root.render(<AssistantActionBar conversation={conversation} />));
    await flush();

    await act(async () => entry("needs")!.click());
    await flush();
    expect(traySection()).toBeTruthy();
    expect(overlayDepth()).toBe(0);
  });
});
