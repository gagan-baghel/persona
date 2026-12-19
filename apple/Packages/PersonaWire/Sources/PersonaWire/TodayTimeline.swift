import Foundation

/// One normalized schedule occurrence. IDs are stable and unique across sources.
public nonisolated struct OverviewScheduleItem: Hashable, Sendable, Identifiable {
    public enum Kind: Hashable, Sendable { case meeting, todo, routine, event }

    public enum Timing: Hashable, Sendable {
        case timed(start: Date, end: Date?)
        /// Pass local day boundaries with an exclusive end. A nil end marks a single day.
        case allDay(start: Date, end: Date?)

        public var start: Date {
            switch self {
            case let .timed(start, _), let .allDay(start, _): start
            }
        }
    }

    public let id: String
    public let title: String
    public let kind: Kind
    public let timing: Timing

    public init(id: String, title: String, kind: Kind, timing: Timing) {
        self.id = id
        self.title = title
        self.kind = kind
        self.timing = timing
    }

    func startsBefore(_ other: Self) -> Bool {
        (timing.start, id) < (other.timing.start, other.id)
    }
}

/// Local-day schedule order and the insertion position of the now line.
public nonisolated struct TodayTimeline: Hashable, Sendable {
    public let allDay: [OverviewScheduleItem]
    public let timed: [OverviewScheduleItem]
    /// Insert the line before this index in `timed`, or after the last row if it equals `timed.count`.
    public let nowIndex: Int

    public static func compute(_ items: [OverviewScheduleItem], now: Date, calendar: Calendar) -> Self {
        guard let day = calendar.dateInterval(of: .day, for: now) else {
            return Self(allDay: [], timed: [], nowIndex: 0)
        }

        func overlapsDay(start: Date, end: Date?) -> Bool {
            guard start < day.end else { return false }
            if start >= day.start { return true }
            return end.map { $0 > day.start } ?? false
        }

        var allDay: [OverviewScheduleItem] = []
        var timed: [OverviewScheduleItem] = []
        for item in items {
            switch item.timing {
            case let .timed(start, end) where overlapsDay(start: start, end: end):
                timed.append(item)
            case let .allDay(start, end) where overlapsDay(start: start, end: end):
                allDay.append(item)
            default:
                break
            }
        }
        timed.sort { $0.startsBefore($1) }
        allDay.sort { $0.startsBefore($1) }
        let nowIndex = timed.firstIndex { $0.timing.start > now } ?? timed.count
        return Self(allDay: allDay, timed: timed, nowIndex: nowIndex)
    }
}
