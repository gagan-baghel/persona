// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { parseDocument } from "./configuration/contract";
import { REVIEW_REPORT_KEY, reviewReportLab } from "./labs";
import { reviewReportLabsSource } from "./labs-review-report";

afterEach(() => localStorage.clear());

it("offers a browser-local trial that starts off and can be saved and reset", async () => {
  const source = reviewReportLabsSource();
  const { doc } = parseDocument(await source.read());
  expect(doc.values.review_report).toBe(false);
  expect(doc.groups[0].fields[0]).toMatchObject({ default: false, kind: "toggle" });
  expect(doc.groups[0].fields[0].details).toHaveLength(3);
  const listener = vi.fn();
  const unsubscribe = source.subscribe?.(listener);
  try {
    const { doc: enabled } = parseDocument(await source.update({ ...doc, changes: { review_report: true } }));
    expect(enabled.values.review_report).toBe(true);
    expect(reviewReportLab()).toBe(true);
    expect(localStorage.getItem(REVIEW_REPORT_KEY)).toBe("1");
    expect(listener).toHaveBeenCalledTimes(1);
    window.dispatchEvent(new StorageEvent("storage", { key: REVIEW_REPORT_KEY }));
    expect(listener).toHaveBeenCalledTimes(2);
    expect(parseDocument(await source.update({ ...enabled, reset: ["review_report"] })).doc.values.review_report).toBe(false);
    expect(localStorage.getItem(REVIEW_REPORT_KEY)).toBeNull();
  } finally {
    unsubscribe?.();
  }
});
