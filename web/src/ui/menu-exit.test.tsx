// @vitest-environment jsdom
// A closed menu goes back toward what opened it (#23823): its callers drop it at once, so a copy of its panel plays the
// entrance backwards (140 ms, to the edge it grew from) and is then removed. The copy is inert, hidden from assistive tech
// and finds no menu queries; nothing plays under reduced motion or without Web Animations, and a panel still on the page
// (React's development double run of effects) leaves no copy.
import { act, StrictMode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const motion = vi.hoisted(() => ({ reduce: false }));
vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    get matches() { return query.includes("prefers-reduced-motion") && motion.reduce; },
    media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});
import { Menu, MENU_OUT_MS } from "./atoms";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Played = { el: Element; keyframes: Keyframe[]; options: KeyframeAnimationOptions; finish: () => void };
let played: Played[] = [];
let host: HTMLDivElement;
let root: Root;
let anchor: HTMLButtonElement;
const original = Object.getOwnPropertyDescriptor(Element.prototype, "animate");

function stubAnimate() {
  Object.defineProperty(Element.prototype, "animate", {
    configurable: true,
    writable: true,
    value(this: Element, keyframes: Keyframe[], options: KeyframeAnimationOptions) {
      let finish!: () => void;
      const finished = new Promise<void>((resolve) => { finish = resolve; });
      played.push({ el: this, keyframes, options, finish });
      return { finished, cancel() {} } as unknown as Animation;
    },
  });
}

const menu = (side: "top" | "bottom" = "bottom") => (
  <Menu anchor={anchor} side={side} width={208} onClose={() => {}} items={[{ key: "a", label: "Alpha", onSelect: () => {} }, { key: "b", label: "Beta", onSelect: () => {} }]} />
);
const copy = () => document.querySelector<HTMLElement>("[data-menu-leaving]");
const settle = async () => { await act(async () => { await Promise.resolve(); }); };

beforeEach(() => {
  played = [];
  motion.reduce = false;
  host = document.createElement("div");
  anchor = document.createElement("button");
  anchor.getBoundingClientRect = () => ({ left: 400, right: 440, top: 100, bottom: 124, width: 40, height: 24, x: 400, y: 100, toJSON: () => ({}) });
  document.body.append(host, anchor);
  root = createRoot(host);
});
afterEach(async () => {
  act(() => root.unmount());
  await settle();
  host.remove();
  anchor.remove();
  document.querySelectorAll("[data-menu-leaving]").forEach((el) => el.remove());
  if (original) Object.defineProperty(Element.prototype, "animate", original);
  else delete (Element.prototype as { animate?: unknown }).animate;
});

describe("a menu's exit (#23823)", () => {
  it("plays on a copy of the panel, back toward its button, which goes when it ends", async () => {
    stubAnimate();
    act(() => root.render(menu()));
    const panel = document.querySelector<HTMLElement>("[data-menu]")!;
    expect(panel).not.toBeNull();
    act(() => root.render(null));
    await settle();
    expect(document.querySelector("[data-menu]")).toBeNull();
    const c = copy();
    expect(c).not.toBeNull();
    expect(c!.textContent).toContain("Alpha");
    // nothing finds it: hidden, inert, no pointer, no ids, roles or menu markers
    expect(c!.getAttribute("aria-hidden")).toBe("true");
    expect(c!.inert).toBe(true);
    expect(c!.style.pointerEvents).toBe("none");
    expect(c!.querySelector("[role], [id], [data-menu-more], [data-menu-note]")).toBeNull();
    expect(document.querySelectorAll('[role="menuitem"]')).toHaveLength(0);
    // the entrance backwards: the same scale, the 2 px toward the button, 140 ms
    const out = played.find((p) => p.el === c)!;
    expect(out.options.duration).toBe(MENU_OUT_MS);
    expect(out.keyframes.at(-1)).toEqual({ opacity: 0, transform: "translateY(-2px) scale(0.96)" });
    expect(c!.style.animation).toBe("none");
    await act(async () => { out.finish(); await Promise.resolve(); await Promise.resolve(); });
    expect(copy()).toBeNull();
  });

  it("above its button goes back down toward it", async () => {
    stubAnimate();
    act(() => root.render(menu("top")));
    act(() => root.render(null));
    await settle();
    expect(played.find((p) => p.el === copy())?.keyframes.at(-1)).toEqual({ opacity: 0, transform: "translateY(2px) scale(0.96)" });
  });

  it("goes at once under reduced motion", async () => {
    stubAnimate();
    motion.reduce = true;
    act(() => root.render(menu()));
    act(() => root.render(null));
    await settle();
    expect(copy()).toBeNull();
    expect(played).toHaveLength(0);
  });

  it("goes at once without Web Animations", async () => {
    delete (Element.prototype as { animate?: unknown }).animate;
    act(() => root.render(menu()));
    act(() => root.render(null));
    await settle();
    expect(copy()).toBeNull();
  });

  it("leaves no copy while it stays open, also through StrictMode's double run of effects", async () => {
    stubAnimate();
    act(() => root.render(<StrictMode>{menu()}</StrictMode>));
    act(() => root.render(<StrictMode>{menu()}</StrictMode>));
    await settle();
    expect(document.querySelector("[data-menu]")).not.toBeNull();
    expect(copy()).toBeNull();
  });
});
