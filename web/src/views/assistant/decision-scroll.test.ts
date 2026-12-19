import { describe, expect, it, vi } from "vitest";
import { watchDecisionScroll } from "./decision-scroll";

function scroller() {
  return { scrollHeight: 1500, clientHeight: 500, scrollTop: 1000 } as HTMLElement;
}

describe("decision scroll input", () => {
  it("requires measured upward movement past 60 px, after upward input", () => {
    const view = scroller();
    const collapse = vi.fn();
    const scroll = watchDecisionScroll(collapse, () => false);
    view.scrollTop = 900;
    scroll.moved(view, -100, "reading", false);
    expect(collapse).not.toHaveBeenCalled();
    view.scrollTop = 1000;
    scroll.input(view, -240);
    scroll.moved(view, 0, "reading", false);
    view.scrollTop = 940;
    scroll.moved(view, -60, "reading", false);
    expect(collapse).not.toHaveBeenCalled();
    view.scrollTop = 939;
    scroll.moved(view, -1, "reading", false);
    expect(collapse).toHaveBeenCalledOnce();
  });

  it("ignores layout clamping and programmatic writes even when input is in flight", () => {
    const view = scroller();
    const collapse = vi.fn();
    const reopen = vi.fn(() => true);
    const scroll = watchDecisionScroll(collapse, reopen);
    scroll.input(view, -140);
    Object.defineProperty(view, "clientHeight", { value: 710 });
    view.scrollTop = 790;
    scroll.moved(view, -210, "reading", false);
    Object.defineProperty(view, "clientHeight", { value: 500 });
    view.scrollTop = 1000;
    scroll.moved(view, 0, "following", false);
    scroll.moved(view, 210, "following", false);
    expect(collapse).not.toHaveBeenCalled();
    expect(reopen).not.toHaveBeenCalled();
  });

  it("recognizes scrollbar movement, and only reopens on a return to following", () => {
    const view = scroller();
    const collapse = vi.fn();
    const reopen = vi.fn(() => true);
    const scroll = watchDecisionScroll(collapse, reopen);
    scroll.input(view, 0);
    view.scrollTop = 850;
    scroll.moved(view, -150, "reading", true);
    expect(collapse).toHaveBeenCalledOnce();
    view.scrollTop = 950;
    expect(scroll.moved(view, 100, "landing_target", true)).toBe(false);
    expect(scroll.moved(view, 100, "following", true)).toBe(true);
    expect(reopen).toHaveBeenCalledOnce();
  });

  it("reopens on fresh downward input if the viewport already covers the tail", () => {
    const view = scroller();
    const reopen = vi.fn(() => true);
    const scroll = watchDecisionScroll(() => {}, reopen);
    expect(scroll.input(view, -50)).toBe(false);
    expect(scroll.input(view, 60)).toBe(true);
    expect(reopen).toHaveBeenCalledOnce();
  });
});
