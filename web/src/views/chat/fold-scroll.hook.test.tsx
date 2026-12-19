// @vitest-environment jsdom
// #22963: a scrolling fold's fade follows the scroll (the owner, 2026-12-05): scrolled to its end, its bottom is clear and
// its top fades; in the middle both fade; back at the top only the bottom; a block that does not scroll has none.
import { act, useRef } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { useFoldScroll } from "./fold-scroll";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;
const box = { scrollTop: 0, clientHeight: 240, scrollHeight: 480 };

function Fold() {
  const ref = useRef<HTMLDivElement>(null);
  const fold = useFoldScroll(ref, true, []);
  return <div ref={ref} data-fold {...fold} />;
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  Object.assign(box, { scrollTop: 0, clientHeight: 240, scrollHeight: 480 });
  for (const k of ["scrollTop", "clientHeight", "scrollHeight"] as const) {
    Object.defineProperty(HTMLElement.prototype, k, { configurable: true, get: () => box[k], set: (v: number) => { box[k] = v; } });
  }
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  for (const k of ["scrollTop", "clientHeight", "scrollHeight"]) delete (HTMLElement.prototype as unknown as Record<string, unknown>)[k];
});

const fold = () => host.querySelector<HTMLElement>("[data-fold]")!;
const scrollTo = (top: number) => act(() => {
  box.scrollTop = top;
  fold().dispatchEvent(new Event("scroll"));
});

it("fades the bottom at its top, both in the middle, the top at its end", () => {
  act(() => root.render(<Fold />));
  expect(fold().style.maskImage).toBe("linear-gradient(180deg,black calc(100% - 28px),transparent)");
  scrollTo(120);
  expect(fold().style.maskImage).toBe("linear-gradient(180deg,transparent,black 28px,black calc(100% - 28px),transparent)");
  scrollTo(240);
  expect(fold().style.maskImage).toBe("linear-gradient(180deg,transparent,black 28px)");
  scrollTo(0);
  expect(fold().style.maskImage).toBe("linear-gradient(180deg,black calc(100% - 28px),transparent)");
});

it("has no fade when it does not scroll", () => {
  box.scrollHeight = 240;
  act(() => root.render(<Fold />));
  expect(fold().style.maskImage).toBe("");
});
