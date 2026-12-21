// @vitest-environment jsdom
// A question card in the shared card shell (#23278, as a decision is since #23243): its header says what it asks of you
// ("Question") and where it comes from — the question's own header when the card names no source — never the topic in
// the kind's place; its options are the decision's rows: a filled row each, the recommended one ringed, what an option
// leads to beside its label when it fits and on the next line when not, never cut, and no "›" (a press answers).
// "Leave to computer" stays in its header (#23385); Skip sits beside the answer controls; View in Chat is in the ⋯.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const ops = vi.hoisted(() => ({ calls: [] as { path: string; body: Record<string, unknown> }[], fail: false, hold: false }));
// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    ops.calls.push({ path, body: init.json });
    if (ops.hold) await new Promise(() => {});
    if (ops.fail) throw new Error("hub away");
    return {};
  }),
}));

import { PendingCards } from "./Interactions";
import { DecisionPager } from "../assistant/DecisionPager";
import { useDecisionPager } from "../assistant/decision-dock";
import { getState, reset, upsertSession, useStore } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const longEffect = "Runs the whole smoke suite against staging first, which takes about twenty minutes, then ships if it passes";
// as a terminal's AskUserQuestion reaches the hub (node hooks): cancellable, and handed back to the terminal
const question = {
  id: "ix_shell_question",
  machine_id: "box",
  session_id: "agent",
  kind: "question",
  tool_name: "AskUserQuestion",
  can_cancel: true,
  questions: [{
    header: "Deploy",
    question: "Ship to staging first, or straight to production?",
    multi_select: false,
    options: [
      { label: "Staging first", description: longEffect },
      { label: "Straight to production", description: "Skips staging, live tonight" },
    ],
    recommend: "Staging first",
  }],
} as unknown as Interaction;

function Dock() {
  const interactions = useStore((s) => s.interactions);
  return <PendingCards interactions={interactions} answered={[]} narrow={false} keyboard={false} onDismissKeyboard={() => {}} />;
}

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  Object.assign(ops, { calls: [], fail: false, hold: false });
  upsertSession({ machine_id: "box", session_id: "agent", title: "Deploy agent", status: "idle", state: "needs_you", capabilities: { read: true, send: true, approve: true } } as Session);
  Object.assign(getState(), { interactions: [question], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
});

const card = () => host.querySelector<HTMLElement>("[data-pending-card]")!;
const options = () => [...host.querySelectorAll<HTMLButtonElement>("button[data-tap-answer]")];
const handBack = () => card().querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-interactions.hand_back")}"]`);
const more = () => card().querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-chatview.more_actions")}"]`);
const menuRows = () => [...document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")];
const plainButton = (label: string) => [...card().querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent?.trim() === label);

describe("a question card in the shared card shell", () => {
  it("says it is a question in its header, then what it is about, not the topic in the kind's place", () => {
    act(() => root.render(<Dock />));
    const header = card().querySelector<HTMLElement>(".text-label")!;
    expect(header.textContent).toContain(t("chat-interactions.question"));
    // no source named on the card: the question's own header stands after the kind
    expect(header.textContent).toContain("Deploy");
    expect(card().textContent).toContain("Ship to staging first, or straight to production?");
  });

  it("draws its options as the decision's rows: filled, the recommended one ringed, no trailing mark", () => {
    act(() => root.render(<Dock />));
    const [first, second] = options();
    expect(first.className).toContain("min-h-11");
    expect(first.className).toContain("bg-field");
    expect(first.className).toContain("ring-status-needs");
    expect(second.className).not.toContain("ring-status-needs");
    // a press answers: nothing at the row's end says "opens"
    expect(first.querySelector("svg")).toBeNull();
  });

  it("keeps where an option leads whole: beside its label when it fits, wrapped on the next line when not, never cut", () => {
    act(() => root.render(<Dock />));
    const [first] = options();
    const effect = [...first.querySelectorAll("span")].find((s) => s.textContent === longEffect)!;
    expect(effect).toBeDefined();
    expect(effect.className).not.toMatch(/line-clamp|truncate|basis-/);
    expect(effect.className).toContain("grow");
    expect(effect.parentElement!.className).toContain("flex-wrap");
  });

  it("shows the answer on its way on the pressed row only", async () => {
    // its own card: the answer never arrives, and stays on its way for this id (lib/card-answer.ts)
    ops.hold = true;
    Object.assign(getState(), { interactions: [{ ...question, id: "ix_shell_sending" }] });
    act(() => root.render(<Dock />));
    act(() => options()[1].click());
    await flush();
    const [first, second] = options();
    expect(second.querySelector(".busy-motion")).not.toBeNull();
    expect(first.querySelector(".busy-motion")).toBeNull();
  });
});

describe("a question card's secondary actions", () => {
  it("keeps Leave to computer in its header, beside the kind", () => {
    act(() => root.render(<Dock />));
    expect(handBack()).not.toBeNull();
    expect(handBack()!.closest("[data-card-kicker-row]")).not.toBeNull();
  });

  it("has no Leave to computer where the hub offers none (a question Persona asks itself)", () => {
    Object.assign(getState(), { interactions: [{ ...question, no_hand_back: true }] });
    act(() => root.render(<Dock />));
    expect(handBack()).toBeNull();
    expect(plainButton(t("chat-interactions.decision_skip_label"))).toBeDefined();
    expect(more()).toBeNull();
  });

  it("offers Skip in the footer alongside the single-choice hint", async () => {
    act(() => root.render(<Dock />));
    const skip = plainButton(t("chat-interactions.decision_skip_label"))!;
    expect(skip.closest("[data-card-actions]")?.querySelector("[data-single-choice-hint]")).not.toBeNull();
    expect(more()).toBeNull();
    act(() => skip.click());
    await flush();
    expect(ops.calls).toEqual([{ path: `/interactions/${question.id}/resolve`, body: { cancel: true } }]);
  });

  it("says a skip that failed on the card, in view", async () => {
    ops.fail = true;
    act(() => root.render(<Dock />));
    act(() => plainButton(t("chat-interactions.decision_skip_label"))!.click());
    await flush();
    const alert = card().querySelector("[data-card-actions] [role=alert]");
    expect(alert?.textContent).toBe(t("chat-interactions.send_failed", { error: "hub away" }));
  });

  it("in To decide keeps Skip in the footer with View in Chat in the ⋯", () => {
    const openSource = vi.fn();
    function PagerHarness() {
      const pager = useDecisionPager([{ interaction: question }]);
      return <DecisionPager pager={pager} id="test-pager" conversation="main" openSource={openSource} />;
    }
    act(() => root.render(<PagerHarness />));
    expect(handBack()).not.toBeNull();
    expect(handBack()!.closest("[data-card-kicker-row]")).not.toBeNull();
    expect(plainButton(t("chat-interactions.decision_skip_label"))).toBeDefined();
    expect(host.querySelector("[data-decision-actions]")).toBeNull();
    act(() => more()!.click());
    expect(menuRows().map((r) => r.textContent?.trim())).toEqual([t("chat-interactions.decision_view_source")]);
    act(() => menuRows()[0].click());
    expect(openSource).toHaveBeenCalledTimes(1);
  });

  it("has no ⋯ when there is nothing to put in it", () => {
    Object.assign(getState(), { interactions: [{ ...question, card: { card_class: "answer", actions: [{ key: "hand_back" }] } }] });
    act(() => root.render(<Dock />));
    expect(more()).toBeNull();
    expect(handBack()).not.toBeNull();
    expect(plainButton(t("chat-interactions.decision_skip_label"))).toBeUndefined();
  });

  it("renders a declared disabled Skip without submitting", () => {
    Object.assign(getState(), { interactions: [{ ...question, card: { card_class: "answer", actions: [{ key: "skip", disabled: true }] } }] });
    act(() => root.render(<Dock />));
    const skip = plainButton(t("chat-interactions.decision_skip_label"))!;
    expect(skip.disabled).toBe(true);
    act(() => skip.click());
    expect(ops.calls).toEqual([]);
  });
});
