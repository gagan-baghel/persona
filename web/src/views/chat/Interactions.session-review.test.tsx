// @vitest-environment jsdom
// #1808 AC5: the source session's completed review is a manager-owned question card with a report attached. Its two
// choices use the ordinary interaction answer path; the hub, not the browser, owns forwarding the stored report.
// The additive fields below are the expected minimal Interaction extension until lib/types.ts declares them.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
const hub = vi.hoisted(() => ({
  calls: [] as { path: string; body: Record<string, unknown> }[],
  fail: false,
}));
// the rest of lib/ops stays real: pages that loadPages() loads read its constants as they load
vi.mock("../../lib/ops", async (importOriginal) => ({
  ...await importOriginal<typeof import("../../lib/ops")>(),
  apiOp: vi.fn(async (path: string, init: { json: Record<string, unknown> }) => {
    hub.calls.push({ path, body: init.json });
    if (hub.fail) throw new Error("source Agent refused delivery");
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

type SessionReviewInteraction = Interaction & {
  review_count?: number;
  review_report?: string;
  reviewer_session_id?: string;
};

const reviewQuestion = "Independent review";
const fallbackQuestion = "Independent review\n2 findings · 1 blocking · codex (gpt-5)\n\nFALLBACK_BODY_ONLY";
const sendLabel = "Send to agent";
const dismissLabel = "Dismiss";
const report = "src/cache.ts:42 can drop the latest update. Add a regression test for concurrent writes.";
const review = {
  id: "review-card-1",
  machine_id: "m",
  session_id: "source-agent",
  kind: "question",
  tool_name: "persona_session_review",
  questions: [{
    question: reviewQuestion,
    header: "Review complete",
    multi_select: false,
    options: [
      { label: sendLabel },
      { label: dismissLabel, action: "defer" },
    ],
  }],
  review_count: 2,
  review_report: report,
  reviewer_session_id: "reviewer-1",
} as SessionReviewInteraction;

/** The same dock ChatView feeds, so a successful resolution can remove the card through the normal store path. */
function Dock() {
  const interactions = useStore((state) => state.interactions);
  const answered = useStore((state) => Object.values(state.answered));
  return <PendingCards interactions={interactions} answered={answered} narrow={false} keyboard={false} onDismissKeyboard={() => {}} />;
}

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 5; i++) await act(async () => { await Promise.resolve(); });
};
const buttons = () => [...host.querySelectorAll<HTMLButtonElement>("[data-card] button")];
const button = (label: string) => buttons().find((candidate) => candidate.textContent?.trim() === label);
const click = async (label: string) => {
  const target = button(label);
  expect(target, label).toBeDefined();
  act(() => target!.click());
  await flush();
};
const noAgentMessage = () => {
  expect(hub.calls.some((call) => call.path.includes("/messages"))).toBe(false);
  expect(hub.calls.some((call) => call.path.includes("reviewer-1"))).toBe(false);
};

beforeEach(() => {
  hub.calls.length = 0;
  hub.fail = false;
  upsertSession({ machine_id: "m", session_id: "source-agent", title: "Feature work", agent: "claude", status: "idle", state: "idle" } as Session);
  Object.assign(getState(), { interactions: [review], answered: {} });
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

describe("a finished independent session review", () => {
  it("shows the findings count and full report with Send to agent and Dismiss", () => {
    act(() => root.render(<Dock />));
    expect(host.textContent).toContain(t("lib-turns.findings", { count: 2 }));
    expect(host.textContent).toContain(report);
    expect(button(sendLabel)).toBeDefined();
    expect(button(dismissLabel)).toBeDefined();
    expect(hub.calls).toEqual([]);
  });

  it("Send resolves the source card once through the normal answer path, with no browser-sent Agent message", async () => {
    act(() => root.render(<Dock />));
    await click(sendLabel);
    expect(hub.calls).toEqual([{
      path: "/interactions/review-card-1/resolve",
      body: { answers: { [reviewQuestion]: sendLabel } },
    }]);
    expect(host.querySelector("[data-card]")).toBeNull();
    expect(JSON.stringify(hub.calls[0].body)).not.toContain(report);
    noAgentMessage();
  });

  it("a failed Send leaves the report card answerable and does not resolve it", async () => {
    hub.fail = true;
    act(() => root.render(<Dock />));
    await click(sendLabel);
    expect(hub.calls).toHaveLength(1);
    expect(host.querySelector("[data-card]")).not.toBeNull();
    expect(button(sendLabel)).toBeDefined();
    expect(button(sendLabel)!.disabled).toBe(false);
    expect(button(dismissLabel)).toBeDefined();
    noAgentMessage();

    // A later explicit retry is a new choice, not a duplicate delivery from the first click.
    await click(sendLabel);
    expect(hub.calls).toHaveLength(2);
    expect(host.querySelector("[data-card]")).not.toBeNull();
    noAgentMessage();
  });

  it("Dismiss resolves the card through its defer answer without sending the report to either Agent", async () => {
    act(() => root.render(<Dock />));
    await click(dismissLabel);
    expect(hub.calls).toEqual([{
      path: "/interactions/review-card-1/resolve",
      body: { answers: { [reviewQuestion]: dismissLabel } },
    }]);
    expect(host.querySelector("[data-card]")).toBeNull();
    expect(JSON.stringify(hub.calls)).not.toContain(report);
    noAgentMessage();
  });

  it("shows blocking count and reviewer in kicker, keeps only line 1 as title, and preserves full q.question as answer key", async () => {
    const rich: Interaction = {
      ...review,
      blocking_count: 1,
      reviewer_launcher: "codex",
      reviewer_model: "gpt-5",
      questions: [{
        question: fallbackQuestion,
        header: "Review complete",
        multi_select: false,
        options: [
          { label: sendLabel },
          { label: dismissLabel, action: "defer" },
        ],
      }],
    };
    Object.assign(getState(), { interactions: [rich], answered: {} });
    act(() => root.render(<Dock />));
    const cardText = host.textContent ?? "";
    expect(cardText).toContain(t("lib-turns.findings", { count: 2 }));
    expect(cardText).toContain(t("chat-session-review.blocking", { count: 1 }));
    expect(cardText).toContain("codex (gpt-5)");
    expect(cardText).toContain("Independent review");
    expect(cardText).not.toContain("FALLBACK_BODY_ONLY");
    expect(cardText).toContain(report);

    await click(sendLabel);
    expect(hub.calls).toEqual([{
      path: "/interactions/review-card-1/resolve",
      body: { answers: { [fallbackQuestion]: sendLabel } },
    }]);
  });

  it("handles CRLF and blank first-line titles while preserving exact raw q.question as answer key", async () => {
    const crlfQuestion = "  Independent CRLF review  \r\n2 findings\r\n\r\nBODY_LINE";
    Object.assign(getState(), {
      interactions: [{
        ...review,
        questions: [{ ...review.questions![0], question: crlfQuestion }],
      }],
      answered: {},
    });
    act(() => root.render(<Dock />));
    expect(host.textContent).toContain("Independent CRLF review");
    expect(host.textContent).not.toContain("BODY_LINE");
    await click(sendLabel);
    expect(hub.calls[0].body).toEqual({ answers: { [crlfQuestion]: sendLabel } });

    hub.calls.length = 0;
    const blankFirstLine = "   \r\nSecond line body\r\nMore details";
    Object.assign(getState(), {
      interactions: [{
        ...review,
        questions: [{ ...review.questions![0], question: blankFirstLine, header: "Review complete" }],
      }],
      answered: {},
    });
    act(() => root.render(<Dock />));
    expect(host.textContent).toContain("Review complete");
    expect(host.textContent).not.toContain("Second line body");
    await click(dismissLabel);
    expect(hub.calls[0].body).toEqual({ answers: { [blankFirstLine]: dismissLabel } });
  });

  it("formats kicker across reviewer-only, zero-blocking, and blocking-without-review_count combinations", () => {
    const cases: { name: string; ix: Interaction; want: string[]; forbid: string[] }[] = [
      {
        name: "reviewer_launcher only with whitespace trimmed",
        ix: { ...review, review_count: undefined, blocking_count: undefined, reviewer_launcher: "  codex  ", reviewer_model: "   " },
        want: ["codex"],
        forbid: ["(codex)", t("chat-session-review.blocking", { count: 0 })],
      },
      {
        name: "reviewer_model only",
        ix: { ...review, review_count: undefined, blocking_count: undefined, reviewer_launcher: "", reviewer_model: " gpt-5 " },
        want: ["gpt-5"],
        forbid: ["()"],
      },
      {
        name: "blocking_count === 0 omits blocking pill",
        ix: { ...review, review_count: 2, blocking_count: 0, reviewer_launcher: "claude", reviewer_model: "claude" },
        want: [t("lib-turns.findings", { count: 2 }), "claude"],
        forbid: [t("chat-session-review.blocking", { count: 0 }), "claude (claude)"],
      },
      {
        name: "blocking_count > 0 renders even when review_count is omitted",
        ix: { ...review, review_count: undefined, blocking_count: 2, reviewer_launcher: "codex", reviewer_model: "gpt-5" },
        want: [t("chat-session-review.blocking", { count: 2 }), "codex (gpt-5)"],
        forbid: [],
      },
    ];
    for (const tc of cases) {
      Object.assign(getState(), { interactions: [tc.ix], answered: {} });
      act(() => root.render(<Dock />));
      const text = host.textContent ?? "";
      for (const w of tc.want) expect(text, `${tc.name} missing ${w}`).toContain(w);
      for (const f of tc.forbid) expect(text, `${tc.name} unexpected ${f}`).not.toContain(f);
    }
  });

  it("prefers server-formatted ix.summary over frontend kicker reconstruction", () => {
    const withSummary: Interaction = {
      ...review,
      summary: "  Server summary · 2 findings · 1 blocking · codex (gpt-5)  ",
      review_count: 9,
      blocking_count: 4,
      reviewer_launcher: "claude",
      reviewer_model: "opus",
    };
    Object.assign(getState(), { interactions: [withSummary], answered: {} });
    act(() => root.render(<Dock />));
    const text = host.textContent ?? "";
    expect(text).toContain("Server summary · 2 findings · 1 blocking · codex (gpt-5)");
    expect(text).not.toContain("claude (opus)");
  });

  it("supports plan and decision review_kind cards with summary priority and no green approve styling", () => {
    for (const kind of ["plan", "decision"] as const) {
      const card: Interaction = {
        ...review,
        review_kind: kind,
        review_content_hash: "sha256:" + "a".repeat(64),
        review_count: undefined,
        blocking_count: undefined,
        summary: "No blocking issues found; check uncovered scope.",
      };
      Object.assign(getState(), { interactions: [card], answered: {} });
      act(() => root.render(<Dock />));
      expect(host.querySelector(`[data-review-kind='${kind}']`)).not.toBeNull();
      expect(host.querySelector("[data-review-advisory]")).not.toBeNull();
      expect(host.textContent).toContain("No blocking issues found; check uncovered scope.");
      expect(host.innerHTML).not.toContain("bg-green");
      expect(host.innerHTML).not.toContain("text-green");
    }
  });
});
