import Foundation

// The time axis of a day or a few days (#27122, the web's #27121, docs/assistant/todos.md "Calendar"): each timed to-do
// on its own line, an hour as tall as its most lines, a run of empty hours one thin band, the moment's line between what
// is already due and what is still to come. Pure: `TodoCalendarTimeline` draws what it says and reads a finger's time
// back through it.

/// The axis's sizes, in points at the text size and zoom shown.
nonisolated struct CalendarAxisMetrics: Equatable, Sendable {
    /// An hour's least height (pinched, #18857), and the height of each hour of an opened band.
    var hour: Double
    /// From a line's top to the next one's.
    var step: Double
    /// Above an hour's first line and below its last.
    var pad: Double
    /// A run of empty hours.
    var band: Double
    /// What the moment's hour has more: its line half of it below the line before it and above the line after it.
    var now: Double
    /// At most this many lines an hour of a day: past it, one fewer and the pill that says how many more.
    var lines: Int
    /// Under the last hour.
    var tail: Double
}

/// Where everything is on the axis, from its top.
nonisolated struct CalendarAxis: Equatable, Sendable {
    /// An hour, or a run of empty hours folded into a band.
    nonisolated struct Part: Equatable, Sendable, Identifiable {
        var hours: Range<Int>
        var band: Bool
        var top: Double
        var height: Double
        var id: Int { hours.lowerBound }
        var bottom: Double { top + height }
    }

    nonisolated struct Line: Equatable, Sendable {
        var entry: CalendarEntry
        var top: Double
    }

    /// The pill in an hour of a day with more to-dos than `CalendarAxisMetrics.lines`: how many it hides, and whether
    /// one of them is overdue (it is red then).
    nonisolated struct More: Equatable, Sendable {
        var hour: Int
        var top: Double
        var count: Int
        var overdue: Bool
    }

    var parts: [Part] = []
    /// Each day's lines and pills, in the order of the days.
    var lines: [[Line]] = []
    var more: [[More]] = []
    /// The moment's line, while its day is shown.
    var now: Double?
    var height: Double = 0

    /// The part an hour is in.
    func part(hour: Int) -> Part? {
        parts.first { $0.hours.contains(hour) }
    }

    /// The part at `y`, nil past the last.
    func part(at y: Double) -> Part? {
        parts.first { y >= $0.top && y < $0.bottom }
    }

    /// Where a moment `minutes` into the day is: its place in its hour (or its band), as far down as it is into it.
    func y(_ minutes: Double) -> Double {
        let m = min(max(minutes, 0), 24 * 60)
        guard let part = parts.first(where: { m >= Double($0.hours.lowerBound * 60) && m < Double($0.hours.upperBound * 60) }) else {
            return parts.last?.bottom ?? 0
        }
        let span = Double(part.hours.count * 60)
        return part.top + (m - Double(part.hours.lowerBound * 60)) / span * part.height
    }

    /// The moment at `y`: as far into its hour (or its band) as `y` is down it; the day's start above the axis, its
    /// end below.
    func minutes(_ y: Double) -> Double {
        guard let first = parts.first, y > first.top else { return 0 }
        guard let part = part(at: y) else { return 24 * 60 }
        let span = Double(part.hours.count * 60)
        return Double(part.hours.lowerBound * 60) + (y - part.top) / part.height * span
    }
}

/// An hour of a day on the axis: its lines due by the moment (in the moment's hour), the rest shown, and those the
/// pill stands for.
private nonisolated struct Cell {
    var before: [CalendarEntry]
    var after: [CalendarEntry]
    var hidden: [CalendarEntry]
}

nonisolated extension TodoCalendar {
    /// The hour of the day `date` is in, 0 to 23: its minutes from the day's start (a day of a clock change runs on).
    static func hourSlot(_ date: Date, in day: Date, calendar: Calendar) -> Int {
        min(max(Int((minutes(date, in: day, calendar: calendar) / 60).rounded(.down)), 0), 23)
    }

    /// The axis of `days` (#27122): `todos`' timed lines and the phone's timed `events` (#18857, an hour one covers is
    /// not empty), the moment `now` when its day is shown, the hours opened from their band (`opened`) and those whose
    /// to-dos are all shown past the least (`whole`).
    ///
    /// An hour is as tall as the day shown with the most lines in it: `pad`, a `step` a line, `pad`, and `hour` at the
    /// least; the moment's hour `now` more. Lines stack in the drawing order; past `lines` in a day, one fewer and a
    /// pill. A run of hours with nothing in any day shown is one band, never the moment's hour. In its hour the lines
    /// due by the moment's time of day (on each day shown) stack above its line and the rest below; the line is where
    /// it falls, moved only as far as they need (the web's `planAxis`, #27121).
    static func axis(days: [Date], todos: [CalendarEntry], events: [CalendarEntry] = [], now: Date,
                     opened: Set<Int> = [], whole: Set<Int> = [], metrics m: CalendarAxisMetrics,
                     calendar: Calendar) -> CalendarAxis {
        let today = days.firstIndex { calendar.isDate($0, inSameDayAs: now) }
        let nowHour = today.map { hourSlot(now, in: days[$0], calendar: calendar) }
        // each day's timed to-dos by hour, in the drawing order
        let byHour: [[[CalendarEntry]]] = days.map { day in
            var hours = Array(repeating: [CalendarEntry](), count: 24)
            for e in on(day, todos, calendar: calendar) where !e.allDay {
                hours[hourSlot(e.start, in: day, calendar: calendar)].append(e)
            }
            return hours
        }
        var busy = Array(repeating: false, count: 24)
        for day in days {
            for e in on(day, events, calendar: calendar) where !e.allDay {
                let start = max(minutes(e.start, in: day, calendar: calendar), 0)
                let end = min(minutes(e.end ?? e.start, in: day, calendar: calendar), 24 * 60)
                let first = min(Int((start / 60).rounded(.down)), 23)
                let last = max(first, min(Int((end / 60).rounded(.up)) - 1, 23))
                for h in first...last { busy[h] = true }
            }
        }
        // each day's hours: the lines shown, those due by the moment's time of day apart in its hour (on every day
        // shown, so the week's lines meet its faint line where they should), and those left for the pill
        let nowAt = today.map { minutes(now, in: days[$0], calendar: calendar) }
        let cells: [[Cell]] = zip(days, byHour).map { day, hours in
            hours.enumerated().map { h, all in
                let fits = all.count <= m.lines || whole.contains(h)
                let shown = fits ? all : Array(all.prefix(m.lines - 1))
                // due by the moment's minute (its tick is the minute's start): already due
                let before = h == nowHour ? shown.filter { minutes($0.start, in: day, calendar: calendar) <= (nowAt ?? 0) } : []
                return Cell(before: before, after: Array(shown.dropFirst(before.count)), hidden: fits ? [] : Array(all.dropFirst(shown.count)))
            }
        }
        func most(_ h: Int, _ n: (Cell) -> Int) -> Int { cells.map { n($0[h]) }.max() ?? 0 }
        let above = nowHour.map { most($0) { $0.before.count } } ?? 0
        let below = nowHour.map { most($0) { $0.after.count + ($0.hidden.isEmpty ? 0 : 1) } } ?? 0
        func slots(_ h: Int) -> Int { h == nowHour ? above + below : most(h) { $0.before.count + $0.after.count + ($0.hidden.isEmpty ? 0 : 1) } }

        var parts: [CalendarAxis.Part] = []
        var y = 0.0
        var h = 0
        func empty(_ h: Int) -> Bool { h != nowHour && !opened.contains(h) && !busy[h] && slots(h) == 0 }
        while h < 24 {
            if empty(h) {
                var end = h
                while end < 24 && empty(end) { end += 1 }
                parts.append(.init(hours: h..<end, band: true, top: y, height: m.band))
                y += m.band
                h = end
            } else {
                let height = max(m.hour, 2 * m.pad + m.step * Double(slots(h))) + (h == nowHour ? m.now : 0)
                parts.append(.init(hours: h..<(h + 1), band: false, top: y, height: height))
                y += height
                h += 1
            }
        }

        // the moment's line where it falls in its hour, kept half its room from the lines before it and after it
        var nowY: Double?
        if let nowHour, let nowAt, let part = parts.first(where: { $0.id == nowHour }) {
            let highest = part.top + m.pad + m.step * Double(above) + m.now / 2
            let lowest = part.bottom - m.pad - m.step * Double(below) - m.now / 2
            nowY = min(max(part.top + (nowAt - Double(nowHour * 60)) / 60 * part.height, highest), lowest)
        }

        var lines: [[CalendarAxis.Line]] = []
        var more: [[CalendarAxis.More]] = []
        for hours in cells {
            var mine: [CalendarAxis.Line] = []
            var pills: [CalendarAxis.More] = []
            for part in parts where !part.band {
                let cell = hours[part.id]
                var top = part.top + m.pad
                for e in cell.before {
                    mine.append(.init(entry: e, top: top))
                    top += m.step
                }
                if part.id == nowHour, let nowY { top = nowY + m.now / 2 }
                for e in cell.after {
                    mine.append(.init(entry: e, top: top))
                    top += m.step
                }
                if !cell.hidden.isEmpty {
                    pills.append(.init(hour: part.id, top: top, count: cell.hidden.count,
                                       overdue: cell.hidden.contains { $0.overdue && !$0.done }))
                }
            }
            lines.append(mine)
            more.append(pills)
        }
        return CalendarAxis(parts: parts, lines: lines, more: more, now: nowY, height: y + m.tail)
    }
}
