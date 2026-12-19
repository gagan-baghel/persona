// The to-dos' calendar's month and year (#2029; #18857's look, after Apple's Calendar; docs/assistant/todos.md
// "Calendar"). The month: the weeks it touches, a day's figure top right (today's in a red disc, the weekend's quieter,
// other months' faded) with the Chinese calendar's day beside it in Simplified Chinese; Stacked, up to three to-dos a
// day as one line each (two and "N more to-dos" past that, which lists the day: #27121), or Compact, a few dots. The year: its twelve months, a dot under
// each day with an open to-do; a month opens it.
import { formatDate } from "../i18n";
import { lunarDay } from "../lib/calendar-lunar";
import { calendarDays, entriesOn, fitDay, openDays, sameDay, startOfDay, weekdayNames, yearMonths, type CalendarDrop, type CalendarEntry } from "../lib/todo-calendar";
import { cx } from "../ui/atoms";
import { EntryLine, MorePill, dotColor, formatMonthDay, type DragStart, type TickEntry } from "./TodoCalendarParts";

/** Lines a day of the month shows: its to-dos, or one fewer and "N more to-dos". */
export const MONTH_LINES = 3;
/** Dots a day of the Compact month shows at most. */
const MONTH_DOTS = 4;

/** Today's figure: white in the danger fill's red disc (5.8:1 in light and dark; theme-contrast.test.ts's pair for the
 *  danger button), as the system Calendar draws it. */
export const TODAY = "bg-danger-fill font-semibold text-white";

/** How the month draws a day's to-dos, kept per device. */
export type MonthStyle = "stacked" | "compact";

/** A to-do being dragged and where it would land (TodoCalendar's useDrag). */
export interface MonthDrag {
  entry: CalendarEntry;
  drop?: CalendarDrop;
}

/** A day's figure: today's red disc, the weekend's quieter, another month's faded; the first of a month names it. */
export function DayFigure({ day, now, weekend, faded, lunar, named }: { day: number; now: number; weekend: boolean; faded?: boolean; lunar?: boolean; named?: boolean }) {
  const isToday = sameDay(day, now);
  const date = new Date(day);
  const lunarText = lunar ? lunarDay(day) : undefined;
  return (
    <>
      {lunarText && <span className={cx("min-w-0 truncate text-submeta", isToday ? "text-red" : "text-ink-3", faded && "opacity-50")}>{lunarText}</span>}
      <span
        className={cx(
          "inline-flex h-6 min-w-6 shrink-0 items-center justify-center rounded-full px-1 text-label tabular-nums",
          isToday ? TODAY : weekend ? "text-ink-3" : "text-ink",
          faded && "opacity-50",
        )}
        data-today={isToday || undefined}
      >
        {named && date.getDate() === 1 && !isToday ? formatMonthDay(day) : date.getDate()}
      </span>
    </>
  );
}

export function Month({
  anchor,
  first,
  weekend,
  entries,
  now,
  style,
  narrow,
  lunar,
  onOpen,
  onTick,
  onPickDay,
  onShowDay,
  drag,
  onDrag,
}: {
  anchor: number;
  first: number;
  weekend: readonly number[];
  entries: CalendarEntry[];
  now: number;
  style: MonthStyle;
  /** A phone's month: no times, the weekdays' narrow names. */
  narrow: boolean;
  lunar: boolean;
  onOpen: (id: string) => void;
  onTick?: TickEntry;
  onPickDay: (day: number) => void;
  /** Lists a day's to-dos under its "N more to-dos" (`anchor`). */
  onShowDay: (show: { anchor: HTMLElement; title: string; ids: string[]; day: number }) => void;
  drag: MonthDrag | null;
  onDrag?: DragStart;
}) {
  const days = calendarDays("month", anchor, first);
  const month = new Date(anchor).getMonth();
  const names = weekdayNames(first, narrow);
  const compact = style === "compact";
  const isWeekend = (d: number) => weekend.includes(new Date(d).getDay());
  return (
    <div className="flex h-full flex-col" data-testid="todo-calendar-month" data-style={style}>
      <div className="grid shrink-0 grid-cols-7 border-b border-line">
        {names.map((n, i) => (
          <span key={i} className={cx("px-2.5 py-2 text-label", isWeekend(days[i]) ? "text-ink-3" : "text-ink-2", compact ? "text-center" : "text-right")}>
            {n}
          </span>
        ))}
      </div>
      <div className="grid min-h-0 flex-1 grid-cols-7" style={{ gridTemplateRows: `repeat(${days.length / 7}, minmax(0, 1fr))` }}>
        {days.map((d, i) => {
          const inMonth = new Date(d).getMonth() === month;
          const mine = entriesOn(d, entries);
          const fit = fitDay(mine, MONTH_LINES);
          const target = drag?.drop && sameDay(drag.drop.day, d);
          const dayLabel = formatMonthDay(d);
          return (
            <div
              key={d}
              role="button"
              tabIndex={0}
              aria-label={mine.length ? `${dayLabel}, ${mine.map((e) => e.title).join(", ")}` : dayLabel}
              data-testid="todo-calendar-month-day"
              data-drop="month"
              data-day={d}
              onClick={() => onPickDay(d)}
              onKeyDown={(ev) => {
                if (ev.target !== ev.currentTarget || (ev.key !== "Enter" && ev.key !== " ")) return;
                ev.preventDefault();
                onPickDay(d);
              }}
              className={cx(
                "flex min-h-0 min-w-0 cursor-pointer flex-col gap-px overflow-hidden p-1 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent",
                i >= 7 && "border-t border-line",
                i % 7 > 0 && "border-l border-line",
                isWeekend(d) && "bg-inset",
                target ? "bg-accent/10" : "hover:bg-hover",
              )}
            >
              <span className={cx("mb-0.5 flex min-w-0 items-center gap-1", compact ? "justify-center" : "justify-end")}>
                <DayFigure day={d} now={now} weekend={isWeekend(d)} faded={!inMonth} lunar={lunar && !narrow} named={!narrow} />
              </span>
              {target && drag.drop && <EntryLine e={{ ...drag.entry, start: drag.drop.at ?? drag.drop.day }} onOpen={() => {}} time={!narrow} ghost />}
              {compact ? (
                mine.length > 0 && (
                  <span aria-hidden className="flex justify-center gap-1 pt-0.5">
                    {mine.slice(0, MONTH_DOTS).map((e) => (
                      <span key={e.id} className={cx("size-1.5 rounded-full", dotColor(e), e.done && "opacity-50")} />
                    ))}
                  </span>
                )
              ) : (
                <>
                  {fit.shown.map((e) => (
                    <EntryLine key={e.id} e={e} onOpen={onOpen} onTick={onTick} time={!narrow} onDrag={onDrag} moving={drag?.entry.id === e.id} />
                  ))}
                  {fit.more > 0 && (
                    <span className="flex min-w-0 px-0.5 pt-px">
                      <MorePill hidden={mine.slice(fit.shown.length)} narrow={narrow} onShow={(el) => onShowDay({ anchor: el, title: dayLabel, ids: mine.map((e) => e.id), day: d })} />
                    </span>
                  )}
                </>
              )}
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** The year: its months three or four across, this month's name and today in red, a dot under each day with an open
 * to-do. A month opens it. */
export function Year({ anchor, first, weekend, entries, now, onPickMonth }: { anchor: number; first: number; weekend: readonly number[]; entries: CalendarEntry[]; now: number; onPickMonth: (day: number) => void }) {
  const open = openDays(entries);
  const names = weekdayNames(first, true);
  return (
    <div className="h-full overflow-y-auto p-3 sm:p-4" data-testid="todo-calendar-year">
      <div className="grid grid-cols-3 gap-2 lg:grid-cols-4">
        {yearMonths(anchor).map((m) => {
          const date = new Date(m);
          const thisMonth = date.getFullYear() === new Date(now).getFullYear() && date.getMonth() === new Date(now).getMonth();
          const days = calendarDays("month", m, first);
          return (
            <button
              key={m}
              type="button"
              data-testid="todo-calendar-year-month"
              data-day={m}
              onClick={() => onPickMonth(thisMonth ? startOfDay(now) : m)}
              className="flex min-w-0 flex-col gap-1 rounded-control p-2 text-left hover:bg-hover focus-visible:outline-2 focus-visible:outline-accent"
            >
              <span className={cx("px-0.5 text-card-title font-semibold", thisMonth ? "text-red" : "text-ink")}>{formatDate(m, { month: "short" })}</span>
              <span aria-hidden className="grid grid-cols-7 text-center text-submeta tabular-nums">
                {names.map((n, i) => (
                  <span key={i} className="pb-0.5 text-ink-3">
                    {n}
                  </span>
                ))}
                {days.map((d) => {
                  if (new Date(d).getMonth() !== date.getMonth()) return <span key={d} />;
                  const isToday = sameDay(d, now);
                  return (
                    <span key={d} className="flex flex-col items-center" data-open={open.has(d) || undefined}>
                      <span className={cx("inline-flex size-5 items-center justify-center rounded-full", isToday ? TODAY : weekend.includes(new Date(d).getDay()) ? "text-ink-3" : "text-ink")} data-today={isToday || undefined}>
                        {new Date(d).getDate()}
                      </span>
                      <span className={cx("mb-0.5 size-1 rounded-full", open.has(d) ? "bg-ink-3" : "bg-transparent")} />
                    </span>
                  );
                })}
              </span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
