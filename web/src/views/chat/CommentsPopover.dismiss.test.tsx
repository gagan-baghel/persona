// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { textQuote } from "../../lib/comments";
import { QuoteBars } from "./ComposerQuoteBars";

const gate = vi.hoisted(() => ({ release: () => {} }));
vi.mock("./CommentsPopover", async (load) => {
  await new Promise<void>((resolve) => { gate.release = resolve; });
  return load();
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;
const comments = [
  { ...textQuote("first passage", undefined), id: "c1", comment: { body: "first note" } },
  { ...textQuote("second passage", undefined), id: "c2", comment: { body: "second note" } },
];

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

it("cancels outside-click and Escape while the popover chunk is pending", async () => {
  await act(async () => root.render(<QuoteBars draftKey="m1/s1" quotes={comments} onRemove={() => {}} />));
  const chip = () => host.querySelector<HTMLButtonElement>("[data-comment-chip]")!;
  const expanded = () => chip().getAttribute("aria-expanded");
  await act(async () => chip().click());
  expect(expanded()).toBe("true");
  act(() => document.dispatchEvent(new Event("pointerdown", { bubbles: true })));
  await vi.waitFor(() => expect(expanded()).toBe("false"));

  await act(async () => chip().click());
  expect(expanded()).toBe("true");
  act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));
  await vi.waitFor(() => expect(expanded()).toBe("false"));

  await act(async () => {
    gate.release();
    await vi.dynamicImportSettled();
  });
  expect(document.querySelector("[data-comment-popover]")).toBeNull();
});
