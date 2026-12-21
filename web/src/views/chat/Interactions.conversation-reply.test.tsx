// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const navigateMock = vi.hoisted(() => vi.fn());
vi.mock("../../lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/router")>();
  return { ...actual, navigate: navigateMock };
});

import { PendingCards } from "./Interactions";
import { DecisionPager } from "../assistant/DecisionPager";
import { useDecisionPager } from "../assistant/decision-dock";
import { getState, reset, upsertSession, useStore } from "../../lib/store";
import { t } from "../../i18n";
import type { Interaction, Session } from "../../lib/types";
import { loadPages } from "../../lib/lazy-page";

await loadPages();

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const fallbackCard = {
  id: "work_conv_reply",
  machine_id: "box",
  session_id: "lead",
  session_title: "Persona Direction",
  folded_under: "main",
  folded_under_machine_id: "server",
  kind: "question",
  tool_name: "persona_triage",
  can_cancel: true,
  summary: "Waiting for your reply in the conversation",
  questions: [{
    header: "From “Persona Direction”",
    question: "Waiting for your reply in the conversation:\n1. Should we ship the new iOS build now?\n- Option A: Ship now\n- Option B: Wait until tomorrow",
    multi_select: false,
    options: [],
  }],
} as Interaction;

function Dock() {
  const interactions = useStore((s) => s.interactions);
  return <PendingCards interactions={interactions} answered={[]} narrow={false} keyboard={false} onDismissKeyboard={() => {}} />;
}

let host: HTMLDivElement;
let root: Root;
// the card's secondary actions are in its ⋯ (#23278): open it, then its rows
const openMore = () => act(() => host.querySelector<HTMLButtonElement>(`[data-pending-card] button[aria-label="${t("chat-chatview.more_actions")}"]`)!.click());
const menuRow = (label: string) => [...document.querySelectorAll<HTMLButtonElement>("[role=menuitem]")].find((r) => r.textContent?.trim() === label);

beforeEach(() => {
  navigateMock.mockReset();
  upsertSession({
    machine_id: "box",
    session_id: "lead",
    title: "Persona Direction",
    assistant: true,
    status: "idle",
    state: "needs_you",
    capabilities: { read: true, send: true, approve: true },
  } as Session);
  Object.assign(getState(), {
    interactions: [fallbackCard],
    answered: {},
    assistant: { main: "main", machine_id: "server", conversations: [] },
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
});

describe("conversation-reply fallback card presentation", () => {
  it("shows the originating conversation header, full paragraph, and an open-conversation entry instead of a subagent label", () => {
    act(() => root.render(<Dock />));
    const text = host.textContent ?? "";
    expect(text).toContain("From “Persona Direction”");
    expect(text).toContain("Option A: Ship now");
    expect(text).toContain("Option B: Wait until tomorrow");
    expect(text).not.toContain(t("lib-elicitation.from_subagent", { agent: "Persona Direction" }));

    // not on the card: in its ⋯, which goes to the conversation it came from
    expect(text).not.toContain(t("chat-interactions.decision_view_source"));
    openMore();
    const open = menuRow(t("chat-interactions.decision_view_source"));
    expect(open).toBeTruthy();
    act(() => open!.click());
    expect(navigateMock).toHaveBeenCalledTimes(1);
    expect(navigateMock.mock.calls[0][0]).toMatchObject({ name: "persona", sid: "lead" });
  });

  it("offers View in Chat in DecisionPager for a cross-conversation fallback card", () => {
    const openSource = vi.fn();
    function PagerHarness() {
      const pager = useDecisionPager([{ interaction: fallbackCard }]);
      return <DecisionPager pager={pager} id="test-pager" conversation="main" openSource={openSource} />;
    }
    act(() => root.render(<PagerHarness />));
    openMore();
    const viewBtn = menuRow(t("chat-interactions.decision_view_source"));
    expect(viewBtn).toBeTruthy();
    act(() => viewBtn!.click());
    expect(openSource).toHaveBeenCalledTimes(1);
    expect(openSource.mock.calls[0][0].interaction.id).toBe("work_conv_reply");
  });
});

// Skip wherever the request can be cancelled, as iOS offers it: a question the manager asks itself has no terminal to be
// handed back to (#23250 marks those no_hand_back), so out of To decide Skip is how such a card is put aside.
describe("Skip on a cancellable question, in the dock as in To decide", () => {
  const skipLabel = t("chat-interactions.decision_skip_label");
  const skipButton = () => [...host.querySelectorAll<HTMLButtonElement>("[data-card-actions] button")].find((b) => b.textContent?.trim() === skipLabel) ?? null;

  it("is in the dock card's footer, and skips it", async () => {
    const fetcher = vi.fn(async (url: string, init?: RequestInit) => {
      void url;
      void init;
      return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
    });
    vi.stubGlobal("fetch", fetcher);
    try {
      act(() => root.render(<Dock />));
      expect(skipButton()?.textContent?.trim()).toBe(skipLabel);
      await act(async () => {
        skipButton()!.click();
        for (let i = 0; i < 4; i++) await Promise.resolve();
      });
      const resolve = fetcher.mock.calls.find(([url]) => String(url).endsWith(`/interactions/${fallbackCard.id}/resolve`));
      expect(resolve).toBeDefined();
      expect(JSON.parse(String(resolve![1]?.body))).toMatchObject({ cancel: true });
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("is not drawn when the request cannot be cancelled", () => {
    Object.assign(getState(), { interactions: [{ ...fallbackCard, can_cancel: false }] });
    act(() => root.render(<Dock />));
    expect(skipButton()).toBeNull();
  });

  it("in To decide is in the footer, with View in Chat in the ⋯", () => {
    function PagerHarness() {
      const pager = useDecisionPager([{ interaction: fallbackCard }]);
      return <DecisionPager pager={pager} id="test-pager" conversation="main" openSource={() => {}} />;
    }
    act(() => root.render(<PagerHarness />));
    expect(skipButton()).not.toBeNull();
    expect(host.querySelector("[data-decision-actions]")).toBeNull();
    openMore();
    expect([...document.querySelectorAll("[role=menuitem]")].map((r) => r.textContent?.trim()))
      .toEqual([t("chat-interactions.decision_view_source")]);
  });
});
