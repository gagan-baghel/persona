// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { getState } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";
import { InteractionCard } from "./Interactions";

const { read, answer } = vi.hoisted(() => ({ read: vi.fn(), answer: vi.fn() }));
vi.mock("../../lib/api", async (original) => ({ ...await original<typeof import("../../lib/api")>(), api: read }));
vi.mock("../../lib/ops", () => ({ apiOp: answer }));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
const plan: Interaction = {
  id: "garden-v2", kind: "plan", tool_name: "ExitPlanMode", machine_id: "m", session_id: "s",
  created_at: "2026-11-20T10:00:00.123456789Z", plan_then: "acceptEdits",
  plan: "## Path\n\nMove the path to the east.\n\n## Planting\n\nKeep the herbs by the gate.",
};
const earlier: Interaction = {
  ...plan, id: "garden-v1", created_at: "2026-11-20T10:00:00.123456788Z",
  plan: "## Path\n\nKeep the path to the west.\n\n## Planting\n\nKeep the herbs by the gate.",
};
const history = (...cards: Interaction[]) => ({ interactions: cards.map((interaction) => ({ interaction, status: "resolved" })) });

let host: HTMLDivElement;
let root: Root;
beforeEach(() => {
  read.mockReset().mockResolvedValue(history());
  answer.mockReset().mockResolvedValue({});
  window.matchMedia ??= ((media: string) => ({ matches: false, media, addEventListener() {}, removeEventListener() {} })) as typeof window.matchMedia;
  Object.assign(getState(), { sessions: { m: [{ machine_id: "m", session_id: "s" } as Session] }, interactions: [], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const show = (ix = plan) => act(async () => root.render(<InteractionCard ix={ix} />));
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]')!;
const button = (text: string, scope: ParentNode = host) => [...scope.querySelectorAll("button")].find((el) => el.textContent === text)!;
const click = (el: HTMLElement) => act(async () => { el.click(); await vi.dynamicImportSettled(); });
const input = (el: HTMLInputElement | HTMLTextAreaElement, text: string) => act(() => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, text);
  el.dispatchEvent(new Event("input", { bubbles: true }));
});
const details = () => host.querySelector<HTMLButtonElement>('[data-testid="plan-details"]')!;
const compare = (scope: ParentNode = host) => button(t("chat-interactions.plan_compare"), scope);
const section = (index: number) => dialog().querySelectorAll<HTMLElement>("[data-plan-section]")[index];
const closeDetails = () => click(dialog().querySelector<HTMLButtonElement>(`button[aria-label="${t("ui-atoms.close")}"]`)!);
const note = async (index: number, value: string) => {
  await click(section(index).querySelector("button")!);
  input(section(index).querySelector("textarea")!, value);
  await click(button(t("common.save"), section(index)));
};

it("sends section notes in plan order with optional general feedback and keeps them on a failed send", async () => {
  await show();
  expect(document.querySelector("[data-plan-section]")).toBeNull();
  await click(details());
  await note(1, "Keep room for mint.");
  await note(0, "  Use a wider path.  ");
  expect(section(0).textContent).toContain("Use a wider path.");
  await closeDetails();
  expect(host.querySelector("[data-plan-notes]")?.textContent).toContain(t("chat-interactions.plan_notes", { count: 2 }));

  // The card shortcut must not approve over the user's saved notes.
  act(() => host.querySelector("[data-card-keys]")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })));
  expect(answer).not.toHaveBeenCalled();
  await click(button(t("chat-interactions.request_changes")));
  const send = button(t("chat-interactions.reject"));
  expect(send.disabled).toBe(false);
  input(host.querySelector("input")!, "  Keep the current budget. ");
  answer.mockRejectedValueOnce(new Error("Try again"));
  await click(send);
  const feedback = [t("chat-interactions.plan_notes", { count: 2 }), "> 1. Path\n\nUse a wider path.", "> 2. Planting\n\nKeep room for mint.", `${t("chat-interactions.plan_more_feedback")}\n\nKeep the current budget.`].join("\n\n");
  expect(answer).toHaveBeenLastCalledWith("/interactions/garden-v2/resolve", expect.objectContaining({ json: { approve: false, feedback } }));
  expect(host.querySelector<HTMLInputElement>("input")?.value).toBe("  Keep the current budget. ");
  expect(host.querySelector("[data-plan-notes]")?.textContent).toContain(t("chat-interactions.plan_notes", { count: 2 }));
  await click(send);
  expect(answer).toHaveBeenCalledTimes(2);
  expect(answer).toHaveBeenLastCalledWith("/interactions/garden-v2/resolve", expect.objectContaining({ json: { approve: false, feedback } }));
});

it("edits and removes notes, then keeps the original free-text request", async () => {
  await show({ ...plan, plan: "Move the path.\n\nKeep the herbs by the gate." });
  await click(details());
  await note(1, "Add mint.");
  await note(1, "Add basil.");
  expect(section(1).textContent).toContain("Add basil.");
  await click(section(1).querySelector("button")!);
  await click(button(t("chat-interactions.plan_remove_note"), section(1)));
  await closeDetails();

  expect(host.querySelector("[data-plan-notes]")).toBeNull();
  expect(button(t("chat-interactions.approve"))).toBeDefined();
  await click(button(t("chat-interactions.request_changes")));
  const field = host.querySelector("input")!;
  input(field, "  Add rosemary. ");
  await act(async () => { field.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, isComposing: true })); });
  expect(answer).not.toHaveBeenCalled();
  await act(async () => { field.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true })); });
  expect(answer).toHaveBeenCalledWith("/interactions/garden-v2/resolve", expect.objectContaining({ json: { approve: false, feedback: "Add rosemary." } }));
});

it("keeps reference links and fenced headings in their original Markdown sections", async () => {
  await show({ ...plan, plan: "Path\n====\n\nRead [the notes][garden].\n\n```text\n# A label in the drawing\n```\n\n## Planting\n\n[garden]: https://example.com/garden\n\nPlant herbs." });
  await click(details());
  expect(dialog().querySelectorAll("[data-plan-section]")).toHaveLength(2);
  expect(section(0).querySelector("a")?.getAttribute("href")).toBe("https://example.com/garden");
  expect(section(0).querySelector("code")?.textContent).toContain("# A label in the drawing");
  expect(section(1).querySelector("h2")?.textContent).toBe("Planting");
});

it("keeps notes on their own section when a long plan is parsed in separate parts", async () => {
  const detail = "Set wide pavers by the gate. ".repeat(9_000).trimEnd();
  await show({ ...plan, plan: `## Entry path\n\nUse pavers.\n\n${detail}\n\n## Planting\n\nPut mint in pots.` });
  await click(details());
  expect(dialog().querySelectorAll("[data-plan-section]")).toHaveLength(2);
  await note(1, "Leave room for sage.");
  await note(0, "Use wider pavers.");
  expect(section(0).textContent).toContain("Use wider pavers.");
  expect(section(0).textContent).not.toContain("Leave room for sage.");
  expect(section(1).textContent).toContain("Leave room for sage.");
  expect(section(1).textContent).not.toContain("Use wider pavers.");
});

it("does not carry saved notes over to a new occurrence of the same plan card", async () => {
  await show();
  await click(details());
  await note(0, "Use wider pavers.");
  await closeDetails();
  expect(host.querySelector("[data-plan-notes]")).toBeTruthy();
  await show({ ...plan, created_at: "2026-11-20T10:10:00Z" });
  expect(host.querySelector("[data-plan-notes]")).toBeNull();
  expect(button(t("chat-interactions.approve"))).toBeDefined();
});

it("compares with the closest earlier plan in the same conversation and toggles back to the plan", async () => {
  read.mockResolvedValue(history({ ...earlier, session_id: "other", plan: "Unrelated" },
    { ...earlier, id: "later", created_at: "2026-11-20T11:00:00Z", plan: "Future" }, earlier,
    { ...earlier, id: "oldest", created_at: "2026-11-20T09:00:00Z", plan: "Oldest" }));
  await show(plan);
  expect(read).toHaveBeenCalledWith("/interactions/history", expect.objectContaining({ query: expect.objectContaining({
    machine_id: "m", session_id: "s", kind: "plan", before: plan.created_at, before_id: plan.id,
  }) }));
  expect(document.querySelector("[data-plan-diff]")).toBeNull();
  await click(compare());
  const removed = dialog().querySelector('[data-plan-diff="del"]');
  const added = dialog().querySelector('[data-plan-diff="add"]');
  expect([removed?.firstElementChild?.textContent, removed?.lastElementChild?.textContent]).toEqual(["-", "Keep the path to the west."]);
  expect([added?.firstElementChild?.textContent, added?.lastElementChild?.textContent]).toEqual(["+", "Move the path to the east."]);
  expect(dialog().textContent).not.toContain("Unrelated");
  expect(dialog().textContent).not.toContain("Future");
  expect(dialog().textContent).not.toContain("Oldest");
  await click(button(t("chat-interactions.plan_back"), dialog()));
  expect(dialog().querySelector("[data-plan-diff]")).toBeNull();
  expect(section(0).textContent).toContain("Move the path to the east.");
});

it("leaves comparison out when the previous plan is identical, even when an older one differs", async () => {
  read.mockResolvedValue(history({ ...earlier, plan: plan.plan }, { ...earlier, id: "older", created_at: "2026-11-19T10:00:00Z" }));
  await show();
  expect(compare()).toBeUndefined();
  await show({ ...plan, id: "new-session", session_id: "new" });
  expect(compare()).toBeUndefined();
});
