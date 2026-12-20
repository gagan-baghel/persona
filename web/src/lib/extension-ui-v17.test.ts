// UI v17 chart fields as read by extension Views and fenced persona-view assistant cards.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { assistantView } from "./assistant-view";
import { NATIVE_UI_VERSION } from "./extension-view-cache";
import { readView, UI_VERSION, uiContext, type UIItem } from "./extension-ui";
import { pointText } from "./extension-ui-presentation";

const example = (rel: string) => JSON.parse(readFileSync(new URL(`../../../schema/extension/examples/${rel}`, import.meta.url), "utf8"));
const itemOf = (raw: unknown): UIItem => readView({ sections: [{ items: [raw] }] }).sections[0].items[0];

describe("UI 17: chart contract reading and version reporting", () => {
  it("advertises UI v18 across HTTP and native stream views", () => {
    expect(UI_VERSION).toBe(18);
    expect(uiContext().ui_version).toBe(18);
    expect(NATIVE_UI_VERSION).toBe(18);
  });

  it("parses the official View.v17-chart-annotations.json example completely", () => {
    const item = itemOf(example("View.v17-chart-annotations.json").sections[0].items[0]);
    expect(item).toMatchObject({
      type: "chart", kind: "bar", unit: "steps", right_unit: "h",
      reference_lines: [{ value: 8000, label: "Goal", tone: "positive" }],
      reference_bands: [{ from: 7, to: 9, label: "Normal", tone: "positive", axis: "right" }],
    });
    expect(item.series?.[0].points[1]).toMatchObject({ label: "Tue", value: 0, missing: true });
    expect(item.series?.[1]).toMatchObject({ name: "Sleep", kind: "line", axis: "right" });
  });

  it("keeps a missing point whose value was omitted, normalizes it after the drawable gate, and reads a dash", () => {
    const view = assistantView("persona-view", JSON.stringify({
      sections: [{ items: [{ type: "chart", kind: "line", unit: "kg", series: [{ name: "Weight", points: [{ label: "Mon", value: 68 }, { label: "Tue", missing: true }] }] }] }],
    }));
    const item = view?.sections[0]?.items[0];
    const missing = item?.series?.[0]?.points[1];
    expect(view?.sections).toHaveLength(1);
    expect(item?.type).toBe("chart");
    expect(missing).toMatchObject({ label: "Tue", value: 0, missing: true });
    expect(missing && pointText(missing, item.unit)).toBe("—");
    expect(missing && pointText(missing, item.unit)).not.toBe("0 kg");
  });

  it("passes every v17 field through the assistant persona-view parser", () => {
    const raw = example("View.v17-chart-annotations.json");
    const view = assistantView("persona-view", JSON.stringify(raw));
    expect(view?.sections[0].items[0]).toMatchObject({
      right_unit: "h",
      reference_lines: [{ value: 8000 }],
      reference_bands: [{ from: 7, to: 9, axis: "right" }],
      series: [{ points: [{}, { missing: true }, {}] }, { kind: "line", axis: "right" }],
    });
  });

  it("keeps a chart whose every point is missing so the renderer can show graceful gaps", () => {
    const item = itemOf({ type: "chart", kind: "line", series: [{ points: [{ label: "a", value: 0, missing: true }, { label: "b", value: 0, missing: true }] }] });
    expect(item.series?.[0].points.map((p) => p.missing)).toEqual([true, true]);
  });

  it("drops unreadable annotations, normalizes tones and caps line and band counts", () => {
    const item = itemOf({
      type: "chart", kind: "line", right_unit: 42,
      reference_lines: [
        ...Array.from({ length: 10 }, (_, value) => ({ value, label: String(value), tone: "not-a-tone", axis: "middle" })),
        { value: Number.NaN },
      ],
      reference_bands: [
        ...Array.from({ length: 8 }, (_, i) => ({ from: i, to: i + 1 })),
        { from: 5, to: 5 }, { from: Number.NaN, to: 8 },
      ],
      series: [{ kind: "candlestick", axis: "middle", points: [{ label: "a", value: 0, missing: "yes" }] }],
    });
    expect(item.right_unit).toBeUndefined();
    expect(item.reference_lines).toHaveLength(8);
    expect(item.reference_lines?.[0]).toMatchObject({ tone: "neutral" });
    expect(item.reference_lines?.[0].axis).toBeUndefined();
    expect(item.reference_bands).toHaveLength(6);
    expect(item.series?.[0].kind).toBeUndefined();
    expect(item.series?.[0].axis).toBeUndefined();
    expect(item.series?.[0].points[0].missing).toBeUndefined();
  });

  it("strips v17-only fields from chart kinds that do not accept them", () => {
    const item = itemOf({
      type: "chart", kind: "donut", right_unit: "bpm", reference_lines: [{ value: 2 }], reference_bands: [{ from: 1, to: 2 }],
      series: [{ kind: "line", axis: "right", points: [{ label: "a", value: 1, missing: true }, { label: "b", value: 2 }] }],
    });
    expect(item.right_unit).toBeUndefined();
    expect(item.reference_lines).toBeUndefined();
    expect(item.reference_bands).toBeUndefined();
    expect(item.series?.[0].kind).toBeUndefined();
    expect(item.series?.[0].axis).toBeUndefined();
    expect(item.series?.[0].points[0].missing).toBeUndefined();
  });

  it("leaves an old single-axis chart's parsed shape unchanged", () => {
    const raw = { type: "chart", kind: "line", title: "Weight", unit: "kg", series: [{ name: "Weight", points: [{ label: "Mon", value: 68.2 }, { label: "Tue", value: 67.9 }] }] };
    expect(itemOf(raw)).toEqual(raw);
  });

  it("reads a chart without mutating the payload it was given", () => {
    const raw = { type: "chart", kind: "line", series: [{ points: [{ label: "a", value: 1, missing: true }, { label: "b", value: 2 }] }] };
    const before = JSON.parse(JSON.stringify(raw));
    const item = itemOf(raw);
    expect(raw).toEqual(before);
    expect(item.series?.[0].points[0]).toMatchObject({ value: 1, missing: true });
    expect(item.series?.[0].points[1].missing).toBeUndefined();
  });
});
