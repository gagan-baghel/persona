// @vitest-environment jsdom
// A menu takes the focus as it opens (#32504), and the words selected on the page stay selected (#32876). WebKit drops
// the page's selection when an element takes the focus, as jsdom does here; Chromium keeps it. The selection menu and
// its Copy are about those words, so the menu puts back a selection its focus dropped.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { Menu } from "./atoms";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
let page: HTMLDivElement;

beforeEach(() => {
  window.matchMedia = ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
  const css = ((globalThis as { CSS?: Partial<typeof CSS> }).CSS ??= {});
  css.escape ??= (s: string) => s.replace(/[^\w-]/g, (c) => `\\${c}`);
  page = document.createElement("div");
  page.innerHTML = `<p>select this exact phrase</p>`;
  host = document.createElement("div");
  document.body.append(page, host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  page.remove();
  document.getSelection()?.removeAllRanges();
});

const items = [{ key: "copy", label: "Copy", onSelect: () => {} }];

function select(node: Node, start: number, end: number) {
  const range = document.createRange();
  range.setStart(node, start);
  range.setEnd(node, end);
  document.getSelection()!.removeAllRanges();
  document.getSelection()!.addRange(range);
}

describe("a menu taking the focus", () => {
  it("keeps the words selected on the page, and the focus stays in the menu", () => {
    select(page.querySelector("p")!.firstChild!, 7, 17);
    act(() => root.render(<Menu anchor={null} point={{ x: 10, y: 10 }} items={items} onClose={() => {}} />));
    const menu = document.querySelector<HTMLElement>('[role="menu"]')!;
    expect(document.activeElement).toBe(menu);
    expect(document.getSelection()!.toString()).toBe("this exact");
  });

  it("puts back nothing when no words were selected", () => {
    document.getSelection()!.removeAllRanges();
    act(() => root.render(<Menu anchor={null} point={{ x: 10, y: 10 }} items={items} onClose={() => {}} />));
    expect(document.activeElement).toBe(document.querySelector('[role="menu"]'));
    expect(document.getSelection()!.toString()).toBe("");
  });
});
