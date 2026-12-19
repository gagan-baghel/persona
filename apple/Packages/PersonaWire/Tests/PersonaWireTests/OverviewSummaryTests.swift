import Foundation
import Testing
import PersonaWire

private func overviewDate(_ value: String) -> Date {
    // Fixed test fixture dates always use ISO 8601.
    ISO8601DateFormatter().date(from: value)!
}

private func overviewCalendar(_ timeZone: TimeZone = TimeZone(secondsFromGMT: 0)!) -> Calendar {
    var calendar = Calendar(identifier: .gregorian)
    calendar.timeZone = timeZone
    return calendar
}

@Test func overviewComputersCombinesCurrentLoadWithTimeAlignedCPUHistory() {
    let now = overviewDate("2026-12-05T01:15:00Z")
    let today = overviewDate("2026-12-05T00:00:00Z")
    func metric(_ offset: TimeInterval, _ cpu: Double?, gap: Bool = false) -> MetricPoint {
        MetricPoint(t: Int64(today.addingTimeInterval(offset).timeIntervalSince1970), gap: gap, cpu: cpu)
    }
    let latest = MetricSample(t: Int64(now.timeIntervalSince1970), cpu: 90, memUsed: 9, memTotal: 10,
                              swapUsed: 0, swapTotal: 0, diskUsed: 0, diskTotal: 0)
    let machines: [ResourcesFleetMachine] = [
        .init(id: "a", name: "Desktop", online: true, cores: 8,
              metrics: .init(machineID: "a", online: true, latest: latest, points: [])),
        .init(id: "b", name: "Laptop", online: true, cores: 2),
        .init(id: "c", name: "Spare", online: false, cores: 32)
    ]
    let tile = OverviewSummary.Computers.compute(machines: machines, historyByMachine: [
        "a": [metric(3600, 30), metric(-60, 100), metric(0, 50), metric(120, 70), metric(1800, 100, gap: true)],
        "b": [metric(60, 10), metric(1800, nil), metric(3900, .nan), metric(4510, 100)],
        "c": [metric(1800, 100)],
        "unknown": [metric(1800, 100)]
    ], now: now, calendar: overviewCalendar())
    #expect(tile.fleet.online == 2)
    #expect(tile.fleet.total == 3)
    #expect(tile.fleet.cpuPercent == 90)
    #expect(tile.fleet.memPercent == 90)
    #expect(tile.fleet.exceptions.map(\.id) == ["a", "c"])
    #expect(tile.fleet.exceptions.map(\.level) == [.critical, .offline])
    #expect(tile.cpuTrend.map(\.start) == [today, today.addingTimeInterval(1800), today.addingTimeInterval(3600)])
    #expect(tile.cpuTrend.map(\.percent) == [50, nil, 30])
}

@Test func overviewComputersHasNoSyntheticLoadOrTrendWithoutSamples() {
    let tile = OverviewSummary.Computers.compute(
        machines: [], historyByMachine: [:], now: overviewDate("2026-12-05T00:00:00Z"), calendar: overviewCalendar()
    )
    #expect(tile.fleet.total == 0)
    #expect(tile.fleet.cpuPercent == nil)
    #expect(tile.fleet.memPercent == nil)
    #expect(tile.fleet.exceptions.isEmpty)
    #expect(tile.cpuTrend.isEmpty)
}

private func overviewHours(_ amounts: [Int64], date: String = "2026-12-06", pace: UsagePace? = nil) -> UsageHours {
    let hours = amounts.enumerated().map { hour, amount in
        UsageHour(t: 1_796_515_200 + Int64(hour) * 3600, date: date, hour: hour, tokens: .init(input: amount))
    }
    let total = hours.reduce(UsageTokens()) { $0 + $1.tokens }
    return UsageHours(zone: "UTC", hours: hours, machines: [], total: total, pace: pace)
}

private func overviewCard(_ amount: Int64) -> UsageCard {
    UsageCard(today: .init(input: amount), perMinute: 0, recent: [])
}

@Test func overviewTokensShowsAndComparesThePacesToday() {
    // 01:30 in the mock hub (#23635's review): a part of a day against whole days read -100%; the pace says -97%, and
    // the number on the tile is the very `today` the pace compares.
    let pace = UsagePace(today: 324_328, usualByNow: 9_518_201, usualDay: 1_899_893_688, projected: 1_890_699_814,
                         days: 7, usualHours: [])
    let tile = OverviewSummary.Tokens.compute(
        hours: overviewHours([200_000, 100_000], pace: pace), cards: [overviewCard(5_000)],
        accounts: [], now: overviewDate("2026-12-06T01:30:00Z")
    )
    #expect(tile.today == 324_328)
    #expect(tile.aheadPercent == -97)
    #expect(tile.today == pace.today && tile.aheadPercent == pace.aheadPercent)
    #expect(tile.tightestQuota == nil)

    let ahead = OverviewSummary.Tokens.compute(
        hours: overviewHours([], pace: .init(today: 150, usualByNow: 100, usualDay: 400, projected: 450, days: 7, usualHours: [])),
        accounts: [], now: overviewDate("2026-12-06T09:00:00Z")
    )
    #expect(ahead.today == 150)
    #expect(ahead.aheadPercent == 50)
}

@Test func overviewTokensWithoutPaceShowTodayWithoutComparison() {
    let now = overviewDate("2026-12-06T09:00:00Z")
    // An older hub's hours (no pace): today's hours added up, nothing to compare with.
    let hours = OverviewSummary.Tokens.compute(hours: overviewHours([30, 12]), cards: [overviewCard(900)], accounts: [], now: now)
    #expect(hours.today == 42)
    #expect(hours.aheadPercent == nil)
    // A pace with nothing usual by now compares nothing either.
    let quiet = OverviewSummary.Tokens.compute(
        hours: overviewHours([], pace: .init(today: 70, usualByNow: 0, usualDay: 500, projected: 570, days: 7, usualHours: [])),
        accounts: [], now: now
    )
    #expect(quiet.today == 70)
    #expect(quiet.aheadPercent == nil)
    // No hours at all (404 or a failed read): the computer cards' today.
    let cards = OverviewSummary.Tokens.compute(hours: nil, cards: [overviewCard(20), overviewCard(16)], accounts: [], now: now)
    #expect(cards.today == 36)
    #expect(cards.aheadPercent == nil)
    // Nothing known: no number.
    let none = OverviewSummary.Tokens.compute(hours: nil, accounts: [], now: now)
    #expect(none.today == nil)
    #expect(none.aheadPercent == nil)
}

@Test func overviewTokensSelectsTheRelevantLiveQuotaAndItsOwnReset() throws {
    let now = overviewDate("2026-12-08T09:00:00Z")
    let soon = now.addingTimeInterval(3600)
    let later = now.addingTimeInterval(7200)
    let accounts: [UsageAccount] = [
        .init(id: "a", provider: "a", name: "Plan", windows: [
            .init(label: "expired", windowMinutes: 60, usedPercent: 100, resetsAt: now),
            .init(label: "model", windowMinutes: 60, usedPercent: 99, resetsAt: soon, model: "A"),
            .init(label: "5h", windowMinutes: 300, usedPercent: 79, resetsAt: later, protectPercent: 82),
            .init(label: "7d", windowMinutes: 10_080, usedPercent: 85, resetsAt: soon)
        ], sampledAt: now),
        .init(id: "b", provider: "b", name: "Other", windows: [
            .init(label: "7d", windowMinutes: 10_080, usedPercent: 93, resetsAt: later)
        ], sampledAt: now),
        .init(id: "c", provider: "c", name: "Outdated", windows: [
            .init(label: "7d", windowMinutes: 10_080, usedPercent: 100, resetsAt: later)
        ], sampledAt: now, staleAt: now),
        .init(id: "d", provider: "d", name: "Old Sample", windows: [
            .init(label: "7d", windowMinutes: 10_080, usedPercent: 100, resetsAt: later)
        ], sampledAt: now.addingTimeInterval(-UsageWindows.sampleMaxAge - 1))
    ]
    let tile = OverviewSummary.Tokens.compute(hours: nil, accounts: accounts, now: now)
    let quota = try #require(tile.tightestQuota)
    #expect(quota.account.id == "a")
    #expect(quota.window.label == "5h")
    #expect(quota.window.resetsAt == later)
    #expect(quota.remainingPercent == 21)
    #expect(quota.headroom == 3)
    #expect(quota.tone == .danger)
}

@Test func overviewTokensKeepsTheModelPoolThatCanStillWork() throws {
    let now = overviewDate("2026-12-08T09:00:00Z")
    let account = UsageAccount(id: "a", provider: "a", name: "Plan", windows: [
        .init(label: "exhausted", windowMinutes: 60, usedPercent: 100, resetsAt: nil, model: "A"),
        .init(label: "B shorter", windowMinutes: 60, usedPercent: 60, resetsAt: nil, model: " B "),
        .init(label: "B longer", windowMinutes: 300, usedPercent: 80, resetsAt: nil, model: "b")
    ], sampledAt: now, stale: true)
    let result = OverviewSummary.Tokens.compute(hours: nil, accounts: [account], now: now)
    let quota = try #require(result.tightestQuota)
    #expect(quota.window.label == "B longer")
    #expect(quota.headroom == UsageWindows.headroom(account))
    #expect(quota.account.stale)
}

@Test func tightestWindowTieBreaksMatchWebUsageWindowsRule() throws {
    let now = overviewDate("2026-12-08T09:00:00Z")
    let firstReset = now.addingTimeInterval(3600)
    let secondReset = now.addingTimeInterval(7200)

    // Plan windows with equal headroom (h = 20): smaller remaining (r = 20 vs 30) must win.
    let planRemainingTie = UsageAccount(id: "plan-r", provider: "a", name: "Plan", windows: [
        .init(label: "protected", windowMinutes: 300, usedPercent: 70, resetsAt: firstReset, protectPercent: 90),
        .init(label: "tighter-remaining", windowMinutes: 10_080, usedPercent: 80, resetsAt: secondReset, protectPercent: 100)
    ], sampledAt: now)
    let planQuota = try #require(OverviewSummary.Tokens.compute(hours: nil, accounts: [planRemainingTie], now: now).tightestQuota)
    #expect(planQuota.window.label == "tighter-remaining")
    #expect(planQuota.remainingPercent == 20)
    #expect(planQuota.window.resetsAt == secondReset)

    // Plan windows with equal headroom and equal remaining (h = 0, r = 0): paused (protected) must win.
    let planPausedTie = UsageAccount(id: "plan-p", provider: "a", name: "Plan", windows: [
        .init(label: "unprotected", windowMinutes: 300, usedPercent: 100, resetsAt: firstReset),
        .init(label: "paused", windowMinutes: 10_080, usedPercent: 100, resetsAt: secondReset, protectPercent: 100)
    ], sampledAt: now)
    #expect(UsageWindows.tightestWindow(planPausedTie)?.label == "paused")

    // Per-model pools with equal headroom (h = 20): larger remaining (r = 30 vs 20) wins across pools.
    let poolRemainingTie = UsageAccount(id: "pool-r", provider: "a", name: "Pools", windows: [
        .init(label: "pool-a", windowMinutes: 300, usedPercent: 80, resetsAt: firstReset, model: "A", protectPercent: 100),
        .init(label: "pool-b", windowMinutes: 300, usedPercent: 70, resetsAt: secondReset, model: "B", protectPercent: 90)
    ], sampledAt: now)
    #expect(UsageWindows.tightestWindow(poolRemainingTie)?.label == "pool-b")

    // Per-model pools with equal headroom and equal remaining (h = 0, r = 0): unpaused wins over paused.
    let poolPausedTie = UsageAccount(id: "pool-p", provider: "a", name: "Pools", windows: [
        .init(label: "pool-paused", windowMinutes: 300, usedPercent: 100, resetsAt: firstReset, model: "A", protectPercent: 100),
        .init(label: "pool-unpaused", windowMinutes: 300, usedPercent: 100, resetsAt: secondReset, model: "B")
    ], sampledAt: now)
    #expect(UsageWindows.tightestWindow(poolPausedTie)?.label == "pool-unpaused")
}

@Test func overviewCalendarFavorsAnOngoingMeetingAndSwitchesAtItsEnd() {
    let start = overviewDate("2026-12-04T23:30:00Z")
    let end = overviewDate("2026-12-05T00:30:00Z")
    let next = overviewDate("2026-12-06T09:00:00Z")
    let schedule: [OverviewScheduleItem] = [
        .init(id: "next", title: "Tomorrow", kind: .meeting, timing: .timed(start: next, end: nil)),
        .init(id: "all", title: "All day", kind: .meeting, timing: .allDay(start: end, end: nil)),
        .init(id: "todo", title: "Due soon", kind: .todo, timing: .timed(start: end, end: nil)),
        .init(id: "current", title: "Overnight", kind: .meeting, timing: .timed(start: start, end: end))
    ]
    let before = OverviewSummary.CalendarTile.compute(schedule, now: start.addingTimeInterval(-60))
    #expect(before?.meeting.id == "current")
    #expect(before?.status == .upcoming(startsIn: 60))
    let atStart = OverviewSummary.CalendarTile.compute(schedule, now: start)
    #expect(atStart?.status == .inProgress(endsIn: 3600))
    let afterMidnight = OverviewSummary.CalendarTile.compute(schedule, now: end.addingTimeInterval(-900))
    #expect(afterMidnight?.meeting.id == "current")
    #expect(afterMidnight?.status == .inProgress(endsIn: 900))
    let atEnd = OverviewSummary.CalendarTile.compute(schedule, now: end)
    #expect(atEnd?.meeting.id == "next")
    #expect(atEnd?.status == .upcoming(startsIn: next.timeIntervalSince(end)))
    #expect(OverviewSummary.CalendarTile.compute(schedule, now: next) == nil)
    #expect(OverviewSummary.CalendarTile.compute([], now: next) == nil)
}

@Test func overviewTodayUsesLocalDayOverlapAndPlacesNowAfterEqualStarts() {
    let zone = TimeZone(secondsFromGMT: 9 * 3600)!
    let calendar = overviewCalendar(zone)
    let midnight = overviewDate("2026-12-04T15:00:00Z")
    let tomorrow = overviewDate("2026-12-05T15:00:00Z")
    let now = midnight.addingTimeInterval(3600)
    let schedule: [OverviewScheduleItem] = [
        .init(id: "tomorrow", title: "Tomorrow", kind: .todo, timing: .timed(start: tomorrow, end: nil)),
        .init(id: "future", title: "Future", kind: .routine, timing: .timed(start: now.addingTimeInterval(30), end: nil)),
        .init(id: "same-b", title: "Equal B", kind: .meeting, timing: .timed(start: now, end: nil)),
        .init(id: "same-a", title: "Equal A", kind: .todo, timing: .timed(start: now, end: nil)),
        .init(id: "all", title: "All day", kind: .event, timing: .allDay(start: midnight, end: nil)),
        .init(id: "multi", title: "Multiday", kind: .event,
              timing: .allDay(start: midnight.addingTimeInterval(-86_400), end: tomorrow)),
        .init(id: "past-day", title: "Yesterday", kind: .event,
              timing: .allDay(start: midnight.addingTimeInterval(-86_400), end: midnight)),
        .init(id: "crossing", title: "Overnight", kind: .meeting,
              timing: .timed(start: midnight.addingTimeInterval(-120), end: midnight.addingTimeInterval(120))),
        .init(id: "ends-at-midnight", title: "Yesterday", kind: .meeting,
              timing: .timed(start: midnight.addingTimeInterval(-120), end: midnight))
    ]
    let timeline = TodayTimeline.compute(schedule, now: now, calendar: calendar)
    #expect(timeline.allDay.map(\.id) == ["multi", "all"])
    #expect(timeline.timed.map(\.id) == ["crossing", "same-a", "same-b", "future"])
    #expect(timeline.nowIndex == 3)
    #expect(TodayTimeline.compute(schedule, now: now.addingTimeInterval(31), calendar: calendar).nowIndex == 4)
    #expect(TodayTimeline.compute([schedule[1]], now: now, calendar: calendar).nowIndex == 0)
    #expect(TodayTimeline.compute([], now: now, calendar: calendar).nowIndex == 0)
}

@Test func overviewTodayHandlesTheRepeatedClockHourInActualOrder() throws {
    let zone = try #require(TimeZone(identifier: "America/New_York"))
    let first = overviewDate("2026-11-01T05:30:00Z") // 01:30 before the clocks turn back.
    let second = overviewDate("2026-11-01T06:15:00Z") // 01:15 after the clocks turn back.
    let events: [OverviewScheduleItem] = [
        .init(id: "second", title: "Second", kind: .meeting, timing: .timed(start: second, end: nil)),
        .init(id: "first", title: "First", kind: .meeting, timing: .timed(start: first, end: nil))
    ]
    let result = TodayTimeline.compute(events, now: first.addingTimeInterval(60), calendar: overviewCalendar(zone))
    #expect(result.timed.map(\.id) == ["first", "second"])
    #expect(result.nowIndex == 1)
}
