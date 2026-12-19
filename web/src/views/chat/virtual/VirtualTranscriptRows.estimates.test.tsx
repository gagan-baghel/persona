// @vitest-environment jsdom
// #35601: a hub push that re-renders the chat hands the list a new rows array; the unmeasured rows' estimates must not
// rebuild every exchange's work groups again when their segments did not change.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { forgetMeasuredHeights } from "./height-cache";
import type { VirtualTranscriptRow } from "./types";
import type { Segment } from "../../../lib/turns";

const counted = vi.hoisted(() => ({ calls: 0 }));
vi.mock("../../../lib/work-groups", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../../lib/work-groups")>();
  return { ...actual, workBlocks: (...args: Parameters<typeof actual.workBlocks>) => { counted.calls++; return actual.workBlocks(...args); } };
});
const { VirtualTranscriptRows } = await import("./VirtualTranscriptRows");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const measurements = { sessionKey: "mac/estimates", widthBucket: 20 };
const segments: Segment[] = Array.from({ length: 60 }, (_, index) => ({ id: `seg${index}#0`, steps: [], tools: 0, thoughts: 0, replies: 0, folds: [] }) as unknown as Segment);
const rowsOf = (list: Segment[]): VirtualTranscriptRow[] => list.map((seg) => ({
  key: seg.id, lineId: seg.id, kind: "segment", segment: { identity: seg.id, seg, live: false }, node: <div>{seg.id}</div>,
}));

let scroller: HTMLDivElement;
let root: Root;
beforeEach(() => {
  forgetMeasuredHeights();
  scroller = document.createElement("div");
  Object.defineProperty(scroller, "clientHeight", { configurable: true, value: 600 });
  Object.defineProperty(scroller, "clientWidth", { configurable: true, value: 800 });
  const host = document.createElement("div");
  scroller.append(host);
  document.body.append(scroller);
  root = createRoot(host);
});
afterEach(async () => {
  await act(async () => root.unmount());
  scroller.remove();
});

it("estimates an unchanged exchange once across re-renders, and a changed one again", async () => {
  const draw = (list: Segment[]) => act(async () => root.render(<VirtualTranscriptRows measurements={measurements} rows={rowsOf(list)} scroller={scroller} />));
  await draw(segments);
  const first = counted.calls;
  expect(first).toBeGreaterThan(0);
  await draw(segments);
  await draw(segments);
  expect(counted.calls).toBe(first);
  const changed = [...segments.slice(0, -1), { ...segments.at(-1)!, id: "seg59#0" } as Segment];
  await draw(changed);
  expect(counted.calls).toBe(first + 1);
});
