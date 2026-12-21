// @vitest-environment jsdom
// Handing a card back to the computer (#2450) sends one `dismiss` and leaves a "Handed back" receipt naming the request.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const calls = vi.hoisted(() => [] as { path: string; body: Record<string, unknown> }[]);
// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    calls.push({ path, body: init.json });
    return { ok: true };
  }),
}));
import { PendingCards } from "./Interactions";
import { getState, reset, upsertSession, useStore } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const permission = { id: "p_1", machine_id: "m", session_id: "s", kind: "permission", tool_name: "Bash", tool_input: { command: "npm test" }, summary: "Run the tests" } as Interaction;

/** The chat's dock as ChatView feeds it: this session's pending cards and the ones just answered here. */
function Dock() {
  const interactions = useStore((s) => s.interactions);
  const answered = useStore((s) => Object.values(s.answered));
  return <PendingCards interactions={interactions} answered={answered} narrow={false} keyboard={false} onDismissKeyboard={() => {}} />;
}

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  calls.length = 0;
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
  vi.restoreAllMocks();
});

describe("handing a card back", () => {
  it("is a labelled button under the card's body, with no × in its head", () => {
    act(() => root.render(<Dock />));
    const card = host.querySelector<HTMLElement>("[data-card]")!;
    const button = card.querySelector<HTMLButtonElement>("button[data-card-answer]")!;
    expect(button.textContent).toBe(t("chat-interactions.hand_back"));
    expect(button.getAttribute("aria-label")).toBe(t("chat-interactions.hand_back"));
    // below the body, outside the head row with the kicker and title
    const head = card.querySelector("[data-card-keys] > div > div")!;
    expect(head.contains(button)).toBe(false);
    expect(head.querySelector("button")).toBeNull();
  });

  it("sends one dismiss without asking and leaves a receipt naming the request", async () => {
    const ask = vi.spyOn(window, "confirm");
    act(() => root.render(<Dock />));
    act(() => host.querySelector<HTMLButtonElement>("button[data-card-answer]")!.click());
    await flush();
    expect(ask).not.toHaveBeenCalled();
    expect(calls).toEqual([{ path: "/interactions/p_1/resolve", body: { dismiss: true } }]);
    expect(host.querySelector("[data-card]")).toBeNull();
    const receipt = host.querySelector<HTMLElement>('[data-answered="p_1"]')!;
    // its head says it once, and the line under it is which request went back (not those words again)
    expect(receipt.textContent).toBe(t("chat-interactions.handed_back") + "Run the tests");
    expect(receipt.querySelector("[data-answered-about]")?.textContent).toBe("Run the tests");
    expect(getState().answered.p_1).toMatchObject({ handedBack: true });
  });

  it("puts terminal question handback beside the question label and describes it on demand", async () => {
    const question: Interaction = {
      ...permission, id: "q_1", kind: "question", tool_name: "AskUserQuestion",
      questions: [{ header: "Verification", question: "Which checks should run?", options: [{ label: "Unit tests" }] }],
    };
    Object.assign(getState(), { interactions: [question] });
    act(() => root.render(<Dock />));
    const button = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-interactions.hand_back")}"]`)!;
    const slot = button.closest("[data-card-kicker-row]")!;
    expect(slot.textContent).toContain("Verification");
    expect(slot.nextElementSibling?.textContent).toBe("Which checks should run?");
    const description = t("chat-interactions.hand_back_hint");
    expect(button.title).toBe(description);
    expect(button.getAttribute("aria-description")).toBe(description);
    expect(host.textContent).not.toContain(description);
    act(() => button.click());
    await flush();
    expect(calls).toEqual([{ path: "/interactions/q_1/resolve", body: { dismiss: true } }]);
    expect(getState().answered.q_1).toMatchObject({ handedBack: true });
  });

  it("hides Leave to computer on non-handbackable permission cards while keeping Have a question, Deny, and Allow", async () => {
    const headless = {
      ...permission,
      id: "p_headless",
      agent: "agy",
      can_clarify: true,
      no_hand_back: true,
    } as Interaction;
    Object.assign(getState(), { interactions: [headless], answered: {} });
    act(() => root.render(<Dock />));
    const card = host.querySelector<HTMLElement>("[data-card]")!;
    expect(card.querySelector(`button[aria-label="${t("chat-interactions.hand_back")}"]`)).toBeNull();
    expect(card.querySelector("button[data-card-answer]")).toBeNull();
    const buttonLabels = [...card.querySelectorAll<HTMLButtonElement>("button")].map((b) => b.textContent);
    expect(buttonLabels).not.toContain(t("chat-interactions.hand_back"));
    expect(buttonLabels).toContain(t("chat-interactions.have_question"));
    expect(buttonLabels).toContain(t("chat-interactions.deny"));
    expect(buttonLabels).toContain(t("chat-interactions.allow"));

    const deny = [...card.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === t("chat-interactions.deny"))!;
    act(() => deny.click());
    await flush();
    expect(calls).toHaveLength(1);
    expect(calls[0].path).toBe("/interactions/p_headless/resolve");
    expect(calls[0].body).toMatchObject({ allow: false });
    expect(calls[0].body).not.toHaveProperty("dismiss");
  });

  it("still shows Leave to computer when no_hand_back is explicitly false", () => {
    Object.assign(getState(), { interactions: [{ ...permission, id: "p_term", no_hand_back: false } as Interaction], answered: {} });
    act(() => root.render(<Dock />));
    const button = host.querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-interactions.hand_back")}"]`);
    expect(button).not.toBeNull();
  });

  // the hub declares the card's actions (#24104): it decides, over no_hand_back (#24222)
  it("follows the hub's declaration where the card carries one", () => {
    const ask = { id: "q_ask", machine_id: "m", session_id: "s", kind: "question", tool_name: "ask_user", summary: "Book it?",
      questions: [{ question: "Book the 9:00 train?", options: [{ label: "Yes", description: "" }, { label: "No", description: "" }] }] } as Interaction;
    // without a declaration it keeps the old rule (no no_hand_back: offered)
    Object.assign(getState(), { interactions: [ask], answered: {} });
    act(() => root.render(<Dock />));
    expect(host.querySelector(`button[aria-label="${t("chat-interactions.hand_back")}"]`)).not.toBeNull();
    act(() => root.unmount());
    root = createRoot(host);
    Object.assign(getState(), { interactions: [{ ...ask, card: { card_class: "answer", actions: [{ key: "write_other" }] } } as Interaction], answered: {} });
    act(() => root.render(<Dock />));
    expect(host.querySelector(`button[aria-label="${t("chat-interactions.hand_back")}"]`)).toBeNull();
    act(() => root.unmount());
    root = createRoot(host);
    Object.assign(getState(), { interactions: [{ ...permission, id: "p_declared", no_hand_back: true, card: { card_class: "approve", actions: [{ key: "hand_back" }] } } as Interaction], answered: {} });
    act(() => root.render(<Dock />));
    expect(host.querySelector(`button[aria-label="${t("chat-interactions.hand_back")}"]`)).not.toBeNull();
  });
});
