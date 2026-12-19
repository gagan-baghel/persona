import PersonaWire

/// Geometry in category and value coordinates. Each category is one slot, even when its reading is missing.
nonisolated struct ExtensionChartGeometry {
    struct Sample {
        let index: Int
        let base: Double
        let end: Double
    }

    struct Layer: Identifiable {
        let id: Int // The series' position in the wire palette and legend.
        let kind: ExtensionChartSeriesKind
        let axis: ExtensionChartAxis
        let barSlot: Int
        let runs: [[Sample]]
    }

    struct Scale {
        let low: Double
        let high: Double

        init(extent: ClosedRange<Double>) {
            if extent.lowerBound == extent.upperBound {
                let value = extent.lowerBound
                low = min(0, value)
                high = value == 0 ? 1 : max(0, value)
            } else {
                low = extent.lowerBound
                high = extent.upperBound
            }
        }

        /// A fraction from the bottom of the plot, also clipping bands that extend beyond the data.
        func fraction(_ value: Double) -> Double {
            let clipped = min(high, max(low, value))
            let span = high - low
            if span.isFinite { return (clipped - low) / span }
            return (clipped / 2 - low / 2) / (high / 2 - low / 2)
        }
    }

    let labels: [String]
    let layers: [Layer]
    let barSlotCount: Int
    let scales: [ExtensionChartAxis: Scale]

    init?(_ chart: ExtensionChartComponent) {
        let defaultKind = ExtensionChartSeriesKind(rawValue: chart.kind)
        guard ExtensionChartSeriesKind.all.contains(defaultKind),
              let first = chart.series.first, !first.points.isEmpty,
              chart.rightUnit?.isEmpty == false || chart.referenceLines?.isEmpty == false ||
                chart.referenceBands?.isEmpty == false || chart.series.contains(where: { series in
                    series.kind != nil || series.axis == .right || series.points.contains { !Self.hasReading($0) }
                }) else { return nil }

        labels = first.points.map(\.label)
        var layers: [Layer] = []
        var barSlots: [ExtensionChartAxis] = []
        var extents: [ExtensionChartAxis: ClosedRange<Double>] = [:]
        var totals: [Stack: [Double]] = [:]
        let stacked = chart.stacked == true
        for (id, series) in chart.series.enumerated() {
            let kind = series.kind.flatMap { ExtensionChartSeriesKind.all.contains($0) ? $0 : nil } ?? defaultKind
            let axis = Self.side(series.axis)
            var barSlot = 0
            if kind == .bar {
                if stacked, let existing = barSlots.firstIndex(of: axis) { barSlot = existing }
                else {
                    barSlot = barSlots.count
                    barSlots.append(axis)
                }
            }
            var runs: [[Sample]] = []
            var run: [Sample] = []
            for (index, point) in series.points.prefix(labels.count).enumerated() {
                guard Self.hasReading(point) else {
                    if !run.isEmpty { runs.append(run); run = [] }
                    continue
                }
                var base = 0.0
                if stacked && kind != .line {
                    // Bars stack separately above and below zero. Areas follow their cumulative boundary.
                    let stack = Stack(kind: kind, axis: axis, negative: kind == .bar && point.value < 0)
                    base = totals[stack]?[index] ?? 0
                    totals[stack, default: Array(repeating: 0, count: labels.count)][index] = base + point.value
                }
                let end = base + point.value
                guard end.isFinite else {
                    if !run.isEmpty { runs.append(run); run = [] }
                    continue
                }
                run.append(Sample(index: index, base: base, end: end))
                Self.include(end, on: axis, in: &extents)
                if kind != .line { Self.include(base, on: axis, in: &extents) }
            }
            if !run.isEmpty { runs.append(run) }
            layers.append(Layer(id: id, kind: kind, axis: axis, barSlot: barSlot, runs: runs))
        }
        for line in chart.referenceLines ?? [] where line.value.isFinite {
            Self.include(line.value, on: Self.side(line.axis), in: &extents)
        }
        // The schema says a reference band never stretches the axis. A band on an otherwise empty axis
        // supplies its own scale because there are no series or target lines there to anchor it.
        let anchored = Set(extents.keys)
        for band in chart.referenceBands ?? [] where !anchored.contains(Self.side(band.axis)) {
            Self.include(band.from, on: Self.side(band.axis), in: &extents)
            Self.include(band.to, on: Self.side(band.axis), in: &extents)
        }
        self.layers = [.bar, .area, .line].flatMap { kind in layers.filter { $0.kind == kind } }
        barSlotCount = barSlots.count
        scales = extents.mapValues(Scale.init)
    }

    private struct Stack: Hashable {
        let kind: ExtensionChartSeriesKind
        let axis: ExtensionChartAxis
        let negative: Bool
    }

    static func side(_ axis: ExtensionChartAxis?) -> ExtensionChartAxis { axis == .right ? .right : .left }
    static func hasReading(_ point: ExtensionChartPoint) -> Bool { point.missing != true && point.value.isFinite }

    private static func include(_ value: Double, on axis: ExtensionChartAxis, in extents: inout [ExtensionChartAxis: ClosedRange<Double>]) {
        guard value.isFinite else { return }
        let extent = extents[axis]
        extents[axis] = min(value, extent?.lowerBound ?? value)...max(value, extent?.upperBound ?? value)
    }

    func x(_ index: Int) -> Double { (Double(index) + 0.5) / Double(labels.count) }

    func category(at fraction: Double) -> Int {
        min(labels.count - 1, Int(min(1, max(0, fraction)) * Double(labels.count)))
    }
}
