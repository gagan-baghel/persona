// @vitest-environment jsdom
// The zoomed Mermaid diagram is a modal: the focus moves into it, and closing it (Esc or a click) gives it back to "Enlarge".
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

// jsdom has no matchMedia (useMedia reads it); the diagram is drawn already, so Mermaid itself never loads
const media = vi.hoisted(() => {
  const state = { touch: false };
  window.matchMedia ??= (query: string) => ({
    get matches() { return state.touch && query === "(hover: none)"; },
    media: query, onchange: null, addEventListener() {}, removeEventListener() {},
    addListener() {}, removeListener() {}, dispatchEvent: () => false,
  });
  return state;
});
vi.mock("../lib/mermaid", () => {
  const svg = '<svg data-drawn=""><text>Draft</text></svg>';
  return {
    cachedMermaid: vi.fn(() => svg),
    renderMermaid: () => Promise.resolve(svg),
    mermaidProblem: () => ({ summary: "", detail: "" }),
  };
});
import { t } from "../i18n";
import { cachedMermaid } from "../lib/mermaid";
import { Icon, type IconName } from "./icons";
import { MermaidBlock, MermaidViewer } from "./Mermaid";

// The zoomed view is its own chunk (Mermaid.tsx): in before the clicks, so each one draws it at once, as after a hover.
beforeAll(async () => {
  await MermaidViewer.preload();
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<MermaidBlock code="graph TD; A-->B" />));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  media.touch = false;
  window.getSelection()?.removeAllRanges();
  vi.mocked(cachedMermaid).mockReset();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const button = (label: string) => host.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
const zoomButton = () => button(t("ui-mermaid.zoom"));
const diagram = () => host.querySelector<HTMLElement>("[data-mermaid-diagram]")!;
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');

function open() {
  zoomButton().focus();
  act(() => zoomButton().click());
  expect(document.activeElement).toBe(dialog()); // it left "Enlarge", so getting back there is the close's doing
}

describe("Mermaid zoom", () => {
  it("uses Enlarge, Source and Show diagram icons for the toolbar actions", () => {
    function expectIcon(control: HTMLButtonElement, name: IconName) {
      const template = document.createElement("template");
      template.innerHTML = renderToStaticMarkup(<Icon name={name} size={13} />);
      expect(control.querySelector("svg")?.isEqualNode(template.content.firstElementChild)).toBe(true);
    }
    const showSource = button(t("ui-mermaid.show_source"));
    expectIcon(zoomButton(), "expand");
    expectIcon(showSource, "code");
    act(() => showSource.click());
    expect(zoomButton()).toBeNull();
    const showDiagram = button(t("ui-mermaid.show_diagram"));
    expectIcon(showDiagram, "image");
    act(() => showDiagram.click());
    expectIcon(button(t("ui-mermaid.show_source")), "code");
  });

  it.each(["mouse", "touch"] as const)("opens the viewer from the diagram with %s input", (pointerType) => {
    media.touch = pointerType === "touch";
    expect(diagram().classList.contains("cursor-zoom-in")).toBe(true);
    act(() => diagram().dispatchEvent(new PointerEvent("click", { bubbles: true, pointerType })));
    expect(dialog()).not.toBeNull();
    expect(document.activeElement).toBe(dialog());
    act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(zoomButton());
  });

  it("preloads when a pointer hovers over the diagram", () => {
    const preload = vi.spyOn(MermaidViewer, "preload");
    act(() => diagram().dispatchEvent(new PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" })));
    expect(preload).toHaveBeenCalledTimes(1);
    expect(dialog()).toBeNull();
  });

  it("leaves diagram text selected without opening the viewer", () => {
    const label = diagram().querySelector("text")!;
    window.getSelection()!.selectAllChildren(label);
    expect(window.getSelection()!.toString()).toBe("Draft");
    act(() => label.dispatchEvent(new MouseEvent("click", { bubbles: true })));
    expect(dialog()).toBeNull();
    expect(window.getSelection()!.toString()).toBe("Draft");
  });

  it.each([
    ["a text", '<a href="#details"><text>Details</text></a>'],
    ["button span", '<foreignObject><button type="button"><span>Action</span></button></foreignObject>'],
  ])("leaves clicks on %s to the embedded control", (selector, control) => {
    vi.mocked(cachedMermaid).mockReturnValue(`<svg>${control}</svg>`);
    act(() => root.render(<MermaidBlock key="interactive" code="graph TD; A-->B" />));
    const label = diagram().querySelector(selector)!;
    const click = new MouseEvent("click", { bubbles: true, cancelable: true });
    act(() => label.dispatchEvent(click));
    expect(click.defaultPrevented).toBe(false);
    expect(dialog()).toBeNull();
  });

  function openStage() {
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(800);
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(600);
    vi.spyOn(SVGElement.prototype, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 400, 100));
    open();
    const stage = dialog()!.querySelector<HTMLElement>("[data-mermaid-stage]")!;
    vi.spyOn(stage, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 800, 600));
    return { stage, drawing: stage.firstElementChild as HTMLElement };
  }

  it.each(["ctrlKey", "metaKey"] as const)("leaves %s wheel events to the browser", (modifier) => {
    const { stage, drawing } = openStage();
    const before = drawing.style.transform;
    const event = new WheelEvent("wheel", { [modifier]: true, deltaY: -100, bubbles: true, cancelable: true });
    stage.dispatchEvent(event);
    expect(event.defaultPrevented).toBe(false);
    expect(drawing.style.transform).toBe(before);
  });

  it("keeps an off-center drawing point under the pointer while zooming", () => {
    const { stage, drawing } = openStage();
    const event = new WheelEvent("wheel", {
      clientX: 700, clientY: 350, deltaY: -100, bubbles: true, cancelable: true,
    });
    const view = () => drawing.style.transform
      .match(/translate\(([^,]+)px, ([^)]+)px\) scale\(([^)]+)\)$/)!
      .slice(1)
      .map(Number);
    const [beforeX, beforeY, beforeZoom] = view();
    stage.dispatchEvent(event);
    const [x, y, zoom] = view();
    expect(event.defaultPrevented).toBe(true);
    expect(zoom).toBeGreaterThan(beforeZoom);
    expect((300 - x) / zoom).toBeCloseTo((300 - beforeX) / beforeZoom);
    expect((50 - y) / zoom).toBeCloseTo((50 - beforeY) / beforeZoom);
  });

  it("preserves pan and zoom through observer notifications and fits on request", () => {
    let callback: ResizeObserverCallback | undefined;
    vi.stubGlobal("ResizeObserver", class {
      constructor(cb: ResizeObserverCallback) { callback = cb; }
      observe() {}
      disconnect() {}
    });
    const { stage, drawing } = openStage();
    const notify = () => callback?.([], {} as ResizeObserver);
    const initial = drawing.style.transform;
    stage.dispatchEvent(new WheelEvent("wheel", {
      clientX: 700, clientY: 350, deltaY: -100, bubbles: true, cancelable: true,
    }));
    dialog()!.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft" }));
    const adjusted = drawing.style.transform;
    expect(adjusted).not.toBe(initial);
    notify();
    expect(drawing.style.transform).toBe(adjusted);
    Object.defineProperties(stage, {
      clientWidth: { value: 580 },
      clientHeight: { value: 800 },
    });
    notify();
    expect(drawing.style.transform).toBe(adjusted);
    dialog()!.querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-mermaid.fit")}"]`)!.click();
    expect(drawing.style.transform).toBe("translate(-50%, -50%) translate(0px, 0px) scale(1.37)");
  });

  it("opens as a modal dialog that has the focus", () => {
    open();
    const d = dialog()!;
    expect(d.getAttribute("aria-modal")).toBe("true");
    expect(d.getAttribute("aria-label")).toBe(t("ui-mermaid.diagram"));
    expect(document.activeElement).toBe(d);
  });

  it("gives the focus back to 放大 when Esc closes it", () => {
    open();
    act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(zoomButton());
  });

  it("gives the focus back to 放大 when a click outside the diagram closes it", () => {
    open();
    act(() => dialog()!.click());
    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(zoomButton());
  });

  it("wraps Tab around the viewer controls and returns focus after Close", () => {
    open();
    const buttons = [...dialog()!.querySelectorAll("button")];
    for (const button of buttons) vi.spyOn(button, "getClientRects").mockReturnValue({ length: 1 } as DOMRectList);
    const close = buttons.at(-1)!;
    const first = buttons[0];
    const tab = (target: HTMLElement, shiftKey: boolean) => {
      const event = new KeyboardEvent("keydown", { key: "Tab", shiftKey, bubbles: true, cancelable: true });
      act(() => target.dispatchEvent(event));
      expect(event.defaultPrevented).toBe(true);
    };
    close.focus();
    tab(close, false);
    expect(document.activeElement).toBe(first);
    tab(first, true);
    expect(document.activeElement).toBe(close);
    act(() => close.click());
    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(zoomButton());
  });
});
