import PersonaWire
import SwiftUI

/// Settings › Weekly Review (docs/assistant/weekly-review.md "Settings"): whether Persona prepares a review on its own
/// each week and when, what it may read, Review My Week, and the kept reviews, each opening the presenter.
struct WeeklyReviewSettingsView: View {
    @State private var model = WeeklyReviewModel()
    @State private var opened: WeeklyReviewID?

    var body: some View {
        let active = WeeklyReviewModule.isActive
        SettingsForm {
            if active {
                Section {
                    Text("Persona looks back over your last seven days: what got done, what hasn’t moved, where the work went and when you were busy.")
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                }
            }
            if active, let settings = model.settings {
                WeeklyReviewScheduleSection(settings: settings, saving: model.saving) { next in Task { await model.save(next) } }
                WeeklyReviewCallSection(settings: settings, saving: model.saving) { next in Task { await model.save(next) } }
                WeeklyReviewSourcesSection(settings: settings, saving: model.saving) { next in Task { await model.save(next) } }
            } else if let error = model.loadError {
                Section {
                    Text(error).foregroundStyle(.secondary)
                    Button(String(localized: "Retry")) { Task { await model.load(active: active) } }
                }
            } else if model.reviews == nil {
                Section { ProgressView().frame(maxWidth: .infinity) }
            }
            Section {
                if active {
                    Button {
                        Task { opened = await model.start() }
                    } label: {
                        Label(String(localized: "Review My Week"), systemImage: Theme.Icon.run)
                    }
                    .disabled(model.starting)
                    .accessibilityIdentifier("weekly-review-start")
                }
                ForEach(model.reviews ?? [], id: \.id) { r in
                    Button { opened = r.id } label: { WeeklyReviewRow(review: r) }
                        .accessibilityIdentifier("weekly-review-row-\(r.id.rawValue)")
                }
                if model.reviews?.isEmpty == true {
                    Text("No reviews yet.").foregroundStyle(.secondary)
                }
            } header: {
                Text("Reviews")
            } footer: {
                if active, let error = model.saveError { Text(error) }
            }
        }
        .navigationTitle(String(localized: "Weekly Review"))
        .task(id: active) {
            await model.load(active: active)
            #if DEBUG
            if WeeklyReviewSample.presentsOnOpen, let sample = WeeklyReviewSample.current {
                WeeklyReviewSample.presentsOnOpen = false
                // Settings may still be sliding in as a sheet (iPad): a cover asked for then is dropped.
                try? await Task.sleep(for: .milliseconds(900))
                opened = sample.review.id
            }
            #endif
        }
        .task(id: WeeklyReviewLinks.shared.pending) {
            // A push's review (#19126): presented once the page is on screen (Settings may still be sliding in).
            guard let id = WeeklyReviewLinks.shared.pending else { return }
            try? await Task.sleep(for: .milliseconds(600))
            WeeklyReviewLinks.shared.pending = nil
            opened = id
        }
        .fullScreenCover(item: $opened) { id in
            WeeklyReviewPresenter(id: id) { opened = nil }
        }
    }
}

extension WeeklyReviewID: @retroactive Identifiable {
    public var id: String { rawValue }
}

/// Every week, the day and the time. The day and time wait for the switch.
private struct WeeklyReviewScheduleSection: View {
    let settings: WeeklyReviewSettings
    let saving: Bool
    let save: (WeeklyReviewSettings) -> Void

    var body: some View {
        Section {
            SettingsSwitchRow(title: String(localized: "Prepare a Review Every Week"), symbol: Theme.Icon.schedule,
                              titleLines: 2, accessibilityID: "weekly-review-enabled",
                              isOn: Binding(get: { settings.enabled }, set: { on in save(with { $0.enabled = on }) }))
            Picker(String(localized: "Day [Weekly Review]"), selection: Binding(get: { settings.weekday }, set: { d in save(with { $0.weekday = d }) })) {
                ForEach(1...7, id: \.self) { d in Text(WeeklyReviewText.weekday(d)).tag(d) }
            }
            .disabled(!settings.enabled || saving)
            DatePicker(String(localized: "Time"),
                       selection: Binding(get: { WeeklyReviewText.date(clock: settings.time) },
                                          set: { d in save(with { $0.time = WeeklyReviewText.clock(d) }) }),
                       displayedComponents: .hourAndMinute)
                .disabled(!settings.enabled || saving)
        } header: {
            Text("Every Week")
        } footer: {
            Text("Off by default. You can always review your week now, below.")
        }
    }

    private func with(_ change: (inout WeeklyReviewSettings) -> Void) -> WeeklyReviewSettings {
        var next = settings
        change(&next)
        return next
    }
}

/// What happens at a booked meeting's time (#19127): Persona calls the iPhone, or only sends a notification. Shown only
/// while the hub says (`call`): a hub from before refuses settings that carry it.
private struct WeeklyReviewCallSection: View {
    let settings: WeeklyReviewSettings
    let saving: Bool
    let save: (WeeklyReviewSettings) -> Void

    var body: some View {
        if let call = settings.call, WeeklyReviewCallMode.all.contains(call) {
            Section {
                Picker(String(localized: "At the Meeting Time"),
                       selection: Binding(get: { call }, set: { c in
                           var next = settings
                           next.call = c
                           save(next)
                       })) {
                    Text("Persona Calls You").tag(WeeklyReviewCallMode.ring)
                    Text("Notification Only").tag(WeeklyReviewCallMode.notify)
                }
                .disabled(saving)
                .accessibilityIdentifier("weekly-review-call-mode")
            } header: {
                Text("Review Meeting")
            } footer: {
                Text("When you book a time to go through a review, Persona calls your iPhone then. If you miss it, Persona doesn’t call again.")
            }
        }
    }
}

/// What the review may read, one switch a source.
private struct WeeklyReviewSourcesSection: View {
    let settings: WeeklyReviewSettings
    let saving: Bool
    let save: (WeeklyReviewSettings) -> Void

    var body: some View {
        Section {
            SettingsSwitchRow(title: String(localized: "To-dos"),
                              detail: String(localized: "Titles, projects, and when each was made, changed and finished"),
                              symbol: Theme.Icon.todo, accessibilityID: "weekly-review-source-todos",
                              isOn: Binding(get: { settings.sources.todos }, set: { on in
                                  var next = settings
                                  next.sources.todos = on
                                  save(next)
                              }))
            SettingsSwitchRow(title: String(localized: "When You Wrote to Persona"),
                              detail: String(localized: "Times only, never what you wrote"),
                              symbol: Theme.Icon.time, titleLines: 2, accessibilityID: "weekly-review-source-assistant",
                              isOn: Binding(get: { settings.sources.assistant }, set: { on in
                                  var next = settings
                                  next.sources.assistant = on
                                  save(next)
                              }))
            row(String(localized: "What You Wrote to Persona"),
                String(localized: "Your messages in Persona's conversations, except health ones"),
                Theme.Icon.conversation, "conversations", \.conversations)
            row(String(localized: "What the Agents Concluded"), String(localized: "The one line each Agent turn ends with"),
                Theme.Icon.agents, "agents", \.agents)
            row(String(localized: "Chats and Mail"), String(localized: "What your knowledge base keeps of them"),
                Theme.Icon.messages, "chats", \.chats)
            row(String(localized: "Projects and Meetings"),
                String(localized: "Project timelines and meeting minutes in your knowledge base"),
                Theme.Icon.knowledge, "knowledge", \.knowledge)
        } header: {
            Text("What the Review Reads")
        } footer: {
            Text("A source that is off is left out, and the review says so on its last page. What Persona reads is condensed each day into a few points by your model, and the review keeps only those points. Health data is never read.")
        }
    }

    /// One of the sources the day digests read.
    private func row(_ title: String, _ detail: String, _ symbol: String, _ id: String,
                     _ source: WritableKeyPath<WeeklyReviewSettingsSources, Bool>) -> some View {
        SettingsSwitchRow(title: title, detail: detail, symbol: symbol, titleLines: 2, accessibilityID: "weekly-review-source-\(id)",
                          isOn: Binding(get: { settings.sources[keyPath: source] }, set: { on in
                              var next = settings
                              next.sources[keyPath: source] = on
                              save(next)
                          }))
    }
}

/// A kept review: its title, its week, and Preparing or Failed when it is not ready.
private struct WeeklyReviewRow: View {
    let review: WeeklyReviewSummary

    var body: some View {
        HStack(spacing: Theme.Space.s) {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(review.title).foregroundStyle(.primary)
                Text(WeeklyReviewText.window(from: review.from, to: review.to))
                    .font(Theme.Font.caption)
                    .foregroundStyle(.secondary)
            }
            Spacer(minLength: Theme.Space.s)
            switch review.state {
            case .preparing:
                Text("Preparing").font(Theme.Font.caption).foregroundStyle(.secondary)
            case .failed:
                Text("Failed [Weekly Review]").font(Theme.Font.caption).foregroundStyle(Theme.danger)
            default:
                EmptyView()
            }
            ThemedIcon(Theme.Icon.disclosure).font(Theme.Font.captionStrong).foregroundStyle(.tertiary).accessibilityHidden(true)
        }
        .contentShape(.rect)
    }
}
