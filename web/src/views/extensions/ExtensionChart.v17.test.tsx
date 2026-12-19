// @vitest-environment jsdom
// UI v17 rendering: gaps and isolated points, annotations, mixed kinds, dual-axis units, compact cards and touch readouts.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { UIItem } from "../../lib/extension-ui";
import { labelWidth } from "../../lib/extension-ui-presentation";
import { ExtensionChart } from "./ExtensionChart";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const WIDTH = 326;
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.stubGlobal("ResizeObserver", class {
    constructor(private cb: ResizeObserverCallback) {}
    observe() { this.cb([{ contentRect: { width: WIDTH } } as ResizeObserverEntry], this as unknown as ResizeObserver); }
    unobserve() {}
    disconnect() {}
  });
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

const labels = ["D1", "D2", "D3", "D4", "D5", "D6", "D7"];
const points = (values: number[], missing: number[] = []) => values.map((value, i) => ({ label: labels[i], value, ...(missing.includes(i) ? { missing: true } : {}) }));
const draw = (item: UIItem, compact = false) => act(() => root.render(<ExtensionChart item={item} compact={compact} />));
const svg = () => host.querySelector<SVGSVGElement>("svg[role=img]")!;
const hit = () => host.querySelector<SVGRectElement>("rect[data-chart-hit]")!;
const tip = () => host.querySelector<HTMLElement>("[role=status]");
const pointer = (type: string, clientX: number, pointerType = "touch") => act(() => hit().dispatchEvent(new PointerEvent(type, { bubbles: true, clientX, pointerType })));
const plot = () => ({ x: Number(hit().getAttribute("x")), width: Number(hit().getAttribute("width")) });
const lineX = (i: number, n = 7) => { const p = plot(); return p.x + 6 + (i * (p.width - 12)) / (n - 1); };
const bandX = (i: number, n = 7) => { const p = plot(); return p.width * (i + 0.5) / n; };
const weight: UIItem = {
  type: "chart", kind: "line", title: "Weight", unit: "kg",
  reference_lines: [{ value: 67.5, label: "Goal 67.5 kg", tone: "caution" }],
  reference_bands: [{ from: 66, to: 69, label: "Normal 66–69 kg", tone: "positive" }],
  series: [{ name: "Weight", points: points([68, 68.2, 1000, 68.5, 1000, 67.5, 67.7], [2, 4]) }],
};
const combo: UIItem = {
  type: "chart", kind: "bar", title: "Steps and heart", unit: "steps", right_unit: "bpm",
  reference_bands: [{ from: 55, to: 65, label: "Normal heart rate", tone: "positive", axis: "right" }],
  series: [
    { name: "Steps", kind: "bar", points: points([7200, 8600, 6500, 9200, 7800, 10400, 8900]) },
    { name: "Heart", kind: "line", axis: "right", points: points([62, 100, 63, 60, 59, 58, 61], [1]) },
  ],
};

describe("missing readings and isolated points", () => {
  it("breaks line subpaths at missing days and keeps the isolated valid point visible", () => {
    draw(weight);
    expect(svg().querySelectorAll("g[data-line-series]")).toHaveLength(2);
    expect(svg().querySelectorAll("circle[data-isolated]")).toHaveLength(1);
    const dots = [...svg().querySelectorAll("g[data-line-dots] circle")];
    expect(dots).toHaveLength(5);
    expect(dots.map((d) => Number(d.getAttribute("cx")))).not.toContain(lineX(2));
    expect(dots.map((d) => Number(d.getAttribute("cx")))).not.toContain(lineX(4));
    expect(svg().querySelector("[data-latest]")?.getAttribute("cx")).toBe(String(lineX(6)));
    expect(svg().innerHTML).not.toContain("1000");
    expect(svg().innerHTML).not.toContain("NaN");
  });

  it("shows a dash at a missing day and the real value and unit at a valid day", () => {
    draw(weight);
    pointer("pointerdown", lineX(2) - plot().x);
    expect(tip()?.textContent).toBe("D3Weight—");
    expect(tip()?.textContent).not.toContain("1000");
    expect(tip()?.textContent).not.toContain("0 kg");
    expect(svg().querySelector("[data-reference-labels]")?.getAttribute("opacity")).toBe("0");
    pointer("pointermove", lineX(0) - plot().x);
    expect(tip()?.textContent).toBe("D1Weight68 kg");
    expect(svg().querySelectorAll("[data-crosshair] circle")).toHaveLength(1);
    pointer("pointermove", lineX(2) - plot().x);
    expect(svg().querySelectorAll("[data-crosshair] circle")).toHaveLength(0);
  });

  it("renders an all-missing series and its readout without a crash, zero or NaN", () => {
    draw({ type: "chart", kind: "line", unit: "kg", series: [{ name: "Weight", points: points([100, 200, 300, 400, 500, 600, 700], [0, 1, 2, 3, 4, 5, 6]) }] });
    expect(svg().querySelectorAll("g[data-line-series]")).toHaveLength(0);
    expect(svg().querySelectorAll("g[data-line-dots] circle")).toHaveLength(0);
    expect(svg().innerHTML).not.toContain("NaN");
    pointer("pointerdown", lineX(3) - plot().x);
    expect(tip()?.textContent).toBe("D4Weight—");
  });

  it("keeps a single valid run visible when the first and last readings are missing", () => {
    draw({ type: "chart", kind: "line", series: [{ name: "Weight", points: points([100, 67.8, 68, 68.2, 67.9, 68.1, 100], [0, 6]) }] });
    expect(svg().querySelectorAll("g[data-line-series]")).toHaveLength(1);
    expect(svg().querySelectorAll("g[data-line-dots] circle")).toHaveLength(5);
    expect(svg().querySelector("[data-latest]")?.getAttribute("cx")).toBe(String(lineX(5)));
  });

  it("uses the total date count for dot density when one continuous run ends before many gaps", () => {
    const many = Array.from({ length: 30 }, (_, i) => ({ label: String(i), value: i < 15 ? 60 + i / 10 : 1000, ...(i >= 15 ? { missing: true } : {}) }));
    draw({ type: "chart", kind: "line", series: [{ name: "Heart", points: many }] });
    expect(svg().querySelectorAll("g[data-line-dots] circle")).toHaveLength(1);
    expect(svg().querySelector("[data-latest]")?.getAttribute("cx")).toBe(String(lineX(14, 30)));
  });

  it("leaves an empty bar slot and does not draw a zero-height pseudo-bar", () => {
    draw({ type: "chart", kind: "bar", series: [{ name: "Steps", points: points([1, 2, 1000, 4, 3, 2, 1], [2]) }] });
    expect(svg().querySelectorAll("[data-bar-series]")).toHaveLength(6); // seven days minus one gap
    expect(svg().querySelector("[data-bar-index='2']")).toBeNull();
    expect([...svg().querySelectorAll("[data-right-axis]")].map((n) => n.textContent)).not.toContain("1K");
  });

  it("does not add a missing bar value to a stacked column", () => {
    draw({ type: "chart", kind: "bar", stacked: true, series: [
      { name: "A", points: points([1, 1000, 2, 3, 2, 1, 1], [1]) },
      { name: "B", points: points([2, 3, 4, 2, 1, 2, 3]) },
    ] });
    expect(svg().querySelectorAll("[data-bar-index='1']")).toHaveLength(1);
    expect(svg().querySelector("[data-bar-index='1']")?.getAttribute("data-bar-series")).toBe("1");
    expect(svg().innerHTML).not.toContain("NaN");
  });

  it("splits an area fill and keeps its isolated valid point", () => {
    draw({ ...weight, kind: "area" });
    expect(svg().querySelectorAll("g[data-area-series]")).toHaveLength(2);
    expect(svg().querySelectorAll("circle[data-isolated][data-area-series]")).toHaveLength(1);
    expect(svg().innerHTML).not.toContain("NaN");
  });
});

describe("annotations, dual axes and mixed kinds", () => {
  it("draws a low-opacity band below the grid and a dashed goal with restrained labels", () => {
    draw(weight);
    const band = svg().querySelector<SVGRectElement>("[data-reference-band]")!;
    const line = svg().querySelector<SVGLineElement>("[data-reference-line]")!;
    expect(band.getAttribute("fill-opacity")).toBe("0.07");
    expect(band.getAttribute("fill")).toBe("var(--green)");
    expect(line.getAttribute("stroke-dasharray")).toBe("4 4");
    expect(line.getAttribute("stroke")).toBe("var(--orange)");
    expect(svg().querySelector("[data-reference-label='band']")?.textContent).toContain("Normal");
    expect(svg().querySelector("[data-reference-label='line']")?.textContent).toContain("Goal");
    expect(svg().getAttribute("aria-label")).toContain("Goal 67.5 kg");
    expect(svg().getAttribute("aria-label")).toContain("Normal 66–69 kg");
    expect(host.querySelector("table caption")?.textContent).toContain("Goal 67.5 kg");
    expect(host.querySelector("table caption")?.textContent).toContain("Normal 66–69 kg");
    const children = [...svg().children];
    expect(children.indexOf(svg().querySelector("[data-reference-bands]")!)).toBeLessThan(children.indexOf(svg().querySelector("[data-bars]")!));
    const ticks = [...svg().querySelectorAll("[data-right-axis]")].map((n) => Number(n.textContent));
    expect(Math.min(...ticks)).toBeLessThanOrEqual(66);
    expect(Math.max(...ticks)).toBeGreaterThanOrEqual(69);
  });

  it("moves same-value reference labels apart at a phone-width plot", () => {
    draw({ ...weight, reference_lines: [{ value: 67.5, label: "Goal A" }, { value: 67.5, label: "Goal B" }], reference_bands: [] });
    const labels = [...svg().querySelectorAll("[data-reference-label='line']")];
    expect(labels).toHaveLength(2);
    const ys = labels.map((label) => Number(label.getAttribute("y")));
    expect(Math.abs(ys[0] - ys[1])).toBeGreaterThanOrEqual(13);
  });

  it("enables left and right ticks independently and formats each series with its own unit", () => {
    draw(combo);
    expect(Number(hit().getAttribute("x"))).toBeGreaterThan(0);
    const left = [...svg().querySelectorAll("[data-left-axis] text")].map((n) => n.textContent ?? "");
    const right = [...svg().querySelectorAll("[data-right-axis]")].map((n) => n.textContent ?? "");
    expect(left).toContain("0");
    expect(right).not.toContain("0");
    expect(right).not.toContain("100");
    expect(Math.min(...right.map(Number))).toBeLessThanOrEqual(55);
    expect(Math.max(...right.map(Number))).toBeGreaterThanOrEqual(65);
    expect(host.querySelector("[data-right-unit]")?.textContent).toBe("· bpm");
    expect(svg().querySelectorAll("[data-bar-series]")).toHaveLength(7);
    expect(svg().querySelectorAll("g[data-line-series]")).toHaveLength(1);
    pointer("pointerdown", bandX(2));
    expect(tip()?.textContent).toBe("D3Steps6.5K stepsHeart63 bpm");
    pointer("pointermove", bandX(1));
    expect(tip()?.textContent).toBe("D2Steps8.6K stepsHeart—");
    expect(svg().querySelectorAll("[data-crosshair] circle")).toHaveLength(0);
  });

  it("uses dual axes for a right annotation even without a right series", () => {
    draw({ ...weight, right_unit: "bpm", reference_lines: [{ value: 60, axis: "right", label: "Heart goal" }], reference_bands: [] });
    expect(svg().querySelectorAll("[data-left-axis] text").length).toBeGreaterThan(0);
    expect(svg().querySelector("[data-reference-line]")?.getAttribute("data-axis")).toBe("right");
  });

  it("lets a pure right-axis chart use the full plot and right-axis grid without a fake 0–1 left axis", () => {
    draw({ type: "chart", kind: "line", right_unit: "bpm", series: [{ name: "Heart", axis: "right", points: points([62, 61, 63, 60, 59, 58, 61]) }] });
    expect(hit().getAttribute("x")).toBe("0");
    expect(svg().querySelectorAll("[data-left-axis]")).toHaveLength(0);
    const ticks = [...svg().querySelectorAll("[data-right-axis]")];
    expect(ticks.map((n) => n.textContent)).not.toContain("0");
    expect(ticks.map((n) => n.textContent)).not.toContain("1");
    const grid = [...svg().querySelectorAll("g > line")];
    expect(grid).toHaveLength(ticks.length);
    expect(grid[0].getAttribute("y1")).toBe(ticks[0].getAttribute("y"));
  });

  it("inherits an omitted series kind and gives any axis with bars a zero baseline", () => {
    draw({ type: "chart", kind: "line", unit: "kg", series: [
      { name: "Bar override", kind: "bar", points: points([67, 68, 69, 68, 67, 68, 69]) },
      { name: "Line inherited", points: points([68, 67, 68, 69, 68, 67, 68]) },
    ] });
    expect(svg().querySelectorAll("[data-bar-series]")).toHaveLength(7);
    expect(svg().querySelectorAll("g[data-line-series]")).toHaveLength(1);
    expect(svg().querySelectorAll("[data-left-axis]")).toHaveLength(0); // old single-axis right-side layout
    expect([...svg().querySelectorAll("[data-right-axis]")].map((n) => n.textContent)).toContain("0");
  });

  it("paints bands, bars, areas, lines, references and dots in the required order", () => {
    draw({ type: "chart", kind: "bar", reference_lines: [{ value: 3 }], series: [
      { name: "Bars", kind: "bar", points: points([1, 2, 3, 2, 1, 2, 3]) },
      { name: "Area", kind: "area", points: points([2, 3, 4, 3, 2, 3, 4]) },
      { name: "Line", kind: "line", points: points([3, 4, 5, 4, 3, 4, 5]) },
    ] });
    const order = [...svg().children].map((n) => n.getAttribute("data-reference-bands") !== null ? "bands" : n.getAttribute("data-bars") !== null ? "bars" : n.getAttribute("data-areas") !== null ? "areas" : n.getAttribute("data-lines") !== null ? "lines" : n.getAttribute("data-reference-lines") !== null ? "refs" : n.getAttribute("data-line-dots") !== null ? "dots" : "").filter(Boolean);
    expect(order.indexOf("bands")).toBeLessThan(order.indexOf("bars"));
    expect(order.indexOf("bars")).toBeLessThan(order.indexOf("areas"));
    expect(order.indexOf("areas")).toBeLessThan(order.indexOf("lines"));
    expect(order.indexOf("lines")).toBeLessThan(order.indexOf("refs"));
    expect(order.indexOf("refs")).toBeLessThan(order.indexOf("dots"));
  });

  it("uses the same area swatch in the legend and readout", () => {
    draw({ type: "chart", kind: "bar", series: [
      { name: "Area", kind: "area", points: points([1, 2, 3, 2, 1, 2, 3]) },
      { name: "Line", kind: "line", points: points([2, 3, 4, 3, 2, 3, 4]) },
    ] });
    const legend = [...host.querySelectorAll("span")].find((span) => span.textContent === "Area" && span.querySelector("[aria-hidden]"));
    expect(legend?.querySelector("[aria-hidden]")?.className).toContain("size-2");
    pointer("pointerdown", lineX(0) - plot().x);
    expect(host.querySelector("[data-tip-series='0'] [aria-hidden]")?.className).toContain("size-2");
  });

  it("keeps compact charts axis-text free while retaining annotations, gaps and the bar zero baseline", () => {
    draw(combo, true);
    expect(svg().querySelectorAll("[data-left-axis] text, [data-right-axis]")).toHaveLength(0);
    expect(svg().querySelectorAll("[data-reference-band]")).toHaveLength(1);
    expect(svg().querySelectorAll("[data-bar-series]")).toHaveLength(7);
    expect(svg().querySelector("[data-compact-zero='left']")).not.toBeNull();
    expect(svg().querySelector("[data-compact-zero='right']")).toBeNull();
    expect(host.querySelector("[data-right-unit]")).toBeNull();
  });
});

describe("v17 touch behavior and legacy routing", () => {
  it("keeps the 8px direction lock, data-chart-hit guard and scroll clearing", () => {
    draw(combo);
    const touch = (type: string, x: number, y: number) => {
      const e = new Event(type, { bubbles: true, cancelable: true }) as TouchEvent;
      Object.defineProperty(e, "touches", { value: [{ clientX: x, clientY: y }] });
      hit().dispatchEvent(e);
      return e;
    };
    touch("touchstart", 100, 50);
    expect(touch("touchmove", 105, 51).defaultPrevented).toBe(false);
    expect(touch("touchmove", 106, 80).defaultPrevented).toBe(false);
    touch("touchstart", 100, 50);
    expect(touch("touchmove", 112, 52).defaultPrevented).toBe(true);
    expect(touch("touchmove", 114, 90).defaultPrevented).toBe(true);
    pointer("pointerdown", bandX(2));
    expect(tip()).not.toBeNull();
    act(() => host.dispatchEvent(new Event("scroll")));
    expect(tip()).toBeNull();
  });

  it("limits a long dual-axis readout to the plot width", () => {
    draw({ ...combo, title: "A very long chart title", series: [
      { ...combo.series![0], name: "A very long steps series name that must be cut" },
      { ...combo.series![1], name: "A very long heart series name that must be cut" },
    ] });
    pointer("pointerdown", bandX(5));
    expect(tip()?.style.maxWidth).toBe(`${plot().width}px`);
    expect(tip()?.className).toContain("overflow-hidden");
    expect(Number.parseFloat(tip()?.style.left || "0")).toBe(plot().x);
  });

  it("keeps missing:false and an empty right_unit on the legacy single-day stackedShare path", () => {
    draw({ type: "chart", kind: "bar", stacked: true, right_unit: "", series: [
      { name: "A", points: [{ label: "Today", value: 2, missing: false }] },
      { name: "B", points: [{ label: "Today", value: 3 }] },
    ] });
    expect(host.querySelector("[data-share-bar]")).not.toBeNull();
    expect(host.querySelectorAll("[data-share-segment]")).toHaveLength(2);
    expect(host.querySelector("[data-chart-hit]")).toBeNull();
  });

  it("leaves a truly old chart on the original renderer", () => {
    draw({ type: "chart", kind: "line", unit: "kg", series: [{ name: "Weight", points: points([68, 68.2, 68.1, 67.9, 67.8, 67.7, 67.6]) }] });
    expect(svg().querySelector("[data-lines]")).toBeNull();
    expect(svg().querySelector("[data-chart-hit]")).not.toBeNull();
  });
});

describe("narrow screens, a11y and defensive reading", () => {
  it("walks the labels with the arrow keys and clears the read-out with Escape", () => {
    draw(combo);
    act(() => svg().focus());
    const key = (k: string) => act(() => svg().dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true })));
    key("ArrowRight");
    expect(tip()?.textContent).toContain("D1");
    key("ArrowRight");
    expect(tip()?.textContent).toContain("D2");
    key("ArrowLeft");
    expect(tip()?.textContent).toContain("D1");
    key("Escape");
    expect(tip()).toBeNull();
  });

  it("draws a right-axis zero line in compact mode and both zero lines when both axes cross zero", () => {
    draw({ type: "chart", kind: "line", right_unit: "bpm", series: [{ name: "h", axis: "right", points: points([-2, 1, -1, 2, 0, 1, -1]) }] }, true);
    expect(svg().querySelectorAll("[data-compact-zero]")).toHaveLength(1);
    expect(svg().querySelector("[data-compact-zero]")?.getAttribute("data-compact-zero")).toBe("right");
    draw({ type: "chart", kind: "bar", right_unit: "bpm", series: [
      { name: "d", kind: "bar", points: points([-3, 2, -1, 4, -2, 1, 0]) },
      { name: "h", kind: "line", axis: "right", points: points([-62, 63, -61, 60, -59, 58, -61]) },
    ] }, true);
    expect(svg().querySelectorAll("[data-compact-zero]")).toHaveLength(2);
  });

  it("draws a right-axis band even without a right-axis series", () => {
    draw({ type: "chart", kind: "line", reference_bands: [{ from: 55, to: 65, axis: "right", label: "Normal" }], series: [{ name: "w", points: points([68, 68.2, 68.1, 68.4, 68.3, 68.2, 68.5]) }] });
    expect(svg().querySelector("[data-reference-band]")?.getAttribute("data-axis")).toBe("right");
    const ticks = [...svg().querySelectorAll("[data-right-axis]")].map((n) => Number(n.textContent));
    expect(Math.min(...ticks)).toBeLessThanOrEqual(55);
    expect(Math.max(...ticks)).toBeGreaterThanOrEqual(65);
  });

  it("hugs an all-negative line instead of adding zero", () => {
    draw({ type: "chart", kind: "line", series: [{ name: "t", points: points([-62, -60, -61, -59, -60, -61, -62]) }] });
    const ticks = [...svg().querySelectorAll("[data-right-axis]")].map((n) => Number(n.textContent));
    expect(Math.max(...ticks)).toBeLessThan(0);
  });

  it("draws a single-point line as one dot without a path", () => {
    draw({ type: "chart", kind: "line", reference_lines: [{ value: 68 }], series: [{ name: "w", points: [{ label: "Today", value: 68.2 }] }] });
    expect(svg().querySelectorAll("g[data-line-dots] circle")).toHaveLength(1);
    expect(svg().querySelectorAll("g[data-line-series]")).toHaveLength(0);
    expect(svg().innerHTML).not.toContain("NaN");
  });

  it("reads series of different lengths without NaN and keeps the first series' labels", () => {
    draw({ type: "chart", kind: "line", series: [
      { name: "long", kind: "line", points: points([1, 2, 3, 4, 5, 6, 7]) },
      { name: "short", points: points([1, 2]) },
      { name: "one", points: [{ label: "D1", value: 4 }] },
    ] });
    expect(svg().innerHTML).not.toContain("NaN");
    pointer("pointerdown", lineX(6) - plot().x);
    expect(tip()?.textContent).toContain("D7");
    expect(tip()?.textContent).not.toContain("short");
  });

  it("names each axis's unit in the screen-reader table and writes a gap as a dash", () => {
    draw({ type: "chart", kind: "bar", unit: "steps", right_unit: "bpm", series: [
      { kind: "bar", points: points([1, 2, 3, 4, 5, 6, 7], [2]) },
      { kind: "line", axis: "right", points: points([60, 61, 62, 63, 64, 65, 66]) },
    ] });
    const heads = [...host.querySelectorAll("table thead th")].map((n) => n.textContent);
    expect(heads).toContain("steps");
    expect(heads).toContain("bpm");
    const cells = [...host.querySelectorAll("table tbody tr")[2].querySelectorAll("td")].map((n) => n.textContent);
    expect(cells).toContain("—");
  });

  it("ellipsizes an x label wider than the plot instead of clipping its start", () => {
    const long = "一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十";
    draw({ type: "chart", kind: "line", series: [{ name: "s", points: [{ label: "B", value: 3 }, { label: long, value: 4 }] }] });
    const shown = [...svg().querySelectorAll("text")].map((n) => n.textContent ?? "").find((t) => t.includes("…"));
    expect(shown).toBeTruthy();
    expect(labelWidth(shown!, 10.5)).toBeLessThanOrEqual(plot().width - 12);
  });

  it("truncates a long series name in the legend instead of overflowing the card", () => {
    const long = "一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十";
    draw({ type: "chart", kind: "line", series: [
      { name: long, points: points([1, 2, 3, 4, 5, 6, 7]) },
      { name: "B", points: points([2, 3, 4, 5, 6, 7, 8]) },
    ] });
    const name = [...host.querySelectorAll("span")].find((s) => s.textContent === long && s.children.length === 0);
    expect(name?.className).toContain("truncate");
    expect(name?.className).toContain("min-w-0");
  });
});
