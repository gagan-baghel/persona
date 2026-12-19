// @vitest-environment jsdom
// A sideways row and the mouse wheel (#26203): over a row that does not fit, a vertical turn scrolls it sideways; at
// the end it goes toward, a row that fits, or a trackpad's own sideways swipe, the turn is left to the browser.
import { act, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { sidewaysTarget, sidewaysWheel, useSidewaysRow, type WheelTurn } from "./use-sideways-row";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const turn = (t: Partial<WheelTurn>): WheelTurn => ({ deltaX: 0, deltaY: 0, deltaMode: 0, shiftKey: false, ctrlKey: false, metaKey: false, ...t });
// 300 px of tabs in a 200 px row: 100 px to scroll
const row = (scrollLeft: number, scrollWidth = 300, clientWidth = 200) => ({ scrollLeft, scrollWidth, clientWidth });

describe("sidewaysTarget", () => {
  it("turns a vertical wheel turn sideways over a row that does not fit", () => {
    expect(sidewaysTarget(turn({ deltaY: 40 }), row(0))).toBe(40);
    expect(sidewaysTarget(turn({ deltaY: -40 }), row(60))).toBe(20);
    // never past either end
    expect(sidewaysTarget(turn({ deltaY: 120 }), row(50))).toBe(100);
    expect(sidewaysTarget(turn({ deltaY: -120 }), row(50))).toBe(0);
  });

  it("leaves the turn to the page at the end it goes toward", () => {
    expect(sidewaysTarget(turn({ deltaY: 40 }), row(100))).toBeNull();
    expect(sidewaysTarget(turn({ deltaY: -40 }), row(0))).toBeNull();
    // a fraction of a pixel short of the end is the end (zoomed pages have fractional offsets)
    expect(sidewaysTarget(turn({ deltaY: 40 }), row(99.6))).toBeNull();
    // the other way still scrolls
    expect(sidewaysTarget(turn({ deltaY: -40 }), row(100))).toBe(60);
  });

  it("does nothing over a row that fits", () => {
    expect(sidewaysTarget(turn({ deltaY: 40 }), row(0, 200, 200))).toBeNull();
    expect(sidewaysTarget(turn({ deltaY: 40 }), row(0, 200.5, 200))).toBeNull();
  });

  it("does not turn a trackpad's sideways swipe a second time", () => {
    expect(sidewaysTarget(turn({ deltaX: 30 }), row(0))).toBeNull();
    expect(sidewaysTarget(turn({ deltaX: 30, deltaY: 10 }), row(0))).toBeNull();
    expect(sidewaysTarget(turn({ deltaX: -20, deltaY: 20 }), row(50))).toBeNull();
    // a swipe that is mostly vertical moves the row by its vertical part only
    expect(sidewaysTarget(turn({ deltaX: 5, deltaY: 20 }), row(0))).toBe(20);
  });

  it("leaves Shift, Ctrl and ⌘ turns to the browser", () => {
    expect(sidewaysTarget(turn({ deltaY: 40, shiftKey: true }), row(0))).toBeNull();
    expect(sidewaysTarget(turn({ deltaY: 40, ctrlKey: true }), row(0))).toBeNull();
    expect(sidewaysTarget(turn({ deltaY: 40, metaKey: true }), row(0))).toBeNull();
  });

  it("counts a wheel that steps in lines or pages", () => {
    expect(sidewaysTarget(turn({ deltaY: 1, deltaMode: 1 }), row(0))).toBe(40);
    expect(sidewaysTarget(turn({ deltaY: 1, deltaMode: 2 }), row(0, 600))).toBe(200);
  });

  it("counts from where a glide is going", () => {
    expect(sidewaysTarget(turn({ deltaY: 40 }), row(10), 40)).toBe(80);
    expect(sidewaysTarget(turn({ deltaY: 40 }), row(10), 100)).toBeNull();
  });
});

describe("sidewaysWheel", () => {
  let el: HTMLDivElement;
  let off: () => void;
  const scrolls: ScrollToOptions[] = [];
  const reduce = (on: boolean) => vi.stubGlobal("matchMedia", () => ({ matches: on, addEventListener() {}, removeEventListener() {} }));
  const wheel = (init: WheelEventInit) => {
    const e = new WheelEvent("wheel", { bubbles: true, cancelable: true, ...init });
    el.dispatchEvent(e);
    return e.defaultPrevented;
  };

  beforeEach(() => {
    scrolls.length = 0;
    reduce(false);
    el = document.createElement("div");
    Object.defineProperty(el, "scrollWidth", { configurable: true, value: 300 });
    Object.defineProperty(el, "clientWidth", { configurable: true, value: 200 });
    el.scrollTo = ((o: ScrollToOptions) => {
      scrolls.push(o);
      if (o.behavior !== "smooth") el.scrollLeft = o.left ?? el.scrollLeft;
    }) as typeof el.scrollTo;
    document.body.append(el);
    off = sidewaysWheel(el);
  });
  afterEach(() => {
    off();
    el.remove();
    vi.unstubAllGlobals();
  });

  it("takes a vertical notch over a row that does not fit, gliding", () => {
    expect(wheel({ deltaY: 100 })).toBe(true);
    expect(scrolls).toEqual([{ left: 100, behavior: "smooth" }]);
  });

  it("moves at once under reduced motion", () => {
    reduce(true);
    expect(wheel({ deltaY: 100 })).toBe(true);
    expect(scrolls).toEqual([{ left: 100, behavior: "auto" }]);
  });

  it("follows a trackpad's fine vertical steps at once", () => {
    expect(wheel({ deltaY: 6 })).toBe(true);
    expect(scrolls).toEqual([{ left: 6, behavior: "auto" }]);
  });

  it("adds quick notches up instead of restarting each glide from where it had reached", () => {
    wheel({ deltaY: 40 });
    wheel({ deltaY: 40 });
    expect(scrolls.map((s) => s.left)).toEqual([40, 80]);
  });

  it("lets the page scroll once the row is at its end", () => {
    el.scrollLeft = 100;
    expect(wheel({ deltaY: 100 })).toBe(false);
    el.scrollLeft = 0;
    expect(wheel({ deltaY: -100 })).toBe(false);
    expect(scrolls).toEqual([]);
  });

  it("lets the page scroll over a row that fits", () => {
    Object.defineProperty(el, "scrollWidth", { configurable: true, value: 200 });
    expect(wheel({ deltaY: 100 })).toBe(false);
    expect(scrolls).toEqual([]);
  });

  it("leaves a trackpad's sideways swipe and Shift + wheel to the browser", () => {
    expect(wheel({ deltaX: 30, deltaY: 4 })).toBe(false);
    expect(wheel({ deltaY: 100, shiftKey: true })).toBe(false);
    expect(scrolls).toEqual([]);
  });

  it("stops listening when taken off", () => {
    off();
    expect(wheel({ deltaY: 100 })).toBe(false);
    off = () => {};
  });
});

describe("useSidewaysRow", () => {
  let root: Root;
  let host: HTMLDivElement;
  const rect = Object.getOwnPropertyDescriptor(Element.prototype, "getBoundingClientRect")!;
  const scrolls: ScrollToOptions[] = [];
  const box = (left: number, right: number) => ({ left, right, top: 0, bottom: 28, width: right - left, height: 28, x: left, y: 0, toJSON: () => ({}) });
  let choose: (id: string) => void = () => {};

  function Row() {
    const [chosen, setChosen] = useState("a");
    choose = setChosen;
    const ref = useSidewaysRow({ chosen });
    return (
      <div ref={ref} data-row>
        {["a", "b", "c"].map((id) => <button key={id} type="button" role="radio" aria-checked={id === chosen} data-id={id}>{id}</button>)}
      </div>
    );
  }

  beforeEach(() => {
    scrolls.length = 0;
    vi.stubGlobal("matchMedia", () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
    // a 200 px row: "a" in view, "b" under the end's fade, "c" past the edge
    Object.defineProperty(Element.prototype, "getBoundingClientRect", { configurable: true, value(this: Element) {
      if (this.hasAttribute("data-row")) return box(0, 200);
      const id = this.getAttribute("data-id");
      return id === "a" ? box(10, 90) : id === "b" ? box(110, 195) : id === "c" ? box(200, 280) : box(0, 0);
    } });
    Object.defineProperty(HTMLElement.prototype, "scrollBy", { configurable: true, value(o: ScrollToOptions) { scrolls.push(o); } });
    // the row holds 280 px of items in its 200
    Object.defineProperty(HTMLElement.prototype, "scrollWidth", { configurable: true, get(this: HTMLElement) { return this.hasAttribute("data-row") ? 280 : 0; } });
    Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, get(this: HTMLElement) { return this.hasAttribute("data-row") ? 200 : 0; } });
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });
  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    Object.defineProperty(Element.prototype, "getBoundingClientRect", rect);
    delete (HTMLElement.prototype as { scrollBy?: unknown }).scrollBy;
    delete (HTMLElement.prototype as { scrollWidth?: unknown }).scrollWidth;
    delete (HTMLElement.prototype as { clientWidth?: unknown }).clientWidth;
    vi.unstubAllGlobals();
  });

  it("scrolls a newly chosen item into view, only when it is not already", () => {
    act(() => root.render(<Row />));
    // "a" is in view on the first draw: nothing moves
    expect(scrolls).toEqual([]);
    act(() => choose("c"));
    // its right edge 280, the row's 200 less the 16 px fade: 96 px further, gliding
    expect(scrolls).toEqual([{ left: 96, behavior: "smooth" }]);
    act(() => choose("b"));
    expect(scrolls).toEqual([{ left: 96, behavior: "smooth" }, { left: 11, behavior: "smooth" }]);
  });

  it("does not scroll a row that fits", () => {
    Object.defineProperty(HTMLElement.prototype, "scrollWidth", { configurable: true, get: () => 200 });
    act(() => root.render(<Row />));
    act(() => choose("c"));
    expect(scrolls).toEqual([]);
  });

  it("gives the row it draws the wheel", () => {
    act(() => root.render(<Row />));
    const el = host.querySelector<HTMLElement>("[data-row]")!;
    Object.defineProperty(el, "scrollWidth", { configurable: true, value: 300 });
    Object.defineProperty(el, "clientWidth", { configurable: true, value: 200 });
    const to: ScrollToOptions[] = [];
    el.scrollTo = ((o: ScrollToOptions) => void to.push(o)) as typeof el.scrollTo;
    const e = new WheelEvent("wheel", { bubbles: true, cancelable: true, deltaY: 100 });
    el.dispatchEvent(e);
    expect(e.defaultPrevented).toBe(true);
    expect(to).toEqual([{ left: 100, behavior: "smooth" }]);
  });
});
