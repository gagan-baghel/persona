import SwiftUI

/// How the month draws its days (#18857, the system Calendar's month styles), kept per device: each day's to-dos as
/// lines (stacked), as dots (compact), or as dots over the picked day's list (list).
enum TodoCalendarMonthStyle: String, CaseIterable {
    case stacked, compact, list

    var label: String {
        switch self {
        case .stacked: String(localized: "Stacked [To-dos Calendar]")
        case .compact: String(localized: "Compact [To-dos Calendar]")
        case .list: String(localized: "List")
        }
    }
}

/// The months (#18857, as the system Calendar's): one under another, scrolled up and down, each with its name over
/// its own days (none of the months around drawn faded); the weekend's figures quieter, today in a red disc, the
/// Chinese calendar's day under each in Simplified Chinese. A day's to-dos are lines (each a tick ring and its title,
/// how many more under them) or dots; in the list style the picked day's to-dos are listed under the months, ticked or
/// opened there. A day opens its day level on a tap, or is picked in the list style; on a phone, Stacked and Compact,
/// it opens the day's card (#21698), the day marked while it is open. A to-do's line is moved to another day by dragging
/// it (#2045).
struct TodoCalendarMonth: View {
    /// The month opened on, and in the list style the picked day.
    var anchor: Date
    var entries: [CalendarEntry]
    var wide: Bool
    var style: TodoCalendarMonthStyle
    /// Changed by Today: back to this month.
    var refocus = 0
    var open: (CalendarEntry) -> Void
    /// A day tapped: its day level, zooming out of the place tapped (a fraction of the months' frame), or in the list
    /// style the day picked.
    var pickDay: (Date, UnitPoint) -> Void
    /// The month in sight changed (the level above's Back names its year).
    var shown: (Date) -> Void
    var tick: ((CalendarEntry) -> Void)? = nil
    /// Moving a to-do to another day (#2045); nil: nothing is dragged (the Mac).
    var moves: CalendarMoves? = nil
    /// The day whose card is open (#21698): marked as the list style marks its picked day.
    var picked: Date? = nil
    /// A phone's line tapped in a day (#21698): the day's card, that line marked in it. Nil: the line is part of its day.
    var pickLine: ((Date, CalendarEntry) -> Void)? = nil
    /// The card's top in the window while it is half the screen high (#21698): the picked week is kept above it.
    var cover: CGFloat? = nil

    @Environment(\.displayScale) private var displayScale
    private let calendar = TodoCalendar.userCalendar
    private var pixel: CGFloat { 1 / displayScale }
    /// The months listed: around the one opened on, fixed for the view's life so the list never moves under the finger.
    @State private var middle: Date?
    @State private var scroll = ScrollPosition(idType: Date.self)
    /// The months have come to the one opened on: from then on, the month in sight is told.
    @State private var settled = false
    /// A to-do being dragged, and the months' geometry that says which day it is over (not observed: it changes with
    /// every frame of a scroll).
    @State private var dragging: CalendarDragging?
    @State private var drops = MonthDropHolder()
    /// An iPad's day listed from its "N more to-dos" (#27122), and the to-do tapped in that list: opened once it closes.
    @State private var dayListed: Date?
    @State private var dayListOpens: CalendarEntry?
    private static let space = "todo.calendar.month"
    private static let content = "todo.calendar.monthContent"

    /// A week's height, taller with the text (#18857).
    @ScaledMetric(relativeTo: .caption) private var stackedCell = Theme.CalendarGrid.monthCell
    @ScaledMetric(relativeTo: .caption) private var compactCell = Theme.CalendarGrid.monthCellCompact
    @Environment(\.dynamicTypeSize) private var typeSize
    /// The style drawn: Stacked's lines give way to dots once the text is too large for them in a day (#18857).
    private var drawn: TodoCalendarMonthStyle { style == .stacked && typeSize >= .xxLarge ? .compact : style }
    private var cell: CGFloat { drawn == .stacked ? stackedCell : compactCell }

    private func monthStart(_ date: Date) -> Date { calendar.dateInterval(of: .month, for: date)?.start ?? date }

    private var months: [Date] {
        let base = middle ?? monthStart(anchor)
        let span = Theme.CalendarGrid.monthSpan
        return (-span...span).compactMap { calendar.date(byAdding: .month, value: $0, to: base) }
    }

    var body: some View {
        VStack(spacing: Theme.Space.flush) {
            weekdays
            ScrollViewReader { proxy in
                ScrollView(.vertical) {
                    LazyVStack(alignment: .leading, spacing: Theme.Space.flush) {
                        ForEach(months, id: \.self) { month in
                            block(month)
                                .id(month)
                        }
                    }
                    .scrollTargetLayout()
                    .coordinateSpace(.named(Self.content))
                }
                .scrollIndicators(.hidden)
                .scrollPosition($scroll, anchor: .top)
                .scrollDisabled(dragging != nil)
                .onScrollGeometryChange(for: CGFloat.self) { $0.contentOffset.y + $0.contentInsets.top } action: { _, y in
                    drops.map.scrolled = y
                }
                .onScrollGeometryChange(for: CGFloat.self) { $0.contentSize.height } action: { _, h in drops.map.content = h }
                .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(Self.space)) } action: { drops.map.viewport = $0 }
                .onScrollTargetVisibilityChange(idType: Date.self, threshold: 0.4) { visible in
                    // the first months seen are the list's top, before it has come to the one opened on
                    if !settled {
                        guard visible.contains(monthStart(anchor)) else { return }
                        settled = true
                    }
                    if let first = visible.first { shown(first) }
                }
                .accessibilityIdentifier("todo.calendar.months")
                // to the month opened on; the list style then brings the picked day's week to the middle of what is
                // left above its list (the month is laid out first: its weeks are not there before)
                .task {
                    if middle == nil { middle = monthStart(anchor) }
                    scroll.scrollTo(id: monthStart(anchor), anchor: .top)
                    guard style == .list else { return }
                    try? await Task.sleep(for: .milliseconds(150))
                    proxy.scrollTo(weekID(anchor), anchor: .center)
                }
                .onChange(of: refocus) {
                    withAnimation(Theme.Motion.layout) {
                        if style == .list { proxy.scrollTo(weekID(.now), anchor: .center) } else { scroll.scrollTo(id: monthStart(.now), anchor: .top) }
                    }
                }
            }
            if style == .list {
                dayList
                    .frame(maxHeight: .infinity)
            }
        }
        .coordinateSpace(.named(Self.space))
        .onGeometryChange(for: CGSize.self) { $0.size } action: { drops.size = $0 }
        .onGeometryChange(for: CGFloat.self) { $0.frame(in: .global).minY } action: { drops.top = $0 } // perf-ok: only y, kept unobserved (MonthDropHolder), read when a card's day is picked
        // a day picked under the card, or the card come up over it: its week above the card (#21698)
        .onChange(of: Reveal(day: picked, cover: cover)) { revealPicked() }
        // another month asked for from outside (an iPad's previous / next, a day picked in another month): to it,
        // the list centred on it again when it lies past the months listed
        .onChange(of: monthStart(anchor)) { _, month in
            if !months.contains(month) { middle = month }
            withAnimation(Theme.Motion.layout) { scroll.scrollTo(id: month, anchor: .top) }
        }
        // a tick at each new day it would land on
        .onChange(of: landing) { old, new in if old != nil, new != nil { Haptics.selection() } }
        .task(id: autoscroll) { await scrollWhileHeld(autoscroll) }
    }

    /// A week row's id: its month's and its first day's (a week across two months is a row of each), apart from the
    /// months' own ids.
    private func weekID(_ day: Date) -> String {
        let month = Int(monthStart(day).timeIntervalSinceReferenceDate)
        let week = Int(TodoCalendar.startOfWeek(day, calendar: calendar).timeIntervalSinceReferenceDate)
        return "week-\(month)-\(week)"
    }

    // MARK: The weekdays and a month

    private var weekdays: some View {
        let names = TodoCalendar.weekdaySymbols(calendar: calendar, narrow: !wide)
        return HStack(spacing: Theme.Space.flush) {
            ForEach(names.indices, id: \.self) { i in
                Text(names[i])
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: wide ? .leading : .center)
                    .padding(.leading, wide ? Theme.Space.s : Theme.Space.flush)
            }
        }
        .padding(.bottom, Theme.Space.xs)
        .accessibilityHidden(true)
    }

    private func block(_ month: Date) -> some View {
        let grid = TodoCalendar.monthGrid(month, calendar: calendar)
        let rows = (grid.lead + grid.days.count + 6) / 7
        let sameYear = calendar.isDate(month, equalTo: anchor, toGranularity: .year)
        return VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Text(month.formatted(sameYear ? .dateTime.month(.wide) : .dateTime.year().month(.wide)))
                .font(Theme.Font.title)
                .padding(.horizontal, Theme.Space.page)
                .padding(.top, Theme.Space.m)
                .padding(.bottom, Theme.Space.xs)
                .accessibilityAddTraits(.isHeader)
            VStack(spacing: Theme.Space.flush) {
                ForEach(0..<rows, id: \.self) { r in
                    HStack(spacing: Theme.Space.flush) {
                        ForEach(0..<7, id: \.self) { c in
                            let i = r * 7 + c - grid.lead
                            if grid.days.indices.contains(i) {
                                dayCell(grid.days[i])
                            } else {
                                Color.clear
                            }
                        }
                    }
                    .frame(height: cell)
                    .overlay(alignment: .top) {
                        Rectangle().fill(Theme.CalendarGrid.line).frame(height: pixel)
                    }
                    .id(weekID(grid.days[max(0, r * 7 - grid.lead)]))
                }
            }
            .onGeometryChange(for: CGRect.self) { $0.frame(in: .named(Self.content)) } action: { frame in
                drops.map.blocks[month] = MonthDropMap.Block(grid: frame, lead: grid.lead, days: grid.days, cell: cell)
            }
        }
        .onDisappear { drops.map.blocks[month] = nil }
    }

    // MARK: A day

    private func dayCell(_ day: Date) -> some View {
        let listed = style == .list ? calendar.isDate(day, inSameDayAs: anchor) : picked.map { calendar.isDate($0, inSameDayAs: day) } == true
        // where a dragged to-do would land, first in its day, which then shows a line fewer
        let ghost = landed.flatMap { calendar.isDate($0.start, inSameDayAs: day) ? $0 : nil }
        let mine = TodoCalendar.on(day, entries, calendar: calendar)
        let lines = Theme.CalendarGrid.monthLines - (ghost == nil ? 0 : 1)
        let fit = TodoCalendar.fit(mine, lines: lines)
        return VStack(alignment: wide ? .leading : .center, spacing: Theme.Space.xxs) {
            // today in its red disc; in the list style the picked day in its own (today's then red figures)
            CalendarDayFigure(day: day, picked: listed || (style != .list && calendar.isDateInToday(day)), size: Theme.Size.wellS)
                .frame(maxWidth: .infinity, alignment: wide ? .leading : .center)
            if drawn == .stacked {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    if let ghost {
                        CalendarMonthLine(entry: ghost, showsTime: wide)
                            .calendarLanding()
                    }
                    ForEach(fit.shown) { e in
                        if e.isEvent {
                            // shown, never moved: a button on an iPad, on a phone its day's card with it marked
                            if wide {
                                Button { open(e) } label: { CalendarMonthLine(entry: e, showsTime: wide) }
                                    .buttonStyle(.plain)
                            } else if let pickLine {
                                CalendarMonthLine(entry: e, showsTime: wide)
                                    .contentShape(.rect)
                                    .onTapGesture { pickLine(day, e) }
                            } else {
                                CalendarMonthLine(entry: e, showsTime: wide)
                            }
                        } else {
                            carried(CalendarMonthLine(entry: e, showsTime: wide), e, on: day)
                        }
                    }
                    if fit.more > 0 {
                        morePill(day, mine, shown: fit.shown.count, more: fit.more)
                    }
                }
            } else {
                CalendarDots(entries: mine.filter { !$0.done })
            }
        }
        .padding(.horizontal, Theme.Space.xxs)
        .padding(.top, Theme.Space.xs)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(ghost != nil ? Theme.accent.opacity(Theme.CalendarGrid.tint) : .clear)
        .contentShape(.rect)
        .onTapGesture(coordinateSpace: .named(Self.space)) { p in
            let size = drops.size
            pickDay(day, size.width > 0 && size.height > 0 ? UnitPoint(x: p.x / size.width, y: p.y / size.height) : .center)
        }
        .modifier(MonthDayAccess(wide: wide && drawn == .stacked, label: day.formatted(date: .complete, time: .omitted),
                                 count: mine.filter { !$0.done && !$0.isEvent }.count, events: mine.filter(\.isEvent).count))
        .accessibilityAddTraits(listed ? .isSelected : [])
        .accessibilityIdentifier("todo.calendar.monthDay")
    }

    // MARK: More than a day shows (#27122)

    /// How many more to-dos a day has than it shows, the pill the axis has ("+N" on a phone, red while one it hides is
    /// overdue). On a phone part of its day, whose tap opens the day's card with them all; on an iPad a button that lists
    /// the day in a popover, Show Day at its foot (the web's #27121).
    @ViewBuilder private func morePill(_ day: Date, _ mine: [CalendarEntry], shown: Int, more: Int) -> some View {
        let overdue = mine.dropFirst(shown).contains { $0.overdue && !$0.done }
        if wide {
            let listed = Binding(get: { dayListed.map { calendar.isDate($0, inSameDayAs: day) } == true },
                                 set: { if !$0, dayListed.map({ calendar.isDate($0, inSameDayAs: day) }) == true { dayListed = nil } })
            CalendarMorePill(count: more, overdue: overdue) { dayListed = day }
                .popover(isPresented: listed) {
                    dayPopover(day, mine)
                        .presentationCompactAdaptation(.popover)
                }
        } else {
            CalendarMorePill(count: more, overdue: overdue, narrow: true)
        }
    }

    /// An iPad's day listed from its pill: its to-dos as the phone's card orders them (what is still to do first, #26076),
    /// each ticked or opened here, and Show Day, which opens its day level.
    private func dayPopover(_ day: Date, _ mine: [CalendarEntry]) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Text(day.formatted(.dateTime.month().day().weekday(.abbreviated)))
                .font(Theme.Font.bodyStrong)
                .padding(.horizontal, Theme.Space.l)
                .padding(.top, Theme.Space.m)
                .accessibilityAddTraits(.isHeader)
            ScrollView(.vertical) {
                CalendarStackList(entries: mine.sorted(by: TodoCalendar.cardOrder), tick: tick) { e in
                    // opened once the popover is gone: a page pushed while it closes can be dropped
                    dayListOpens = e
                    dayListed = nil
                }
            }
            .scrollIndicators(.hidden)
            .scrollBounceBehavior(.basedOnSize)
            Button {
                dayListed = nil
                pickDay(day, .center)
            } label: {
                HStack(spacing: Theme.Space.xxs) {
                    Text("Show Day [To-dos Calendar]")
                    ThemedIcon(Theme.Icon.disclosure)
                        .imageScale(.small)
                }
                .font(Theme.Font.captionStrong)
                .foregroundStyle(Theme.accent)
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Theme.Space.l)
                .padding(.vertical, Theme.Space.s)
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("todo.calendar.showDay")
        }
        .frame(minWidth: Theme.CalendarGrid.wide / 2, alignment: .leading)
        .onDisappear {
            guard let e = dayListOpens else { return }
            dayListOpens = nil
            open(e)
        }
    }

    // MARK: The day's card (#21698)

    /// What the picked week is kept in sight for: the day, and whether the card's top is known.
    private struct Reveal: Equatable {
        var day: Date?
        var cover: CGFloat?
    }

    /// Scrolls the picked day's week into the part of the months above the card, in its middle, when the card covers
    /// it; nothing when the card leaves no room for a week (dragged up) or the week is in sight.
    private func revealPicked() {
        guard let picked, let cover, let block = drops.map.blocks[monthStart(picked)], block.cell > 0,
              let i = block.days.firstIndex(where: { calendar.isDate($0, inSameDayAs: picked) }) else { return }
        let map = drops.map
        let week = block.grid.minY + CGFloat((i + block.lead) / 7) * block.cell
        // the part in sight above the card, in the content's coordinates
        let seen = min(map.viewport.height, cover - drops.top - map.viewport.minY)
        guard seen > block.cell * 1.5 else { return }
        if week >= map.scrolled, week + block.cell <= map.scrolled + seen { return }
        let y = min(max(week - (seen - block.cell) / 2, 0), map.scrollRange)
        withAnimation(Theme.Motion.layout) { scroll.scrollTo(y: y) }
    }

    // MARK: The list style's day

    private var dayList: some View {
        let mine = TodoCalendar.on(anchor, entries, calendar: calendar)
        return VStack(alignment: .leading, spacing: Theme.Space.flush) {
            Rectangle().fill(Theme.CalendarGrid.lineStrong).frame(height: pixel)
            CalendarDateLine(day: anchor)
                .padding(.top, Theme.Space.s)
            ScrollView(.vertical) {
                if mine.isEmpty {
                    Text("Nothing due this day [To-dos Calendar]")
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity)
                        .padding(.top, Theme.Space.l)
                } else {
                    CalendarStackList(entries: mine, tick: tick, open: open)
                }
            }
            .scrollIndicators(.hidden)
        }
        .accessibilityIdentifier("todo.calendar.dayList")
    }

    // MARK: Moving a to-do (#2045)

    /// The day the dragged to-do would land on, at its time there: nowhere until it has moved.
    private var landing: CalendarDrop? {
        guard let d = dragging, d.moved, let day = drops.map.day(d.point) else { return nil }
        return TodoCalendar.dropOnDay(d.entry, day: day, calendar: calendar)
    }

    private var landed: CalendarEntry? {
        guard let d = dragging, let landing else { return nil }
        return TodoCalendar.landed(d.entry, at: landing, calendar: calendar, now: .now)
    }

    private var autoscroll: Int {
        dragging.map { drops.map.autoscroll($0.point, edge: Theme.Size.tapTarget) } ?? 0
    }

    /// Scrolls the months a step each frame while the dragged to-do is held near the top or bottom `way` (-1 up, 1 down).
    private func scrollWhileHeld(_ way: Int) async {
        guard way != 0 else { return }
        while !Task.isCancelled {
            let y = min(max(drops.map.scrolled + CGFloat(way) * Theme.CalendarGrid.autoscrollStep, 0), drops.map.scrollRange)
            if y != drops.map.scrolled { scroll.scrollTo(y: y) }
            try? await Task.sleep(for: .milliseconds(16))
        }
    }

    /// A to-do's line, picked up and carried on the months: a button that opens it on an iPad (`wide`), on a phone one
    /// that opens its day's card with it marked (#21698), else part of its day, which opens on a tap.
    private func carried(_ content: some View, _ e: CalendarEntry, on day: Date) -> some View {
        content.calendarDraggable(e, in: Self.space, moves: moves, lifted: dragging?.entry.id == e.id,
                                  open: wide ? { open(e) } : pickLine.map { pick in { pick(day, e) } }, accessible: wide,
                                  began: { p, grab in
                                      dragging = CalendarDragging(entry: e, point: p, grab: grab)
                                      moves?.carrying(true)
                                      Haptics.tap()
                                      #if DEBUG
                                      CalendarDragTrace.shared.note("began month \(CalendarDragTrace.point(p)) viewport \(CalendarDragTrace.rect(drops.map.viewport)) scrolled \(Int(drops.map.scrolled))") // i18n-ignore: DEBUG trace
                                      #endif
                                  },
                                  moved: { p in
                                      dragging?.point = p
                                      dragging?.moved = true
                                  },
                                  ended: { dropped in
                                      guard let d = dragging else { return }
                                      let drop = dropped ? landing : nil
                                      #if DEBUG
                                      CalendarDragTrace.shared.note("ended month \(dropped ? "let go" : "cancelled") moved \(d.moved) at \(CalendarDragTrace.point(d.point)) drop \(drop.map { "\($0)" } ?? "none")") // i18n-ignore: DEBUG trace
                                      #endif
                                      dragging = nil
                                      moves?.carrying(false)
                                      if let drop { moves?.drop(d.entry, drop) }
                                  })
    }
}

/// A to-do in a day of the month (#18857): its tick ring (red once overdue, filled once done) and its title, on an
/// iPad its time first; no ground, so a day's lines read as a list.
struct CalendarMonthLine: View {
    var entry: CalendarEntry
    var showsTime = false

    var body: some View {
        HStack(spacing: Theme.Space.xxs) {
            if entry.isEvent {
                // an event (#18857) is shown, not ticked: its calendar's color where a to-do's ring would be
                CalendarEventMark(entry: entry, small: true)
            } else {
                ThemedIcon(entry.done ? Theme.Icon.successFilled : Theme.Icon.unchecked)
                    .font(Theme.Font.label)
                    .foregroundStyle(entry.done ? AnyShapeStyle(Theme.accent)
                                     : entry.overdue ? AnyShapeStyle(Theme.danger) : AnyShapeStyle(.secondary))
            }
            if showsTime && !entry.allDay {
                Text(entry.start.formatted(date: .omitted, time: .shortened))
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .fixedSize()
            }
            Text(entry.title)
                .foregroundStyle(entry.done ? Color.secondary : Color.primary)
                .strikethrough(entry.done)
        }
        .font(Theme.Font.label)
        .lineLimit(1)
        .frame(maxWidth: .infinity, alignment: .leading)
        .opacity(CalendarEntryLook(entry: entry).fade)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(CalendarEntryLook(entry: entry).spoken)
        .accessibilityIdentifier(entry.isEvent ? "todo.calendar.event" : "todo.calendar.entry")
    }
}

/// A day's open to-dos as a few dots in their colors (the month's compact and list styles, as the week's strip).
struct CalendarDots: View {
    var entries: [CalendarEntry]

    var body: some View {
        HStack(spacing: Theme.Space.xxs) {
            ForEach(entries.prefix(Theme.CalendarGrid.dots)) { e in
                Circle().fill(CalendarEntryLook(entry: e).color)
                    .frame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
            }
        }
        .frame(height: Theme.Size.dotXS)
    }
}
