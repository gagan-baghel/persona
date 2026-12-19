import Foundation

// Pure values behind the three summary tiles at the top of the phone Resources page (#23628, the layout picked for
// #21802): today's tokens with a small curve, the computers' counts, and the tightest subscription quota. They reuse the
// overview summaries of #23447 (ResourcesSummary.swift) and the quota rules of UsageWindows.swift; nothing here is
// computed twice. Foundation-only so `swift test` covers them.

/// The tightest subscription window across the accounts shown: the account with the least headroom first
/// (`UsageWindows.sortedByTightest`), then its tightest window (`UsageWindows.tightestWindow`), as the web does.
public nonisolated struct ResourcesQuotaTile: Equatable, Sendable {
    public var accountID: String
    public var account: String
    /// The window's label, with its model when it is a model's own allowance ("7d · Opus").
    public var window: String
    /// Remaining percentage, 0...100.
    public var remaining: Double
    public var tone: UsageWindows.Tone
    public var resetsAt: Date?
    /// The hub marked the account's numbers out of date.
    public var stale: Bool

    public init(accountID: String, account: String, window: String, remaining: Double, tone: UsageWindows.Tone,
                resetsAt: Date?, stale: Bool) {
        self.accountID = accountID
        self.account = account
        self.window = window
        self.remaining = remaining
        self.tone = tone
        self.resetsAt = resetsAt
        self.stale = stale
    }

    /// The tile for `accounts` as the quotas section shows them: live samples and windows only (`UsageWindows.live`),
    /// providers the user hid left out (`hidden`, lowercased). Nil when nothing is left to show.
    public static func tightest(_ accounts: [UsageAccount], hidden: Set<String> = [], now: Date = .now) -> ResourcesQuotaTile? {
        let visible = UsageWindows.live(accounts, now: now).filter { !hidden.contains($0.provider.lowercased()) }
        for account in UsageWindows.sortedByTightest(visible) {
            guard let w = UsageWindows.tightestWindow(account) else { continue }
            return ResourcesQuotaTile(
                accountID: account.id,
                account: account.name,
                window: w.model.map { "\(w.label) · \($0)" } ?? w.label,
                remaining: UsageWindows.remainingPercent(w.usedPercent),
                tone: UsageWindows.windowTone(w),
                resetsAt: w.resetsAt,
                stale: account.stale
            )
        }
        return nil
    }
}

public extension ResourcesFleetSummary {
    /// Online computers running high (CPU or memory past its warning line), whatever their level.
    nonisolated var busyCount: Int { exceptions.filter { $0.level != .offline }.count }

    /// Computers the hub lists as offline.
    nonisolated var offlineCount: Int { exceptions.filter { $0.level == .offline }.count }

    /// Whether any busy computer is past its critical line (the tile's busy count reads as danger, not caution).
    nonisolated var anyCritical: Bool { exceptions.contains { $0.level == .critical } }
}

public extension ResourcesTodayCurve {
    /// Today's cumulative curve scaled into a unit square for a sparkline: x from midnight (0) to now (1), y from none (0)
    /// to what is used so far (1). The projection and the usual day are left out: a tile has no room to explain them.
    nonisolated func sparkline() -> [Point] {
        let span = nowHour > 0 ? nowHour : 1
        let top = used > 0 ? used : 1
        return todayPoints.map { p in
            Point(hour: min(1, max(0, p.hour / span)), value: min(1, max(0, p.value / top)))
        }
    }
}
