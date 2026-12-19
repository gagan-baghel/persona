// @vitest-environment jsdom
// The folded sidebar's floating panel (2026-12-02): a rest on the rail opens it, a pass opens nothing, the pointer on a
// menu it opened keeps it, off both closes it a moment later, and Esc closes it without reaching the chat's Interrupt.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import SidebarPeek, { PEEK_CLOSE_MS, PEEK_OPEN_MS } from "./shell/overlays/SidebarPeek";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
let rail: HTMLElement;
let page: HTMLElement;
let menu: HTMLElement;
const onClose = vi.fn();
const panel = () => host.querySelector<HTMLElement>("[data-sidebar-peek]");
const move = (el: Element) => act(() => void el.dispatchEvent(Object.assign(new MouseEvent("pointermove", { bubbles: true }), { pointerType: "mouse" })));

beforeEach(() => {
  vi.useFakeTimers();
  onClose.mockClear();
  document.body.innerHTML = '<aside data-sidebar-rail><button>rail</button></aside><main id="page"></main><div role="menu" id="menu"></div>';
  rail = document.querySelector("[data-sidebar-rail]")!;
  page = document.getElementById("page")!;
  menu = document.getElementById("menu")!;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<SidebarPeek onClose={onClose}><span data-sidebar-content>sidebar</span></SidebarPeek>));
});
afterEach(() => {
  act(() => root.unmount());
  vi.useRealTimers();
  document.body.innerHTML = "";
});

describe("SidebarPeek", () => {
  it("opens after a rest on the rail, stays while the pointer is on it or on a menu it opened, and closes a moment after leaving", () => {
    // drawn from the start, all but transparent and let through until it unfolds
    expect([panel()!.style.opacity, panel()!.style.pointerEvents]).toEqual(["0.001", "none"]);
    expect(host.querySelector("[data-sidebar-content]")).not.toBeNull();
    move(rail);
    act(() => vi.advanceTimersByTime(PEEK_OPEN_MS));
    expect([panel()!.style.opacity, panel()!.style.pointerEvents]).toEqual(["", ""]);
    move(menu);
    act(() => vi.advanceTimersByTime(PEEK_CLOSE_MS * 3));
    expect(onClose).not.toHaveBeenCalled();
    move(page);
    act(() => vi.advanceTimersByTime(PEEK_CLOSE_MS - 10));
    move(panel()!); // back in time: it stays
    act(() => vi.advanceTimersByTime(PEEK_CLOSE_MS * 2));
    expect(onClose).not.toHaveBeenCalled();
    move(page);
    act(() => vi.advanceTimersByTime(PEEK_CLOSE_MS));
    expect(onClose).toHaveBeenCalledWith(false);
  });

  it("opens nothing for a pass over the rail", () => {
    move(page);
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("closes on Esc without the key reaching the page", () => {
    const pageEsc = vi.fn();
    window.addEventListener("keydown", pageEsc);
    act(() => vi.advanceTimersByTime(PEEK_OPEN_MS));
    menu.remove();
    act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", cancelable: true })));
    expect(onClose).toHaveBeenCalledWith(true); // and stays folded while the pointer is still on the rail (App.tsx)
    expect(pageEsc).not.toHaveBeenCalled();
    window.removeEventListener("keydown", pageEsc);
  });
});
