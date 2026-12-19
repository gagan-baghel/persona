import Foundation

/// Independent presentation summaries for the four morning Overview tiles.
public nonisolated enum OverviewSummary {
    public struct Computers: Hashable, Sendable {
        public struct CPUPoint: Hashable, Sendable, Identifiable {
            public let start: Date
            public let percent: Double?
            public var id: Date { start }
        }

        public let fleet: ResourcesFleetSummary
        /// Half-hour buckets from local midnight through now. A nil percentage marks a gap.
        public let cpuTrend: [CPUPoint]

        public static func compute(
            machines: [ResourcesFleetMachine], historyByMachine: [String: [MetricPoint]], now: Date, calendar: Calendar
        ) -> Self {
            let start = calendar.startOfDay(for: now)
            let step: TimeInterval = 1800
            let count = Int(now.timeIntervalSince(start) / step) + 1
            var fleetBuckets = Array(repeating: (sum: 0.0, weight: 0.0), count: count)

            for machine in machines where machine.online {
                guard let history = historyByMachine[machine.id], !history.isEmpty else { continue }
                let cores = [machine.metrics?.system?.cores, machine.cores].compactMap { $0 }.first { $0 > 0 } ?? 1
                var machineBuckets = Array(repeating: (sum: 0.0, count: 0), count: count)
                for point in history where !point.isGap {
                    guard let cpu = point.cpu, (0...100).contains(cpu), point.date >= start, point.date <= now else { continue }
                    let bucket = Int(point.date.timeIntervalSince(start) / step)
                    machineBuckets[bucket].sum += cpu
                    machineBuckets[bucket].count += 1
                }
                for (index, bucket) in machineBuckets.enumerated() where bucket.count > 0 {
                    let average = bucket.sum / Double(bucket.count)
                    fleetBuckets[index].sum += average * Double(cores)
                    fleetBuckets[index].weight += Double(cores)
                }
            }

            let trend = if fleetBuckets.contains(where: { $0.weight > 0 }) {
                fleetBuckets.enumerated().map { index, bucket in
                    CPUPoint(start: start.addingTimeInterval(Double(index) * step),
                             percent: bucket.weight > 0 ? bucket.sum / bucket.weight : nil)
                }
            } else {
                [CPUPoint]()
            }
            return Self(fleet: ResourcesFleetSummary.compute(machines), cpuTrend: trend)
        }
    }

    public struct Tokens: Hashable, Sendable {
        public struct Quota: Hashable, Sendable {
            public let account: UsageAccount
            public let window: UsageWindow
            public var remainingPercent: Double { UsageWindows.remainingPercent(window.usedPercent) }
            public var headroom: Double { UsageWindows.headroom(window) }
            public var tone: UsageWindows.Tone { UsageWindows.windowTone(window) }
        }

        /// Today's tokens so far, by the Resources page's first card's rule (`ResourcesTodaySummary`): the hub's pace when
        /// it sends one, else today's hours, else the computer cards' today; nil with none of them.
        public let today: Int64?
        /// Today against a usual day by this time of day, in whole percent: the pace's, which compares `today` itself.
        /// Nil without a pace (an older hub, no history yet), so a part of a day is never set against whole days.
        public let aheadPercent: Int?
        public let tightestQuota: Quota?

        /// Pass `GET /api/v1/usage/hours` (nil when it failed) and the computer cards' usage as the fallback.
        public static func compute(
            hours: UsageHours?, cards: [UsageCard] = [], accounts: [UsageAccount], now: Date
        ) -> Self {
            let usage = ResourcesTodaySummary.compute(hours: hours, cards: cards)
            let today: Int64? = hours != nil || !cards.isEmpty ? usage.used : nil
            let account = UsageWindows.top(UsageWindows.live(accounts, now: now), n: 1).first
            let quota = account.flatMap { account in
                UsageWindows.tightestWindow(account).map { Quota(account: account, window: $0) }
            }
            return Self(today: today, aheadPercent: usage.aheadPercent, tightestQuota: quota)
        }
    }

    public struct KnowledgeBase: Hashable, Sendable {
        public let totalEntries: Int?
        public let segments: [KBStats.Segment]
        public let recent: KBStats.RecentActivity?

        public static func compute(stats: KBStats?, activity: [KBStats.EntryActivity]?, now: Date) -> Self {
            Self(totalEntries: stats?.entries?.total, segments: stats?.entries?.segments ?? [],
                 recent: activity.map { KBStats.RecentActivity.compute($0, now: now) })
        }
    }

    public struct CalendarTile: Hashable, Sendable {
        public enum Status: Hashable, Sendable {
            case upcoming(startsIn: TimeInterval)
            case inProgress(endsIn: TimeInterval)
        }

        public let meeting: OverviewScheduleItem
        public let status: Status

        /// An ongoing timed meeting takes precedence. Within each state the earliest start wins.
        public static func compute(_ items: [OverviewScheduleItem], now: Date) -> Self? {
            var ongoing: Self?
            var upcoming: Self?
            for item in items where item.kind == .meeting {
                guard case let .timed(start, end) = item.timing else { continue }
                if start > now {
                    if upcoming.map({ item.startsBefore($0.meeting) }) ?? true {
                        upcoming = Self(meeting: item, status: .upcoming(startsIn: start.timeIntervalSince(now)))
                    }
                } else if let end, end > now, ongoing.map({ item.startsBefore($0.meeting) }) ?? true {
                    ongoing = Self(meeting: item, status: .inProgress(endsIn: end.timeIntervalSince(now)))
                }
            }
            return ongoing ?? upcoming
        }
    }
}
