// @vitest-environment jsdom
// ui/panel-motion.ts: which parts of the page follow a panel, and the path without Web Animations.
import { afterEach, describe, expect, it, vi } from "vitest";
import { drawnShift, followersOf, panelMotion } from "./panel-motion";

type Box = { left: number; top: number; width: number; height: number };

/** A page whose boxes are read from `before` until `change` runs, then from `after`. */
function page(html: string, before: Record<string, Box>, after: Record<string, Box>) {
  const root = document.createElement("main");
  root.innerHTML = html;
  document.body.append(root);
  let changed = false;
  const read = (el: HTMLElement) => {
    const id = el.dataset.id ?? "";
    return (changed ? after : before)[id] ?? { left: 0, top: 0, width: 0, height: 0 };
  };
  return { root, read, change: () => { changed = true; } };
}

afterEach(() => {
  document.body.innerHTML = "";
});

describe("followersOf: the page's parts that move with a panel", () => {
  it("takes the outermost parts that keep their size, through display: contents, and looks into those that do not", () => {
    const { root, read, change } = page(
      `<header data-id="header"><div style="display: contents"><button data-id="a"></button><button data-id="b"></button></div><h1 data-id="title"></h1></header>
       <div data-id="scroller"><div data-id="column"><p data-id="p1"></p></div></div>`,
      { header: { left: 0, top: 0, width: 1100, height: 56 }, a: { left: 1000, top: 10, width: 28, height: 28 }, b: { left: 1036, top: 10, width: 28, height: 28 }, title: { left: 16, top: 10, width: 200, height: 20 },
        scroller: { left: 0, top: 56, width: 1100, height: 800 }, column: { left: 110, top: 56, width: 880, height: 2000 }, p1: { left: 110, top: 56, width: 880, height: 40 } },
      { header: { left: 0, top: 0, width: 500, height: 56 }, a: { left: 400, top: 10, width: 28, height: 28 }, b: { left: 436, top: 10, width: 28, height: 28 }, title: { left: 16, top: 10, width: 200, height: 20 },
        scroller: { left: 0, top: 56, width: 500, height: 800 }, column: { left: 0, top: -200, width: 500, height: 2600 }, p1: { left: 0, top: -200, width: 500, height: 80 } },
    );
    const got = followersOf(root, change, 11, 48, read).map((f) => [f.el.dataset.id, f.dx, f.dy]);
    // the buttons moved whole; the title stayed; the column moved and rewrapped: it follows by its start, across only
    expect(got).toEqual([["a", 600, 0], ["b", 600, 0], ["column", 110, 0]]);
  });

  it("leaves alone what something else already moves (a transform of its own)", () => {
    const { root, read, change } = page(
      `<div data-id="banner" style="transform: translateX(-50%)"><span data-id="inner"></span></div>`,
      { banner: { left: 500, top: 0, width: 100, height: 20 }, inner: { left: 500, top: 0, width: 100, height: 20 } },
      { banner: { left: 200, top: 0, width: 100, height: 20 }, inner: { left: 200, top: 0, width: 100, height: 20 } },
    );
    expect(followersOf(root, change, 11, 48, read).map((f) => f.el.dataset.id)).toEqual(["inner"]);
  });

  it("stops at the count it was given", () => {
    const html = Array.from({ length: 10 }, (_, i) => `<i data-id="r${i}"></i>`).join("");
    const before = Object.fromEntries(Array.from({ length: 10 }, (_, i) => [`r${i}`, { left: 10, top: i * 10, width: 5, height: 5 }]));
    const after = Object.fromEntries(Array.from({ length: 10 }, (_, i) => [`r${i}`, { left: 0, top: i * 10, width: 5, height: 5 }]));
    const { root, read, change } = page(html, before, after);
    expect(followersOf(root, change, 11, 3, read)).toHaveLength(3);
  });
});

describe("panelMotion without Web Animations (tests, reduced motion)", () => {
  it("puts the panel in its place at once, and lets it go at once", () => {
    const panel = document.createElement("aside");
    document.body.append(panel);
    const float = vi.fn();
    const motion = panelMotion({ panel, side: "right", float });
    motion.open();
    expect(float).toHaveBeenLastCalledWith(false, true);
    const done = vi.fn();
    motion.close(done);
    expect(done).toHaveBeenCalledTimes(1);
  });

  it("takes a panel at rest out of the page's flow as it starts to close, and only that one", () => {
    // Web Animations as far as panelMotion needs them: animations that never finish
    const animated = () => {
      const panel = document.createElement("aside");
      document.body.append(panel);
      panel.animate = (() => ({ finished: new Promise(() => {}), cancel() {} })) as unknown as HTMLElement["animate"];
      return panel;
    };
    const atRest = vi.fn();
    panelMotion({ panel: animated(), side: "right", float: atRest, atRest: true }).close(() => {});
    expect(atRest).toHaveBeenCalledWith(true, true);
    const mounted = vi.fn(); // floating since its first frame: already over the page
    panelMotion({ panel: animated(), side: "right", float: mounted }).close(() => {});
    expect(mounted).not.toHaveBeenCalled();
  });

  it("reads where a transform draws something", () => {
    const el = document.createElement("div");
    document.body.append(el);
    expect(drawnShift(el)).toEqual([0, 0]);
  });
});
