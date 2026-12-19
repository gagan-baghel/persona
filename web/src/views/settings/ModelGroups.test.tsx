// @vitest-environment jsdom
// Settings › Models › Connections › Model groups: folded until opened, with nothing in it the panel groups as it always
// did; a rule is added with its pattern and group, moves up and down, is changed in its row, and comes back with Undo
// after Remove, never at another rule's cost. The focus stays with the rule a control acted on. Kept in this browser.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import { MODEL_GROUP_RULES_MAX } from "../../lib/model-group-rules";
import { toast, type ToastAction } from "../../ui/atoms";
import { modelGroupRules, modelGroupRulesKey, saveModelGroupRules } from "../../ui/model-panel/store";

vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

const { ModelGroups } = await import("./ModelGroups");

let root: Root;
let host: HTMLDivElement;
beforeEach(async () => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  await initI18n("en");
  localStorage.clear();
  saveModelGroupRules([]);
  vi.mocked(toast).mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<ModelGroups />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const disclosure = () => host.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
/** The new rule's field (the last one of its name: a rule being changed has its own above it). */
const input = (label: string) => [...host.querySelectorAll<HTMLInputElement>(`input[aria-label="${label}"]`)].at(-1)!;
const button = (text: string, nth = 0) => [...host.querySelectorAll<HTMLButtonElement>("button")].filter((b) => b.textContent === text)[nth];
/** A rule's row, by its pattern. */
const row = (pattern: string) => host.querySelector<HTMLElement>(`[data-model-group-rule="${pattern}"]`)!;
/** A rule's control: its arrows by their names, Edit and Remove by their words. */
const up = (pattern: string) => row(pattern).querySelector<HTMLButtonElement>(`button[aria-label="${t("settings-modelgroups.up", { pattern })}"]`)!;
const down = (pattern: string) => row(pattern).querySelector<HTMLButtonElement>(`button[aria-label="${t("settings-modelgroups.down", { pattern })}"]`)!;
const word = (pattern: string, key: string) =>
  [...row(pattern).querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.startsWith(t(key)))!;
const edit = (pattern: string) => word(pattern, "settings-modelgroups.edit");
const remove = (pattern: string) => word(pattern, "settings-modelgroups.remove");
const editField = (label: string) => host.querySelector<HTMLInputElement>(`[data-editing] input[aria-label="${label}"]`)!;
const click = (b: HTMLButtonElement) => act(() => b.click());
const key = (el: HTMLElement, k: string) => act(() => void el.dispatchEvent(new KeyboardEvent("keydown", { key: k, bubbles: true })));
const type = (el: HTMLInputElement, value: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
const add = (pattern: string, group: string) => {
  type(input(t("settings-modelgroups.pattern")), pattern);
  type(input(t("settings-modelgroups.group")), group);
  click(button(t("settings-modelgroups.add")));
};
const patterns = () => modelGroupRules().map((r) => r.match);

describe("Model groups", () => {
  it("starts folded with no rules, and opens to an empty list and a new rule's fields", () => {
    expect(disclosure().getAttribute("aria-expanded")).toBe("false");
    expect(disclosure().textContent).toBe(t("settings-modelgroups.title"));
    click(disclosure());
    expect(host.textContent).toContain(t("settings-modelgroups.empty"));
    expect(button(t("settings-modelgroups.add")).disabled).toBe(true);
  });

  it("adds rules in order, says where each goes and how many there are, and is ready for the next one", () => {
    click(disclosure());
    add("  *deepseek* ", "Budget");
    expect(modelGroupRules()).toEqual([{ match: "*deepseek*", group: "Budget" }]);
    expect(input(t("settings-modelgroups.pattern")).value).toBe("");
    expect(document.activeElement).toBe(input(t("settings-modelgroups.pattern")));
    expect(host.textContent).toContain(t("settings-modelgroups.goes_to", { group: "Budget" }));
    expect(host.textContent).not.toContain(t("settings-modelgroups.empty"));
    // Enter adds too
    type(input(t("settings-modelgroups.pattern")), "ds41*");
    type(input(t("settings-modelgroups.group")), "DeepSeek");
    key(input(t("settings-modelgroups.group")), "Enter");
    expect(patterns()).toEqual(["*deepseek*", "ds41*"]);
    expect(disclosure().textContent).toContain(t("settings-modelgroups.count", { count: 2 }));
    expect(JSON.parse(localStorage.getItem(modelGroupRulesKey())!)).toEqual(modelGroupRules());
  });

  it("moves a rule up and down, its row kept, the focus on its arrow or, at the end, on the other one", () => {
    saveModelGroupRules([{ match: "a*", group: "A" }, { match: "b*", group: "B" }, { match: "c*", group: "C" }]);
    click(disclosure());
    expect(up("a*").disabled).toBe(true);
    expect(down("c*").disabled).toBe(true);
    const moved = row("c*");
    click(up("c*"));
    expect(patterns()).toEqual(["a*", "c*", "b*"]);
    expect(row("c*")).toBe(moved);
    expect(document.activeElement).toBe(up("c*"));
    click(up("c*"));
    expect(patterns()).toEqual(["c*", "a*", "b*"]);
    // Move up is off on the first row: the focus goes to Move down
    expect(document.activeElement).toBe(down("c*"));
    click(down("a*"));
    expect(patterns()).toEqual(["c*", "b*", "a*"]);
    expect(document.activeElement).toBe(up("a*"));
    expect(JSON.parse(localStorage.getItem(modelGroupRulesKey())!)).toEqual(modelGroupRules());
  });

  it("changes a rule in its row: Enter keeps it, Escape leaves it as it was, the focus back on its Edit", () => {
    saveModelGroupRules([{ match: "a*", group: "A" }, { match: "b*", group: "B" }]);
    click(disclosure());
    click(edit("b*"));
    expect(editField(t("settings-modelgroups.pattern")).value).toBe("b*");
    expect(editField(t("settings-modelgroups.group")).value).toBe("B");
    expect(document.activeElement).toBe(editField(t("settings-modelgroups.pattern")));
    // an empty pattern can't be kept
    type(editField(t("settings-modelgroups.pattern")), " ");
    expect(button(t("common.save")).disabled).toBe(true);
    type(editField(t("settings-modelgroups.pattern")), " bb* ");
    type(editField(t("settings-modelgroups.group")), "Bee");
    key(editField(t("settings-modelgroups.group")), "Enter");
    expect(modelGroupRules()).toEqual([{ match: "a*", group: "A" }, { match: "bb*", group: "Bee" }]);
    expect(host.querySelector("[data-editing]")).toBeNull();
    expect(document.activeElement).toBe(edit("bb*"));

    click(edit("a*"));
    type(editField(t("settings-modelgroups.pattern")), "zz*");
    key(editField(t("settings-modelgroups.pattern")), "Escape");
    expect(patterns()).toEqual(["a*", "bb*"]);
    expect(document.activeElement).toBe(edit("a*"));

    // Save keeps it too
    click(edit("a*"));
    type(editField(t("settings-modelgroups.group")), "Ay");
    click(button(t("common.save")));
    expect(modelGroupRules()[0]).toEqual({ match: "a*", group: "Ay" });
  });

  it("removes a rule with Undo, which puts it back where it was; the focus goes to the next rule", () => {
    saveModelGroupRules([{ match: "a*", group: "A" }, { match: "b*", group: "B" }, { match: "c*", group: "C" }]);
    click(disclosure());
    click(remove("b*"));
    expect(patterns()).toEqual(["a*", "c*"]);
    expect(document.activeElement).toBe(remove("c*"));
    const [text, tone, action] = vi.mocked(toast).mock.calls[0];
    expect(text).toBe(t("settings-modelgroups.removed", { pattern: "b*" }));
    expect(tone).toBe("ok");
    act(() => (action as ToastAction).run());
    expect(patterns()).toEqual(["a*", "b*", "c*"]);
    // the last rule gone, the focus goes to the new rule's pattern
    click(remove("c*"));
    click(remove("b*"));
    click(remove("a*"));
    expect(modelGroupRules()).toEqual([]);
    expect(document.activeElement).toBe(input(t("settings-modelgroups.pattern")));
  });

  it("Undo puts back exactly the list there was, and never pushes another rule out to make room", () => {
    const most = Array.from({ length: MODEL_GROUP_RULES_MAX }, (_, i) => ({ match: `m${i}*`, group: "G" }));
    saveModelGroupRules(most);
    click(disclosure());
    expect(host.textContent).toContain(t("settings-modelgroups.full", { count: MODEL_GROUP_RULES_MAX }));
    click(remove("m5*"));
    act(() => (vi.mocked(toast).mock.calls[0][2] as ToastAction).run());
    expect(modelGroupRules()).toEqual(most);

    // removed, then the list filled up again before Undo: Undo changes nothing and says why
    click(remove("m5*"));
    const undo = vi.mocked(toast).mock.calls[1][2] as ToastAction;
    const refilled = [...modelGroupRules(), { match: "new*", group: "G" }];
    act(() => saveModelGroupRules(refilled));
    act(() => undo.run());
    expect(modelGroupRules()).toEqual(refilled);
    expect(vi.mocked(toast).mock.calls[2].slice(0, 2)).toEqual([t("settings-modelgroups.full", { count: MODEL_GROUP_RULES_MAX }), "error"]);
  });
});
