// @vitest-environment jsdom
// To decide's run in the card's own header (#23279): "‹ 2 / 5 ›" as one chip whose arrows page, the task's name as the
// header's source instead of a line of its own, and View in Chat in the card's ⋯ rather than a row above its body. The
// dots stay over the card until the owner decides on them. A card that cannot be answered here keeps the chip over it,
// where its disabled answers cannot take the arrows with them.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

import { DecisionPager } from "./DecisionPager";
import { useDecisionPager } from "./decision-dock";
import type { DecisionCard } from "../../lib/decision-pager";
import { reset, upsertSession } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const TASK = "Leaderboard · four models, one round";
const approval = { id: "p_tests", machine_id: "box", session_id: "agent", kind: "permission", tool_name: "Bash", tool_input: { command: "npm test" }, summary: "Run the tests" } as Interaction;
const question = {
  id: "q_ship", machine_id: "box", session_id: "agent", kind: "question", tool_name: "AskUserQuestion",
  questions: [{ header: "Deploy", question: "Ship to staging first?", multi_select: false, options: [{ label: "Staging first" }, { label: "Production" }] }],
} as unknown as Interaction;

let host: HTMLDivElement;
let root: Root;
let openSource: ReturnType<typeof vi.fn<(card: DecisionCard, target?: string) => void>>;

function Pager({ cards }: { cards: DecisionCard[] }) {
  const pager = useDecisionPager(cards);
  return <DecisionPager pager={pager} id="test-pager" conversation="main" openSource={openSource} />;
}

const session = (approve: boolean) => upsertSession({ machine_id: "box", session_id: "agent", title: "Deploy agent", status: "idle", state: "needs_you", capabilities: { read: true, send: true, approve } } as Session);

beforeEach(() => {
  openSource = vi.fn<(card: DecisionCard, target?: string) => void>();
  session(true);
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
const arrow = (key: string) => host.querySelector<HTMLButtonElement>(`button[aria-label="${t(key)}"]`)!;
const position = () => host.querySelectorAll<HTMLElement>("[data-decision-position]");
const menuRows = () => [...document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")];
const more = () => card().querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-chatview.more_actions")}"]`);

describe("To decide's run in the card's header", () => {
  it("says where the card stands in its header, once, and its arrows page", () => {
    act(() => root.render(<Pager cards={[{ interaction: approval }, { interaction: question }]} />));
    expect(position()).toHaveLength(1);
    expect(card().contains(position()[0])).toBe(true);
    expect(position()[0].textContent).toBe("1 / 2");
    expect(position()[0].getAttribute("aria-live")).toBe("polite");
    expect(arrow("assistant-tasks.previous_decision").disabled).toBe(true);
    act(() => arrow("assistant-tasks.next_decision").click());
    expect(position()[0].textContent).toBe("2 / 2");
    expect(card().textContent).toContain("Ship to staging first?");
    expect(arrow("assistant-tasks.next_decision").disabled).toBe(true);
  });

  it("has no chip for a run of one", () => {
    act(() => root.render(<Pager cards={[{ interaction: approval }]} />));
    expect(position()).toHaveLength(0);
    expect(host.querySelector("[data-decision-dots]")).toBeNull();
  });

  it("says where the card is once: the header's chip, no dots over it (#24698)", () => {
    act(() => root.render(<Pager cards={[{ interaction: approval }, { interaction: question }]} />));
    expect(host.querySelector("[data-decision-dots]")).toBeNull();
    expect(position()).toHaveLength(1);
    expect(host.querySelector("[data-decision-position]")?.textContent).toBe("1 / 2");
  });

  it("names the task as the header's source, not on a line of its own", () => {
    act(() => root.render(<Pager cards={[{ interaction: question, taskTitle: TASK }, { interaction: approval, taskTitle: TASK }]} />));
    const source = () => card().querySelector<HTMLElement>("[data-card-source]");
    expect(source()?.textContent).toBe(TASK);
    // a question's header: after its kind
    expect(source()!.closest(".text-label")?.textContent).toContain(t("chat-interactions.question"));
    expect(host.textContent!.split(TASK)).toHaveLength(2);
    // a tool approval's compact header says it over its title
    act(() => arrow("assistant-tasks.next_decision").click());
    expect(source()?.textContent).toBe(TASK);
    expect(host.textContent!.split(TASK)).toHaveLength(2);
  });

  it("leads with the task where a subagent asks, and says the subagent in the body", () => {
    const fromWorker = { ...question, folded_under: "lead", folded_as: "worker", session_title: "Worker" } as Interaction;
    act(() => root.render(<Pager cards={[{ interaction: fromWorker, taskTitle: TASK }]} />));
    expect(card().querySelector("[data-card-source]")?.textContent).toBe(TASK);
    const from = card().querySelector<HTMLElement>("[data-permission-from]");
    expect(from).not.toBeNull();
    expect(from!.textContent).not.toBe(TASK);
    expect(from!.closest(".text-label")).toBeNull();
  });

  it("lists View in Chat in a tool approval's ⋯ and draws no row above its body", () => {
    act(() => root.render(<Pager cards={[{ interaction: approval }]} />));
    expect(host.querySelector("[data-decision-actions]")).toBeNull();
    expect([...card().querySelectorAll("button")].some((b) => b.textContent?.trim() === t("chat-interactions.decision_view_source"))).toBe(false);
    act(() => more()!.click());
    expect(menuRows().map((r) => r.textContent?.trim())).toEqual([t("chat-interactions.decision_view_source")]);
    act(() => menuRows()[0].click());
    expect(openSource).toHaveBeenCalledTimes(1);
    // Leave to computer: under its body, as the same card has it in the dock
    const handBack = card().querySelector<HTMLButtonElement>(`button[aria-label="${t("chat-interactions.hand_back")}"]`);
    expect(handBack).not.toBeNull();
    expect(handBack!.closest("[data-card-actions]")).toBeNull();
  });

  it("keeps the chip over a card that cannot be answered here, its arrows still working", () => {
    session(false);
    const second = { ...approval, id: "p_build", tool_input: { command: "npm run build" } } as Interaction;
    act(() => root.render(<Pager cards={[{ interaction: approval }, { interaction: second }]} />));
    const over = host.querySelector<HTMLElement>("[data-decision-over]")!;
    expect(over).not.toBeNull();
    expect(over.contains(position()[0])).toBe(true);
    expect(card().contains(position()[0])).toBe(false);
    const next = arrow("assistant-tasks.next_decision");
    expect(next.closest("fieldset[disabled]")).toBeNull();
    act(() => next.click());
    expect(position()[0].textContent).toBe("2 / 2");
  });
});
