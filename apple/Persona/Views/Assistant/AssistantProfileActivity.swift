#if os(iOS)
import SwiftUI

struct AssistantProfileActivity: View {
    @Environment(AppModel.self) private var model
    @State private var scheduled: String?
    @State private var upcoming: AssistantUpcoming?
    @State private var days: [AssistantProfileRunDay]?
    @State private var loading = true
    let refresh: Int

    private var showsRoutines: Bool { !model.hiddenNavigationPages.contains(.routines) }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            AssistantProfileHeading("Activity & Routines")
            if showsRoutines { routines }
            AssistantProfileTimeline(days: days, loading: loading)
            shortcuts
        }
        .task(id: refresh) { await load() }
    }

    private var routines: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            AssistantProfileLink(route: .routines, title: "Scheduled Tasks", symbol: Theme.Icon.schedule, detail: scheduled)
                .accessibilityIdentifier("assistant-profile-routines")
            if let next = upcoming {
                Divider()
                AssistantUpcomingRow(item: next)
            }
        }
        .card(padding: Theme.Space.m)
    }

    private var shortcuts: some View {
        VStack(spacing: Theme.Space.xs) {
            AssistantProfileLink(route: .watches, title: "Watching for You", symbol: Theme.Icon.watching)
                .accessibilityIdentifier("assistant-watches")
            if AgentFollowUpModel.offered(model.assistantConfig) {
                Divider()
                AssistantProfileLink(route: .agentFollowUp, title: "Agent Follow-Up", symbol: Theme.Icon.supervised)
                    .accessibilityIdentifier("assistant-agent-follow-up")
            }
        }
        .card(padding: Theme.Space.m)
    }

    private func load() async {
        guard let api = model.api?.currentAssistantSettings() else {
            loading = false
            return
        }
        async let tasksRead = showsRoutines ? (try? await api.scheduledTasks()) : nil
        async let runsRead = try? api.scheduleRuns()
        let (tasks, runs) = await (tasksRead, runsRead)
        guard !Task.isCancelled, api.sameSettingsScope(as: model.api) else { return }
        if let tasks {
            let enabled = tasks.filter(\.enabled).count
            scheduled = String(localized: "\(enabled) active scheduled tasks")
            upcoming = AssistantUpcoming.merge(tasks).first
        }
        if let runs { days = AssistantProfileRunDay.recent(runs, now: .now) }
        loading = false
    }
}

/// The two local calendar days shown in the overview. The full history remains its own page.
nonisolated struct AssistantProfileRunDay: Identifiable {
    let date: Date
    let title: LocalizedStringResource
    let runs: [APIClient.ScheduleRun]
    var id: Date { date }

    static func recent(_ runs: [APIClient.ScheduleRun], now: Date, calendar: Calendar = .current) -> [Self] {
        let today = calendar.startOfDay(for: now)
        guard let yesterday = calendar.date(byAdding: .day, value: -1, to: today) else { return [] }
        let groups = Dictionary(grouping: runs.filter { $0.at >= yesterday && $0.at <= now }) { calendar.startOfDay(for: $0.at) }
        let dates: [(Date, LocalizedStringResource)] = [(today, "Today"), (yesterday, "Yesterday")]
        return dates.compactMap { date, title in
            guard let items = groups[date], !items.isEmpty else { return nil }
            return Self(date: date, title: title, runs: Array(items.sorted { $0.at > $1.at }.prefix(3)))
        }
    }
}

private struct AssistantProfileTimeline: View {
    let days: [AssistantProfileRunDay]?
    let loading: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            AssistantProfileLink(route: .runs, title: "Run History", symbol: Theme.Icon.recent)
                .accessibilityIdentifier("assistant-profile-run-history")
            Divider()
            if let days, !days.isEmpty {
                ForEach(days) { day in
                    VStack(alignment: .leading, spacing: Theme.Space.s) {
                        Text(String(localized: day.title))
                            .font(Theme.Font.labelStrong)
                            .foregroundStyle(.secondary)
                            .accessibilityAddTraits(.isHeader)
                        ForEach(day.runs) { AssistantRunRow(run: $0) }
                    }
                }
            } else if loading {
                skeleton
            } else {
                Text(days == nil ? String(localized: "Run history is unavailable")
                     : String(localized: "No runs today or yesterday"))
                    .font(Theme.Font.secondary)
                    .foregroundStyle(.secondary)
                    .padding(.vertical, Theme.Space.s)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .card(padding: Theme.Space.m)
    }

    private var skeleton: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Capsule().fill(Theme.Fill.chip).scaledFrame(width: Theme.Size.box58, height: Theme.Size.dotL)
            Capsule().fill(Theme.Fill.well).scaledFrame(width: Theme.Size.box180, height: Theme.Size.badge)
            Capsule().fill(Theme.Fill.well).scaledFrame(width: Theme.Size.box120, height: Theme.Size.badge)
        }
        .padding(.vertical, Theme.Space.s)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text("Loading run history"))
    }
}

struct AssistantProfileTrust: View {
    @Environment(AppModel.self) private var model
    @State private var standing: String?
    let refresh: Int

    private var offersExactReplies: Bool {
        model.assistantConfig?.ownerReplyApproval != nil &&
            model.assistantConfig?.persistentOwnerActionCards != nil &&
            model.assistantConfig?.ownerReplyApprovalPhrases != nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            AssistantProfileHeading("Permissions & Trust")
            VStack(spacing: Theme.Space.xs) {
                AssistantProfileLink(route: .standing, title: "Standing Authorizations", symbol: Theme.Icon.standingAuthorization, detail: standing)
                    .accessibilityIdentifier("assistant-standing-authorizations")
                Divider()
                AssistantProfileLink(route: .defaultPermissions, title: "Default Permissions", symbol: Theme.Icon.permissions)
                    .accessibilityIdentifier("assistant-profile-default-permissions")
                Divider()
                AssistantProfileLink(route: .taskTrust, title: "Auto-Start Tasks", symbol: Theme.Icon.taskTrust)
                if offersExactReplies {
                    Divider()
                    AssistantProfileLink(route: .ownerApproval, title: "Exact Approval Replies", symbol: Theme.Icon.reported)
                        .accessibilityIdentifier("assistant-owner-approval-settings")
                }
            }
            .card(padding: Theme.Space.m)
            access
        }
        .task(id: refresh) {
            guard let api = model.api?.currentAssistantSettings() else { return }
            if let count = try? await api.standingAuthorizations().authorizations.count,
               !Task.isCancelled, api.sameSettingsScope(as: model.api) {
                standing = count.formatted()
            }
        }
    }

    private var access: some View {
        // A header that names its section: the shared fold's header and chevron (3.10.1, #23900), one card around it.
        VStack(alignment: .leading, spacing: Theme.Space.flush) {
            DisclosureSection {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    Text("Agents on your computers: see status, read chats, send messages, start new ones")
                    Text("Lark: messages, calendar, docs, meeting notes, tasks, mail")
                    Text("iPhone: contacts, calendar, reminders, location, health, photos")
                    Text("All the mail accounts you've added")
                    Text("Anything that acts on your behalf, like sending Lark messages, sending email, or creating events, asks you on your phone first.")
                }
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .padding(.top, Theme.Space.s)
            } label: {
                Text("Has Access To").font(Theme.Font.heading).foregroundStyle(.primary)
            }
        }
        .card(padding: Theme.Space.l)
    }
}

struct AssistantProfileChannels: View {
    @Environment(AppModel.self) private var model
    @State private var channels: String?
    @State private var mail: String?
    var offersChannels: Bool
    var offersMail: Bool
    let refresh: Int

    private struct AvailableRoutes: Equatable {
        let refresh: Int
        let channels: Bool
        let mail: Bool
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            AssistantProfileHeading("Channels & Mail")
            VStack(spacing: Theme.Space.xs) {
                if offersChannels {
                    AssistantProfileLink(route: .channels, title: "Channels", symbol: Theme.Icon.channels, detail: channels)
                        .accessibilityIdentifier("assistant-profile-channels")
                }
                if offersChannels && offersMail { Divider() }
                if offersMail {
                    AssistantProfileLink(route: .mail, title: "Mail [Mail Views 730752]", symbol: Theme.Icon.mail, detail: mail)
                        .accessibilityIdentifier("assistant-profile-mail")
                }
            }
            .card(padding: Theme.Space.m)
        }
        .task(id: AvailableRoutes(refresh: refresh, channels: offersChannels, mail: offersMail)) { await load() }
    }

    private func load() async {
        guard let api = model.api?.currentAssistantSettings() else { return }
        async let directory = offersChannels ? (try? await api.channels()) : nil
        async let accounts = offersMail ? (try? await api.mailAccounts()) : nil
        let (routes, mailAccounts) = await (directory, accounts)
        guard !Task.isCancelled, api.sameSettingsScope(as: model.api) else { return }
        if let routes { channels = ChannelText.summary(LarkModule.botEntry.listing(routes)) }
        if let mailAccounts {
            mail = String(localized: "\(mailAccounts.count) mail accounts")
        }
    }
}
#endif
