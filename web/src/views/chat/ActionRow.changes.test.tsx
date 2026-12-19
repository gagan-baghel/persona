// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { t } from "../../i18n";
import { closePanel, getPanel, ReadOnlyFileContext } from "../../lib/panel";
import type { Item } from "../../lib/types";
import type { ToolStep } from "../../lib/work-groups";
import { ActionRow, DIFF_FOLD_LINES } from "./ActionRow";
import { forgetExpanded } from "./expanded";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  forgetExpanded();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => closePanel());
});
afterEach(() => {
  act(() => closePanel());
  act(() => root.unmount());
  host.remove();
  forgetExpanded();
});

const edit = (input: Record<string, unknown>, name = "Edit"): Item => ({
  id: "e1#0", seq: 1, role: "assistant", kind: "tool_use", tool_name: name, tool_use_id: "call-e1", tool_input: { file_path: "/work/a.ts", ...input },
});
const result = (extra: Partial<Item> = {}): Item => ({ id: "r1#0", seq: 2, role: "user", kind: "tool_result", tool_use_id: "call-e1", text: "ok", ...extra });
const draw = (use: Item, res?: Item) => {
  const step: ToolStep = { kind: "tool", id: use.id, use, result: res, images: [] };
  act(() => root.render(<ActionRow step={step} mid="m" sid="s" />));
};
const row = () => host.querySelector<HTMLButtonElement>("[data-action-row] > button")!;
const side = () => host.querySelector<HTMLButtonElement>("[data-open-changes]");
const lines = () => host.querySelectorAll("[data-edit-diff] [data-diff-line]");

it("an edit row folds its diff in place, and its own button opens the call in the changes side panel, not a modal", async () => {
  draw(edit({ old_string: "old", new_string: "new" }), result());
  // folded at first: the row counts the lines, no diff under it
  expect(row().getAttribute("aria-expanded")).toBe("false");
  expect(host.textContent).toContain("+1");
  expect(lines()).toHaveLength(0);

  await act(async () => { row().click(); });
  expect(row().getAttribute("aria-expanded")).toBe("true");
  expect([...lines()].map((l) => l.getAttribute("data-diff-line"))).toEqual(["del", "add"]);
  expect(getPanel()).toBeNull();
  await act(async () => { row().click(); });
  expect(row().getAttribute("aria-expanded")).toBe("false");

  // the row stays the one button directly under the row's box: scripts and tests find it as `[data-action-row] > button`
  expect(host.querySelectorAll("[data-action-row] > button")).toHaveLength(1);
  expect(side()!.getAttribute("aria-label")).toBe(`${t("chat-actionrow.open_side")} · a.ts`);
  await act(async () => { side()!.click(); });
  expect(getPanel()).toEqual({ kind: "changes", mid: "m", sid: "s", at: { path: "/work/a.ts", call: "call-e1" } });
  expect(document.querySelector('[role="dialog"]')).toBeNull();
});

it("a long edit opens its first lines, says how many it left out, and offers the side panel under them", async () => {
  const content = Array.from({ length: DIFF_FOLD_LINES + 9 }, (_, i) => `line ${i + 1}`).join("\n");
  draw(edit({ content }, "Write"), result());
  expect(host.textContent).toContain(`+${DIFF_FOLD_LINES + 9}`);
  await act(async () => { row().click(); });
  expect(lines()).toHaveLength(DIFF_FOLD_LINES);
  const gaps = host.querySelectorAll("[data-edit-diff] [data-diff-gap]");
  expect(gaps[gaps.length - 1].textContent).toContain(t("chat-actionrow.diff_skipped", { count: 9 }));
  const under = [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => !b.hasAttribute("data-open-changes") && b.textContent === t("chat-actionrow.open_side"))!;
  await act(async () => { under.click(); });
  expect(getPanel()).toMatchObject({ kind: "changes", at: { path: "/work/a.ts", call: "call-e1" } });
});

it("a short edit opens whole, with no line count left out and no second button", async () => {
  draw(edit({ old_string: "a\nb", new_string: "a\nc" }), result());
  await act(async () => { row().click(); });
  expect(host.querySelector("[data-edit-diff] [data-diff-gap]")).toBeNull();
  expect([...host.querySelectorAll("button")].filter((b) => b.textContent === t("chat-actionrow.open_side"))).toHaveLength(0);
});

it("a failed edit says why when opened, and offers no side panel, where it never landed", async () => {
  draw(edit({ old_string: "old", new_string: "new" }), result({ is_error: true, text: "String to replace not found in file." }));
  expect(side()).toBeNull();
  await act(async () => { row().click(); });
  expect(host.querySelector("[data-inline-detail]")!.textContent).toContain("String to replace not found in file.");
  expect(lines()).toHaveLength(2);
  expect(getPanel()).toBeNull();
});

it("an edit still running has no side panel button yet, and opens in place", async () => {
  draw(edit({ old_string: "old", new_string: "new" }));
  expect(side()).toBeNull();
  await act(async () => { row().click(); });
  expect(lines()).toHaveLength(2);
});

it("a read-only view opens the whole diff in place, with no side panel to send it to", async () => {
  const content = Array.from({ length: DIFF_FOLD_LINES + 5 }, (_, i) => `line ${i + 1}`).join("\n");
  const step: ToolStep = { kind: "tool", id: "e1#0", use: edit({ content }, "Write"), result: result(), images: [] };
  act(() => root.render(<ReadOnlyFileContext.Provider value={true}><ActionRow step={step} mid="m" sid="s" /></ReadOnlyFileContext.Provider>));
  expect(side()).toBeNull();
  await act(async () => { row().click(); });
  expect(lines()).toHaveLength(DIFF_FOLD_LINES + 5);
  expect(host.querySelector("[data-edit-diff] [data-diff-gap]")).toBeNull();
});
