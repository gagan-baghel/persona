// @vitest-environment jsdom
// Separate module registry from AgentFilterMenu.dismiss.test.tsx: this suite must exercise the menu before its first
// chunk resolves, not after another test has populated lazyPage's cache.
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DEFAULT_DIMENSION_FILTERS, NO_FACETS } from "../../lib/agent-chatlist-filter";
import { NARROW_QUERY } from "../../ui/overlay";
import { AgentFilterMenuHost, useAgentFilterMenu } from "./AgentFilterEntry";

const gate = vi.hoisted(() => ({ release: () => {} }));
vi.mock("./AgentFilterMenu", async (load) => {
  await new Promise<void>((resolve) => { gate.release = resolve; });
  return load();
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
let narrow = false;
type MediaListener = (event: MediaQueryListEvent) => void;
const mediaListeners = new Set<MediaListener>();
const setNarrow = (next: boolean) => {
  narrow = next;
  mediaListeners.forEach((listener) => listener({} as MediaQueryListEvent));
};

/** The Agents title row's ⋯ in small (Sidebar.tsx's ListMenuButton): choosing its Filter row opens the Filter's menu at
 *  it (`openAt`), and a press while that menu is open closes it. */
function FilterHost() {
  const menu = useAgentFilterMenu();
  const button = useRef<HTMLButtonElement>(null);
  return (
    <>
      <button ref={button} type="button" data-testid="agents-list-menu" aria-expanded={Boolean(menu.anchor)} onClick={() => (menu.anchor ? menu.close() : menu.openAt(button.current))} />
      <AgentFilterMenuHost menu={menu} filters={DEFAULT_DIMENSION_FILTERS} onChange={() => {}} facets={NO_FACETS} chatList={false} onToggleChatList={() => {}} />
    </>
  );
}

beforeEach(() => {
  narrow = false;
  mediaListeners.clear();
  history.replaceState(null, "", "/");
  window.matchMedia = ((query: string) => ({
    get matches() { return query === NARROW_QUERY && narrow; },
    media: query,
    onchange: null,
    addEventListener(type: string, listener: MediaListener) { if (type === "change") mediaListeners.add(listener); },
    removeEventListener(type: string, listener: MediaListener) { if (type === "change") mediaListeners.delete(listener); },
    addListener(listener: MediaListener) { mediaListeners.add(listener); },
    removeListener(listener: MediaListener) { mediaListeners.delete(listener); },
    dispatchEvent: () => false,
  })) as unknown as typeof window.matchMedia;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
});

it("cancels Tab, outside-click, Back and plain Escape while the filter chunk is pending, but not IME Escape", async () => {
  await act(async () => root.render(
    <FilterHost />,
  ));
  const button = () => host.querySelector<HTMLButtonElement>('[data-testid="agents-list-menu"]')!;
  const expanded = () => button().getAttribute("aria-expanded");

  await act(async () => button().click());
  expect(expanded()).toBe("true");
  act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, ctrlKey: true })));
  expect(expanded()).toBe("true");
  act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, isComposing: true })));
  expect(expanded()).toBe("true");
  act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true })));
  await vi.waitFor(() => expect(expanded()).toBe("false"));

  await act(async () => button().click());
  act(() => document.dispatchEvent(new Event("pointerdown", { bubbles: true })));
  await vi.waitFor(() => expect(expanded()).toBe("false"));

  await act(async () => button().click());
  act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, isComposing: true })));
  await act(async () => Promise.resolve());
  expect(expanded()).toBe("true");
  act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  await vi.waitFor(() => expect(expanded()).toBe("false"));

  act(() => setNarrow(true));
  await act(async () => root.unmount());
  root = createRoot(host);
  await act(async () => root.render(
    <FilterHost />,
  ));
  await act(async () => button().click());
  await act(async () => {
    history.back();
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
  await vi.waitFor(() => expect(expanded()).toBe("false"));
  act(() => setNarrow(false));

  await act(async () => button().click());
  const input = document.createElement("input");
  document.body.append(input);
  input.focus();
  act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  await vi.waitFor(() => expect(expanded()).toBe("false"));
  expect(document.activeElement).toBe(input);
  input.remove();

  await act(async () => {
    gate.release();
    await vi.dynamicImportSettled();
  });
  expect(document.querySelector('[role="menu"]')).toBeNull();
});
