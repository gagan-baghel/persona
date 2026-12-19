import Foundation

public enum CronField: Int, CaseIterable, Equatable, Sendable {
    case minute, hour, dayOfMonth, month, dayOfWeek

    fileprivate var bounds: ClosedRange<Int> {
        switch self {
        case .minute: 0...59
        case .hour: 0...23
        case .dayOfMonth: 1...31
        case .month: 1...12
        case .dayOfWeek: 0...6
        }
    }

    fileprivate func number(_ source: Substring) -> Int? {
        switch self {
        case .month:
            if let index = CronValidator.monthNames.firstIndex(of: source.lowercased()) { return index + 1 }
        case .dayOfWeek:
            if let index = CronValidator.weekdayNames.firstIndex(of: source.lowercased()) { return index }
        default: break
        }
        return Int(source)
    }
}

public enum CronValidationError: Error, Equatable, Sendable {
    case empty
    case embeddedTimeZone
    case elapsedIntervalAlias
    case unsupportedAlias
    case fieldCount(Int)
    case invalidField(CronField)
    case tooFrequent(gap: Int, minimum: Int)
    case noMatchingDate
}

/// Local edit feedback for the scheduled-task policy in server/internal/cronrule.
/// The hub still validates saves and owns the calendar preview in the owner's time zone.
enum CronValidator {
    static let minimumGap = 5
    static let monthNames = ["jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"]
    static let weekdayNames = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"]
    private static let aliases = [
        "@yearly": "0 0 1 1 *", "@annually": "0 0 1 1 *",
        "@monthly": "0 0 1 * *", "@weekly": "0 0 * * 0",
        "@daily": "0 0 * * *", "@midnight": "0 0 * * *", "@hourly": "0 * * * *"
    ]

    private struct Field {
        var values = Set<Int>()
        var wildcard = false
    }

    static func problem(in written: [Substring], after date: Date) -> CronValidationError? {
        guard let first = written.first?.lowercased() else { return .empty }
        if first.hasPrefix("tz=") || first.hasPrefix("cron_tz=") { return .embeddedTimeZone }

        let fields: [Substring]
        if first.hasPrefix("@") {
            if first == "@every" { return .elapsedIntervalAlias }
            guard written.count == 1, let alias = aliases[first] else { return .unsupportedAlias }
            fields = alias.split(separator: " ")
        } else {
            fields = written
        }
        guard fields.count == 5 else { return .fieldCount(fields.count) }
        var parsed: [Field] = []
        for kind in CronField.allCases {
            guard let field = parse(fields[kind.rawValue], as: kind) else { return .invalidField(kind) }
            parsed.append(field)
        }
        let minutes = parsed[0].values.sorted()
        let hours = parsed[1].values
        var gap = zip(minutes, minutes.dropFirst()).map { $1 - $0 }.min() ?? 1440
        if hours.contains(where: { hours.contains(($0 + 1) % 24) }),
           let firstMinute = minutes.first, let lastMinute = minutes.last {
            gap = min(gap, 60 - lastMinute + firstMinute)
        }
        if gap < minimumGap { return .tooFrequent(gap: gap, minimum: minimumGap) }
        return hasMatchingDate(parsed, after: date) ? nil : .noMatchingDate
    }

    private static func parse(_ source: Substring, as kind: CronField) -> Field? {
        let field = kind == .dayOfWeek ? normalizeSunday(source) : String(source)
        var parsed = Field(wildcard: field.hasPrefix("*"))
        for item in field.split(separator: ",") {
            let parts = item.split(separator: "/", omittingEmptySubsequences: false)
            guard parts.count <= 2, let range = parts.first else { return nil }
            let step = parts.count == 2 ? Int(parts[1]) : 1
            guard let step, step > 0 else { return nil }
            let bounds = range.split(separator: "-", omittingEmptySubsequences: false)
            guard let low = bounds.first else { return nil }
            let start: Int
            let end: Int
            if low == "*" || low == "?" {
                start = kind.bounds.lowerBound
                end = kind.bounds.upperBound
                parsed.wildcard = parsed.wildcard || step == 1
            } else {
                guard let first = kind.number(low), bounds.count <= 2 else { return nil }
                start = first
                if bounds.count == 2 {
                    guard let last = kind.number(bounds[1]) else { return nil }
                    end = last
                } else {
                    end = parts.count == 2 ? kind.bounds.upperBound : first
                }
            }
            guard kind.bounds.contains(start), kind.bounds.contains(end), start <= end else { return nil }
            for value in start...end where (value - start).isMultiple(of: step) {
                parsed.values.insert(value)
            }
        }
        return parsed.values.isEmpty ? nil : parsed
    }

    private static func normalizeSunday(_ field: Substring) -> String {
        field.split(separator: ",").map { part in
            if part == "7" { return "0" }
            if part.hasSuffix("-7"), !part.contains("/") { return String(part.dropLast(2)) + "-6,0" }
            return String(part)
        }.joined(separator: ",")
    }

    private static func hasMatchingDate(_ fields: [Field], after date: Date) -> Bool {
        // Match the hub's UTC validity check, including the finite search horizon near skipped leap days.
        // The editor does not use these dates as a next-run preview.
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = .gmt
        let start = calendar.dateComponents([.year, .month, .day, .hour, .minute], from: date.addingTimeInterval(60))
        guard let year = start.year, let month = start.month, let day = start.day,
              let hour = start.hour, let minute = start.minute,
              let lastHour = fields[1].values.max(), let lastMinute = fields[0].values.max() else { return false }

        let months = fields[3].values.sorted()
        let monthDays = fields[2]
        let weekdays = fields[4]
        let matchBoth = monthDays.wildcard || weekdays.wildcard
        for candidateYear in year...(year + 5) {
            for candidateMonth in months {
                if candidateYear == year, candidateMonth < month { continue }
                guard let first = calendar.date(from: DateComponents(year: candidateYear, month: candidateMonth, day: 1)),
                      let daysInMonth = calendar.range(of: .day, in: .month, for: first) else { continue }
                let weekdayOfFirst = calendar.component(.weekday, from: first) - 1
                for candidateDay in daysInMonth {
                    if candidateYear == year, candidateMonth == month {
                        if candidateDay < day { continue }
                        if candidateDay == day, lastHour * 60 + lastMinute < hour * 60 + minute { continue }
                    }
                    let dayMatches = monthDays.values.contains(candidateDay)
                    let weekdayMatches = weekdays.values.contains((weekdayOfFirst + candidateDay - 1) % 7)
                    if matchBoth ? (dayMatches && weekdayMatches) : (dayMatches || weekdayMatches) { return true }
                }
            }
        }
        return false
    }
}
