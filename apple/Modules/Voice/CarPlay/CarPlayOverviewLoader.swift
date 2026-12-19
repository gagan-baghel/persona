#if os(iOS)
import Foundation
import PersonaWire

/// Fills the CarPlay Overview from what the app already reads from the hub (docs/apple/carplay.md, "Overview"): the
/// to-do store, the main chat's Today card, the Machines page's metrics, token days, subscription windows and the
/// Inbox's counts. Nothing new on the hub; every read that fails keeps the part it would have filled empty.
@MainActor final class CarPlayOverviewLoader {
    private let metrics = MachineMetricsLoader()
    /// The Today card's done/failed, kept across reads: the hub makes the card once a day.
    private var done: [CarPlayOverviewInput.Done]?
    private var doneDay: String?

    func load(model: AppModel = .shared, now: Date = .now, calendar: Calendar = .current) async -> CarPlayOverviewInput {
        #if DEBUG
        // CarPlay Simulator screenshots: made-up data, no hub needed.
        if ProcessInfo.processInfo.arguments.contains("-carPlayOverviewDemo") { return Self.demo(now: now, calendar: calendar) }
        #endif
        async let todos: Void = TodoStore.shared.refresh()
        async let windows: Void = UsageWindowsStore.shared.load(model)
        async let machineMetrics: Void = loadMetrics(model)
        async let today = loadDone(model)
        async let days = try? model.api?.usageDays(8)
        _ = await (todos, windows, machineMetrics)
        let done = await today
        let tokenDays = await days

        let open = TodoStore.shared.todos.filter { !$0.isDone }
        let follow = open.filter { TodoListLogic.matches($0, .today, now: now, calendar: calendar) }.map {
            CarPlayOverviewInput.FollowUp(id: $0.id, title: $0.title, dueBy: TodosLogic.dueBy($0, calendar: calendar),
                                          overdue: TodosLogic.isOverdue($0, now: now, calendar: calendar), project: $0.project)
        }
        let computers = model.machines.map { m in
            let latest = metrics.metrics[m.ref]?.latest
            return CarPlayOverviewInput.Computer(id: m.ref.group + "/" + m.id, name: m.name, online: m.online,
                                                 cpu: latest?.cpu, memory: latest?.memPercent, disk: latest?.diskPercent)
        }
        return CarPlayOverviewInput(followUps: follow, openTodos: open.count, done: done, computers: computers,
                                    tokenDays: tokenDays?.days.map(\.tokens.total) ?? [],
                                    accounts: UsageWindowsStore.shared.accounts,
                                    inboxNeedsYou: InboxStore.shared.actionCount, inboxUnread: InboxStore.shared.unreadCount)
    }

    /// Every connected group's metrics, the way the Machines page reads them.
    private func loadMetrics(_ model: AppModel) async {
        let groups = model.groupIDs
        let apis = Dictionary(groups.compactMap { g in model.api(g).map { (g, $0) } }, uniquingKeysWith: { a, _ in a })
        let connected = Set(groups.filter { model.socket($0)?.looksConnected == true })
        let rosters = model.managerRosters.filter { !model.rostersKept.contains($0.key) }
        await metrics.load(groups, rosters: rosters, apis: apis, connected: connected)
    }

    /// The main chat's Today card: what was done since yesterday and what did not go through.
    private func loadDone(_ model: AppModel) async -> [CarPlayOverviewInput.Done]? {
        let day = Date.now.formatted(.iso8601.year().month().day())
        if doneDay == day, let done { return done }
        guard let main = model.assistantMain, let api = model.api(main.group),
              let body = try? await api.today(conversation: main.sessionID).today else { return done }
        let finished = (body.done ?? []).map { CarPlayOverviewInput.Done(id: $0.id, title: $0.title) }
        let failed = (body.failed ?? []).map { CarPlayOverviewInput.Done(id: $0.id, title: $0.title, failed: true, why: $0.why) }
        done = failed + finished
        doneDay = day
        return done
    }

    #if DEBUG
    /// The Overview with made-up data (`-carPlayOverviewDemo`), for CarPlay Simulator screenshots.
    static func demo(now: Date, calendar: Calendar) -> CarPlayOverviewInput {
        let day = calendar.startOfDay(for: now)
        func at(_ hours: Double, days: Int = 0) -> Date {
            (calendar.date(byAdding: .day, value: days, to: day) ?? day).addingTimeInterval(hours * 3600)
        }
        let soon = now.addingTimeInterval(4 * 3600)
        return CarPlayOverviewInput(
            followUps: [
                .init(id: "1", title: String(localized: "carplay.demo.follow1", defaultValue: "Reply to the landlord about the lease"),
                      dueBy: at(10, days: -2), overdue: true, project: nil),
                .init(id: "2", title: String(localized: "carplay.demo.follow2", defaultValue: "Review the quarterly budget draft"),
                      dueBy: soon, overdue: false, project: String(localized: "carplay.demo.project", defaultValue: "Finance")),
                .init(id: "3", title: String(localized: "carplay.demo.follow3", defaultValue: "Book the car service"),
                      dueBy: at(24 * 1 - 1.0 / 3600), overdue: false, project: nil),
            ],
            openTodos: 12,
            done: [
                .init(id: "f1", title: String(localized: "carplay.demo.failed", defaultValue: "Nightly backup of the photo library"),
                      failed: true, why: String(localized: "carplay.demo.why", defaultValue: "The NAS was asleep")),
                .init(id: "d1", title: String(localized: "carplay.demo.done1", defaultValue: "Weekly expense summary")),
                .init(id: "d2", title: String(localized: "carplay.demo.done2", defaultValue: "Fixed the login bug on the website")),
                .init(id: "d3", title: String(localized: "carplay.demo.done3", defaultValue: "Sorted the travel receipts")),
            ],
            computers: [
                .init(id: "m1", name: "Mac mini", online: true, cpu: 23, memory: 61, disk: 48),
                .init(id: "m2", name: "MacBook Pro", online: true, cpu: 7, memory: 44, disk: 72),
                .init(id: "m3", name: "Home server", online: false),
            ],
            tokenDays: [1_800_000, 2_100_000, 950_000, 2_400_000, 1_600_000, 2_000_000, 2_640_000, 830_000],
            accounts: [
                UsageAccount(id: "a1", provider: "anthropic", name: "Claude Max", windows: [
                    UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 62, resetsAt: now.addingTimeInterval(2 * 3600)),
                    UsageWindow(label: "7d", windowMinutes: 10080, usedPercent: 38, resetsAt: now.addingTimeInterval(3 * 86400)),
                ], sampledAt: now),
                UsageAccount(id: "a2", provider: "openai", name: "ChatGPT Pro", windows: [
                    UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 18, resetsAt: now.addingTimeInterval(3600)),
                ], sampledAt: now),
            ],
            inboxNeedsYou: 3, inboxUnread: 5)
    }
    #endif
}
#endif
