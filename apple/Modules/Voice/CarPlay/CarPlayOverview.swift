import Foundation
import PersonaWire

// The CarPlay Overview (docs/apple/carplay.md, "Overview"): the web Overview's facts, read-only and short enough to take
// in at a glance. Pure data (no CarPlay import) so the rules are testable anywhere; `CarPlayOverviewScreen` turns it into
// templates and `CarPlayOverviewLoader` fills `CarPlayOverviewInput` from what the app already reads from the hub.

/// One row of the Overview and the detail screen it opens.
nonisolated struct CarPlayOverviewRow: Equatable, Sendable, Identifiable {
    /// One line of the detail screen.
    nonisolated struct Fact: Equatable, Sendable {
        var label: String
        var value: String
    }

    var id: String
    var title: String
    var detail: String
    /// A `Theme.Icon` value.
    var icon: String
    var facts: [Fact]
    /// What the voice conversation is told when the driver asks Persona about this row (a `recent` line).
    var ask: String
}

/// One section of an Overview list.
nonisolated struct CarPlayOverviewSection: Equatable, Sendable {
    var header: String
    var rows: [CarPlayOverviewRow]
}

/// What the Overview is built from: the app's own reads, flattened so tests need no hub types.
nonisolated struct CarPlayOverviewInput: Equatable, Sendable {
    nonisolated struct FollowUp: Equatable, Sendable {
        var id: String
        var title: String
        /// The moment it is due by (`TodosLogic.dueBy`); nil without a due date.
        var dueBy: Date?
        var overdue: Bool
        var project: String?
    }

    nonisolated struct Done: Equatable, Sendable {
        var id: String
        var title: String
        /// Did not go through (the Today card's `failed`), with the hub's reason.
        var failed: Bool = false
        var why: String? = nil
    }

    nonisolated struct Computer: Equatable, Sendable {
        var id: String
        var name: String
        var online: Bool
        var cpu: Double?
        var memory: Double?
        var disk: Double?
    }

    /// Open to-dos due today or overdue.
    var followUps: [FollowUp] = []
    /// Every open to-do.
    var openTodos: Int = 0
    /// Since yesterday: the main chat's Today card (`done`, then `failed`); nil before it is read.
    var done: [Done]? = nil
    var computers: [Computer] = []
    /// Tokens per day, oldest first, the last one today (`GET /api/v1/usage/days`); empty when the hub has none.
    var tokenDays: [Int64] = []
    var accounts: [UsageAccount] = []
    var inboxNeedsYou: Int = 0
    var inboxUnread: Int = 0
}

/// The three tabs' sections.
nonisolated struct CarPlayOverview: Equatable, Sendable {
    var today: [CarPlayOverviewSection]
    var computers: [CarPlayOverviewSection]
    var usage: [CarPlayOverviewSection]

    /// Rows per section: a glance, not a list to scroll while driving (CarPlay caps the whole list anyway).
    static let rowsShown = 5
    /// Sections per tab. CarPlay shows at most two sections of a list here and silently drops the rest
    /// (`CPListTemplate.maximumSectionCount`), so no tab is built with more.
    static let sectionsShown = 2

    static func build(_ input: CarPlayOverviewInput, now: Date = .now, calendar: Calendar = .current) -> CarPlayOverview {
        CarPlayOverview(today: todaySections(input, now: now, calendar: calendar),
                        computers: computerSections(input),
                        usage: usageSections(input, now: now, calendar: calendar))
    }

    // MARK: Today

    private static func todaySections(_ input: CarPlayOverviewInput, now: Date, calendar: Calendar) -> [CarPlayOverviewSection] {
        var sections: [CarPlayOverviewSection] = []
        // Overdue first, then by when it is due.
        let follow = input.followUps.sorted { l, r in
            if l.overdue != r.overdue { return l.overdue }
            return (l.dueBy ?? .distantFuture) < (r.dueBy ?? .distantFuture)
        }
        let overdue = follow.count { $0.overdue }
        let followHeader = overdue > 0
            ? String(localized: "Follow up · \(follow.count), \(overdue) overdue")
            : String(localized: "Follow up · \(follow.count)")
        let followRows = follow.isEmpty
            ? [placeholder("follow.none", String(localized: "Nothing due today"), icon: Theme.Icon.successFilled)]
            : follow.prefix(rowsShown).map { followRow($0, now: now, calendar: calendar) }
        // The Inbox and to-do counts lead the first section: a third section would be past CarPlay's two, and the first
        // row is never past the list's item limit either.
        sections.append(CarPlayOverviewSection(header: followHeader, rows: [countsRow(input)] + followRows))

        if let done = input.done {
            let succeeded = done.filter { !$0.failed }
            let header = String(localized: "Done since yesterday · \(succeeded.count)")
            // What did not go through first: it is what may need the driver.
            let ordered = done.filter(\.failed) + succeeded
            let rows = ordered.isEmpty
                ? [placeholder("done.none", String(localized: "Nothing finished since yesterday"), icon: Theme.Icon.time)]
                : ordered.prefix(rowsShown).map(doneRow)
            sections.append(CarPlayOverviewSection(header: header, rows: rows))
        }
        return sections
    }

    private static func followRow(_ f: CarPlayOverviewInput.FollowUp, now: Date, calendar: Calendar) -> CarPlayOverviewRow {
        let when = dueText(f, now: now, calendar: calendar)
        var facts = [CarPlayOverviewRow.Fact(label: String(localized: "Due"), value: when)]
        if let project = f.project?.trimmingCharacters(in: .whitespacesAndNewlines), !project.isEmpty {
            facts.append(.init(label: String(localized: "Project"), value: project))
        }
        return CarPlayOverviewRow(id: "follow." + f.id, title: f.title, detail: when,
                                  icon: f.overdue ? Theme.Icon.error : Theme.Icon.todoToday, facts: facts,
                                  ask: String(localized: "About the to-do “\(f.title)” in my Overview (\(when)): where does it stand and what's next?"))
    }

    /// "Overdue · Dec 1", "Overdue · 09:00", "Due today 18:00", "Due today".
    static func dueText(_ f: CarPlayOverviewInput.FollowUp, now: Date, calendar: Calendar) -> String {
        guard let by = f.dueBy else { return f.overdue ? String(localized: "Overdue [CarPlay Overview]") : String(localized: "Due today [CarPlay Overview]") }
        let sameDay = calendar.isDate(by, inSameDayAs: now)
        let timed = !isEndOfDay(by, calendar: calendar)
        let style = Date.FormatStyle(calendar: calendar, timeZone: calendar.timeZone)
        let time = by.formatted(style.hour().minute())
        if f.overdue {
            let when = sameDay ? time : by.formatted(style.month(.abbreviated).day())
            return String(localized: "Overdue · \(when)")
        }
        return timed ? String(localized: "Due today \(time)") : String(localized: "Due today [CarPlay Overview]")
    }

    /// A due day without a time is due by its last second (`TodosLogic.dueBy`).
    private static func isEndOfDay(_ d: Date, calendar: Calendar) -> Bool {
        let c = calendar.dateComponents([.hour, .minute, .second], from: d)
        return c.hour == 23 && c.minute == 59 && c.second == 59
    }

    private static func doneRow(_ d: CarPlayOverviewInput.Done) -> CarPlayOverviewRow {
        if d.failed {
            let why = d.why?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            var facts = [CarPlayOverviewRow.Fact(label: String(localized: "Status"), value: String(localized: "Didn't go through"))]
            if !why.isEmpty { facts.append(.init(label: String(localized: "Why [CarPlay Overview]"), value: why)) }
            return CarPlayOverviewRow(id: "failed." + d.id, title: d.title,
                                      detail: why.isEmpty ? String(localized: "Didn't go through") : why,
                                      icon: Theme.Icon.errorFilled, facts: facts,
                                      ask: String(localized: "“\(d.title)” didn't go through since yesterday. What happened, and should we try again?"))
        }
        return CarPlayOverviewRow(id: "done." + d.id, title: d.title, detail: String(localized: "Done"),
                                  icon: Theme.Icon.successFilled,
                                  facts: [.init(label: String(localized: "Status"), value: String(localized: "Done"))],
                                  ask: String(localized: "“\(d.title)” was finished since yesterday. Give me a short summary of what was done."))
    }

    private static func countsRow(_ input: CarPlayOverviewInput) -> CarPlayOverviewRow {
        let inbox = input.inboxUnread > 0
            ? String(localized: "\(input.inboxNeedsYou) need you, \(input.inboxUnread) unread")
            : String(localized: "\(input.inboxNeedsYou) need you")
        let todos = String(localized: "\(input.openTodos) open to-dos")
        return CarPlayOverviewRow(id: "counts", title: inbox, detail: todos, icon: Theme.Icon.inbox,
                                  facts: [.init(label: String(localized: "Inbox"), value: inbox),
                                          .init(label: String(localized: "To-dos"), value: todos)],
                                  ask: String(localized: "Go through what in my Inbox and to-dos needs me now, most urgent first."))
    }

    // MARK: Computers

    private static func computerSections(_ input: CarPlayOverviewInput) -> [CarPlayOverviewSection] {
        // Online first, then by name.
        let all = input.computers.sorted { l, r in
            if l.online != r.online { return l.online }
            return l.name.localizedStandardCompare(r.name) == .orderedAscending
        }
        let online = all.count { $0.online }
        let header = String(localized: "\(online) of \(all.count) online")
        let rows = all.isEmpty
            ? [placeholder("computers.none", String(localized: "No computers yet"), icon: Theme.Icon.machine)]
            : all.prefix(rowsShown * 2).map(computerRow)
        return [CarPlayOverviewSection(header: header, rows: rows)]
    }

    private static func computerRow(_ c: CarPlayOverviewInput.Computer) -> CarPlayOverviewRow {
        let status = c.online ? String(localized: "Online") : String(localized: "Offline [CarPlay Overview]")
        var facts = [CarPlayOverviewRow.Fact(label: String(localized: "Status"), value: status)]
        var parts: [String] = []
        if c.online {
            if let cpu = c.cpu {
                parts.append(String(localized: "CPU \(UsageWindows.percentText(cpu))"))
                facts.append(.init(label: String(localized: "CPU [CarPlay Overview]"), value: UsageWindows.percentText(cpu)))
            }
            if let mem = c.memory {
                parts.append(String(localized: "Memory \(UsageWindows.percentText(mem))"))
                facts.append(.init(label: String(localized: "Memory [CarPlay Overview]"), value: UsageWindows.percentText(mem)))
            }
            if let disk = c.disk {
                parts.append(String(localized: "Disk \(UsageWindows.percentText(disk))"))
                facts.append(.init(label: String(localized: "Disk"), value: UsageWindows.percentText(disk)))
            }
        }
        let detail = parts.isEmpty ? status : parts.joined(separator: " · ")
        return CarPlayOverviewRow(id: "computer." + c.id, title: c.name, detail: detail,
                                  icon: c.online ? Theme.Icon.machine : Theme.Icon.offline, facts: facts,
                                  ask: String(localized: "How is my computer “\(c.name)” doing (\(detail))? Is anything running on it that needs me?"))
    }

    // MARK: Usage

    private static func usageSections(_ input: CarPlayOverviewInput, now: Date, calendar: Calendar) -> [CarPlayOverviewSection] {
        var rows: [CarPlayOverviewRow] = []
        if let today = input.tokenDays.last {
            let text = String(localized: "\(TokenFormat.count(today)) tokens")
            rows.append(CarPlayOverviewRow(id: "tokens.today", title: String(localized: "Today so far"), detail: text,
                                           icon: Theme.Icon.carPlayTokens,
                                           facts: [.init(label: String(localized: "Today so far"), value: text)],
                                           ask: String(localized: "I've used \(text) today. What has been using the most?")))
        }
        if input.tokenDays.count >= 2 {
            let yesterday = input.tokenDays[input.tokenDays.count - 2]
            let text = String(localized: "\(TokenFormat.count(yesterday)) tokens")
            var facts = [CarPlayOverviewRow.Fact(label: String(localized: "Yesterday"), value: text)]
            let compare = comparison(yesterday, before: Array(input.tokenDays.dropLast(2)))
            if let compare { facts.append(.init(label: String(localized: "Compared with the days before"), value: compare)) }
            rows.append(CarPlayOverviewRow(id: "tokens.yesterday", title: String(localized: "Yesterday"),
                                           detail: compare.map { "\(text) · \($0)" } ?? text,
                                           icon: Theme.Icon.carPlayTokens, facts: facts,
                                           ask: String(localized: "Yesterday I used \(text). What used the most, and is that normal?")))
        }
        let tokens = CarPlayOverviewSection(header: String(localized: "Tokens"), rows: rows.isEmpty
            ? [placeholder("tokens.none", String(localized: "No token usage yet"), icon: Theme.Icon.carPlayTokens)]
            : rows)

        let accounts = UsageWindows.top(UsageWindows.live(input.accounts, now: now), n: rowsShown)
        guard !accounts.isEmpty else { return [tokens] }
        return [tokens, CarPlayOverviewSection(header: String(localized: "Subscriptions"),
                                               rows: accounts.map { accountRow($0, now: now, calendar: calendar) })]
    }

    /// "32% more than usual" against the average of the days before that had any use; nil without one.
    static func comparison(_ day: Int64, before: [Int64]) -> String? {
        let used = before.filter { $0 > 0 }
        guard !used.isEmpty else { return nil }
        let average = Double(used.reduce(0, +)) / Double(used.count)
        let change = Int(((Double(day) - average) / average * 100).rounded())
        if abs(change) < 10 { return String(localized: "About as usual") }
        return change > 0 ? String(localized: "\(change)% more than usual") : String(localized: "\(-change)% less than usual")
    }

    private static func accountRow(_ a: UsageAccount, now: Date, calendar: Calendar) -> CarPlayOverviewRow {
        let plan = a.windows.filter { $0.model == nil }
        let windows = (plan.isEmpty ? a.windows : plan).sorted { UsageWindows.headroom($0) < UsageWindows.headroom($1) }
        let facts = windows.prefix(4).map { w -> CarPlayOverviewRow.Fact in
            let reset = UsageWindows.resetLabel(w.resetsAt, now: now, calendar: calendar)
            let used = String(localized: "\(UsageWindows.percentText(w.usedPercent)) used")
            return .init(label: w.label, value: reset.isEmpty ? used : "\(used) · \(reset)")
        }
        let tightest = windows.first
        var detail = tightest.map { w in
            let reset = UsageWindows.resetLabel(w.resetsAt, now: now, calendar: calendar)
            let used = String(localized: "\(w.label) \(UsageWindows.percentText(w.usedPercent)) used")
            return reset.isEmpty ? used : "\(used) · \(reset)"
        } ?? ""
        if a.stale { detail = UsageWindows.staleLabel(a.sampledAt, now: now) + (detail.isEmpty ? "" : " · " + detail) }
        return CarPlayOverviewRow(id: "account." + a.id, title: a.name, detail: detail, icon: Theme.Icon.carPlayTokens,
                                  facts: facts,
                                  ask: String(localized: "How much of my “\(a.name)” subscription is left (\(detail))? Should I slow down?"))
    }

    // MARK: Shared

    /// A row that only says there is nothing (no detail, nothing to ask).
    private static func placeholder(_ id: String, _ title: String, icon: String) -> CarPlayOverviewRow {
        CarPlayOverviewRow(id: id, title: title, detail: "", icon: icon, facts: [], ask: "")
    }
}

extension CarPlayOverviewRow {
    /// A placeholder row ("Nothing due today") opens nothing.
    nonisolated var opensDetail: Bool { !ask.isEmpty }
}
