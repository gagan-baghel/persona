import Foundation
import Testing

@testable import PersonaWire

/// The phone Resources page's three summary tiles (#23628).
@Suite struct ResourcesTilesTests {
    private let now = Date(timeIntervalSince1970: 1_800_000_000)

    // MARK: - Tightest quota

    @Test func tightestQuotaPicksTheAccountWithTheLeastRoomAndItsTightestWindow() throws {
        let resets = now.addingTimeInterval(2 * 3600)
        let calm = UsageAccount(id: "calm", provider: "codex", name: "Codex", windows: [
            UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 20, resetsAt: resets),
        ], sampledAt: now)
        let tight = UsageAccount(id: "tight", provider: "claude", name: "Claude", windows: [
            UsageWindow(label: "7d", windowMinutes: 10_080, usedPercent: 40, resetsAt: resets.addingTimeInterval(86_400)),
            UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 86, resetsAt: resets),
        ], sampledAt: now)

        let tile = try #require(ResourcesQuotaTile.tightest([calm, tight], now: now))
        #expect(tile.accountID == "tight")
        #expect(tile.account == "Claude")
        #expect(tile.window == "5h")
        #expect(tile.remaining == 14)
        #expect(tile.tone == .caution) // under 20% left; danger starts under 5%
        #expect(tile.resetsAt == resets)
        #expect(!tile.stale)
    }

    @Test func tightestQuotaNamesAModelAllowanceWithItsModel() throws {
        let account = UsageAccount(id: "a", provider: "claude", name: "Claude", windows: [
            UsageWindow(label: "7d", windowMinutes: 10_080, usedPercent: 70, resetsAt: nil, model: "Opus"),
        ], sampledAt: now)
        let tile = try #require(ResourcesQuotaTile.tightest([account], now: now))
        #expect(tile.window == "7d · Opus")
        #expect(tile.remaining == 30)
        #expect(tile.tone == .calm)
    }

    @Test func tightestQuotaLeavesOutHiddenProvidersAndResetWindows() throws {
        let hiddenTight = UsageAccount(id: "h", provider: "Claude", name: "Claude", windows: [
            UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 99, resetsAt: nil),
        ], sampledAt: now)
        let passed = UsageAccount(id: "p", provider: "codex", name: "Old", windows: [
            UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 95, resetsAt: now.addingTimeInterval(-60)),
        ], sampledAt: now)
        let shown = UsageAccount(id: "s", provider: "codex", name: "Codex", windows: [
            UsageWindow(label: "7d", windowMinutes: 10_080, usedPercent: 50, resetsAt: nil),
        ], sampledAt: now)

        let tile = try #require(ResourcesQuotaTile.tightest([hiddenTight, passed, shown], hidden: ["claude"], now: now))
        #expect(tile.accountID == "s")
        #expect(tile.remaining == 50)
        #expect(ResourcesQuotaTile.tightest([hiddenTight], hidden: ["claude"], now: now) == nil)
        #expect(ResourcesQuotaTile.tightest([], now: now) == nil)
    }

    @Test func tightestQuotaKeepsAStaleAccountMarked() throws {
        var account = UsageAccount(id: "a", provider: "codex", name: "Codex", windows: [
            UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 10, resetsAt: nil),
        ], sampledAt: now)
        account.stale = true
        let tile = try #require(ResourcesQuotaTile.tightest([account], now: now))
        #expect(tile.stale)
        #expect(tile.remaining == 90)
    }

    @Test func tightestQuotaReadsAsDangerUnderFivePercentLeft() throws {
        let account = UsageAccount(id: "a", provider: "codex", name: "Codex", windows: [
            UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 97, resetsAt: nil),
        ], sampledAt: now)
        let tile = try #require(ResourcesQuotaTile.tightest([account], now: now))
        #expect(tile.remaining == 3)
        #expect(tile.tone == .danger)
    }

    // MARK: - Computers counts

    @Test func fleetCountsBusyAndOfflineFromTheExceptions() {
        let summary = ResourcesFleetSummary(online: 3, total: 5, cpuPercent: 50, cores: 40, memPercent: 60,
                                            memUsed: 6, memTotal: 10, exceptions: [
            ResourcesFleetException(id: "a", name: "A", cpuPercent: 95, level: .critical),
            ResourcesFleetException(id: "b", name: "B", memPercent: 85, level: .warning),
            ResourcesFleetException(id: "c", name: "C", level: .offline),
            ResourcesFleetException(id: "d", name: "D", level: .offline),
        ])
        #expect(summary.busyCount == 2)
        #expect(summary.offlineCount == 2)
        #expect(summary.anyCritical)

        let calm = ResourcesFleetSummary(online: 1, total: 1, cpuPercent: 10, cores: 8, memPercent: 20,
                                         memUsed: 2, memTotal: 10, exceptions: [
            ResourcesFleetException(id: "b", name: "B", memPercent: 85, level: .warning),
        ])
        #expect(calm.busyCount == 1)
        #expect(calm.offlineCount == 0)
        #expect(!calm.anyCritical)
    }

    // MARK: - Today sparkline

    @Test func sparklineSpansMidnightToNowAndNoneToUsed() throws {
        let day = "2026-12-05"
        func hour(_ h: Int, _ tokens: Int64) -> UsageHour {
            UsageHour(t: 1_700_000_000 + Int64(h) * 3600, date: day, hour: h,
                      tokens: UsageTokens(input: tokens, cacheWrite: 0, cacheRead: 0, output: 0, requests: 1))
        }
        let hours = UsageHours(zone: "UTC", hours: [hour(8, 100), hour(9, 300)], machines: [],
                               total: UsageTokens(input: 400, cacheWrite: 0, cacheRead: 0, output: 0, requests: 2))
        // Now: the end of hour 9 (10:00).
        let curve = ResourcesTodayCurve.build(hours: hours, used: 400, now: Date(timeIntervalSince1970: 1_700_000_000 + 10 * 3600))
        let points = curve.sparkline()
        let first = try #require(points.first)
        let last = try #require(points.last)
        #expect(first.hour == 0 && first.value == 0)
        #expect(last.hour == 1 && last.value == 1)
        #expect(points.allSatisfy { (0...1).contains($0.hour) && (0...1).contains($0.value) })
        // Cumulative: never goes down.
        #expect(zip(points, points.dropFirst()).allSatisfy { $0.value <= $1.value })
    }

    @Test func sparklineOfAnEmptyDayStaysFlat() {
        let hours = UsageHours(zone: "UTC", hours: [], machines: [], total: UsageTokens())
        let curve = ResourcesTodayCurve.build(hours: hours, used: 0, now: now)
        #expect(curve.sparkline().allSatisfy { $0.value == 0 })
    }
}
