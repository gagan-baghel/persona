import { afterAll, beforeAll, describe, expect, it } from "vitest";
import type { Todo } from "./todos";
import {
  addDays,
  calendarDays,
  calendarEntries,
  calendarRange,
  calendarHeading,
  clusters,
  dayKey,
  dropOnAxis,
  dropOnDay,
  dropPatch,
  entriesOn,
  firstHour,
  fitDay,
  planAxis,
  axisMinutes,
  axisY,
  AXIS,
  lanes,
  MORNING,
  minutesInto,
  movedTodo,
  openDays,
  parseDayKey,
  slotAt,
  startOfWeek,
  stepAnchor,
  todoEntry,
  undatedCount,
  weekdayNames,
  weekStartDay,
  weekendDays,
  regionWeekStart,
  yearMonths,
  type CalendarEntry,
} from "./todo-calendar";

// Local times: these run in whatever zone the machine has, as the page does. Monday 2026-11-09 is "today" here.
const at = (day: number, hour: number, minute = 0) => new Date(2026, 10, day, hour, minute).getTime();
const iso = (ms: number) => new Date(ms).toISOString();
const todo = (id: string, extra: Partial<Todo> = {}): Todo => ({ id, title: id, agents: [], ...extra }) as Todo;
const entry = (id: string, start: number, extra: Partial<CalendarEntry> = {}): CalendarEntry => ({
  id: `todo:${id}`, todoId: id, title: id, createdAt: iso(start), updatedAt: iso(start), start, allDay: false, status: "not_started", statusLabel: "",
  done: false, overdue: false, high: false, reminding: false, ...extra,
});
const MON = 1, SUN = 0;

describe("to-dos on the calendar (#2029)", () => {
  const now = at(9, 14, 20);

  it("a to-do becomes an entry at its due moment or on its due day", () => {
    const timed = todoEntry(todo("timed", { due_at: iso(at(9, 18)), remind_at: iso(at(9, 17)), priority: "high" }), undefined, now)!;
    expect(timed).toMatchObject({ allDay: false, start: at(9, 18), high: true, reminding: true, overdue: false });
    const day = todoEntry(todo("day", { due_date: "2026-11-11" }), undefined, now)!;
    expect(day).toMatchObject({ allDay: true, start: at(11, 0) });
    expect(todoEntry(todo("late", { due_at: iso(at(9, 11, 30)) }), undefined, now)!.overdue).toBe(true);
    const done = todoEntry(todo("done", { done_at: iso(at(9, 10)), due_at: iso(at(9, 10)), priority: "high" }), undefined, now)!;
    expect(done).toMatchObject({ done: true, overdue: false, high: false, status: "done" });
    expect(todoEntry(todo("pushed", { due_at: iso(at(10, 9)), remind_at: iso(at(9, 8)), reminded_at: iso(at(9, 8)) }), undefined, now)!.reminding).toBe(false);
    expect(todoEntry(todo("none"), undefined, now)).toBeUndefined();
  });

  it("the entries of a range, done ones when shown, and those without a due date counted", () => {
    const all = [
      todo("a", { due_at: iso(at(9, 18)) }),
      todo("b", { due_date: "2026-11-11" }),
      todo("c", { due_at: iso(at(16, 9)) }),
      todo("d", { done_at: iso(at(9, 9)), due_at: iso(at(9, 9)) }),
      todo("e"),
      todo("f", { done_at: iso(at(9, 9)) }),
    ];
    const [from, to] = calendarRange("week", at(11, 12), MON);
    expect(calendarEntries(all, { showDone: true, from, to, now }).map((e) => e.todoId).sort()).toEqual(["a", "b", "d"]);
    expect(calendarEntries(all, { showDone: false, from, to, now }).map((e) => e.todoId).sort()).toEqual(["a", "b"]);
    expect(undatedCount(all, now)).toBe(1);

    // Cancelled and shelved (someday) to-dos are excluded from the unscheduled count (#18345)
    const withExcluded = [
      ...all,
      todo("g", { cancelled_at: iso(at(9, 9)) }),
      todo("h", { someday_until: iso(at(20, 9)) }),
      todo("i", { view: { phase: "waiting", section: "someday", reason: "someday", rank: 0 } as unknown as Todo["view"] }),
    ];
    expect(undatedCount(withExcluded, now)).toBe(1);
  });

  it("the days of a day, a week and a month", () => {
    expect(calendarDays("day", at(11, 15), MON)).toEqual([at(11, 0)]);
    const week = calendarDays("week", at(11, 15), MON);
    expect(week).toHaveLength(7);
    expect([week[0], week[6]]).toEqual([at(9, 0), at(15, 0)]);
    expect(startOfWeek(at(11, 15), SUN)).toBe(at(8, 0));
    // November 2026 starts on a Sunday: Monday-first, its weeks run from October 26 to December 6.
    const month = calendarDays("month", at(11, 15), MON);
    expect(month).toHaveLength(42);
    expect([month[0], month[41]]).toEqual([new Date(2026, 9, 26).getTime(), new Date(2026, 11, 6).getTime()]);
    expect(calendarDays("month", new Date(2027, 1, 10).getTime(), MON)).toHaveLength(28);
    expect(calendarRange("week", at(11, 15), MON)).toEqual([at(9, 0), at(16, 0)]);
    expect(addDays(at(9, 0), 7)).toBe(at(16, 0));
  });

  it("a page later or earlier", () => {
    expect(stepAnchor(at(11, 15), "year", -1)).toBe(new Date(2025, 10, 11, 15).getTime());
    expect(stepAnchor(new Date(2028, 1, 29).getTime(), "year", 1)).toBe(new Date(2029, 1, 28).getTime());
    expect(stepAnchor(at(11, 15), "day", 1)).toBe(at(12, 15));
    expect(stepAnchor(at(11, 15), "week", -1)).toBe(at(4, 15));
    expect(stepAnchor(at(11, 15), "month", 1)).toBe(new Date(2026, 11, 11, 15).getTime());
    expect(stepAnchor(new Date(2027, 0, 31).getTime(), "month", 1)).toBe(new Date(2027, 1, 28).getTime());
  });

  it("a day's entries in drawing order", () => {
    const list = [entry("late", at(9, 18)), entry("rent", at(9, 0), { allDay: true }), entry("done", at(9, 10), { done: true }),
      entry("open", at(9, 10)), entry("tomorrow", at(10, 9))];
    expect(entriesOn(at(9, 12), list).map((e) => e.title)).toEqual(["rent", "open", "done", "late"]);
  });

  it("overlapping blocks side by side", () => {
    const a = entry("a", at(9, 18)), b = entry("b", at(9, 18)), c = entry("c", at(9, 18, 30)), d = entry("d", at(9, 20));
    const byId = Object.fromEntries(lanes([d, c, b, a], 50).map((p) => [p.entry.title, p]));
    expect([byId.a.lane, byId.b.lane, byId.c.lane, byId.a.lanes]).toEqual([0, 1, 2, 3]);
    expect([byId.d.lane, byId.d.lanes]).toEqual([0, 1]);
    const again = Object.fromEntries(lanes([a, entry("e", at(9, 18, 50))], 50).map((p) => [p.entry.title, p]));
    expect([again.e.lane, again.e.lanes]).toEqual([0, 1]);
    expect(clusters([a, b, c, d], 50).map((g) => g.map((e) => e.title))).toEqual([["a", "b", "c"], ["d"]]);
    // an entry with an end (a calendar event, later) is as long as it lasts
    expect(clusters([entry("long", at(9, 9), { end: at(9, 12) }), entry("x", at(9, 11))], 50)).toHaveLength(1);
  });

  it("what a day of the month fits", () => {
    expect(fitDay([1, 2, 3, 4, 5], 3)).toEqual({ shown: [1, 2], more: 3 });
    expect(fitDay([1, 2, 3, 4], 3)).toEqual({ shown: [1, 2], more: 2 });
    expect(fitDay([1, 2, 3], 3)).toEqual({ shown: [1, 2, 3], more: 0 });
    // the All day row: two, else one and "N more"
    expect(fitDay([1, 2], 2)).toEqual({ shown: [1, 2], more: 0 });
    expect(fitDay([1, 2, 3], 2)).toEqual({ shown: [1], more: 2 });
  });

  it("the axis (#27121): a line for each to-do, an hour as tall as its lines, empty hours one band, the moment's hour never", () => {
    const now = at(9, 15, 9);
    const day = [
      entry("rent", at(9, 9, 30)),
      entry("parcel", at(9, 11, 30)),
      entry("insurance", at(9, 11, 40)),
      entry("leave", at(9, 15, 30)),
      entry("z", at(9, 16), { done: true }),
      entry("a", at(9, 16)),
      entry("b", at(9, 16, 10)),
      entry("late", at(9, 23, 59)),
    ];
    const plan = planAxis([at(9, 0)], day, now);
    expect(plan.segments.map((s) => [s.from, s.to, s.band, s.top, s.height])).toEqual([
      [0, 9, true, 0, 20],
      [9, 10, false, 20, 40],
      [10, 11, true, 60, 20],
      [11, 12, false, 80, 58], // two lines: 6 + 2 × 26
      [12, 15, true, 138, 20],
      [15, 16, false, 158, 50], // the moment's hour: one line, and room for the moment
      [16, 17, false, 208, 84], // three lines
      [17, 23, true, 292, 20],
      [23, 24, false, 312, 40],
    ]);
    expect(plan.height).toBe(352);
    // 15:09 is 15 % into its hour (165.5) but its line goes no higher than the lines before it allow (none: 3 + 5 px)
    expect(plan.now).toBe(166);
    expect(plan.columns[0].lines.map((l) => [l.entry.title, l.top])).toEqual([
      ["rent", 23],
      ["parcel", 83],
      ["insurance", 109],
      ["leave", 171], // under the moment
      ["a", 211], // open before done at one time
      ["z", 237],
      ["b", 263],
      ["late", 315],
    ]);
    expect(plan.columns[0].more).toEqual([]);
  });

  it("the axis: the moment's hour keeps what was due before it above its line, the rest below", () => {
    const plan = planAxis([at(9, 0)], [entry("early", at(9, 15, 5)), entry("later", at(9, 15, 50))], at(9, 15, 30));
    const seg = plan.segments.find((s) => s.from === 15)!;
    expect(seg.height).toBe(2 * AXIS.pad + 2 * AXIS.step + AXIS.nowGap);
    const [early, later] = plan.columns[0].lines;
    expect(early.top).toBe(seg.top + AXIS.pad);
    expect(plan.now!).toBeGreaterThanOrEqual(early.top + AXIS.line);
    expect(later.top).toBe(plan.now! + AXIS.nowGap / 2);
    expect(later.top + AXIS.line).toBeLessThanOrEqual(seg.top + seg.height);
    // no day of the week is today: no moment, and its hour can be a band
    const away = planAxis([at(9, 0)], [], at(20, 15));
    expect(away.now).toBeUndefined();
    expect(away.segments).toEqual([{ from: 0, to: 24, band: true, top: 0, height: AXIS.band }]);
  });

  it("the axis of a week: the days share each hour's height, the busiest day's", () => {
    const days = [at(9, 0), at(10, 0)];
    const plan = planAxis(days, [entry("x", at(9, 14)), entry("p", at(10, 14)), entry("q", at(10, 14, 15)), entry("r", at(10, 14, 20))], at(20, 9));
    const seg = plan.segments.find((s) => s.from === 14)!;
    expect(seg.height).toBe(6 + 3 * 26);
    expect(plan.columns.map((c) => c.lines.map((l) => l.top - seg.top))).toEqual([[3], [3, 29, 55]]);
  });

  it("the axis: past six lines an hour shows five and N more, until it is opened; an opened band is its hours", () => {
    const many = Array.from({ length: 8 }, (_, i) => entry(`t${i}`, at(9, 10, i)));
    const plan = planAxis([at(9, 0)], many, at(20, 9));
    const seg = plan.segments.find((s) => s.from === 10)!;
    expect(seg.height).toBe(6 + 6 * 26);
    expect(plan.columns[0].lines.map((l) => l.entry.title)).toEqual(["t0", "t1", "t2", "t3", "t4"]);
    expect(plan.columns[0].more).toEqual([{ hour: 10, top: seg.top + 3 + 5 * 26, hidden: many.slice(5) }]);
    const full = planAxis([at(9, 0)], many, at(20, 9), { full: new Set([10]) });
    expect(full.columns[0].lines).toHaveLength(8);
    expect(full.columns[0].more).toEqual([]);
    const open = planAxis([at(9, 0)], many, at(20, 9), { open: new Set([7, 8, 9]) });
    expect(open.segments.slice(0, 4).map((s) => [s.from, s.to, s.band, s.height])).toEqual([
      [0, 7, true, 20],
      [7, 8, false, 40],
      [8, 9, false, 40],
      [9, 10, false, 40],
    ]);
  });

  it("the axis: a moment's place and the moment a place stands for, in an hour and in a band", () => {
    const plan = planAxis([at(9, 0)], [entry("rent", at(9, 9, 30))], at(20, 9));
    // band 0–9 (20 px), 9:00 (40 px), band 10–24 (20 px)
    expect(axisY(plan, 9 * 60 + 30)).toBe(40);
    expect(axisMinutes(plan, 40)).toBe(9 * 60 + 30);
    expect(axisMinutes(plan, 10)).toBe(4.5 * 60);
    expect(axisY(plan, 0)).toBe(0);
    expect(axisY(plan, 24 * 60)).toBe(80);
    expect(axisMinutes(plan, 500)).toBe(24 * 60);
    for (const m of [0, 75, 9 * 60, 9 * 60 + 45, 17 * 60]) expect(axisMinutes(plan, axisY(plan, m))).toBeCloseTo(m, 6);
  });

  it("the year: its months and the days with an open to-do", () => {
    expect(yearMonths(at(11, 15))).toEqual(Array.from({ length: 12 }, (_, m) => new Date(2026, m, 1).getTime()));
    expect(calendarRange("year", at(11, 15), MON)).toEqual([new Date(2026, 0, 1).getTime(), new Date(2027, 0, 1).getTime()]);
    expect(calendarDays("year", at(11, 15), MON)).toHaveLength(365);
    const days = openDays([entry("open", at(9, 18)), entry("done", at(10, 9), { done: true }), entry("all", at(12, 0), { allDay: true })]);
    expect([...days].sort()).toEqual([at(9, 0), at(12, 0)]);
  });

  it("where a click on the axis lands, and where the axis opens", () => {
    expect(slotAt(at(9, 0), 15 * 60 + 44)).toBe(at(9, 15, 30));
    expect(slotAt(at(9, 0), -5)).toBe(at(9, 0));
    expect(slotAt(at(9, 0), 24 * 60 + 10)).toBe(at(9, 23, 30));
    expect(minutesInto(at(9, 14, 20), at(9, 0))).toBe(14 * 60 + 20);
    expect(firstHour([at(9, 0)], [], now)).toBe(12);
    expect(firstHour([at(9, 0)], [], at(9, 1))).toBe(0);
    // today's 10:00 to-do comes into sight before the moment's hour and a half
    expect(firstHour([at(9, 0)], [entry("x", at(9, 10))], now)).toBe(9);
    expect(firstHour([at(10, 0)], [entry("x", at(10, 9, 30))], now)).toBe(8);
    // a week: its earliest hour of day across any shown day; an evening item on Monday does not hide a morning item later in the week
    const week = calendarDays("week", at(11, 0), MON);
    expect(firstHour(week, [entry("x", at(12, 7)), entry("y", at(20, 3))], at(1, 9))).toBe(6);
    expect(firstHour(week, [entry("mon", at(9, 18)), entry("thu", at(12, 7))], at(1, 9))).toBe(6);
    expect(firstHour(week, [entry("mon", at(9, 18)), entry("thu", at(12, 7))], now)).toBe(6);
    expect(firstHour([at(11, 0)], [], now)).toBe(MORNING);
  });

  it("headings, weekday names and addresses", () => {
    // the month first and the year after it, each with the word that goes with its figure; the year alone for a year
    const month = calendarHeading("month", at(9, 12));
    expect(month.year).toMatch(/^2026/);
    expect(month.month).toMatch(/11|Nov/);
    expect(calendarHeading("week", at(11, 12))).toEqual(month);
    expect(calendarHeading("year", at(11, 12))).toEqual({ year: month.year });
    expect(weekdayNames(MON, false)).toHaveLength(7);
    expect(weekdayNames(MON, false)[0]).not.toBe(weekdayNames(SUN, false)[0]);
    expect(weekStartDay("en-US")).toBe(SUN);
    expect(weekStartDay("de-DE")).toBe(MON);
    expect(weekStartDay("zh-CN")).toBe(MON);
    expect(weekStartDay("zh")).toBe(MON);
    expect(weekStartDay("zh-TW")).toBe(SUN);
    expect(weekendDays("zh-CN").sort()).toEqual([0, 6]);
    // A browser without week info goes by the region.
    expect([regionWeekStart("CN"), regionWeekStart("US"), regionWeekStart("JP"), regionWeekStart("EG"), regionWeekStart(undefined)])
      .toEqual([MON, SUN, SUN, 6, MON]);
    expect(dayKey(at(9, 23, 59))).toBe("2026-11-09");
    expect(parseDayKey("2026-11-09")).toBe(at(9, 0));
    expect(parseDayKey("nope")).toBeUndefined();
  });
});

describe("moving a to-do on the calendar (#2045)", () => {
  const timed = entry("t", at(10, 18, 0));
  const allDay = entry("d", at(10, 0), { allDay: true });

  it("a block dropped on the axis: its top edge at the nearest quarter hour, within the day", () => {
    expect(dropOnAxis(at(12, 0), 14 * 60 + 7)).toEqual({ day: at(12, 0), at: at(12, 14, 0) });
    expect(dropOnAxis(at(12, 0), 14 * 60 + 8)).toEqual({ day: at(12, 0), at: at(12, 14, 15) });
    expect(dropOnAxis(at(12, 0), -40).at).toBe(at(12, 0, 0));
    expect(dropOnAxis(at(12, 0), 24 * 60 + 30).at).toBe(at(12, 23, 45)); // never into the next day
    expect(dropOnAxis(at(12, 9), 9 * 60, 30).at).toBe(at(12, 9, 0)); // any moment of the day is that day
  });

  it("dropped on a day as a whole: the same time there, or all day", () => {
    expect(dropOnDay(timed, at(14, 0))).toEqual({ day: at(14, 0), at: at(14, 18, 0) });
    expect(dropOnDay(timed, at(14, 9), true)).toEqual({ day: at(14, 0) });
    expect(dropOnDay(allDay, at(14, 0))).toEqual({ day: at(14, 0) });
  });

  it("what is saved: due_at for a moment, due_date for a day, nothing where it already is", () => {
    expect(dropPatch(timed, { day: at(10, 0), at: at(10, 18, 15) })).toEqual({ due_at: iso(at(10, 18, 15)) });
    expect(dropPatch(timed, { day: at(10, 0), at: at(10, 18, 0) })).toBeUndefined();
    expect(dropPatch(timed, { day: at(10, 0) })).toEqual({ due_date: "2026-11-10" }); // to the All day row
    expect(dropPatch(allDay, { day: at(10, 0) })).toBeUndefined();
    expect(dropPatch(allDay, { day: at(11, 0) })).toEqual({ due_date: "2026-11-11" });
    expect(dropPatch(allDay, { day: at(10, 0), at: at(10, 9, 30) })).toEqual({ due_at: iso(at(10, 9, 30)) });
  });

  it("a moved to-do is drawn at once where it went, its other due field cleared", () => {
    const due = todo("x", { due_date: "2026-11-10", title: "Ship" });
    const moved = movedTodo(due, { due_at: iso(at(12, 9, 30)) });
    expect(moved).toMatchObject({ id: "x", title: "Ship", due_at: iso(at(12, 9, 30)), due_date: null });
    expect(todoEntry(moved)).toMatchObject({ start: at(12, 9, 30), allDay: false });
    expect(todoEntry(movedTodo(moved, { due_date: "2026-11-13" }))).toMatchObject({ start: at(13, 0), allDay: true });
    expect(due.due_date).toBe("2026-11-10");
  });
});

describe("a day the clocks change on (#9851)", () => {
  // The axis is labelled by the clock: on these days an hour is skipped or repeated, and a 10:00 to-do still sits on
  // the 10:00 line, where a click and a drop there say 10:00 too.
  const savedTZ = process.env.TZ;
  beforeAll(() => {
    process.env.TZ = "America/New_York";
  });
  afterAll(() => {
    if (savedTZ === undefined) delete process.env.TZ;
    else process.env.TZ = savedTZ;
  });

  for (const [name, month, date] of [["clocks forward", 2, 8], ["clocks back", 10, 1]] as const) {
    it(`${name}: minutes into the day are the clock's`, () => {
      const day = new Date(2026, month, date).getTime();
      const ten = new Date(2026, month, date, 10, 0).getTime();
      expect(minutesInto(ten, day)).toBe(10 * 60);
      expect(minutesInto(new Date(2026, month, date, 23, 45).getTime(), day)).toBe(23 * 60 + 45);
      expect(minutesInto(new Date(2026, month, date, 0, 30).getTime(), day)).toBe(30);
      expect(slotAt(day, minutesInto(ten, day))).toBe(ten);
      expect(dropOnAxis(day, minutesInto(ten, day)).at).toBe(ten);
    });
  }
});

describe("calendar ranges across a midnight DST jump", () => {
  const saved = process.env.TZ;
  beforeAll(() => { process.env.TZ = "America/Santiago"; });
  afterAll(() => {
    if (saved === undefined) delete process.env.TZ;
    else process.env.TZ = saved;
  });
  it("uses local day boundaries for both ends of the day and week", () => {
    const jump = new Date(2026, 8, 6);
    expect(jump.getHours()).toBe(1);
    const next = new Date(2026, 8, 7).getTime();
    expect(calendarRange("day", +jump, SUN)).toEqual([+jump, next]);
    expect(calendarRange("week", +jump, MON)).toEqual([+new Date(2026, 7, 31), next]);
    expect(calendarRange("week", +jump, SUN)).toEqual([+jump, +new Date(2026, 8, 13)]);
  });

  it("keeps startOfWeek and calendarDays at local midnight instead of leaking 01:00 to other days", () => {
    const jump = new Date(2026, 8, 6);
    expect(jump.getHours()).toBe(1);
    expect(startOfWeek(+jump, MON)).toBe(new Date(2026, 7, 31).getTime());

    const monWeek = calendarDays("week", +jump, MON);
    expect(monWeek[0]).toBe(new Date(2026, 7, 31).getTime());
    expect(monWeek[5]).toBe(new Date(2026, 8, 5).getTime());

    const sunWeek = calendarDays("week", +jump, SUN);
    expect(sunWeek[1]).toBe(new Date(2026, 8, 7).getTime());
    expect(sunWeek[6]).toBe(new Date(2026, 8, 12).getTime());
    expect(openDays([entry("mon", new Date(2026, 8, 7, 9, 0).getTime())]).has(sunWeek[1])).toBe(true);
  });
});
