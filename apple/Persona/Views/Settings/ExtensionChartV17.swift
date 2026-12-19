import PersonaWire
import SwiftUI

/// A category keeps the same horizontal slot on both value axes. Legends and reference labels
/// live outside the plot so they can wrap without covering the marks.
struct ExtensionChartV17: View {
    let item: ExtensionChartComponent
    let geometry: ExtensionChartGeometry
    let compact: Bool

    @State private var selection: Int?

    private struct Series: Identifiable {
        let id: Int
        let name: String
        let unit: String
        let axis: String
        let color: Color
    }
    private let series: [Series]
    private let references: [Reference]
    private let leftTicks: [String]
    private let rightTicks: [String]

    init(item: ExtensionChartComponent, geometry: ExtensionChartGeometry, compact: Bool) {
        self.item = item
        self.geometry = geometry
        self.compact = compact
        series = item.series.enumerated().map { id, source in
            let right = source.axis == .right
            let unit = (right ? item.rightUnit : item.unit) ?? ""
            return Series(id: id, name: source.name.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "Series \(id + 1)"),
                          unit: unit, axis: Self.axisName(source.axis),
                          color: ExtensionUIStyle.series(source.tone) ?? ExtensionUIStyle.color(source.color) ?? DataChart.hues[id % DataChart.hues.count])
        }
        references = Reference.make(item)
        func ticks(_ side: ExtensionChartAxis) -> [String] {
            guard let scale = geometry.scales[side] else { return [] }
            let values = compact ? [scale.high, scale.low] : [scale.high, scale.high / 2 + scale.low / 2, scale.low]
            return values.map { $0.formatted(.number.notation(.compactName).precision(.significantDigits(1...3))) }
        }
        leftTicks = ticks(.left)
        rightTicks = ticks(.right)
    }

    private static func axisName(_ side: ExtensionChartAxis?) -> String {
        side == .right ? String(localized: "Right axis") : String(localized: "Left axis")
    }

    private static func quantity(_ value: Double, unit: String?) -> String {
        let number = value.formatted(.number.precision(.significantDigits(1...6)))
        return [number, unit].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " ")
    }

    private struct Reference: Identifiable {
        enum Mark { case line(Double), band(Double, Double) }
        let id: Int
        let mark: Mark
        let axis: ExtensionChartAxis
        let color: Color
        let label: String
        let spoken: String

        static func make(_ item: ExtensionChartComponent) -> [Self] {
            var entries: [Self] = []
            func append(_ mark: Mark, axis: ExtensionChartAxis?, label: String?, tone: String?) {
                let unit = axis == .right ? item.rightUnit : item.unit
                let value: String
                let description: String
                switch mark {
                case .line(let at):
                    value = quantity(at, unit: unit)
                    description = String(localized: "Reference line at \(value)")
                case .band(let from, let to):
                    let start = quantity(from, unit: nil)
                    let end = quantity(to, unit: unit)
                    value = String(localized: "\(start)–\(end)")
                    description = String(localized: "Reference range from \(start) to \(end)")
                }
                let title = label.flatMap { $0.isEmpty ? nil : $0 }
                entries.append(Self(id: entries.count, mark: mark, axis: ExtensionChartGeometry.side(axis),
                                    color: ExtensionUIStyle.tone(tone),
                                    label: [title, value].compactMap { $0 }.joined(separator: " · "),
                                    spoken: [title, description, axisName(axis)].compactMap { $0 }.joined(separator: ", ")))
            }
            for band in item.referenceBands ?? [] where band.from.isFinite && band.to.isFinite && band.from < band.to {
                append(.band(band.from, band.to), axis: band.axis, label: band.label, tone: band.tone)
            }
            for line in item.referenceLines ?? [] where line.value.isFinite {
                append(.line(line.value), axis: line.axis, label: line.label, tone: line.tone)
            }
            return entries
        }
    }

    // A stream can replace the series under a pinned reading.
    private var picked: Int? { selection.flatMap { geometry.labels.indices.contains($0) ? $0 : nil } }

    var body: some View {
        VStack(alignment: .leading, spacing: Theme.Space.s) {
            if item.unit?.isEmpty == false || item.rightUnit?.isEmpty == false {
                HStack(alignment: .top, spacing: Theme.Space.s) {
                    Text(verbatim: item.unit ?? "")
                    Spacer(minLength: Theme.Space.s)
                    Text(verbatim: item.rightUnit ?? "")
                }
                .font(Theme.Font.labelStrong)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            }

            HStack(alignment: .top, spacing: Theme.Space.xs) {
                if !leftTicks.isEmpty { axis(leftTicks, alignment: .trailing) }
                plot
                if !rightTicks.isEmpty { axis(rightTicks, alignment: .leading) }
            }
            if let picked {
                Text(verbatim: geometry.labels[picked]).font(Theme.Font.labelStrong)
            }
            FlowLayoutRow(spacing: Theme.Space.s) {
                ForEach(series) { entry in
                    let value = legendValue(entry)
                    HStack(spacing: Theme.Space.xs) {
                        Circle().fill(entry.color).scaledFrame(width: Theme.Size.dot, height: Theme.Size.dot)
                        Text(verbatim: value.visible.isEmpty ? entry.name : entry.name + " " + value.visible)
                    }
                    .font(Theme.Font.label.monospacedDigit())
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(Text(verbatim: [entry.name, value.spoken, entry.axis].joined(separator: ", ")))
                }
            }
            if !references.isEmpty {
                FlowLayoutRow(spacing: Theme.Space.s) {
                    ForEach(references) { ref in
                        HStack(spacing: Theme.Space.xs) {
                            referenceSymbol(ref)
                            Text(verbatim: ref.label).font(Theme.Font.label).foregroundStyle(.secondary)
                        }
                        .accessibilityElement(children: .ignore)
                        .accessibilityLabel(Text(verbatim: ref.spoken))
                    }
                }
            }
        }
    }

    private var height: CGFloat { compact ? Theme.Size.box80 : Theme.Size.box150 }

    private func axis(_ ticks: [String], alignment: HorizontalAlignment) -> some View {
        VStack(alignment: alignment, spacing: 0) {
            ForEach(ticks.indices, id: \.self) { i in
                if i > 0 { Spacer(minLength: 0) }
                Text(verbatim: ticks[i]).font(Theme.Font.label.monospacedDigit()).foregroundStyle(.secondary)
            }
        }
        .scaledFrame(height: height)
        .fixedSize(horizontal: true, vertical: false)
        .accessibilityHidden(true)
    }

    @ViewBuilder private func referenceSymbol(_ ref: Reference) -> some View {
        switch ref.mark {
        case .line:
            Canvas { ctx, size in
                let y = size.height / 2
                ctx.stroke(Path { p in p.move(to: CGPoint(x: 0, y: y)); p.addLine(to: CGPoint(x: size.width, y: y)) },
                           with: .color(ref.color), style: Self.dash)
            }
            .scaledFrame(width: Theme.Space.l, height: Theme.Size.dot)
        case .band:
            Rectangle().fill(ref.color.opacity(0.35)).scaledFrame(width: Theme.Space.l, height: Theme.Size.dot)
        }
    }

    private func reading(_ entry: Series, at index: Int) -> String? {
        let points = item.series[entry.id].points
        guard points.indices.contains(index), ExtensionChartGeometry.hasReading(points[index]) else { return nil }
        let point = points[index]
        if let display = point.display, !display.isEmpty { return display }
        return Self.quantity(point.value, unit: entry.unit)
    }

    private func legendValue(_ entry: Series) -> (visible: String, spoken: String) {
        guard let picked else { return (entry.unit, entry.unit) }
        guard let value = reading(entry, at: picked) else { return ("—", String(localized: "No reading")) }
        return (value, value)
    }

    private var spokenReading: String {
        guard let picked else { return "" }
        return ([geometry.labels[picked]] + series.map { entry in
            entry.name + ", " + (reading(entry, at: picked) ?? String(localized: "No reading"))
        }).joined(separator: ", ")
    }

    private var plot: some View {
        VStack(spacing: Theme.Space.xs) {
            GeometryReader { proxy in
                Canvas { context, size in draw(in: context, size: size) }
                    .overlay(alignment: .leading) {
                        if let picked {
                            Rectangle().fill(.secondary).frame(width: Theme.Size.line)
                                .offset(x: proxy.size.width * geometry.x(picked))
                        }
                    }
            }
            .scaledFrame(height: height)
            HStack(alignment: .top, spacing: Theme.Space.s) {
                if geometry.labels.count == 1 { Spacer(minLength: 0) }
                Text(verbatim: geometry.labels.first ?? "")
                Spacer(minLength: 0)
                if geometry.labels.count > 1 { Text(verbatim: geometry.labels.last ?? "") }
            }
            .font(Theme.Font.label)
            .foregroundStyle(.secondary)
        }
        .overlay {
            GeometryReader { proxy in
                Color.clear.contentShape(Rectangle())
                    .onTapGesture(coordinateSpace: .local) { select($0.x, width: proxy.size.width) }
                    .simultaneousGesture(DragGesture(minimumDistance: Theme.Space.s).onChanged { drag in
                        if abs(drag.translation.width) > abs(drag.translation.height) {
                            select(drag.location.x, width: proxy.size.width)
                        }
                    })
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: item.title ?? String(localized: "Chart")))
        .accessibilityValue(Text(verbatim: spokenReading))
        .accessibilityHint(Text("Swipe up or down to hear each reading."))
        .accessibilityAdjustableAction { direction in
            switch direction {
            case .increment: selection = min((picked ?? -1) + 1, geometry.labels.count - 1)
            case .decrement: selection = max((picked ?? geometry.labels.count) - 1, 0)
            @unknown default: break
            }
        }
        .accessibilityIdentifier("extension-chart-plot")
    }

    private func select(_ x: CGFloat, width: CGFloat) {
        guard width > 0 else { return }
        let index = geometry.category(at: x / width)
        if selection != index { selection = index }
    }

    private static let dash = StrokeStyle(lineWidth: Theme.Size.lineMedium, dash: [Theme.Space.xs])

    private func draw(in ctx: GraphicsContext, size: CGSize) {
        let radius = Theme.Size.dotXS / 2
        // Center the end gridlines on the side labels at the current text size.
        let tick = ctx.resolve(Text(verbatim: "0").font(Theme.Font.label.monospacedDigit()))
        let inset = tick.measure(in: size).height / 2
        let plotHeight = size.height - 2 * inset
        func y(_ value: Double, _ scale: ExtensionChartGeometry.Scale) -> CGFloat {
            inset + (1 - scale.fraction(value)) * plotHeight
        }
        func horizontal(_ height: CGFloat) -> Path {
            Path { p in
                p.move(to: CGPoint(x: 0, y: height))
                p.addLine(to: CGPoint(x: size.width, y: height))
            }
        }
        for fraction in [0.0, 0.5, 1.0] {
            ctx.stroke(horizontal(inset + fraction * plotHeight), with: .color(Theme.Fill.chip), lineWidth: Theme.Size.line)
        }
        for ref in references {
            guard let scale = geometry.scales[ref.axis] else { continue }
            switch ref.mark {
            case .band(let from, let to):
                let top = y(to, scale)
                ctx.fill(Path(CGRect(x: 0, y: top, width: size.width, height: y(from, scale) - top)), with: .color(ref.color.opacity(0.14)))
            case .line(let value):
                ctx.stroke(horizontal(y(value, scale)), with: .color(ref.color), style: Self.dash)
            }
        }
        let column = size.width / CGFloat(geometry.labels.count)
        for layer in geometry.layers {
            guard let scale = geometry.scales[layer.axis] else { continue }
            let ink = series[layer.id].color
            func location(_ sample: ExtensionChartGeometry.Sample, base: Bool = false) -> CGPoint {
                CGPoint(x: geometry.x(sample.index) * size.width, y: y(base ? sample.base : sample.end, scale))
            }
            for run in layer.runs {
                if layer.kind == .bar {
                    let groupWidth = column * 0.72
                    let width = groupWidth / CGFloat(geometry.barSlotCount)
                    for sample in run {
                        let point = location(sample)
                        let base = y(sample.base, scale)
                        let x = point.x - groupWidth / 2 + CGFloat(layer.barSlot) * width
                        ctx.fill(Path(CGRect(x: x, y: min(point.y, base), width: width, height: abs(point.y - base))), with: .color(ink))
                    }
                } else if run.count == 1 {
                    let point = location(run[0])
                    ctx.fill(Path(ellipseIn: CGRect(x: point.x - radius, y: point.y - radius, width: 2 * radius, height: 2 * radius)), with: .color(ink))
                } else {
                    var edge = Path()
                    edge.move(to: location(run[0]))
                    for sample in run.dropFirst() { edge.addLine(to: location(sample)) }
                    if layer.kind == .area {
                        var area = edge
                        for sample in run.reversed() { area.addLine(to: location(sample, base: true)) }
                        area.closeSubpath()
                        ctx.fill(area, with: .color(ink.opacity(0.22)))
                    }
                    ctx.stroke(edge, with: .color(ink), style: StrokeStyle(lineWidth: Theme.Size.rule, lineCap: .round, lineJoin: .round))
                }
            }
        }
    }
}
