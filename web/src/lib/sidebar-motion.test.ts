// @vitest-environment jsdom
// lib/sidebar-motion.ts: while the sidebar moves the column keeps the narrower width, its contents float over the page,
// and once all has moved the page takes its layout; what goes keeps its last frame until it is unmounted.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { moveSidebar } from "./sidebar-motion";

type Fake = { el: Element; frames: Keyframe[]; finish: () => void; cancelled: boolean };
let made: Fake[] = [];

beforeEach(() => {
  made = [];
  // jsdom has no Web Animations: each animation is a promise the test settles
  Element.prototype.animate = function (frames: Keyframe[] | PropertyIndexedKeyframes | null) {
    let finish!: () => void;
    const finished = new Promise<void>((done) => { finish = done; });
    const fake: Fake = { el: this, frames: frames as Keyframe[], finish, cancelled: false };
    made.push(fake);
    return { finished, cancel: () => { fake.cancelled = true; } } as unknown as Animation;
  };
});
afterEach(() => {
  delete (Element.prototype as Partial<Element>).animate;
  document.body.innerHTML = "";
});

function shell() {
  document.body.innerHTML = `<div data-app-shell><div data-sidebar-column><div data-full><aside></aside></div><div data-rail></div></div><main><div data-title></div></main></div>`;
  const q = (s: string) => document.querySelector<HTMLElement>(s)!;
  return { shell: q("[data-app-shell]"), column: q("[data-sidebar-column]"), main: q("main"), full: q("[data-full]"), rail: q("[data-rail]") };
}

describe("moveSidebar", () => {
  it("unfolds with the column held at the rail's width, the full sidebar wiping open over the page, then lays it out", async () => {
    const p = shell();
    const done = vi.fn();
    moveSidebar({ from: "rail", to: "expanded", full: 284, fromW: 56, toW: 284, gap: 0, railW: 56, shell: p.shell, column: p.column, main: p.main, fullLayer: p.full, railLayer: p.rail, prev: null }, done);
    expect(p.column.style.width).toBe("56px");
    expect(p.column.style.overflow).toBe("visible");
    expect(p.shell.dataset.sidebarAnimating).toBe("1");
    // the layer starts slid under the column's edge by what is not yet shown, its contents back by as much
    const layer = made.find((m) => m.el === p.full)!, contents = made.find((m) => m.el === p.full.firstElementChild)!;
    expect(layer.frames[0].transform).toBe("translateX(-228.00px)");
    expect(contents.frames[0].transform).toBe("translateX(228.00px)");
    expect(made.find((m) => m.el === p.rail)!.frames.at(-1)!.opacity).toBe(0);
    made.forEach((m) => m.finish());
    await vi.waitFor(() => expect(done).toHaveBeenCalled());
    expect(p.column.style.width).toBe("");
    expect(p.shell.hasAttribute("data-sidebar-animating")).toBe(false);
    // the rail, which goes, keeps its last frame until unmounted; the layer that came is let go
    expect(layer.cancelled).toBe(true);
    expect(made.find((m) => m.el === p.rail)!.cancelled).toBe(false);
  });

  it("folds with the column at the rail's width from the start, the full sidebar wiping closed and fading into the rail", async () => {
    const p = shell();
    const done = vi.fn();
    moveSidebar({ from: "expanded", to: "rail", full: 284, fromW: 284, toW: 56, gap: 0, railW: 56, shell: p.shell, column: p.column, main: p.main, fullLayer: p.full, railLayer: p.rail, prev: null }, done);
    expect(p.column.style.width).toBe("56px");
    const layer = made.filter((m) => m.el === p.full);
    expect(layer.map((m) => m.frames.at(-1)!.transform ?? m.frames.at(-1)!.opacity)).toEqual(["translateX(-228.00px)", 0]);
    made.forEach((m) => m.finish());
    await vi.waitFor(() => expect(done).toHaveBeenCalled());
    expect(layer.every((m) => !m.cancelled)).toBe(true);
  });

  it("hidden: the shell's gap goes as the column comes", () => {
    const p = shell();
    moveSidebar({ from: "hidden", to: "rail", full: 284, fromW: 0, toW: 56, gap: 6, railW: 56, shell: p.shell, column: p.column, main: p.main, fullLayer: null, railLayer: p.rail, prev: null }, () => {});
    expect(p.column.style.width).toBe("0px");
    expect(p.shell.style.paddingLeft).toBe("6px");
    expect(made.find((m) => m.el === p.rail)!.frames[0].transform).toBe("translateX(-56.00px)");
  });
});
