// @vitest-environment jsdom
// The references' shared bar and the staged area over the composer's input (#29430).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FoldedText, ReferenceBar } from "./ReferenceBar";
import { ComposerStagedArea } from "./ComposerStagedArea";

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
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

/** Elements report `heights` (by a data attribute or tag) as their layout, which jsdom does not do. */
function layout(heights: (el: HTMLElement) => { scroll?: number; client?: number; offset?: number }) {
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockImplementation(function (this: HTMLElement) { return heights(this).scroll ?? 0; });
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return heights(this).client ?? 0; });
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) { return heights(this).offset ?? 0; });
}

/** A ResizeObserver that measures once when it starts observing, as the browser's does. */
class InstantObserver {
  constructor(private cb: ResizeObserverCallback) {}
  observe() { this.cb([], this as unknown as ResizeObserver); }
  unobserve() {}
  disconnect() {}
}

describe("ReferenceBar", () => {
  it("draws the heading, the content and a labelled ×", () => {
    const run = vi.fn();
    act(() => root.render(<ReferenceBar heading={<span>Quoting Persona</span>} remove={{ label: "Remove quote", run }} data-quote-bar>words</ReferenceBar>));
    const bar = host.querySelector("[data-quote-bar]")!;
    expect(bar.querySelector("[data-reference-heading]")?.textContent).toBe("Quoting Persona");
    expect(bar.textContent).toContain("words");
    act(() => host.querySelector<HTMLButtonElement>('button[aria-label="Remove quote"]')!.click());
    expect(run).toHaveBeenCalledOnce();
  });
});

describe("FoldedText", () => {
  it("offers no toggle when the words fit", () => {
    layout(() => ({ scroll: 40, client: 40 }));
    act(() => root.render(<FoldedText text="short" expand="Show quote" collapse="Hide quote" />));
    expect(host.querySelector("[data-reference-toggle]")).toBeNull();
    expect(host.querySelector("[data-reference-text]")?.className).toContain("line-clamp-2");
  });

  it("opens a long passage in place and folds it again", () => {
    layout((el) => (el.matches("[data-reference-text]:not([data-open])") ? { scroll: 120, client: 40 } : { scroll: 120, client: 120 }));
    act(() => root.render(<FoldedText text={"line\n".repeat(12)} expand="Show quote" collapse="Hide quote" />));
    const toggle = () => host.querySelector<HTMLButtonElement>("[data-reference-toggle]")!;
    const text = () => host.querySelector<HTMLElement>("[data-reference-text]")!;
    expect(toggle().textContent).toBe("Show quote");
    expect(toggle().getAttribute("aria-expanded")).toBe("false");
    act(() => toggle().click());
    expect(text().dataset.open).toBe("true");
    expect(text().className).not.toContain("line-clamp");
    expect(toggle().textContent).toBe("Hide quote");
    expect(toggle().getAttribute("aria-expanded")).toBe("true");
    act(() => toggle().click());
    expect(text().className).toContain("line-clamp-2");
    expect(toggle().textContent).toBe("Show quote");
  });

  it("folds a single-line reference to one line", () => {
    layout(() => ({ scroll: 20, client: 20 }));
    act(() => root.render(<FoldedText text="one" lines={1} expand="Show all" collapse="Collapse" />));
    expect(host.querySelector("[data-reference-text]")?.className).toContain("line-clamp-1");
  });
});

describe("ComposerStagedArea", () => {
  it("is capped and clips nothing while its items fit", () => {
    vi.stubGlobal("ResizeObserver", InstantObserver);
    layout((el) => (el.matches("[data-composer-staged-area]") ? { client: 120 } : { offset: 120 }));
    act(() => root.render(<ComposerStagedArea><div>tile</div></ComposerStagedArea>));
    const area = host.querySelector<HTMLElement>("[data-composer-staged-area]")!;
    expect(area.style.maxHeight).toContain("280px");
    expect(area.className).not.toContain("overflow-y-auto");
    expect(area.hasAttribute("data-fold-scroll")).toBe(false);
    expect(area.style.maskImage).toBe("");
  });

  it("scrolls inside once its items pass the cap, so the field keeps its room", () => {
    vi.stubGlobal("ResizeObserver", InstantObserver);
    layout((el) => (el.matches("[data-composer-staged-area]") ? { client: 280 } : { offset: 520 }));
    act(() => root.render(<ComposerStagedArea><div>many tiles</div></ComposerStagedArea>));
    const area = host.querySelector<HTMLElement>("[data-composer-staged-area]")!;
    expect(area.className).toContain("overflow-y-auto");
    expect(area.hasAttribute("data-fold-scroll")).toBe(true);
  });

  it("scrolls a newly added item into its view once the area scrolls, and leaves the page alone", async () => {
    const observers: InstantObserver[] = [];
    class HeldObserver extends InstantObserver {
      constructor(cb: ResizeObserverCallback) { super(cb); observers.push(this); }
    }
    vi.stubGlobal("ResizeObserver", HeldObserver);
    // each staged item 100 px tall in a 280 px area
    layout((el) => (el.matches("[data-composer-staged-area]") ? { client: 280, scroll: el.firstElementChild!.childElementCount * 100 } : { offset: el.childElementCount * 100 }));
    const items = (n: number) => Array.from({ length: n }, (_, i) => <div key={i} data-quote-bar>{`item ${i}`}</div>);
    act(() => root.render(<ComposerStagedArea>{items(2)}</ComposerStagedArea>));
    const area = host.querySelector<HTMLElement>("[data-composer-staged-area]")!;
    let top = 0;
    Object.defineProperty(area, "scrollTop", { configurable: true, get: () => top, set: (v: number) => { top = v; } });
    vi.spyOn(area, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 300, 280));
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      if (this === area) return new DOMRect(0, 0, 300, 280);
      const i = [...(this.parentElement?.children ?? [])].indexOf(this);
      return new DOMRect(0, i * 100 - top, 300, 100);
    });
    const scrollIntoView = vi.fn();
    Element.prototype.scrollIntoView = scrollIntoView;
    expect(area.className).not.toContain("overflow-y-auto");

    // a fourth item: the area now scrolls, and shows it (its bottom at 400 px, the area's at 280)
    act(() => root.render(<ComposerStagedArea>{items(4)}</ComposerStagedArea>));
    await act(async () => { await Promise.resolve(); });
    act(() => observers.forEach((o) => o.observe()));
    expect(area.className).toContain("overflow-y-auto");
    expect(top).toBe(120);
    expect(scrollIntoView).not.toHaveBeenCalled();
  });
});
