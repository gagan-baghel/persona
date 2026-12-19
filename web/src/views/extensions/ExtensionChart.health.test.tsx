// @vitest-environment jsdom
// Health charts on a phone: a line of weights far from zero hugs its values, a week's points carry dots (the latest
// larger), a finger's tap keeps the read-out where it lifted until a tap outside the plot, and a donut writes its
// total over its unit in the hole.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIItem } from "../../lib/extension-ui";
import { ExtensionChart } from "./ExtensionChart";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const WIDTH = 326; // a 390px phone's card, less its padding
let host: HTMLDivElement;
let root: Root;
let resizePlot: (width: number) => void;

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private cb: ResizeObserverCallback) {}
      observe() {
        resizePlot = (width) => this.cb([{ contentRect: { width } } as ResizeObserverEntry], this as unknown as ResizeObserver);
        resizePlot(WIDTH);
      }
      unobserve() {}
      disconnect() {}
    },
  );
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ left: 0, top: 0, right: WIDTH, bottom: 166, width: WIDTH, height: 166, x: 0, y: 0, toJSON() {} } as DOMRect);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const days = ["12/06", "12/07", "12/08", "12/09", "12/10", "12/11", "12/12"];
const kg = [68.6, 68.2, 68.4, 67.9, 67.8, 67.4, 67.6];
const weight: UIItem = { type: "chart", kind: "line", title: "体重", unit: "kg", series: [{ name: "体重", points: days.map((label, i) => ({ label, value: kg[i] })) }] };

const svg = () => host.querySelector<SVGSVGElement>("svg[role='img']")!;
const hit = () => host.querySelector<SVGRectElement>("rect[data-chart-hit]")!;
const tip = () => host.querySelector<HTMLElement>("[role='status']");
const pointer = (el: Element, type: string, pointerType: string, x = 100) => act(() => el.dispatchEvent(new PointerEvent(type, { bubbles: true, clientX: x, pointerType })));
// React reads a leave from the pointer going out to an element outside
const leave = (el: Element, pointerType: string) => act(() => el.dispatchEvent(new PointerEvent("pointerout", { bubbles: true, pointerType, relatedTarget: document.body })));
const axisNumbers = () => [...svg().querySelectorAll("text")].map((t) => t.textContent ?? "").filter((s) => /^\d/.test(s) && !s.includes("/"));

describe("a week of weights", () => {
  it("draws its axis around the values, not from zero", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    expect(axisNumbers()).toEqual(["67", "67.5", "68", "68.5", "69"]);
    expect(axisNumbers()).not.toContain("0");
  });

  it("keeps a bar chart of the same numbers on zero", () => {
    act(() => root.render(<ExtensionChart item={{ ...weight, kind: "bar" }} />));
    expect(axisNumbers()[0]).toBe("0");
  });

  it("marks each day with a dot and the latest one larger", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    const dots = [...svg().querySelectorAll("g[data-line-dots] circle")];
    expect(dots).toHaveLength(7);
    const latest = svg().querySelectorAll("circle[data-latest]");
    expect(latest).toHaveLength(1);
    expect(Number(latest[0].getAttribute("r"))).toBeGreaterThan(Number(dots[0].getAttribute("r")));
  });

  it("marks only the latest point of a dense line", () => {
    const many: UIItem = { ...weight, series: [{ name: "体重", points: Array.from({ length: 90 }, (_, i) => ({ label: String(i), value: 67 + (i % 5) / 4 })) }] };
    act(() => root.render(<ExtensionChart item={many} />));
    expect(svg().querySelectorAll("g[data-line-dots] circle")).toHaveLength(1);
  });

  it("keeps the read-out after a finger's tap lifts, and puts it away at a tap outside the plot", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    pointer(hit(), "pointerdown", "touch", 160);
    pointer(hit(), "pointerup", "touch", 160);
    leave(hit(), "touch");
    expect(tip()?.textContent).toContain("12/09");
    // a sideways drag moves along the days
    pointer(hit(), "pointermove", "touch", 290);
    expect(tip()?.textContent).toContain("12/12");
    // a tap on the plot again reads that day
    pointer(hit(), "pointerdown", "touch", 10);
    expect(tip()?.textContent).toContain("12/06");
    // a tap anywhere else puts it away
    pointer(document.body, "pointerdown", "touch");
    expect(tip()).toBeNull();
  });

  it("keeps a sideways finger from swiping back through the history, and leaves an upright one to the page", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    const touch = (type: string, x: number, y: number) => {
      const e = new Event(type, { bubbles: true, cancelable: true }) as TouchEvent;
      Object.defineProperty(e, "touches", { value: [{ clientX: x, clientY: y }] });
      hit().dispatchEvent(e);
      return e;
    };
    touch("touchstart", 100, 50);
    expect(touch("touchmove", 140, 55).defaultPrevented).toBe(true);
    touch("touchstart", 100, 50);
    expect(touch("touchmove", 104, 90).defaultPrevented).toBe(false);
  });

  it("leaves the page a small sideways wobble before an upright drag, and keeps a sideways drag sideways", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    const touch = (type: string, x: number, y: number) => {
      const e = new Event(type, { bubbles: true, cancelable: true }) as TouchEvent;
      Object.defineProperty(e, "touches", { value: [{ clientX: x, clientY: y }] });
      hit().dispatchEvent(e);
      return e;
    };
    // a 5px wobble: not decided yet, nothing cancelled; then upright: the page's scroll
    touch("touchstart", 100, 50);
    expect(touch("touchmove", 105, 51).defaultPrevented).toBe(false);
    expect(touch("touchmove", 106, 80).defaultPrevented).toBe(false);
    expect(touch("touchmove", 120, 140).defaultPrevented).toBe(false); // locked upright, even moving sideways after
    // sideways past 8px: the chart's for the rest of the touch, an upright turn included
    touch("touchstart", 100, 50);
    expect(touch("touchmove", 103, 50).defaultPrevented).toBe(false);
    expect(touch("touchmove", 112, 52).defaultPrevented).toBe(true);
    expect(touch("touchmove", 114, 90).defaultPrevented).toBe(true);
  });

  it("puts the read-out away when the chart is drawn again with fewer points", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    pointer(hit(), "pointerdown", "touch", 300);
    leave(hit(), "touch");
    expect(tip()?.textContent).toContain("12/12");
    const three: UIItem = { ...weight, series: [{ name: "体重", points: days.slice(0, 3).map((label, i) => ({ label, value: kg[i] })) }] };
    act(() => root.render(<ExtensionChart item={three} />));
    expect(tip()).toBeNull();
    expect(svg().querySelector("g[pointer-events='none'] line")).toBeNull(); // no crosshair at a gone label
    // and it reads the new points
    pointer(hit(), "pointerdown", "touch", 300);
    expect(tip()?.textContent).toContain("12/08");
  });

  it("keeps the read-out when the same days come again with new numbers", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    pointer(hit(), "pointerdown", "touch", 300);
    const again: UIItem = { ...weight, series: [{ name: "体重", points: days.map((label, i) => ({ label, value: kg[i] + 0.1 })) }] };
    act(() => root.render(<ExtensionChart item={again} />));
    expect(tip()?.textContent).toContain("12/12");
  });

  it("puts the read-out away when the page or a scroller around it scrolls, and stops listening after", () => {
    const remove = vi.spyOn(document, "removeEventListener");
    act(() => root.render(<ExtensionChart item={weight} />));
    pointer(hit(), "pointerdown", "touch", 160);
    expect(tip()).not.toBeNull();
    // a scroll event does not bubble: only a capturing listener on the document hears a scroller's
    act(() => host.dispatchEvent(new Event("scroll")));
    expect(tip()).toBeNull();
    expect(remove.mock.calls.some(([type, , opts]) => type === "scroll" && (opts as AddEventListenerOptions)?.capture)).toBe(true);
    // a mouse's read-out too (the plot moved from under the pointer)
    pointer(hit(), "pointermove", "mouse", 160);
    act(() => document.dispatchEvent(new Event("scroll")));
    expect(tip()).toBeNull();
  });

  it("puts it away when the page takes the drag for scrolling", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    pointer(hit(), "pointerdown", "touch", 160);
    expect(tip()).not.toBeNull();
    pointer(hit(), "pointercancel", "touch", 160);
    expect(tip()).toBeNull();
  });

  it("reads under a mouse only while it is over the plot", () => {
    act(() => root.render(<ExtensionChart item={weight} />));
    pointer(hit(), "pointermove", "mouse", 160);
    expect(tip()).not.toBeNull();
    leave(hit(), "mouse");
    expect(tip()).toBeNull();
    // a mouse press is not a finger's tap: it does not stay either
    pointer(hit(), "pointerdown", "mouse", 160);
    expect(tip()).not.toBeNull();
    leave(hit(), "mouse");
    expect(tip()).toBeNull();
  });

  it("keeps the read-out within the plot, a long label and value cut", () => {
    const long = "这是一个很长很长的标签用来测试读数浮层在窄屏上的宽度限制是否生效呀";
    const wide: UIItem = { ...weight, series: [{ name: "一个名字也很长的体重系列名称", points: days.map((label, i) => ({ label: i === 3 ? long : label, value: kg[i], display: `${kg[i]} kg（${long}）` })) }] };
    act(() => root.render(<ExtensionChart item={wide} />));
    pointer(hit(), "pointerdown", "touch", 160);
    const plotW = Number(hit().getAttribute("width"));
    expect(plotW).toBeGreaterThan(0);
    expect(tip()!.style.maxWidth).toBe(`${plotW}px`);
    expect(tip()!.className).toContain("overflow-hidden");
    expect(tip()!.firstElementChild!.className).toContain("truncate");
    expect(tip()!.querySelector(".tabular-nums.font-medium")!.className).toContain("truncate");
    // placed by the width it can have: inside the plot, not past its right edge
    const at = /translate3d\((-?[\d.]+)px/.exec(tip()!.style.transform);
    if (at) expect(Number(at[1]) + Math.min(plotW, 9999)).toBeGreaterThanOrEqual(0);
  });
});

describe("a compact line far from zero", () => {
  const zeroLines = () => [...svg().querySelectorAll("line")].filter((l) => l.getAttribute("stroke") === "var(--line-strong)");
  it("draws no zero line at the bottom of 67–69 kg, nor at the top of -69–-67", () => {
    act(() => root.render(<ExtensionChart item={weight} compact />));
    expect(zeroLines()).toHaveLength(0);
    const below: UIItem = { ...weight, series: [{ name: "体重", points: days.map((label, i) => ({ label, value: -kg[i] })) }] };
    act(() => root.render(<ExtensionChart item={below} compact />));
    expect(zeroLines()).toHaveLength(0);
  });

  it("keeps its zero line where zero is on the axis", () => {
    const near: UIItem = { ...weight, series: [{ name: "步", points: days.map((label, i) => ({ label, value: [0, 3, 5, 2, 8, 4, 6][i] })) }] };
    act(() => root.render(<ExtensionChart item={near} compact />));
    expect(zeroLines()).toHaveLength(1);
    act(() => root.render(<ExtensionChart item={{ ...weight, kind: "bar" }} compact />));
    expect(zeroLines()).toHaveLength(1);
  });
});

describe("a compact week of working sets", () => {
  const dates = ["12-08", "12-09", "12-10", "12-11", "12-12", "12-13", "12-14"];
  const week = (values: number[]): UIItem => ({
    type: "chart", kind: "bar", title: "Working sets", unit: "sets",
    series: [{ points: dates.map((label, i) => ({ label, value: values[i] })) }],
  });
  const axisLabels = () => [...svg().querySelectorAll("text")];
  const barCenters = () => [...svg().querySelectorAll("path")].map((path) => {
    const edges = [...path.getAttribute("d")!.matchAll(/[MQ]([\d.]+),/g)].map((match) => Number(match[1]));
    return (edges[0] + edges.at(-1)!) / (2 * Number(hit().getAttribute("width")));
  });

  it("puts two sparse bars directly over their dates and keeps all seven dates in the table", () => {
    act(() => root.render(<ExtensionChart item={week([0, 0, 3, 12, 0, 0, 0])} compact />));
    expect(axisLabels().map((label) => label.textContent)).toEqual(dates);
    const centers = barCenters();
    expect(centers).toHaveLength(2);
    expect(centers[0]).toBeCloseTo(2.5 / 7, 6);
    expect(centers[1]).toBe(0.5);
    expect(Number(axisLabels()[2].getAttribute("x")) / WIDTH).toBeCloseTo(centers[0], 6);
    expect(Number(axisLabels()[3].getAttribute("x")) / WIDTH).toBe(centers[1]);
    expect([...host.querySelectorAll("tbody th")].map((cell) => cell.textContent)).toEqual(dates);
    pointer(hit(), "pointermove", "mouse", WIDTH * centers[0]);
    expect(tip()?.textContent).toContain("12-10");
    expect(tip()?.textContent).toContain("3 sets");
  });

  it("updates the marks and read-out together on refresh, then keeps the single bar centered on resize", () => {
    // Hold animation frames. An old bar must not be painted against the new value axis.
    vi.stubGlobal("requestAnimationFrame", () => 1);
    act(() => root.render(<ExtensionChart item={week([0, 0, 3, 12, 0, 0, 0])} compact />));
    expect(barCenters()).toHaveLength(2);
    pointer(hit(), "pointerdown", "touch", WIDTH / 2);
    expect(tip()?.textContent).toContain("12 sets");
    act(() => root.render(<ExtensionChart item={week([0, 0, 0, 14, 0, 0, 0])} compact />));
    expect(barCenters()).toEqual([0.5]);
    expect(tip()?.textContent).toContain("14 sets");
    act(() => resizePlot(180));
    expect(barCenters()).toEqual([0.5]);
    expect(axisLabels().length).toBeLessThan(7);
    expect(host.querySelectorAll("tbody tr")).toHaveLength(7);
    act(() => resizePlot(WIDTH));
    expect(axisLabels().map((label) => label.textContent)).toEqual(dates);
    act(() => root.render(<ExtensionChart item={week([0, 0, 0, 0, 0, 0, 0])} compact />));
    expect(barCenters()).toEqual([]);
    expect(tip()?.textContent).toContain("0 sets");
  });

  it("keeps compact edge labels on a line and on a bar with ordinary categories", () => {
    act(() => root.render(<ExtensionChart item={{ ...week(kg), kind: "line" }} compact />));
    expect(axisLabels().map((label) => label.textContent)).toEqual(["12-08", "12-14"]);
    const categories = ["Apples", "Beans", "Corn", "Dates", "Eggs", "Figs", "Grapes"];
    const categoryBar: UIItem = { type: "chart", kind: "bar", series: [{ points: categories.map((label) => ({ label, value: 2 })) }] };
    act(() => root.render(<ExtensionChart item={categoryBar} compact />));
    expect(axisLabels().map((label) => label.textContent)).toEqual(["Apples", "Grapes"]);
  });
});

describe("a donut of the day's calories", () => {
  const calories: UIItem = {
    type: "chart",
    kind: "donut",
    center: "2,250 kcal",
    series: [{ points: [{ label: "早餐", value: 520 }, { label: "午餐", value: 860 }, { label: "晚餐", value: 690 }, { label: "加餐", value: 180 }] }],
  };

  it("writes its total over its unit in the hole", () => {
    act(() => root.render(<ExtensionChart item={calories} />));
    const hole = host.querySelector(".absolute.inset-0")!;
    const lines = [...hole.querySelectorAll("span")].map((s) => s.textContent);
    expect(lines).toEqual(["2,250", "kcal"]);
  });

  it("keeps words with no unit on one line", () => {
    act(() => root.render(<ExtensionChart item={{ ...calories, center: "86%" }} />));
    const hole = host.querySelector(".absolute.inset-0")!;
    expect([...hole.querySelectorAll("span")].map((s) => s.textContent)).toEqual(["86%"]);
  });
});
