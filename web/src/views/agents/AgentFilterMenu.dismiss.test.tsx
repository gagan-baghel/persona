// @vitest-environment jsdom
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { DEFAULT_DIMENSION_FILTERS, NO_FACETS } from "../../lib/agent-chatlist-filter";
import { overlayDepth } from "../../lib/back-close";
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

it("moves pending Back handling with the viewport width", async () => {
  await act(async () => root.render(
    <FilterHost />,
  ));
  const button = () => host.querySelector<HTMLButtonElement>('[data-testid="agents-list-menu"]')!;
  const expanded = () => button().getAttribute("aria-expanded");

  await act(async () => button().click());
  act(() => setNarrow(true));
  await act(async () => Promise.resolve());
  await act(async () => history.back());
  await vi.waitFor(() => expect(expanded()).toBe("false"));

  await act(async () => button().click());
  act(() => setNarrow(false));
  await act(async () => Promise.resolve());
  await act(async () => history.back());
  await act(async () => Promise.resolve());
  expect(expanded()).toBe("true");

  await act(async () => {
    gate.release();
    await vi.dynamicImportSettled();
  });
  await vi.waitFor(() => expect(document.querySelector('[role="menu"]')).not.toBeNull());
});

it("hands narrow Back to the loaded menu without a duplicate history entry", async () => {
  act(() => setNarrow(true));
  await act(async () => root.render(
    <FilterHost />,
  ));
  const button = () => host.querySelector<HTMLButtonElement>('[data-testid="agents-list-menu"]')!;
  await act(async () => button().click());
  await act(async () => {
    gate.release();
    await vi.dynamicImportSettled();
  });
  await vi.waitFor(() => expect(document.querySelector('[role="menu"]')).not.toBeNull());
  expect(overlayDepth(history.state)).toBe(1);

  act(() => document.dispatchEvent(new Event("pointerdown", { bubbles: true })));
  await vi.waitFor(() => expect(button().getAttribute("aria-expanded")).toBe("false"));
  await act(async () => history.back());
  await vi.waitFor(() => expect(overlayDepth(history.state)).toBe(0));
});
