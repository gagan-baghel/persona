// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readView } from "../../lib/extension-ui";
import { resolvePageBindings } from "../../lib/view-expr";
import { INERT, ViewSections } from "./ViewBody";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
});

const columns = [{ title: "Batch" }, { title: "Time", align: "end" }];

describe("UI v15 tables", () => {
  let host: HTMLDivElement;
  let root: Root;
  const onPress = vi.fn();

  beforeEach(() => {
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    onPress.mockClear();
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });

  function render(item: Record<string, unknown>, readOnly?: boolean, model?: Record<string, string>) {
    const raw = { sections: [{ items: [{ type: "table", columns, ...item }] }] };
    const view = readView(model ? resolvePageBindings(raw, model).resolved : raw);
    act(() => root.render(<ViewSections view={view} {...INERT} onPress={onPress} readOnly={readOnly} />));
  }

  const displayedRows = () => [...host.querySelectorAll("tbody tr")];
  const batchOrder = () => displayedRows().map((row) => row.firstElementChild?.textContent);
  const header = (column: number) => host.querySelectorAll("th")[column];
  const sortBy = (column: number) => act(() => header(column).querySelector("button")!.click());

  it("cycles source, ascending, descending and source order within a numeric column", () => {
    const item = {
      sortable: true,
      rows: [["A", "10"], ["B", "2"], ["C", "-2.5"], ["D", "2.00"], ["E", ""]],
      cell_styles: [
        { row: 0, col: 1, tone: "caution", badge: { text: "Estimated", tone: "caution" } },
        { row: 2, col: 1, tone: "positive" },
      ],
    };
    const source = structuredClone(item);
    render(item);
    const originalA = displayedRows()[0];
    const originalC = displayedRows()[2];
    expect(batchOrder()).toEqual(["A", "B", "C", "D", "E"]);
    expect(header(1).getAttribute("aria-sort")).toBeNull();

    sortBy(1);
    expect(batchOrder()).toEqual(["C", "B", "D", "A", "E"]);
    expect(header(1).getAttribute("aria-sort")).toBe("ascending");
    expect(displayedRows()[3]).toBe(originalA);
    const estimate = displayedRows()[3].lastElementChild!;
    expect(estimate.classList.contains("text-orange")).toBe(true);
    expect(estimate.querySelector(".bg-orange-tint")?.textContent).toBe("Estimated");
    expect(displayedRows()[0]).toBe(originalC);
    expect(displayedRows()[0].lastElementChild?.classList.contains("text-green")).toBe(true);
    expect(displayedRows()[1].lastElementChild?.querySelector("span")).toBeNull();

    sortBy(1);
    expect(batchOrder()).toEqual(["A", "B", "D", "C", "E"]);
    expect(header(1).getAttribute("aria-sort")).toBe("descending");
    sortBy(1);
    expect(batchOrder()).toEqual(["A", "B", "C", "D", "E"]);
    expect(header(1).getAttribute("aria-sort")).toBeNull();
    expect(onPress).not.toHaveBeenCalled();
    expect(item).toEqual(source);
  });

  it("uses lexicographical order for mixed data and starts each new column ascending", () => {
    render({ sortable: true, rows: [["Peach", "2"], ["Apple", "10"], ["Banana", "02b"]] });
    sortBy(1);
    expect(batchOrder()).toEqual(["Banana", "Apple", "Peach"]);
    sortBy(0);
    expect(batchOrder()).toEqual(["Apple", "Banana", "Peach"]);
    expect(header(0).getAttribute("aria-sort")).toBe("ascending");
    expect(header(1).getAttribute("aria-sort")).toBeNull();
  });

  it("keeps legacy columns and read-only columns static while rendering literal styles", () => {
    const rows = [["Sample", "10"]];
    render({ caption: "Run times", rows });
    expect(host.querySelector("caption")?.textContent).toBe("Run times");
    expect(header(1).textContent).toBe("Time");
    expect(header(1).querySelector("button")).toBeNull();

    render({ rows, sortable: true, cell_styles: [{ row: 0, col: 0, badge: { text: "Tested", color: "blue" } }] }, true);
    expect(host.querySelector("thead button")).toBeNull();
    expect(displayedRows()[0].firstElementChild?.textContent).toBe("SampleTested");
  });

  it("supports bound badge text and tone without changing the original style", () => {
    const item = {
      sortable: true,
      rows: [["Trial", "20"], ["Control", "10"]],
      cell_styles: [{ row: 0, col: 0, badge: { text: { $expr: ["get", "status"] }, tone: { $expr: ["get", "tone"] } } }],
    };
    const source = structuredClone(item);
    render(item, false, { status: "Pending", tone: "caution" });
    sortBy(1);
    expect(displayedRows()[1].querySelector(".bg-orange-tint")?.textContent).toBe("Pending");
    render(item, false, { status: "Ready", tone: "positive" });
    expect(displayedRows()[1].querySelector(".bg-green-tint")?.textContent).toBe("Ready");
    expect(item).toEqual(source);
  });
});
