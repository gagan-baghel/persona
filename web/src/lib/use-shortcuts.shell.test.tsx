// @vitest-environment jsdom
// Open Terminal (Mod+Alt+`, docs/web/web.md "Keyboard shortcuts"): to the Terminal page, and on that page already in
// place of the shell on screen (which the page puts back), so Back does not land on the same shell twice.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Route } from "./router";
import { currentPlatform } from "./shortcuts";
import { getState } from "./store";
import { useShortcuts } from "./use-shortcuts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Shell({ route }: { route: Route }) {
  useShortcuts({ route, narrow: false, toggleDrawer: vi.fn() });
  return null;
}

let host: HTMLDivElement, root: Root;
const press = () => act(() => {
  const mac = currentPlatform() === "mac";
  window.dispatchEvent(new KeyboardEvent("keydown", { key: mac ? "Dead" : "`", code: "Backquote", altKey: true, metaKey: mac, ctrlKey: !mac, bubbles: true, cancelable: true }));
});
const features = getState().features;

beforeEach(() => {
  getState().features = ["pane_home_space"];
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  getState().features = features;
});

it("adds an entry from another page, and takes the shell's place on the Terminal page", () => {
  history.replaceState(null, "", "/");
  act(() => root.render(<Shell route={{ name: "home" }} />));
  let entries = history.length;
  press();
  expect(location.pathname).toBe("/shell");
  expect(history.length).toBe(entries + 1);

  history.replaceState(null, "", "/shell/mac/pane%3Aw9%3Ap1");
  act(() => root.render(<Shell route={{ name: "shell", mid: "mac", id: "pane:w9:p1" }} />));
  entries = history.length;
  press();
  expect(location.pathname).toBe("/shell");
  expect(history.length).toBe(entries);
});

it("leaves the key to the page on a hub that opens no My terminals", () => {
  getState().features = [];
  history.replaceState(null, "", "/");
  act(() => root.render(<Shell route={{ name: "home" }} />));
  press();
  expect(location.pathname).toBe("/");
});
