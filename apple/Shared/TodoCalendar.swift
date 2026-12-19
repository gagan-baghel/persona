import Foundation

// The to-dos' calendar (#2029, docs/assistant/todos.md "Calendar"): which entries a day, a week or a month shows, and
// where. The views draw entries, not to-dos: a to-do due at a moment or on a day is one source; the phone's calendar
// events can be another later (an entry with an end), and nothing here needs to change for it.

/// What the calendar shows: a day, a week (on a phone a few days, `TodoCalendar.compactDays`), a month or a year.
nonisolated enum TodoCalendarMode: String, CaseIterable, Sendable {
    case day, week, month, year

    /// The level above (#18857, the system Calendar's Back): a day's and a week's month, a month's year; none above a year.
    var up: TodoCalendarMode? {
        switch self {
        case .day, .week: .month
        case .month: .year
        case .year: nil
        }
    }
}

/// One thing on the calendar.
nonisolated struct CalendarEntry: Identifiable, Sendable, Equatable {
    /// Where it comes from, and what tapping it opens.
    nonisolated enum Source: Sendable, Equatable, Hashable {
        case todo(String)
        /// One of the phone's calendar events (#18857): read on the device, shown, never changed.
        case event(String)
    }

    var source: Source
    var title: String
    /// When it is: a to-do's due moment, or the start of its due day when `allDay`.
    var start: Date
    /// When it ends: nil for a to-do, which is due at a moment; an event's end.
    var end: Date?
    var allDay: Bool
    /// Its state, colored and named as in the list.
    var state: TaskState
    var stateLabel: String
    var done: Bool
    var overdue: Bool
    var highPriority: Bool
    /// A reminder still to be pushed (the list's bell).
    var reminding: Bool
    /// An event's calendar: its color and its name (nil for a to-do).
    var tint: CalendarTint? = nil
    var calendarName: String? = nil

    var id: String {
        switch source {
        case .todo(let id): "todo:" + id
        case .event(let id): "event:" + id
        }
    }

    var isEvent: Bool {
        if case .event = source { return true }
        return false
    }
}

/// A calendar's color as its sRGB components (an event's, #18857), kept as plain values so the entries stay Sendable.
nonisolated struct CalendarTint: Sendable, Equatable, Hashable {
    var red: Double
    var green: Double
    var blue: Double
}

/// Where a to-do dragged on the calendar lands (#2045): due at a moment (`at`), or all day on `day` (its start)
/// without one.
nonisolated struct CalendarDrop: Sendable, Equatable {
    var day: Date
    var at: Date?
}

/// Where the calendar's entries come from, asked for the days it shows: a source that reads by date (the hub once its
/// to-dos are paged, the phone's calendar) fetches only those.
protocol CalendarEntrySource {
    func entries(in range: DateInterval, calendar: Calendar, now: Date) -> [CalendarEntry]
}

/// The to-dos with a due date, from the list the app already has (`GET /api/v1/todos` returns them all).
struct TodoEntrySource: CalendarEntrySource {
    var todos: [TodoItem]
    var state: (TodoItem) -> TaskState
    var showDone: Bool

    func entries(in range: DateInterval, calendar: Calendar, now: Date) -> [CalendarEntry] {
        todos.compactMap { todo -> CalendarEntry? in
            guard showDone || !todo.isDone else { return nil }
            return TodoCalendar.entry(todo, state: state(todo), calendar: calendar, now: now)
        }
        .filter { $0.start >= range.start && $0.start < range.end }
    }
}

nonisolated enum TodoCalendar {
    /// A to-do on the calendar: at its due moment, or all day on its due day; nil without either.
    static func entry(_ todo: TodoItem, state: TaskState, calendar: Calendar, now: Date) -> CalendarEntry? {
        let start: Date
        let allDay: Bool
        if let at = todo.dueAt {
            start = at
            allDay = false
        } else if let day = TodosLogic.dueDay(todo, calendar: calendar) {
            start = day
            allDay = true
        } else {
            return nil
        }
        return CalendarEntry(
            source: .todo(todo.id), title: todo.title, start: start, end: nil, allDay: allDay, state: state,
            stateLabel: todo.statusLabel(state), done: todo.isDone, overdue: TodosLogic.isOverdue(todo, now: now, calendar: calendar),
            highPriority: todo.priority == "high" && !todo.isDone,
            reminding: !todo.isDone && todo.remindAt != nil && todo.remindedAt == nil)
    }

    /// Open to-dos without a due date: not on the calendar, counted under it ("N without a due date").
    static func undatedCount(_ todos: [TodoItem], calendar: Calendar) -> Int {
        todos.filter { !$0.isDone && $0.dueAt == nil && TodosLogic.dueDay($0, calendar: calendar) == nil }.count
    }

    // MARK: Days

    /// The user's calendar, its weeks starting on `firstWeekday(locale:calendar:chosen:)`: the one calendar the day's
    /// strip, the week and the month all use.
    static var userCalendar: Calendar {
        var calendar = Calendar.current
        calendar.firstWeekday = firstWeekday(locale: .current, calendar: calendar,
                                             chosen: UserDefaults.standard.object(forKey: "AppleFirstWeekday") != nil)
        return calendar
    }

    /// The weekday weeks start on (1 Sunday … 7 Saturday): the one the user chose (Language & Region's first day of the
    /// week); else Monday in Simplified Chinese or on the Chinese mainland, where Apple's data still has Sunday (current
    /// CLDR, the browsers and so the web's calendar have Monday); else the region's.
    static func firstWeekday(locale: Locale, calendar: Calendar, chosen: Bool = false) -> Int {
        if chosen || Locale.Components(locale: locale).firstDayOfWeek != nil { return calendar.firstWeekday }
        if locale.language.script?.identifier == "Hans" || locale.region?.identifier == "CN" { return 2 }
        return calendar.firstWeekday
    }

    /// The first day of the week `date` is in, as `calendar` starts weeks (`userCalendar`: as the user's do).
    static func startOfWeek(_ date: Date, calendar: Calendar) -> Date {
        calendar.dateInterval(of: .weekOfYear, for: date)?.start ?? calendar.startOfDay(for: date)
    }

    /// The days a phone's week shows from its anchor (#18857, the system Calendar's Multi-Day): two, wide enough to read.
    static let compactDays = 2

    /// The days a mode shows around `anchor`: the day; its week (`compact`, a phone's: `compactDays` from the anchor);
    /// the weeks its month touches, whole; a year's months' first days.
    static func days(_ mode: TodoCalendarMode, anchor: Date, calendar: Calendar, compact: Bool = false) -> [Date] {
        let day = calendar.startOfDay(for: anchor)
        func run(from start: Date, count: Int) -> [Date] {
            (0..<count).compactMap { calendar.date(byAdding: .day, value: $0, to: start) }
        }
        switch mode {
        case .day:
            return [day]
        case .week:
            return compact ? run(from: day, count: compactDays) : run(from: startOfWeek(day, calendar: calendar), count: 7)
        case .year:
            guard let year = calendar.dateInterval(of: .year, for: day) else { return [day] }
            return (0..<12).compactMap { calendar.date(byAdding: .month, value: $0, to: year.start) }
        case .month:
            guard let month = calendar.dateInterval(of: .month, for: day) else { return [day] }
            let first = startOfWeek(month.start, calendar: calendar)
            let lastDay = calendar.date(byAdding: .day, value: -1, to: month.end) ?? month.start
            let last = startOfWeek(lastDay, calendar: calendar)
            let weeks = (calendar.dateComponents([.day], from: first, to: last).day ?? 0) / 7 + 1
            return run(from: first, count: weeks * 7)
        }
    }

    /// From the start of the first day shown to the end of the last; a year's, the year.
    static func range(_ mode: TodoCalendarMode, anchor: Date, calendar: Calendar, compact: Bool = false) -> DateInterval {
        if mode == .year, let year = calendar.dateInterval(of: .year, for: anchor) { return year }
        let shown = days(mode, anchor: anchor, calendar: calendar, compact: compact)
        let start = shown.first ?? calendar.startOfDay(for: anchor)
        let end = shown.last.flatMap { calendar.date(byAdding: .day, value: 1, to: $0) } ?? start
        return DateInterval(start: start, end: end)
    }

    /// The anchor a page later (`by` 1) or earlier (-1): a day, a week (a phone's few days, a day), a month or a year.
    static func step(_ anchor: Date, mode: TodoCalendarMode, by n: Int, calendar: Calendar, compact: Bool = false) -> Date {
        let unit: Calendar.Component = switch mode {
        case .day: .day
        case .week: compact ? .day : .weekOfYear
        case .month: .month
        case .year: .year
        }
        return calendar.date(byAdding: unit, value: n, to: anchor) ?? anchor
    }

    /// A day's entries in the order they are drawn: all-day first, then by time; at one time open before done, then by title.
    static func on(_ day: Date, _ entries: [CalendarEntry], calendar: Calendar) -> [CalendarEntry] {
        let start = calendar.startOfDay(for: day)
        let end = calendar.date(byAdding: .day, value: 1, to: start) ?? start.addingTimeInterval(24 * 60 * 60)
        return entries.filter { e in
            // an event is on every day it covers (a trip of three days, a meeting past midnight); a to-do on its own
            guard let finish = e.end, finish > e.start else { return calendar.isDate(e.start, inSameDayAs: day) }
            return e.start < end && finish > start
        }
        .sorted(by: drawOrder)
    }

    /// A day's timed events side by side where they overlap (#18857, as the system Calendar draws them): each with its
    /// lane and how many lanes its group of overlapping events has. An event shorter than `minutes` takes that much
    /// room, as it is drawn.
    static func eventLanes(_ events: [CalendarEntry], minutes: Double) -> [(entry: CalendarEntry, lane: Int, lanes: Int)] {
        let sorted = events.sorted { $0.start != $1.start ? $0.start < $1.start : ($0.end ?? $0.start) > ($1.end ?? $1.start) }
        func finish(_ e: CalendarEntry) -> Date { max(e.end ?? e.start, e.start.addingTimeInterval(minutes * 60)) }
        var out: [(entry: CalendarEntry, lane: Int, lanes: Int)] = []
        var group: [(entry: CalendarEntry, lane: Int)] = []
        var ends: [Date] = []
        var groupEnd = Date.distantPast
        func close() {
            out += group.map { ($0.entry, $0.lane, max(ends.count, 1)) }
            group = []
            ends = []
        }
        for e in sorted {
            if e.start >= groupEnd { close() }
            if let free = ends.firstIndex(where: { $0 <= e.start }) {
                ends[free] = finish(e)
                group.append((e, free))
            } else {
                ends.append(finish(e))
                group.append((e, ends.count - 1))
            }
            groupEnd = max(groupEnd, finish(e))
        }
        close()
        return out
    }

    static func drawOrder(_ a: CalendarEntry, _ b: CalendarEntry) -> Bool {
        if a.allDay != b.allDay { return a.allDay }
        if a.start != b.start { return a.start < b.start }
        if a.done != b.done { return !a.done }
        if a.title != b.title { return a.title < b.title }
        return a.id < b.id
    }

    /// A phone's day card (#26076, `TodoCalendarDayCard`): what is still to do first, the most urgent on top, then what
    /// is done. Open to-dos (and the phone's events, never done) before done ones; among the open, overdue first; within
    /// each, `drawOrder` (all-day first, then by time, then by title). The hub and the Personal To-dos module order no
    /// day; the month's lines, the All Day row and the axis keep `drawOrder`.
    static func cardOrder(_ a: CalendarEntry, _ b: CalendarEntry) -> Bool {
        if a.done != b.done { return !a.done }
        if !a.done, a.overdue != b.overdue { return a.overdue }
        return drawOrder(a, b)
    }

    // MARK: The time axis

    /// Minutes from the start of `day` to `date`.
    static func minutes(_ date: Date, in day: Date, calendar: Calendar) -> Double {
        date.timeIntervalSince(calendar.startOfDay(for: day)) / 60
    }

    /// The moment a finger held `minutes` into `day` means (#18857, a new to-do there): snapped down to `snap` minutes,
    /// within the day.
    static func slot(day: Date, minutes: Double, snap: Int, calendar: Calendar) -> Date {
        let clamped = min(max(minutes, 0), 24 * 60 - Double(snap))
        let snapped = (clamped / Double(snap)).rounded(.down) * Double(snap)
        return calendar.startOfDay(for: day).addingTimeInterval(snapped * 60)
    }

    /// Where the axis first scrolls to on the days shown (#18857): with today among them, two hours before now, so the
    /// moment sits in the upper third of the axis as the system Calendar opens it; else an hour before their first timed
    /// entry, so the morning's to-dos are in sight; the morning without either.
    static func firstHour(days: [Date], timed: [CalendarEntry], now: Date, calendar: Calendar) -> Int {
        if days.contains(where: { calendar.isDate($0, inSameDayAs: now) }) {
            let back = now.addingTimeInterval(-2 * 60 * 60)
            return calendar.isDate(back, inSameDayAs: now) ? calendar.component(.hour, from: back) : 0
        }
        let shown = timed.filter { e in days.contains { calendar.isDate(e.start, inSameDayAs: $0) } }
        if let first = shown.map(\.start).min() {
            return max(0, calendar.component(.hour, from: first) - 1)
        }
        return morning
    }

    /// Where a day without anything on it starts.
    static let morning = 8

    // MARK: The axis's zoom (#18857)

    /// An hour's least height on the axis (#27122): the text size's `base` times the zoom it was pinched to, between
    /// `least` and `most` (or `base`, when the text alone makes an hour taller than `most`).
    static func zoomedHour(_ base: Double, zoom: Double, least: Double, most: Double) -> Double {
        let factor = zoom.isFinite && zoom > 0 ? zoom : 1
        return min(max(base * factor, least), max(most, base))
    }

    // MARK: The month

    /// What a day of the month shows in `lines` lines: all when they fit, else a line fewer and how many more.
    static func fit(_ entries: [CalendarEntry], lines: Int) -> (shown: [CalendarEntry], more: Int) {
        guard entries.count > lines, lines > 0 else { return (entries, 0) }
        let shown = Array(entries.prefix(lines - 1))
        return (shown, entries.count - shown.count)
    }

    // MARK: Moving one (#2045)

    /// What a block dragged on the axis snaps to, in minutes (the web's `DROP_SNAP`).
    static let dropSnap = 15

    /// A block dropped with its top edge `minutes` into `day`: due at the nearest quarter hour, within the day.
    static func dropOnAxis(day: Date, minutes: Double, snap: Int = dropSnap, calendar: Calendar) -> CalendarDrop {
        let clamped = min(max(minutes, 0), Double(24 * 60 - snap))
        let snapped = Int((clamped / Double(snap)).rounded()) * snap
        let start = calendar.startOfDay(for: day)
        let at = calendar.date(bySettingHour: snapped / 60, minute: snapped % 60, second: 0, of: start)
        return CalendarDrop(day: start, at: at ?? start.addingTimeInterval(Double(snapped) * 60))
    }

    /// `entry` dropped on `day` as a whole: at its time of day there (the month), or all day there (the All Day row,
    /// `allDay`, or one that already was all day).
    static func dropOnDay(_ entry: CalendarEntry, day: Date, allDay: Bool = false, calendar: Calendar) -> CalendarDrop {
        let start = calendar.startOfDay(for: day)
        if allDay || entry.allDay { return CalendarDrop(day: start, at: nil) }
        let t = calendar.dateComponents([.hour, .minute, .second], from: entry.start)
        let at = calendar.date(bySettingHour: t.hour ?? 0, minute: t.minute ?? 0, second: t.second ?? 0, of: start)
        return CalendarDrop(day: start, at: at ?? start)
    }

    /// Whether `entry` dropped there lands somewhere else: nothing is saved for one put back where it was.
    static func moves(_ entry: CalendarEntry, to drop: CalendarDrop, calendar: Calendar) -> Bool {
        if let at = drop.at { return entry.allDay || entry.start != at }
        return !entry.allDay || !calendar.isDate(entry.start, inSameDayAs: drop.day)
    }

    /// The due date a drop gives, as `PATCH /api/v1/todos/{id}` takes it: `due_at`, or `due_date`, either replacing
    /// the other.
    static func due(_ drop: CalendarDrop, calendar: Calendar) -> APIClient.TodoPlanChange.Due {
        drop.at.map { .at($0) } ?? .day(TodosLogic.dayKey(drop.day, calendar: calendar))
    }

    /// The due date `todo` has now: what Undo puts back.
    static func due(of todo: TodoItem) -> APIClient.TodoPlanChange.Due {
        if let at = todo.dueAt { return .at(at) }
        if let day = todo.dueDate { return .day(day) }
        return .none
    }

    /// `todo` due as `due` says: drawn there at once, before the hub answers.
    static func moved(_ todo: TodoItem, to due: APIClient.TodoPlanChange.Due) -> TodoItem {
        var t = todo
        switch due {
        case .none: (t.dueAt, t.dueDate) = (nil, nil)
        case .at(let at): (t.dueAt, t.dueDate) = (at, nil)
        case .day(let day): (t.dueAt, t.dueDate) = (nil, day)
        }
        return t
    }

    /// `entry` where it would land, as it would be drawn there while it is dragged: at the moment or on the day,
    /// overdue or not by then.
    static func landed(_ entry: CalendarEntry, at drop: CalendarDrop, calendar: Calendar, now: Date) -> CalendarEntry {
        var e = entry
        e.start = drop.at ?? drop.day
        e.allDay = drop.at == nil
        let by = drop.at ?? calendar.date(byAdding: .day, value: 1, to: drop.day)?.addingTimeInterval(-1) ?? drop.day
        e.overdue = !entry.done && by < now
        return e
    }

    // MARK: Words

    /// The period's heading: "Mon, Nov 9" · "Nov 9 – 15" · "November 2026", as the locale writes them.
    static func title(_ mode: TodoCalendarMode, anchor: Date, calendar: Calendar, locale: Locale, compact: Bool = false) -> String {
        var style = Date.FormatStyle(locale: locale, calendar: calendar, timeZone: calendar.timeZone)
        switch mode {
        case .day:
            style = style.month(.abbreviated).day().weekday(.abbreviated)
            return anchor.formatted(style)
        case .week:
            let shown = days(.week, anchor: anchor, calendar: calendar, compact: compact)
            guard let first = shown.first, let last = shown.last else { return "" }
            let interval = Date.IntervalFormatStyle(locale: locale, calendar: calendar, timeZone: calendar.timeZone)
            return (first..<last).formatted(interval.month(.abbreviated).day())
        case .month:
            style = style.year().month(.wide)
            return anchor.formatted(style)
        case .year:
            return anchor.formatted(style.year())
        }
    }

    /// The name of the level above, on its Back (#18857, as the system Calendar's "‹ November", "‹ 2026"): a day's or a
    /// week's month, a month's year; nil above a year.
    static func upTitle(_ mode: TodoCalendarMode, anchor: Date, calendar: Calendar, locale: Locale) -> String? {
        let style = Date.FormatStyle(locale: locale, calendar: calendar, timeZone: calendar.timeZone)
        switch mode.up {
        case .month?: return anchor.formatted(style.month(.wide))
        case .year?: return anchor.formatted(style.year())
        default: return nil
        }
    }

    /// A month as a small grid of the year (#18857): how many empty places come before its 1st (the week starting on the
    /// calendar's first weekday), and its days.
    static func monthGrid(_ month: Date, calendar: Calendar) -> (lead: Int, days: [Date]) {
        guard let interval = calendar.dateInterval(of: .month, for: month) else { return (0, []) }
        let count = calendar.dateComponents([.day], from: interval.start, to: interval.end).day ?? 0
        let lead = (calendar.component(.weekday, from: interval.start) - calendar.firstWeekday + 7) % 7
        return (lead, (0..<count).compactMap { calendar.date(byAdding: .day, value: $0, to: interval.start) })
    }

    /// The weekdays' short names in the order the weeks start, as a column's header: "Mon" (`narrow`: "M"), in the
    /// calendar's locale.
    static func weekdaySymbols(calendar: Calendar, narrow: Bool) -> [String] {
        let symbols = narrow ? calendar.veryShortStandaloneWeekdaySymbols : calendar.shortStandaloneWeekdaySymbols
        let first = calendar.firstWeekday - 1
        return Array(symbols[first...] + symbols[..<first])
    }

    /// `day`'s own weekday's short name, as a column's header: "Wed" (`narrow`: "W"), in the calendar's locale. A
    /// phone's Multi-Day starts on the picked day, not the week's first (#27799).
    static func weekdaySymbol(_ day: Date, calendar: Calendar, narrow: Bool) -> String {
        let symbols = narrow ? calendar.veryShortStandaloneWeekdaySymbols : calendar.shortStandaloneWeekdaySymbols
        return symbols[calendar.component(.weekday, from: day) - 1]
    }
}
