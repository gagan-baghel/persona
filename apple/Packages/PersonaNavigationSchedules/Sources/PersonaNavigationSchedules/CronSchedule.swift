import Foundation

/// A time on the hub owner's wall clock. It has no device time zone or date.
public struct CronTime: Equatable, Sendable {
    public let hour: Int
    public let minute: Int

    public init?(hour: Int, minute: Int) {
        guard (0...23).contains(hour), (0...59).contains(minute) else { return nil }
        self.hour = hour
        self.minute = minute
    }
}

public enum CronWeekday: Int, CaseIterable, Equatable, Sendable {
    case monday = 1, tuesday, wednesday, thursday, friday, saturday, sunday
}

public enum CronInterval: Equatable, Sendable {
    case minutes(Int)
    case hours(Int, minute: Int)
}

public enum CronPresetError: Error, Equatable, Sendable {
    case weekdaysRequired
    case invalidMonthDay
    case invalidInterval
}

/// The patterns the visual editor can author without approximating a rule.
public enum CronPreset: Equatable, Sendable {
    case daily(CronTime)
    case weekdays(CronTime)
    case weekly(CronTime, [CronWeekday])
    case monthly(CronTime, day: Int)
    /// Wall-clock steps. Elapsed intervals use the separate scheduled-task interval mode.
    case interval(CronInterval)

    public func compile() throws(CronPresetError) -> String {
        switch self {
        case .daily(let time):
            return "\(time.minute) \(time.hour) * * *"
        case .weekdays(let time):
            return "\(time.minute) \(time.hour) * * 1-5"
        case .weekly(let time, let weekdays):
            let days = Set(weekdays.map(\.rawValue)).sorted().map(String.init)
            guard !days.isEmpty else { throw .weekdaysRequired }
            return "\(time.minute) \(time.hour) * * \(days.joined(separator: ","))"
        case .monthly(let time, let day):
            guard (1...31).contains(day) else { throw .invalidMonthDay }
            return "\(time.minute) \(time.hour) \(day) * *"
        case .interval(.minutes(let minutes)):
            guard Self.supportsMinuteStep(minutes) else { throw .invalidInterval }
            return "*/\(minutes) * * * *"
        case .interval(.hours(let hours, let minute)):
            guard Self.supportsHourStep(hours), (0...59).contains(minute) else { throw .invalidInterval }
            let hour = hours == 1 ? "*" : "*/\(hours)"
            return "\(minute) \(hour) * * *"
        }
    }

    private static func supportsMinuteStep(_ value: Int) -> Bool {
        (CronValidator.minimumGap..<60).contains(value) && 60.isMultiple(of: value)
    }

    private static func supportsHourStep(_ value: Int) -> Bool {
        (1..<24).contains(value) && 24.isMultiple(of: value)
    }

    private static func canonicalInteger(_ value: Substring) -> Int? {
        guard let number = Int(value), String(number) == value else { return nil }
        return number
    }

    private static func step(_ field: Substring) -> Int? {
        guard field.hasPrefix("*/") else { return nil }
        return canonicalInteger(field.dropFirst(2))
    }

    static func recognize(_ fields: [Substring]) -> Self? {
        guard fields.count == 5, fields[3] == "*" else { return nil }
        let (minute, hour, day, weekday) = (fields[0], fields[1], fields[2], fields[4])
        if day == "*", weekday == "*" {
            if let minutes = step(minute), hour == "*", supportsMinuteStep(minutes) {
                return .interval(.minutes(minutes))
            }
            if let minute = canonicalInteger(minute), let hours = hour == "*" ? 1 : step(hour), supportsHourStep(hours) {
                return .interval(.hours(hours, minute: minute))
            }
        }
        guard let m = canonicalInteger(minute), let h = canonicalInteger(hour),
              let time = CronTime(hour: h, minute: m) else { return nil }
        if day != "*" {
            guard weekday == "*", let number = canonicalInteger(day) else { return nil }
            return .monthly(time, day: number)
        }
        if weekday == "*" { return .daily(time) }
        if weekday == "1-5" { return .weekdays(time) }
        var days: [CronWeekday] = []
        for field in weekday.split(separator: ",", omittingEmptySubsequences: false) {
            guard let number = canonicalInteger(field),
                  let next = CronWeekday(rawValue: number == 0 ? 7 : number),
                  next.rawValue > (days.last?.rawValue ?? 0) else { return nil }
            days.append(next)
        }
        return .weekly(time, days)
    }
}

public enum CronDescription: Equatable, Sendable {
    case preset(CronPreset)
    case custom
    case invalid(CronValidationError)
}

public struct CronSchedule: Equatable, Sendable {
    /// The exact input, including aliases, named fields and whitespace.
    public let expression: String
    /// A presentation state with arguments for the app's localization catalog.
    public let description: CronDescription

    public init(expression: String, referenceDate: Date = .now) {
        self.expression = expression
        let fields = expression.split(whereSeparator: \.isWhitespace)
        if let error = CronValidator.problem(in: fields, after: referenceDate) {
            description = .invalid(error)
        } else if let preset = CronPreset.recognize(fields) {
            description = .preset(preset)
        } else {
            description = .custom
        }
    }

    public init(preset: CronPreset) throws(CronPresetError) {
        self.init(expression: try preset.compile())
    }

    public var validatedExpression: String? {
        if case .invalid = description { return nil }
        return expression
    }
}
