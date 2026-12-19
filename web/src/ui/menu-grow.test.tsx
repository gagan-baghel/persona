// @vitest-environment jsdom
// A menu grows from the edge next to what opened it, on the side it ended up (#23823): one with no room below its
// button opens above it and comes up from its bottom edge, one aligned to its button's right edge grows from its right.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
import { growFrom, Menu } from "./atoms";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("growFrom", () => {
  const button = { left: 100, right: 140, top: 300, bottom: 324 };
  it("grows down from the top edge below its button, from the side its button lines up with", () => {
    expect(growFrom({ left: 100, top: 330, width: 208 }, 160, button)).toEqual({ origin: "top left", dy: "-2px" });
    expect(growFrom({ left: 140 - 208, top: 330, width: 208 }, 160, button)).toEqual({ origin: "top right", dy: "-2px" });
  });

  it("comes up from its bottom edge above its button", () => {
    expect(growFrom({ left: 100, top: 300 - 6 - 160, width: 208 }, 160, button)).toEqual({ origin: "bottom left", dy: "2px" });
  });

  it("at a pointer: from the pointer's side, leftwards where it opened leftwards", () => {
    const at = { left: 500, right: 500, top: 200 };
    expect(growFrom({ left: 500, top: 200, width: 208 }, 160, at)).toEqual({ origin: "top left", dy: "-2px" });
    expect(growFrom({ left: 500 - 208, top: 200, width: 208 }, 160, at)).toEqual({ origin: "top right", dy: "-2px" });
  });

  it("a submenu from the side its row is on", () => {
    const row = { left: 100, right: 308, top: 200 };
    expect(growFrom({ left: 304, top: 196, width: 208 }, 120, row, true)).toEqual({ origin: "top left", dy: "-2px" });
    expect(growFrom({ left: 100 - 208 + 4, top: 196, width: 208 }, 120, row, true)).toEqual({ origin: "top right", dy: "-2px" });
  });
});

describe("an open menu", () => {
  const startHeight = window.innerHeight;
  const startWidth = window.innerWidth;
  const offsetHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetHeight")!;
  let host: HTMLDivElement;
  let root: Root;
  let anchor: HTMLButtonElement;
  const place = (top: number) => {
    anchor.getBoundingClientRect = () => ({ left: 400, right: 440, top, bottom: top + 24, width: 40, height: 24, x: 400, y: top, toJSON: () => ({}) });
  };
  const panel = () => document.querySelector<HTMLElement>("[data-menu]")!;
  const render = (side: "top" | "bottom" = "bottom", align: "left" | "right" = "left") =>
    act(() => root.render(<Menu anchor={anchor} side={side} align={align} width={208} onClose={() => {}} items={[{ key: "a", label: "Alpha", onSelect: () => {} }, { key: "b", label: "Beta", onSelect: () => {} }]} />));

  beforeEach(() => {
    Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 800 });
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 1200 });
    // the menu's natural height, which jsdom does not lay out
    Object.defineProperty(HTMLElement.prototype, "offsetHeight", { configurable: true, get(this: HTMLElement) { return this.hasAttribute("data-menu") ? 160 : 0; } });
    host = document.createElement("div");
    anchor = document.createElement("button");
    document.body.append(host, anchor);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    anchor.remove();
    Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: startHeight });
    Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: startWidth });
    Object.defineProperty(HTMLElement.prototype, "offsetHeight", offsetHeight);
  });

  it("asked to open below a button at the window's foot, opens above it and comes up from its bottom edge", () => {
    place(700);
    render("bottom");
    expect(parseFloat(panel().style.top)).toBeLessThan(700);
    expect(panel().style.transformOrigin).toBe("bottom left");
    expect(panel().style.getPropertyValue("--pop-dy")).toBe("2px");
  });

  it("below its button grows down from its top edge, from the right when aligned right", () => {
    place(100);
    render("bottom", "right");
    expect(parseFloat(panel().style.top)).toBeGreaterThan(100);
    expect(panel().style.transformOrigin).toBe("top right");
    expect(panel().style.getPropertyValue("--pop-dy")).toBe("-2px");
  });

  it("asked to open above, comes up from its bottom edge", () => {
    place(400);
    render("top");
    expect(panel().style.transformOrigin).toBe("bottom left");
    expect(panel().style.getPropertyValue("--pop-dy")).toBe("2px");
  });
});
