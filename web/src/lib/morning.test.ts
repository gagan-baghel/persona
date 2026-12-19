import { describe, expect, it } from "vitest";
import type { BriefBody, FeedItem, TodayBody } from "./feed";
import { agendaRows, briefConversations, dueOf, followRows, latestBrief, recapRows } from "./morning";
import type { Task } from "./routines";
import type { Todo, TodoStatus } from "./todos";

const now = new Date(2026, 11, 1, 8, 42); // Monday 1 December 2026, 08:42 local
// days 1–9 are December, 20–30 the end of November (the day before "now" is 30 November)
const iso = (d: number, h: number, m = 0) => new Date(2026, d >= 20 ? 10 : 11, d, h, m).toISOString();
const task = (over: Partial<Task>): Task => ({ id: "t", title: "Routine", prompt: "", repeat: "daily", enabled: true, ...over });
const todo = (over: Partial<Todo>): Todo => ({ id: "td", title: "To-do", created_at: iso(1, 0), updated_at: iso(1, 0), ...over }) as Todo;
const brief = (over: Partial<BriefBody>): BriefBody => ({
  title: "Morning", at: iso(1, 9), hours: 12, waiting: [], failed: [], failed_total: 0, done: [], done_total: 0, accept: [], later: [], later_total: 0,
  progress: [], progress_total: 0, setup: [], contributions: [], deferred_supervision: [], ...over,
});

describe("briefConversations", () => {
  it("lists the briefing routines' chats, the one that ran last first, skipping others and repeats", () => {
    const tasks = [
      task({ id: "a", facts: true, run_session_id: "evening", last_run: iso(30, 21) }),
      task({ id: "b", facts: true, run_session_id: "morning", last_run: iso(1, 9) }),
      task({ id: "c", run_session_id: "other", last_run: iso(1, 10) }),
      task({ id: "d", facts: true, session_id: "morning", last_run: iso(1, 8) }),
    ];
    expect(briefConversations(tasks)).toEqual(["morning", "evening"]);
  });
});

describe("latestBrief", () => {
  const item = (at: string, kind: FeedItem["kind"] = "brief"): FeedItem => ({ id: at, conversation: "c", at, kind, body: { ...brief({ title: at }) } });
  it("takes the newest brief of the last day across the feeds", () => {
    const got = latestBrief([[item(iso(30, 9)), item(iso(30, 21))], [item(iso(1, 9)), item(iso(1, 9, 5), "message")]], now.getTime());
    expect(got?.title).toBe(iso(1, 9));
  });
  it("has none when the last one is older than a day", () => {
    expect(latestBrief([[item(iso(29, 9))]], now.getTime())).toBeUndefined();
  });
});

describe("recapRows", () => {
  it("lists the brief's done and failed, newest first", () => {
    const rows = recapRows(brief({
      done: [{ id: "1", title: "Blog moved", at: iso(30, 22, 40) }, { id: "2", title: "Orders fixed", at: iso(30, 18, 5) }],
      failed: [{ kind: "routine", id: "r", title: "Nightly backup", at: iso(1, 3), why: " NAS offline " }],
    }), undefined);
    expect(rows.map((r) => [r.title, r.ok, r.why])).toEqual([["Nightly backup", false, "NAS offline"], ["Blog moved", true, undefined], ["Orders fixed", true, undefined]]);
  });
  it("falls back to the Today card without a brief", () => {
    const today: TodayBody = { date: "2026-12-01", done: [{ id: "1", title: "Notes sorted" }], failed: [{ kind: "task", id: "x", title: "Deploy", at: iso(30, 19) }] };
    expect(recapRows(undefined, today).map((r) => r.title)).toEqual(["Deploy", "Notes sorted"]);
  });
});

describe("dueOf", () => {
  it("reads a day and a moment against today", () => {
    expect(dueOf({ due_date: "2026-12-01" }, now)?.due).toBe("today");
    expect(dueOf({ due_date: "2026-11-30" }, now)?.due).toBe("overdue");
    expect(dueOf({ due_at: iso(3, 15) }, now)?.due).toBe("soon");
    expect(dueOf({ due_date: "2026-12-09" }, now)?.due).toBe("later");
    expect(dueOf({}, now)).toBeUndefined();
  });
});

describe("followRows (2026-12-01 feedback: what to follow up this morning, not a backlog)", () => {
  const row = (id: string, status: TodoStatus, over: Partial<Todo> = {}) => ({ todo: todo({ id, title: id, ...over }), status });
  const ids = (r: { rows: { todo: Todo }[] }) => r.rows.map((x) => x.todo.id);

  it("keeps what the owner follows up and what is due soon, the most pressing first", () => {
    const got = followRows([
      row("follow-no-due", "follow_up"),
      row("working-due-today", "working", { due_date: "2026-12-01" }),
      row("waiting-overdue", "waiting", { due_date: "2026-11-28" }),
      row("working-no-due", "working"),
      row("not-started-later", "not_started", { due_date: "2026-12-20" }),
      row("done", "follow_up", { done_at: iso(30, 10), due_date: "2026-12-01" }),
    ], now);
    expect(ids(got)).toEqual(["waiting-overdue", "working-due-today", "follow-no-due"]);
  });

  it("counts a to-do overdue for more than a week apart, taking no place, and puts the latest overdue first", () => {
    const got = followRows([
      row("nov-15", "not_started", { due_date: "2026-11-15" }), // 16 days late
      row("nov-17", "not_started", { due_at: new Date(2026, 10, 17, 12).toISOString() }), // 14 days late
      row("nov-24", "not_started", { due_date: "2026-11-24" }), // 7 days late: still this week's
      row("nov-29", "not_started", { due_date: "2026-11-29" }),
      row("nov-30", "not_started", { due_at: iso(30, 18) }),
    ], now);
    expect(ids(got)).toEqual(["nov-30", "nov-29", "nov-24"]);
    expect(got.moreOverdue.map((x) => x.id)).toEqual(["nov-15", "nov-17"]);
  });

  it("gives overdue to-dos at most three of the six places, the rest to today, the next days and what waits", () => {
    const got = followRows([
      ...["11-26", "11-27", "11-28", "11-29", "11-30"].map((d) => row(`late-${d}`, "not_started", { due_date: `2026-${d}` })),
      row("today", "not_started", { due_date: "2026-12-01" }),
      row("in-two-days", "working", { due_date: "2026-12-03" }),
      row("waiting", "waiting"),
      row("handed-back", "follow_up"),
    ], now);
    expect(ids(got)).toEqual(["late-11-30", "late-11-29", "late-11-28", "today", "in-two-days", "waiting"]);
    expect(got.rows.filter((r) => r.due === "overdue")).toHaveLength(3);
    // the two overdue ones without a place go out of sight only into the line that counts and opens them
    expect(got.moreOverdue.map((x) => x.id)).toEqual(["late-11-27", "late-11-26"]);
  });

  it("leaves out a to-do not started without a due day: only one handed back or waiting is followed up without one", () => {
    const got = followRows([row("idea", "not_started"), row("working", "working"), row("waiting", "waiting"), row("handed-back", "follow_up")], now);
    expect(ids(got)).toEqual(["waiting", "handed-back"]);
  });

  it("shows two to-dos of one title both, told apart by their direction or project, else the day they were made", () => {
    const got = followRows([
      row("mail-a", "not_started", { title: "Outlook mail", due_date: "2026-11-30", created_at: iso(28, 9) }),
      row("mail-b", "not_started", { title: "Outlook mail", due_date: "2026-11-29", created_at: iso(27, 9) }),
      row("report-a", "waiting", { title: "Report", effective_direction_name: "Thesis" }),
      row("report-b", "waiting", { title: "Report", project: "lab-notes" }),
      row("alone", "waiting", { title: "Alone", project: "lab-notes" }),
    ], now);
    const by = Object.fromEntries(got.rows.map((r) => [r.todo.id, r]));
    expect(got.rows).toHaveLength(5);
    expect(by["mail-a"].madeOn?.getDate()).toBe(28);
    expect(by["mail-b"].madeOn?.getDate()).toBe(27);
    expect(by["report-a"].hint).toBe("Thesis");
    expect(by["report-b"].hint).toBe("lab-notes");
    expect(by.alone.hint).toBeUndefined();
    expect(by.alone.madeOn).toBeUndefined();
  });
});

describe("agendaRows", () => {
  it("puts today's meetings, due to-dos and routines in time order", () => {
    const today: TodayBody = { date: "2026-12-01", meetings: [{ start: iso(1, 14), end: iso(1, 14, 30), title: "1:1" }, { start: iso(1, 10, 30), end: iso(1, 11, 30), title: "Weekly" }, { start: iso(2, 9), end: iso(2, 10), title: "Tomorrow" }] };
    const todos = [todo({ id: "tls", title: "Renew TLS", due_date: "2026-12-01" }), todo({ id: "later", title: "Later", due_date: "2026-12-05" })];
    const tasks = [
      task({ id: "brief", title: "Morning brief", last_run: iso(1, 9 - 1), last_status: "ok", next_run: iso(2, 9) }),
      task({ id: "review", title: "Evening review", next_run: iso(1, 21, 30) }),
      task({ id: "inbox", title: "Inbox sweep", repeat: "interval", every_minutes: 60, last_run: iso(1, 8), next_run: iso(1, 9) }),
      task({ id: "off", title: "Off one", enabled: false, next_run: iso(1, 12) }),
    ];
    const pending = task({ id: "running", title: "In progress", last_phase_at: iso(1, 8), last_phase: "running" });
    expect(agendaRows(today, [], [pending], now).find((r) => r.kind === "routine")?.phase).toBe("running");
    expect(agendaRows(today, todos, tasks, now).map((r) => r.title)).toEqual(["Renew TLS", "Morning brief", "Weekly", "1:1", "Evening review"]);
    expect(agendaRows(today, todos, [task({ id: "b", title: "B", last_run: iso(1, 3), last_status: "failed" })], now).find((r) => r.kind === "routine")?.ran).toBe("failed");
  });
});
