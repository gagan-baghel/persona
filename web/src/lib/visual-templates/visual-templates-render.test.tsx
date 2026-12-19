// @vitest-environment jsdom
// End-to-end render proof for the six builders through the REAL ViewSections renderer (the same
// pipeline as extension views). This is a test-only harness: no permanent gallery/surface is added,
// so the Core UI placement governance does not apply.
import { act } from "react";
import { useMemo, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ViewSections } from "../../views/extensions/ViewBody";
import { INERT } from "../../views/extensions/view-sections-lazy";
import { resolvePageBindings } from "../view-expr";
import type { UIView } from "../extension-ui";
import type { View } from "../extension-wire";
import {
  causeEffectFlow,
  compareLine,
  dataTable,
  kpiRow,
  mechanismDiagram,
  whatIfCalculator,
} from "./index";

vi.hoisted(() => {
  if (typeof window !== "undefined" && typeof window.matchMedia !== "function") {
    Object.defineProperty(window, "matchMedia", {
      writable: true,
      value: () => ({
        matches: false,
        media: "",
        onchange: null,
        addListener: () => {},
        removeListener: () => {},
        addEventListener: () => {},
        removeEventListener: () => {},
        dispatchEvent: () => false,
      }),
    });
  }
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Harness({ view }: { view: View }) {
  const [model, setModel] = useState<Record<string, unknown>>(() => ({ ...(view.model ?? {}) }));
  const resolved = useMemo(
    () => resolvePageBindings(view as unknown as Record<string, unknown>, model).resolved as unknown as UIView,
    [view, model],
  );
  return (
    <ViewSections
      view={resolved}
      compact
      {...INERT}
      model={model}
      onModelChange={(key, value) => setModel((m) => ({ ...m, [key]: value }))}
    />
  );
}

function samples(): Record<string, View> {
  return {
    kpiRow: kpiRow([
      { label: "Revenue", value: "$128.4k", detail: "+12%", tone: "positive" },
      { label: "Active agents", value: 4821 },
      { label: "Failure rate", value: "1.8%", tone: "positive" },
      { label: "P95 latency", value: "340ms", tone: "caution" },
    ]),
    compareLine: compareLine({
      categories: ["Mon", "Tue", "Wed", "Thu", "Fri"],
      series: [
        { name: "API", values: [120, 132, 141, 138, 152], color: "blue" },
        { name: "Web", values: [80, 92, 88, 101, 104], color: "teal" },
      ],
    }),
    whatIfCalculator: whatIfCalculator({ base: 50000, rate: 7, years: 8 }),
    mechanismDiagram: mechanismDiagram({
      nodes: [
        { id: "ingest", label: "Ingest", color: "blue" },
        { id: "queue", label: "Queue", color: "purple" },
        { id: "worker", label: "Worker", color: "teal" },
        { id: "store", label: "Store", color: "green" },
      ],
      edges: [
        { from: "ingest", to: "queue" },
        { from: "queue", to: "worker" },
        { from: "worker", to: "store" },
      ],
    }),
    causeEffectFlow: causeEffectFlow({
      steps: [
        { title: "Traffic spike" },
        { title: "Pool exhaustion" },
        { title: "Timeouts" },
      ],
    }),
    dataTable: dataTable({
      columns: ["Metric", { title: "Q1", align: "end" }, "Trend"],
      rows: [["Revenue", "$1.2M", "up"]],
    }),
  };
}

let container: HTMLDivElement;
let root: Root;

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(private cb: ResizeObserverCallback) {}
      observe() {
        this.cb([{ contentRect: { width: 320, height: 200 } } as ResizeObserverEntry], this as unknown as ResizeObserver);
      }
      unobserve() {}
      disconnect() {}
    },
  );
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(() => {
  act(() => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

describe("visual templates render through ViewSections", () => {
  it("mounts every template and renders synchronous KPI/table content", async () => {
    const views = samples();
    await act(async () => {
      root.render(
        <div>
          {Object.entries(views).map(([id, view]) => (
            <div key={id} data-render-card={id}>
              <Harness view={view} />
            </div>
          ))}
        </div>,
      );
    });
    expect(container.textContent).toContain("$128.4k");
    expect(container.textContent).toContain("4821");
    expect(container.textContent).toContain("$1.2M");
    // Lazy UI v14 chunk mounts diagrams and controls.
    await vi.waitFor(() => expect(container.querySelectorAll('[data-v14-component="diagram"]').length).toBe(2));
    await vi.waitFor(() => expect(container.querySelectorAll('input[type="range"]').length).toBe(3));
    const safe = /^[MmLlHhVvCcSsQqTtAaZz0-9eE.,+\-\s]+$/;
    const paths = container.querySelectorAll('[data-v14-component="diagram"] svg path');
    expect(paths.length).toBeGreaterThan(3);
    for (const p of paths) expect(safe.test(p.getAttribute("d") ?? "")).toBe(true);
  });

  it("recomputes the what-if KPI on slider input", async () => {
    const view = samples().whatIfCalculator;
    await act(async () => {
      root.render(<Harness view={view} />);
    });
    await vi.waitFor(() => expect(container.querySelector('[title="$85909.31"]')).toBeTruthy());

    const horizon = container.querySelector('input[type="range"][aria-label="Horizon"]') as HTMLInputElement;
    const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setter.call(horizon, "1");
      horizon.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await vi.waitFor(() => expect(container.querySelector('[title="$53500.00"]')).toBeTruthy());
    expect(container.textContent).toContain("After 1 years");
  });
});
