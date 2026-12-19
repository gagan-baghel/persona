// @vitest-environment jsdom
// A plan started with plan_then goes on in that recorded mode (#3784): the card names it, offers no competing approval
// modes, and both its Approve button and Enter send it. A plan without the field keeps the existing choices and default.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const calls = vi.hoisted(() => [] as { path: string; body: Record<string, unknown> }[]);
vi.mock("../../lib/ops", () => ({
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    calls.push({ path, body: init.json });
    return {};
  }),
}));
import { InteractionCard } from "./Interactions";
import { t } from "../../i18n";
import { modeTitle } from "../../lib/session-actions";
import { getState } from "../../lib/store";
import type { Interaction, Session } from "../../lib/types";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Parse the newer wire field instead of asserting it into Interaction: this must reach the old card at runtime.
const planWithThen = JSON.parse(
  '{"id":"pl_then","machine_id":"m","session_id":"s","kind":"plan","tool_name":"ExitPlanMode","plan":"1. Finish the work","plan_then":"bypassPermissions"}',
) as Interaction;
const planWithAutoThen = { ...planWithThen, id: "pl_auto", plan_then: "auto" };
const legacyPlan = JSON.parse(
  '{"id":"pl_legacy","machine_id":"m","session_id":"s","kind":"plan","tool_name":"ExitPlanMode","plan":"1. Finish the work"}',
) as Interaction;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
const show = (ix: Interaction) => act(() => root.render(<InteractionCard ix={ix} />));
const approve = () => [...host.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("chat-interactions.approve"))!;
/** Every control on the card that approves: the mode rows and the footer's Approve. */
const approvals = () => [...host.querySelectorAll<HTMLButtonElement>("button")]
  .filter((b) => b.dataset.planMode !== undefined || b.textContent?.startsWith(t("chat-interactions.approve")));
/** The approval modes as rows on the card (#23693). */
const modeRows = () => [...host.querySelectorAll<HTMLButtonElement>("[data-plan-mode]")];
/** Approve where the hub recorded the mode; undefined where the rows carry the approval instead. */
const approveButton = () => [...host.querySelectorAll<HTMLButtonElement>("button:not([data-plan-mode])")]
  .find((b) => b.textContent?.startsWith(t("chat-interactions.approve")));

beforeEach(() => {
  calls.length = 0;
  Object.assign(getState(), { sessions: { m: [{ machine_id: "m", session_id: "s" } as Session] }, interactions: [], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("a plan card with a recorded following mode (#3784)", () => {
  it("shows plan_then by its mode name and offers no conflicting approval-mode menu", () => {
    show(planWithThen);
    expect(host.textContent).toContain(modeTitle("bypassPermissions"));
    expect(approvals()).toHaveLength(1);
  });

  it("treats auto as a fixed following mode", async () => {
    show(planWithAutoThen);
    expect(host.textContent).toContain(modeTitle("auto"));
    expect(approvals()).toHaveLength(1);
    act(() => approve().click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/pl_auto/resolve", body: { approve: true, mode: "auto" } }]);
  });

  it.each(["the Approve button", "Enter"] as const)("approves with plan_then from %s", async (action) => {
    show(planWithThen);
    if (action === "the Approve button") {
      act(() => approve().click());
    } else {
      const card = host.querySelector<HTMLElement>("[data-card-keys]")!;
      act(() => card.focus());
      act(() => card.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })));
    }
    await flush();
    expect(calls).toEqual([{ path: "/interactions/pl_then/resolve", body: { approve: true, mode: "bypassPermissions" } }]);
  });
});

describe("a plan card without a recorded following mode", () => {
  it("offers the three approval modes as rows, each saying what it allows (#23693)", () => {
    show(legacyPlan);
    // no blanket Approve and no ▾: what an approval allows is read before it is given
    expect(approveButton()).toBeUndefined();
    expect(modeRows().map((row) => row.dataset.planMode)).toEqual(["default", "acceptEdits", "bypassPermissions"]);
    // each row carries its mode's words and what that mode allows
    expect(modeRows()[0].textContent).toBe(t("chat-interactions.mode_default") + t("chat-interactions.recommended") + t("chat-interactions.mode_default_means"));
    expect(modeRows()[1].textContent).toBe(t("chat-interactions.mode_accept_edits") + t("chat-interactions.mode_accept_edits_means"));
    expect(modeRows()[2].textContent).toBe(t("chat-interactions.mode_bypass") + t("chat-interactions.mode_bypass_means"));
  });

  it("approves with the mode of the row pressed (#23693)", async () => {
    show(legacyPlan);
    act(() => modeRows().find((row) => row.dataset.planMode === "default")!.click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/pl_legacy/resolve", body: { approve: true, mode: "default" } }]);
  });

  it("offers the rows behind one action where they would not fit above the answer row, never cut or smaller (#23693)", async () => {
    // laid out in a dock with less room than the rows need (jsdom lays nothing out): the box 120 px, its answer row 40 px,
    // the three rows 200 px
    host.style.overflowY = "auto";
    const size = (el: HTMLElement, what: "offset" | "client") =>
      what === "client" ? (el === host ? 120 : 0) : el.hasAttribute("data-plan-modes") ? 200 : el.hasAttribute("data-card-actions") ? 40 : 0;
    const offset = vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) { return size(this, "offset"); });
    const client = vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockImplementation(function (this: HTMLElement) { return size(this, "client"); });
    try {
      show(legacyPlan);
      const choose = () => host.querySelector<HTMLButtonElement>('[data-testid="plan-choose-mode"]');
      expect(modeRows()).toHaveLength(0);
      expect(choose()?.textContent).toBe(t("chat-interactions.choose_mode"));
      expect(choose()?.getAttribute("aria-expanded")).toBe("false");
      // pressed: the whole plan and its rows in a sheet (no side panel on this page), a row there approves
      act(() => choose()!.click());
      const sheet = document.querySelector<HTMLElement>("[role=dialog]")!;
      expect(sheet.textContent).toContain("Finish the work");
      const rows = [...sheet.querySelectorAll<HTMLButtonElement>("[data-plan-mode]")];
      expect(rows.map((row) => row.dataset.planMode)).toEqual(["default", "acceptEdits", "bypassPermissions"]);
      expect(rows.every((row) => row.className.includes("min-h-11"))).toBe(true);
      act(() => rows[1].click());
      await flush();
      expect(calls).toEqual([{ path: "/interactions/pl_legacy/resolve", body: { approve: true, mode: "acceptEdits" } }]);
    } finally {
      offset.mockRestore();
      client.mockRestore();
      host.style.overflowY = "";
    }
  });

  it("still approves once where the hub recorded the mode that follows (#23693)", async () => {
    show(planWithThen);
    expect(modeRows()).toHaveLength(0); // never a competing set beside the recorded mode
    act(() => approve().click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/pl_then/resolve", body: { approve: true, mode: "bypassPermissions" } }]);
  });
});
