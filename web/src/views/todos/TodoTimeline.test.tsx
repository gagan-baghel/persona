// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TodoRound, TodoRunRef, TodoTimelineEntry } from "../../lib/todo-view-wire";

const apiMock = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (original) => ({
  ...(await original<typeof import("../../lib/api")>()),
  api: (...args: unknown[]) => apiMock(...args),
}));

const { ApiError } = await import("../../lib/api");
const { initI18n, t } = await import("../../i18n");
const { TodoTimelineSection: TodoTimeline } = await import("./TodoTimeline");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let root: Root;

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const draw = async (todoId = "todo-1", manager?: string, updatedAt?: string) => {
  await act(async () => root.render(<TodoTimeline todoId={todoId} manager={manager} updatedAt={updatedAt} />));
  await flush();
};
const entry = (id: string, type: TodoTimelineEntry["type"], text?: string, line?: TodoTimelineEntry["line"]): TodoTimelineEntry => ({
  id,
  type,
  at: `2026-12-01T09:${id.replace(/\D/g, "").padStart(2, "0").slice(-2)}:00Z`,
  actor: { kind: type === "instruction" || type === "answer" ? "owner" : "persona" },
  ...(text ? { text } : {}),
  ...(line ? { line } : {}),
});
const round = (id: string, kind: TodoRound["kind"], entries: TodoTimelineEntry[], header?: TodoTimelineEntry): TodoRound => ({
  id,
  kind,
  at: entries[0]?.at ?? header?.at ?? "2026-12-01T09:00:00Z",
  ...(header ? { header } : {}),
  entries,
});
const section = () => host.querySelector<HTMLElement>("[data-testid=todo-timeline]");
const rows = () => [...host.querySelectorAll<HTMLElement>("[data-testid=todo-timeline-entry]")];

beforeEach(async () => {
  await initI18n("en");
  apiMock.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  document.body.innerHTML = "";
});

describe("TodoTimeline", () => {
  it("separates run names, actions and notes in the task feed and keeps ordinary quotes intact", async () => {
    const run = { machine_id: "studio", session_id: "s1" } as TodoRunRef;
    const actor = { kind: "run" as const, run };
    const entries = [
      entry("1", "instruction", "> Comment 1 > Selected text: > > Original line > > Please do this"),
      entry("2", "instruction", "> Comment 2\n> Selected text:\n> > Selected passage\n>\n> Use this"),
      entry("3", "instruction", "> Just a quote"),
      { ...entry("4", "run_started", undefined, { key: "run_started", args: { run: "Plan" } }), actor },
      { ...entry("5", "report", "The migration keeps old and new clients compatible."), actor, question: "Which fields?" },
    ];
    apiMock.mockResolvedValueOnce({ rounds: [round("start", "start", entries)] });
    await act(async () => root.render(<TodoTimeline todoId="todo-1" onProgress={vi.fn()} sessionTitle={() => "Plan"} />));
    await flush();
    expect(rows()[0].querySelector("strong")?.textContent).toBe("Plan");
    expect(rows()[0].querySelector("p")?.textContent).toBe(entries[4].text);
    expect(rows()[1].querySelector(".task-progress-head span:not([aria-hidden])")?.textContent).toBe(t("todo-timeline.action_run_started"));
    expect(rows()[1].textContent?.match(/Plan/g)).toHaveLength(1);
    expect(rows()[2].querySelector("p")?.textContent).toBe("> Just a quote");
    expect(rows()[3].querySelector("blockquote")?.textContent).toBe("Selected passage");
    expect(rows()[4].querySelector("p")?.textContent).toBe("Please do this");
    expect(rows()[4].querySelector("blockquote")?.textContent).toBe("Original line");
  });

  it("attributes reports without run metadata only to a unique Agent and folds overflowing entries independently", async () => {
    const agent = { machine_id: "studio", session_id: "s1", title: "Planner", linked_at: "2026-12-01T09:00:00Z" };
    const report = { ...entry("2", "report", "A long report\n".repeat(20), { key: "report", args: { kind: "done" } }), actor: { kind: "run" as const } };
    const request = entry("0", "instruction", "Plan the release");
    apiMock.mockResolvedValueOnce({ rounds: [round("start", "start", [entry("1", "parked", "Waiting for feedback"), report], request)] });
    const height = vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(function (this: Element) {
      return this.textContent?.includes("A long report") ? 400 : 0;
    });
    const onProgress = vi.fn();
    await act(async () => root.render(<TodoTimeline todoId="todo-1" onProgress={onProgress} agents={[agent]} />));
    await flush();
    height.mockRestore();
    expect(rows()[0].textContent).toContain("Planner");
    expect(rows()[0].textContent).toContain(t("todo-timeline.action_done"));
    expect(rows()[1].textContent).toContain(t("todo-timeline.action_parked"));
    expect(rows()[2].textContent).toContain(t("todo-timeline.action_original"));
    expect(rows()[1].querySelector("button")).toBeNull();
    const button = rows()[0].querySelector("button")!;
    expect(button.getAttribute("aria-expanded")).toBe("false");
    act(() => button.click());
    expect(button.getAttribute("aria-expanded")).toBe("true");
    act(() => button.click());
    expect(button.getAttribute("aria-expanded")).toBe("false");
    const other = { ...agent, session_id: "s2", title: "Writer" };
    await act(async () => root.render(<TodoTimeline todoId="todo-1" onProgress={onProgress} agents={[agent, other]} />));
    expect(rows()[0].querySelector("strong")?.textContent).toBe(t("todo-timeline.agent"));
    apiMock.mockResolvedValueOnce({ rounds: [round("start", "start", [{ ...report, run: { session_id: "s2" } as TodoRunRef }])] });
    await act(async () => root.render(<TodoTimeline todoId="todo-2" onProgress={onProgress} agents={[agent, other]} />));
    await flush();
    expect(rows()[0].querySelector("strong")?.textContent).toBe("Writer");
  });

  it("draws owner work, decisions, cardless supervision, a busy-service pause and hand-offs from the real round shape", async () => {
    const rounds = [
      round("start", "start", [
        entry("1", "run_started", undefined, { key: "run_started", args: { run: "Release helper" } }),
        entry("2", "run", "Writing the summary"),
      ]),
      round("decision", "owner", [entry("3", "decision", "Use the simpler option")], entry("4", "answer", "Keep it simple")),
      round("background", "background", [
        entry("5", "report", "Checked the release notes without opening a card"),
        entry("6", "report", "The service is busy. Waiting before trying again.", { key: "report", args: { kind: "blocked" } }),
        entry("7", "review", "The second check looks good", { key: "review", args: { verdict: "rework" } }),
      ]),
    ];
    apiMock.mockResolvedValueOnce({ rounds });
    await draw();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-testid=todo-timeline-toggle]")!.click());
    await flush();

    expect(section()?.textContent).toContain("Activity");
    const text = section()?.textContent ?? "";
    for (const wanted of [
      "Release helper started",
      "Writing the summary",
      "Keep it simple",
      "Use the simpler option",
      "Checked the release notes without opening a card",
      "The service is busy. Waiting before trying again.",
      "The second check looks good",
    ]) expect(text).toContain(wanted);
    expect(rows().map((row) => row.dataset.entryType)).toEqual([
      "run_started", "run", "answer", "decision", "report", "report", "review",
    ]);
  });

  it("shows only the latest four at first and clearly expands and collapses", async () => {
    const rounds = [round("many", "background", Array.from({ length: 7 }, (_, i) => entry(String(i + 1), "report", `Update ${i + 1}`)))];
    apiMock.mockResolvedValueOnce({ rounds });
    await draw();

    expect(rows().map((row) => row.textContent)).toEqual(["Update 4", "Update 5", "Update 6", "Update 7"].map((text) => expect.stringContaining(text)));
    const toggle = host.querySelector<HTMLButtonElement>("[data-testid=todo-timeline-toggle]")!;
    expect(toggle.textContent).toBe(t("todo-timeline.show_more"));
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await act(async () => toggle.click());
    expect(rows()).toHaveLength(7);
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(toggle.textContent).toBe(t("todo-timeline.show_less"));
    await act(async () => toggle.click());
    expect(rows()).toHaveLength(4);
  });

  it("keeps multi-page history oldest first: the latest four events collapsed, all eight in order when expanded", async () => {
    const r1 = round("r1", "start", [entry("1", "run_started", "Oldest update 1"), entry("2", "run", "Oldest update 2")]);
    const r2 = round("r2", "background", [entry("3", "report", "Oldest update 3"), entry("4", "report", "Oldest update 4")]);
    const r3 = round("r3", "background", [entry("5", "report", "Newer update 5"), entry("6", "report", "Newer update 6")]);
    const r4 = round("r4", "owner", [entry("7", "decision", "Newer update 7"), entry("8", "answer", "Newer update 8")]);
    apiMock.mockResolvedValueOnce({ rounds: [r3, r4], more: true }).mockResolvedValueOnce({ rounds: [r1, r2] });

    await draw();

    expect(rows().map((row) => row.textContent)).toEqual(
      ["Newer update 5", "Newer update 6", "Newer update 7", "Newer update 8"].map((text) => expect.stringContaining(text)),
    );
    expect(apiMock.mock.calls.map(([, init]) => (init as { query: Record<string, string> }).query)).toEqual([
      { limit: "100" },
      { limit: "100", before: "r3" },
    ]);

    await act(async () => host.querySelector<HTMLButtonElement>("[data-testid=todo-timeline-toggle]")!.click());
    await flush();
    expect(rows().map((row) => row.textContent)).toEqual(
      [
        "Oldest update 1", "Oldest update 2", "Oldest update 3", "Oldest update 4",
        "Newer update 5", "Newer update 6", "Newer update 7", "Newer update 8",
      ].map((text) => expect.stringContaining(text)),
    );
  });

  it("stays hidden for no events and skips unknown newer event types", async () => {
    apiMock.mockResolvedValueOnce({ rounds: [] });
    await draw();
    expect(section()).toBeNull();

    apiMock.mockResolvedValueOnce({ rounds: [round("future", "background", [{ ...entry("1", "report", "Known"), type: "future_kind" } as unknown as TodoTimelineEntry])] });
    await draw("todo-2");
    expect(section()).toBeNull();
  });

  it.each([404, 501])("silently disappears on an old hub's %d with no error copy or console error", async (status) => {
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      apiMock.mockRejectedValueOnce(new ApiError(status, "missing route", {}));
      await draw();
      expect(section()).toBeNull();
      expect(host.textContent).not.toContain(t("todo-timeline.load_failed"));
      expect(consoleError).not.toHaveBeenCalled();
    } finally {
      consoleError.mockRestore();
    }
  });

  it("offers a quiet retry after a 503 and then draws the recovered activity", async () => {
    apiMock.mockRejectedValueOnce(new ApiError(503, "try later", {}));
    await draw();
    expect(section()?.textContent).toContain(t("todo-timeline.load_failed"));
    const retry = host.querySelector<HTMLButtonElement>("[data-testid=todo-timeline-retry]")!;
    expect(retry.textContent).toBe(t("todo-timeline.retry"));

    apiMock.mockResolvedValueOnce({ rounds: [round("ok", "background", [entry("1", "report", "Recovered")])] });
    await act(async () => retry.click());
    await flush();
    expect(section()?.textContent).toContain("Recovered");
    expect(section()?.textContent).not.toContain(t("todo-timeline.load_failed"));
  });

  it("aborts the old read and cannot overwrite a newly selected to-do when the old answer arrives late", async () => {
    let resolveOld!: (value: unknown) => void;
    const oldRead = new Promise((resolve) => { resolveOld = resolve; });
    apiMock.mockImplementationOnce((_path, init) => {
      const signal = (init as { signal: AbortSignal }).signal;
      return oldRead.finally(() => expect(signal.aborted).toBe(true));
    });
    await draw("old");
    apiMock.mockResolvedValueOnce({ rounds: [round("new", "background", [entry("2", "report", "New to-do activity")])] });
    await draw("new");

    await act(async () => resolveOld({ rounds: [round("old", "background", [entry("1", "report", "Old to-do activity")])] }));
    await flush();
    expect(section()?.textContent).toContain("New to-do activity");
    expect(section()?.textContent).not.toContain("Old to-do activity");
  });

  it("does not repeat an answer whose question is already shown as the main line", async () => {
    const repeated = entry("ask", "ask", "Need a date?");
    repeated.question = "Need a date?";
    apiMock.mockResolvedValueOnce({ rounds: [round("ask", "background", [repeated])] });
    await draw();
    const row = rows()[0]!;
    expect(row.textContent?.split("Need a date?").length).toBe(2);
  });

  it("keeps the previous timeline visible while a same-selection refresh is in flight", async () => {
    apiMock.mockResolvedValueOnce({ rounds: [round("old", "background", [entry("1", "report", "Old activity")])] });
    await draw();
    expect(section()?.textContent).toContain("Old activity");

    let releaseRefresh!: (value: unknown) => void;
    const refresh = new Promise((resolve) => {
      releaseRefresh = resolve;
    });
    apiMock.mockReturnValueOnce(refresh);

    await act(async () => {
      root.render(<TodoTimeline todoId="todo-1" manager={undefined} updatedAt="2026-12-01T10:00:00Z" />);
    });
    // The updatedAt refresh is pending: the old rounds must stay mounted instead of the section blinking to null.
    expect(section()?.textContent).toContain("Old activity");
    expect(section()?.textContent).not.toContain("New activity");

    await act(async () => {
      releaseRefresh({ rounds: [round("new", "background", [entry("2", "report", "New activity")])] });
      await Promise.resolve();
    });
    await flush();
    expect(section()?.textContent).toContain("New activity");
  });

  it("refreshes when the to-do changes without collapsing the reader's expanded history", async () => {
    apiMock.mockResolvedValueOnce({ rounds: [round("many", "background", Array.from({ length: 7 }, (_, i) => entry(String(i + 1), "report", `Update ${i + 1}`)))] });
    await draw();
    await act(async () => host.querySelector<HTMLButtonElement>("[data-testid=todo-timeline-toggle]")!.click());
    expect(rows()).toHaveLength(7);

    apiMock.mockResolvedValueOnce({ rounds: [round("new", "background", Array.from({ length: 5 }, (_, i) => entry(String(8 + i), "report", `New update ${i + 1}`)))] });
    await draw("todo-1", undefined, "2026-12-01T10:00:00Z");
    expect(apiMock).toHaveBeenCalledTimes(2);
    expect(host.querySelector("[data-testid=todo-timeline-toggle]")?.getAttribute("aria-expanded")).toBe("true");
    expect(rows()).toHaveLength(5);
  });

  it("skips unknown entry types without showing a raw enum", async () => {
    const hub = entry("hub", "relay", "The hub passed this on");
    hub.actor = { kind: "hub" };
    const lead = entry("lead", "decision", "The lead decided");
    lead.actor = { kind: "lead" };
    const future = entry("future", "report", "Future");
    future.type = "future_kind" as TodoTimelineEntry["type"];
    apiMock.mockResolvedValueOnce({ rounds: [round("actors", "background", [hub, lead, future as TodoTimelineEntry])] });

    await draw();
    expect(section()?.textContent).toContain("Persona server");
    expect(section()?.textContent).toContain("Lead");
    expect(rows()).toHaveLength(2);
  });

  it("names a run once on its own start line and never squeezes the text beside a long actor (#30201)", async () => {
    const title = "A long release helper run title";
    const run = { machine_id: "m1", session_id: "s1", title } as TodoRunRef;
    const byRun = (e: TodoTimelineEntry) => ({ ...e, actor: { kind: "run" as const, run }, run });
    const started = byRun(entry("1", "run_started", undefined, { key: "run_started" }));
    const other = byRun(entry("2", "run_started", undefined, { key: "run_started", args: { run: "Another run" } }));
    const summary = byRun(entry("3", "run", "Writing the summary"));
    apiMock.mockResolvedValueOnce({ rounds: [round("runs", "start", [started, other, summary])] });

    await draw();
    const [first, second, third] = rows();
    expect(first.querySelector("[data-testid=todo-timeline-actor]")).toBeNull();
    expect(first.textContent).toContain(t("todo-timeline.run_started", { run: title }));
    expect(second.querySelector("[data-testid=todo-timeline-actor]")?.textContent).toBe(title);
    const actor = third.querySelector<HTMLElement>("[data-testid=todo-timeline-actor]")!;
    expect(actor.textContent).toBe(title);
    expect(actor.title).toBe(title);
    // The layout itself is checked in screenshots; here, the classes that hold it: the actor may shrink and truncate,
    // and the text keeps 12rem before it wraps onto its own line.
    expect(actor.classList).toContain("truncate");
    expect(actor.classList).not.toContain("shrink-0");
    expect(actor.nextElementSibling?.classList).toContain("basis-48");
  });

  it("has a localized fallback for a closed entry without a line key", async () => {
    const closed = entry("closed", "closed");
    delete (closed as Partial<TodoTimelineEntry>).line;
    apiMock.mockResolvedValueOnce({ rounds: [round("closed", "background", [closed])] });
    await draw();
    expect(section()?.textContent).toContain(t("todo-timeline.entry_closed"));
    expect(section()?.textContent).not.toContain("todo-timeline.entry_closed");
  });

  // The hub shape for a fixed owner reply to a needs-user review (server timeline ownerResponse): an answer entry
  // carrying only the question and an owner_response line, with no text or choice.
  const fixedReply = (id: string, response: string, question: string): TodoTimelineEntry => ({
    id,
    type: "answer",
    at: `2026-12-01T09:0${id.slice(-1)}:00Z`,
    actor: { kind: "owner" },
    question,
    line: { key: "owner_response", args: { response } },
  });

  it("renders all three fixed owner replies from the real answer+owner_response wire shape", async () => {
    apiMock.mockResolvedValueOnce({
      rounds: [round("owner", "owner", [
        fixedReply("1", "decide_yourself", "Should I book the morning train?"),
        fixedReply("2", "not_what_i_asked", "Which venue did you mean?"),
        fixedReply("3", "explain_first", "What will this change?"),
      ])],
    });
    await draw();

    const text = section()?.textContent ?? "";
    expect(text).toContain(t("todo-timeline.response_decide"));
    expect(text).toContain(t("todo-timeline.response_not_asked"));
    expect(text).toContain(t("todo-timeline.response_explain"));
    expect(text).not.toContain(t("todo-timeline.entry_answer"));
    // The question the fixed reply answered stays visible as the entry's detail line.
    expect(text).toContain("Should I book the morning train?");
    expect(rows().map((row) => row.dataset.entryType)).toEqual(["answer", "answer", "answer"]);
  });

  it("falls back to the generic answer copy for an owner_response line whose response is unknown", async () => {
    apiMock.mockResolvedValueOnce({
      rounds: [round("owner", "owner", [fixedReply("1", "a_future_reply", "Old question?")])],
    });
    await draw();
    expect(section()?.textContent).toContain(t("todo-timeline.entry_answer"));
  });

  it("keeps the ordinary answer rendering for answer entries that carry text or a choice", async () => {
    const withText = entry("1", "answer", "Book the morning train");
    const withChoice: TodoTimelineEntry = { ...entry("2", "answer"), choice: "The larger one" };
    const bare = entry("3", "answer");
    apiMock.mockResolvedValueOnce({ rounds: [round("answers", "owner", [withText, withChoice, bare])] });
    await draw();

    const text = section()?.textContent ?? "";
    expect(text).toContain("Book the morning train");
    expect(text).toContain("The larger one");
    expect(text).toContain(t("todo-timeline.entry_answer"));
  });

  it("keeps en, zh-Hans and ja complete and out of the startup namespace list", async () => {
    const [en, zh, ja, startup] = await Promise.all([
      import("../../i18n/locales/en/todo-timeline.json"),
      import("../../i18n/locales/zh-Hans/todo-timeline.json"),
      import("../../i18n/locales/ja/todo-timeline.json"),
      import("../../i18n/startup-namespaces.json"),
    ]);
    expect(Object.keys(en.default).sort()).toEqual(Object.keys(zh.default).sort());
    expect(Object.keys(en.default).sort()).toEqual(Object.keys(ja.default).sort());
    expect(startup.default).not.toContain("todo-timeline");

    for (const lang of ["en", "zh-Hans", "ja"] as const) {
      await initI18n(lang);
      apiMock.mockResolvedValueOnce({ rounds: [round(lang, "background", [entry("1", "report", `Words ${lang}`)])] });
      await draw(lang);
      expect(section()?.querySelector("h2")?.textContent).toBe(t("todo-timeline.title"));
      expect(section()?.textContent).not.toContain("todo-timeline.title");
      await act(async () => root.unmount());
      root = createRoot(host);
    }
  });
});
