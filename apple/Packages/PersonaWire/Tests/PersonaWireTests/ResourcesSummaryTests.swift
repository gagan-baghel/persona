import Foundation
import Testing

@testable import PersonaWire

@Suite struct ResourcesSummaryTests {
    // MARK: - UsagePace decoding & aheadPercent

    @Test func decodesUsageHoursWithPace() throws {
        let json = """
        {
          "zone": "UTC",
          "machines": [],
          "hours": [
            {"t": 1700000000, "date": "2026-12-05", "hour": 8, "in": 1000, "cache_write": 2000, "cache_read": 5000, "out": 500, "req": 4},
            {"t": 1700003600, "date": "2026-12-05", "hour": 9, "in": 1500, "cache_write": 2500, "cache_read": 7500, "out": 1000, "req": 6}
          ],
          "total": {"in": 2500, "cache_write": 4500, "cache_read": 12500, "out": 1500, "req": 10},
          "pace": {
            "today": 21000,
            "usual_by_now": 14000,
            "usual_day": 60000,
            "projected": 90000,
            "days": 14,
            "usual_hours": [1000, 1000, 1000, 1000, 1000, 1000, 1000, 1000, 2000, 4000, 5000, 5000, 5000, 5000, 4000, 4000, 4000, 4000, 3000, 2000, 2000, 1000, 1000, 1000]
          },
          "stored": true
        }
        """
        let decoded = try JSONDecoder().decode(UsageHours.self, from: Data(json.utf8))
        let pace = try #require(decoded.pace)
        #expect(pace.today == 21_000)
        #expect(pace.usualByNow == 14_000)
        #expect(pace.usualDay == 60_000)
        #expect(pace.projected == 90_000)
        #expect(pace.days == 14)
        #expect(pace.usualHours.count == 24)
        #expect(pace.aheadPercent == 50)
    }

    @Test func decodesUsageHoursWithoutPaceGracefully() throws {
        let json = """
        {
          "zone": "UTC",
          "machines": [],
          "hours": [
            {"t": 1700000000, "date": "2026-12-05", "hour": 10, "in": 1000, "cache_write": 0, "cache_read": 3000, "out": 500, "req": 2}
          ],
          "total": {"in": 1000, "cache_write": 0, "cache_read": 3000, "out": 500, "req": 2},
          "stored": true
        }
        """
        let decoded = try JSONDecoder().decode(UsageHours.self, from: Data(json.utf8))
        #expect(decoded.pace == nil)
        let summary = ResourcesTodaySummary.compute(hours: decoded, cards: [])
        #expect(summary.used == 4500)
        #expect(summary.projected == nil)
        #expect(summary.aheadPercent == nil)
        #expect(!summary.cardsKnown)
    }

    @Test func paceAheadPercentHandlesBelowZeroAndNoUsual() {
        let below = UsagePace(today: 6_000, usualByNow: 10_000, usualDay: 40_000, projected: 24_000, days: 7, usualHours: [])
        #expect(below.aheadPercent == -40)

        let zero = UsagePace(today: 5_000, usualByNow: 0, usualDay: 0, projected: 0, days: 0, usualHours: [])
        #expect(zero.aheadPercent == nil)
    }

    @Test func todaySummaryFallsBackToCardsAndSumsLiveFields() {
        let cardA = UsageCard(
            today: UsageTokens(input: 100, cacheWrite: 200, cacheRead: 700, output: 100, requests: 5),
            perMinute: 300,
            recent: []
        )
        let cardB = UsageCard(
            today: UsageTokens(input: 50, cacheWrite: 50, cacheRead: 200, output: 50, requests: 3),
            perMinute: 120,
            recent: []
        )
        let summary = ResourcesTodaySummary.compute(hours: nil, cards: [cardA, cardB])
        #expect(summary.used == 1450)
        #expect(summary.projected == nil)
        #expect(summary.perMinute == 420)
        #expect(summary.requests == 8)
        #expect(summary.cardsKnown)
        #expect(summary.hitRate != nil)
    }

    // MARK: - ResourcesTodayCurve

    @Test func todayCurveBuildsCumulativePointsWithAndWithoutPace() {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = .gmt
        let now = cal.date(from: DateComponents(year: 2026, month: 12, day: 5, hour: 12, minute: 30))!

        let h1Time = Int64(cal.date(from: DateComponents(year: 2026, month: 12, day: 5, hour: 9))!.timeIntervalSince1970)
        let h2Time = Int64(cal.date(from: DateComponents(year: 2026, month: 12, day: 5, hour: 12))!.timeIntervalSince1970)
        let h1 = UsageHour(t: h1Time, date: "2026-12-05", hour: 9, tokens: UsageTokens(input: 1000))
        let h2 = UsageHour(t: h2Time, date: "2026-12-05", hour: 12, tokens: UsageTokens(input: 2000))
        let usualHours = (0..<24).map { _ in Int64(500) }
        let pace = UsagePace(today: 6000, usualByNow: 6250, usualDay: 12_000, projected: 11_520, days: 10, usualHours: usualHours)
        let withPace = UsageHours(zone: "UTC", hours: [h1, h2], machines: [], total: UsageTokens(), pace: pace)

        let curve = ResourcesTodayCurve.build(hours: withPace, used: 6000, now: now)
        #expect(curve.nowHour == 12.5)
        #expect(curve.todayPoints.first == ResourcesTodayCurve.Point(hour: 0, value: 0))
        #expect(curve.todayPoints.last == ResourcesTodayCurve.Point(hour: 12.5, value: 6000))
        #expect(curve.usualPoints.count == 25)
        #expect(curve.projectedPoints.first == ResourcesTodayCurve.Point(hour: 12.5, value: 6000))
        #expect(curve.projectedPoints.last?.hour == 24)
        #expect(abs((curve.projectedPoints.last?.value ?? 0) - 11_520) < 1)

        // Without pace: today curve renders cleanly, usual & projected remain empty.
        let withoutPace = UsageHours(zone: "UTC", hours: [h1, h2], machines: [], total: UsageTokens(), pace: nil)
        let degraded = ResourcesTodayCurve.build(hours: withoutPace, used: 3000, now: now)
        #expect(degraded.todayPoints.last == ResourcesTodayCurve.Point(hour: 12.5, value: 3000))
        #expect(degraded.usualPoints.isEmpty)
        #expect(degraded.projectedPoints.isEmpty)
        #expect(degraded.projected == nil)
        #expect(degraded.usualDay == nil)
    }

    // MARK: - ResourcesFleetSummary

    @Test func fleetSummaryComputesCoreWeightedCPUAndTotalMemoryAndExceptionsOnly() throws {
        func metrics(id: String, cpu: Double, memUsed: Int64, memTotal: Int64, cores: Int) -> MachineMetrics {
            MachineMetrics(
                machineID: id,
                online: true,
                system: MachineSystem(os: "linux", distro: "ubuntu", name: "Ubuntu", cores: cores, memory: memTotal),
                latest: MetricSample(
                    t: 1_700_000_000,
                    cpu: cpu,
                    memUsed: memUsed,
                    memTotal: memTotal,
                    swapUsed: 0,
                    swapTotal: 0,
                    diskUsed: 0,
                    diskTotal: 0
                ),
                points: []
            )
        }

        // 32-core server at 95% CPU (critical), 64/128 GB mem
        let serverM = metrics(id: "server", cpu: 95, memUsed: 64_000_000_000, memTotal: 128_000_000_000, cores: 32)
        // 8-core laptop at 20% CPU (normal), 8/16 GB mem
        let laptopM = metrics(id: "laptop", cpu: 20, memUsed: 8_000_000_000, memTotal: 16_000_000_000, cores: 8)
        // 16-core studio at 40% CPU, 84.375% memory (warning)
        let studioM = metrics(id: "studio", cpu: 40, memUsed: 54_000_000_000, memTotal: 64_000_000_000, cores: 16)

        let summary = ResourcesFleetSummary.compute([
            ResourcesFleetMachine(id: "laptop", name: "MacBook", online: true, cores: 8, memory: 16_000_000_000, metrics: laptopM),
            ResourcesFleetMachine(id: "nas", name: "NAS", online: false, cores: 4, memory: 16_000_000_000, metrics: nil),
            ResourcesFleetMachine(id: "studio", name: "Mac Studio", online: true, cores: 16, memory: 64_000_000_000, metrics: studioM),
            ResourcesFleetMachine(id: "server", name: "Server", online: true, cores: 32, memory: 128_000_000_000, metrics: serverM),
        ])

        #expect(summary.total == 4)
        #expect(summary.online == 3)
        #expect(summary.cores == 56) // 32 + 8 + 16 (offline excluded)
        // Core-weighted CPU: (95*32 + 20*8 + 40*16) / 56 = (3040 + 160 + 640) / 56 = 3840 / 56 = 68.5714...
        let cpu = try #require(summary.cpuPercent)
        #expect(abs(cpu - (3840.0 / 56.0)) < 0.01)

        // Memory totals: used = 126 GB, total = 208 GB -> 60.5769%
        #expect(summary.memUsed == 126_000_000_000)
        #expect(summary.memTotal == 208_000_000_000)
        let mem = try #require(summary.memPercent)
        #expect(abs(mem - (126.0 / 208.0 * 100.0)) < 0.01)

        // Exceptions: normal laptop omitted; ordered critical -> warning -> offline
        #expect(summary.exceptions.map(\.id) == ["server", "studio", "nas"])
        #expect(summary.exceptions.map(\.level) == [.critical, .warning, .offline])
        #expect(summary.exceptions[0].cpuPercent == 95)
        #expect(summary.exceptions[0].memPercent == nil)
        #expect(summary.exceptions[1].cpuPercent == nil)
        #expect(summary.exceptions[1].memPercent == 84)
    }

    // MARK: - UsageWindows remaining & ordering

    @Test func subscriptionQuotasRemainingToneAndSorting() {
        let calm = UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 30, resetsAt: nil)
        let warn = UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 85, resetsAt: nil)
        let crit = UsageWindow(label: "7d", windowMinutes: 10_080, usedPercent: 96, resetsAt: nil)
        let protected = UsageWindow(label: "5h", windowMinutes: 300, usedPercent: 66, resetsAt: nil, protectPercent: 75)

        #expect(UsageWindows.remainingPercent(30) == 70)
        #expect(UsageWindows.remainingPercent(110) == 0)
        #expect(UsageWindows.remainingPercent(-5) == 100)

        #expect(UsageWindows.windowTone(calm) == .calm)
        #expect(UsageWindows.windowTone(warn) == .caution)
        #expect(UsageWindows.windowTone(crit) == .danger)
        #expect(UsageWindows.windowTone(protected) == .caution)

        let a = UsageAccount(id: "a", provider: "claude", name: "Calm", windows: [calm], sampledAt: nil)
        let b = UsageAccount(id: "b", provider: "codex", name: "Tight", windows: [crit], sampledAt: nil)
        let c = UsageAccount(id: "c", provider: "claude", name: "Mid", windows: [warn], sampledAt: nil)

        let ordered = UsageWindows.sortedByTightest([a, b, c])
        #expect(ordered.map(\.id) == ["b", "c", "a"])
    }
}
