import CoreGraphics
import EventKit
import Foundation
import Testing
@testable import Persona

/// The to-dos' calendar (#2029): which to-dos it shows and on what day, the days of a day / week / month, the axis's
/// layout (#27122: each to-do on its own line, empty hours folded), side by side where events overlap, what a month's
/// day fits, where a finger held on the axis lands, the axis's and the levels' zoom, where a dragged to-do lands and
/// what moving it saves (#2045), and the headings.
struct TodoCalendarTests {
    /// Monday-first, in a fixed time zone: Monday 2026-11-09 is "today" in these tests.
    private var cal: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "Asia/Shanghai")!
        c.firstWeekday = 2
        c.locale = Locale(identifier: "en_US")
        return c
    }

    private func at(_ day: Int, _ hour: Int, _ minute: Int = 0) -> Date {
        cal.date(from: DateComponents(year: 2026, month: 11, day: day, hour: hour, minute: minute))!
    }

    private func entry(_ id: String, _ start: Date, allDay: Bool = false, done: Bool = false) -> CalendarEntry {
        CalendarEntry(source: .todo(id), title: id, start: start, end: nil, allDay: allDay, state: .notStarted,
                      stateLabel: "", done: done, overdue: false, highPriority: false, reminding: false)
    }

    @MainActor @Test func toDosBecomeEntries() {
        let now = at(9, 14, 20)
        let timed = TodoItem(id: "timed", title: "Ship", dueAt: at(9, 18), remindAt: at(9, 17), priority: "high")
        let day = TodoItem(id: "day", title: "Rent", dueDate: "2026-11-11")
        let late = TodoItem(id: "late", title: "HEIC", dueAt: at(9, 11, 30))
        let done = TodoItem(id: "done", title: "PR", doneAt: at(9, 10), dueAt: at(9, 10), priority: "high")
        let pushed = TodoItem(id: "pushed", title: "Pushed", dueAt: at(10, 9), remindAt: at(9, 8), remindedAt: at(9, 8))
        let none = TodoItem(id: "none", title: "Someday")

        let e = TodoCalendar.entry(timed, state: .notStarted, calendar: cal, now: now)!
        #expect(!e.allDay && e.start == at(9, 18) && e.highPriority && e.reminding && !e.overdue && e.end == nil)
        let d = TodoCalendar.entry(day, state: .notStarted, calendar: cal, now: now)!
        #expect(d.allDay && d.start == at(11, 0))
        #expect(TodoCalendar.entry(late, state: .needsYou, calendar: cal, now: now)!.overdue)
        let gone = TodoCalendar.entry(done, state: .done, calendar: cal, now: now)!
        #expect(gone.done && !gone.overdue && !gone.highPriority)
        #expect(!TodoCalendar.entry(pushed, state: .notStarted, calendar: cal, now: now)!.reminding)
        #expect(TodoCalendar.entry(none, state: .notStarted, calendar: cal, now: now) == nil)

        // The source keeps what falls in the range, and leaves done ones out when asked.
        let week = TodoCalendar.range(.week, anchor: now, calendar: cal)
        let all = [timed, day, late, done, pushed, none]
        let shown = TodoEntrySource(todos: all, state: { _ in .notStarted }, showDone: true).entries(in: week, calendar: cal, now: now)
        #expect(Set(shown.map(\.id)) == ["todo:timed", "todo:day", "todo:late", "todo:done", "todo:pushed"])
        let open = TodoEntrySource(todos: all, state: { _ in .notStarted }, showDone: false).entries(in: week, calendar: cal, now: now)
        #expect(!open.contains { $0.id == "todo:done" })
        let nextWeek = TodoCalendar.range(.week, anchor: at(16, 9), calendar: cal)
        #expect(TodoEntrySource(todos: all, state: { _ in .notStarted }, showDone: true).entries(in: nextWeek, calendar: cal, now: now).isEmpty)

        // Those without a due date are counted under the calendar; done ones are not.
        let doneUndated = TodoItem(id: "x", title: "Old", doneAt: now)
        #expect(TodoCalendar.undatedCount(all + [doneUndated], calendar: cal) == 1)
    }

    @Test func daysOfEachMode() {
        let anchor = at(11, 15)
        #expect(TodoCalendar.days(.day, anchor: anchor, calendar: cal) == [at(11, 0)])
        let week = TodoCalendar.days(.week, anchor: anchor, calendar: cal)
        #expect(week.count == 7 && week.first == at(9, 0) && week.last == at(15, 0))
        // November 2026 starts on a Sunday: Monday-first, its weeks run from October 26 to December 6.
        let month = TodoCalendar.days(.month, anchor: anchor, calendar: cal)
        #expect(month.count == 42)
        #expect(month.first == cal.date(from: DateComponents(year: 2026, month: 10, day: 26)))
        #expect(month.last == cal.date(from: DateComponents(year: 2026, month: 12, day: 6)))
        // A Sunday-first region starts the same week a day earlier.
        var sunday = cal
        sunday.firstWeekday = 1
        #expect(TodoCalendar.days(.week, anchor: anchor, calendar: sunday).first == at(8, 0))
        // Simplified Chinese and the Chinese mainland start on Monday though Apple's data says Sunday; a first weekday
        // the user chose wins; elsewhere it is the region's.
        func first(_ id: String, chosen: Bool = false) -> Int {
            var c = Calendar(identifier: .gregorian)
            c.locale = Locale(identifier: id)
            return TodoCalendar.firstWeekday(locale: Locale(identifier: id), calendar: c, chosen: chosen)
        }
        #expect(first("zh_CN") == 2 && first("zh-Hans_US") == 2 && first("en_CN") == 2)
        #expect(first("zh_TW") == 1 && first("en_US") == 1 && first("ja_JP") == 1 && first("de_DE") == 2)
        #expect(first("zh_CN@fw=sun") == 1 && first("en_US@fw=mon") == 2)
        #expect(first("zh_CN", chosen: true) == 1)
        // A month that fits in five weeks gets five.
        let february = cal.date(from: DateComponents(year: 2027, month: 2, day: 10))!
        #expect(TodoCalendar.days(.month, anchor: february, calendar: cal).count == 28)

        let range = TodoCalendar.range(.week, anchor: anchor, calendar: cal)
        #expect(range.start == at(9, 0) && range.end == at(16, 0))
        #expect(TodoCalendar.step(anchor, mode: .day, by: 1, calendar: cal) == at(12, 15))
        #expect(TodoCalendar.step(anchor, mode: .week, by: -1, calendar: cal) == at(4, 15))
        #expect(TodoCalendar.step(anchor, mode: .month, by: 1, calendar: cal) == cal.date(from: DateComponents(year: 2026, month: 12, day: 11, hour: 15)))
    }

    @Test func aDaysEntriesInDrawingOrder() {
        let entries = [entry("late", at(9, 18)), entry("rent", at(9, 0), allDay: true), entry("done", at(9, 10), done: true),
                       entry("open", at(9, 10)), entry("tomorrow", at(10, 9))]
        #expect(TodoCalendar.on(at(9, 12), entries, calendar: cal).map(\.title) == ["rent", "open", "done", "late"])
    }

    /// A phone's day card (#26076): what is still to do first, the overdue on top, then all-day and by time; the done
    /// after, all-day first and by time; an event with the open ones by its time.
    @Test func aDaysCardListsWhatIsStillToDoFirst() {
        var overdue = entry("missed", at(9, 11))
        overdue.overdue = true
        var event = entry("standup", at(9, 9, 30))
        event.source = .event("standup")
        let entries = [entry("done-early", at(9, 8), done: true), overdue, entry("lunch", at(9, 12)),
                       entry("rent", at(9, 0), allDay: true), entry("done-day", at(9, 0), allDay: true, done: true),
                       event, entry("done-late", at(9, 16), done: true), entry("call", at(9, 15))]
        let card = TodoCalendar.on(at(9, 12), entries, calendar: cal).sorted(by: TodoCalendar.cardOrder)
        #expect(card.map(\.title) == ["missed", "rent", "standup", "lunch", "call", "done-day", "done-early", "done-late"])
        // The month's lines keep the drawing order.
        #expect(TodoCalendar.on(at(9, 12), entries, calendar: cal).map(\.title).prefix(3) == ["rent", "done-day", "done-early"])
    }

    /// The web's sizes (#27121): an hour 40 at the least, a line 26 from the next, 3 above the first, a band 20, the
    /// moment's hour 10 more, six lines an hour.
    private let web = CalendarAxisMetrics(hour: 40, step: 26, pad: 3, band: 20, now: 10, lines: 6, tail: 4)

    private func overdue(_ e: CalendarEntry) -> CalendarEntry {
        var e = e
        e.overdue = true
        return e
    }

    /// The day's axis (#27122): each to-do on its own line, an hour as tall as its lines, a run of empty hours one band,
    /// the moment's hour never folded and its line between what is due before it and after it. The web's sample day.
    @Test func eachToDoOnItsOwnLine() {
        let todos = [overdue(entry("landlord", at(9, 9, 30))), overdue(entry("parcel", at(9, 11, 30))),
                     overdue(entry("insurance", at(9, 11, 40))), entry("leave", at(9, 15, 30)), entry("a-dentist", at(9, 16)),
                     entry("b-receipts", at(9, 16)), entry("photos", at(9, 16, 10)), entry("groceries", at(9, 18)),
                     entry("report", at(9, 23, 59)), entry("gym", at(9, 23, 59)), entry("rent", at(9, 0), allDay: true)]
        let axis = TodoCalendar.axis(days: [at(9, 0)], todos: todos, now: at(9, 15, 9), metrics: web, calendar: cal)
        #expect(axis.parts.map { "\($0.hours.lowerBound)-\($0.hours.upperBound)\($0.band ? "b" : "") \(Int($0.top))+\(Int($0.height))" }
                == ["0-9b 0+20", "9-10 20+40", "10-11b 60+20", "11-12 80+58", "12-15b 138+20", "15-16 158+50", "16-17 208+84",
                    "17-18b 292+20", "18-19 312+40", "19-23b 352+20", "23-24 372+58"])
        #expect(axis.height == 434)
        #expect(axis.lines[0].map(\.entry.title) == ["landlord", "parcel", "insurance", "leave", "a-dentist", "b-receipts", "photos",
                                                      "groceries", "gym", "report"])
        #expect(axis.lines[0].map(\.top) == [23, 83, 109, 171, 211, 237, 263, 315, 375, 401])
        // 15:09 falls 165.5 down; kept half its room (5) under the hour's top room (3), at 166, above 15:30's line
        #expect(axis.now == 166)
        #expect(axis.more == [[]])
    }

    /// In the moment's hour, the to-dos already due stack above its line and the rest below it, the line moved only as
    /// far as they need.
    @Test func theMomentBetweenWhatIsDueAndWhatIsToCome() {
        let todos = [entry("a", at(9, 16)), entry("b", at(9, 16)), entry("c", at(9, 16, 10))]
        let axis = TodoCalendar.axis(days: [at(9, 0)], todos: todos, now: at(9, 16, 5), metrics: web, calendar: cal)
        let hour = axis.part(hour: 16)!
        #expect(hour.height == 94)
        #expect(axis.now == hour.top + 60)
        #expect(axis.lines[0].map { $0.top - hour.top } == [3, 29, 65])
        // due this very minute (the minute's tick is the moment): already due, above the line
        let onTheMinute = TodoCalendar.axis(days: [at(9, 0)], todos: todos, now: at(9, 16), metrics: web, calendar: cal)
        #expect(onTheMinute.now == onTheMinute.part(hour: 16)!.top + 60)
        // a few days: each day's lines due by 16:05 above the line, the rest below; the hour holds the most of each
        let days = [at(9, 0), at(10, 0)]
        let both = TodoCalendar.axis(days: days, todos: todos + [entry("d", at(10, 16, 30)), entry("e", at(10, 16, 40))],
                                     now: at(9, 16, 5), metrics: web, calendar: cal)
        let shared = both.part(hour: 16)!
        // Typed in steps outside #expect: Xcode 26.0's Swift spends seconds on literal chains that mix * into + (#34374).
        let fourLines: Double = 26 * 4
        let sharedHeight: Double = 6 + fourLines + 10
        #expect(shared.height == sharedHeight)
        #expect(both.now == shared.top + 3 + 52 + 5)
        #expect(both.lines[1].map { $0.top - shared.top } == [65, 91])
        // the moment's hour with nothing in it: never folded, the line where it falls
        let empty = TodoCalendar.axis(days: [at(9, 0)], todos: [], now: at(9, 14, 30), metrics: web, calendar: cal)
        #expect(empty.parts.map(\.band) == [true, false, true])
        #expect(empty.now == 45.0)
    }

    /// More than six in an hour (#27122): five lines and the pill, red when it hides an overdue one; all of them once
    /// the hour is opened.
    @Test func pastSixAnHourThePill() {
        var todos = (0..<8).map { entry("t\($0)", at(9, 14, $0)) }
        todos[6] = overdue(todos[6])
        let axis = TodoCalendar.axis(days: [at(9, 0)], todos: todos, now: at(10, 9), metrics: web, calendar: cal)
        #expect(axis.lines[0].count == 5)
        #expect(axis.more[0] == [CalendarAxis.More(hour: 14, top: axis.part(hour: 14)!.top + 3 + 26 * 5, count: 3, overdue: true)])
        #expect(axis.part(hour: 14)!.height == 162)
        let opened = TodoCalendar.axis(days: [at(9, 0)], todos: todos, now: at(10, 9), whole: [14], metrics: web, calendar: cal)
        #expect(opened.lines[0].count == 8 && opened.more == [[]])
        #expect(opened.part(hour: 14)!.height == 214)
    }

    /// A day with nothing due is one band; opened, its hours are the least an hour takes. A day's hours a few days
    /// share: each as tall as the busiest day has it. An hour one of the phone's events covers is not empty.
    @Test func bandsWeeksAndEvents() {
        let none = TodoCalendar.axis(days: [at(11, 0)], todos: [], now: at(9, 9), metrics: web, calendar: cal)
        #expect(none.parts.count == 1 && none.parts[0].band && none.parts[0].hours == 0..<24 && none.now == nil)
        let opened = TodoCalendar.axis(days: [at(11, 0)], todos: [], now: at(9, 9), opened: Set(0..<24), metrics: web, calendar: cal)
        #expect(opened.parts.count == 24 && opened.parts.allSatisfy { !$0.band && $0.height == 40 })

        let days = [at(10, 0), at(11, 0)]
        let todos = [entry("x", at(10, 10)), entry("y", at(10, 10)), entry("z", at(10, 10, 30)), entry("p", at(11, 10, 15)),
                     entry("q", at(11, 12))]
        let week = TodoCalendar.axis(days: days, todos: todos, now: at(9, 9), metrics: web, calendar: cal)
        #expect(week.part(hour: 10)!.height == 84 && week.part(hour: 12)!.height == 40)
        #expect(week.lines[1].map(\.top) == [week.part(hour: 10)!.top + 3, week.part(hour: 12)!.top + 3])
        #expect(week.part(hour: 11)!.band)

        let meeting = event("meeting", at(10, 13), at(10, 15))
        let busy = TodoCalendar.axis(days: [at(10, 0)], todos: [], events: [meeting], now: at(9, 9), metrics: web, calendar: cal)
        #expect(busy.parts.map(\.band) == [true, false, false, true])
        #expect(busy.y(14 * 60) == busy.part(hour: 14)!.top)
    }

    /// A moment's place on the folded axis and the moment at a place (a finger's, #27122): as far into its hour, or its
    /// band, as it is.
    @Test func timesAndPlacesOnTheAxis() {
        let axis = TodoCalendar.axis(days: [at(9, 0)], todos: [entry("x", at(9, 9, 30))], now: at(10, 9), metrics: web, calendar: cal)
        // a band 0–9 (20), 9:00 (40), a band 10–24 (20)
        #expect(axis.y(9 * 60 + 30) == 40)
        #expect(axis.minutes(40) == 9 * 60 + 30)
        #expect(axis.minutes(10) == 4.5 * 60)
        #expect(axis.y(0) == 0 && axis.minutes(-5) == 0)
        #expect(axis.minutes(1000) == 24 * 60 && axis.y(24 * 60) == 80)
        #expect(axis.part(at: 70)?.hours == 10..<24)
    }

    @Test func theLevels() {
        // A phone's week is a few days from the anchor, turned a day at a time; an iPad's the whole week (#18857).
        #expect(TodoCalendar.days(.week, anchor: at(11, 15), calendar: cal, compact: true) == [at(11, 0), at(12, 0)])
        #expect(TodoCalendar.step(at(11, 0), mode: .week, by: 1, calendar: cal, compact: true) == at(12, 0))
        #expect(TodoCalendar.step(at(11, 0), mode: .week, by: 1, calendar: cal) == at(18, 0))
        // The year: its months' first days, the year as its range, a year a step.
        let months = TodoCalendar.days(.year, anchor: at(11, 0), calendar: cal)
        #expect(months.count == 12 && months.first == cal.date(from: DateComponents(year: 2026, month: 1, day: 1)))
        let year = TodoCalendar.range(.year, anchor: at(11, 0), calendar: cal)
        #expect(year.start == months.first && year.end == cal.date(from: DateComponents(year: 2027, month: 1, day: 1)))
        #expect(cal.component(.year, from: TodoCalendar.step(at(11, 0), mode: .year, by: 1, calendar: cal)) == 2027)
        // Up: a day's and a week's month, a month's year, nothing above a year.
        #expect(TodoCalendarMode.day.up == .month && TodoCalendarMode.week.up == .month)
        #expect(TodoCalendarMode.month.up == .year && TodoCalendarMode.year.up == nil)
        let en = Locale(identifier: "en_US")
        #expect(TodoCalendar.upTitle(.day, anchor: at(11, 0), calendar: cal, locale: en) == "November")
        #expect(TodoCalendar.upTitle(.month, anchor: at(11, 0), calendar: cal, locale: en) == "2026")
        #expect(TodoCalendar.upTitle(.year, anchor: at(11, 0), calendar: cal, locale: en) == nil)
        // A small month of the year: November 2026 starts on a Sunday, the seventh place of a Monday-first week.
        let november = TodoCalendar.monthGrid(at(11, 0), calendar: cal)
        #expect(november.lead == 6 && november.days.count == 30)
    }

    /// The Chinese calendar's day names come from the system (#18857): shown in Simplified Chinese, as the tests run.
    @MainActor @Test func lunarDays() {
        guard CalendarLunar.shown else { return }
        var shanghai = Calendar(identifier: .gregorian)
        shanghai.timeZone = TodoCalendar.userCalendar.timeZone
        func noon(_ m: Int, _ d: Int) -> Date { shanghai.date(from: DateComponents(year: 2026, month: m, day: d, hour: 12))! }
        #expect(CalendarLunar.day(noon(11, 30), calendar: shanghai) == "廿二") // i18n-ignore: the Chinese calendar's name
        // the first day of a lunar month says the month's name
        #expect(CalendarLunar.day(noon(12, 9), calendar: shanghai) == "冬月") // i18n-ignore: the Chinese calendar's name
        #expect(CalendarLunar.date(noon(11, 30)) == "丙午年十月廿二") // i18n-ignore: the Chinese calendar's name
        #expect(CalendarLunar.year(noon(11, 30)) == "丙午年") // i18n-ignore: the Chinese calendar's name
    }

    @Test func aMonthDayFits() {
        let five = (0..<5).map { entry("t\($0)", at(20, 9 + $0)) }
        let fit = TodoCalendar.fit(five, lines: 3)
        #expect(fit.shown.count == 2 && fit.more == 3)
        #expect(TodoCalendar.fit(Array(five.prefix(3)), lines: 3).more == 0)
        #expect(TodoCalendar.fit([], lines: 3).shown.isEmpty)
    }

    /// A finger held on the empty axis (#18857): its quarter hour, down, within the day.
    @MainActor @Test func aHoldOnTheAxis() {
        let snap = Theme.CalendarGrid.snapMinutes
        #expect(snap == 15)
        #expect(TodoCalendar.slot(day: at(9, 0), minutes: 15 * 60 + 44, snap: snap, calendar: cal) == at(9, 15, 30))
        #expect(TodoCalendar.slot(day: at(9, 0), minutes: 16 * 60 + 59, snap: snap, calendar: cal) == at(9, 16, 45))
        #expect(TodoCalendar.slot(day: at(9, 0), minutes: -5, snap: snap, calendar: cal) == at(9, 0))
        #expect(TodoCalendar.slot(day: at(9, 0), minutes: 24 * 60 + 10, snap: snap, calendar: cal) == at(9, 23, 45))
        #expect(TodoCalendar.minutes(at(9, 14, 20), in: at(9, 0), calendar: cal) == 14 * 60 + 20)

        // Today opens two hours before the moment, its line in the upper third (#18857), whatever is due earlier;
        // another day an hour before its first to-do, else the morning.
        #expect(TodoCalendar.firstHour(days: [at(9, 0)], timed: [], now: at(9, 14, 20), calendar: cal) == 12)
        #expect(TodoCalendar.firstHour(days: [at(9, 0)], timed: [], now: at(9, 1), calendar: cal) == 0)
        #expect(TodoCalendar.firstHour(days: [at(9, 0)], timed: [entry("x", at(9, 10))], now: at(9, 18, 50), calendar: cal) == 16)
        #expect(TodoCalendar.firstHour(days: [at(10, 0)], timed: [entry("x", at(10, 9, 30))], now: at(9, 14), calendar: cal) == 8)
        let week = TodoCalendar.days(.week, anchor: at(11, 0), calendar: cal)
        #expect(TodoCalendar.firstHour(days: week, timed: [entry("x", at(12, 7)), entry("y", at(20, 3))], now: at(1, 9), calendar: cal) == 6)
        #expect(TodoCalendar.firstHour(days: [at(11, 0)], timed: [], now: at(9, 14), calendar: cal) == TodoCalendar.morning)
    }

    /// The axis pinched (#18857): the least an hour takes (#27122) is the text's height times the zoom, up to 150 pt,
    /// never less than the text's own.
    @Test func theAxisPinched() {
        #expect(TodoCalendar.zoomedHour(40, zoom: 1, least: 40, most: 150) == 40)
        #expect(TodoCalendar.zoomedHour(40, zoom: 2, least: 40, most: 150) == 80)
        #expect(TodoCalendar.zoomedHour(40, zoom: 5, least: 40, most: 150) == 150)
        #expect(TodoCalendar.zoomedHour(40, zoom: 0.5, least: 40, most: 150) == 40)
        #expect(TodoCalendar.zoomedHour(160, zoom: 1, least: 160, most: 150) == 160)
        #expect(TodoCalendar.zoomedHour(40, zoom: .nan, least: 40, most: 150) == 40)
        #expect(TodoCalendar.zoomedHour(40, zoom: 0, least: 40, most: 150) == 40)
    }

    /// The levels' zoom (#18857): down, the level below comes small and the one above grows as it goes; up the other
    /// way round; a fade (no scale) at rest or without a way.
    @MainActor @Test func theLevelsZoom() {
        let small = Theme.CalendarGrid.zoomIn, big = Theme.CalendarGrid.zoomOut
        #expect(CalendarZoom.scale(way: 1, comes: true) == small)
        #expect(CalendarZoom.scale(way: 1, comes: false) == big)
        #expect(CalendarZoom.scale(way: -1, comes: true) == big)
        #expect(CalendarZoom.scale(way: -1, comes: false) == small)
        #expect(CalendarZoom.scale(way: 0, comes: true) == 1)
        #expect(CalendarZoom.scale(way: 1, comes: nil) == 1)
    }

    /// Going up, where the level below sits in the one above: Wednesday 11 November in its month's third column, third
    /// row (the 1st, a Sunday, alone in the first, Monday first); November in the year's second column, fourth row.
    @MainActor @Test func placesGoingUp() {
        let zoom = CalendarZoom()
        let day = zoom.place(of: at(11, 9), inMonthStyle: .stacked, calendar: cal)
        #expect(abs(day.x - 2.5 / 7) < 0.001)
        #expect(abs(day.y - 3.0 / 7) < 0.001)
        #expect(zoom.place(of: at(11, 9), inMonthStyle: .list, calendar: cal).y == 0.25)
        let month = zoom.place(ofMonth: at(11, 9), calendar: cal)
        #expect(abs(month.x - 1.5 / 3) < 0.001)
        #expect(abs(month.y - 3.75 / 4.5) < 0.001)
    }

    // MARK: The phone's events (#18857)

    private func event(_ id: String, _ start: Date, _ end: Date, allDay: Bool = false) -> CalendarEntry {
        CalendarEntry(source: .event(id), title: id, start: start, end: end, allDay: allDay, state: .notStarted, stateLabel: "",
                      done: false, overdue: false, highPriority: false, reminding: false)
    }

    /// An event is on every day it covers (a trip of three days, a release past midnight); a to-do on its own day.
    @Test func eventsAreOnEveryDayTheyCover() {
        let trip = event("trip", at(10, 0), at(13, 0), allDay: true)
        let late = event("late", at(9, 23), at(10, 0, 30))
        let todo = entry("todo", at(9, 23, 59))
        let all = [trip, late, todo]
        #expect(TodoCalendar.on(at(9, 0), all, calendar: cal).map(\.title) == ["late", "todo"])
        #expect(TodoCalendar.on(at(10, 0), all, calendar: cal).map(\.title) == ["trip", "late"])
        #expect(TodoCalendar.on(at(12, 0), all, calendar: cal).map(\.title) == ["trip"])
        #expect(TodoCalendar.on(at(13, 0), all, calendar: cal).isEmpty)
        #expect(trip.isEvent && !todo.isEvent && trip.id == "event:trip")
    }

    /// Overlapping events side by side, each group as wide as it needs: 9:00, 9:30 and 10:00 share two lanes (the third
    /// takes the first's lane once it ended); a ten-minute event takes half an hour, as it is drawn.
    @Test func eventsSideBySide() {
        let placed = TodoCalendar.eventLanes([
            event("a", at(9, 9), at(9, 10)), event("b", at(9, 9, 30), at(9, 10, 30)), event("c", at(9, 10), at(9, 11)),
            event("d", at(9, 13), at(9, 13, 10)), event("e", at(9, 13, 20), at(9, 14)), event("f", at(9, 16), at(9, 17)),
        ], minutes: 30)
        let by = Dictionary(uniqueKeysWithValues: placed.map { ($0.entry.title, ($0.lane, $0.lanes)) })
        #expect(by["a"]! == (0, 2) && by["b"]! == (1, 2) && by["c"]! == (0, 2))
        #expect(by["d"]! == (0, 2) && by["e"]! == (1, 2))
        #expect(by["f"]! == (0, 1))
    }

    /// An event read from the phone: its own start and end, all day or not, told apart from another occurrence by its
    /// start; its calendar's color in sRGB.
    @MainActor @Test func aPhoneEventBecomesAnEntry() throws {
        let store = EKEventStore()
        let e = EKEvent(eventStore: store)
        e.title = "Stand-up"
        e.startDate = at(9, 9)
        e.endDate = at(9, 9, 30)
        let entry = PhoneCalendarEvents.entry(e)
        #expect(entry.isEvent && entry.title == "Stand-up" && entry.start == at(9, 9) && entry.end == at(9, 9, 30) && !entry.allDay)
        #expect(entry.id.hasSuffix("@" + String(Int(at(9, 9).timeIntervalSince1970))))
        let red = try #require(PhoneCalendarEvents.tint(CGColor(srgbRed: 1, green: 0, blue: 0, alpha: 1)))
        #expect(abs(red.red - 1) < 0.01 && abs(red.green) < 0.01 && abs(red.blue) < 0.01)
    }

    // MARK: Moving one (#2045)

    /// The axis: the block's top edge to the nearest quarter hour, within the day (the web's `dropOnAxis`).
    @Test func aDropOnTheAxis() {
        #expect(TodoCalendar.dropOnAxis(day: at(10, 9), minutes: 14 * 60 + 7, calendar: cal) == CalendarDrop(day: at(10, 0), at: at(10, 14)))
        #expect(TodoCalendar.dropOnAxis(day: at(10, 0), minutes: 14 * 60 + 8, calendar: cal).at == at(10, 14, 15))
        #expect(TodoCalendar.dropOnAxis(day: at(10, 0), minutes: 14 * 60 + 7.5, calendar: cal).at == at(10, 14, 15))
        #expect(TodoCalendar.dropOnAxis(day: at(10, 0), minutes: -40, calendar: cal).at == at(10, 0))
        // never past the day's last quarter hour
        #expect(TodoCalendar.dropOnAxis(day: at(10, 0), minutes: 24 * 60 + 30, calendar: cal).at == at(10, 23, 45))
    }

    /// A whole day (the month, the All Day row): the same time there, or all day.
    @Test func aDropOnADay() {
        let timed = entry("timed", at(9, 14, 30))
        let allDay = entry("rent", at(9, 0), allDay: true)
        #expect(TodoCalendar.dropOnDay(timed, day: at(12, 8), calendar: cal) == CalendarDrop(day: at(12, 0), at: at(12, 14, 30)))
        #expect(TodoCalendar.dropOnDay(timed, day: at(12, 8), allDay: true, calendar: cal) == CalendarDrop(day: at(12, 0), at: nil))
        #expect(TodoCalendar.dropOnDay(allDay, day: at(13, 0), calendar: cal) == CalendarDrop(day: at(13, 0), at: nil))
        // the time keeps its seconds, as on the web
        let odd = entry("odd", at(9, 14).addingTimeInterval(20))
        #expect(TodoCalendar.dropOnDay(odd, day: at(11, 0), calendar: cal).at == at(11, 14).addingTimeInterval(20))
    }

    /// What is saved: nothing for a drop where it already is; `due_at` or `due_date`; what Undo puts back; the to-do
    /// drawn at once with its other due field cleared; how it is drawn where it would land.
    @MainActor @Test func whatAMoveSaves() {
        let timed = entry("timed", at(9, 14))
        let allDay = entry("rent", at(9, 0), allDay: true)
        #expect(!TodoCalendar.moves(timed, to: CalendarDrop(day: at(9, 0), at: at(9, 14)), calendar: cal))
        #expect(TodoCalendar.moves(timed, to: CalendarDrop(day: at(9, 0), at: at(9, 14, 15)), calendar: cal))
        #expect(TodoCalendar.moves(timed, to: CalendarDrop(day: at(9, 0), at: nil), calendar: cal))
        #expect(!TodoCalendar.moves(allDay, to: CalendarDrop(day: at(9, 0), at: nil), calendar: cal))
        #expect(TodoCalendar.moves(allDay, to: CalendarDrop(day: at(10, 0), at: nil), calendar: cal))
        #expect(TodoCalendar.moves(allDay, to: CalendarDrop(day: at(9, 0), at: at(9, 9)), calendar: cal))

        #expect(TodoCalendar.due(CalendarDrop(day: at(12, 0), at: at(12, 9)), calendar: cal) == .at(at(12, 9)))
        #expect(TodoCalendar.due(CalendarDrop(day: at(12, 0), at: nil), calendar: cal) == .day("2026-11-12"))
        #expect(TodosLogic.dayKey(at(1, 0), calendar: cal) == "2026-11-01")

        let atMoment = TodoItem(id: "a", title: "A", dueAt: at(9, 14))
        let onDay = TodoItem(id: "d", title: "D", dueDate: "2026-11-11")
        #expect(TodoCalendar.due(of: atMoment) == .at(at(9, 14)))
        #expect(TodoCalendar.due(of: onDay) == .day("2026-11-11"))
        #expect(TodoCalendar.due(of: TodoItem(id: "n", title: "N")) == .none)
        let toDay = TodoCalendar.moved(atMoment, to: .day("2026-11-12"))
        #expect(toDay.dueAt == nil && toDay.dueDate == "2026-11-12")
        let toMoment = TodoCalendar.moved(onDay, to: .at(at(12, 9)))
        #expect(toMoment.dueAt == at(12, 9) && toMoment.dueDate == nil && toMoment.title == "D")

        // A late one dragged to tomorrow is no longer drawn late there; dropped on an earlier hour today it is.
        var late = entry("late", at(9, 11))
        late.overdue = true
        let now = at(9, 14)
        let tomorrow = TodoCalendar.landed(late, at: CalendarDrop(day: at(10, 0), at: at(10, 9)), calendar: cal, now: now)
        #expect(tomorrow.start == at(10, 9) && !tomorrow.allDay && !tomorrow.overdue)
        let today = TodoCalendar.landed(entry("x", at(9, 16)), at: CalendarDrop(day: at(9, 0), at: at(9, 10)), calendar: cal, now: now)
        #expect(today.overdue)
        let allToday = TodoCalendar.landed(late, at: CalendarDrop(day: at(9, 0), at: nil), calendar: cal, now: now)
        #expect(allToday.allDay && allToday.start == at(9, 0) && !allToday.overdue)
        var done = entry("done", at(9, 11), done: true)
        done.overdue = false
        #expect(!TodoCalendar.landed(done, at: CalendarDrop(day: at(8, 0), at: at(8, 9)), calendar: cal, now: now).overdue)
    }

    /// Where on the timeline a finger is: the column under it (the nearest over the hours), on the axis the block's
    /// top edge `grab` above it with the scroll counted, the All Day row above the axis, nowhere above or below.
    @Test func whereOnTheTimelineAFingerIs() {
        // 60 pt of hours and seven 40 pt columns; the row from y 50 to 80, the axis in sight from 81 to 581, scrolled
        // 8 hours down (every hour opened, 52 pt each).
        var hours = web
        hours.hour = 52
        let layout = TodoCalendar.axis(days: [at(11, 0)], todos: [], now: at(9, 9), opened: Set(0..<24), metrics: hours, calendar: cal)
        let map = TimelineDropMap(width: 340, gutter: 60, days: 7, allDay: CGRect(x: 0, y: 50, width: 340, height: 30),
                                  axis: CGRect(x: 0, y: 81, width: 340, height: 500), scrolled: 8 * 52, layout: layout)
        #expect(map.day(10) == 0 && map.day(61) == 0 && map.day(101) == 1 && map.day(339) == 6 && map.day(500) == 6)
        // a finger 20 pt into the block, 26 pt (half an hour) below the axis's top: the block's top is at 8:30 − 20 pt
        // (the minutes as a typed constant: inside `#expect`, Xcode 26.0 reads the literals as Int)
        let top: Double = 8 * 60 + (26 - 20) / 52 * 60
        #expect(map.spot(CGPoint(x: 150, y: 81 + 26), grab: 20) == .axis(day: 2, minutes: top))
        #expect(map.spot(CGPoint(x: 150, y: 60), grab: 20) == .allDay(day: 2))
        #expect(map.spot(CGPoint(x: 150, y: 40), grab: 20) == nil)
        #expect(map.spot(CGPoint(x: 150, y: 600), grab: 20) == nil)
        // over a band (#27122): its first hour, where a held to-do opens it
        #expect(map.band(CGPoint(x: 150, y: 120), grab: 0) == nil)
        let folded = TimelineDropMap(width: 340, gutter: 60, days: 1, allDay: .zero, axis: CGRect(x: 0, y: 81, width: 340, height: 500),
                                     layout: TodoCalendar.axis(days: [at(11, 0)], todos: [entry("x", at(11, 9))], now: at(9, 9),
                                                               metrics: web, calendar: cal))
        #expect(folded.band(CGPoint(x: 150, y: 81 + 10), grab: 0) == 0)
        #expect(folded.band(CGPoint(x: 150, y: 81 + 30), grab: 0) == nil)
        #expect(folded.band(CGPoint(x: 150, y: 81 + 70), grab: 0) == 10)
        // the axis scrolls near its edges, and on below it; not over the row
        #expect(map.autoscroll(CGPoint(x: 150, y: 90), edge: 44) == -1)
        #expect(map.autoscroll(CGPoint(x: 150, y: 570), edge: 44) == 1)
        #expect(map.autoscroll(CGPoint(x: 150, y: 640), edge: 44) == 1)
        #expect(map.autoscroll(CGPoint(x: 150, y: 300), edge: 44) == 0)
        #expect(map.autoscroll(CGPoint(x: 150, y: 60), edge: 44) == 0)
    }

    /// The months (#18857): the day under the finger from the month's grid in the scroll's content, with the scroll
    /// counted; none on an empty place, off the months or out of sight.
    @Test func whichDayOfTheMonthsAFingerIsOver() {
        let november = TodoCalendar.monthGrid(at(9, 0), calendar: cal)
        var map = MonthDropMap(viewport: CGRect(x: 0, y: 100, width: 350, height: 500), scrolled: 0, content: 1200)
        // November 2026's grid 40 points into the content, weeks of 100: the 1st is a Sunday, the seventh place
        map.blocks[november.days[0]] = MonthDropMap.Block(grid: CGRect(x: 0, y: 40, width: 350, height: 600), lead: november.lead,
                                                          days: november.days, cell: 100)
        #expect(map.day(CGPoint(x: 349, y: 145)) == november.days[0])
        #expect(map.day(CGPoint(x: 10, y: 145)) == nil) // an empty place before the 1st
        #expect(map.day(CGPoint(x: 120, y: 350)) == november.days[2 * 7 + 2 - november.lead])
        #expect(map.day(CGPoint(x: 120, y: 120)) == nil) // the month's title
        #expect(map.day(CGPoint(x: 120, y: 90)) == nil) // out of sight
        var scrolled = map
        scrolled.scrolled = 100
        #expect(scrolled.day(CGPoint(x: 120, y: 350)) == november.days[3 * 7 + 2 - november.lead])
        // 1200 of content in 500: down near the bottom or below it, up near the top or above it
        #expect(map.scrollRange == 700)
        #expect(map.autoscroll(CGPoint(x: 120, y: 580), edge: 44) == 1)
        #expect(map.autoscroll(CGPoint(x: 120, y: 700), edge: 44) == 1)
        #expect(map.autoscroll(CGPoint(x: 120, y: 120), edge: 44) == -1)
        #expect(map.autoscroll(CGPoint(x: 120, y: 350), edge: 44) == 0)
        var short = map
        short.content = 400
        #expect(short.autoscroll(CGPoint(x: 120, y: 580), edge: 44) == 0)
    }

    /// A move is drawn at once and saved as `due_date` / `due_at`; a failed save puts only that to-do back.
    @MainActor @Test func aMoveIsDrawnAtOnceAndPutBackWhenItFails() async throws {
        let a = TodoItem(id: "a", title: "A", dueAt: at(9, 14))
        let b = TodoItem(id: "b", title: "B", dueDate: "2026-11-10")
        let store = TodoStore(cachedTodos: [a, b], cacheWriter: nil, hubListChanged: {})
        let hub = FakeHub()
        hub.on("PATCH", "/api/v1/todos/a") { req in
            let body = try JSONSerialization.jsonObject(with: req.body ?? Data()) as? [String: Any]
            #expect(body?["due_date"] as? String == "2026-11-12" && body?["due_at"] == nil)
            return Data(#"{"todo":{"id":"a","title":"A","due_date":"2026-11-12"}}"#.utf8)
        }
        let saving = store.reschedule("a", to: .day("2026-11-12"), api: hub.client)
        #expect(store.todo(id: "a")?.dueDate == "2026-11-12" && store.todo(id: "a")?.dueAt == nil) // drawn at once
        #expect(await saving.value)
        #expect(store.todo(id: "a")?.dueDate == "2026-11-12")

        // The fake hub has no PATCH route for b: it answers 404.
        let failing = store.reschedule("b", to: .at(at(12, 9)), api: hub.client)
        #expect(store.todo(id: "b")?.dueAt == at(12, 9))
        #expect(await failing.value == false)
        #expect(store.todo(id: "b") == b)
        #expect(store.todo(id: "a")?.dueDate == "2026-11-12") // the other move stays
        #expect(hub.sent("PATCH", "/api/v1/todos/b").count == 1)
    }

    /// A column's weekday is its day's own (#27799): a phone's Multi-Day from Wednesday 11 November says Wed and Thu,
    /// not the week's first two names.
    @Test func aColumnNamesItsOwnDay() {
        let days = TodoCalendar.days(.week, anchor: at(11, 9), calendar: cal, compact: true)
        #expect(days.map { TodoCalendar.weekdaySymbol($0, calendar: cal, narrow: false) } == ["Wed", "Thu"])
        #expect(days.map { TodoCalendar.weekdaySymbol($0, calendar: cal, narrow: true) } == ["W", "T"])
        #expect(TodoCalendar.weekdaySymbols(calendar: cal, narrow: false).prefix(2) == ["Mon", "Tue"])
        // a whole week (an iPad's) names its columns in the week's order, Monday first
        let week = TodoCalendar.days(.week, anchor: at(11, 9), calendar: cal)
        #expect(week.map { TodoCalendar.weekdaySymbol($0, calendar: cal, narrow: false) }
                == TodoCalendar.weekdaySymbols(calendar: cal, narrow: false))
    }

    @Test func headings() {
        let en = Locale(identifier: "en_US")
        #expect(TodoCalendar.title(.month, anchor: at(9, 12), calendar: cal, locale: en) == "November 2026")
        let day = TodoCalendar.title(.day, anchor: at(9, 12), calendar: cal, locale: en)
        #expect(day.contains("Mon") && day.contains("Nov") && day.contains("9"))
        let week = TodoCalendar.title(.week, anchor: at(11, 12), calendar: cal, locale: en)
        #expect(week.contains("Nov") && week.contains("9") && week.contains("15"))
        #expect(TodoCalendar.title(.month, anchor: at(9, 12), calendar: cal, locale: Locale(identifier: "zh-Hans")).contains("11"))

        #expect(TodoCalendar.weekdaySymbols(calendar: cal, narrow: false).first == "Mon")
        var sunday = cal
        sunday.firstWeekday = 1
        #expect(TodoCalendar.weekdaySymbols(calendar: sunday, narrow: false).first == "Sun")
        #expect(TodoCalendar.weekdaySymbols(calendar: cal, narrow: true).count == 7)
    }
}
