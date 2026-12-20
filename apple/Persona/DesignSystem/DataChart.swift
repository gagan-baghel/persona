import Charts
import SwiftUI

/// A chart of values over categories (a plugin's `chart` item, docs/extensions/extensions.md「UI slots」): bars (side by side or
/// stacked), lines or areas (UI version 6: overlapping, each with its line, or stacked), one to a few series, in the design system's colors. A series without a color of its own takes
/// the data hues in order (the first is the accent). Tapping a category, or dragging across categories, pins it: a compact callout above the plot reads its label and
/// every series' value, and tapping the picked category again lets it go (the same rule as the Android `JChart`). Compact (a card): no axis text, only the marks and the first
/// and last labels; its callout appears once a tap picks a category. Nothing here knows about plugins: the caller maps its data onto `DataChart.Series`.
struct DataChart: View {
    enum Kind: Sendable { case bar, line, area }

    struct Series: Identifiable, Sendable {
        var name: String
        /// A role color (`Theme.positive`…); nil: the next data hue.
        var color: Color?
        var values: [Double]
        /// How each value is written ("¥1.20"); nil at an index: `format` of the value.
        var displays: [String?] = []
        var id: String { name }

        func text(_ i: Int, _ format: (Double) -> String) -> String {
            if i < displays.count, let d = displays[i], !d.isEmpty { return d }
            return i < values.count ? format(values[i]) : ""
        }
    }

    var kind: Kind
    /// The categories along the x axis; every series' values line up with them.
    var labels: [String]
    var series: [Series]
    /// Bars of several series on top of each other (lines ignore it).
    var stacked = false
    /// How a value reads where the plugin gave no `display` (with its unit).
    var format: (Double) -> String = { DataChart.compact($0) }
    /// A card: a shorter plot, no axis text, no legend.
    var compact = false

    /// The pinned category by index; nil when nothing is picked. A stream can replace the labels under a pin, so
    /// `selectedIndex` validates it against the current `labels`.
    @State private var selection: Int?
    /// The direction locked for the active scrub; nil before the first dominant axis decides it.
    @State private var scrubAxis: ScrubAxis?
    /// The active touch entered a horizontal scrub. Its lift must not run the tap toggle, which would undo the
    /// scrub's selection; reset on the next run loop after the gesture ends so the same touch-up's tap still sees it.
    @State private var didHorizontalScrub = false

    private enum ScrubAxis { case horizontal, vertical }

    private struct Point: Identifiable {
        var id: String { series + "@" + String(index) }
        var series: String
        var index: Int
        var label: String
        var value: Double
    }

    /// The data hues, in order: different enough from each other in light and dark.
    static let hues: [Color] = [Theme.accent, Theme.Hue.orange, Theme.Hue.green, Theme.Hue.purple]

    /// Travel a finger must make before a scrub starts: at/above the roughly 8–10 pt tap jitter tolerance so a clean
    /// tap is not treated as a scrub (the `didHorizontalScrub` flag covers the remaining tap/drag overlap).
    private static let scrubMinimumDistance: CGFloat = 10

    private func color(_ i: Int) -> Color { series[i].color ?? Self.hues[i % Self.hues.count] }

    /// The picked index when it still names a current category.
    private var selectedIndex: Int? {
        guard let selection, labels.indices.contains(selection) else { return nil }
        return selection
    }

    /// The category slot at a normalized x in 0…1 of the plot: the slot containing the point, clamped to the last
    /// category. The same floor-slot rule as Android's `ChartMath.indexAt` and `ExtensionChartGeometry.category`.
    nonisolated static func categoryIndex(fraction: Double, count: Int) -> Int? {
        guard count > 0, fraction.isFinite else { return nil }
        let f = min(1, max(0, fraction))
        return min(count - 1, Int(f * Double(count)))
    }

    /// A tap toggles the pin (Android `JChart`): tapping the picked category lets it go, another moves the pick.
    nonisolated static func toggledSelection(current: Int?, tapped: Int) -> Int? {
        current == tapped ? nil : tapped
    }

    /// The slot a tap selects for a plot-local x, or nil when the point is outside the plot's horizontal span.
    /// `categoryIndex` clamps out-of-range fractions for drag scrubbing; taps use this strict mapping so the
    /// leading Y-axis gutter (negative x) returns nil and clears the pin instead of clamping to slot zero.
    nonisolated static func tapSlotIndex(atX x: CGFloat, width: CGFloat, count: Int) -> Int? {
        guard count > 0, width > 0, x >= 0, x <= width else { return nil }
        return categoryIndex(fraction: Double(x / width), count: count)
    }

    /// Whether the chart is one category's shares — a stacked bar whose every series has exactly one point, all
    /// non-negative and adding above zero. Such a chart draws as a horizontal segmented bar (`SegmentedShareBar`),
    /// not a lone vertical column; two or more categories keep the columns. The same rule on every app
    /// (docs/extensions/extensions.md「New items」chart; issue #5386).
    static func isSingleCategoryShare(kind: Kind, stacked: Bool, series: [Series]) -> Bool {
        singleCategoryShares(kind: kind, stacked: stacked, series: series) != nil
    }

    /// Each series' share of one category. If adding finite values overflows, scale them before summing so large
    /// positive parts do not all become zero-width segments; ordinary values keep the original arithmetic.
    static func singleCategoryShares(kind: Kind, stacked: Bool, series: [Series]) -> [Double]? {
        guard kind == .bar, stacked, !series.isEmpty, series.allSatisfy({ $0.values.count == 1 }) else { return nil }
        let values = series.map(\.values[0])
        guard values.allSatisfy({ $0.isFinite && $0 >= 0 }) else { return nil }
        let total = values.reduce(0, +)
        guard total > 0 else { return nil }
        if total.isFinite { return values.map { $0 / total } }
        let largest = values.max() ?? 1
        let scaled = values.map { $0 / largest }
        let scaledTotal = scaled.reduce(0, +)
        return scaled.map { $0 / scaledTotal }
    }

    private var points: [Point] {
        series.flatMap { s in
            s.values.prefix(labels.count).enumerated().compactMap { i, v in
                v.isFinite ? Point(series: s.name, index: i, label: labels[i], value: v) : nil
            }
        }
    }

    /// The x labels written under the plot: all when they fit, else every few (always the first and the last), so they
    /// never overlap. A compact chart writes only the first and the last.
    private var shownLabels: [String] {
        guard labels.count > 2 else { return labels }
        if compact { return [labels[0], labels[labels.count - 1]] }
        let most = 6
        guard labels.count > most else { return labels }
        let step = Int((Double(labels.count - 1) / Double(most - 1)).rounded(.up))
        var out = stride(from: 0, to: labels.count - 1, by: step).map { labels[$0] }
        if labels.count - 1 - (out.count - 1) * step < step / 2 + 1, out.count > 1 { out.removeLast() }
        out.append(labels[labels.count - 1])
        return out
    }

    var body: some View {
        let pts = points
        let names = series.map(\.name)
        let shown = Set(shownLabels)
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            // A full chart keeps the callout line reserved so the plot does not jump; a compact card adds it only once
            // a tap pins a category (the same conditional row as Android's JChart).
            if !compact || selectedIndex != nil { callout }
            Chart(pts) { p in
                switch kind {
                case .bar:
                    if stacked || series.count == 1 {
                        BarMark(x: .value(String(localized: "Category"), p.label), y: .value(String(localized: "Value [Data Chart cda1d5]"), p.value))
                            .foregroundStyle(by: .value(String(localized: "Series"), p.series))
                            .opacity(selectedIndex == nil || selectedIndex == p.index ? 1 : 0.4)
                    } else {
                        BarMark(x: .value(String(localized: "Category"), p.label), y: .value(String(localized: "Value [Data Chart cda1d5]"), p.value))
                            .foregroundStyle(by: .value(String(localized: "Series"), p.series))
                            .position(by: .value(String(localized: "Series"), p.series))
                            .opacity(selectedIndex == nil || selectedIndex == p.index ? 1 : 0.4)
                    }
                case .line:
                    LineMark(x: .value(String(localized: "Category"), p.label), y: .value(String(localized: "Value [Data Chart cda1d5]"), p.value), series: .value(String(localized: "Series"), p.series))
                        .foregroundStyle(by: .value(String(localized: "Series"), p.series))
                        .interpolationMethod(.monotone)
                        .lineStyle(StrokeStyle(lineWidth: Theme.Size.rule))
                    if selectedIndex == p.index {
                        PointMark(x: .value(String(localized: "Category"), p.label), y: .value(String(localized: "Value [Data Chart cda1d5]"), p.value))
                            .foregroundStyle(by: .value(String(localized: "Series"), p.series))
                    }
                case .area:
                    // Stacked: each on the one under it; else overlapping, see-through, each with its line on top.
                    AreaMark(x: .value(String(localized: "Category"), p.label), y: .value(String(localized: "Value [Data Chart cda1d5]"), p.value),
                             stacking: stacked ? .standard : .unstacked)
                        .foregroundStyle(by: .value(String(localized: "Series"), p.series))
                        .opacity(stacked ? 0.85 : 0.25)
                        .interpolationMethod(.monotone)
                    if !stacked {
                        LineMark(x: .value(String(localized: "Category"), p.label), y: .value(String(localized: "Value [Data Chart cda1d5]"), p.value), series: .value(String(localized: "Series"), p.series))
                            .foregroundStyle(by: .value(String(localized: "Series"), p.series))
                            .interpolationMethod(.monotone)
                            .lineStyle(StrokeStyle(lineWidth: Theme.Size.rule))
                        if selectedIndex == p.index {
                            PointMark(x: .value(String(localized: "Category"), p.label), y: .value(String(localized: "Value [Data Chart cda1d5]"), p.value))
                                .foregroundStyle(by: .value(String(localized: "Series"), p.series))
                        }
                    }
                }
            }
            .chartForegroundStyleScale(domain: names, range: names.indices.map(color))
            // Fix the category domain to every label: filtered/non-finite points can leave a category with no mark,
            // and without this Swift Charts would drop that column and shift the guide and hit slots.
            .chartXScale(domain: labels)
            .chartLegend(.hidden)
            .chartXAxis {
                // Every category gets a mark (a categorical axis takes no subset); only the shown ones say anything.
                AxisMarks { v in
                    AxisValueLabel {
                        let l = v.as(String.self) ?? ""
                        Text(shown.contains(l) ? l : "")
                    }
                    .font(Theme.Font.label).foregroundStyle(Color.secondary)
                }
            }
            .chartYAxis {
                AxisMarks(position: .leading, values: .automatic(desiredCount: 4)) { v in
                    AxisGridLine(stroke: StrokeStyle(lineWidth: Theme.Size.hairline)).foregroundStyle(Theme.Fill.chip)
                    AxisValueLabel {
                        if let d = v.as(Double.self) { Text(Self.compact(d)) }
                    }
                    .font(Theme.Font.label).foregroundStyle(Color.secondary)
                }
            }
            .chartYAxis(compact ? .hidden : .automatic)
            .chartOverlay { proxy in
                GeometryReader { geo in
                    // The plot rectangle in the overlay's coordinates; the tap layer below maps touches onto its slots.
                    // Single initialization keeps this valid inside the @ViewBuilder closure (an if/else assigning a
                    // `let` is interpreted as view-builder content and fails to compile).
                    let plot = proxy.plotFrame.map { geo[$0] } ?? geo.frame(in: .local)
                    ZStack(alignment: .topLeading) {
                        if let i = selectedIndex, plot.width > 0 {
                            let slot = plot.width / CGFloat(labels.count)
                            let slotCenter = slot * (CGFloat(i) + 0.5)
                            // `position(forX:)` is relative to the plot; add the plot's overlay origin, falling back
                            // to the equal-slot center when the proxy cannot resolve the label.
                            let guideX = plot.minX + (proxy.position(forX: labels[i]) ?? slotCenter)
                            Rectangle()
                                .fill(Color.secondary.opacity(0.35))
                                .frame(width: Theme.Size.line, height: plot.height)
                                .position(x: guideX, y: plot.midY)
                        }
                        Color.clear
                            .contentShape(Rectangle())
                            .onTapGesture(coordinateSpace: .local) { point in
                                // A scrub that moved in this same touch owns the lift: skip the toggle so it cannot
                                // select a slot and then immediately clear it.
                                if didHorizontalScrub { return }
                                toggle(atX: point.x - plot.minX, width: plot.width)
                            }
                            .simultaneousGesture(
                                DragGesture(minimumDistance: Self.scrubMinimumDistance, coordinateSpace: .local)
                                    .onChanged { drag in
                                        // Lock the first dominant axis: a vertical scroll that starts on a diagonal
                                        // frame must not scrub-select mid-scroll.
                                        if scrubAxis == nil {
                                            scrubAxis = abs(drag.translation.width) >= abs(drag.translation.height)
                                                ? ScrubAxis.horizontal : ScrubAxis.vertical
                                        }
                                        guard scrubAxis == ScrubAxis.horizontal else { return }
                                        didHorizontalScrub = true
                                        select(atX: drag.location.x - plot.minX, width: plot.width)
                                    }
                                    .onEnded { _ in
                                        // Defer the reset past this touch-up's tap action (same event pass) so the tap
                                        // still observes `didHorizontalScrub`; the next touch starts with a fresh lock.
                                        DispatchQueue.main.async {
                                            scrubAxis = nil
                                            didHorizontalScrub = false
                                        }
                                    }
                            )
                    }
                    .accessibilityHidden(true)
                }
            }
            .scaledFrame(height: compact ? Theme.Size.box80 : Theme.Size.box150)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(accessibilitySummary)
            .accessibilityValue(Text(verbatim: selectedReading))
            .accessibilityHint(Text("Swipe up or down to hear each reading."))
            .accessibilityAdjustableAction { direction in
                guard !labels.isEmpty else { return }
                switch direction {
                case .increment: selection = min((selectedIndex ?? -1) + 1, labels.count - 1)
                case .decrement: selection = max((selectedIndex ?? labels.count) - 1, 0)
                @unknown default: break
                }
            }
            .accessibilityIdentifier("data-chart-plot")

            if series.count > 1 && !compact { legend }
        }
    }

    /// The tapped category's compact callout: its label and every series' value, the unit coming from the caller's
    /// `format` (or the series' own display). Nothing picked renders a line of the same height in a full chart (the plot
    /// does not jump when a finger goes down); a compact chart only mounts this once a tap picks a category.
    private var callout: some View {
        let i = selectedIndex
        return HStack(spacing: Theme.Space.m) {
            if let i {
                Text(labels[i]).font(Theme.Font.labelStrong).foregroundStyle(.secondary)
                ForEach(Array(series.enumerated()), id: \.offset) { n, s in
                    HStack(spacing: Theme.Space.xs) {
                        if series.count > 1 { Circle().fill(color(n)).scaledFrame(width: Theme.Size.dotXS, height: Theme.Size.dotXS) }
                        Text(s.text(i, format)).font(Theme.Font.label.monospacedDigit())
                    }
                }
            } else {
                Text(" ").font(Theme.Font.labelStrong)
            }
        }
        .lineLimit(1)
        .minimumScaleFactor(0.7)
        .padding(.horizontal, Theme.Space.s)
        .padding(.vertical, Theme.Space.xxs)
        .background { if i != nil { Capsule().fill(Theme.Fill.pressed) } }
        .accessibilityHidden(true)
    }

    /// The category slot for a plot-local x, guarded against a non-positive plot width. This is the one lookup both
    /// tap and scrub use; `tapSlotIndex` stays strict about the plot edges, so callers that want edge clamping
    /// (the drag) clamp the x first.
    private func slotIndex(atX x: CGFloat, width: CGFloat) -> Int? {
        guard width > 0 else { return nil }
        return Self.tapSlotIndex(atX: x, width: width, count: labels.count)
    }

    /// A tap maps to the slot under the finger and toggles the pin (tapping the picked slot clears it). A tap in the
    /// leading Y-axis gutter or outside the plot returns nil from `slotIndex` and clears the pin instead of clamping
    /// to slot zero (the same gutter-clear rule as Android's `JChart`).
    private func toggle(atX x: CGFloat, width: CGFloat) {
        guard width > 0 else { return }
        guard let i = slotIndex(atX: x, width: width) else {
            selection = nil
            return
        }
        selection = Self.toggledSelection(current: selectedIndex, tapped: i)
    }

    /// A horizontal drag scrubs to the slot under the finger and always moves the pin. Unlike a tap it clamps to the
    /// first/last slot so a finger that leaves the plot keeps an edge category.
    private func select(atX x: CGFloat, width: CGFloat) {
        guard width > 0 else { return }
        let clampedX = min(max(x, 0), width)
        guard let i = slotIndex(atX: clampedX, width: width) else { return }
        selection = i
    }

    /// The picked category's values for VoiceOver's adjustable value.
    private var selectedReading: String {
        guard let i = selectedIndex else { return "" }
        let separator = String(localized: ", ", comment: "List separator")
        let values = series.map { s in
            let value = s.text(i, format)
            return series.count > 1 && !s.name.isEmpty ? "\(s.name)\(separator)\(value)" : value
        }
        return ([labels[i]] + values).joined(separator: separator)
    }

    private var legend: some View {
        HStack(spacing: Theme.Space.m) {
            ForEach(Array(series.enumerated()), id: \.offset) { i, s in
                HStack(spacing: Theme.Space.xs) {
                    Circle().fill(color(i)).scaledFrame(width: Theme.Size.dot, height: Theme.Size.dot)
                    Text(s.name).font(Theme.Font.label).foregroundStyle(.secondary).lineLimit(1)
                }
            }
        }
    }

    /// VoiceOver reads each series' values by category instead of the marks one by one.
    private var accessibilitySummary: String {
        series.map { s in
            let pairs = labels.indices.prefix(s.values.count).map { "\(labels[$0]) \(s.text($0, format))" }.joined(separator: String(localized: ", ", comment: "List separator"))
            return series.count > 1 && !s.name.isEmpty ? String(localized: "\(s.name): \(pairs)", comment: "Chart series name and its values") : pairs
        }.joined(separator: String(localized: "; ", comment: "Separator between chart series"))
    }

    /// A short number: whole ones as they are, a few decimals at most, large ones as 1.2k / 3.4M / 5.6B.
    static func compact(_ v: Double) -> String {
        let a = abs(v)
        func trim(_ x: Double, _ digits: Int) -> String {
            String(format: "%.\(digits)f", x).replacingOccurrences(of: #"\.0+$|(\.\d*?)0+$"#, with: "$1", options: .regularExpression)
        }
        if a >= 1e9 { return trim(v / 1e9, 1) + "B" }
        if a >= 1e6 { return trim(v / 1e6, 1) + "M" }
        if a >= 1e4 { return trim(v / 1e3, 0) + "k" }
        if a >= 1e3 { return trim(v / 1e3, 1) + "k" }
        if v == v.rounded() { return String(Int(v)) }
        return trim(v, a < 1 ? 2 : 1)
    }
}

/// A horizontal capsule split into one category's shares (a single day's stacked parts): each share takes its part of
/// the width in its color, a rule-width gap between touching segments. It carries no text — the card's rows (or the
/// legend above it) name each part and its value. Vertical columns stay for charts with several categories to compare.
struct SegmentedShareBar: View {
    /// One segment: its fill and its share of the total (0…1, the shares add up to 1).
    struct Share: Identifiable, Sendable {
        let id: Int
        let color: Color
        let ratio: Double
    }

    var shares: [Share]
    /// The narrowest a share above zero is drawn; 0 (the default): its part of the width, however small. A reply's cost
    /// card keeps a sliver for a kind of token with any count (#22903, the web's `minWidth: 3`).
    var least: CGFloat = 0

    /// Zero shares draw no segment (the same rule as the web and Android bars); ids keep the series index, so the
    /// legend above still lines up with the colors.
    private var visible: [Share] { shares.filter { $0.ratio > 0 } }

    var body: some View {
        GeometryReader { g in
            let gap = Theme.Size.rule
            let gaps = gap * CGFloat(max(visible.count - 1, 0))
            let widths = Self.widths(visible.map(\.ratio), in: max(g.size.width - gaps, 0), least: least)
            HStack(spacing: gap) {
                ForEach(Array(visible.enumerated()), id: \.element.id) { i, share in
                    Rectangle()
                        .fill(share.color)
                        .frame(width: widths[i])
                }
            }
        }
        .scaledFrame(height: Theme.Size.meter)
        .clipShape(.capsule)
        .accessibilityHidden(true) // the rows below say what each share is
    }

    /// Each share's width in `width`: its ratio's part, or `least` when that is narrower, the rest of the width shared
    /// among the others by their ratios (again, until none of them falls under `least`).
    nonisolated static func widths(_ ratios: [Double], in width: CGFloat, least: CGFloat) -> [CGFloat] {
        guard least > 0 else { return ratios.map { width * CGFloat($0) } }
        var held = Set<Int>()
        while true {
            let free = ratios.indices.filter { !held.contains($0) }
            let room = max(0, width - least * CGFloat(held.count))
            let sum = free.reduce(0.0) { $0 + ratios[$1] }
            var out = [CGFloat](repeating: least, count: ratios.count)
            var more = false
            for i in free {
                let w = sum > 0 ? room * CGFloat(ratios[i] / sum) : 0
                if w < least { held.insert(i); more = true } else { out[i] = w }
            }
            if !more || held.count == ratios.count { return out }
        }
    }
}
