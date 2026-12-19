#if os(iOS) && canImport(PersonaNavigationSchedules)
import Foundation
import Observation
import PersonaNavigationSchedules

/// Authoritative preview returned by `GET /api/v1/assistant/tasks/cron?cron=...`.
nonisolated struct CronPreview: Decodable, Equatable, Sendable {
    var cron: String
    var text: String
    var timezone: String
    var nextRuns: [Date]

    enum CodingKeys: String, CodingKey {
        case cron, text, timezone
        case nextRuns = "next_runs"
    }

    init(cron: String, text: String, timezone: String, nextRuns: [Date]) {
        self.cron = cron
        self.text = text
        self.timezone = timezone
        self.nextRuns = nextRuns
    }

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        cron = try c.decodeIfPresent(String.self, forKey: .cron) ?? ""
        text = try c.decodeIfPresent(String.self, forKey: .text) ?? ""
        timezone = try c.decodeIfPresent(String.self, forKey: .timezone) ?? ""
        nextRuns = ((try? c.decodeIfPresent([Date].self, forKey: .nextRuns)) ?? nil)?.compactMap(\.realDate) ?? []
    }
}

/// Frequency categories offered by the visual Cron editor.
nonisolated enum CronPresetKind: String, CaseIterable, Identifiable, Sendable {
    case daily
    case weekdays
    case weekly
    case monthly
    case interval
    case custom

    var id: String { rawValue }

    static func of(_ description: CronDescription) -> CronPresetKind {
        switch description {
        case .preset(.daily): .daily
        case .preset(.weekdays): .weekdays
        case .preset(.weekly): .weekly
        case .preset(.monthly): .monthly
        case .preset(.interval): .interval
        case .custom, .invalid: .custom
        }
    }
}

/// Unit for wall-clock Cron step presets (distinct from scheduled tasks' elapsed `repeat: "interval"` mode).
nonisolated enum CronIntervalUnit: String, CaseIterable, Identifiable, Sendable {
    case minutes
    case hours

    var id: String { rawValue }
}

/// Quick Cron examples shown in the advanced expression drawer.
struct CronExampleRule: Identifiable, Equatable {
    let expression: String
    let label: String
    var id: String { expression }
}

/// Localized summaries, validation messages and wall-clock formatting for the visual Cron editor.
enum CronScheduleText {
    static let defaultExpression = "0 9 * * 1-5"
    static let minuteSteps = [5, 10, 15, 20, 30]
    static let hourSteps = [1, 2, 3, 4, 6, 8, 12]

    static var examples: [CronExampleRule] {
        [
            CronExampleRule(expression: "*/30 9-18 * * 1-5", label: String(localized: "Work hours every 30 min")),
            CronExampleRule(expression: "0 9 * * 1-5", label: String(localized: "Weekdays 09:00")),
            CronExampleRule(expression: "0 10 1 * *", label: String(localized: "1st of month 10:00")),
        ]
    }

    static func kindTitle(_ kind: CronPresetKind) -> String {
        switch kind {
        case .daily: String(localized: "Every Day")
        case .weekdays: String(localized: "Weekdays")
        case .weekly: String(localized: "Weekly [Cron Frequency]", defaultValue: "Weekly", comment: "Cron schedule frequency: weekly")
        case .monthly: String(localized: "Monthly [Cron Frequency]", defaultValue: "Monthly", comment: "Cron schedule frequency: monthly")
        case .interval: String(localized: "Clock Step [Cron Frequency]", defaultValue: "On the Clock", comment: "Cron schedule frequency: evenly spaced minute or hour clock steps")
        case .custom: String(localized: "Custom [Cron Frequency]", defaultValue: "Custom", comment: "Cron schedule frequency: custom expression")
        }
    }

    static func intervalUnitTitle(_ unit: CronIntervalUnit) -> String {
        switch unit {
        case .minutes: String(localized: "Minutes [Cron Step]", defaultValue: "Minutes", comment: "Cron step unit: minutes")
        case .hours: String(localized: "Hours [Cron Step]", defaultValue: "Hours", comment: "Cron step unit: hours")
        }
    }

    static func clock(_ time: CronTime) -> String {
        String(format: "%02d:%02d", time.hour, time.minute)
    }

    static func summary(for preset: CronPreset) -> String {
        switch preset {
        case .daily(let time):
            let clockText = clock(time)
            return String(localized: "Every day at \(clockText)")
        case .weekdays(let time):
            let clockText = clock(time)
            return String(localized: "Weekdays at \(clockText)")
        case .weekly(let time, let weekdays):
            let clockText = clock(time)
            let names = Set(weekdays.map(\.rawValue)).sorted().map { AssistantScheduleText.dayNames[$0 - 1] }
            let days = names.joined(separator: String(localized: "、", comment: "Separator between weekday names, e.g. Mon, Wed"))
            return String(localized: "Every \(days) at \(clockText)")
        case .monthly(let time, let day):
            let clockText = clock(time)
            return String(localized: "Day \(day) of each month at \(clockText)")
        case .interval(.minutes(let minutes)):
            return String(localized: "Every \(minutes) minutes on the clock")
        case .interval(.hours(let hours, let minute)):
            let minuteText = String(format: "%02d", minute)
            if hours == 1 {
                return String(localized: "Every hour at :\(minuteText)")
            }
            return String(localized: "Every \(hours) hours at :\(minuteText)")
        }
    }

    static func fieldName(_ field: CronField) -> String {
        switch field {
        case .minute: String(localized: "minute [Cron Field]", defaultValue: "minute", comment: "Cron field name: minute")
        case .hour: String(localized: "hour [Cron Field]", defaultValue: "hour", comment: "Cron field name: hour")
        case .dayOfMonth: String(localized: "day of month [Cron Field]", defaultValue: "day of month", comment: "Cron field name: day of month")
        case .month: String(localized: "month [Cron Field]", defaultValue: "month", comment: "Cron field name: month")
        case .dayOfWeek: String(localized: "day of week [Cron Field]", defaultValue: "day of week", comment: "Cron field name: day of week")
        }
    }

    static func validationMessage(_ error: CronValidationError) -> String {
        switch error {
        case .empty:
            return String(localized: "Enter a Cron expression.")
        case .embeddedTimeZone:
            return String(localized: "Remove the time zone prefix. Scheduled tasks always use your hub's time zone.")
        case .elapsedIntervalAlias:
            return String(localized: "Use the Interval tab for elapsed intervals instead of @every.")
        case .unsupportedAlias:
            return String(localized: "That @ alias isn't supported. Use 5 fields or @daily, @weekly, @monthly, @hourly.")
        case .fieldCount(let count):
            return String(localized: "A Cron expression needs 5 fields (found \(count)): minute, hour, day, month, weekday.")
        case .invalidField(let field):
            let name = fieldName(field)
            return String(localized: "Check the \(name) field in the Cron expression.")
        case .tooFrequent(let gap, let minimum):
            return String(localized: "Runs every \(gap) minutes, which is shorter than the \(minimum)-minute minimum.")
        case .noMatchingDate:
            return String(localized: "This Cron expression doesn't match any upcoming calendar date.")
        }
    }

    static func presetErrorMessage(_ error: CronPresetError) -> String {
        switch error {
        case .weekdaysRequired:
            String(localized: "Choose at least one day of the week.")
        case .invalidMonthDay:
            String(localized: "Choose a day of the month between 1 and 31.")
        case .invalidInterval:
            String(localized: "Choose an evenly spaced step of at least 5 minutes.")
        }
    }

    static func resolvedTimeZone(_ identifier: String?) -> TimeZone {
        guard let identifier, !identifier.isEmpty, identifier != "Local",
              let zone = TimeZone(identifier: identifier) else {
            return .current
        }
        return zone
    }

    /// Formats one upcoming run time in the hub preview's time zone with a 24-hour clock.
    static func formatRun(_ date: Date, timezone: String?) -> String {
        let zone = resolvedTimeZone(timezone)
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = zone
        let dayStyle = Date.FormatStyle(date: .abbreviated, time: .none, calendar: calendar, timeZone: zone)
            .weekday(.abbreviated).month(.abbreviated).day()
        let components = calendar.dateComponents([.hour, .minute], from: date)
        let hm = String(format: "%02d:%02d", components.hour ?? 0, components.minute ?? 0)
        return "\(dayStyle.format(date)) \(hm)"
    }
}

/// View model coordinating `CronSchedule` local validation, preset editing, and debounced hub previews.
@MainActor @Observable final class CronScheduleEditorModel {
    nonisolated struct ScopeKey: Equatable, Sendable {
        let group: String
        let manager: String?
        let url: URL
    }

    private static let emptySchedule = CronSchedule(expression: "")
    private static let defaultDebounce: Duration = .milliseconds(300)

    private(set) var expression = ""
    private(set) var savedExpression = ""
    private(set) var isCreating = false
    private(set) var schedule: CronSchedule = CronScheduleEditorModel.emptySchedule
    private(set) var preview: CronPreview?
    private(set) var previewError: String?
    private(set) var presetError: CronPresetError?
    private(set) var isChecking = false
    var advancedExpanded = false

    @ObservationIgnored private var matchedExpression: String?
    @ObservationIgnored private var matchedScope: ScopeKey?
    @ObservationIgnored private var activeScope: ScopeKey?
    @ObservationIgnored private var previewTask: Task<Void, Never>?
    @ObservationIgnored private var configured = false
    @ObservationIgnored var debounceDuration: Duration = CronScheduleEditorModel.defaultDebounce

    /// Trivial initializer (P3): no network, timers or parsing until configured in `.task` / user edits.
    init() {}

    nonisolated static func scopeKey(for api: APIClient?) -> ScopeKey? {
        guard let api else { return nil }
        return ScopeKey(group: api.group, manager: api.managerID ?? api.shownManager, url: api.config.url)
    }

    var localValidationError: CronValidationError? {
        if case .invalid(let error) = schedule.description { return error }
        return nil
    }

    var preset: CronPreset? {
        if case .preset(let preset) = schedule.description { return preset }
        return nil
    }

    var activeKind: CronPresetKind {
        CronPresetKind.of(schedule.description)
    }

    var previewTimeZone: TimeZone {
        CronScheduleText.resolvedTimeZone(preview?.timezone)
    }

    /// Initializes the editor with the task's saved expression without normalizing or rewriting it.
    func configure(initialExpression: String, savedExpression: String, isCreating: Bool, canAuthor: Bool, api: APIClient?) {
        let scope = Self.scopeKey(for: api)
        if configured && expression == initialExpression && self.savedExpression == savedExpression && activeScope == scope {
            return
        }
        configured = true
        self.savedExpression = savedExpression
        self.isCreating = isCreating
        expression = initialExpression
        schedule = CronSchedule(expression: initialExpression)
        presetError = nil
        if case .preset = schedule.description {
            advancedExpanded = false
        } else {
            advancedExpanded = true
        }
        schedulePreview(for: initialExpression, canAuthor: canAuthor, api: api, immediate: true)
    }

    /// Rebuilds `CronSchedule(expression:)` on raw text input and triggers a debounced hub preview when locally valid.
    func updateExpression(_ newExpression: String, canAuthor: Bool, api: APIClient?) {
        configured = true
        expression = newExpression
        presetError = nil
        schedule = CronSchedule(expression: newExpression)
        if case .preset = schedule.description {
            // Keep advanced drawer as user left it.
        } else {
            advancedExpanded = true
        }
        schedulePreview(for: newExpression, canAuthor: canAuthor, api: api, immediate: false)
    }

    /// Compiles an explicit preset edit via `CronSchedule(preset:)` and surfaces any `CronPresetError`.
    @discardableResult
    func applyPreset(_ nextPreset: CronPreset, canAuthor: Bool, api: APIClient?) -> String? {
        do {
            let compiled = try CronSchedule(preset: nextPreset)
            presetError = nil
            updateExpression(compiled.expression, canAuthor: canAuthor, api: api)
            return compiled.expression
        } catch {
            presetError = error
            return nil
        }
    }

    /// Switches to a visual preset kind using current wall-clock time when available, or opens Custom without rewriting.
    @discardableResult
    func selectKind(_ kind: CronPresetKind, canAuthor: Bool, api: APIClient?) -> String? {
        if kind == .custom {
            advancedExpanded = true
            presetError = nil
            return nil
        }
        if activeKind == kind {
            presetError = nil
            return nil
        }
        let currentTime: CronTime = switch preset {
        case .daily(let t), .weekdays(let t), .weekly(let t, _), .monthly(let t, _): t
        case .interval, .none: CronTime(hour: 9, minute: 0)!
        }
        let next: CronPreset = switch kind {
        case .daily: .daily(currentTime)
        case .weekdays: .weekdays(currentTime)
        case .weekly: .weekly(currentTime, [.monday])
        case .monthly: .monthly(currentTime, day: 1)
        case .interval: .interval(.hours(1, minute: 0))
        case .custom: .weekdays(currentTime)
        }
        advancedExpanded = false
        return applyPreset(next, canAuthor: canAuthor, api: api)
    }

    /// Retries the server preview for the current locally valid expression.
    func retryPreview(canAuthor: Bool, api: APIClient?) {
        schedulePreview(for: expression, canAuthor: canAuthor, api: api, immediate: true)
    }

    /// Whether Save may be enabled for the current Cron state and assistant scope.
    func canSave(isCronRepeat: Bool, canAuthor: Bool, currentAPI: APIClient?) -> Bool {
        guard isCronRepeat else { return true }
        guard canAuthor else {
            // Older hub without `task_cron`: allow saving non-schedule edits while preserving the original expression.
            return !expression.isEmpty && expression == savedExpression
        }
        guard schedule.validatedExpression != nil else { return false }
        if !isCreating && expression == savedExpression {
            return true
        }
        guard !isChecking, previewError == nil else { return false }
        let expectedScope = Self.scopeKey(for: currentAPI)
        return matchedExpression == expression && matchedScope == expectedScope
    }

    func cancel() {
        previewTask?.cancel()
        previewTask = nil
    }

    /// Waits for any in-flight preview request (used in unit tests).
    func waitForPreview() async {
        await previewTask?.value
    }

    private func schedulePreview(for raw: String, canAuthor: Bool, api: APIClient?, immediate: Bool) {
        previewTask?.cancel()
        previewTask = nil

        let scope = Self.scopeKey(for: api)
        activeScope = scope

        guard canAuthor, let valid = schedule.validatedExpression, let api, let scope else {
            preview = nil
            previewError = nil
            matchedExpression = nil
            matchedScope = nil
            isChecking = false
            return
        }

        if matchedExpression == raw && matchedScope == scope && preview != nil && previewError == nil {
            isChecking = false
            return
        }

        preview = nil
        previewError = nil
        matchedExpression = nil
        matchedScope = nil
        isChecking = true

        let delay = immediate ? Duration.zero : debounceDuration
        previewTask = Task {
            if delay > .zero {
                try? await Task.sleep(for: delay)
            }
            guard !Task.isCancelled else { return }
            do {
                let loaded = try await api.get("/api/v1/assistant/tasks/cron", query: ["cron": valid], as: CronPreview.self)
                guard !Task.isCancelled, self.expression == raw, self.activeScope == scope else { return }
                self.preview = loaded
                self.previewError = nil
                self.matchedExpression = raw
                self.matchedScope = scope
                self.isChecking = false
            } catch {
                guard !Task.isCancelled, self.expression == raw, self.activeScope == scope else { return }
                if let apiError = error as? APIError {
                    self.previewError = apiError.userMessage ?? apiError.message
                } else {
                    self.previewError = error.localizedDescription
                }
                self.preview = nil
                self.matchedExpression = nil
                self.matchedScope = nil
                self.isChecking = false
            }
        }
    }
}
#endif
