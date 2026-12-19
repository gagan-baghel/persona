/**
 * Pure TypeScript calendar DayCard state transitions, month style constants,
 * read-only system event filtering, and 15-minute drag snap haptics detector.
 * Zero ArkUI imports so host `node --test` suites can import directly.
 */

export type TodoCalendarMonthStyle = 'stacked' | 'compact' | 'list';
export const TODO_CALENDAR_MONTH_STYLES: readonly TodoCalendarMonthStyle[] = ['stacked', 'compact', 'list'];

export interface CalendarSystemEvent {
  readonly id: string;
  readonly title: string;
  readonly startMs: number;
  readonly endMs: number;
  readonly allDay: boolean;
  readonly calendarName: string;
  readonly isEvent: true;
}

export interface DayCardState {
  readonly open: boolean;
  readonly dayMs: number;
  readonly focusedItemId: string;
  readonly detailTodoId: string;
  readonly expandedEventId: string;
  readonly quickAddOpen: boolean;
  readonly quickAddTitle: string;
  readonly quickAddAllDay: boolean;
}

export function initialDayCardState(): DayCardState {
  return {
    open: false,
    dayMs: 0,
    focusedItemId: '',
    detailTodoId: '',
    expandedEventId: '',
    quickAddOpen: false,
    quickAddTitle: '',
    quickAddAllDay: true
  };
}

export function isValidCalendarMonthStyle(style: string): boolean {
  return style === 'stacked' || style === 'compact' || style === 'list';
}

export function dayStartMs(timestampMs: number): number {
  const date = new Date(timestampMs);
  date.setHours(0, 0, 0, 0);
  return date.getTime();
}

export function formatIsoDayKey(timestampMs: number): string {
  const date = new Date(timestampMs);
  return (
    String(date.getFullYear()) +
    '-' +
    String(date.getMonth() + 1).padStart(2, '0') +
    '-' +
    String(date.getDate()).padStart(2, '0')
  );
}

/**
 * Tapping a month day opens the DayCard sheet; tapping another day while open
 * updates the active day in place without close/reopen flicker and clears stale
 * inline detail/quick-add substate.
 */
export function openOrSwitchDayCard(
  prev: DayCardState,
  dayMs: number,
  focusId: string = ''
): DayCardState {
  const normalized = dayStartMs(dayMs);
  const sameDay = prev.open && formatIsoDayKey(prev.dayMs) === formatIsoDayKey(normalized);
  return {
    open: true,
    dayMs: normalized,
    focusedItemId: focusId || (sameDay ? prev.focusedItemId : ''),
    detailTodoId: '',
    expandedEventId: '',
    quickAddOpen: false,
    quickAddTitle: '',
    quickAddAllDay: true
  };
}

export function closeDayCard(prev: DayCardState): DayCardState {
  return {
    open: false,
    dayMs: prev.dayMs,
    focusedItemId: '',
    detailTodoId: '',
    expandedEventId: '',
    quickAddOpen: false,
    quickAddTitle: '',
    quickAddAllDay: true
  };
}

export function openDayCardTodoDetail(prev: DayCardState, todoId: string): DayCardState {
  return {
    open: prev.open,
    dayMs: prev.dayMs,
    focusedItemId: todoId,
    detailTodoId: todoId,
    expandedEventId: '',
    quickAddOpen: false,
    quickAddTitle: prev.quickAddTitle,
    quickAddAllDay: prev.quickAddAllDay
  };
}

export function popDayCardTodoDetail(prev: DayCardState): DayCardState {
  return {
    open: prev.open,
    dayMs: prev.dayMs,
    focusedItemId: prev.focusedItemId,
    detailTodoId: '',
    expandedEventId: '',
    quickAddOpen: prev.quickAddOpen,
    quickAddTitle: prev.quickAddTitle,
    quickAddAllDay: prev.quickAddAllDay
  };
}

export function openAgentClosingDayCard(prev: DayCardState): DayCardState {
  return closeDayCard(prev);
}

export function calendarEventsForDay(
  events: readonly CalendarSystemEvent[],
  dayMs: number
): CalendarSystemEvent[] {
  const start = dayStartMs(dayMs);
  const nextDay = new Date(start);
  nextDay.setDate(nextDay.getDate() + 1);
  const end = nextDay.getTime();
  const matched: CalendarSystemEvent[] = [];
  for (const ev of events) {
    if (!Number.isFinite(ev.startMs)) continue;
    const evEnd = Number.isFinite(ev.endMs) && ev.endMs > ev.startMs ? ev.endMs : ev.startMs + 1;
    if (ev.startMs < end && evEnd > start) matched.push(ev);
  }
  matched.sort((a: CalendarSystemEvent, b: CalendarSystemEvent) => {
    if (a.allDay !== b.allDay) return a.allDay ? -1 : 1;
    if (a.startMs !== b.startMs) return a.startMs - b.startMs;
    return a.title.localeCompare(b.title);
  });
  return matched;
}

export interface CalendarDateRange {
  readonly startMs: number;
  readonly endMs: number;
}

export function calendarMonthDateRange(anchorMs: number, weekStart: number = 1): CalendarDateRange {
  const base = new Date(anchorMs);
  base.setHours(0, 0, 0, 0);
  base.setDate(1);
  const normStart = ((Math.trunc(weekStart) % 7) + 7) % 7;
  const lead = (base.getDay() - normStart + 7) % 7;
  base.setDate(base.getDate() - lead);
  const startMs = base.getTime();
  const end = new Date(startMs);
  end.setDate(end.getDate() + 42);
  return { startMs, endMs: end.getTime() };
}

/**
 * Returns `true` when calendar drag snapping lands on a new day cell or a new
 * 15-minute slot boundary so the UI can emit a single crisp `Haptics.tick()`.
 */
export function didCalendarLandingSnapChange(
  prevDay: number | undefined,
  prevMinute: number | undefined,
  nextDay: number | undefined,
  nextMinute: number | undefined
): boolean {
  if (nextDay === undefined || !Number.isFinite(nextDay)) return false;
  if (prevDay === undefined) return true;
  if (prevDay !== nextDay) return true;
  return prevMinute !== nextMinute;
}
