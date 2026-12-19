import PersonaWire
import SwiftUI

// The four morning Overview tiles (#23301): each tile is an independent SwiftUI view reading only its own
// pre-formatted snapshot (docs/apple/performance.md P4/P5), using DesignSystem tokens exclusively.

// MARK: - Shared Tile Chrome

private struct OverviewTileHeader<Trailing: View>: View {
    var symbol: String
    var tint: Color
    var title: String
    @ViewBuilder var trailing: Trailing

    init(symbol: String, tint: Color, title: String, @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.symbol = symbol
        self.tint = tint
        self.title = title
        self.trailing = trailing()
    }

    var body: some View {
        HStack(spacing: Theme.Space.xs) {
            ThemedIcon(symbol)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(tint)
            Text(title)
                .font(Theme.Font.captionStrong)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .minimumScaleFactor(0.85)
            Spacer(minLength: Theme.Space.xxs)
            trailing
            ThemedIcon(Theme.Icon.disclosure)
                .font(Theme.Font.label)
                .foregroundStyle(.tertiary)
        }
    }
}

// MARK: - 1. Computers Tile

struct OverviewComputersTile: View {
    var snapshot: OverviewComputersSnapshot
    var onOpenComputers: () -> Void
    var onOpenMachine: (MachineRef) -> Void

    var body: some View {
        let fleet = snapshot.summary.fleet
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            Button(action: onOpenComputers) {
                VStack(alignment: .leading, spacing: Theme.Space.s) {
                    OverviewTileHeader(
                        symbol: Theme.Icon.machines,
                        tint: Theme.accent,
                        title: String(localized: "Computers")
                    ) {
                        if !snapshot.onlineText.isEmpty {
                            Text(snapshot.onlineText)
                                .font(Theme.Font.labelStrong.monospacedDigit())
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                        }
                    }

                    if fleet.total == 0 {
                        Text(String(localized: "No computers yet"))
                            .font(Theme.Font.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                    } else {
                        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.m) {
                            metricColumn(label: String(localized: "overview.computers.cpu", defaultValue: "CPU", comment: "Overview Computers tile: CPU label"),
                                         value: snapshot.cpuText,
                                         tone: Self.metricColor(fleet.cpuPercent, warn: 75, crit: 90))
                            metricColumn(label: String(localized: "overview.computers.memory", defaultValue: "Mem", comment: "Overview Computers tile: compact Memory label"),
                                         value: snapshot.memText,
                                         tone: Self.metricColor(fleet.memPercent, warn: 80, crit: 90))
                            Spacer(minLength: Theme.Space.flush)
                        }

                        if !snapshot.summary.cpuTrend.isEmpty {
                            OverviewCPUSparkline(
                                points: snapshot.summary.cpuTrend,
                                tint: Self.metricColor(fleet.cpuPercent, warn: 75, crit: 90)
                            )
                        }
                    }
                }
                .contentShape(.rect)
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("overview.tile.computers")

            if !fleet.exceptions.isEmpty {
                VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                    ForEach(fleet.exceptions.prefix(2)) { item in
                        exceptionRow(item)
                    }
                }
            }

            Spacer(minLength: Theme.Space.flush)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .card()
        .accessibilityElement(children: .contain)
    }

    private func metricColumn(label: String, value: String, tone: Color) -> some View {
        VStack(alignment: .leading, spacing: Theme.Space.xxs) {
            Text(label)
                .font(Theme.Font.label)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            Text(value)
                .font(Theme.Font.title.monospacedDigit())
                .foregroundStyle(tone)
                .lineLimit(1)
                .minimumScaleFactor(0.75)
        }
    }

    @ViewBuilder
    private func exceptionRow(_ item: ResourcesFleetException) -> some View {
        let dotColor = Self.exceptionDot(item.level)
        let label = Self.exceptionLabel(item)
        let row = HStack(spacing: Theme.Space.xs) {
            Circle()
                .fill(dotColor)
                .scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS)
            Text(item.name)
                .font(Theme.Font.labelMedium)
                .foregroundStyle(item.level == .offline ? .secondary : Color.primary)
                .lineLimit(1)
            Spacer(minLength: Theme.Space.xxs)
            Text(label)
                .font(Theme.Font.labelStrong.monospacedDigit())
                .foregroundStyle(Self.exceptionInk(item.level))
                .lineLimit(1)
                .fixedSize()
        }
        .contentShape(.rect)

        if let ref = snapshot.machineRefs[item.id] {
            Button { onOpenMachine(ref) } label: { row }
                .buttonStyle(.plain)
                .accessibilityIdentifier("overview.tile.computers.exception.\(item.id)")
        } else {
            row
        }
    }

    private static func metricColor(_ percent: Double?, warn: Double, crit: Double) -> Color {
        switch MetricLevel.of(percent, warn: warn, crit: crit) {
        case .critical: Theme.danger
        case .warning: Theme.cautionText
        case .normal: Color.primary
        }
    }

    private static func exceptionDot(_ level: ResourcesFleetException.Level) -> Color {
        switch level {
        case .critical: Theme.danger
        case .warning: Theme.caution
        case .offline: Color.secondary
        }
    }

    private static func exceptionInk(_ level: ResourcesFleetException.Level) -> Color {
        switch level {
        case .critical: Theme.danger
        case .warning: Theme.cautionText
        case .offline: Color.secondary
        }
    }

    private static func exceptionLabel(_ item: ResourcesFleetException) -> String {
        switch item.level {
        case .offline:
            return String(localized: "Offline [Machine Entity be1b4f]")
        case .critical:
            if let cpu = item.cpuPercent { return "\(cpu)%" }
            if let mem = item.memPercent { return "\(mem)%" }
            return String(localized: "resources.computers.busy", defaultValue: "Busy", comment: "Resources exception status: critical CPU or memory")
        case .warning:
            if let cpu = item.cpuPercent { return "\(cpu)%" }
            if let mem = item.memPercent { return "\(mem)%" }
            return String(localized: "resources.computers.high", defaultValue: "High", comment: "Resources exception status: elevated CPU or memory")
        }
    }
}

/// Half-hour CPU trend sparkline from local midnight through now. Nil percentages produce visual line gaps.
struct OverviewCPUSparkline: View {
    var points: [OverviewSummary.Computers.CPUPoint]
    var tint: Color

    var body: some View {
        let strokeColor = tint == Color.primary ? Theme.accent : tint
        let baselineColor = Theme.Fill.chip
        Canvas { context, size in
            guard size.width > 0, size.height > 0, !points.isEmpty else { return }
            let inset = Theme.Size.rule
            let plotHeight = max(1, size.height - inset * 2)
            let bottomY = inset + plotHeight

            var baseline = Path()
            baseline.move(to: CGPoint(x: 0, y: bottomY))
            baseline.addLine(to: CGPoint(x: size.width, y: bottomY))
            context.stroke(baseline, with: .color(baselineColor), lineWidth: Theme.Size.line)

            let stepX: CGFloat = points.count > 1 ? size.width / CGFloat(points.count - 1) : 0
            var currentRun: [CGPoint] = []

            func flushRun() {
                defer { currentRun.removeAll(keepingCapacity: true) }
                guard !currentRun.isEmpty else { return }
                if currentRun.count == 1, let only = currentRun.first {
                    let radius = Theme.Size.rule
                    let rect = CGRect(x: only.x - radius, y: only.y - radius, width: radius * 2, height: radius * 2)
                    context.fill(Path(ellipseIn: rect), with: .color(strokeColor))
                    return
                }
                var line = Path()
                for (idx, pt) in currentRun.enumerated() {
                    if idx == 0 { line.move(to: pt) } else { line.addLine(to: pt) }
                }
                var area = line
                if let last = currentRun.last, let first = currentRun.first {
                    area.addLine(to: CGPoint(x: last.x, y: bottomY))
                    area.addLine(to: CGPoint(x: first.x, y: bottomY))
                    area.closeSubpath()
                    context.fill(
                        area,
                        with: .linearGradient(
                            Gradient(colors: [strokeColor.opacity(0.2), strokeColor.opacity(0)]),
                            startPoint: CGPoint(x: 0, y: inset),
                            endPoint: CGPoint(x: 0, y: bottomY)
                        )
                    )
                }
                context.stroke(
                    line,
                    with: .color(strokeColor),
                    style: StrokeStyle(lineWidth: Theme.Size.lineMedium, lineCap: .round, lineJoin: .round)
                )
            }

            for (index, point) in points.enumerated() {
                if let percent = point.percent {
                    let clamped = min(max(percent, 0), 100)
                    let x = points.count > 1 ? CGFloat(index) * stepX : size.width
                    let y = inset + plotHeight * CGFloat(1.0 - clamped / 100.0)
                    currentRun.append(CGPoint(x: x, y: y))
                } else {
                    flushRun()
                }
            }
            flushRun()
        }
        .scaledFrame(height: Theme.Size.wellS)
        .accessibilityHidden(true)
    }
}

// MARK: - 2. Tokens Tile

struct OverviewTokensTile: View {
    var snapshot: OverviewTokensSnapshot
    var onOpenTokens: () -> Void

    var body: some View {
        Button(action: onOpenTokens) {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                OverviewTileHeader(
                    symbol: Theme.Icon.pluginBolt,
                    tint: Theme.ai,
                    title: String(localized: "overview.tokens.title", defaultValue: "Tokens", comment: "Overview Tokens tile title")
                ) {
                    Text(String(localized: "Today"))
                        .font(Theme.Font.label)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                Text(snapshot.todayText)
                    .font(Theme.Font.title.monospacedDigit())
                    .foregroundStyle(Color.primary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.75)

                if let delta = snapshot.deltaText {
                    paceLine(delta, ahead: snapshot.deltaAhead)
                }

                Spacer(minLength: Theme.Space.flush)

                if let accountName = snapshot.quotaAccountName,
                   let fraction = snapshot.quotaRemainingFraction,
                   let remainingText = snapshot.quotaRemainingText {
                    VStack(alignment: .leading, spacing: Theme.Space.xxs) {
                        HStack(spacing: Theme.Space.xs) {
                            Text(quotaHeading(account: accountName, window: snapshot.quotaWindowLabel))
                                .font(Theme.Font.label)
                                .foregroundStyle(.secondary)
                                .lineLimit(1)
                            Spacer(minLength: Theme.Space.xxs)
                            Text(remainingText)
                                .font(Theme.Font.labelStrong.monospacedDigit())
                                .foregroundStyle(Self.toneInk(snapshot.quotaTone))
                                .lineLimit(1)
                                .fixedSize()
                        }
                        MeterBar(
                            parts: [MeterBar.Part(share: fraction, color: Self.toneBar(snapshot.quotaTone))],
                            thickness: Theme.Size.barWide
                        )
                        if let reset = snapshot.quotaResetText {
                            Text(reset)
                                .font(Theme.Font.label.monospacedDigit())
                                .foregroundStyle(.tertiary)
                                .lineLimit(1)
                        }
                    }
                    .opacity(snapshot.quotaStale ? Theme.Fade.offline : 1)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .card()
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("overview.tile.tokens")
    }

    /// Today against a usual day by now, drawn as the Resources page's first card draws it (`ResourcesTodayTile`).
    private func paceLine(_ text: String, ahead: Int) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Theme.Space.xxs) {
            if ahead != 0 {
                ThemedIcon(ahead > 0 ? Theme.Icon.up : Theme.Icon.down)
                    .font(Theme.Font.labelHeavy)
            }
            Text(text)
                .font(Theme.Font.labelStrong.monospacedDigit())
                .lineLimit(2)
                .minimumScaleFactor(0.8)
                .fixedSize(horizontal: false, vertical: true)
        }
        .foregroundStyle(ahead > 0 ? Theme.cautionText : ahead < 0 ? Theme.positive : Color.secondary)
    }

    private func quotaHeading(account: String, window: String?) -> String {
        guard let window, !window.isEmpty else { return account }
        return "\(account) · \(window)"
    }

    private static func toneBar(_ tone: UsageWindows.Tone?) -> Color {
        switch tone {
        case .danger: Theme.danger
        case .caution: Theme.caution
        case .calm, nil: Theme.positive
        }
    }

    private static func toneInk(_ tone: UsageWindows.Tone?) -> Color {
        switch tone {
        case .danger: Theme.danger
        case .caution: Theme.cautionText
        case .calm, nil: Color.primary
        }
    }
}

// MARK: - 3. Knowledge Base Tile

struct OverviewKnowledgeTile: View {
    var snapshot: OverviewKnowledgeSnapshot
    var onOpenKnowledge: () -> Void

    var body: some View {
        Button(action: onOpenKnowledge) {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                OverviewTileHeader(
                    symbol: Theme.Icon.knowledge,
                    tint: Theme.Hue.teal,
                    title: String(localized: "Knowledge")
                )

                Text(snapshot.totalText)
                    .font(Theme.Font.title.monospacedDigit())
                    .foregroundStyle(Color.primary)
                    .lineLimit(1)
                    .minimumScaleFactor(0.75)

                if !snapshot.summary.segments.isEmpty {
                    OverviewKBSegmentBar(segments: snapshot.summary.segments)
                }

                Spacer(minLength: Theme.Space.flush)

                if let recentText = snapshot.recentText {
                    Text(recentText)
                        .font(Theme.Font.label.monospacedDigit())
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                } else if snapshot.statsUnsupported && snapshot.isLoaded {
                    Text(String(localized: "overview.kb.unavailable", defaultValue: "Summary unavailable", comment: "Overview Knowledge tile: fallback when older hub lacks stats and lists"))
                        .font(Theme.Font.label)
                        .foregroundStyle(.tertiary)
                        .lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .card()
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("overview.tile.knowledge")
    }
}

/// Proportional segmented bar for Knowledge base entry kinds, switching exhaustively on `KBStats.SegmentKind`.
struct OverviewKBSegmentBar: View {
    var segments: [KBStats.Segment]

    var body: some View {
        let parts = segments.map { segment in
            MeterBar.Part(share: segment.fraction, color: Self.segmentColor(segment.kind))
        }
        MeterBar(parts: parts, thickness: Theme.Size.barWide)
    }

    static func segmentColor(_ kind: KBStats.SegmentKind?) -> Color {
        switch kind {
        case .known(.projects): Theme.Hue.blue
        case .known(.topics): Theme.Hue.purple
        case .known(.chats): Theme.Hue.teal
        case .known(.people): Theme.Hue.pink
        case .known(.docs): Theme.Hue.indigo
        case .known(.meetings): Theme.Hue.orange
        case .known(.events): Theme.Hue.green
        case .known(.recordings): Theme.Hue.amber
        case .unknown: Theme.Hue.slate
        case nil: Theme.Hue.gray
        }
    }
}

// MARK: - 4. Calendar Tile

struct OverviewCalendarTile: View {
    var snapshot: OverviewCalendarSnapshot
    var onOpenCalendar: () -> Void

    var body: some View {
        Button(action: onOpenCalendar) {
            VStack(alignment: .leading, spacing: Theme.Space.s) {
                OverviewTileHeader(
                    symbol: Theme.Icon.calendarView,
                    tint: Theme.Hue.orange,
                    title: String(localized: "overview.calendar.title", defaultValue: "Calendar", comment: "Overview Calendar tile title")
                )

                if let title = snapshot.meetingTitle {
                    if let status = snapshot.statusText {
                        Chip(
                            text: status,
                            look: snapshot.isInProgress
                                ? .tint(Theme.accentTint, text: Theme.accent)
                                : .neutral,
                            shrinks: true,
                            compact: true
                        )
                    }

                    Text(title)
                        .font(Theme.Font.secondaryStrong)
                        .foregroundStyle(Color.primary)
                        .lineLimit(2)

                    Spacer(minLength: Theme.Space.flush)

                    if let range = snapshot.timeRangeText {
                        Text(range)
                            .font(Theme.Font.label.monospacedDigit())
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                } else {
                    Text(String(localized: "overview.calendar.clear", defaultValue: "Clear schedule", comment: "Overview Calendar tile: no ongoing or upcoming timed meetings"))
                        .font(Theme.Font.secondary)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)

                    Spacer(minLength: Theme.Space.flush)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
            .card()
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("overview.tile.calendar")
    }
}
