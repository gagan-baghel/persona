// @vitest-environment jsdom
// The calendar as the iPhone draws it after Apple's Calendar (#18857, views/TodoCalendar.tsx): a day of the month shows
// three to-dos, or two and "N more to-dos", which lists the day (#27121); on the axis every to-do is a line of its own in
// its hour, the day's with its time, past six in an hour five and "N more to-dos"; a run of empty hours is a band that
// opens; the All day row shows six on a day and three a day on a week, else one fewer and "N more to-dos"; the year puts
// a dot under each day with an open to-do and opens a month; a to-do's tick marks it done or open again without opening
// it; the Chinese calendar's days show in Simplified Chinese only. The data is made up.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
import { initI18n, t } from "../i18n";
import type { CalendarMode } from "../lib/todo-calendar";
import type { Todo } from "../lib/todos";
import { TodoCalendar } from "./TodoCalendar";
import { clock } from "./TodoCalendarParts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const at = (day: number, hour: number, minute = 0, month = 11) => new Date(2026, month, day, hour, minute).getTime();
const iso = (ms: number) => new Date(ms).toISOString();
const todo = (id: string, extra: Partial<Todo>): Todo => ({ id, title: id, agents: [], created_at: iso(at(1, 8)), updated_at: iso(at(1, 8)), ...extra }) as Todo;

let host: HTMLDivElement;
let root: Root;
let onOpen: Mock<(id: string) => void>;
let onMode: Mock<(mode: CalendarMode, day?: number) => void>;
let onToggleDone: Mock<(todo: Todo, done: boolean) => void>;

function draw(todos: Todo[], mode: CalendarMode, anchor = at(1, 0), showDone = false) {
  act(() =>
    root.render(
      <TodoCalendar
        todos={todos}
        lookup={() => undefined}
        mode={mode}
        anchor={anchor}
        showDone={showDone}
        onMode={onMode}
        onAnchor={() => {}}
        onShowDone={() => {}}
        onOpen={onOpen}
        onAdd={() => {}}
        onShowList={() => {}}
        onMove={async () => {}}
        onToggleDone={onToggleDone}
      />,
    ),
  );
}

const all = (testId: string, scope: ParentNode = document) => [...scope.querySelectorAll<HTMLElement>(`[data-testid="${testId}"]`)];
const ids = (els: HTMLElement[]) => els.map((el) => el.dataset.todoId);
const monthDay = (day: number) => all("todo-calendar-month-day").find((c) => Number(c.dataset.day) === at(day, 0))!;
const click = (el: Element) => act(() => void (el as HTMLElement).click());

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(at(1, 9)); // Tuesday 2026-12-01, 09:00
  window.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  onOpen = vi.fn<(id: string) => void>();
  onMode = vi.fn<(mode: CalendarMode, day?: number) => void>();
  onToggleDone = vi.fn<(todo: Todo, done: boolean) => void>();
});
afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  document.body.innerHTML = "";
  vi.useRealTimers();
  await initI18n("zh-Hans");
});

describe("the month (#18857)", () => {
  it("shows a day's three to-dos, or two and how many more, which lists the day; Open this day opens it", () => {
    draw(
      [
        todo("a", { due_at: iso(at(3, 9)) }),
        todo("b", { due_at: iso(at(3, 10)) }),
        todo("c", { due_date: "2026-12-03" }),
        ...["p", "q", "r", "s"].map((id, i) => todo(id, { due_at: iso(at(4, 9 + i)) })),
      ],
      "month",
    );
    // all day first, then by time
    expect(ids(all("todo-calendar-entry", monthDay(3)))).toEqual(["c", "a", "b"]);
    expect(all("todo-calendar-more", monthDay(3))).toEqual([]);
    expect(ids(all("todo-calendar-entry", monthDay(4)))).toEqual(["p", "q"]);
    const more = all("todo-calendar-more", monthDay(4));
    expect(more.map((m) => m.textContent)).toEqual([t("todos.calendar_more", { count: 2 })]);
    click(more[0]);
    expect(onMode).not.toHaveBeenCalled();
    const list = document.querySelector<HTMLElement>('[data-testid="todo-calendar-fold-list"]')!;
    expect(ids(all("todo-calendar-entry", list))).toEqual(["p", "q", "r", "s"]);
    click(document.querySelector('[data-testid="todo-calendar-open-day"]')!);
    expect(onMode).toHaveBeenCalledWith("day", at(4, 0));
    expect(document.querySelector('[data-testid="todo-calendar-fold-list"]')).toBeNull();
  });

  it("Escape puts a day's list away", () => {
    draw(["p", "q", "r", "s"].map((id, i) => todo(id, { due_at: iso(at(4, 9 + i)) })), "month");
    click(all("todo-calendar-more", monthDay(4))[0]);
    expect(document.querySelector('[data-testid="todo-calendar-fold-list"]')).not.toBeNull();
    act(() => void window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })));
    expect(document.querySelector('[data-testid="todo-calendar-fold-list"]')).toBeNull();
  });

  it("N more to-dos turns red while an overdue one is among those it hides", () => {
    draw([...["p", "q", "r", "s"].map((id, i) => todo(id, { due_at: iso(at(4, 9 + i)) })), todo("late", { due_at: iso(at(1, 8)) }), ...["a", "b", "c"].map((id) => todo(id, { due_date: "2026-12-01" }))], "month");
    expect(all("todo-calendar-more", monthDay(4))[0].dataset.late).toBeUndefined();
    // all day first: a and b shown, c and the overdue 8:00 one hidden
    expect(all("todo-calendar-more", monthDay(1))[0].dataset.late).toBe("true");
  });

  it("an overdue one's title is red; a done one is struck through and faded", () => {
    draw([todo("late", { due_at: iso(at(1, 8)) }), todo("finished", { due_at: iso(at(1, 7)), done_at: iso(at(1, 7)) })], "month", at(1, 0), true);
    const [finished, late] = all("todo-calendar-entry", monthDay(1));
    expect(late.dataset.todoId).toBe("late");
    expect(late.querySelector(".text-red")?.textContent).toBe("late");
    expect(finished.querySelector(".line-through")?.textContent).toBe("finished");
    expect(finished.closest(".opacity-50")).not.toBeNull();
  });

  it("Compact draws dots, kept per device", () => {
    localStorage.setItem("persona.todos.calendar.monthStyle", "compact");
    try {
      draw([todo("a", { due_at: iso(at(3, 9)) }), todo("b", { due_at: iso(at(3, 10)) })], "month");
      expect(host.querySelector('[data-testid="todo-calendar-month"]')!.getAttribute("data-style")).toBe("compact");
      expect(all("todo-calendar-entry", monthDay(3))).toEqual([]);
      expect(monthDay(3).querySelectorAll(".size-1\\.5.rounded-full")).toHaveLength(2);
    } finally {
      localStorage.removeItem("persona.todos.calendar.monthStyle");
    }
  });

  it("the Chinese calendar's day beside the figure in Simplified Chinese only", async () => {
    draw([], "month");
    // 2026-12-09 is the first of the eleventh lunar month: its name instead of a day
    const lunar = (day: number) => monthDay(day).textContent?.replace(String(day), "");
    if (new Intl.DateTimeFormat("zh-CN-u-ca-chinese").resolvedOptions().calendar === "chinese") {
      expect(lunar(1)).toBe("廿三"); // i18n-ignore: the Chinese calendar's day
      expect(lunar(9)).toBe("十一月"); // i18n-ignore: the Chinese calendar's month
    }
    await act(async () => void (await initI18n("en")));
    draw([], "month", at(1, 0) + 1);
    expect(lunar(1)).toBe("");
  });
});

describe("the day and the week (#18857)", () => {
  const crowded = [
    todo("a", { due_at: iso(at(1, 18)) }),
    todo("b", { due_at: iso(at(1, 18, 20)) }),
    todo("c", { due_at: iso(at(1, 18, 30)) }),
    todo("late", { due_at: iso(at(1, 8)) }),
  ];

  it("every to-do is a line of its own, the day's ending with its time, an overdue one's in red", () => {
    draw(crowded, "day");
    const column = all("todo-calendar-column")[0];
    expect(ids(all("todo-calendar-entry", column))).toEqual(["late", "a", "b", "c"]);
    expect(all("todo-calendar-more", column)).toEqual([]);
    expect(all("todo-calendar-entry-time", column).map((el) => el.textContent)).toEqual([
      t("todos.calendar_overdue_at", { time: clock(at(1, 8)) }),
      clock(at(1, 18)),
      clock(at(1, 18, 20)),
      clock(at(1, 18, 30)),
    ]);
    expect(all("todo-calendar-entry-time", column)[0].className).toContain("text-red");
    // the 18:00 hour is as tall as its three lines, one under another
    const tops = ["a", "b", "c"].map((id) => parseFloat((column.querySelector(`[data-todo-id="${id}"]`)!.parentElement as HTMLElement).style.top));
    expect(tops[1] - tops[0]).toBe(26);
    expect(tops[2] - tops[1]).toBe(26);
    // the week's columns are too narrow for the time
    draw(crowded, "week");
    expect(all("todo-calendar-entry-time")).toEqual([]);
    expect(all("todo-calendar-entry")).toHaveLength(4);
  });

  it("past six in an hour: five and N more to-dos, which opens the hour", () => {
    const many = Array.from({ length: 8 }, (_, i) => todo(`t${i}`, { due_at: iso(at(1, 14, i)) }));
    draw(many, "day");
    expect(ids(all("todo-calendar-entry"))).toEqual(["t0", "t1", "t2", "t3", "t4"]);
    const more = all("todo-calendar-more");
    expect(more.map((m) => m.textContent)).toEqual([t("todos.calendar_more", { count: 3 })]);
    click(more[0]);
    expect(ids(all("todo-calendar-entry"))).toEqual(many.map((td) => td.id));
    expect(all("todo-calendar-more")).toEqual([]);
    expect(onOpen).not.toHaveBeenCalled();
  });

  it("a run of empty hours is one band; a click opens its hours", () => {
    draw([todo("a", { due_at: iso(at(1, 14)) })], "day");
    const bands = () => all("todo-calendar-band").map((b) => [Number(b.dataset.from), Number(b.dataset.to)]);
    // 9:00 is the moment's hour, never a band
    expect(bands()).toEqual([[0, 9], [10, 14], [15, 24]]);
    expect(all("todo-calendar-band")[1].getAttribute("aria-label")).toBe(t("todos.calendar_show_hours", { from: clock(at(1, 10)), to: clock(at(1, 14)) }));
    click(all("todo-calendar-band")[1]);
    expect(bands()).toEqual([[0, 9], [15, 24]]);
  });

  it("the All day row: six on a day, three a day on a week, else one fewer and N more to-dos, which shows them all", () => {
    const allDay = (day: number, n: number) => Array.from({ length: n }, (_, i) => todo(`d${day}-${i}`, { due_date: `2026-12-0${day}` }));
    draw([...allDay(1, 3), ...allDay(2, 4)], "week");
    const row = (day: number) => all("todo-calendar-all-day").find((c) => Number(c.dataset.day) === at(day, 0))!;
    expect(ids(all("todo-calendar-entry", row(1)))).toEqual(["d1-0", "d1-1", "d1-2"]);
    expect(ids(all("todo-calendar-entry", row(2)))).toEqual(["d2-0", "d2-1"]);
    const more = all("todo-calendar-more", row(2));
    expect(more.map((m) => m.textContent)).toEqual([t("todos.calendar_more", { count: 2 })]);
    click(more[0]);
    expect(ids(all("todo-calendar-entry", row(2)))).toEqual(["d2-0", "d2-1", "d2-2", "d2-3"]);
    expect(document.querySelector('[data-testid="todo-calendar-fold-list"]')).toBeNull();
    draw(allDay(2, 6), "day", at(2, 0));
    expect(all("todo-calendar-entry")).toHaveLength(6);
    expect(all("todo-calendar-more")).toEqual([]);
  });

  it("the moment: a red line on today with its time in a capsule, faint across the week's other days", () => {
    draw([], "week");
    expect(all("todo-calendar-now")).toHaveLength(1);
    expect(all("todo-calendar-now")[0].closest('[data-testid="todo-calendar-column"]')!.getAttribute("data-day")).toBe(String(at(1, 0)));
    expect(all("todo-calendar-now-time")).toHaveLength(1);
    expect(host.querySelectorAll('[data-testid="todo-calendar-column"] .bg-danger-fill.opacity-50')).toHaveLength(6);
  });
});

describe("the year (#18857)", () => {
  it("a dot under each day with an open to-do; a month opens it", () => {
    draw(
      [
        todo("open", { due_at: iso(at(3, 9)) }),
        todo("done", { due_at: iso(at(5, 9)), done_at: iso(at(5, 9)) }),
        todo("spring", { due_date: "2026-03-14" }),
        todo("next year", { due_date: "2027-01-02" }),
      ],
      "year",
      at(1, 0),
      true,
    );
    const months = all("todo-calendar-year-month");
    expect(months).toHaveLength(12);
    const dotted = [...host.querySelectorAll<HTMLElement>("[data-open]")].map((el) => el.textContent);
    expect(dotted).toEqual(["14", "3"]);
    // this month's name in red
    expect(months[11].querySelector(".text-red")).not.toBeNull();
    expect(months[2].querySelector(".text-red")).toBeNull();
    click(months[2]);
    expect(onMode).toHaveBeenLastCalledWith("month", at(1, 0, 0, 2));
    click(months[11]);
    expect(onMode).toHaveBeenLastCalledWith("month", at(1, 0));
  });
});

describe("ticking a to-do on the calendar (#18857)", () => {
  it("its tick marks it done, or open again once done, and opens nothing", () => {
    const open = todo("open", { due_at: iso(at(1, 18)) });
    const done = todo("done", { due_date: "2026-12-01", done_at: iso(at(1, 8)) });
    for (const mode of ["month", "day"] as const) {
      onToggleDone.mockClear();
      draw([open, done], mode, at(1, 0), true);
      const ticks = all("todo-calendar-tick");
      expect(ticks.map((el) => [el.dataset.todoId, el.getAttribute("aria-checked")])).toEqual([["done", "true"], ["open", "false"]]);
      click(ticks[1]);
      click(ticks[0]);
      expect(onToggleDone.mock.calls).toEqual([[open, true], [done, false]]);
      expect(onOpen).not.toHaveBeenCalled();
      expect(onMode).not.toHaveBeenCalled();
    }
  });
});
