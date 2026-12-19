// @vitest-environment jsdom
// The terminal shortcuts dialog's "New" field has a name a screen reader reads, not only a placeholder; the list under a
// header's button stays inside a narrow window.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../../i18n";
import { ShortcutsEditor, ShortcutsPopover } from "./Shortcuts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("ShortcutsEditor", () => {
  it("names the new-shortcut field", () => {
    act(() => root.render(<ShortcutsEditor open onClose={() => {}} />));
    const input = document.querySelector<HTMLInputElement>("form input");
    expect(input?.getAttribute("aria-label")).toBe(t("session-terminal-shortcuts.new_placeholder"));
  });
});

describe("ShortcutsPopover under a header's button", () => {
  it("moves right as far as keeps it inside a narrow window", () => {
    // a 360 px window: the button's right edge at 314, the list 336 wide
    vi.spyOn(window, "innerWidth", "get").mockReturnValue(360);
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(336);
    vi.spyOn(HTMLElement.prototype, "offsetParent", "get").mockImplementation(function (this: HTMLElement) {
      return this.parentElement;
    });
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ right: 314 } as DOMRect);
    act(() => root.render(<span><ShortcutsPopover placement="header" onPick={() => {}} onEdit={() => {}} onClose={() => {}} /></span>));
    expect(document.querySelector<HTMLElement>('[role="dialog"]')?.style.right).toBe("-34px");
  });

  it("stays right under it where it fits, and over the key bar as before", () => {
    vi.spyOn(window, "innerWidth", "get").mockReturnValue(1280);
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(340);
    vi.spyOn(HTMLElement.prototype, "offsetParent", "get").mockImplementation(function (this: HTMLElement) {
      return this.parentElement;
    });
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({ right: 1234 } as DOMRect);
    act(() => root.render(<span><ShortcutsPopover placement="header" onPick={() => {}} onEdit={() => {}} onClose={() => {}} /></span>));
    expect(document.querySelector<HTMLElement>('[role="dialog"]')?.style.right).toBe("");
    act(() => root.render(<span><ShortcutsPopover onPick={() => {}} onEdit={() => {}} onClose={() => {}} /></span>));
    expect(document.querySelector<HTMLElement>('[role="dialog"]')?.style.right).toBe("");
  });
});
