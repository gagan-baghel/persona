import PersonaWire
import SwiftUI

// The phone Resources page (#21802; the layout picked for it, #23628; the web's ResourcesSummary.tsx, #21789):
// - ResourcesSummaryTiles: three compact tiles side by side on the first screen: today's tokens with their pace against a
//   usual day (today's tokens alone when the hub sends no `pace`), the computers (online of total, core-weighted CPU and
//   used/total memory, how many are busy or offline) and the tightest subscription quota. A tap switches the page's
//   segmented control to that tile's section.
// - ResourcesTodayCard: the Token Usage section's first card: tokens used so far today, the day's projection and pace,
//   the 24-hour cumulative curve, and live rate / cache hits / requests.
// - ResourcesQuotasSection: the Subscription Quotas section, with a line of its own while there are none.
//
// Each piece is its own view slice (docs/apple/performance.md P4/P5/P9): it reads only what it draws, takes values the
// page computed once (ResourcesTiles.swift and ResourcesSummary.swift in PersonaWire), and uses DesignSystem tokens only.

// MARK: - Summary tiles

/// The first screen's three tiles, as tall as the tallest of them.
struct ResourcesSummaryTiles: View {
    var today: ResourcesTodaySummary
    var sparkline: [ResourcesTodayCurve.Point]
    var fleet: ResourcesFleetSummary
    var section: ResourcesSection
    var onSelect: (ResourcesSection) -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Theme.Space.s) {
            tile(.tokens) { ResourcesTodayTile(today: today, sparkline: sparkline) }
            tile(.computers) { ResourcesComputersTile(fleet: fleet) }
            tile(.quotas) { ResourcesQuotaTileView() }
        }
        .fixedSize(horizontal: false, vertical: true)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("resources.summary")
    }

    private func tile<Content: View>(_ target: ResourcesSection, @ViewBuilder _ content: () -> Content) -> some View {
        Button { onSelect(target) } label: {
            content()
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .card(padding: Theme.Space.m)
                .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(section == target ? .isSelected : [])
        .accessibilityIdentifier("resources.tile.\(target.rawValue)")
    }
}

/// A tile's name, at the top.
private struct ResourcesTileCaption: View {
    var title: String

    var body: some View {
        Text(title)
            .font(Theme.Font.label)
            .foregroundStyle(.secondary)
            .lineLimit(1)
            .minimumScaleFactor(0.8)
    }
}

/// Today's tokens so far, the day's curve, and how that compares with a usual day by now.
struct ResourcesTodayTile: View {
    var today: ResourcesTodaySummary
    var sparkline: [ResourcesTodayCurve.Point]

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            ResourcesTileCaption(title: String(localized: "resources.tile.today", defaultValue: "Today's usage", comment: "Resources summary tile: tokens used today (said as usage: beginner copy names no tokens, #23679)"))
            Text(TokenFormat.count(today.used))
                .font(Theme.Font.title.monospacedDigit())
                .foregroundStyle(Color.primary)
                .lineLimit(1)
                .minimumScaleFactor(0.6)
                .contentTransition(.numericText())
                .accessibilityIdentifier("resources.tile.today.used")
            ResourcesSparkline(points: sparkline)
                .scaledFrame(height: Theme.Size.wellXS)
            if let ahead = today.aheadPercent {
                pace(ahead)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func pace(_ ahead: Int) -> some View {
        let pct = (Double(abs(ahead)) / 100.0).formatted(.percent.precision(.fractionLength(0)))
        let words = if ahead > 0 {
            String(localized: "resources.tile.paceMore", defaultValue: "\(pct) above usual", comment: "Resources summary tile: more tokens than a usual day by this time")
        } else if ahead < 0 {
            String(localized: "resources.tile.paceLess", defaultValue: "\(pct) below usual", comment: "Resources summary tile: fewer tokens than a usual day by this time")
        } else {
            String(localized: "resources.tile.paceSame", defaultValue: "As usual", comment: "Resources summary tile: as many tokens as a usual day by this time")
        }
        let tone: Color = ahead > 0 ? Theme.cautionText : ahead < 0 ? Theme.positive : Color.secondary
        return HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xxs) {
            if ahead != 0 {
                ThemedIcon(ahead > 0 ? Theme.Icon.up : Theme.Icon.down)
                    .font(Theme.Font.labelHeavy)
            }
            Text(words)
                .font(Theme.Font.labelStrong.monospacedDigit())
                .lineLimit(2)
                .minimumScaleFactor(0.8)
                .fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(tone)
        .accessibilityIdentifier("resources.tile.today.pace")
    }
}

/// Today's cumulative tokens as a small area chart, midnight at the left edge and now at the right.
struct ResourcesSparkline: View {
    var points: [ResourcesTodayCurve.Point]

    var body: some View {
        let accent = Theme.accent
        Canvas { context, size in
            guard points.count > 1, let first = points.first, let last = points.last, size.width > 0, size.height > 0 else { return }
            let inset = Theme.Size.rule
            let h = max(1, size.height - inset * 2)
            func pt(_ p: ResourcesTodayCurve.Point) -> CGPoint {
                CGPoint(x: CGFloat(p.hour) * size.width, y: inset + h - CGFloat(p.value) * h)
            }
            var line = Path()
            for (i, p) in points.enumerated() {
                if i == 0 { line.move(to: pt(p)) } else { line.addLine(to: pt(p)) }
            }
            var area = line
            area.addLine(to: CGPoint(x: pt(last).x, y: size.height))
            area.addLine(to: CGPoint(x: pt(first).x, y: size.height))
            area.closeSubpath()
            context.fill(area, with: .linearGradient(Gradient(colors: [accent.opacity(0.24), accent.opacity(0)]),
                                                     startPoint: CGPoint(x: 0, y: inset), endPoint: CGPoint(x: 0, y: size.height)))
            context.stroke(line, with: .color(accent), style: StrokeStyle(lineWidth: Theme.Size.rule, lineCap: .round, lineJoin: .round))
        }
        .accessibilityHidden(true)
    }
}

/// The computers: online of total, the online ones' core-weighted CPU and used/total memory as two thin bars, and how
/// many are busy or offline.
struct ResourcesComputersTile: View {
    var fleet: ResourcesFleetSummary

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xs) {
                ResourcesTileCaption(title: String(localized: "Computers"))
                Spacer(minLength: 0)
                if fleet.total > 0 {
                    Text(verbatim: "\(fleet.online)/\(fleet.total)")
                        .font(Theme.Font.labelStrong.monospacedDigit())
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .fixedSize()
                        .accessibilityLabel(String(localized: "resources.computers.online", defaultValue: "\(fleet.online) of \(fleet.total) online", comment: "Resources computers card: online of total count"))
                }
            }
            if fleet.total == 0 {
                Text(String(localized: "No computers yet"))
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                Grid(alignment: .leading, horizontalSpacing: Theme.Space.xs, verticalSpacing: Theme.Space.s) {
                    meter("CPU", percent: fleet.cpuPercent, warn: 75, crit: 90, normal: Theme.accent)
                    meter(String(localized: "Memory [Machine Detail View 7d8f8c]"), percent: fleet.memPercent, warn: 80, crit: 90, normal: Theme.positive)
                }
                status
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func meter(_ title: String, percent: Double?, warn: Double, crit: Double, normal: Color) -> some View {
        let color: Color = switch MetricLevel.of(percent, warn: warn, crit: crit) {
        case .critical: Theme.danger
        case .warning: Theme.caution
        case .normal: normal
        }
        return GridRow {
            Text(title)
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .fixedSize()
                .accessibilityLabel(percent.map { "\(title) \(Int($0.rounded()))%" } ?? title) // the bar itself is not read
            MeterBar(parts: [MeterBar.Part(share: (percent ?? 0) / 100.0, color: color)], thickness: Theme.Size.dotXS)
        }
    }

    @ViewBuilder private var status: some View {
        let busy = fleet.busyCount
        let offline = fleet.offlineCount
        if busy == 0, offline == 0 {
            Text(String(localized: "resources.tile.allNormal", defaultValue: "All normal", comment: "Resources computers tile: no computer is busy or offline"))
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .minimumScaleFactor(0.8)
        } else {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                if busy > 0 {
                    Text(String(localized: "resources.tile.busy", defaultValue: "\(busy) busy", comment: "Resources computers tile: how many online computers run high"))
                        .foregroundStyle(fleet.anyCritical ? Theme.danger : Theme.cautionText)
                }
                if offline > 0 {
                    Text(String(localized: "resources.tile.offline", defaultValue: "\(offline) offline", comment: "Resources computers tile: how many computers are offline"))
                        .foregroundStyle(.secondary)
                }
            }
            .font(Theme.Font.labelStrong.monospacedDigit())
            .lineLimit(1)
            .minimumScaleFactor(0.8)
            .accessibilityIdentifier("resources.tile.computers.status")
        }
    }
}

/// The tightest subscription window: what is left of it, its account and window, and when it starts over. Reads
/// `UsageWindowsStore.shared` in isolation (P5), so quota refreshes and the 30-second tick redraw this tile only.
struct ResourcesQuotaTileView: View {
    var store = UsageWindowsStore.shared
    var filter = UsageProviderFilter.shared

    var body: some View {
        TimelineView(.periodic(from: .now, by: 30)) { ctx in
            content(ResourcesQuotaTile.tightest(store.accounts, hidden: filter.hidden, now: ctx.date), now: ctx.date)
        }
    }

    private func content(_ tile: ResourcesQuotaTile?, now: Date) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            ResourcesTileCaption(title: String(localized: "resources.tile.tightest", defaultValue: "Tightest quota", comment: "Resources summary tile: the subscription window with the least left"))
            if let tile {
                Text(UsageWindows.percentText(tile.remaining))
                    .font(Theme.Font.title.monospacedDigit())
                    .foregroundStyle(Self.ink(tile.tone))
                    .lineLimit(1)
                    .minimumScaleFactor(0.6)
                    .contentTransition(.numericText())
                    .accessibilityIdentifier("resources.tile.quota.left")
                Text(verbatim: "\(tile.account) · \(tile.window)")
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                let reset = UsageWindows.resetLabel(tile.resetsAt, now: now)
                if !reset.isEmpty {
                    Text(reset)
                        .font(Theme.Font.label.monospacedDigit())
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                }
            } else {
                Text(verbatim: "—")
                    .font(Theme.Font.title)
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
                if store.answered {
                    Text(String(localized: "resources.tile.noQuotas", defaultValue: "No quotas yet", comment: "Resources quota tile: no subscription account reported a usage window"))
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .opacity(tile?.stale == true ? Theme.Fade.offline : 1)
        .accessibilityElement(children: .combine)
    }

    private static func ink(_ tone: UsageWindows.Tone) -> Color {
        switch tone {
        case .danger: Theme.danger
        case .caution: Theme.cautionText
        case .calm: Color.primary
        }
    }
}

// MARK: - Today's Tokens Card

/// The Token Usage section's first card: what today has used so far and where the day is heading. The segmented control
/// above it names the section, so the card starts with its numbers.
struct ResourcesTodayCard: View {
    var summary: ResourcesTodaySummary
    /// Today's curve, built once by the page for this card and the tile; nil until the hub's hours come.
    var curve: ResourcesTodayCurve?

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.m) {
            kpis

            if let curve {
                ResourcesTodayChart(curve: curve)
            }

            Divider()

            footer
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .card()
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("resources.today")
    }

    private var kpis: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            HStack(alignment: .lastTextBaseline, spacing: Theme.Space.l) {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    Text(String(localized: "resources.today.used", defaultValue: "Used", comment: "Resources today card: tokens used so far today"))
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                    Text(TokenFormat.count(summary.used))
                        .font(Theme.Font.display.monospacedDigit())
                        .foregroundStyle(Color.primary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.7)
                        .contentTransition(.numericText())
                        .accessibilityIdentifier("resources.today.used")
                }
                Spacer(minLength: 0)
                if let projected = summary.projected {
                    VStack(alignment: .trailing, spacing: Theme.Space.xxs) {
                        Text(String(localized: "resources.today.projected", defaultValue: "Projected today", comment: "Resources today card: projected end-of-day tokens"))
                            .font(Theme.Font.label)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                        Text("≈ \(TokenFormat.count(projected))")
                            .font(Theme.Font.title.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .minimumScaleFactor(0.7)
                            .contentTransition(.numericText())
                            .accessibilityIdentifier("resources.today.projected")
                    }
                }
            }

            if let ahead = summary.aheadPercent, ahead != 0 {
                let more = ahead > 0
                let pct = (Double(abs(ahead)) / 100.0).formatted(.percent.precision(.fractionLength(0)))
                HStack(spacing: Theme.Space.xs) {
                    ThemedIcon(more ? Theme.Icon.up : Theme.Icon.down)
                        .font(Theme.Font.labelHeavy)
                        .foregroundStyle(more ? Theme.cautionText : Theme.positive)
                    Text(more
                         ? String(localized: "resources.today.moreThanUsual", defaultValue: "\(pct) more than usual by now", comment: "Resources today pace badge: higher than usual")
                         : String(localized: "resources.today.lessThanUsual", defaultValue: "\(pct) less than usual by now", comment: "Resources today pace badge: lower than usual"))
                        .font(Theme.Font.labelStrong.monospacedDigit())
                        .foregroundStyle(Color.primary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                }
                .padding(.horizontal, Theme.Space.s)
                .padding(.vertical, Theme.Space.xs)
                .background(Theme.Fill.chip, in: .capsule)
                .accessibilityIdentifier("resources.today.pace")
            }
        }
    }

    private var footer: some View {
        EqualColumns(spacing: Theme.Space.m) {
            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                HStack(spacing: Theme.Space.xs) {
                    if summary.cardsKnown {
                        Circle().fill(Theme.positive).scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
                    }
                    Text(summary.cardsKnown ? TokenFormat.count(summary.perMinute) : "—")
                        .font(Theme.Font.secondaryStrong.monospacedDigit())
                        .foregroundStyle(Color.primary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.7)
                }
                Text(String(localized: "resources.today.perMinute", defaultValue: "Per minute now", comment: "Resources today card footer: current tokens per minute"))
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)

            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(summary.hitRate.map { $0.formatted(.percent.precision(.fractionLength(0))) } ?? "—")
                    .font(Theme.Font.secondaryStrong.monospacedDigit())
                    .foregroundStyle(Color.primary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)
                Text(String(localized: "resources.today.cacheHits", defaultValue: "Cache hits", comment: "Resources today card footer: prompt cache hit rate"))
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)

            VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                Text(summary.cardsKnown ? summary.requests.formatted() : "—")
                    .font(Theme.Font.secondaryStrong.monospacedDigit())
                    .foregroundStyle(Color.primary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)
                Text(String(localized: "resources.today.requests", defaultValue: "Requests", comment: "Resources today card footer: request count today"))
                    .font(Theme.Font.label)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.7)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
        }
    }
}

/// 24-hour cumulative curve of today's tokens, with optional dotted usual-day curve and dashed projection curve.
struct ResourcesTodayChart: View {
    var curve: ResourcesTodayCurve

    private static let axisHours = ["0:00", "6:00", "12:00", "18:00", "24:00"]

    var body: some View {
        let accent = Theme.accent
        let gridColor = Theme.Fill.chip
        let cardColor = Theme.groupedCard
        VStack(alignment: .leading, spacing: Theme.Space.xs) {
            Canvas { context, size in
                guard size.width > 0, size.height > 0 else { return }
                let pad = Theme.Size.barWide + Theme.Size.rule
                let h = max(1, size.height - pad)
                let plotW = max(1, size.width - pad * 2)
                let top = max(curve.maxY, 1)

                func pt(_ p: ResourcesTodayCurve.Point) -> CGPoint {
                    CGPoint(x: pad + CGFloat(p.hour / 24.0) * plotW, y: pad + h - CGFloat(p.value / top) * h)
                }

                func linePath(_ pts: [ResourcesTodayCurve.Point]) -> Path {
                    var path = Path()
                    for (i, p) in pts.enumerated() {
                        let c = pt(p)
                        if i == 0 { path.move(to: c) } else { path.addLine(to: c) }
                    }
                    return path
                }

                // Mid and baseline grid lines
                let bottomY = pad + h
                var grid = Path()
                grid.move(to: CGPoint(x: pad, y: pad + h / 2))
                grid.addLine(to: CGPoint(x: pad + plotW, y: pad + h / 2))
                grid.move(to: CGPoint(x: pad, y: bottomY - Theme.Size.hairline))
                grid.addLine(to: CGPoint(x: pad + plotW, y: bottomY - Theme.Size.hairline))
                context.stroke(grid, with: .color(gridColor), lineWidth: Theme.Size.line)

                // Usual day (dotted)
                if curve.usualPoints.count > 1 {
                    context.stroke(
                        linePath(curve.usualPoints),
                        with: .color(Color.secondary.opacity(0.55)),
                        style: StrokeStyle(lineWidth: Theme.Size.lineMedium, lineCap: .round, lineJoin: .round, dash: [2, 3])
                    )
                }

                // Today's area fill + curve
                if curve.todayPoints.count > 1 {
                    let todayPath = linePath(curve.todayPoints)
                    var area = todayPath
                    let nowPt = pt(ResourcesTodayCurve.Point(hour: curve.nowHour, value: curve.used))
                    area.addLine(to: CGPoint(x: nowPt.x, y: bottomY))
                    area.addLine(to: CGPoint(x: pad, y: bottomY))
                    area.closeSubpath()
                    context.fill(
                        area,
                        with: .linearGradient(
                            Gradient(colors: [accent.opacity(0.24), accent.opacity(0)]),
                            startPoint: CGPoint(x: 0, y: pad),
                            endPoint: CGPoint(x: 0, y: bottomY)
                        )
                    )
                    context.stroke(
                        todayPath,
                        with: .color(accent),
                        style: StrokeStyle(lineWidth: Theme.Size.ruleWide, lineCap: .round, lineJoin: .round)
                    )
                }

                // Projection curve (dashed)
                if curve.projectedPoints.count > 1 {
                    context.stroke(
                        linePath(curve.projectedPoints),
                        with: .color(accent.opacity(0.7)),
                        style: StrokeStyle(lineWidth: Theme.Size.rule, lineCap: .round, lineJoin: .round, dash: [4, 4])
                    )
                }

                // Now vertical drop + dot
                let nowPt = pt(ResourcesTodayCurve.Point(hour: curve.nowHour, value: curve.used))
                var drop = Path()
                drop.move(to: nowPt)
                drop.addLine(to: CGPoint(x: nowPt.x, y: bottomY))
                context.stroke(drop, with: .color(accent.opacity(0.35)), lineWidth: Theme.Size.line)

                let nowR = Theme.Size.barWide
                let nowRect = CGRect(x: nowPt.x - nowR, y: nowPt.y - nowR, width: nowR * 2, height: nowR * 2)
                context.fill(Path(ellipseIn: nowRect), with: .color(accent))
                context.stroke(Path(ellipseIn: nowRect), with: .color(cardColor), lineWidth: Theme.Size.rule)

                // Projected end hollow dot
                if let projected = curve.projected {
                    let endPt = pt(ResourcesTodayCurve.Point(hour: 24, value: projected))
                    let endR = Theme.Size.bar
                    let endRect = CGRect(x: endPt.x - endR, y: endPt.y - endR, width: endR * 2, height: endR * 2)
                    context.fill(Path(ellipseIn: endRect), with: .color(cardColor))
                    context.stroke(Path(ellipseIn: endRect), with: .color(accent), lineWidth: Theme.Size.lineMedium)
                }
            }
            .scaledFrame(height: Theme.Size.box110)

            // Direct legend labels for projected and usual totals when pace is available
            if let projected = curve.projected, let usual = curve.usualDay {
                HStack(spacing: Theme.Space.m) {
                    Spacer(minLength: 0)
                    HStack(spacing: Theme.Space.xs) {
                        Circle().stroke(accent, lineWidth: Theme.Size.lineMedium)
                            .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
                        Text(String(localized: "resources.today.projectedEnd", defaultValue: "Projected \(TokenFormat.count(Int64(projected.rounded())))", comment: "Resources today chart label: projected total at 24:00"))
                            .foregroundStyle(accent)
                    }
                    HStack(spacing: Theme.Space.xs) {
                        Circle().fill(Color.secondary.opacity(0.55))
                            .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
                        Text(String(localized: "resources.today.usualEnd", defaultValue: "Usual \(TokenFormat.count(Int64(usual.rounded())))", comment: "Resources today chart label: usual total at 24:00"))
                            .foregroundStyle(.secondary)
                    }
                }
                .font(Theme.Font.label.monospacedDigit())
                .lineLimit(1)
                .minimumScaleFactor(0.75)
            }

            HStack {
                ForEach(Self.axisHours, id: \.self) { label in
                    Text(label)
                    if label != Self.axisHours.last { Spacer(minLength: 0) }
                }
            }
            .font(Theme.Font.label.monospacedDigit())
            .foregroundStyle(.tertiary)
            .accessibilityHidden(true)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(String(localized: "resources.today.chartLabel", defaultValue: "Today's usage so far, with the projection and a usual day", comment: "VoiceOver label for the 24-hour token usage curve"))
    }
}

// MARK: - Subscription Quotas section

/// The Subscription Quotas section: every account's windows (`UsageWindowsCard`), or a line saying why there are none.
/// Reads `UsageWindowsStore.shared` itself, so the page does not redraw when quotas refresh (P5).
struct ResourcesQuotasSection: View {
    var store = UsageWindowsStore.shared

    var body: some View {
        if !UsageWindows.live(store.accounts).isEmpty {
            UsageWindowsCard()
        } else if store.answered {
            Text(String(localized: "resources.quotas.none", defaultValue: "No subscription quotas yet. A computer running Claude Code or Codex reports its account's 5-hour and weekly limits here.", comment: "Resources Subscription Quotas section: no account has reported a usage window"))
                .font(Theme.Font.secondary)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .card()
                .accessibilityIdentifier("resources.quotas.none")
        } else {
            ProgressView().frame(maxWidth: .infinity)
        }
    }
}
