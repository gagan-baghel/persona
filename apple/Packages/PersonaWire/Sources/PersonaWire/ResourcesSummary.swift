import Foundation

// Pure computations for the unified Resources page (#21802, aligned with web's ResourcesSummary.tsx #21789):
// today's token pace and 24-hour curve, online computers' core-weighted CPU and used/total memory with exceptions,
// and section anchor identifiers. Foundation-only so every Apple target and `swift test` share the exact same rules.

/// Detail sections below the Resources overview cards, in page order.
public nonisolated enum ResourcesSection: String, Hashable, Sendable, CaseIterable {
    case tokens
    case computers
    case quotas
}

/// One scoped computer's minimal input for computing the fleet overview.
public nonisolated struct ResourcesFleetMachine: Hashable, Sendable {
    public var id: String
    public var name: String
    public var online: Bool
    public var cores: Int?
    public var memory: Int64?
    public var metrics: MachineMetrics?

    public init(id: String, name: String, online: Bool, cores: Int? = nil, memory: Int64? = nil, metrics: MachineMetrics? = nil) {
        self.id = id
        self.name = name
        self.online = online
        self.cores = cores
        self.memory = memory
        self.metrics = metrics
    }
}

/// A computer that needs attention in the Computers overview card: busy (CPU >= 75/90% or Memory >= 80/90%) or offline.
public nonisolated struct ResourcesFleetException: Hashable, Sendable, Identifiable {
    public enum Level: Int, Comparable, Hashable, Sendable {
        case critical = 0
        case warning = 1
        case offline = 2

        public static func < (a: Self, b: Self) -> Bool { a.rawValue < b.rawValue }
    }

    public var id: String
    public var name: String
    public var cpuPercent: Int?
    public var memPercent: Int?
    public var level: Level

    public init(id: String, name: String, cpuPercent: Int? = nil, memPercent: Int? = nil, level: Level) {
        self.id = id
        self.name = name
        self.cpuPercent = cpuPercent
        self.memPercent = memPercent
        self.level = level
    }
}

/// Online computers' core-weighted CPU and used/total memory, plus only the computers with exceptions (matching web's `fleetOf`).
public nonisolated struct ResourcesFleetSummary: Hashable, Sendable {
    public var online: Int
    public var total: Int
    public var cpuPercent: Double?
    public var cores: Int?
    public var memPercent: Double?
    public var memUsed: Int64?
    public var memTotal: Int64?
    public var exceptions: [ResourcesFleetException]

    public init(online: Int, total: Int, cpuPercent: Double?, cores: Int?, memPercent: Double?, memUsed: Int64?, memTotal: Int64?, exceptions: [ResourcesFleetException]) {
        self.online = online
        self.total = total
        self.cpuPercent = cpuPercent
        self.cores = cores
        self.memPercent = memPercent
        self.memUsed = memUsed
        self.memTotal = memTotal
        self.exceptions = exceptions
    }

    public static func compute(_ machines: [ResourcesFleetMachine]) -> ResourcesFleetSummary {
        var cpuSum: Double = 0
        var totalCores = 0
        var cpuCounted = 0
        var memUsedSum: Int64 = 0
        var memTotalSum: Int64 = 0
        var onlineCount = 0
        var rawExceptions: [(index: Int, item: ResourcesFleetException)] = []

        for (index, m) in machines.enumerated() {
            if !m.online {
                rawExceptions.append((index, ResourcesFleetException(id: m.id, name: m.name, level: .offline)))
                continue
            }
            onlineCount += 1
            guard let metrics = m.metrics, metrics.online else { continue }

            let sample = metrics.latest
            let cpu = sample?.cpu.flatMap { $0.isFinite ? $0 : nil }
            let machineCores = positive(metrics.system?.cores) ?? positive(m.cores) ?? 1

            let machineMemTotal = positive(sample?.memTotal) ?? positive(metrics.system?.memory) ?? positive(m.memory)
            let machineMemUsed: Int64? = sample.flatMap { $0.memUsed >= 0 ? $0.memUsed : nil }
            let memPct: Double? = if let used = machineMemUsed, let total = machineMemTotal, total > 0 {
                100.0 * Double(used) / Double(total)
            } else {
                nil
            }

            if let cpu {
                cpuSum += cpu * Double(machineCores)
                totalCores += machineCores
                cpuCounted += 1
            }
            if let used = machineMemUsed, let total = machineMemTotal {
                memUsedSum += used
                memTotalSum += total
            }

            let cpuLevel = MetricLevel.of(cpu, warn: 75, crit: 90)
            let memLevel = MetricLevel.of(memPct, warn: 80, crit: 90)
            if cpuLevel > .normal || memLevel > .normal {
                let excLevel: ResourcesFleetException.Level = (cpuLevel == .critical || memLevel == .critical) ? .critical : .warning
                rawExceptions.append((index, ResourcesFleetException(
                    id: m.id,
                    name: m.name,
                    cpuPercent: cpuLevel > .normal ? cpu.map { Int($0.rounded()) } : nil,
                    memPercent: memLevel > .normal ? memPct.map { Int($0.rounded()) } : nil,
                    level: excLevel
                )))
            }
        }

        let sorted = rawExceptions
            .sorted { l, r in l.item.level != r.item.level ? l.item.level < r.item.level : l.index < r.index }
            .map(\.item)

        return ResourcesFleetSummary(
            online: onlineCount,
            total: machines.count,
            cpuPercent: cpuCounted > 0 && totalCores > 0 ? cpuSum / Double(totalCores) : nil,
            cores: cpuCounted > 0 ? totalCores : nil,
            memPercent: memTotalSum > 0 ? 100.0 * Double(memUsedSum) / Double(memTotalSum) : nil,
            memUsed: memTotalSum > 0 ? memUsedSum : nil,
            memTotal: memTotalSum > 0 ? memTotalSum : nil,
            exceptions: sorted
        )
    }

    private static func positive(_ value: Int?) -> Int? {
        guard let value, value > 0 else { return nil }
        return value
    }

    private static func positive(_ value: Int64?) -> Int64? {
        guard let value, value > 0 else { return nil }
        return value
    }
}

/// Today's tokens KPIs for the Resources overview card: pace first, then today's hours sum, then computer cards' today sum.
public nonisolated struct ResourcesTodaySummary: Hashable, Sendable {
    public var used: Int64
    public var projected: Int64?
    public var aheadPercent: Int?
    public var perMinute: Int64
    public var hitRate: Double?
    public var requests: Int
    public var cardsKnown: Bool

    public init(used: Int64, projected: Int64?, aheadPercent: Int?, perMinute: Int64, hitRate: Double?, requests: Int, cardsKnown: Bool) {
        self.used = used
        self.projected = projected
        self.aheadPercent = aheadPercent
        self.perMinute = perMinute
        self.hitRate = hitRate
        self.requests = requests
        self.cardsKnown = cardsKnown
    }

    public static func compute(hours: UsageHours?, cards: [UsageCard]) -> ResourcesTodaySummary {
        var cardTokens = UsageTokens()
        var perMinute: Int64 = 0
        for card in cards {
            cardTokens = cardTokens + card.today
            perMinute += card.perMinute
        }
        let cardsKnown = !cards.isEmpty
        let pace = hours?.pace
        let fromHours: Int64? = hours.map { h in
            guard let day = h.hours.last?.date else { return 0 }
            return h.hours.filter { $0.date == day }.reduce(Int64(0)) { $0 + $1.tokens.total }
        }
        let used = pace?.today ?? fromHours ?? cardTokens.total
        return ResourcesTodaySummary(
            used: used,
            projected: pace?.projected,
            aheadPercent: pace?.aheadPercent,
            perMinute: perMinute,
            hitRate: cardTokens.hitRate,
            requests: cardTokens.requests,
            cardsKnown: cardsKnown
        )
    }
}

/// Today's cumulative 24-hour curve, optional usual-day curve and projection curve (matching web's `TodayChart`).
public nonisolated struct ResourcesTodayCurve: Hashable, Sendable {
    public struct Point: Hashable, Sendable {
        public var hour: Double
        public var value: Double

        public init(hour: Double, value: Double) {
            self.hour = hour
            self.value = value
        }
    }

    public var nowHour: Double
    public var used: Double
    public var projected: Double?
    public var usualDay: Double?
    public var maxY: Double
    public var todayPoints: [Point]
    public var projectedPoints: [Point]
    public var usualPoints: [Point]

    public static func build(hours: UsageHours, used: Int64, now: Date = .now) -> ResourcesTodayCurve {
        let pace = hours.pace
        let lastDate = hours.hours.last?.date
        let today = lastDate.map { d in hours.hours.filter { $0.date == d } } ?? []
        let last = today.last
        let nowHour: Double = if let last {
            min(Double(last.hour + 1), Double(last.hour) + max(0, now.timeIntervalSince1970 - Double(last.t)) / 3600.0)
        } else {
            0
        }

        let usedDouble = Double(max(0, used))
        let sumHours = today.reduce(Int64(0)) { $0 + $1.tokens.total }
        let scale = sumHours > 0 ? usedDouble / Double(sumHours) : 1.0

        var todayPoints: [Point] = [Point(hour: 0, value: 0)]
        var running: Double = 0
        for h in today {
            if Double(h.hour + 1) > nowHour { break }
            running += Double(h.tokens.total) * scale
            todayPoints.append(Point(hour: Double(h.hour + 1), value: running))
        }
        todayPoints.append(Point(hour: nowHour, value: usedDouble))

        func usualAt(_ h: Double) -> Double {
            guard let pace else { return 0 }
            var sum: Double = 0
            for i in 0..<24 {
                if Double(i) >= h { break }
                let hourly = i < pace.usualHours.count ? Double(pace.usualHours[i]) : 0
                sum += hourly * min(1.0, h - Double(i))
            }
            return sum
        }

        var usualPoints: [Point] = []
        var projectedPoints: [Point] = []
        var usualDayValue: Double? = nil
        var projectedValue: Double? = nil

        if let pace {
            let uDay = usualAt(24)
            usualDayValue = uDay
            projectedValue = Double(max(0, pace.projected))
            usualPoints = (0...24).map { h in Point(hour: Double(h), value: usualAt(Double(h))) }

            let uNow = usualAt(nowHour)
            let rest = uDay - uNow
            let target = Double(max(0, pace.projected))
            projectedPoints = [Point(hour: nowHour, value: usedDouble)]
            let startHour = min(24, Int(ceil(nowHour)))
            if startHour <= 24 {
                for h in startHour...24 {
                    let hd = Double(h)
                    let frac: Double
                    if rest > 0 {
                        frac = (usualAt(hd) - uNow) / rest
                    } else {
                        let span = max(24.0 - nowHour, 1.0)
                        frac = (hd - nowHour) / span
                    }
                    let val = usedDouble + frac * (target - usedDouble)
                    if hd > nowHour || projectedPoints.count == 1 {
                        projectedPoints.append(Point(hour: hd, value: max(0, val)))
                    }
                }
            }
        }

        let maxY = max(1.0, usedDouble, projectedValue ?? 0, usualDayValue ?? 0) * 1.12
        return ResourcesTodayCurve(
            nowHour: nowHour,
            used: usedDouble,
            projected: projectedValue,
            usualDay: usualDayValue,
            maxY: maxY,
            todayPoints: todayPoints,
            projectedPoints: projectedPoints,
            usualPoints: usualPoints
        )
    }
}
