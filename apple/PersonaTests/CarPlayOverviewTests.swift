import Foundation
import PersonaWire
import Testing
@testable import Persona

/// The CarPlay Overview as data (CarPlayOverview): which rows each tab shows, in what order, what they open and what
/// Ask Persona tells the voice conversation. No CarPlay needed.
struct CarPlayOverviewTests {
    private static var calendar: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC")!
        return c
    }

    /// 2026-12-03 09:30 UTC.
    private static let now = Date(timeIntervalSince1970: 1_796_290_200)

    private static func endOfDay(_ d: Date) -> Date {
        calendar.date(byAdding: .day, value: 1, to: calendar.startOfDay(for: d))!.addingTimeInterval(-1)
    }

    @Test func followUpsPutOverdueFirstThenByDue() {
        let input = CarPlayOverviewInput(followUps: [
            .init(id: "later", title: "Later", dueBy: Self.now.addingTimeInterval(5 * 3600), overdue: false),
            .init(id: "old", title: "Old", dueBy: Self.now.addingTimeInterval(-86400 * 2), overdue: true),
            .init(id: "soon", title: "Soon", dueBy: Self.now.addingTimeInterval(3600), overdue: false),
        ], openTodos: 7)
        let today = CarPlayOverview.build(input, now: Self.now, calendar: Self.calendar).today
        let follow = today[0]
        #expect(follow.rows.map(\.id) == ["counts", "follow.old", "follow.soon", "follow.later"])
        #expect(follow.rows[1].icon == Theme.Icon.error)
        #expect(follow.rows[2].icon == Theme.Icon.todoToday)
        #expect(follow.header.contains("3") && follow.header.contains("1"))
        #expect(follow.rows.allSatisfy { $0.opensDetail && !$0.facts.isEmpty })
        #expect(follow.rows[1].ask.contains("Old"))
    }

    @Test func atMostFiveRowsPerSection() {
        let many = (0..<9).map { CarPlayOverviewInput.FollowUp(id: "\($0)", title: "T\($0)", dueBy: nil, overdue: false) }
        let done = (0..<9).map { CarPlayOverviewInput.Done(id: "\($0)", title: "D\($0)") }
        let today = CarPlayOverview.build(.init(followUps: many, done: done), now: Self.now, calendar: Self.calendar).today
        // The counts row leads the first section, on top of its five follow-ups.
        #expect(today[0].rows.count == CarPlayOverview.rowsShown + 1)
        #expect(today[1].rows.count == CarPlayOverview.rowsShown)
        #expect(today[0].header.contains("9"), "the header counts all of them")
    }

    @Test func nothingDueIsARowThatOpensNothing() {
        let today = CarPlayOverview.build(.init(), now: Self.now, calendar: Self.calendar).today
        #expect(today[0].rows.map(\.id) == ["counts", "follow.none"])
        #expect(!today[0].rows[1].opensDetail)
        // No Today card read yet: no "done" section, only follow-ups and the counts.
        #expect(today.count == 1)
    }

    /// CarPlay shows at most two sections of a list and drops the rest without a word: once the Today card is read
    /// (the steady state), the Inbox and to-do counts must still be within them.
    @Test func theTodayTabKeepsItsCountsWithinTwoSectionsOnceTheTodayCardIsRead() throws {
        let input = CarPlayOverviewInput(
            followUps: (0..<9).map { .init(id: "\($0)", title: "T\($0)", dueBy: nil, overdue: $0 < 2) },
            openTodos: 12,
            done: [.init(id: "a", title: "Backup done"), .init(id: "b", title: "Sync", failed: true, why: "Disk full")],
            inboxNeedsYou: 3, inboxUnread: 8)
        let overview = CarPlayOverview.build(input, now: Self.now, calendar: Self.calendar)
        #expect(CarPlayOverview.sectionsShown == 2)
        for tab in [overview.today, overview.computers, overview.usage] {
            #expect(tab.count <= CarPlayOverview.sectionsShown)
        }
        #expect(overview.today.count == 2, "follow-ups and what was done since yesterday")
        let shown = overview.today.prefix(CarPlayOverview.sectionsShown).flatMap(\.rows)
        let counts = try #require(shown.first { $0.id == "counts" })
        #expect(overview.today[0].rows.first?.id == "counts", "first, so no item limit cuts it either")
        #expect(counts.title.contains("3") && counts.title.contains("8"))
        #expect(counts.detail.contains("12"))
        #expect(counts.opensDetail)
        #expect(overview.today[1].rows.map(\.id) == ["failed.b", "done.a"])
    }

    @Test func whatDidNotGoThroughComesBeforeWhatWasDone() {
        let input = CarPlayOverviewInput(done: [
            .init(id: "a", title: "Backup done"),
            .init(id: "b", title: "Sync", failed: true, why: "Disk full"),
        ])
        let done = CarPlayOverview.build(input, now: Self.now, calendar: Self.calendar).today[1]
        #expect(done.rows.map(\.id) == ["failed.b", "done.a"])
        #expect(done.rows[0].detail == "Disk full")
        #expect(done.rows[0].icon == Theme.Icon.errorFilled)
        #expect(done.header.contains("1"), "counts only what went through")
    }

    @Test func dueTextSaysTheTimeOnlyWhenThereIsOne() {
        let timed = CarPlayOverviewInput.FollowUp(id: "1", title: "t", dueBy: Self.now.addingTimeInterval(3600), overdue: false)
        let allDay = CarPlayOverviewInput.FollowUp(id: "2", title: "t", dueBy: Self.endOfDay(Self.now), overdue: false)
        let timedText = CarPlayOverview.dueText(timed, now: Self.now, calendar: Self.calendar)
        let allDayText = CarPlayOverview.dueText(allDay, now: Self.now, calendar: Self.calendar)
        #expect(timedText.contains("10:30"))
        #expect(!allDayText.contains("23:59"))
        #expect(timedText != allDayText)
    }

    @Test func computersListOnlineFirstWithTheirNumbers() {
        let input = CarPlayOverviewInput(computers: [
            .init(id: "z", name: "Zeta", online: false, cpu: 50, memory: 50, disk: 50),
            .init(id: "b", name: "Beta", online: true, cpu: 12.4, memory: 60, disk: nil),
            .init(id: "a", name: "Alpha", online: true),
        ])
        let section = CarPlayOverview.build(input, now: Self.now, calendar: Self.calendar).computers[0]
        #expect(section.rows.map(\.id) == ["computer.a", "computer.b", "computer.z"])
        let beta = section.rows[1]
        #expect(beta.detail.contains("12%") && beta.detail.contains("60%"))
        #expect(beta.facts.count == 3, "status, CPU and memory; no disk number")
        // An offline computer shows no stale numbers.
        #expect(section.rows[2].facts.count == 1)
        #expect(section.rows[2].icon == Theme.Icon.offline)
        #expect(section.header.contains("2") && section.header.contains("3"))
    }

    @Test func tokensCompareYesterdayWithTheDaysBefore() {
        #expect(CarPlayOverview.comparison(100, before: []) == nil)
        #expect(CarPlayOverview.comparison(100, before: [0, 0]) == nil, "days without use are not the usual")
        #expect(CarPlayOverview.comparison(105, before: [100, 0]) == CarPlayOverview.comparison(100, before: [100]))
        let more = CarPlayOverview.comparison(150, before: [100, 100])
        let less = CarPlayOverview.comparison(50, before: [100, 100])
        #expect(more?.contains("50") == true)
        #expect(less?.contains("50") == true)
        #expect(more != less)
    }

    @Test func usageShowsTodayYesterdayAndTheTightestAccountsFirst() {
        let input = CarPlayOverviewInput(tokenDays: [1000, 2000, 3_000_000, 500], accounts: [
            UsageAccount(id: "calm", provider: "p", name: "Calm", windows: [
                UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 10, resetsAt: Self.now.addingTimeInterval(3600)),
            ], sampledAt: Self.now),
            UsageAccount(id: "tight", provider: "p", name: "Tight", windows: [
                UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 90, resetsAt: Self.now.addingTimeInterval(3600)),
            ], sampledAt: Self.now),
            UsageAccount(id: "over", provider: "p", name: "Reset already", windows: [
                UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 99, resetsAt: Self.now.addingTimeInterval(-60)),
            ], sampledAt: Self.now),
        ])
        let usage = CarPlayOverview.build(input, now: Self.now, calendar: Self.calendar).usage
        #expect(usage[0].rows.map(\.id) == ["tokens.today", "tokens.yesterday"])
        #expect(usage[0].rows[0].detail.contains("500"))
        #expect(usage[0].rows[1].detail.contains("3M"))
        #expect(usage[1].rows.map(\.id) == ["account.tight", "account.calm"], "windows that reset are gone")
        #expect(usage[1].rows[0].detail.contains("90%"))
    }

    @Test func noUsageIsOnePlaceholder() {
        let usage = CarPlayOverview.build(.init(), now: Self.now, calendar: Self.calendar).usage
        #expect(usage.count == 1)
        #expect(usage[0].rows.count == 1 && !usage[0].rows[0].opensDetail)
    }

    @Test func everyRowThatOpensHasSomethingToAsk() {
        let input = CarPlayOverviewInput(
            followUps: [.init(id: "1", title: "F", dueBy: nil, overdue: true)], openTodos: 1,
            done: [.init(id: "d", title: "D")],
            computers: [.init(id: "c", name: "C", online: true, cpu: 1, memory: 2, disk: 3)],
            tokenDays: [1, 2], inboxNeedsYou: 2, inboxUnread: 1)
        let o = CarPlayOverview.build(input, now: Self.now, calendar: Self.calendar)
        let rows = (o.today + o.computers + o.usage).flatMap(\.rows)
        #expect(rows.allSatisfy { !$0.opensDetail || (!$0.title.isEmpty && !$0.facts.isEmpty) })
        #expect(Set(rows.map(\.id)).count == rows.count, "row ids are unique")
    }

    /// Ask Persona's row goes to the voice extension as one `recent` user line, cut to the length `recent` allows.
    @Test func askBecomesOneRecentLine() {
        #expect(CarPlayVoiceSession.recent(about: nil).isEmpty)
        #expect(CarPlayVoiceSession.recent(about: "  ").isEmpty)
        let line = CarPlayVoiceSession.recent(about: String(repeating: "x", count: 1000))
        #expect(line.count == 1)
        #expect(line[0].role == VoiceLine.user)
        #expect(line[0].text.count == VoiceLine.recentLength)
    }
}

/// The voice scene's Overview wiring needs a car, so these read the source, as CarPlayWiringSourceTests does.
struct CarPlayOverviewWiringTests {
    private static let ios = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()

    private static func source(_ path: String) throws -> String {
        try String(contentsOf: ios.appending(path: path), encoding: .utf8)
    }

    /// Voice stays the launch modality: the tab bar is the root, the voice screen is pushed over it, never made the root.
    @Test func voiceIsPushedOverTheOverview() throws {
        let delegate = try Self.source("Modules/Voice/CarPlay/CarPlayVoiceScene.swift")
        #expect(delegate.contains("setRootTemplate(overview.tabBar"))
        #expect(!delegate.contains("setRootTemplate(template"))
        #expect(delegate.contains("pushTemplate(template, animated: false)"))
    }

    /// Only the templates the voice-based conversational category may use (CarPlay Developer Guide, "Templates").
    @Test func onlyAllowedTemplates() throws {
        let files = ["Persona/App/CarPlaySceneDelegate.swift", "Modules/Voice/CarPlay/CarPlayVoiceScene.swift",
                     "Modules/Voice/CarPlay/CarPlayOverviewScreen.swift"]
        let allowed: Set<String> = ["CPTabBarTemplate", "CPListTemplate", "CPInformationTemplate", "CPVoiceControlTemplate",
                                    "CPTemplate", "CPTemplateApplicationScene", "CPTemplateApplicationSceneDelegate"]
        for file in files {
            let text = try Self.source(file)
            let used = Set(text.matches(of: /CP[A-Za-z]*Template[A-Za-z]*/).map { String($0.output) })
            #expect(used.subtracting(allowed).isEmpty, "\(file): \(used.subtracting(allowed).sorted())")
        }
    }

    /// Ask Persona starts a new call with the row as its context.
    @Test func askStartsAFreshCallWithTheRow() throws {
        let session = try Self.source("Modules/Voice/CarPlay/CarPlayVoiceSession.swift")
        #expect(session.contains("recent: recent"))
        #expect(session.contains("fresh: !recent.isEmpty"))
        let calls = try Self.source("Persona/Voice/VoiceCalls.swift")
        #expect(calls.contains("fresh: Bool = false"))
        #expect(calls.contains("!fresh {"))
    }
}
