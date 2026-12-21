// @vitest-environment jsdom
// An answer on its way holds its card (#2793): a Permission card answered while the hub is away, then unmounted (the
// chat left) and mounted again, keeps every answer disabled and says which answer is waiting to go, until it ends.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const sent = vi.hoisted(() => ({ calls: [] as unknown[], finish: (_: unknown) => {} }));
// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn((_path: string, init: { json: unknown }) => {
    sent.calls.push(init.json);
    return new Promise((done) => { sent.finish = done; });
  }),
}));
import { InteractionCard } from "./Interactions";
import { PENDING_LINE_MS } from "../../lib/card-answer";
import { getState, reset, upsertSession, useStore } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const permission = { id: "p_1", machine_id: "m", session_id: "s", kind: "permission", tool_name: "Bash", tool_input: { command: "git status" } } as Interaction;

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
const buttons = () => [...host.querySelectorAll<HTMLButtonElement>("[data-card] button")];
const button = (label: string) => buttons().find((b) => b.textContent === label)!;
const locked = (b: HTMLButtonElement) => b.disabled || !!b.closest("fieldset[disabled]");

beforeEach(() => {
  sent.calls.length = 0;
  upsertSession({ machine_id: "m", session_id: "s", title: "Demo", state: "needs_you" } as Session);
  Object.assign(getState(), { interactions: [permission], answered: {} });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
});

describe("an answer on its way", () => {
  it("keeps the card's answers disabled across a remount and says which answer waits to go", async () => {
    act(() => root.render(<InteractionCard ix={permission} />));
    expect(buttons().some(locked)).toBe(false);
    expect(host.querySelector("[data-card-pending]")).toBeNull();
    act(() => button(t("chat-interactions.allow")).click());
    // the chat is left and opened again: the card mounts afresh, its own busy state gone
    act(() => root.render(null));
    act(() => root.render(<InteractionCard ix={permission} />));
    const answers = [t("chat-interactions.deny"), t("chat-interactions.always_allow"), t("chat-interactions.allow"), t("chat-interactions.hand_back")];
    expect(answers.map((l) => locked(button(l)))).toEqual([true, true, true, true]);
    // the hub is not connected in this test: it goes once it is back
    expect(host.querySelector("[data-card-pending]")?.textContent).toBe(t("chat-interactions.pending_offline", { answer: t("lib-answered.allowed") }));
    act(() => button(t("chat-interactions.deny")).click());
    expect(sent.calls).toEqual([{ allow: true }]);
    // refused for good (not a gap): the card can be answered again
    await act(async () => sent.finish(Promise.reject(new Error("Synthetic refusal"))));
    await flush();
    expect(host.querySelector("[data-card-pending]")).toBeNull();
    expect(locked(button(t("chat-interactions.deny")))).toBe(false);
  });

  it("with the hub connected, says it only once the answer takes a moment: one delivered at once shows no line", async () => {
    vi.useFakeTimers();
    Object.assign(getState(), { conn: "online" });
    act(() => root.render(<InteractionCard ix={permission} />));
    act(() => button(t("chat-interactions.allow")).click());
    expect(locked(button(t("chat-interactions.deny")))).toBe(true);
    expect(host.querySelector("[data-card-pending]")).toBeNull();
    act(() => vi.advanceTimersByTime(PENDING_LINE_MS));
    expect(host.querySelector("[data-card-pending]")?.textContent).toBe(t("chat-interactions.pending_sending", { answer: t("lib-answered.allowed") }));
    vi.useRealTimers();
    await act(async () => sent.finish(Promise.reject(new Error("Synthetic refusal"))));
    await flush();
  });

  it("keeps a queued terminal answer visible and locked until the hub closes the card", async () => {
    const question = {
      id: "cxq_queue", machine_id: "m", session_id: "s", kind: "question", tool_name: "request_user_input_async", can_queue_answer: true,
      created_at: "2026-01-01T00:00:00Z",
      questions: [{ question: "Color?", multi_select: false, options: [{ label: "Green" }, { label: "Blue" }] }],
    } as Interaction;
    Object.assign(getState(), { interactions: [question], answered: {} });
    function CardFromStore() {
      const ix = useStore((state) => state.interactions.find((card) => card.id === question.id));
      return ix ? <InteractionCard ix={ix} /> : null;
    }
    act(() => root.render(<CardFromStore />));
    act(() => host.querySelector<HTMLButtonElement>("button[aria-pressed]")!.click());
    await act(async () => sent.finish({ ok: true, status: "queued" }));
    await flush();
    expect(sent.calls).toEqual([{ answers: { "Color?": "Green" } }]);
    expect(getState().interactions[0]?.answer_delivery).toBe("queued");
    expect(host.querySelector("[data-card-pending]")?.textContent).toBe(t("chat-interactions.answer_queued"));
    expect(host.querySelector("fieldset[disabled]")).toBeTruthy();
  });

  it.each(["queued", "unconfirmed"] as const)("shows the submitted Codex question without proposing another answer (%s)", async (delivery) => {
    const ix: Interaction = { ...permission, kind: "question", agent: "codex", tool_name: "request_user_input_async",
      questions: [{ question: "Which color?", multi_select: false, options: [{ label: "Green" }] }],
      native_question_indices: [0], answer_delivery: delivery, delegating: true };
    await act(async () => root.render(<InteractionCard ix={ix} />));
    expect(host.textContent).toContain("Which color?");
    expect(host.textContent).toContain(t("chat-interactions.question_submitted"));
    expect(host.querySelector("[data-card-pending]")?.textContent).toBe(t(delivery === "queued" ? "chat-interactions.answer_queued" : "chat-interactions.question_awaiting_receipt"));
    expect(host.textContent).not.toContain(t("chat-interactions.single_choice_hint"));
    expect(host.textContent).not.toContain(t("chat-delegate.looking_hint"));
    expect(host.querySelector("input, button[aria-pressed], [data-card-answer]")).toBeNull();
  });

  it("shows the server wait reason and elapsed time, and interrupts the existing delivery only once", async () => {
    const at = Date.now();
    const now = vi.spyOn(Date, "now").mockReturnValue(at + 12000);
    const question = {
      id: "q_wait", machine_id: "m", session_id: "s", kind: "question", tool_name: "request_user_input_async",
      answer_delivery: "queued", answer_queued_at: new Date(at).toISOString(),
      answer_wait_reason: "native_unavailable", can_interrupt_answer: true,
      questions: [{ question: "Which?", multi_select: false, options: [{ label: "One" }] }],
    } as Interaction;
    try {
      act(() => root.render(<InteractionCard ix={question} />));
      expect(host.textContent).toContain(t("chat-interactions.answer_wait_native"));
      expect(host.textContent).toContain(t("chat-interactions.answer_wait_elapsed", { seconds: 12 }));
      const interrupt = button(t("chat-interactions.interrupt_deliver"));
      expect(locked(interrupt)).toBe(false);
      act(() => interrupt.click());
      act(() => interrupt.click());
      expect(sent.calls).toEqual([{ action: "interrupt_and_deliver" }]);
      await act(async () => sent.finish({ status: "queued" }));
    } finally { now.mockRestore(); }
  });

  it("reads an older manager queued card without a timestamp or recovery capability", () => {
    const question = {
      id: "q_legacy", machine_id: "m", session_id: "s", kind: "question", tool_name: "request_user_input_async",
      answer_delivery: "queued",
      questions: [{ question: "Which?", multi_select: false, options: [{ label: "One" }] }],
    } as Interaction;
    act(() => root.render(<InteractionCard ix={question} />));
    expect(host.querySelector("[data-card-pending]")?.textContent).toBe(t("chat-interactions.answer_queued"));
    expect(host.textContent).not.toContain(t("chat-interactions.interrupt_deliver"));
    expect(host.querySelector("fieldset[disabled]")).toBeTruthy();
  });

  it("blocks QuestionCard global digit shortcuts across a remount while an offline answer is pending", async () => {
    const question = {
      id: "q_pending", machine_id: "m", session_id: "s", kind: "question", tool_name: "AskUserQuestion",
      questions: [{ question: "Which?", multi_select: false, options: [{ label: "One" }, { label: "Two" }] }],
    } as Interaction;
    Object.assign(getState(), { interactions: [question], answered: {} });
    act(() => root.render(<InteractionCard ix={question} />));
    act(() => host.querySelectorAll<HTMLButtonElement>("button[aria-pressed]")[0]!.click());
    expect(sent.calls).toEqual([{ answers: { "Which?": "One" } }]);
    // Leave and reopen the chat: QuestionCard remounts with busy=false while fieldset stays disabled.
    act(() => root.render(null));
    act(() => root.render(<InteractionCard ix={question} />));
    expect(host.querySelector("fieldset[disabled]")).toBeTruthy();
    act(() => {
      document.body.dispatchEvent(new KeyboardEvent("keydown", { key: "2", bubbles: true, cancelable: true }));
    });
    await flush();
    expect(host.querySelectorAll<HTMLButtonElement>("button[aria-pressed]")[1]!.getAttribute("aria-pressed")).toBe("false");
    expect(sent.calls).toEqual([{ answers: { "Which?": "One" } }]);
    await act(async () => sent.finish(Promise.reject(new Error("Synthetic refusal"))));
    await flush();
  });
});
