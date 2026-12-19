// @vitest-environment jsdom
// The History tab's list (#23235, the design the owner approved on 2026-12-06): one compact row per record under the
// day it happened, today's rows saying how long ago and the days before it leaving their times to the heading and the
// row's menu, and consecutive routine successes of one task as one row that opens in place.
process.env.TZ = "Asia/Shanghai"; // which calendar day a record falls on is read in the device's zone
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t, type Lang } from "../../i18n";
import { when, whenExact } from "../../lib/format";
import type { AssistantNotification, InteractionHistoryRecord } from "../../lib/notifications-timeline";
import type { Todo } from "../../lib/todos";
import type { Interaction, Machine, Session } from "../../lib/types";

const NOW = Date.parse("2026-12-06T12:00:00+08:00");
const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
/** `ms` before the pinned now. */
const ago = (ms: number) => new Date(NOW - ms).toISOString();

(globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;

const apiMock = vi.hoisted(() => vi.fn());
const fakeStore = vi.hoisted(() => ({
  interactions: [] as Interaction[],
  todos: [] as Todo[],
  machines: [{ id: "mac-1", name: "Studio Mac", online: true }] as Machine[],
  sessions: [] as Session[],
  assistant: {
    machine_id: "mac-1",
    main: "chat-main",
    conversations: [{ machine_id: "mac-1", session_id: "chat-main", title: "Main chat", cwd: "", status: "idle", assistant: true }] as Session[],
  },
}));

vi.mock("../../lib/api", async (importOriginal) => {
  const real = await importOriginal<typeof import("../../lib/api")>();
  return {
    ...real,
    api: (...args: unknown[]) => apiMock(...args),
  };
});

vi.mock("../../lib/store", async (importOriginal) => {
  const real = await importOriginal<typeof import("../../lib/store")>();
  return {
    ...real,
    onHubEvent: () => () => {},
    useStore: <T,>(select: (s: ReturnType<typeof real.getState>) => T) =>
      select({
        ...real.getState(),
        loaded: true,
        machines: fakeStore.machines,
        interactions: fakeStore.interactions,
        todos: fakeStore.todos,
        assistant: fakeStore.assistant as ReturnType<typeof real.getState>["assistant"],
      }),
  };
});

vi.mock("../../lib/sessions", async (importOriginal) => {
  const real = await importOriginal<typeof import("../../lib/sessions")>();
  return {
    ...real,
    useAgentSessions: () => fakeStore.sessions,
  };
});

const { ApiError } = await import("../../lib/api");
const { InboxHistory } = await import("./InboxHistory");

async function flush() {
  for (let i = 0; i < 6; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
}

describe("Inbox History tab", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(NOW);
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
    apiMock.mockReset();
    fakeStore.interactions = [];
    fakeStore.todos = [];
    fakeStore.sessions = [];
  });

  afterEach(async () => {
    await act(async () => {
      root.unmount();
    });
    host.remove();
    vi.useRealTimers();
  });

  it("draws every record as one row under its day, newest first, and leaves waiting requests to Needs you", async () => {
    const notifications: AssistantNotification[] = [
      {
        id: "ntf_alert",
        kind: "notify_user",
        title: "Canary finished",
        body: "All regions healthy",
        at: ago(10 * MIN),
        machine_id: "mac-1",
        session_id: "sched-canary",
        task_title: "Canary Watch",
        ack: { state: "unhandled" },
      },
      {
        id: "run_failed",
        kind: "routine_push",
        title: "Backup check",
        body: "Connection timed out",
        at: ago(DAY + 2 * HOUR),
        machine_id: "mac-1",
        session_id: "sched-backup",
        task_title: "Backup check",
        run_status: "failed",
        ack: { state: "unhandled" },
      },
      {
        // the newest of the two says what that run found; the row over them is the task, not this sentence
        id: "run_a",
        kind: "routine_push",
        title: "3 things done today, 2 meetings tomorrow",
        at: ago(2 * DAY + HOUR),
        machine_id: "mac-1",
        session_id: "sched-evening",
        task_title: "Evening review",
        run_status: "ok",
        ack: { state: "handled", at: ago(2 * DAY) },
      },
      {
        id: "run_b",
        kind: "routine_push",
        title: "Evening review",
        at: ago(2 * DAY + 2 * HOUR),
        machine_id: "mac-1",
        session_id: "sched-evening",
        task_title: "Evening review",
        run_status: "ok",
        ack: { state: "handled", at: ago(2 * DAY) },
      },
    ];
    const history: InteractionHistoryRecord[] = [
      {
        interaction: {
          id: "ix_replied",
          kind: "question",
          machine_id: "mac-1",
          session_id: "chat-main",
          questions: [{ header: "Target branch", question: "Merge to main?" }],
          created_at: ago(3 * HOUR + 5 * MIN),
        },
        status: "resolved",
        resolved_at: ago(3 * HOUR),
        resolution: { option: "Yes", answered_by: "user" },
        ended_by: "device",
        answered_via: { kind: "device", device_id: "dev_web", device: "Work browser", platform: "web", role: "full", owner: true },
      },
    ];
    fakeStore.interactions = [
      {
        id: "ix_live",
        kind: "permission",
        machine_id: "mac-1",
        session_id: "agent-1",
        tool_name: "Bash",
        tool_input: { command: "npm test" },
        created_at: ago(5 * MIN),
      },
    ];
    fakeStore.todos = [
      {
        id: "todo_need",
        title: "Approve schema rollout",
        effective_direction_name: "Storage",
        created_at: ago(2 * HOUR),
        updated_at: ago(90 * MIN),
        supervision: { supervisor: "dir-storage", state: "needs_user", reviews: [{ at: ago(90 * MIN), verdict: "needs_user", reason: "Confirm window" }] },
        ask: { outcome: "decide", asked_at: ago(90 * MIN), verdict: "Confirm window", options: [{ label: "Now", leads_to: "" }, { label: "Tonight", leads_to: "" }] },
        view: { phase: "needs_you", section: "needs_you", reason: "owner_decides", rank: 0 },
      },
    ];

    apiMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/assistant/notifications")) return { notifications };
      if (path.startsWith("/interactions/history")) return { interactions: history };
      throw new Error(`unexpected api call: ${path}`);
    });

    await act(async () => {
      root.render(<InboxHistory />);
    });
    await flush();

    // Newest first. The waiting card (ix_live) and the open decision (todo_need) are Needs you's: not here (#22964).
    const rows = () => [...host.querySelectorAll<HTMLElement>("[data-notification-row]")].map((el) => el.dataset.notificationRow);
    expect(rows()).toEqual(["ntf:ntf_alert", "ix:ix_replied", "ntf:run_failed"]);
    // No handled state and no filter for it any more (#23235).
    expect(host.querySelector("[data-filter-status]")).toBeNull();

    // Every day has a heading: today's is named, an earlier day's is its date by the one time rule.
    const days = [...host.querySelectorAll<HTMLElement>("[data-history-day]")];
    expect(days.map((el) => el.dataset.historyDay)).toEqual(["today", "2026-12-5", "2026-12-4"]);
    expect(days.map((el) => el.querySelector("h2")?.textContent)).toEqual([t("notifications.history_today"), when(ago(DAY + 2 * HOUR)), when(ago(2 * DAY + HOUR))]);

    // Today's rows say how long ago; an earlier day's leave the time to the heading and keep the exact time for its menu.
    const row = (id: string) => host.querySelector<HTMLElement>(`[data-notification-row="${id}"]`)!;
    const words = (id: string) => row(id).querySelector("time")!.firstChild?.textContent;
    expect(words("ntf:ntf_alert")).toBe(when(ago(10 * MIN)));
    expect(row("ntf:ntf_alert").querySelector("time")!.title).toBe(whenExact(ago(10 * MIN)));
    expect(words("ix:ix_replied")).toBe(when(ago(3 * HOUR)));
    expect(row("ntf:run_failed").querySelector("time")).toBeNull();

    // The row's words come in two halves, which a phone draws as its two lines (#23839): the title with the time, then
    // the state word with the summary. A wide screen lays the same four out in one line.
    const half = (id: string, pick: string) => row(id).querySelector(pick)!.parentElement!;
    const titleLine = half("ix:ix_replied", "time");
    const wordsLine = half("ix:ix_replied", "[data-notification-state]");
    expect(titleLine).not.toBe(wordsLine);
    expect(titleLine.textContent).toContain("Target branch");
    expect(titleLine.textContent).not.toContain(t("notifications.state_answered"));
    expect(wordsLine.textContent).toContain(t("notifications.state_answered"));
    expect(wordsLine.querySelector("[data-notification-answered-via]")).not.toBeNull();
    expect(wordsLine.querySelector("time")).toBeNull();

    // The tile's tone says the type and how it went; the word after the title says where it stands.
    expect(days[0].querySelectorAll("[data-notification-tone]").length).toBe(2);
    expect(row("ntf:ntf_alert").dataset.notificationTone).toBe("notice");
    expect(row("ntf:ntf_alert").querySelector("[data-notification-state]")).toBeNull();
    expect(row("ix:ix_replied").dataset.notificationTone).toBe("ok");
    expect(row("ix:ix_replied").querySelector("[data-notification-state]")?.textContent).toBe(t("notifications.state_answered"));
    expect(row("ix:ix_replied").querySelector("[data-notification-answered-via]")?.textContent).toBe("在「Work browser」上");
    expect(row("ntf:run_failed").dataset.notificationTone).toBe("failed");
    expect(row("ntf:run_failed").querySelector("[data-notification-state]")?.textContent).toBe(t("notifications.routine_run_failed"));

    // The whole row opens what the record says, without leaving the list (#23839); the way out is the panel's footer.
    await act(async () => {
      row("ntf:ntf_alert").querySelector<HTMLButtonElement>("[data-notification-open]")!.click();
    });
    const panel = () => host.querySelector<HTMLElement>("[data-history-details]")!;
    expect(panel().dataset.historyDetails).toBe("ntf:ntf_alert");
    const facts = panel().querySelector("[data-history-facts]")!.textContent!;
    expect(facts).toContain(t("notifications.details_when"));
    expect(facts).toContain(whenExact(ago(10 * MIN)));
    expect(facts).toContain("Canary Watch");
    expect(panel().textContent).toContain("All regions healthy");

    // the answered card says its question and the answer it got
    await act(async () => {
      row("ix:ix_replied").querySelector<HTMLButtonElement>("[data-notification-open]")!.click();
    });
    expect(panel().dataset.historyDetails).toBe("ix:ix_replied");
    const answers = panel().querySelector("[data-history-answers]")!.textContent!;
    expect(answers).toContain("Merge to main?");
    expect(answers).toContain("Yes");
    expect(panel().querySelector("[data-history-facts]")!.textContent).toContain("在「Work browser」上");

    const ways = [...panel().querySelectorAll("button")].filter((b) => b.textContent === t("notifications.open_conversation"));
    expect(ways).toHaveLength(1);
    window.history.replaceState(null, "", "/inbox?view=history");
    await act(async () => {
      ways[0].click();
    });
    expect(location.pathname + location.search).toBe("/persona/chat-main?machine=mac-1");

    // The two successes of one task are one row that opens in place.
    const runRow = host.querySelector<HTMLElement>("[data-notification-run]")!;
    expect(runRow.dataset.notificationRun).toBe("run:ntf:run_a");
    expect(runRow.querySelector("button")?.textContent).toContain("Evening review");
    expect(runRow.querySelector("button")?.textContent).not.toContain("3 things done today");
    expect(runRow.querySelector("[data-notification-state]")?.textContent).toBe(t("notifications.run_all_done", { count: 2 }));
    const toggle = runRow.querySelector<HTMLButtonElement>("button")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await act(async () => {
      toggle.click();
    });
    expect(rows()).toEqual(["ntf:ntf_alert", "ix:ix_replied", "ntf:run_failed", "ntf:run_a", "ntf:run_b"]);
    expect(row("ntf:run_a").textContent).toContain("3 things done today, 2 meetings tomorrow");

    // The exact time and the other ways there are in the row's ⋯ menu, not in buttons over the list.
    await act(async () => {
      row("ntf:run_failed").querySelector<HTMLButtonElement>(`button[aria-label="${t("notifications.more_actions")}"]`)!.click();
    });
    const menu = document.querySelector<HTMLElement>('[role="menu"]')!;
    expect(menu.textContent).toContain(whenExact(ago(DAY + 2 * HOUR)));
    expect([...menu.querySelectorAll('[role="menuitem"]')].map((el) => el.textContent)).toEqual([t("notifications.open_conversation")]);
  });

  it("walks the rows with the arrow keys, opens a record with Enter and closes it with Esc (#23907)", async () => {
    const notifications: AssistantNotification[] = [
      { id: "ntf_a", kind: "notify_user", title: "Canary finished", body: "All regions healthy", at: ago(10 * MIN), ack: { state: "unhandled" } },
      { id: "ntf_b", kind: "notify_user", title: "Backup done", at: ago(30 * MIN), ack: { state: "unhandled" } },
      { id: "ntf_c", kind: "notify_user", title: "Flight soon", at: ago(DAY + HOUR), ack: { state: "unhandled" } },
    ];
    apiMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/assistant/notifications")) return { notifications };
      if (path.startsWith("/interactions/history")) return { interactions: [] };
      throw new Error(`unexpected api call: ${path}`);
    });
    await act(async () => {
      root.render(<InboxHistory />);
    });
    await flush();

    const rowButton = (id: string) => host.querySelector<HTMLButtonElement>(`[data-notification-row="ntf:${id}"] [data-history-row-button]`)!;
    const press = async (key: string, on: HTMLElement) => {
      await act(async () => {
        on.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
      });
    };

    // ↓ and ↑ move one row at a time, and across the day headings
    rowButton("ntf_a").focus();
    await press("ArrowDown", rowButton("ntf_a"));
    expect(document.activeElement).toBe(rowButton("ntf_b"));
    await press("ArrowDown", rowButton("ntf_b"));
    expect(document.activeElement).toBe(rowButton("ntf_c"));
    await press("ArrowUp", rowButton("ntf_c"));
    expect(document.activeElement).toBe(rowButton("ntf_b"));
    // neither end wraps
    await press("ArrowUp", rowButton("ntf_b"));
    await press("ArrowUp", rowButton("ntf_a"));
    expect(document.activeElement).toBe(rowButton("ntf_a"));

    // Enter opens the record: the row is a button, so the browser activates it; what this pins is that it stays one
    expect(rowButton("ntf_b").tagName).toBe("BUTTON");
    expect(rowButton("ntf_b").type).toBe("button");

    await act(async () => {
      rowButton("ntf_b").click();
    });
    expect(host.querySelector("[data-history-details]")?.getAttribute("data-history-details")).toBe("ntf:ntf_b");

    // Esc closes the details and gives the row its focus back, so the arrows carry on from there
    await press("Escape", document.body);
    expect(host.querySelector("[data-history-details]")).toBeNull();
    expect(document.activeElement).toBe(rowButton("ntf_b"));
    await press("ArrowDown", rowButton("ntf_b"));
    expect(document.activeElement).toBe(rowButton("ntf_c"));
  });

  it("filters by kind through one menu whose trigger says the kind on show, with no counts", async () => {
    const notifications: AssistantNotification[] = [
      { id: "ntf_alert", kind: "notify_user", title: "Canary finished", at: ago(10 * MIN), ack: { state: "unhandled" } },
      { id: "run_ok", kind: "routine_push", title: "Daily summary", at: ago(2 * HOUR), task_title: "Daily summary", run_status: "ok", ack: { state: "handled", at: ago(2 * HOUR) } },
    ];
    apiMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/assistant/notifications")) return { notifications };
      if (path.startsWith("/interactions/history")) return { interactions: [] };
      throw new Error(`unexpected api call: ${path}`);
    });
    await act(async () => {
      root.render(<InboxHistory />);
    });
    await flush();

    const rows = () => [...host.querySelectorAll<HTMLElement>("[data-notification-row]")].map((el) => el.dataset.notificationRow);
    const trigger = () => host.querySelector<HTMLButtonElement>("[data-history-filter]")!;
    expect(trigger().dataset.historyFilter).toBe("all");
    expect(trigger().textContent).toBe(t("notifications.type_all"));
    expect(rows()).toEqual(["ntf:ntf_alert", "ntf:run_ok"]);
    // the chips are gone: one menu now
    expect(host.querySelectorAll("[data-filter-type]")).toHaveLength(0);

    await act(async () => {
      trigger().click();
    });
    const choices = [...document.querySelectorAll('[role="menu"] [role="menuitemradio"]')];
    expect(choices.map((el) => el.textContent)).toEqual([
      t("notifications.type_all"),
      t("notifications.type_notify_user"),
      t("notifications.type_needs_user"),
      t("notifications.type_interaction"),
      t("notifications.type_routine_push"),
    ]);
    // no counts on the choices (#22964)
    for (const el of choices) expect(el.textContent).not.toMatch(/\d/);
    expect(choices.map((el) => el.getAttribute("aria-checked"))).toEqual(["true", "false", "false", "false", "false"]);

    await act(async () => {
      (choices[4] as HTMLElement).click();
    });
    await flush();
    expect(rows()).toEqual(["ntf:run_ok"]);
    expect(trigger().dataset.historyFilter).toBe("routine_push");
    expect(trigger().textContent).toBe(t("notifications.type_routine_push"));
  });

  it("shows a filter-specific empty state and clears just the kind filter", async () => {
    apiMock.mockImplementation(async (path: string) => path.startsWith("/assistant/notifications") ? {
      notifications: [{ id: "ntf_alert", kind: "notify_user", title: "Backup done", at: ago(MIN) }],
    } : { interactions: [] });
    await act(async () => root.render(<InboxHistory />));
    const filter = host.querySelector<HTMLButtonElement>("[data-history-filter]")!;
    await act(async () => filter.click());
    const routineChoice = [...document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')]
      .find((el) => el.textContent === t("notifications.type_routine_push"))!;
    await act(async () => routineChoice.click());

    const empty = host.querySelector("[data-notifications-empty]")!;
    expect(empty.textContent).toContain(t("notifications.empty_filtered"));
    expect(empty.textContent).not.toContain(t("notifications.empty_all_title"));
    const clear = empty.querySelector<HTMLButtonElement>("button")!;
    expect(clear.textContent).toBe(t("inbox-inboxlist.clear_filters"));
    await act(async () => clear.click());
    expect(filter.dataset.historyFilter).toBe("all");
    expect(document.activeElement).toBe(filter);
    expect(host.querySelector('[data-notification-row="ntf:ntf_alert"]')).not.toBeNull();
  });

  it("shows only the failure and Retry with no cached records, then shows the true empty state after success", async () => {
    apiMock.mockRejectedValue(new Error("History unavailable"));
    await act(async () => root.render(<InboxHistory />));
    const alert = host.querySelector('[role="alert"]')!;
    expect(alert.textContent).toContain("History unavailable");
    expect(host.querySelector("[data-notifications-empty]")).toBeNull();

    apiMock.mockResolvedValue({ notifications: [], interactions: [] });
    const retry = alert.querySelector<HTMLButtonElement>("button")!;
    expect(retry.textContent).toBe(t("inbox-inboxlist.retry"));
    await act(async () => retry.click());
    expect(host.querySelector('[role="alert"]')).toBeNull();
    expect(host.querySelector("[data-notifications-empty]")?.textContent).toContain(t("notifications.empty_all_title"));
  });

  it("keeps cached records visible when a refresh fails", async () => {
    apiMock.mockResolvedValue({ notifications: [{ id: "ntf_alert", kind: "notify_user", title: "Backup done", at: ago(MIN) }] });
    await act(async () => root.render(<InboxHistory />));
    apiMock.mockRejectedValue(new Error("History unavailable"));
    await act(async () => root.render(<InboxHistory reload={1} />));
    expect(host.querySelector('[role="alert"]')?.textContent).toContain("History unavailable");
    expect(host.querySelector('[data-notification-row="ntf:ntf_alert"]')).not.toBeNull();
    expect(host.querySelector("[data-notifications-empty]")).toBeNull();
  });

  it("names resolved plans and forms for what they were, even without a title", async () => {
    const interactions: InteractionHistoryRecord[] = (["plan", "elicitation"] as const).map((kind) => ({
      interaction: { id: kind, kind, machine_id: "mac-1", session_id: "agent-1" },
      status: "resolved", resolved_at: ago(MIN),
    }));
    apiMock.mockResolvedValue({ interactions });
    await act(async () => root.render(<InboxHistory />));
    expect(host.querySelector('[data-notification-row="ix:plan"]')?.textContent).toContain(t("notifications.plan_title"));
    expect(host.querySelector('[data-notification-row="ix:elicitation"]')?.textContent).toContain(t("notifications.form_title"));
  });

  it("shows a permission card's request as it came, with a way to copy it", async () => {
    const history: InteractionHistoryRecord[] = [
      {
        interaction: {
          id: "ix_perm",
          kind: "permission",
          machine_id: "mac-1",
          session_id: "chat-main",
          tool_name: "todo_complete",
          tool_input: { id: "td_42" },
          created_at: ago(40 * MIN),
        },
        status: "resolved",
        resolved_at: ago(39 * MIN),
        resolution: { allow: true },
      },
      {
        interaction: {
          id: "ix_cmd",
          kind: "permission",
          machine_id: "mac-1",
          session_id: "chat-main",
          tool_name: "Bash",
          tool_input: { command: "npm test" },
          created_at: ago(55 * MIN),
        },
        status: "resolved",
        resolved_at: ago(54 * MIN),
        resolution: { allow: false },
      },
      {
        interaction: {
          id: "ix_own",
          kind: "permission",
          machine_id: "mac-1",
          session_id: "chat-main",
          tool_name: "todo_complete",
          questions: [{ header: "Close the storage rollout to-do?", question: "Mark the storage rollout to-do done?" }],
          tool_input: { id: "td_43" },
          created_at: ago(50 * MIN),
        },
        status: "resolved",
        resolved_at: ago(49 * MIN),
        resolution: { allow: true },
      },
    ];
    apiMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/assistant/notifications")) return { notifications: [] };
      if (path.startsWith("/interactions/history")) return { interactions: history };
      throw new Error(`unexpected api call: ${path}`);
    });
    await act(async () => {
      root.render(<InboxHistory />);
    });
    await flush();

    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-notification-row="ix:ix_perm"] [data-notification-open]')!.click();
    });
    // the row says what the card is about in the owner's words, not "todo_complete" (#23839)
    expect(host.querySelector('[data-notification-row="ix:ix_perm"]')!.textContent).toContain(t("notifications.permission_todo_complete"));
    expect(host.querySelector('[data-notification-row="ix:ix_perm"]')!.textContent).not.toContain("todo_complete");

    // words written about this card win over the table, as on iPhone (#23884): the hub's own sentence will come the
    // same way (#20160). Only a bare tool name is stood in for.
    const own = host.querySelector('[data-notification-row="ix:ix_own"]')!;
    expect(own.textContent).toContain("Close the storage rollout to-do?");
    expect(own.textContent).not.toContain(t("notifications.permission_todo_complete"));

    // the row whose details are on show stays marked while the panel is open
    expect(host.querySelector<HTMLElement>('[data-notification-row="ix:ix_perm"]')!.dataset.notificationSelected).toBe("true");
    expect(host.querySelector<HTMLElement>('[data-notification-row="ix:ix_own"]')!.dataset.notificationSelected).toBeUndefined();

    const panel = host.querySelector<HTMLElement>("[data-history-details]")!;
    expect(panel.querySelector("[data-history-raw]")?.textContent).toBe('todo_complete\n{\n  "id": "td_42"\n}');

    expect(panel.querySelector(`button[aria-label="${t("notifications.details_copy")}"]`)).not.toBeNull();
    // a permission card answers no question, so where it stands is a fact of its own
    expect(panel.querySelector("[data-history-facts]")?.textContent).toContain(t("notifications.outcome_allowed"));
    expect(panel.querySelector("[data-history-answers]")).toBeNull();
    // the command is in the card as it came: the panel does not also say it as the record's summary
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-notification-row="ix:ix_cmd"] [data-notification-open]')!.click();
    });
    const shown = host.querySelector<HTMLElement>("[data-history-details]")!;
    expect(shown.querySelector("[data-history-raw]")?.textContent).toContain("npm test");
    expect(shown.querySelector("[data-history-said]")).toBeNull();
  });

  it("opens the merged row that holds the record a link names", async () => {
    const notifications: AssistantNotification[] = [
      { id: "run_a", kind: "routine_push", title: "Evening review", at: ago(2 * DAY + HOUR), task_title: "Evening review", run_status: "ok", ack: { state: "handled", at: ago(2 * DAY) } },
      { id: "run_b", kind: "routine_push", title: "Evening review", at: ago(2 * DAY + 2 * HOUR), task_title: "Evening review", run_status: "ok", ack: { state: "handled", at: ago(2 * DAY) } },
    ];
    apiMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/assistant/notifications")) return { notifications };
      if (path.startsWith("/interactions/history")) return { interactions: [] };
      throw new Error(`unexpected api call: ${path}`);
    });
    await act(async () => {
      root.render(<InboxHistory focus="run_b" />);
    });
    await flush();
    expect(host.querySelector("[data-notification-run]")?.querySelector("button")?.getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector<HTMLElement>('[data-notification-row="ntf:run_b"]')?.dataset.notificationFocused).toBe("true");
  });

  it("lands on the record a link names: filters opened up, scrolled to and outlined", async () => {
    const notifications: AssistantNotification[] = [
      { id: "ntf_new", kind: "notify_user", title: "Newer", at: "2026-12-01T12:00:00Z", ack: { state: "unhandled" } },
      { id: "ntf_old", kind: "notify_user", title: "Older", at: "2026-12-01T08:00:00Z", ack: { state: "handled", at: "2026-12-01T08:05:00Z" } },
    ];
    apiMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/assistant/notifications")) return { notifications };
      if (path.startsWith("/interactions/history")) return { interactions: [] };
      throw new Error(`unexpected api call: ${path}`);
    });
    const scrolled: string[] = [];
    // jsdom has no scrollIntoView
    const had = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "scrollIntoView");
    HTMLElement.prototype.scrollIntoView = function (this: HTMLElement) {
      scrolled.push(this.dataset.notificationRow ?? "");
    };
    try {
      // a hub link names the record by its own id (`/notifications/<id>`)
      await act(async () => {
        root.render(<InboxHistory focus="ntf_old" />);
      });
      await flush();
      const row = host.querySelector<HTMLElement>('[data-notification-row="ntf:ntf_old"]')!;
      expect(row.dataset.notificationFocused).toBe("true");
      expect(document.activeElement).toBe(row);
      expect(scrolled).toEqual(["ntf:ntf_old"]);
      expect(host.querySelector('[data-notification-row="ntf:ntf_new"]')?.hasAttribute("data-notification-focused")).toBe(false);
    } finally {
      if (had) Object.defineProperty(HTMLElement.prototype, "scrollIntoView", had);
      else delete (HTMLElement.prototype as Partial<HTMLElement>).scrollIntoView;
    }
  });

  it("falls back to /assistant/runs when connected to an older hub returning 404", async () => {
    apiMock.mockImplementation(async (path: string) => {
      if (path.startsWith("/assistant/notifications")) {
        throw new ApiError(404, "not found", {});
      }
      if (path === "/assistant/runs") {
        return {
          runs: [
            {
              id: "r_legacy",
              kind: "routine",
              ref_id: "job-legacy",
              title: "Legacy digest",
              due: "2026-12-01T08:00:00Z",
              at: "2026-12-01T08:00:02Z",
              status: "ok",
              machine_id: "mac-1",
              session_id: "sched-legacy",
            },
          ],
        };
      }
      if (path.startsWith("/interactions/history")) {
        return { interactions: [] };
      }
      throw new Error(`unexpected api call: ${path}`);
    });

    await act(async () => {
      root.render(<InboxHistory />);
    });
    await flush();

    const rows = [...host.querySelectorAll<HTMLElement>("[data-notification-row]")];
    expect(rows.map((el) => el.dataset.notificationRow)).toEqual(["ntf:run:r_legacy"]);
    await act(async () => {
      rows[0].querySelector<HTMLButtonElement>("[data-notification-open]")!.click();
    });
    window.history.replaceState(null, "", "/inbox?view=history");
    await act(async () => {
      [...host.querySelectorAll<HTMLButtonElement>("[data-history-details] button")].find((b) => b.textContent === t("notifications.open_conversation"))!.click();
    });
    expect(location.pathname + location.search).toBe("/persona/sched-legacy?machine=mac-1");
  });

  it("shows localized plain-language held reasons in en, zh-Hans, and ja, falls back on unknown reasons, and hides them when not held", async () => {
    const cases: { id: string; held: boolean; held_reason?: string; key?: string }[] = [
      { id: "ntf_not_owner", held: true, held_reason: "decision_gate_not_owner_action", key: "notifications.held_reason_not_owner_action" },
      { id: "ntf_quote_unverified", held: true, held_reason: "decision_gate_quote_unverified", key: "notifications.held_reason_quote_unverified" },
      { id: "ntf_quote_used", held: true, held_reason: "decision_gate_quote_used", key: "notifications.held_reason_quote_used" },
      { id: "ntf_ln_p1", held: true, held_reason: "ln_p1_held", key: "notifications.held_reason_briefing" },
      { id: "ntf_ln_p2", held: true, held_reason: "ln_p2_silent", key: "notifications.held_reason_silent" },
      { id: "ntf_ln_dedup", held: true, held_reason: "ln_dedup_12h", key: "notifications.held_reason_dedup_12h" },
      { id: "ntf_attn_fragment", held: true, held_reason: "attn_fragment_batch", key: "notifications.held_reason_fragment_batch" },
      { id: "ntf_attn_immersive", held: true, held_reason: "attn_immersive_held", key: "notifications.held_reason_immersive" },
      { id: "ntf_attn_quiet", held: true, held_reason: "attn_quiet_held", key: "notifications.held_reason_quiet" },
      { id: "ntf_attn_deep", held: true, held_reason: "attn_deep_deferred", key: "notifications.held_reason_deep_deferred" },
      { id: "ntf_unknown", held: true, held_reason: "future_unknown_gate", key: "notifications.held_reason_generic" },
      { id: "ntf_empty_reason", held: true, held_reason: "", key: "notifications.held_reason_generic" },
      { id: "ntf_not_held", held: false, held_reason: "decision_gate_not_owner_action" },
    ];
    const notifications: AssistantNotification[] = cases.map((c, index) => ({
      id: c.id,
      kind: "notify_user",
      title: `Notice ${index}`,
      at: `2026-12-01T12:${String(index).padStart(2, "0")}:00Z`,
      held: c.held,
      held_reason: c.held_reason,
      ack: { state: "unhandled" },
    }));

    const forbidden = /\b(decision[_ ]?gate|held_reason|owner_quote|ln_p[0-9]|attn_|P[012])\b/i;

    try {
      for (const lang of ["en", "zh-Hans", "ja"] as Lang[]) {
        await initI18n(lang);
        apiMock.mockImplementation(async (path: string) => {
          if (path.startsWith("/assistant/notifications")) return { notifications };
          if (path.startsWith("/interactions/history")) return { interactions: [] };
          throw new Error(`unexpected api call: ${path}`);
        });

        await act(async () => {
          root.render(<InboxHistory />);
        });
        await flush();

        for (const c of cases) {
          const row = host.querySelector<HTMLElement>(`[data-notification-row="ntf:${c.id}"]`)!;
          expect(row).not.toBeNull();
          const reasonEl = row.querySelector<HTMLElement>("[data-notification-held-reason]");
          if (!c.held) {
            expect(reasonEl).toBeNull();
          } else {
            expect(reasonEl).not.toBeNull();
            const expectedText = t(c.key!);
            expect(expectedText).not.toBe(c.key);
            expect(reasonEl!.textContent).toBe(expectedText);
            expect(reasonEl!.textContent).not.toMatch(forbidden);
          }
        }

        await act(async () => {
          root.unmount();
        });
        root = createRoot(host);
      }
    } finally {
      await initI18n("zh-Hans");
    }
  });
});
