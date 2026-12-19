import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { isChineseLunarLocale, lunarYearHeading } from '../core/TodoCalendarLunar';
import {
  CALENDAR_YEAR_WINDOW_RADIUS,
  CalendarMonthGrid,
  todoCalendarMonthGrid,
  todoCalendarYearRange
} from '../core/TodoCalendarMath';
import { todoCalendarDays, todoDayKey, TodoWorkspaceItem } from '../models/TodoWorkspace';
import { nativeEnvironment, NativeEnvironment } from '../platform/NativeEnvironment';

@ComponentV2
export struct TodoCalendarYearView {
  @Require @Param anchor: number;
  @Require @Param items: TodoWorkspaceItem[];
  @Require @Param clock: number;
  @Param weekStart: number = 1;
  @Param locale: string = '';
  @Param compact: boolean = false;
  @Param refocusRevision: number = 0;
  @Event onSelectMonth: (monthStartMs: number) => void = (_monthStartMs: number) => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  private scroller: ListScroller = new ListScroller();

  @Monitor('refocusRevision')
  refocusChanged(): void {
    const years = this.yearWindow;
    const currentYear = new Date(this.clock).getFullYear();
    const index = years.indexOf(currentYear);
    if (index >= 0) {
      try {
        this.scroller.scrollToIndex(index, !this.env.reduceMotion, ScrollAlign.START);
      } catch (_) {}
    }
  }

  @Computed get yearWindow(): number[] {
    return todoCalendarYearRange(this.anchor, CALENDAR_YEAR_WINDOW_RADIUS);
  }

  @Computed get dayDotKinds(): Map<string, string> {
    const map: Map<string, string> = new Map();
    const nowDate = new Date(this.clock);
    const todayKey = todoDayKey(nowDate);
    const todayStart = new Date(nowDate.getFullYear(), nowDate.getMonth(), nowDate.getDate(), 0, 0, 0, 0).getTime();
    for (let i = 0; i < this.items.length; i++) {
      const item = this.items[i];
      if (item.isDone() || !Number.isFinite(item.due)) continue;
      const dueDate = new Date(item.due);
      const key = todoDayKey(dueDate);
      const overdue = item.dueAt ? item.dueBy < this.clock : (item.due < todayStart || key < todayKey);
      const existing = map.get(key);
      if (overdue) {
        map.set(key, 'overdue');
      } else if (!existing) {
        map.set(key, 'open');
      }
    }
    return map;
  }

  @Computed get monthOpenCounts(): Map<string, number> {
    const counts: Map<string, number> = new Map();
    for (let i = 0; i < this.items.length; i++) {
      const item = this.items[i];
      if (item.isDone() || !Number.isFinite(item.due)) continue;
      const d = new Date(item.due);
      const monthKey = String(d.getFullYear()) + '-' + String(d.getMonth() + 1);
      counts.set(monthKey, (counts.get(monthKey) || 0) + 1);
    }
    return counts;
  }

  private miniMonthWidth(): string {
    return this.compact && this.env.fontScale >= 1.75 ? '50%' : '33.33%';
  }

  private yearMonths(year: number): number[] {
    return todoCalendarDays('year', new Date(year, 0, 1, 12, 0, 0, 0).getTime(), this.weekStart);
  }

  private leadSlots(count: number): number[] {
    const slots: number[] = [];
    for (let i = 0; i < count; i++) slots.push(i);
    return slots;
  }

  private monthAbbrev(monthStartMs: number): string {
    try {
      return new Date(monthStartMs).toLocaleDateString(this.locale || undefined, { month: 'short' });
    } catch (_) {
      return String(new Date(monthStartMs).getMonth() + 1);
    }
  }

  private monthAccessibility(year: number, monthIndex: number, monthStartMs: number): string {
    let monthName = '';
    try {
      monthName = new Date(monthStartMs).toLocaleDateString(this.locale || undefined, { year: 'numeric', month: 'long' });
    } catch (_) {
      monthName = String(year) + '-' + String(monthIndex + 1);
    }
    const count = this.monthOpenCounts.get(String(year) + '-' + String(monthIndex + 1)) || 0;
    return tr('phone_calendar_year_month_todos')
      .replace('{month}', monthName)
      .replace('{count}', String(count));
  }

  private monthGeometryKey(monthStartMs: number): string {
    const d = new Date(monthStartMs);
    return String(d.getFullYear()) + '-' + String(d.getMonth() + 1);
  }

  @Builder
  private miniMonth(monthStartMs: number) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: Tokens.spaceXs }) {
        Text(this.monthAbbrev(monthStartMs))
          .fontSize(Tokens.typeSize('secondary', this.compact))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(FontWeight.Bold)
          .fontColor(this.isCurrentMonth(monthStartMs) ? Colors.danger : Colors.ink)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')
          .textAlign(TextAlign.Start)
        this.miniMonthDays(todoCalendarMonthGrid(monthStartMs, this.weekStart))
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
    }
    .width(this.miniMonthWidth())
    .padding(Tokens.spaceXs)
    .borderRadius(Tokens.radiusControl)
    .backgroundColor(Color.Transparent)
    .geometryTransition(Motion.geometryId('todo.cal.month', this.monthGeometryKey(monthStartMs), this.env.reduceMotion))
    .accessibilityText(this.monthAccessibility(new Date(monthStartMs).getFullYear(), new Date(monthStartMs).getMonth(), monthStartMs))
    .onClick(() => this.onSelectMonth(monthStartMs))
    .id('todos.calendar.year.month.' + this.monthGeometryKey(monthStartMs))
  }

  @Builder
  private miniMonthDays(grid: CalendarMonthGrid) {
    Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Start }) {
      ForEach(this.leadSlots(grid.lead), (_slot: number, idx: number) => {
        Column().width('14.28%').height(19)
      }, (_slot: number, idx: number) => 'lead-' + String(grid.year) + '-' + String(grid.month) + '-' + String(idx))
      ForEach(grid.days, (dayMs: number) => {
        Column({ space: 1 }) {
          Stack() {
            if (this.isToday(dayMs)) {
              Circle().width(16).height(16).fill(Colors.danger)
            }
            Text(String(new Date(dayMs).getDate()))
              .fontSize(Tokens.cappedFontVp('label', this.env.fontScale, this.compact))
              .fontWeight(this.isToday(dayMs) ? FontWeight.Bold : FontWeight.Normal)
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(this.isToday(dayMs) ? Colors.onAction : (this.isWeekend(dayMs) ? Colors.secondary : Colors.ink))
              .maxLines(1)
          }.width(16).height(16)
          Circle()
            .width(3)
            .height(3)
            .fill(this.dotColor(dayMs))
        }
        .width('14.28%')
        .alignItems(HorizontalAlign.Center)
      }, (dayMs: number) => String(dayMs))
    }
    .width('100%')
  }

  private isCurrentMonth(monthStartMs: number): boolean {
    const target = new Date(monthStartMs);
    const now = new Date(this.clock);
    return target.getFullYear() === now.getFullYear() && target.getMonth() === now.getMonth();
  }

  private isToday(dayMs: number): boolean {
    return todoDayKey(new Date(dayMs)) === todoDayKey(new Date(this.clock));
  }

  private isWeekend(dayMs: number): boolean {
    const dayOfWeek = new Date(dayMs).getDay();
    return dayOfWeek === 0 || dayOfWeek === 6;
  }

  private dotColor(dayMs: number): ResourceColor {
    const kind = this.dayDotKinds.get(todoDayKey(new Date(dayMs)));
    if (kind === 'overdue') return Colors.danger;
    if (kind === 'open') return Colors.link;
    return Color.Transparent;
  }

  build() {
    List({ scroller: this.scroller, space: Tokens.spaceL, initialIndex: CALENDAR_YEAR_WINDOW_RADIUS }) {
      ForEach(this.yearWindow, (year: number) => {
        ListItem() {
          Column({ space: Tokens.spaceS }) {
            Column({ space: Tokens.spaceXxs }) {
              Text(String(year))
                .fontSize(Tokens.typeSize('display', this.compact))
                .minFontScale(Tokens.typeMinScale('display'))
                .maxFontScale(Tokens.typeMaxScale('display'))
                .fontWeight(FontWeight.Bold)
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(year === new Date(this.clock).getFullYear() ? Colors.danger : Colors.ink)
              if (isChineseLunarLocale(this.locale)) {
                Text(lunarYearHeading(year, this.locale))
                  .fontSize(Tokens.typeSize('caption', this.compact))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .id('todos.calendar.year.lunar.' + String(year))
              }
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Start }) {
              ForEach(this.yearMonths(year), (monthStartMs: number) => {
                this.miniMonth(monthStartMs)
              }, (monthStartMs: number) => String(monthStartMs))
            }
            .width('100%')
          }
          .width('100%')
          .alignItems(HorizontalAlign.Start)
        }
      }, (year: number) => String(year))
    }
    .cachedCount(3)
    .width('100%')
    .height('100%')
    .scrollBar(BarState.Off)
    .id('todos.calendar.year')
  }
}
