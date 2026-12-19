// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import { interactionID } from "../lib/ids-wire";
import { loadPages } from "../lib/lazy-page";
import { getState, reset, upsertSession } from "../lib/store";
import type { Todo } from "../lib/todos";
import type { Interaction } from "../lib/types";
import { NeedsYouBody } from "../views/assistant/TaskRows";
import { OverviewNeedsYouDecisions } from "../views/OverviewNeedsYouDecisions";
import { homeNeedsYouDecisions } from "../lib/home-needs-you";
import { QuestionCard } from "../views/chat/Interactions";

vi.hoisted(() => {
  window.matchMedia ??= ((media: string) => ({
    media, matches: false, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {},
    removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

await loadPages();

const prompt = "Which rollout should proceed?";
const fallback = "The pilot had <strong>two warnings</strong>.";
const raw = {
  title: "Rollout evidence",
  fallback,
  sections: [
    { items: [
      { type: "table", columns: [{ title: "Phase" }, { title: "Warnings" }], rows: [["Pilot", "2"]], sortable: true, cell_styles: [{ row: 0, col: 1, tone: "caution", badge: { text: "Review" } }] },
      { type: "markdown", text: "[Operator notes](https://example.com/notes)" },
      { type: "image", alt: "Pilot topology", src: { url: "https://example.com/pilot.png" } },
      { type: "text", text: "Hidden item", visible: false },
    ] },
    { visible: false, items: [{ type: "text", text: "Hidden section" }] },
  ],
};
const question: Interaction = {
  id: "ix_rollout", kind: "question", tool_name: "ask_user", machine_id: "hub", session_id: "main",
  questions: [{ question: prompt, options: [{ label: "Run pilot" }, { label: "Wait" }] }],
};

type Density = "auto" | "compact" | "text_only";
let host: HTMLDivElement;
let root: Root;
const onAnswer = vi.fn(async () => true);
const fetchMock = vi.fn(async () => Response.json({}));
const evidence = () => host.querySelector("[data-context-view]");
const visual = () => host.querySelector("[data-context-view-visual]");
const renderQuestion = async (value: unknown, density: Density = "auto") => {
  Object.assign(getState(), { assistant: { visual_answers_density: density } });
  await act(async () => root.render(<QuestionCard ix={{ ...question, context_view: value }} canApprove onAnswer={onAnswer} />));
  if (value && density !== "text_only") {
    await act(async () => { await import("./ContextViewBody"); });
  }
};

beforeEach(() => {
  onAnswer.mockClear();
  fetchMock.mockClear();
  vi.stubGlobal("fetch", fetchMock);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host, { onCaughtError: () => {} });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
});

describe("question evidence", () => {
  it("renders only the plain-text fallback in text-only density, with the question and choices intact", async () => {
    await renderQuestion(raw, "text_only");
    expect(evidence()?.textContent).toBe(fallback);
    expect(evidence()?.querySelector("button,a,strong,table,img,svg")).toBeNull();
    expect(visual()).toBeNull();
    expect(host.textContent).toContain(prompt);
    expect(host.textContent).toContain("Run pilot");
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("shows a folded summary in compact density and opens or closes the static evidence without answering", async () => {
    await renderQuestion(raw, "compact");
    expect(evidence()?.textContent).toContain(fallback);
    expect(visual()).toBeNull();
    const toggle = evidence()?.querySelector("button")!;
    expect(toggle.textContent).toBe(t("ui-disclosure.details"));
    expect(toggle.getAttribute("aria-expanded")).toBe("false");

    act(() => {
      toggle.focus();
      toggle.dispatchEvent(new KeyboardEvent("keydown", { key: "1", bubbles: true, cancelable: true }));
      toggle.click();
    });
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(visual()?.querySelector("table")?.textContent).toContain("Pilot");

    act(() => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(onAnswer).not.toHaveBeenCalled();
    expect(fetchMock).not.toHaveBeenCalled();

    const choose = [...host.querySelectorAll<HTMLButtonElement>("button[data-tap-answer]")].find((button) => button.textContent === "Run pilot");
    await act(async () => choose!.click());
    expect(onAnswer).toHaveBeenCalledExactlyOnceWith({ [prompt]: "Run pilot" });
  });

  it("renders automatically inline without sortable, interactive, or remote media controls", async () => {
    await renderQuestion(raw);
    expect(visual()?.textContent).toContain("Rollout evidence");
    const table = visual()?.querySelector("table");
    expect(table?.textContent).toContain("Pilot");
    expect(table?.querySelector("td.text-orange")?.textContent).toBe("2Review");
    expect(visual()?.textContent).toContain("Operator notes");
    expect(visual()?.textContent).toContain("Pilot topology");
    expect(visual()?.textContent).not.toMatch(/Hidden item|Hidden section/);
    expect(evidence()?.querySelector("button, a, input, iframe, img")).toBeNull();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it.each([
    undefined, null, "{broken JSON", true, [], { fallback: ["invalid"], sections: [] },
  ])("keeps the question answerable when evidence is missing or malformed (%j)", async (value) => {
    await renderQuestion(value);
    expect(evidence()).toBeNull();
    expect(host.textContent).toContain(prompt);
    expect(host.querySelectorAll("button[data-tap-answer]")).toHaveLength(2);
  });

  it.each([
    { fallback, sections: {} },
    { fallback, sections: [{ items: [{ type: "text", text: { unexpected: "object" } }] }] },
    { ...raw, pages: { other: raw } },
    { ...raw, model: { choice: "a" } },
    { ...raw, sections: [{ visible: { $expr: ["eq", "a", "a"] }, items: [{ type: "text", text: "Expression" }] }] },
    { ...raw, sections: [{ items: [{ type: "cell_strip", cells: [{ label: { $expr: ["get", "choice"] } }] }] }] },
    { ...raw, sections: [{ items: [{ type: "row", title: "Use saved setting", control: { kind: "toggle", name: "enabled", value: true } }] }] },
    { ...raw, sections: [{ items: [{ type: "row", title: "Open page", action: { id: "load", push: { page: "private" } } }] }] },
    { ...raw, sections: [{ items: [{ type: "graph", nodes: [{ id: "node", title: "Node", action: { id: "set", set: { choice: "b" } } }] }] }] },
    { ...raw, sections: [{ items: [{ type: "html", html: "<button>Send</button>" }, { type: "control_bar", kind: "pills", bind: "choice" }] }] },
  ])("safely falls back for malformed or active view data (%#)", async (value) => {
    await renderQuestion(value);
    expect(evidence()?.textContent).toBe(fallback);
    expect(visual()).toBeNull();
    expect(evidence()?.querySelector("button, a, input, iframe")).toBeNull();
    expect(host.textContent).toContain(prompt);
    expect(host.querySelectorAll("button[data-tap-answer]")).toHaveLength(2);
    expect(onAnswer).not.toHaveBeenCalled();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("shows the attachment on the expanded Needs you card alongside its answer options", async () => {
    const at = "2026-12-01T10:00:00Z";
    upsertSession({
      machine_id: question.machine_id, session_id: question.session_id, title: "Rollout", status: "idle", cwd: "",
      state: "needs_you", capabilities: { read: true, send: true, approve: true },
    });
    const todo: Todo = { id: "todo_rollout", title: "Rollout", origin: "direction", created_at: at, updated_at: at };
    const ix = { ...question, context_view: raw };
    await act(async () => root.render(<NeedsYouBody item={{ kind: "task", key: todo.id, todo, status: "needs_you", asks: [ix], countsOpen: true }} tray />));
    const row = host.querySelector("[data-needs-row]");
    expect(row?.querySelector("[data-context-view-visual] table")?.textContent).toContain("Pilot");
    expect(row?.textContent).toContain(prompt);
    expect(row?.querySelectorAll("button[data-tap-answer]")).toHaveLength(2);
  });

  it("shows only evidence explicitly linked to an Overview decision in the same manager", async () => {
    const at = "2026-12-01T10:00:00Z";
    const todo: Todo = {
      id: "todo_rollout", title: "Rollout", origin: "direction", created_at: at, updated_at: at,
      ask: { asked_at: at, outcome: "decide", verdict: "Needs decision", question: "Choose a separate maintenance window", options: [{ label: "Start maintenance", leads_to: "" }] },
      view: { phase: "needs_you", section: "needs_you", reason: "agent_asks", rank: 0,
        asks: [{ id: "run:rollout", kind: "question", home: "run", text: prompt, interaction: interactionID(question.id) }] },
    };
    const interactions = [
      { ...question, manager: "other", context_view: { ...raw, title: "Different manager" } },
      { ...question, id: "ix_unrelated", context_view: { ...raw, title: "Unrelated question" } },
      { ...question, context_view: raw },
    ];
    expect(homeNeedsYouDecisions([todo], interactions.slice(0, 2))).toEqual([]);
    expect(homeNeedsYouDecisions([todo], [{ ...question, context_view: { fallback: true } }])).toEqual([]);
    const decisions = homeNeedsYouDecisions([todo], interactions);
    expect(decisions).toEqual([todo]);
    await act(async () => root.render(<OverviewNeedsYouDecisions todos={decisions} interactions={interactions} />));
    expect(host.querySelectorAll("[data-context-view]")).toHaveLength(1);
    expect(visual()?.textContent).toContain("Rollout evidence");
    expect(host.textContent).not.toMatch(/Different manager|Unrelated question|Choose a separate maintenance window|Start maintenance/);
    expect(host.textContent).toContain(prompt);
    expect(host.textContent).toContain(t("approval-impact.review"));
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
