#if os(iOS) && canImport(PersonaNavigationSchedules)
import PersonaNavigationSchedules
import SwiftUI

/// Visual preset and custom Cron editor for Scheduled Tasks.
/// Preserves arbitrary saved expressions untouched until the user explicitly changes a preset or edits the expression text.
struct CronScheduleEditorView: View {
    @Binding var cron: String
    var model: CronScheduleEditorModel
    let canAuthor: Bool
    let savedCronText: String?
    let apiProvider: () -> APIClient?

    var body: some View {
        if canAuthor {
            authoringControls
        } else {
            readOnlySummary
        }
    }

    @ViewBuilder private var readOnlySummary: some View {
        LabeledContent(String(localized: "Cron Expression")) {
            Text(verbatim: cron)
                .font(Theme.Font.code)
                .textSelection(.enabled)
        }
        if let savedCronText, !savedCronText.isEmpty {
            Text(savedCronText)
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
        }
    }

    @ViewBuilder private var authoringControls: some View {
        Picker(String(localized: "Frequency [Cron Editor]", defaultValue: "Frequency", comment: "Cron schedule frequency picker label"),
               selection: frequencyBinding) {
            ForEach(CronPresetKind.allCases) { kind in
                Text(CronScheduleText.kindTitle(kind)).tag(kind)
            }
        }
        .accessibilityIdentifier("cron-frequency-picker")

        if let preset = model.preset {
            presetControls(preset)
            Text(CronScheduleText.summary(for: preset))
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("cron-preset-summary")
        } else if model.localValidationError == nil {
            Text(String(localized: "Custom Cron rule. Your expression is kept as written unless you pick a preset above."))
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .accessibilityIdentifier("cron-custom-hint")
        }

        if let presetError = model.presetError {
            Label(CronScheduleText.presetErrorMessage(presetError), systemImage: Theme.Icon.error)
                .font(Theme.Font.caption)
                .foregroundStyle(Theme.danger)
                .accessibilityIdentifier("cron-preset-error")
        }

        DisclosureSection(isExpanded: Bindable(model).advancedExpanded) {
            advancedExpressionFields
        } label: {
            HStack(spacing: Theme.Space.s) {
                Text(String(localized: "Cron Expression"))
                    .font(Theme.Font.body)
                    .lineLimit(1)
                Spacer(minLength: Theme.Space.s)
                Text(verbatim: cron)
                    .font(Theme.Font.code)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .truncationMode(.middle)
            }
        }
        .accessibilityIdentifier("cron-advanced-disclosure")

        previewSection
    }

    @ViewBuilder private func presetControls(_ preset: CronPreset) -> some View {
        switch preset {
        case .daily(let time):
            wallClockPicker(time: time) { nextTime in
                apply(.daily(nextTime))
            }
        case .weekdays(let time):
            wallClockPicker(time: time) { nextTime in
                apply(.weekdays(nextTime))
            }
        case .weekly(let time, let weekdays):
            wallClockPicker(time: time) { nextTime in
                apply(.weekly(nextTime, weekdays))
            }
            CronWeekdayRow(selected: weekdays) { nextDays in
                apply(.weekly(time, nextDays))
            }
        case .monthly(let time, let day):
            wallClockPicker(time: time) { nextTime in
                apply(.monthly(nextTime, day: day))
            }
            Picker(String(localized: "Day of Month [Cron Editor]", defaultValue: "Day of Month", comment: "Monthly Cron day picker label"),
                   selection: Binding(
                    get: { day },
                    set: { apply(.monthly(time, day: $0)) }
                   )) {
                ForEach(1...31, id: \.self) { candidate in
                    Text(String(localized: "Day %lld [Cron Month Day]", defaultValue: "Day \(candidate)", comment: "Day of month option in Cron editor"))
                        .monospacedDigit()
                        .tag(candidate)
                }
            }
            .accessibilityIdentifier("cron-month-day-picker")
            if day >= 29 {
                Text(String(localized: "Months without day \(day) are skipped."))
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }
        case .interval(let interval):
            intervalControls(interval)
        }
    }

    private func wallClockPicker(time: CronTime, onChange: @escaping (CronTime) -> Void) -> some View {
        let zone = model.previewTimeZone
        let binding = Binding<Date>(
            get: {
                var calendar = Calendar(identifier: .gregorian)
                calendar.timeZone = zone
                return calendar.date(bySettingHour: time.hour, minute: time.minute, second: 0, of: .now) ?? .now
            },
            set: { date in
                var calendar = Calendar(identifier: .gregorian)
                calendar.timeZone = zone
                let c = calendar.dateComponents([.hour, .minute], from: date)
                if let next = CronTime(hour: c.hour ?? 0, minute: c.minute ?? 0) {
                    onChange(next)
                }
            }
        )
        return DatePicker(String(localized: "Time"), selection: binding, displayedComponents: .hourAndMinute)
            .environment(\.timeZone, zone)
            .accessibilityIdentifier("cron-time-picker")
    }

    @ViewBuilder private func intervalControls(_ interval: CronInterval) -> some View {
        let unitBinding = Binding<CronIntervalUnit>(
            get: {
                switch interval {
                case .minutes: .minutes
                case .hours: .hours
                }
            },
            set: { nextUnit in
                switch nextUnit {
                case .minutes: apply(.interval(.minutes(15)))
                case .hours: apply(.interval(.hours(1, minute: 0)))
                }
            }
        )
        SegmentedChoice(
            String(localized: "Step Unit [Cron Editor]", defaultValue: "Step Unit", comment: "Cron step unit segmented control"),
            CronIntervalUnit.allCases.map { (value: $0, label: CronScheduleText.intervalUnitTitle($0)) },
            selection: unitBinding
        )
        .accessibilityIdentifier("cron-interval-unit")

        switch interval {
        case .minutes(let step):
            let options = Array(Set(CronScheduleText.minuteSteps + [step])).sorted()
            Picker(String(localized: "Every [Cron Minutes]", defaultValue: "Every", comment: "Cron minute step picker label"),
                   selection: Binding(get: { step }, set: { apply(.interval(.minutes($0))) })) {
                ForEach(options, id: \.self) { value in
                    Text(String(localized: "Every \(value) minutes")).tag(value)
                }
            }
            .accessibilityIdentifier("cron-minute-step-picker")
        case .hours(let hours, let minute):
            let options = Array(Set(CronScheduleText.hourSteps + [hours])).sorted()
            Picker(String(localized: "Every [Cron Hours]", defaultValue: "Every", comment: "Cron hour step picker label"),
                   selection: Binding(get: { hours }, set: { apply(.interval(.hours($0, minute: minute))) })) {
                ForEach(options, id: \.self) { value in
                    Text(String(localized: "Every \(value) hours")).tag(value)
                }
            }
            .accessibilityIdentifier("cron-hour-step-picker")
            Picker(String(localized: "At Minute [Cron Hours]", defaultValue: "At Minute", comment: "Minute past the hour picker for Cron hourly step"),
                   selection: Binding(get: { minute }, set: { apply(.interval(.hours(hours, minute: $0))) })) {
                ForEach(0..<60, id: \.self) { m in
                    Text(verbatim: String(format: ":%02d", m))
                        .monospacedDigit()
                        .tag(m)
                }
            }
            .accessibilityIdentifier("cron-hour-minute-picker")
        }

        Text(String(localized: "Runs at fixed clock boundaries (5-minute minimum). For elapsed intervals counting from save time, use Interval above."))
            .font(Theme.Font.caption)
            .foregroundStyle(.secondary)
    }

    @ViewBuilder private var advancedExpressionFields: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            TextField(CronScheduleText.defaultExpression, text: rawExpressionBinding)
                .font(Theme.Font.code)
                .monospacedDigit()
                .autocorrectionDisabled()
                .textInputAutocapitalization(.never)
                .accessibilityIdentifier("cron-expression-field")

            if let error = model.localValidationError {
                Label(CronScheduleText.validationMessage(error), systemImage: Theme.Icon.error)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.danger)
                    .accessibilityIdentifier("cron-validation-error")
            } else {
                Text(String(localized: "5 fields: minute, hour, day, month, weekday"))
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }

            FlowLayoutRow(spacing: Theme.Space.xs) {
                ForEach(CronScheduleText.examples) { example in
                    let selected = cron.trimmingCharacters(in: .whitespacesAndNewlines) == example.expression
                    Button {
                        Haptics.tap()
                        cron = example.expression
                        model.updateExpression(example.expression, canAuthor: canAuthor, api: apiProvider())
                    } label: {
                        Chip(text: example.label, look: selected ? .tint(Theme.accent) : .neutral)
                    }
                    .buttonStyle(.borderless)
                    .accessibilityIdentifier("cron-example-\(example.expression)")
                }
            }
        }
        .padding(.vertical, Theme.Space.xs)
    }

    @ViewBuilder private var previewSection: some View {
        if model.localValidationError != nil {
            EmptyView()
        } else if model.isChecking {
            HStack(spacing: Theme.Space.s) {
                ProgressView()
                    .controlSize(.small)
                Text(String(localized: "Checking schedule on hub…"))
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }
            .accessibilityIdentifier("cron-preview-checking")
        } else if let previewError = model.previewError {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                Label(previewError, systemImage: Theme.Icon.error)
                    .font(Theme.Font.caption)
                    .foregroundStyle(Theme.danger)
                Button {
                    Haptics.tap()
                    model.retryPreview(canAuthor: canAuthor, api: apiProvider())
                } label: {
                    Text(String(localized: "Retry Check [Cron Editor]", defaultValue: "Retry Check", comment: "Retry Cron preview request"))
                        .font(Theme.Font.captionMedium)
                        .lineLimit(1)
                }
                .buttonStyle(.borderless)
                .accessibilityIdentifier("cron-preview-retry")
            }
            .accessibilityIdentifier("cron-preview-error")
        } else if let preview = model.preview {
            VStack(alignment: .leading, spacing: Theme.Space.xs) {
                if !preview.text.isEmpty {
                    Text(preview.text)
                        .font(Theme.Font.secondaryMedium)
                        .foregroundStyle(.primary)
                        .accessibilityIdentifier("cron-preview-text")
                }
                if !preview.timezone.isEmpty {
                    Text(String(localized: "Next runs (\(preview.timezone))"))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .accessibilityIdentifier("cron-preview-timezone")
                }
                ForEach(preview.nextRuns, id: \.self) { run in
                    Text(CronScheduleText.formatRun(run, timezone: preview.timezone))
                        .font(Theme.Font.caption)
                        .foregroundStyle(.secondary)
                        .monospacedDigit()
                }
            }
            .padding(.vertical, Theme.Space.xxs)
            .accessibilityElement(children: .contain)
            .accessibilityIdentifier("cron-preview-card")
        }
    }

    private var frequencyBinding: Binding<CronPresetKind> {
        Binding(
            get: { model.activeKind },
            set: { nextKind in
                Haptics.tap()
                if let compiled = model.selectKind(nextKind, canAuthor: canAuthor, api: apiProvider()) {
                    cron = compiled
                }
            }
        )
    }

    private var rawExpressionBinding: Binding<String> {
        Binding(
            get: { cron },
            set: { nextValue in
                cron = nextValue
                model.updateExpression(nextValue, canAuthor: canAuthor, api: apiProvider())
            }
        )
    }

    private func apply(_ preset: CronPreset) {
        Haptics.tap()
        if let compiled = model.applyPreset(preset, canAuthor: canAuthor, api: apiProvider()) {
            cron = compiled
        }
    }
}

/// Seven weekday toggle buttons (Mon = 1 … Sun = 7) for weekly Cron presets.
private struct CronWeekdayRow: View {
    let selected: [CronWeekday]
    let onChange: ([CronWeekday]) -> Void

    private var activeSet: Set<CronWeekday> { Set(selected) }

    var body: some View {
        HStack(spacing: Theme.Space.flush) {
            ForEach(CronWeekday.allCases, id: \.rawValue) { weekday in
                let isSelected = activeSet.contains(weekday)
                let label = AssistantScheduleText.dayNames[weekday.rawValue - 1]
                Button {
                    var next = activeSet
                    if isSelected {
                        next.remove(weekday)
                    } else {
                        next.insert(weekday)
                    }
                    onChange(CronWeekday.allCases.filter { next.contains($0) })
                } label: {
                    Text(label)
                        .font(Theme.Font.secondaryStrong)
                        .foregroundStyle(isSelected ? Color.white : Color.primary)
                        .scaledFrame(width: Theme.Size.wellXL, height: Theme.Size.wellXL)
                        .background(Circle().fill(isSelected ? AnyShapeStyle(Theme.accent) : AnyShapeStyle(Theme.Fill.chip)))
                        .lineLimit(1)
                }
                .buttonStyle(.plain)
                .accessibilityLabel(label)
                .accessibilityAddTraits(isSelected ? .isSelected : [])
                .accessibilityIdentifier("cron-weekday-\(weekday.rawValue)")
                .frame(maxWidth: .infinity)
            }
        }
        .padding(.vertical, Theme.Space.xs)
    }
}
#endif
