// @vitest-environment jsdom
// The Overview charts reach the extension chart engine only through view-sections-lazy's idle lazyPage; this test
// preloads that chart chunk directly (ExtensionChart.preload) and asserts the wrapper draws the real SVG chart
// (with its ARIA summary and sr-only table) rather than the ChartFrame placeholder.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { UIItem } from "../../../lib/extension-ui";
import { ExtensionChart } from "../../extensions/view-sections-lazy";
import { OverviewChart } from "./OverviewChart";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.IS_REACT_ACT_ENVIRONMENT = true;
  g.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };
  g.matchMedia ??= (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} });
  // jsdom has no layout: the chart draws its SVG only once useWidth reports a width
  Object.defineProperty(HTMLElement.prototype, "clientWidth", { configurable: true, get: () => 360 });
});

const item: UIItem = {
  type: "chart",
  kind: "bar",
  stacked: true,
  title: "D1 chart",
  unit: "%",
  series: [
    { name: "sent", points: [{ label: "Mon", value: 1 }, { label: "Tue", value: 2 }] },
    { name: "held", points: [{ label: "Mon", value: 3 }, { label: "Tue", value: 4 }] },
  ],
};

let host: HTMLDivElement;
let root: Root | undefined;

afterEach(() => {
  if (root) {
    const r = root;
    act(() => r.unmount());
  }
  host?.remove();
});

describe("OverviewChart", () => {
  it("renders the lazy ExtensionChart engine for a validated spec", async () => {
    // preload only the chart's own idle chunk (the same one the idle preload fetches); the global loadPages() would
    // also fan out to ViewBody's chunk and race an unrelated circular module init in this worker.
    await ExtensionChart.preload();
    host = document.createElement("div");
    document.body.append(host);
    const r = createRoot(host);
    root = r;
    await act(async () => { r.render(<OverviewChart item={item} />); });
    for (let i = 0; i < 300 && !host.querySelector("svg[role='img']"); i++) {
      await act(async () => { await new Promise((ok) => setTimeout(ok, 10)); });
    }
    const svg = host.querySelector("svg[role='img']");
    expect(svg).not.toBeNull();
    expect(svg!.getAttribute("aria-label")).toContain("D1 chart");
    // the engine's screen-reader table carries the labels and values
    expect(host.querySelector(".sr-only")?.textContent).toContain("Mon");
    expect(host.querySelector("[data-overview-chart-placeholder]")).toBeNull();
  }, 30_000);
});
