// The to-dos as a calendar (#2029, docs/assistant/todos.md "Calendar"): a day, a week, a month or a year of those with a
// due date, drawn as the iPhone's after Apple's Calendar (#18857): a to-do is one line with its tick (a click marks it
// done, or open again, with Undo), red once overdue, faded once done. On the day and the week every to-do is in sight
// (#27121): each its own line in its hour, an hour as tall as its lines, a run of empty hours one thin band that opens.
// Clicking one opens it, clicking the empty axis makes a new one due there; those without a due date are counted under
// it, a click from the list. PersonalCalendarView keeps the mode and the day in the address.
// A to-do can be dragged to another time or day (#2045, useDrag below),
// saved at once. What goes where: lib/todo-calendar.ts; the lines and the popover: TodoCalendarParts.tsx; the month and
// the year: TodoCalendarMonth.tsx.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type MutableRefObject, type RefObject } from "react";
import { currentLanguage, t } from "../i18n";
import { useTodoPreference } from "../features/tasks/todo-preferences";
import { lunarDay } from "../lib/calendar-lunar";
import {
  AXIS,
  MORNING,
  axisMinutes,
  axisY,
  calendarDays,
  calendarEntries,
  calendarHeading,
  calendarRange,
  dropOnAxis,
  dropOnDay,
  dropPatch,
  entriesOn,
  firstHour,
  minutesInto,
  movedTodo,
  planAxis,
  sameDay,
  slotAt,
  startOfDay,
  stepAnchor,
  undatedCount,
  weekdayNames,
  weekendDays,
  weekStartDay,
  type AxisPlan,
  type AxisSegment,
  type CalendarDrop,
  type CalendarEntry,
  type CalendarMode,
  type DuePatch,
} from "../lib/todo-calendar";
import { here } from "../lib/hubs";
import { getState } from "../lib/store";
import { downloadDeadlines } from "../lib/todo-calendar-export";
import type { SessionLookup, Todo } from "../lib/todos";
import { PHONE, useMedia } from "../lib/viewport";
import { Menu, cx, useMenu, useNow, type MenuItem } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { Segmented } from "./assistant/parts";
import { DayFigure, Month, Year, type MonthStyle } from "./TodoCalendarMonth";
import { AxisLine, EntryLine, FoldPopover, MorePill, clock, formatMonthDay, type DragStart, type TickEntry } from "./TodoCalendarParts";

const GUTTER = 60;
/** Room the axis opens with above its first hour: that hour's label sits across its line and would be cut. */
const LABEL_ROOM = 12;
/** An hour's label is left out this close to the moment's capsule, in px. */
const NOW_ROOM = 16;
/** Lines a day's All day row shows (#27121): its to-dos, or one fewer and "N more to-dos"; the day's in two columns
 * where there is room. */
const ALL_DAY_LINES = { day: 6, week: 3 } as const;
/** A dragged to-do held this long over a band of empty hours opens it, in ms. */
const BAND_HOLD_MS = 500;
/** A band of empty hours: hatched, so it reads as hours pressed together. */
const BAND_LOOK = "repeating-linear-gradient(135deg, color-mix(in srgb, var(--ink-3) 14%, transparent) 0 1px, transparent 1px 7px)";

/** A touch drags after this long held still (before it, a swipe scrolls and turns pages); a mouse after MOVE_SLOP px. */
const HOLD_MS = 350;
const MOVE_SLOP = 5;
/** Within this many px of the axis's top or bottom edge, a drag scrolls it. */
const EDGE = 32;

/** The calendar's choices kept per device (#18857): the month's style, and the Chinese calendar's days in Simplified
 *  Chinese (on unless turned off). */
const MONTH_STYLE_KEY = "persona.todos.calendar.monthStyle";
const LUNAR_KEY = "persona.todos.calendar.lunar";
const readStyle = (v: string | null): MonthStyle => (v === "compact" ? "compact" : "stacked");
const readLunar = (v: string | null) => (v === "0" ? "0" : "1");

/** Where a new to-do made on the calendar is due: at `at`, or all day on `day` without it. */
export interface CalendarSlot {
  day: number;
  at?: number;
}

/** A day of the month's to-dos, listed in a popover under its "N more to-dos" (FoldPopover). */
interface Fold {
  anchor: HTMLElement;
  title: string;
  ids: string[];
  day: number;
}

/** A day's head over the axis: its weekday, its figure (today's red disc) and the Chinese calendar's day. */
function DayHead({ day, name, now, weekend, lunar, onPick }: { day: number; name: string; now: number; weekend: boolean; lunar: boolean; onPick?: () => void }) {
  const inner = (
    <>
      <span className={cx("text-label", weekend ? "text-ink-3" : "text-ink-2")}>{name}</span>
      <DayFigure day={day} now={now} weekend={weekend} />
      {lunar && <span className="min-w-0 truncate text-submeta text-ink-3">{lunarDay(day)}</span>}
    </>
  );
  const cls = "flex min-w-0 items-center justify-center gap-1.5 border-l border-line px-1.5 py-1.5";
  return onPick ? (
    <button type="button" data-testid="todo-calendar-day-header" onClick={onPick} className={cx(cls, "hover:bg-hover")}>
      {inner}
    </button>
  ) : (
    <div data-testid="todo-calendar-day-header" className={cls}>
      {inner}
    </div>
  );
}

/** Hours from `from` to `to` (exclusive), as a set. */
const hoursOf = (from: number, to: number) => Array.from({ length: to - from }, (_, i) => from + i);

/** A day or a week on a time axis (#27121): the days' heads, the All day row (the day's six to-dos in two columns where
 * there is room, the week's three a day, past that "N more to-dos", which shows the row whole), then the hours. Every
 * timed to-do is a line of its own in its hour, the day's with its time at the end; an hour is as tall as the most lines
 * a day shown has in it, and past six it shows five and "N more to-dos", which opens the hour. A run of hours with
 * nothing due is one thin hatched band, opened by a click (or a to-do dragged and held over it). The moment is a red
 * line on today with its time in a red capsule, faint across the week's other days, between the to-dos of its hour
 * due before it and after it. Clicking the empty axis offers a new to-do due there. */
function Axis({
  days,
  entries,
  now,
  weekend,
  lunar,
  wide,
  selectedId,
  onOpen,
  onTick,
  onAdd,
  onPickDay,
  drag,
  onDrag,
  planRef,
}: {
  days: number[];
  entries: CalendarEntry[];
  now: number;
  weekend: readonly number[];
  lunar: boolean;
  /** Room for the day's All day row in two columns. */
  wide: boolean;
  selectedId?: string;
  onOpen: (id: string) => void;
  onTick?: TickEntry;
  onAdd: (slot: CalendarSlot) => void;
  onPickDay: (day: number) => void;
  drag: Dragging | null;
  onDrag?: DragStart;
  /** Where the axis is laid out now, for a drag to read. */
  planRef: MutableRefObject<AxisPlan | null>;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const names = weekdayNames(new Date(days[0]).getDay(), false);
  const timed = useMemo(() => entries.filter((e) => !e.allDay), [entries]);
  const isWeekend = (d: number) => days.length > 1 && weekend.includes(new Date(d).getDay());
  const single = days.length === 1;
  // hours opened from a band, hours showing all their lines, the All day row whole: until the days change (the page
  // keys the axis by them)
  const [open, setOpen] = useState<ReadonlySet<number>>(() => new Set());
  const [full, setFull] = useState<ReadonlySet<number>>(() => new Set());
  const [allDayWhole, setAllDayWhole] = useState(false);
  const plan = useMemo(() => planAxis(days, timed, now, { open, full }), [days, timed, now, open, full]);
  useLayoutEffect(() => {
    planRef.current = plan;
  });
  const openBand = useCallback((seg: Pick<AxisSegment, "from" | "to">) => setOpen((o) => new Set([...o, ...hoursOf(seg.from, seg.to)])), []);
  // Open where the day's to-dos and the moment are in sight; again whenever the days change, and once their to-dos come.
  const start = firstHour(days, timed, now);
  const shownTimed = timed.some((e) => days.some((d) => sameDay(e.start, d)));
  useLayoutEffect(() => {
    if (scroller.current) scroller.current.scrollTop = Math.max(0, axisY(plan, start * 60) - LABEL_ROOM);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [days[0], days.length, shownTimed]);
  // a dragged to-do held over a band opens it
  const dropDay = drag?.drop?.at !== undefined ? days.find((d) => sameDay(d, drag.drop!.day)) : undefined;
  const dropMinutes = dropDay !== undefined && drag?.drop?.at !== undefined ? minutesInto(drag.drop.at, dropDay) : undefined;
  const under = dropMinutes === undefined ? undefined : plan.segments.find((g) => g.band && dropMinutes >= g.from * 60 && dropMinutes < g.to * 60);
  const underKey = under ? `${under.from}-${under.to}` : "";
  useEffect(() => {
    if (!underKey) return;
    const [from, to] = underKey.split("-").map(Number);
    const timer = setTimeout(() => openBand({ from, to }), BAND_HOLD_MS);
    return () => clearTimeout(timer);
  }, [underKey, openBand]);
  const cols = { gridTemplateColumns: `${GUTTER}px repeat(${days.length}, minmax(0, 1fr))` };
  const nowY = plan.now;
  const hourName = (h: number) => clock(new Date(2023, 0, 1, h).getTime());
  const allDayLines = single ? ALL_DAY_LINES.day : ALL_DAY_LINES.week;

  return (
    <div className="flex h-full flex-col" data-testid="todo-calendar-axis">
      <div className="grid shrink-0 border-b border-line" style={cols}>
        <span />
        {days.map((d, i) => (
          <DayHead key={d} day={d} name={names[i]} now={now} weekend={isWeekend(d)} lunar={lunar} onPick={days.length > 1 ? () => onPickDay(d) : undefined} />
        ))}
      </div>
      <div className={cx("grid shrink-0 border-b border-line-strong", allDayWhole && "max-h-[40vh] overflow-y-auto")} style={cols}>
        <span className="pt-1.5 pr-2 text-right text-submeta text-ink-3">{t("todos.calendar_all_day")}</span>
        {days.map((d) => {
          const target = drag?.drop && drag.drop.at === undefined && sameDay(drag.drop.day, d);
          const dayLabel = formatMonthDay(d);
          const allDay = entriesOn(d, entries).filter((e) => e.allDay);
          const fits = allDayWhole || allDay.length <= allDayLines;
          const shown = fits ? allDay : allDay.slice(0, allDayLines - 1);
          return (
            <div
              key={d}
              role="button"
              tabIndex={0}
              aria-label={t("todos.v2_calendar_add_all_day", { day: dayLabel })}
              data-testid="todo-calendar-all-day"
              data-drop="all-day"
              data-day={d}
              onClick={() => onAdd({ day: d })}
              onKeyDown={(ev) => {
                if (ev.target !== ev.currentTarget || (ev.key !== "Enter" && ev.key !== " ")) return;
                ev.preventDefault();
                onAdd({ day: d });
              }}
              className={cx(
                "min-h-7 min-w-0 cursor-cell gap-px border-l border-line p-1 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent",
                single && wide ? "grid grid-cols-2 content-start gap-x-2" : "flex flex-col",
                isWeekend(d) && "bg-inset",
                target && "bg-accent/10",
              )}
            >
              {shown.map((e) => (
                <EntryLine key={e.id} e={e} onOpen={onOpen} onTick={onTick} onDrag={onDrag} moving={drag?.entry.id === e.id} />
              ))}
              {!fits && (
                <span className="flex h-5 items-center px-1">
                  <MorePill hidden={allDay.slice(shown.length)} onShow={() => setAllDayWhole(true)} />
                </span>
              )}
              {target && <EntryLine e={drag.entry} onOpen={() => {}} ghost />}
            </div>
          );
        })}
      </div>
      <div ref={scroller} data-drop-scroll className="relative min-h-0 flex-1 overflow-y-auto">
        <div className="relative grid" style={{ ...cols, height: plan.height }}>
          <div className="relative">
            {plan.segments
              .filter((g) => g.top > 0 && (nowY === undefined || Math.abs(g.top - nowY) > NOW_ROOM))
              .map((g) => (
                <span key={g.from} className="pointer-events-none absolute right-2 -translate-y-1/2 text-submeta whitespace-nowrap text-ink-3 tabular-nums" style={{ top: g.top }}>
                  {hourName(g.from)}
                </span>
              ))}
            {plan.segments
              .filter((g) => g.band)
              .map((g) => (
                <button
                  key={`band-${g.from}`}
                  type="button"
                  data-testid="todo-calendar-band"
                  data-from={g.from}
                  data-to={g.to}
                  aria-label={t("todos.calendar_show_hours", { from: hourName(g.from), to: hourName(g.to % 24) })}
                  title={t("todos.calendar_show_hours", { from: hourName(g.from), to: hourName(g.to % 24) })}
                  onClick={() => openBand(g)}
                  className="absolute inset-x-0 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent"
                  style={{ top: g.top + 1, height: g.height - 1 }}
                />
              ))}
            {nowY !== undefined && (
              <span data-testid="todo-calendar-now-time" className="absolute right-1 z-10 -translate-y-1/2 rounded-full bg-danger-fill px-1.5 text-submeta font-semibold whitespace-nowrap text-white tabular-nums" style={{ top: nowY }}>
                {clock(now)}
              </span>
            )}
          </div>
          {days.map((d, i) => {
            const dayLabel = formatMonthDay(d);
            const column = plan.columns[i];
            return (
              <div
                key={d}
                role="button"
                tabIndex={0}
                aria-label={t("todos.v2_calendar_add_on_day", { day: dayLabel })}
                data-testid="todo-calendar-column"
                data-drop="axis"
                data-day={d}
                className={cx("relative cursor-cell border-l border-line focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent", isWeekend(d) && "bg-inset")}
                onClick={(ev) => {
                  const box = ev.currentTarget.getBoundingClientRect();
                  onAdd({ day: d, at: slotAt(d, axisMinutes(plan, ev.clientY - box.top)) });
                }}
                onKeyDown={(ev) => {
                  if (ev.target !== ev.currentTarget || (ev.key !== "Enter" && ev.key !== " ")) return;
                  ev.preventDefault();
                  onAdd({ day: d, at: slotAt(d, MORNING * 60) });
                }}
              >
                {plan.segments.map((g) => (
                  <div key={g.from} aria-hidden className="pointer-events-none absolute inset-x-0 h-px bg-line" style={{ top: g.top }} />
                ))}
                {plan.segments
                  .filter((g) => g.band)
                  .map((g) => (
                    <div
                      key={`band-${g.from}`}
                      aria-hidden
                      onClick={(ev) => {
                        ev.stopPropagation();
                        openBand(g);
                      }}
                      className="absolute inset-x-0 cursor-pointer hover:bg-hover"
                      style={{ top: g.top + 1, height: g.height - 1, backgroundImage: BAND_LOOK }}
                    />
                  ))}
                {column.lines.map(({ entry: e, top }) => (
                  <AxisLine
                    key={e.id}
                    e={e}
                    time={single}
                    top={top}
                    height={AXIS.line}
                    onOpen={onOpen}
                    onTick={onTick}
                    onDrag={onDrag}
                    selected={e.todoId === selectedId}
                    moving={drag?.entry.id === e.id}
                  />
                ))}
                {column.more.map((m) => (
                  <div key={`more-${m.hour}`} className="absolute flex items-center px-1.5" style={{ top: m.top, height: AXIS.line, left: 2, right: 2 }}>
                    <MorePill hidden={m.hidden} onShow={() => setFull((f) => new Set([...f, m.hour]))} />
                  </div>
                ))}
                {drag?.drop?.at !== undefined && sameDay(drag.drop.day, d) && <DropLine e={drag.entry} at={drag.drop.at} top={axisY(plan, minutesInto(drag.drop.at, d))} />}
                {nowY !== undefined && (
                  <div
                    aria-hidden
                    data-testid={sameDay(d, now) ? "todo-calendar-now" : undefined}
                    className={cx("pointer-events-none absolute right-0 left-0 z-[1] -translate-y-1/2 bg-danger-fill", !sameDay(d, now) && "opacity-50")}
                    style={{ top: nowY, height: sameDay(d, now) ? 1.5 : 1 }}
                  >
                    {sameDay(d, now) && <span className="absolute -left-1 size-2 rounded-full bg-danger-fill" style={{ top: -3.25 }} />}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}

/** Where a dragged to-do would land on the axis (`top` px down it), and the time it would be due. */
function DropLine({ e, at, top }: { e: CalendarEntry; at: number; top: number }) {
  return (
    <div
      data-testid="todo-calendar-drop"
      aria-hidden
      className="pointer-events-none absolute z-10 flex items-center gap-1.5 rounded-chip bg-surface px-1.5 text-submeta shadow-card ring-2 ring-accent"
      style={{ top, height: AXIS.line, left: 2, right: 2 }}
    >
      <span className="min-w-0 truncate text-ink">{e.title}</span>
      <span className="flex-1" />
      <span data-testid="todo-calendar-drop-time" className="shrink-0 font-semibold text-accent-ink tabular-nums">
        {clock(at)}
      </span>
    </div>
  );
}

/** A to-do being dragged (#2045), and where it would land now (none: nowhere it can go). */
interface Dragging {
  entry: CalendarEntry;
  drop?: CalendarDrop;
}

/** Where entry would land with the pointer at x, y: on an axis column its top edge `grab` px above the pointer (it
 * stays where it was picked up), the time there as the axis is laid out (`minutesAt`); on a day's All day row all day;
 * on a day of the month at the same time. */
function dropAt(entry: CalendarEntry, x: number, y: number, grab: number, minutesAt: (y: number) => number): CalendarDrop | undefined {
  const el = document.elementFromPoint(x, y)?.closest<HTMLElement>("[data-drop]");
  const day = Number(el?.dataset.day);
  if (!el || !Number.isFinite(day)) return undefined;
  switch (el.dataset.drop) {
    case "axis":
      return dropOnAxis(day, minutesAt(y - grab - el.getBoundingClientRect().top));
    case "all-day":
      return dropOnDay(entry, day, true);
    case "month":
      return dropOnDay(entry, day);
  }
  return undefined;
}

/** The click a drag ends with (on the entry, or the axis under it) neither opens the to-do nor makes a new one. */
function swallowNextClick() {
  const stop = (e: MouseEvent) => {
    e.stopPropagation();
    e.preventDefault();
  };
  window.addEventListener("click", stop, { capture: true, once: true });
  setTimeout(() => window.removeEventListener("click", stop, { capture: true }), 0);
}

/** Dragging an entry to another time or day: a mouse once it moves a few px (a click still opens the to-do), a touch
 * once it is held still (a swipe still scrolls and turns pages). The axis scrolls when the pointer nears its edge;
 * Escape puts it back; letting go where it can land calls onDrop. */
function useDrag(root: RefObject<HTMLElement | null>, onDrop: (entry: CalendarEntry, drop: CalendarDrop) => void, plan: RefObject<AxisPlan | null>) {
  const [dragging, setDragging] = useState<Dragging | null>(null);
  const start = useCallback<DragStart>(
    (entry, ev) => {
      if (ev.button !== 0 || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey) return;
      const el = ev.currentTarget;
      const id = ev.pointerId;
      const x0 = ev.clientX;
      const y0 = ev.clientY;
      const grab = y0 - el.getBoundingClientRect().top;
      const touch = ev.pointerType === "touch";
      let active = false;
      let cancelled = false;
      let current: Dragging | null = null;
      const show = (d: Dragging | null) => {
        current = d;
        setDragging(d);
      };
      const begin = () => {
        active = true;
        try {
          el.setPointerCapture(id);
        } catch {
          // the pointer is gone already: its up or cancel ends this
        }
        show({ entry });
      };
      const hold = touch ? setTimeout(begin, HOLD_MS) : undefined;
      const scroll = (y: number) => {
        const box = root.current?.querySelector<HTMLElement>("[data-drop-scroll]");
        if (!box) return;
        const r = box.getBoundingClientRect();
        if (y < r.top + EDGE) box.scrollTop -= EDGE / 2;
        else if (y > r.bottom - EDGE) box.scrollTop += EDGE / 2;
      };
      const move = (e: PointerEvent) => {
        if (e.pointerId !== id || cancelled) return;
        if (!active) {
          if (Math.hypot(e.clientX - x0, e.clientY - y0) <= MOVE_SLOP) return;
          if (touch) return end(); // moved before the hold: a swipe, the page's to scroll
          begin();
        }
        scroll(e.clientY);
        // back where it was picked up, it stays at its own time: on the axis a line stands in its hour's stack, not at
        // its minute (#27121), so the place under it may say another time
        const home = Math.hypot(e.clientX - x0, e.clientY - y0) <= MOVE_SLOP;
        show({ entry, drop: home ? { day: startOfDay(entry.start), at: entry.allDay ? undefined : entry.start } : dropAt(entry, e.clientX, e.clientY, grab, (at) => (plan.current ? axisMinutes(plan.current, at) : 0)) });
      };
      // once held, a touch moves the to-do, not the page
      const still = (e: TouchEvent) => {
        if (active) e.preventDefault();
      };
      const up = (e: PointerEvent) => {
        if (e.pointerId !== id) return;
        const drop = current?.drop;
        end();
        if (!active) return;
        swallowNextClick();
        if (!cancelled && drop) onDrop(entry, drop);
      };
      const lost = (e: PointerEvent) => {
        if (e.pointerId === id) end();
      };
      const key = (e: KeyboardEvent) => {
        if (e.key !== "Escape" || !active || cancelled) return;
        e.preventDefault();
        e.stopPropagation();
        cancelled = true;
        show(null);
      };
      const menu = (e: Event) => {
        if (active) e.preventDefault();
      };
      function end() {
        clearTimeout(hold);
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", lost);
        window.removeEventListener("keydown", key, true);
        window.removeEventListener("touchmove", still);
        window.removeEventListener("contextmenu", menu, true);
        if (current) show(null);
      }
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
      window.addEventListener("pointercancel", lost);
      window.addEventListener("keydown", key, true);
      window.addEventListener("touchmove", still, { passive: false });
      window.addEventListener("contextmenu", menu, true);
    },
    [root, onDrop, plan],
  );
  return { dragging, start };
}

export function TodoCalendar({
  todos,
  lookup,
  mode,
  anchor,
  showDone,
  selectedId,
  onMode,
  onAnchor,
  onShowDone,
  onOpen,
  onAdd,
  onShowList,
  onMove,
  onToggleDone,
}: {
  todos: readonly Todo[];
  lookup: SessionLookup;
  mode: CalendarMode;
  anchor: number;
  showDone: boolean;
  selectedId?: string;
  onMode: (mode: CalendarMode, day?: number) => void;
  onAnchor: (day: number) => void;
  onShowDone: (on: boolean) => void;
  onOpen: (id: string) => void;
  onAdd: (slot: CalendarSlot) => void;
  onShowList: () => void;
  /** Saves a to-do dragged to another time or day (#2045); resolves once saved, or failed (said by the page). Without
   * it nothing is dragged. */
  onMove?: (id: string, patch: DuePatch) => Promise<unknown>;
  /** The list's completion (#18857): marks a to-do done (`done` true) or open again, with Undo in its toast. Without it
   * the ticks are only drawn. */
  onToggleDone?: (todo: Todo, done: boolean) => void;
}) {
  const phone = useMedia(PHONE);
  const now = useNow(60_000);
  const first = useMemo(() => weekStartDay(), []);
  const weekend = useMemo(() => weekendDays(), []);
  const [monthStyle, setMonthStyle] = useTodoPreference(MONTH_STYLE_KEY, readStyle);
  const [lunarPref, setLunarPref] = useTodoPreference(LUNAR_KEY, readLunar);
  // The Chinese calendar's days are offered in Simplified Chinese only, as on iOS.
  const lunarOffered = currentLanguage() === "zh-Hans";
  const lunar = lunarOffered && lunarPref === "1";
  // A phone's width has no room for seven columns: its week is the day.
  const shown: CalendarMode = phone && mode === "week" ? "day" : mode;
  const [from, to] = calendarRange(shown, anchor, first);
  // A to-do dropped somewhere is drawn there at once, and back where it was if saving it fails.
  const [moves, setMoves] = useState<Record<string, DuePatch>>({});
  const shownTodos = useMemo(() => (Object.keys(moves).length ? todos.map((td) => (moves[td.id] ? movedTodo(td, moves[td.id]) : td)) : todos), [todos, moves]);
  const entries = useMemo(
    () => calendarEntries(shownTodos, { lookup, showDone, from, to, now }),
    [shownTodos, lookup, showDone, from, to, now],
  );
  const download = () => {
    const hub = getState().mesh.find(h => h.self)?.hub_id || here();
    downloadDeadlines(entries, from, hub);
  };
  const drop = useCallback(
    async (entry: CalendarEntry, at: CalendarDrop) => {
      const patch = dropPatch(entry, at);
      if (!patch || !onMove) return;
      setMoves((m) => ({ ...m, [entry.todoId]: patch }));
      try {
        await onMove(entry.todoId, patch);
      } finally {
        setMoves(({ [entry.todoId]: _done, ...rest }) => rest);
      }
    },
    [onMove],
  );
  const tick = useMemo<TickEntry | undefined>(
    () =>
      onToggleDone &&
      ((e) => {
        const todo = todos.find((td) => td.id === e.todoId && td.manager === e.manager) ?? todos.find((td) => td.id === e.todoId);
        if (todo) onToggleDone(todo, !e.done);
      }),
    [todos, onToggleDone],
  );
  const root = useRef<HTMLDivElement>(null);
  const plan = useRef<AxisPlan | null>(null);
  const { dragging, start: startDrag } = useDrag(root, drop, plan);
  const onDrag = onMove ? startDrag : undefined;
  const undated = useMemo(() => undatedCount(todos, now), [todos, now]);
  const step = useCallback((n: number) => onAnchor(stepAnchor(anchor, shown, n)), [anchor, shown, onAnchor]);
  const menu = useMenu();
  const [fold, setFold] = useState<Fold | null>(null);
  const folded = fold ? fold.ids.flatMap((id) => entries.filter((e) => e.id === id)) : [];
  // the page turned, or the last of them went (ticked while Show done is off): nothing left to list
  useEffect(() => {
    if (fold && (!fold.anchor.isConnected || !folded.length)) setFold(null);
  }, [fold, folded.length]);

  // ← → turn the page and T comes back to today, while nothing is being typed.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (e.metaKey || e.ctrlKey || e.altKey || (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName) || el.closest?.("[data-calendar-popover], [role=menu]")))) return;
      if (e.key === "ArrowLeft") step(-1);
      else if (e.key === "ArrowRight") step(1);
      else if (e.key === "t" || e.key === "T") onAnchor(startOfDay(Date.now()));
      else return;
      e.preventDefault();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [step, onAnchor]);

  const modes: CalendarMode[] = phone ? ["day", "month", "year"] : ["day", "week", "month", "year"];
  const modeName: Record<CalendarMode, string> = { day: t("todos.calendar_day"), week: t("todos.calendar_week"), month: t("todos.calendar_month"), year: t("todos.calendar_year") };
  const heading = calendarHeading(shown, anchor);
  const axisDays = useMemo(() => (shown === "day" ? [startOfDay(anchor)] : calendarDays("week", anchor, first)), [shown, anchor, first]);
  const styleName: Record<MonthStyle, string> = { stacked: t("todos.calendar_style_stacked"), compact: t("todos.calendar_style_compact") };
  const items: MenuItem[] = [
    {
      key: "style",
      label: t("todos.calendar_month_style"),
      hint: styleName[monthStyle],
      onSelect: () => {},
      children: (["stacked", "compact"] as const).map((v) => ({ key: v, label: styleName[v], radio: true, checked: monthStyle === v, onSelect: () => setMonthStyle(v) })),
    },
    { key: "done", label: t("todos.calendar_show_done"), checked: showDone, onSelect: () => onShowDone(!showDone) },
    ...(lunarOffered ? [{ key: "lunar", label: t("todos.calendar_lunar"), checked: lunar, onSelect: () => setLunarPref(lunar ? "0" : "1") }] : []),
    { key: "ics", label: t("todos.calendar_download"), hint: ".ics", disabled: !entries.length, divider: true, onSelect: download },
  ];

  return (
    <div ref={root} className={cx("flex min-h-0 flex-1 flex-col", dragging && "cursor-grabbing select-none")} data-testid="todo-calendar" data-mode={shown} data-dragging={dragging ? "" : undefined}>
      <div className="flex shrink-0 flex-wrap items-center gap-2 px-3 py-3 sm:px-6">
        <h2 data-testid="todo-calendar-title" className="mr-auto min-w-0 truncate pl-1 text-xl text-ink">
          {heading.month && <span className="font-bold">{heading.month}</span>}
          {heading.month && " "}
          <span className={heading.month ? "text-ink-3" : "font-bold"}>{heading.year}</span>
        </h2>
        <div className="flex items-center gap-2">
          <Segmented label={t("todos.calendar_mode")} value={shown} options={modes.map((v) => ({ v, label: modeName[v] }))} onChange={(v) => onMode(v)} compact />
          <div className="flex h-8 shrink-0 items-center rounded-control bg-surface shadow-btn">
            <button type="button" onClick={() => step(-1)} aria-label={t("todos.calendar_previous")} title={t("todos.calendar_previous")} className="touch-hit flex h-full items-center px-2 text-ink-2 hover:text-ink">
              <Icon name="chevronLeft" size={14} />
            </button>
            <button type="button" data-testid="todo-calendar-today" onClick={() => onAnchor(startOfDay(Date.now()))} className="h-full px-1 text-tree-row font-medium text-ink">
              {t("todos.calendar_today")}
            </button>
            <button type="button" onClick={() => step(1)} aria-label={t("todos.calendar_next")} title={t("todos.calendar_next")} className="touch-hit flex h-full items-center px-2 text-ink-2 hover:text-ink">
              <Icon name="chevronRight" size={14} />
            </button>
          </div>
          <button
            type="button"
            data-testid="todo-calendar-menu"
            aria-label={t("todos.calendar_options")}
            title={t("todos.calendar_options")}
            aria-haspopup="menu"
            aria-expanded={Boolean(menu.anchor)}
            onClick={menu.open}
            className={cx("touch-hit flex size-8 shrink-0 items-center justify-center rounded-control hover:bg-hover hover:text-ink", menu.anchor ? "bg-hover text-ink" : "text-ink-2")}
          >
            <Icon name="more" size={16} />
          </button>
          {menu.anchor && <Menu items={items} anchor={menu.anchor} onClose={menu.close} align="right" width={240} />}
        </div>
      </div>
      <div className="mx-3 min-h-0 flex-1 overflow-hidden rounded-card bg-surface shadow-card sm:mx-6">
        {shown === "year" ? (
          <Year anchor={anchor} first={first} weekend={weekend} entries={entries} now={now} onPickMonth={(d) => onMode("month", d)} />
        ) : shown === "month" ? (
          <Month
            anchor={anchor}
            first={first}
            weekend={weekend}
            entries={entries}
            now={now}
            style={monthStyle}
            narrow={phone}
            lunar={lunar}
            onOpen={onOpen}
            onTick={tick}
            onPickDay={(d) => onMode("day", d)}
            onShowDay={setFold}
            drag={dragging}
            onDrag={onDrag}
          />
        ) : (
          <Axis
            key={`${shown}:${axisDays[0]}`}
            days={axisDays}
            entries={entries}
            now={now}
            weekend={weekend}
            lunar={lunar}
            wide={!phone}
            selectedId={selectedId}
            onOpen={onOpen}
            onTick={tick}
            onAdd={onAdd}
            onPickDay={(d) => onMode("day", d)}
            drag={dragging}
            onDrag={onDrag}
            planRef={plan}
          />
        )}
      </div>
      <div className="flex h-11 shrink-0 items-center gap-1.5 px-4 text-label text-ink-3 sm:px-7">
        {undated > 0 && (
          <>
            <span>{t("todos.calendar_undated", { count: undated })}</span>
            <span aria-hidden>·</span>
            <button type="button" data-testid="todo-calendar-undated" onClick={onShowList} className="text-accent-ink hover:underline">
              {t("todos.calendar_see_list")}
            </button>
          </>
        )}
      </div>
      {fold && folded.length > 0 && (
        <FoldPopover anchor={fold.anchor} title={fold.title} entries={folded} onOpen={onOpen} onTick={tick} onOpenDay={() => onMode("day", fold.day)} onClose={() => setFold(null)} />
      )}
    </div>
  );
}
